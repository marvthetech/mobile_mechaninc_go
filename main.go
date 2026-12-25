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
	"net"
	"net/http"
	"net/mail"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed page.html public migrations/*.sql
var assets embed.FS

type request struct {
	SubmissionID string `json:"submissionId"`
	Service      string `json:"service"`
	FullName     string `json:"fullName"`
	Email        string `json:"email"`
	Phone        string `json:"phone"`
	Vehicle      string `json:"vehicle"`
	City         string `json:"city"`
	Details      string `json:"details"` // Optional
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
	// Details may be blank and may span several lines.
	r.Details = strings.TrimSpace(strings.ReplaceAll(r.Details, "\r\n", "\n"))
	if utf8.RuneCountInString(r.Details) > 1000 || strings.ContainsRune(r.Details, 0) {
		fields["details"] = "Please keep the description under 1,000 characters."
	}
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
		INSERT INTO public.repair_requests (submission_id, service_code, full_name, email, phone, vehicle, city, details)
		VALUES ($1::text::uuid, $2::text::public.service_code, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (submission_id) DO NOTHING
		RETURNING id::text, created_at`,
		in.SubmissionID, in.Service, in.FullName, in.Email, in.Phone, in.Vehicle, in.City, in.Details,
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
		SELECT id::text, created_at, service_code::text, full_name, email, COALESCE(phone, ''), vehicle, city, details
		FROM public.repair_requests WHERE submission_id = $1::text::uuid`, in.SubmissionID,
	).Scan(&out.ID, &out.CreatedAt, &prior.Service, &prior.FullName, &prior.Email, &prior.Phone, &prior.Vehicle, &prior.City, &prior.Details)
	if err != nil {
		return receipt{}, false, err
	}
	if prior.Service != in.Service || prior.FullName != in.FullName || prior.Email != in.Email ||
		normalizePhone(prior.Phone) != in.Phone || prior.Vehicle != in.Vehicle || prior.City != in.City ||
		prior.Details != in.Details {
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
	render := func(w http.ResponseWriter, r *http.Request, view string, current *service) {
		selected := r.URL.Query().Get("service")
		if !hasService(selected) {
			selected = ""
		}
		data := struct {
			View                         string   // home, service or request
			Service                      *service // Set on a service page only.
			Selected, Phone, Email, Dial string
			Services                     []service
		}{view, current, selected, info.Phone, info.Email, dialMarks.ReplaceAllString(info.Phone, ""), services}
		var html bytes.Buffer
		if err := page.Execute(&html, data); err != nil {
			log.Printf("Page render failed: %v", err)
			http.Error(w, "Unable to render the page.", 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = html.WriteTo(w)
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { render(w, r, "home", nil) })
	mux.HandleFunc("GET /request", func(w http.ResponseWriter, r *http.Request) { render(w, r, "request", nil) })
	mux.HandleFunc("GET /services/{slug}", func(w http.ResponseWriter, r *http.Request) {
		current := serviceBySlug(r.PathValue("slug"))
		if current == nil {
			http.NotFound(w, r)
			return
		}
		render(w, r, "service", current)
	})
	mux.Handle("GET /services", http.RedirectHandler("/#services", http.StatusFound))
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

// secureHeaders tells browsers to load only this site's own files, never to
// show the site inside another page, and not to guess file types.
// HTTPS-only (HSTS) belongs in the reverse proxy, which owns the certificate.
func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; "+
			"img-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), geolocation=(), microphone=()")
		next.ServeHTTP(w, r)
	})
}

// Compose allows 20 seconds to stop, which covers both of these in turn.
const (
	requestGrace = 10 * time.Second // For requests already in progress.
	alertGrace   = 5 * time.Second  // For an email already being sent.
)

// serve runs until ctx ends, then refuses new connections and lets requests
// already in progress finish.
func serve(ctx context.Context, server *http.Server, listener net.Listener) error {
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	graceCtx, cancel := context.WithTimeout(context.Background(), requestGrace)
	defer cancel()
	return server.Shutdown(graceCtx)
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

	// Docker sends SIGTERM to stop the container; Ctrl+C sends an interrupt.
	running, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	wake := make(chan struct{}, 1)
	alertsDone := make(chan struct{})
	if alerts != nil {
		go func() {
			defer close(alertsDone)
			notifyLoop(running, db, alerts, wake)
		}()
	} else {
		close(alertsDone)
		log.Print("WARNING: NOTIFICATIONS=off. Requests are saved but nobody is told about them.")
	}
	server := &http.Server{
		Addr: env("HTTP_ADDR", "127.0.0.1:3000"),
		Handler: secureHeaders(routes(info, newLimiter(env("TRUST_PROXY", "false") == "true"), func(ctx context.Context, in request) (receipt, bool, error) {
			out, created, err := saveRequest(ctx, db, in)
			if created {
				select {
				case wake <- struct{}{}:
				default: // A wake-up is already pending.
				}
			}
			return out, created, err
		})),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 12 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second,
	}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		log.Fatalf("Unable to listen: %v", err)
	}
	log.Printf("Listening on %s", server.Addr)
	// A second signal during shutdown stops the program immediately.
	context.AfterFunc(running, stop)
	if err := serve(running, server, listener); err != nil {
		log.Fatalf("Server stopped: %v", err)
	}
	select {
	case <-alertsDone:
	case <-time.After(alertGrace):
		log.Print("An alert was still sending; it will be retried after restart.")
	}
	log.Print("Stopped cleanly.")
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
