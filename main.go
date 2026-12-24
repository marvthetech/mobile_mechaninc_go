package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/mail"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed page.html public migrations/*.sql
var assets embed.FS

type service struct{ Code, Name, Detail string }

var services = []service{
	{"brake_service", "Brake Service", "Brake noise, worn pads, and concerns about stopping performance."},
	{"tune_up", "Tune-Ups", "Vehicle-specific maintenance for smoother starts and everyday driving."},
	{"basic_engine_repair", "Basic Engine Repair", "Help identifying and repairing common engine problems."},
	{"pre_purchase_inspection", "Pre-Purchase Inspections", "A mechanic’s assessment of a used vehicle before you buy."},
}

func hasService(code string) bool {
	for _, item := range services {
		if item.Code == code {
			return true
		}
	}
	return false
}

type request struct {
	SubmissionID string `json:"submissionId"`
	Service      string `json:"service"`
	FullName     string `json:"fullName"`
	Email        string `json:"email"`
	Phone        string `json:"phone"`
	Vehicle      string `json:"vehicle"`
	City         string `json:"city"`
}

var (
	uuidPattern  = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	phonePattern = regexp.MustCompile(`^(\+?1)?([2-9][0-9]{2}[2-9][0-9]{6})$`)
	phoneMarks   = strings.NewReplacer(" ", "", "-", "", ".", "", "(", "", ")", "")
	dialMarks    = regexp.MustCompile(`[^+0-9]`)
)

func normalizePhone(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) > 32 {
		return ""
	}
	parts := phonePattern.FindStringSubmatch(phoneMarks.Replace(raw))
	if parts == nil {
		return ""
	}
	return "+1" + parts[2]
}

func (r *request) validate() map[string]string {
	fields := make(map[string]string)
	check := func(key, label string, value *string, limit int) {
		*value = strings.TrimSpace(*value)
		switch {
		case *value == "":
			fields[key] = label + " is required."
		case utf8.RuneCountInString(*value) > limit || strings.ContainsRune(*value, 0):
			fields[key] = label + " is too long or contains an invalid character."
		}
	}
	check("fullName", "Name", &r.FullName, 100)
	check("vehicle", "Vehicle", &r.Vehicle, 120)
	check("city", "Service city", &r.City, 100)
	r.Email = strings.TrimSpace(r.Email)
	address, err := mail.ParseAddress(r.Email)
	_, domain, _ := strings.Cut(r.Email, "@")
	if err != nil || address.Address != r.Email || len(r.Email) > 254 || strings.ContainsAny(r.Email, "\r\n\x00") || !strings.Contains(domain, ".") {
		fields["email"] = "Enter a valid email address."
	}
	r.Phone = normalizePhone(r.Phone)
	if r.Phone == "" {
		fields["phone"] = "Enter a phone number such as (919) 555-0123."
	}
	if !hasService(r.Service) {
		fields["service"] = "Choose a service from the list."
	}
	if !uuidPattern.MatchString(r.SubmissionID) {
		fields["submissionId"] = "A valid submission ID is required."
	}
	return fields
}

type receipt struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
}

var errConflict = errors.New("submission ID already used for different details")

func saveRequest(ctx context.Context, db *pgxpool.Pool, in request) (receipt, bool, error) {
	var out receipt
	err := db.QueryRow(ctx, `
		INSERT INTO public.repair_requests (submission_id, service_code, full_name, email, phone, vehicle, city)
		VALUES ($1::text::uuid, $2::text::public.service_code, $3, $4, $5, $6, $7)
		ON CONFLICT (submission_id) DO NOTHING
		RETURNING id::text, created_at`,
		in.SubmissionID, in.Service, in.FullName, in.Email, in.Phone, in.Vehicle, in.City,
	).Scan(&out.ID, &out.CreatedAt)
	if err == nil {
		out.CreatedAt = out.CreatedAt.UTC()
		return out, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return receipt{}, false, err
	}

	// A separate statement sees inserts committed by a concurrent retry.
	var prior request
	err = db.QueryRow(ctx, `
		SELECT id::text, created_at, service_code::text, full_name, email, COALESCE(phone, ''), vehicle, city
		FROM public.repair_requests WHERE submission_id = $1::text::uuid`, in.SubmissionID,
	).Scan(&out.ID, &out.CreatedAt, &prior.Service, &prior.FullName, &prior.Email, &prior.Phone, &prior.Vehicle, &prior.City)
	if err != nil {
		return receipt{}, false, err
	}
	if prior.Service != in.Service || prior.FullName != in.FullName || prior.Email != in.Email ||
		normalizePhone(prior.Phone) != in.Phone || prior.Vehicle != in.Vehicle || prior.City != in.City {
		return receipt{}, false, errConflict
	}
	out.CreatedAt = out.CreatedAt.UTC()
	return out, false, nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func intake(save func(context.Context, request) (receipt, bool, error), limit *limiter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mediaType != "application/json" {
			writeJSON(w, 415, map[string]string{"error": "Send a JSON request."})
			return
		}
		body := http.MaxBytesReader(w, r.Body, 8192)
		defer body.Close()
		decoder := json.NewDecoder(body)
		decoder.DisallowUnknownFields()
		var in request
		err := decoder.Decode(&in)
		if err == nil {
			if trailing := decoder.Decode(new(json.RawMessage)); trailing != io.EOF {
				err = trailing
				if err == nil {
					err = errors.New("multiple JSON values")
				}
			}
		}
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeJSON(w, 413, map[string]string{"error": "Request is too large."})
				return
			}
			writeJSON(w, 400, map[string]string{"error": "Invalid JSON."})
			return
		}
		if fields := in.validate(); len(fields) > 0 {
			writeJSON(w, 422, map[string]any{"error": "Check the service and contact details.", "fields": fields})
			return
		}
		// Only valid submissions count, so typing mistakes never lock anyone out.
		if !limit.allow(r) {
			w.Header().Set("Retry-After", strconv.Itoa(int(clientRefill.Seconds())))
			writeJSON(w, 429, map[string]string{"error": "Too many requests. Please wait a few minutes, or call or email us instead."})
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		result, created, err := save(ctx, in)
		switch {
		case errors.Is(err, errConflict):
			writeJSON(w, 409, map[string]string{"error": "This submission ID already belongs to a different request."})
		case err != nil:
			log.Printf("Request persistence failed (%T)", err)
			writeJSON(w, 503, map[string]string{"error": "Unable to save your request. Please try again."})
		case created:
			writeJSON(w, 201, result)
		default:
			writeJSON(w, 200, result)
		}
	}
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

