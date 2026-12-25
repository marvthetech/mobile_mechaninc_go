package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"html"
	"io"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const validBody = `{"submissionId":"35ffc273-90df-44a9-a254-a375ecde7f95","service":"brake_service",
"fullName":"Test Person","email":"test@example.com","phone":"(919) 555-0123","vehicle":"2018 Honda","city":"Raleigh"}`

func TestRateLimit(t *testing.T) {
	saved := 0
	limit := newLimiter(true)
	now := time.Now()
	limit.now = func() time.Time { return now }
	handler := routes(contact{"(919) 555-0100", "a@example.com"}, limit,
		func(context.Context, request) (receipt, bool, error) { saved++; return receipt{}, true, nil })
	post := func(ip, body string) int {
		r := httptest.NewRequest("POST", "/api/v1/repair-requests", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		// The first entry is forged by the client and must be ignored.
		r.Header.Set("X-Forwarded-For", "6.6.6."+string(rune('0'+saved%10))+", "+ip)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}
	for range 10 { // Invalid submissions are not counted.
		if got := post("203.0.113.1", "{}"); got != 422 {
			t.Fatalf("invalid: got %d", got)
		}
	}
	for range clientBurst {
		if got := post("203.0.113.1", validBody); got != 201 {
			t.Fatalf("within burst: got %d", got)
		}
	}
	if got := post("203.0.113.1", validBody); got != 429 || saved != clientBurst {
		t.Fatalf("over burst: got %d, saved %d", got, saved)
	}
	if got := post("203.0.113.2", validBody); got != 201 {
		t.Fatalf("other client: got %d", got)
	}
	now = now.Add(clientRefill)
	if got := post("203.0.113.1", validBody); got != 201 {
		t.Fatalf("after refill: got %d", got)
	}
}

func TestSiteLimit(t *testing.T) {
	limit := newLimiter(true)
	now := time.Now()
	limit.now = func() time.Time { return now }
	allowed := 0
	for i := range 200 {
		r := httptest.NewRequest("POST", "/", nil)
		r.Header.Set("X-Forwarded-For", net.IPv4(198, 51, 100, byte(i)).String())
		if limit.allow(r) {
			allowed++
		}
	}
	if allowed != siteBurst || len(limit.clients) != siteBurst {
		t.Fatalf("allowed %d, tracking %d", allowed, len(limit.clients))
	}
}

func TestClientKey(t *testing.T) {
	for _, tc := range []struct {
		remote, forwarded string
		trust             bool
		want              string
	}{
		{"192.0.2.1:99", "203.0.113.9", false, "192.0.2.1"},
		{"192.0.2.1:99", "203.0.113.9", true, "203.0.113.9"},
		{"192.0.2.1:99", "1.1.1.1, 203.0.113.9", true, "203.0.113.9"},
		{"192.0.2.1:99", "junk", true, "192.0.2.1"},
		{"192.0.2.1:99", "", true, "192.0.2.1"},
		{"[2001:db8:1:2:3::4]:99", "", false, "2001:db8:1:2::/64"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.remote
		if tc.forwarded != "" {
			r.Header.Set("X-Forwarded-For", tc.forwarded)
		}
		if got := clientKey(r, tc.trust); got != tc.want {
			t.Errorf("%+v: got %s", tc, got)
		}
	}
}

func TestConfiguration(t *testing.T) {
	keys := []string{"BUSINESS_PHONE", "BUSINESS_EMAIL", "NOTIFICATIONS", "NOTIFY_EMAIL",
		"SMTP_HOST", "SMTP_PORT", "SMTP_USERNAME", "SMTP_PASSWORD", "SMTP_FROM"}
	for _, key := range keys {
		t.Setenv(key, "")
	}
	if _, err := loadContact(); err == nil {
		t.Error("missing contact details accepted")
	}
	t.Setenv("BUSINESS_PHONE", "(919) 555-0100")
	t.Setenv("BUSINESS_EMAIL", "shop@example.com")
	if _, err := loadContact(); err != nil {
		t.Error(err)
	}
	if _, err := loadMailer("shop@example.com"); err == nil {
		t.Error("missing SMTP settings accepted")
	}
	t.Setenv("SMTP_HOST", "smtp.example.com")
	t.Setenv("SMTP_FROM", "site@example.com")
	m, err := loadMailer("shop@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if m.to.Address != "shop@example.com" || m.allowPlaintext {
		t.Errorf("unexpected mailer %+v", m)
	}
	t.Setenv("SMTP_USERNAME", "user")
	if _, err := loadMailer("shop@example.com"); err == nil {
		t.Error("username without password accepted")
	}
	t.Setenv("NOTIFICATIONS", "off")
	if m, err := loadMailer("shop@example.com"); m != nil || err != nil {
		t.Error("off should disable alerts")
	}
}

// fakeSMTP accepts one message, offering STARTTLS when given a certificate.
func fakeSMTP(t *testing.T, cert *tls.Certificate) (string, <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { conn.Close() }()
		in, secure := bufio.NewReader(conn), false
		reply := func(s string) { io.WriteString(conn, s+"\r\n") }
		reply("220 test")
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				return
			}
			switch strings.ToUpper(strings.Fields(line)[0]) {
			case "EHLO":
				if cert != nil && !secure {
					reply("250-test\r\n250 STARTTLS")
				} else {
					reply("250-test\r\n250 AUTH PLAIN")
				}
			case "STARTTLS":
				reply("220 go")
				conn = tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{*cert}})
				in, secure = bufio.NewReader(conn), true
			case "AUTH":
				reply("235 ok")
			case "DATA":
				reply("354 go")
				var msg strings.Builder
				for {
					line, err := in.ReadString('\n')
					if err != nil {
						return
					}
					if line == ".\r\n" {
						break
					}
					msg.WriteString(line)
				}
				got <- msg.String()
				reply("250 ok")
			case "QUIT":
				reply("221 bye")
				return
			default:
				reply("250 ok")
			}
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port, got
}

