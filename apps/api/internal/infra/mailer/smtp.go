package mailer

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"deepwrite/api/internal/config"
)

// SMTPMailer delivers mail over SMTP with optional STARTTLS/implicit TLS and
// optional PLAIN authentication. It is deliberately dependency-free (net/smtp
// plus a hand-built MIME message) so it works with Mailpit, university relays
// and SES SMTP alike.
type SMTPMailer struct {
	host      string
	port      int
	username  string
	password  string
	tlsMode   string // none | starttls | ssl
	from      string
	fromName  string
	timeout   time.Duration
	esmtpHost string
}

func newSMTPMailer(cfg config.MailConfig, timeout time.Duration) (Mailer, error) {
	host := strings.TrimSpace(cfg.SMTPHost)
	if host == "" {
		return nil, fmt.Errorf("mailer: smtp: SMTP_HOST is not configured: %w", ErrNotConfigured)
	}
	port := cfg.SMTPPort
	if port <= 0 {
		port = 25
	}
	mode := strings.ToLower(strings.TrimSpace(cfg.SMTPTLS))
	if mode == "" {
		mode = "none"
	}
	switch mode {
	case "none", "starttls", "ssl":
	default:
		return nil, fmt.Errorf("mailer: smtp: unsupported SMTP_TLS mode %q", cfg.SMTPTLS)
	}
	if _, err := parseAddress(strings.TrimSpace(cfg.FromAddress)); err != nil {
		return nil, fmt.Errorf("mailer: smtp: invalid sender address: %w", err)
	}
	return &SMTPMailer{
		host:      host,
		port:      port,
		username:  cfg.SMTPUsername,
		password:  cfg.SMTPPassword,
		tlsMode:   mode,
		from:      strings.TrimSpace(cfg.FromAddress),
		fromName:  cfg.FromName,
		timeout:   timeout,
		esmtpHost: host,
	}, nil
}

// Name identifies the driver.
func (m *SMTPMailer) Name() string { return "smtp" }

// Send dials the configured server and submits one message. The request
// context and the configured timeout bound the whole SMTP conversation; if
// the context is cancelled the connection is closed so blocked I/O unblocks.
func (m *SMTPMailer) Send(ctx context.Context, msg Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	to, err := validateRecipients(msg.To)
	if err != nil {
		return err
	}
	raw, err := buildMIME(msg, m.from, m.fromName)
	if err != nil {
		return err
	}
	fromAddr, err := parseAddress(m.from)
	if err != nil {
		return fmt.Errorf("mailer: smtp: invalid sender address: %w", err)
	}

	deadline := time.Now().Add(m.timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	addr := net.JoinHostPort(m.host, strconv.Itoa(m.port))
	dialer := &net.Dialer{Timeout: m.timeout}
	tlsCfg := &tls.Config{ServerName: m.host, MinVersion: tls.VersionTLS12}

	var conn net.Conn
	if m.tlsMode == "ssl" {
		td := &tls.Dialer{NetDialer: dialer, Config: tlsCfg}
		conn, err = td.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("mailer: smtp: %w", ctx.Err())
		}
		return fmt.Errorf("mailer: smtp: dial %s: %w", addr, err)
	}
	// Abort blocked I/O if the caller cancels while we are talking SMTP.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return fmt.Errorf("mailer: smtp: set deadline: %w", err)
	}

	c, err := smtp.NewClient(conn, m.esmtpHost)
	if err != nil {
		return fmt.Errorf("mailer: smtp: greeting: %w", err)
	}
	defer c.Close()

	if m.tlsMode == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("mailer: smtp: server does not support STARTTLS")
		}
		if err := c.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("mailer: smtp: starttls: %w", err)
		}
	}
	if m.username != "" {
		if ok, _ := c.Extension("AUTH"); !ok {
			return errors.New("mailer: smtp: server does not support AUTH")
		}
		auth := smtp.PlainAuth("", m.username, m.password, m.host)
		if err := c.Auth(auth); err != nil {
			// Do not wrap the password or raw credentials into the error.
			return fmt.Errorf("mailer: smtp: authentication failed: %w", err)
		}
	}
	if err := c.Mail(fromAddr); err != nil {
		return fmt.Errorf("mailer: smtp: MAIL FROM: %w", err)
	}
	for _, rcpt := range to {
		if err := c.Rcpt(rcpt); err != nil {
			return fmt.Errorf("mailer: smtp: RCPT TO: %w", err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("mailer: smtp: DATA: %w", err)
	}
	if _, err := w.Write(raw); err != nil {
		_ = w.Close()
		return fmt.Errorf("mailer: smtp: write body: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("mailer: smtp: finish body: %w", err)
	}
	if err := c.Quit(); err != nil {
		// The message was accepted if QUIT fails; treat it as delivered.
		return nil
	}
	return nil
}

var _ Mailer = (*SMTPMailer)(nil)