// contact holds the business details shown to customers.
type contact struct{ Phone, Email string }

// loadContact has no fallback values: a wrong phone number on a live site
// silently loses customers, so the server refuses to start instead.
func loadContact() (contact, error) {
	c := contact{env("BUSINESS_PHONE", ""), env("BUSINESS_EMAIL", "")}
	if normalizePhone(c.Phone) == "" {
		return c, errors.New("set BUSINESS_PHONE to a phone number such as (919) 555-0123")
	}
	if address, err := mail.ParseAddress(c.Email); err != nil || address.Address != c.Email {
		return c, errors.New("set BUSINESS_EMAIL to an email address")
	}
	return c, nil
}

func routes(info contact, limit *limiter, save func(context.Context, request) (receipt, bool, error)) *http.ServeMux {
	page := template.Must(template.ParseFS(assets, "page.html"))

	mux := http.NewServeMux()
	render := func(w http.ResponseWriter, r *http.Request) {
		selected := r.URL.Query().Get("service")
		if !hasService(selected) {
			selected = ""
		}
		data := struct {
			Request                      bool
			Selected, Phone, Email, Dial string
			Services                     []service
		}{r.URL.Path == "/request", selected, info.Phone, info.Email, dialMarks.ReplaceAllString(info.Phone, ""), services}
		var html bytes.Buffer
		if err := page.Execute(&html, data); err != nil {
			log.Printf("Page render failed: %v", err)
			http.Error(w, "Unable to render the page.", 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = html.WriteTo(w)
	}
	mux.HandleFunc("GET /{$}", render)
	mux.HandleFunc("GET /request", render)
	mux.HandleFunc("POST /api/v1/repair-requests", intake(save, limit))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	public, err := fs.Sub(assets, "public")
	if err != nil {
		panic(err)
	}
	files := http.FileServer(http.FS(public))
	for _, path := range []string{"/site.css", "/request.js", "/brand-mark.svg"} {
		mux.Handle("GET "+path, files)
	}
	return mux
}

func main() {
	mode := "serve"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	if mode != "serve" && mode != "migrate" {
		log.Fatal("Usage: repair [serve|migrate]")
	}
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		log.Fatal("Set DATABASE_URL.")
	}
	// Check settings before connecting, so mistakes are reported immediately.
	var info contact
	var alerts *mailer
	if mode == "serve" {
		var err error
		if info, err = loadContact(); err != nil {
			log.Fatalf("Configuration error: %v", err)
		}
		if alerts, err = loadMailer(info.Email); err != nil {
			log.Fatalf("Configuration error: %v", err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		log.Fatal("Invalid database configuration.")
	}
	defer db.Close()
	if mode == "migrate" {
		if err := migrate(ctx, db); err != nil {
			log.Fatalf("Migration failed (%T)", err)
		}
		log.Print("Database schema ready.")
		return
	}
	if err := db.Ping(ctx); err != nil {
		log.Fatal("Unable to connect to PostgreSQL.")
	}
	cancel()

	wake := make(chan struct{}, 1)
	if alerts != nil {
		go notifyLoop(context.Background(), db, alerts, wake)
	} else {
		log.Print("WARNING: NOTIFICATIONS=off. Requests are saved but nobody is told about them.")
	}
	server := &http.Server{
		Addr: env("HTTP_ADDR", "127.0.0.1:3000"),
		Handler: routes(info, newLimiter(env("TRUST_PROXY", "false") == "true"), func(ctx context.Context, in request) (receipt, bool, error) {
			out, created, err := saveRequest(ctx, db, in)
			if created {
				select {
				case wake <- struct{}{}:
				default: // A wake-up is already pending.
				}
			}
			return out, created, err
		}),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 12 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second,
	}
	log.Printf("Listening on %s", server.Addr)
	log.Fatal(server.ListenAndServe())
}

func migrate(ctx context.Context, db *pgxpool.Pool) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714122611)"); err != nil {
		return err
	}
	// Every file runs each time, in name order, so each must be safe to repeat.
	files, err := fs.Glob(assets, "migrations/*.sql")
	if err != nil {
		return err
	}
	for _, name := range files {
		schema, err := assets.ReadFile(name)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(schema)); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