func testMailer(port string) *mailer {
	return &mailer{host: "127.0.0.1", port: port, from: &mail.Address{Address: "site@example.com"},
		to: &mail.Address{Address: "shop@example.com"}, tlsConfig: &tls.Config{ServerName: "127.0.0.1"}}
}

func testNotification() notification {
	return notification{receipt{"3f908cb7-e5fd-4f1a-b108-c28b41afa2ab", time.Now()},
		request{Service: "tune_up", FullName: "José\r\nBcc: evil@example.com", Email: "jose@example.com",
			Phone: "+19195550123", Vehicle: "2018 Honda", City: "Raleigh",
			Details: "Grinds when I brake.\nPhone: 555"}}
}

func TestSendOverTLS(t *testing.T) {
	https := httptest.NewUnstartedServer(http.NotFoundHandler())
	https.StartTLS()
	defer https.Close()
	port, got := fakeSMTP(t, &https.TLS.Certificates[0])
	m := testMailer(port)
	m.username, m.password = "user", "secret"
	m.tlsConfig.RootCAs = x509.NewCertPool()
	m.tlsConfig.RootCAs.AddCert(https.Certificate())
	if err := m.send(context.Background(), testNotification()); err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(strings.NewReader(<-got))
	if err != nil {
		t.Fatal(err)
	}
	if msg.Header.Get("Bcc") != "" || msg.Header.Get("Reply-To") != "<jose@example.com>" ||
		msg.Header.Get("Subject") != "New repair request: Tune-Ups & Engine Maintenance" {
		t.Errorf("headers: %v", msg.Header)
	}
	body, _ := io.ReadAll(quotedprintable.NewReader(msg.Body))
	for _, want := range []string{"Name: José Bcc: evil@example.com\r\n", "Phone: +19195550123", "Vehicle: 2018 Honda",
		"What's going on:\r\n  Grinds when I brake.\r\n  Phone: 555\r\n"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("body is missing %q:\n%s", want, body)
		}
	}
}

