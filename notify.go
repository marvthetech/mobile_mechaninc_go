package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	notifyPoll    = 30 * time.Second // How often to look for unsent alerts.
	notifyTimeout = 30 * time.Second // Limit for one email. Must stay under the first retry delay.
)

type mailer struct {
	host, port, username, password string
	from, to                       *mail.Address
	tlsConfig                      *tls.Config
	allowPlaintext                 bool // Only for a mail relay on this machine.
}

// loadMailer reads the notification settings. It returns nil when alerts are
// deliberately off, and an error when they are incomplete, so that a
// misconfigured server cannot quietly collect requests nobody sees.
func loadMailer(businessEmail string) (*mailer, error) {
	switch mode := env("NOTIFICATIONS", "email"); mode {
	case "off":
		return nil, nil
	case "email":
	default:
		return nil, fmt.Errorf("NOTIFICATIONS must be email or off, not %q", mode)
	}
	m := &mailer{
		host: env("SMTP_HOST", ""), port: env("SMTP_PORT", "587"),
		username: env("SMTP_USERNAME", ""), password: env("SMTP_PASSWORD", ""),
	}
	if m.host == "" {
		return nil, errors.New("set SMTP_HOST, or NOTIFICATIONS=off for local development")
	}
	if port, err := strconv.Atoi(m.port); err != nil || port < 1 || port > 65535 {
		return nil, errors.New("SMTP_PORT must be a port number")
	}
	if (m.username == "") != (m.password == "") {
		return nil, errors.New("set both SMTP_USERNAME and SMTP_PASSWORD, or neither")
	}
	var err error
	if m.from, err = mail.ParseAddress(env("SMTP_FROM", "")); err != nil {
		return nil, errors.New("SMTP_FROM must be an email address")
	}
	if m.to, err = mail.ParseAddress(env("NOTIFY_EMAIL", businessEmail)); err != nil {
		return nil, errors.New("NOTIFY_EMAIL must be an email address")
	}
	m.tlsConfig = &tls.Config{ServerName: m.host}
	m.allowPlaintext = m.host == "localhost" || m.host == "127.0.0.1" || m.host == "::1"
	return m, nil
}

type notification struct {
	receipt
	request
}

// message builds the email. Customer text appears only in the encoded body and
// in a formatted Reply-To address, so it cannot add headers.
func (m *mailer) message(n notification, now time.Time) ([]byte, error) {
	oneLine := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	_, domain, _ := strings.Cut(m.from.Address, "@")
	var out bytes.Buffer
	for _, h := range [][2]string{
		{"From", m.from.String()},
		{"To", m.to.String()},
		{"Reply-To", (&mail.Address{Address: n.Email}).String()},
		{"Subject", "New repair request: " + serviceName(n.Service)},
		{"Date", now.Format(time.RFC1123Z)},
		// A stable ID lets mail apps recognise a repeated alert.
		{"Message-ID", "<" + n.ID + "@" + domain + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
	} {
		fmt.Fprintf(&out, "%s: %s\r\n", h[0], h[1])
	}
	out.WriteString("\r\n")
	details := n.Details
	if details == "" {
		details = "(left blank)"
	}
	// Indent every line so the customer's text cannot pass for our own fields.
	details = "  " + strings.ReplaceAll(details, "\n", "\r\n  ")
	body := quotedprintable.NewWriter(&out)
	fmt.Fprintf(body, "A new service request was submitted on the website.\r\n\r\n"+
		"Service: %s\r\nVehicle: %s\r\nCity: %s\r\n\r\nWhat's going on:\r\n%s\r\n\r\nName: %s\r\nPhone: %s\r\nEmail: %s\r\n\r\n"+
		"Received: %s\r\nReference: %s\r\n\r\nReply to this email to answer the customer.\r\n",
		serviceName(n.Service), oneLine(n.Vehicle), oneLine(n.City), details, oneLine(n.FullName),
		n.Phone, n.Email, n.CreatedAt.UTC().Format("Mon, 2 Jan 2006 15:04 UTC"), n.ID)
	if err := body.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// send delivers one alert. Customer details never cross the network unencrypted.
func (m *mailer) send(ctx context.Context, n notification) error {
	msg, err := m.message(n, time.Now())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, notifyTimeout)
	defer cancel()
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort(m.host, m.port))
	if err != nil {
		return err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	if m.port == "465" {
		conn = tls.Client(conn, m.tlsConfig)
	}
	client, err := smtp.NewClient(conn, m.host)
	if err != nil {
		return err
	}
	defer client.Close()
	if m.port != "465" {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(m.tlsConfig); err != nil {
				return err
			}
		} else if !m.allowPlaintext {
			return errors.New("mail server does not offer encryption")
		}
	}
	if m.username != "" {
		if err := client.Auth(smtp.PlainAuth("", m.username, m.password, m.host)); err != nil {
			return err
		}
	}
	if err := client.Mail(m.from.Address); err != nil {
		return err
	}
	if err := client.Rcpt(m.to.Address); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	// The server has accepted the message, so a failed goodbye is harmless.
	_ = client.Quit()
	return nil
}

// notifyNext sends the most overdue alert and reports whether one was found.
//
// Claiming a row first moves its next attempt into the future (1 minute,
// doubling to 1 hour). If sending fails or the process stops, the row becomes
// due again. A crash just after sending can therefore repeat an alert, but a
// saved request is never dropped.
func notifyNext(ctx context.Context, db *pgxpool.Pool, send func(context.Context, notification) error) (bool, error) {
	claimCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var n notification
	err := db.QueryRow(claimCtx, `
		UPDATE public.repair_requests
		SET notify_attempts = notify_attempts + 1,
		    notify_after = clock_timestamp() + LEAST(60, power(2, LEAST(notify_attempts, 6))) * interval '1 minute'
		WHERE id = (
			SELECT id FROM public.repair_requests
			WHERE notified_at IS NULL AND notify_after <= clock_timestamp()
			ORDER BY notify_after LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id::text, created_at, service_code::text, full_name, email, COALESCE(phone, ''), vehicle, city, details`,
	).Scan(&n.ID, &n.CreatedAt, &n.Service, &n.FullName, &n.Email, &n.Phone, &n.Vehicle, &n.City, &n.Details)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim alert: %w", err)
	}
	if err := send(ctx, n); err != nil {
		return true, fmt.Errorf("send alert for request %s: %w", n.ID, err)
	}
	// Record the result even if the server is stopping, or the alert would repeat.
	doneCtx, cancelDone := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelDone()
	if _, err := db.Exec(doneCtx, `UPDATE public.repair_requests
		SET notified_at = clock_timestamp() WHERE id = $1::text::uuid`, n.ID); err != nil {
		return true, fmt.Errorf("record alert for request %s: %w", n.ID, err)
	}
	return true, nil
}

// notifyLoop runs for the life of the server. A new request wakes it at once;
// polling picks up retries and anything left from before a restart.
func notifyLoop(ctx context.Context, db *pgxpool.Pool, m *mailer, wake <-chan struct{}) {
	ticker := time.NewTicker(notifyPoll)
	defer ticker.Stop()
	for {
		for ctx.Err() == nil {
			found, err := notifyNext(ctx, db, m.send)
			if err != nil {
				log.Printf("Notification failed, will retry: %v", err)
			}
			// After a failure, pause instead of hammering the mail server.
			if err != nil || !found {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-ticker.C:
		}
	}
}