func TestSendRefusesPlaintext(t *testing.T) {
	port, got := fakeSMTP(t, nil)
	if err := testMailer(port).send(context.Background(), testNotification()); err == nil {
		t.Fatal("sent customer details without encryption")
	}
	if len(got) != 0 {
		t.Fatal("message reached the server")
	}
}

func TestSecureHeaders(t *testing.T) {
	handler := secureHeaders(routes(contact{"(919) 555-0100", "a@example.com"}, newLimiter(false), nil))
	for _, path := range []string{"/", "/request", "/site.css", "/missing"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		for _, name := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
			if w.Header().Get(name) == "" {
				t.Errorf("%s: missing %s", path, name)
			}
		}
	}
}

func TestDetailsValidation(t *testing.T) {
	for _, tc := range []struct {
		details, want string
		valid         bool
	}{
		{"", "", true},
		{"  \r\n ", "", true},
		{" line one\r\nline two ", "line one\nline two", true},
		{strings.Repeat("é", 1000), strings.Repeat("é", 1000), true},
		{strings.Repeat("x", 1001), strings.Repeat("x", 1001), false},
		{"bad\x00", "bad\x00", false},
	} {
		in := request{Details: tc.details}
		_, failed := in.validate()["details"]
		if failed == tc.valid || in.Details != tc.want {
			t.Errorf("%.20q: rejected %v, stored %.20q", tc.details, failed, in.Details)
		}
	}
}

func TestServicePages(t *testing.T) {
	handler := routes(contact{"(919) 555-0100", "a@example.com"}, newLimiter(false), nil)
	get := func(path string) (int, string) {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Code, html.UnescapeString(w.Body.String())
	}
	_, home := get("/")
	codes, slugs := map[string]bool{}, map[string]bool{}
	for _, s := range services {
		if codes[s.Code] || slugs[s.Slug] {
			t.Errorf("%s: duplicate code or slug", s.Name)
		}
		codes[s.Code], slugs[s.Slug] = true, true
		if !strings.Contains(home, `href="/services/`+s.Slug+`"`) {
			t.Errorf("homepage does not link to %s", s.Slug)
		}
		status, body := get("/services/" + s.Slug)
		if status != 200 {
			t.Errorf("%s: status %d", s.Slug, status)
		}
		want := append([]string{s.Name + " | ", s.Detail, `href="/request?service=` + s.Code + `"`}, s.Signs...)
		for _, item := range s.Included {
			want = append(want, item.Name, item.Detail)
		}
		for _, text := range want {
			if !strings.Contains(body, text) {
				t.Errorf("%s: missing %q", s.Slug, text)
			}
		}
		if _, form := get("/request?service=" + s.Code); !strings.Contains(form, `value="`+s.Code+`" selected`) {
			t.Errorf("%s is not preselected on the form", s.Code)
		}
	}
	if status, _ := get("/services/unknown"); status != 404 {
		t.Errorf("unknown service: status %d", status)
	}
}

func TestShutdownFinishesOpenRequests(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		io.WriteString(w, "saved")
	})}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	stopped, body := make(chan error, 1), make(chan string, 1)
	go func() { stopped <- serve(ctx, server, listener) }()
	go func() {
		res, err := http.Get("http://" + listener.Addr().String())
		if err != nil {
			body <- err.Error()
			return
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		body <- string(b)
	}()
	<-started
	stop()
	select {
	case err := <-stopped:
		t.Fatalf("stopped before the request finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if got := <-body; got != "saved" {
		t.Errorf("open request got %q", got)
	}
	if err := <-stopped; err != nil {
		t.Error(err)
	}
}

// TestNotificationQueue needs an empty, disposable database. OWNER runs the
// migration; WEB is the restricted role, which proves its grants are enough.
func TestNotificationQueue(t *testing.T) {
	ownerURL, webURL := os.Getenv("TEST_OWNER_DATABASE_URL"), os.Getenv("TEST_WEB_DATABASE_URL")
	if ownerURL == "" || webURL == "" {
		t.Skip("set TEST_OWNER_DATABASE_URL and TEST_WEB_DATABASE_URL")
	}
	ctx := context.Background()
	open := func(url string) *pgxpool.Pool {
		db, err := pgxpool.New(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		return db
	}
	owner, web := open(ownerURL), open(webURL)
	exec := func(sql string) {
		t.Helper()
		if _, err := owner.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}

	// Start from the original schema with one old request already saved.
	first, err := assets.ReadFile("migrations/001_initial.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(first))
	exec(`INSERT INTO repair_requests (submission_id, service_code, full_name, email, vehicle, city)
		VALUES (gen_random_uuid(), 'tune_up', 'Old', 'old@example.com', 'Car', 'Raleigh')`)
	for range 2 { // Running it twice must be harmless.
		if err := migrate(ctx, owner); err != nil {
			t.Fatal(err)
		}
	}

	var sent []string
	fail := true
	send := func(_ context.Context, n notification) error {
		if fail {
			return errors.New("mail server down")
		}
		sent = append(sent, n.FullName+": "+n.Details)
		return nil
	}
	if found, err := notifyNext(ctx, web, send); found || err != nil {
		t.Fatalf("old request should not be announced: %v %v", found, err)
	}
	in := request{"35ffc273-90df-44a9-a254-a375ecde7f95", "tune_up", "New", "new@example.com", "+19195550123", "Car", "Raleigh", "It clunks"}
	if _, created, err := saveRequest(ctx, web, in); !created || err != nil {
		t.Fatal(created, err)
	}
	// The same request is recognised; a changed description is not the same request.
	if _, created, err := saveRequest(ctx, web, in); created || err != nil {
		t.Fatalf("retry: %v %v", created, err)
	}
	changed := in
	changed.Details = "It squeaks"
	if _, _, err := saveRequest(ctx, web, changed); !errors.Is(err, errConflict) {
		t.Fatalf("changed details: %v", err)
	}
	if found, err := notifyNext(ctx, web, send); !found || err == nil {
		t.Fatalf("expected a failed send: %v %v", found, err)
	}
	fail = false
	if found, err := notifyNext(ctx, web, send); found || err != nil {
		t.Fatalf("retry should wait: %v %v", found, err)
	}
	// Repeating the migration must not mark the unsent request as handled.
	if err := migrate(ctx, owner); err != nil {
		t.Fatal(err)
	}
	exec("UPDATE repair_requests SET notify_after = now() WHERE notified_at IS NULL")
	// Stopping the server mid-send must still record the alert as sent.
	stopping, stop := context.WithCancel(ctx)
	sendThenStop := func(ctx context.Context, n notification) error { defer stop(); return send(ctx, n) }
	if found, err := notifyNext(stopping, web, sendThenStop); !found || err != nil {
		t.Fatalf("retry failed: %v %v", found, err)
	}
	exec("UPDATE repair_requests SET notify_after = now() WHERE notified_at IS NULL")
	if found, err := notifyNext(ctx, web, send); found || err != nil || len(sent) != 1 || sent[0] != "New: It clunks" {
		t.Fatalf("expected exactly one alert: %v %v %v", found, err, sent)
	}
	if _, err := web.Exec(ctx, "UPDATE repair_requests SET email = 'x@example.com'"); err == nil {
		t.Fatal("web role can change customer details")
	}

	// The database accepts every service the form offers.
	for i, item := range services {
		in.SubmissionID = fmt.Sprintf("35ffc273-90df-44a9-a254-a375ecde7f%02d", i)
		in.Service = item.Code
		if _, created, err := saveRequest(ctx, web, in); !created || err != nil {
			t.Errorf("%s: %v %v", item.Code, created, err)
		}
	}
}
