package mailer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"deepwrite/api/internal/config"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func testMailConfig() config.MailConfig {
	return config.MailConfig{
		Driver:      "log",
		FromAddress: "no-reply@deepwrite.local",
		FromName:    "DeepWrite 团队",
		Timeout:     3 * time.Second,
	}
}

// ---------------------------------------------------------------------------
// MIME construction
// ---------------------------------------------------------------------------

func decodeHeader(t *testing.T, raw string) string {
	t.Helper()
	dec := new(mime.WordDecoder)
	out, err := dec.DecodeHeader(raw)
	if err != nil {
		t.Fatalf("DecodeHeader(%q): %v", raw, err)
	}
	return out
}

func TestBuildMIMEMultipartAlternative(t *testing.T) {
	msg := Message{
		To:      []string{"student@university.edu", "teacher@university.edu"},
		Subject: "DeepWrite 登录验证码：请查收",
		Text:    "你好，\r\n\r\n验证码 123456，10 分钟内有效。请勿转发。\r\n",
		HTML:    "<!DOCTYPE html><html><body><p>你好，验证码 <b>123456</b></p></body></html>",
	}
	raw, err := buildMIME(msg, "no-reply@deepwrite.local", "DeepWrite 团队")
	if err != nil {
		t.Fatalf("buildMIME: %v", err)
	}

	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadMessage: %v\n%s", err, raw)
	}
	// Top-level headers.
	if from := decodeHeader(t, m.Header.Get("From")); from != "DeepWrite 团队 <no-reply@deepwrite.local>" {
		t.Fatalf("From = %q", from)
	}
	if subj := decodeHeader(t, m.Header.Get("Subject")); subj != msg.Subject {
		t.Fatalf("Subject = %q, want %q", subj, msg.Subject)
	}
	// Non-ASCII headers must be RFC 2047 encoded on the wire.
	if !strings.Contains(m.Header.Get("Subject"), "=?utf-8?") && !strings.Contains(m.Header.Get("Subject"), "=?UTF-8?") {
		t.Fatalf("subject header is not RFC 2047 encoded: %q", m.Header.Get("Subject"))
	}
	if !strings.Contains(m.Header.Get("From"), "=?") {
		t.Fatalf("From display name is not RFC 2047 encoded: %q", m.Header.Get("From"))
	}
	toHeader := m.Header.Get("To")
	for _, addr := range []string{"<student@university.edu>", "<teacher@university.edu>"} {
		if !strings.Contains(toHeader, addr) {
			t.Fatalf("To header %q missing %s", toHeader, addr)
		}
	}
	if m.Header.Get("MIME-Version") != "1.0" {
		t.Fatalf("MIME-Version = %q", m.Header.Get("MIME-Version"))
	}
	if _, err := time.Parse(time.RFC1123Z, m.Header.Get("Date")); err != nil {
		t.Fatalf("Date header %q is not RFC1123Z: %v", m.Header.Get("Date"), err)
	}
	if id := m.Header.Get("Message-ID"); !strings.HasPrefix(id, "<") || !strings.HasSuffix(id, ">") || !strings.Contains(id, "@") {
		t.Fatalf("Message-ID = %q", id)
	}
	mediaType, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" || params["boundary"] == "" {
		t.Fatalf("Content-Type = %q, %v", m.Header.Get("Content-Type"), err)
	}
	// A multipart entity must not declare base64 itself.
	top := raw[:bytes.Index(raw, []byte("\r\n\r\n"))]
	if bytes.Contains(top, []byte("Content-Transfer-Encoding")) {
		t.Fatalf("multipart top-level headers must not carry Content-Transfer-Encoding: %s", top)
	}

	// Parts: text/plain first, text/html second, both base64.
	mr := multipart.NewReader(m.Body, params["boundary"])
	var gotTypes []string
	var bodies []string
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("NextPart: %v", err)
		}
		ct := part.Header.Get("Content-Type")
		media, _, err := mime.ParseMediaType(ct)
		if err != nil {
			t.Fatalf("part Content-Type %q: %v", ct, err)
		}
		if part.Header.Get("Content-Transfer-Encoding") != "base64" {
			t.Fatalf("part %q CTE = %q, want base64", media, part.Header.Get("Content-Transfer-Encoding"))
		}
		rawPart, err := io.ReadAll(part)
		if err != nil {
			t.Fatalf("read part: %v", err)
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(rawPart), "\r\n", ""))
		if err != nil {
			t.Fatalf("base64 decode part %q: %v", media, err)
		}
		gotTypes = append(gotTypes, media)
		bodies = append(bodies, string(decoded))
	}
	if len(gotTypes) != 2 || gotTypes[0] != "text/plain" || gotTypes[1] != "text/html" {
		t.Fatalf("part types = %v, want [text/plain text/html]", gotTypes)
	}
	if bodies[0] != msg.Text {
		t.Fatalf("text part = %q, want %q", bodies[0], msg.Text)
	}
	if bodies[1] != msg.HTML {
		t.Fatalf("html part = %q, want %q", bodies[1], msg.HTML)
	}
}

func TestBuildMIMETextOnlyAndHeaderSanitization(t *testing.T) {
	msg := Message{
		To:      []string{"dev@university.edu"},
		Subject: "Hello\r\nBcc: evil@example.com",
		Text:    "plain text body",
	}
	raw, err := buildMIME(msg, "no-reply@deepwrite.local", "DeepWrite")
	if err != nil {
		t.Fatalf("buildMIME: %v", err)
	}
	if bytes.Contains(bytes.ToLower(raw), []byte("\r\nbcc:")) || bytes.Contains(bytes.ToLower(raw), []byte("\nbcc:")) {
		t.Fatalf("header injection via subject: %s", raw)
	}
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	if got := decodeHeader(t, m.Header.Get("Subject")); got != "Hello Bcc: evil@example.com" {
		t.Fatalf("sanitized subject = %q", got)
	}
	media, _, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || media != "text/plain" {
		t.Fatalf("text-only Content-Type = %q, %v", m.Header.Get("Content-Type"), err)
	}
	if m.Header.Get("Content-Transfer-Encoding") != "base64" {
		t.Fatalf("text-only CTE = %q", m.Header.Get("Content-Transfer-Encoding"))
	}
	body, _ := io.ReadAll(m.Body)
	decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(body), "\r\n", ""))
	if err != nil || string(decoded) != msg.Text {
		t.Fatalf("text-only body = %q, %v", decoded, err)
	}

	// HTML without text gets a generated plain-text fallback.
	raw, err = buildMIME(Message{To: []string{"a@example.com"}, Subject: "Hi", HTML: "<p>Hello <b>World</b></p>"}, "no-reply@deepwrite.local", "")
	if err != nil {
		t.Fatalf("buildMIME html-only: %v", err)
	}
	m, _ = mail.ReadMessage(bytes.NewReader(raw))
	media, params, _ := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if media != "multipart/alternative" {
		t.Fatalf("html-only media type = %q", media)
	}
	mr := multipart.NewReader(m.Body, params["boundary"])
	part, err := mr.NextPart()
	if err != nil {
		t.Fatalf("NextPart: %v", err)
	}
	rawPart, _ := io.ReadAll(part)
	fallback, _ := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(rawPart), "\r\n", ""))
	if !strings.Contains(string(fallback), "Hello") || !strings.Contains(string(fallback), "World") {
		t.Fatalf("plain-text fallback = %q", fallback)
	}
	part2, err := mr.NextPart()
	if err != nil {
		t.Fatalf("NextPart html: %v", err)
	}
	if ct := part2.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("second part type = %q", ct)
	}

	// Default subject when empty.
	raw, err = buildMIME(Message{To: []string{"a@example.com"}, Text: "x"}, "no-reply@deepwrite.local", "")
	if err != nil {
		t.Fatalf("buildMIME empty subject: %v", err)
	}
	m, _ = mail.ReadMessage(bytes.NewReader(raw))
	if got := decodeHeader(t, m.Header.Get("Subject")); got != "DeepWrite" {
		t.Fatalf("default subject = %q", got)
	}

	// Invalid input: empty recipients, malformed addresses, display-name
	// envelope addresses, newline injection in recipients, invalid sender.
	for _, bad := range []Message{
		{To: nil, Text: "x"},
		{To: []string{"not-an-email"}, Text: "x"},
		{To: []string{"Evil <evil@example.com>"}, Text: "x"},
		{To: []string{"a@example.com\r\nBcc: b@example.com"}, Text: "x"},
		{To: []string{"a@example.com", "bad"}, Text: "x"},
	} {
		if _, err := buildMIME(bad, "no-reply@deepwrite.local", "DeepWrite"); err == nil {
			t.Fatalf("buildMIME(%q) should fail", bad.To)
		}
	}
	for _, badFrom := range []string{"", "not-an-email", "Name <no-reply@deepwrite.local>", "no-reply@deepwrite.local\r\nBcc: x@y.z"} {
		if _, err := buildMIME(Message{To: []string{"a@example.com"}, Text: "x"}, badFrom, "DeepWrite"); err == nil {
			t.Fatalf("buildMIME with sender %q should fail", badFrom)
		}
	}
}

// ---------------------------------------------------------------------------
// constructor
// ---------------------------------------------------------------------------

func TestNewSelectsAndValidatesDrivers(t *testing.T) {
	logger := discardLogger()
	if m, err := New(config.MailConfig{Driver: "log"}, logger); err != nil || m.Name() != "log" {
		t.Fatalf("New(log) = %v, %v", m, err)
	}
	if m, err := New(config.MailConfig{Driver: " LOG "}, logger); err != nil || m.Name() != "log" {
		t.Fatalf("New(LOG) = %v, %v", m, err)
	}
	if m, err := New(config.MailConfig{}, logger); err != nil || m.Name() != "log" {
		t.Fatalf("New(empty driver) = %v, %v", m, err)
	}

	// Unsupported driver.
	if _, err := New(config.MailConfig{Driver: "carrier-pigeon"}, logger); err == nil {
		t.Fatalf("unsupported driver should error")
	}

	// SMTP: missing host -> ErrNotConfigured; invalid TLS / sender errors.
	if _, err := New(config.MailConfig{Driver: "smtp"}, logger); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("smtp without host = %v, want ErrNotConfigured", err)
	}
	if _, err := New(config.MailConfig{Driver: "smtp", SMTPHost: "smtp.example.com", SMTPTLS: "bogus", FromAddress: "no-reply@deepwrite.local"}, logger); err == nil {
		t.Fatalf("smtp with bogus TLS mode should error")
	}
	if _, err := New(config.MailConfig{Driver: "smtp", SMTPHost: "smtp.example.com", FromAddress: "not-an-email"}, logger); err == nil {
		t.Fatalf("smtp with invalid sender should error")
	}
	// A valid SMTP config constructs without dialing.
	m, err := New(config.MailConfig{
		Driver: "smtp", SMTPHost: "smtp.example.com", SMTPPort: 2525, SMTPTLS: "starttls",
		SMTPUsername: "user", SMTPPassword: "pass", FromAddress: "no-reply@deepwrite.local", FromName: "DeepWrite", Timeout: 2 * time.Second,
	}, logger)
	if err != nil || m.Name() != "smtp" {
		t.Fatalf("New(smtp) = %v, %v", m, err)
	}
	sm, ok := m.(*SMTPMailer)
	if !ok || sm.host != "smtp.example.com" || sm.port != 2525 || sm.tlsMode != "starttls" || sm.username != "user" || sm.timeout != 2*time.Second {
		t.Fatalf("SMTPMailer fields = %+v", m)
	}
	// Default port / timeout when omitted.
	m, err = New(config.MailConfig{Driver: "smtp", SMTPHost: "smtp.example.com", FromAddress: "no-reply@deepwrite.local"}, logger)
	if err != nil {
		t.Fatalf("New(smtp defaults): %v", err)
	}
	if sm := m.(*SMTPMailer); sm.port != 25 || sm.timeout != defaultTimeout || sm.tlsMode != "none" {
		t.Fatalf("smtp defaults = %+v", sm)
	}

	// Resend: missing key -> ErrNotConfigured; valid key builds a client.
	if _, err := New(config.MailConfig{Driver: "resend"}, logger); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("resend without key = %v, want ErrNotConfigured", err)
	}
	if _, err := New(config.MailConfig{Driver: "resend", ResendAPIKey: "re_test", FromAddress: "bad"}, logger); err == nil {
		t.Fatalf("resend with invalid sender should error")
	}
	m, err = New(config.MailConfig{Driver: "resend", ResendAPIKey: "re_test", FromAddress: "no-reply@deepwrite.local", FromName: "DeepWrite"}, logger)
	if err != nil || m.Name() != "resend" {
		t.Fatalf("New(resend) = %v, %v", m, err)
	}
	rm := m.(*ResendMailer)
	if rm.endpoint != resendDefaultEndpoint || rm.apiKey != "re_test" || rm.client.Timeout != defaultTimeout {
		t.Fatalf("ResendMailer fields = endpoint %q timeout %v", rm.endpoint, rm.client.Timeout)
	}
	if !strings.Contains(rm.from, "no-reply@deepwrite.local") {
		t.Fatalf("resend from = %q", rm.from)
	}
}

// ---------------------------------------------------------------------------
// log driver
// ---------------------------------------------------------------------------

func TestLogMailerLogsAtInfoAndNeverHTML(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	m, err := New(config.MailConfig{Driver: "log"}, logger)
	if err != nil {
		t.Fatalf("New(log): %v", err)
	}
	ctx := context.Background()
	msg := Message{
		To:      []string{"dev@university.edu"},
		Subject: "DeepWrite 登录验证码",
		Text:    "验证码 123456，10 分钟内有效。请勿转发。",
		HTML:    "<html><body><b>SECRET-HTML-MARKER</b></body></html>",
	}
	if err := m.Send(ctx, msg); err != nil {
		t.Fatalf("Send: %v", err)
	}
	var line map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &line); err != nil {
		t.Fatalf("log output is not JSON: %v (%s)", err, buf.String())
	}
	if line["level"] != "INFO" {
		t.Fatalf("log level = %v, want INFO", line["level"])
	}
	if line["text"] != msg.Text || line["subject"] != msg.Subject {
		t.Fatalf("log line = %v", line)
	}
	to, ok := line["to"].([]any)
	if !ok || len(to) != 1 || to[0] != "dev@university.edu" {
		t.Fatalf("log to = %v", line["to"])
	}
	if _, has := line["html"]; has {
		t.Fatalf("log driver must not log HTML")
	}
	if strings.Contains(buf.String(), "SECRET-HTML-MARKER") {
		t.Fatalf("log output leaked the HTML body")
	}

	// Invalid recipients and cancelled contexts are errors.
	if err := m.Send(ctx, Message{To: nil, Text: "x"}); err == nil {
		t.Fatalf("Send with no recipients should fail")
	}
	if err := m.Send(ctx, Message{To: []string{"bad"}, Text: "x"}); err == nil {
		t.Fatalf("Send with invalid recipient should fail")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := m.Send(cctx, Message{To: []string{"dev@university.edu"}, Text: "x"}); err == nil {
		t.Fatalf("Send with cancelled context should fail")
	}
}

// ---------------------------------------------------------------------------
// resend driver (httptest, no external network)
// ---------------------------------------------------------------------------

type resendCapture struct {
	mu     sync.Mutex
	method string
	path   string
	auth   string
	ctype  string
	ua     string
	body   map[string]any
	hits   atomic.Int32
}

func (c *resendCapture) snapshot() (method, path, auth, ctype, ua string, body map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.method, c.path, c.auth, c.ctype, c.ua, c.body
}

func TestResendMailerSuccessAndErrors(t *testing.T) {
	cap := &resendCapture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cap.hits.Add(1)
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		cap.mu.Lock()
		cap.method = r.Method
		cap.path = r.URL.Path
		cap.auth = r.Header.Get("Authorization")
		cap.ctype = r.Header.Get("Content-Type")
		cap.ua = r.Header.Get("User-Agent")
		cap.body = body
		cap.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"email_123"}`))
		case "/fail":
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"statusCode":422,"name":"validation_error","message":"Invalid ` + "`from`" + ` field"}`))
		case "/plainfail":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("upstream exploded: internal detail"))
		case "/slow":
			time.Sleep(300 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"email_slow"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	baseCfg := testMailConfig()
	baseCfg.Driver = "resend"
	baseCfg.ResendAPIKey = "re_secret_test_key"
	msg := Message{
		To:      []string{"student@university.edu"},
		Subject: "DeepWrite 登录验证码",
		Text:    "验证码 123456",
		HTML:    "<b>123456</b>",
	}

	// Success: payload + headers.
	m, err := newResendMailer(baseCfg, 2*time.Second, srv.URL+"/ok")
	if err != nil {
		t.Fatalf("newResendMailer: %v", err)
	}
	if err := m.Send(context.Background(), msg); err != nil {
		t.Fatalf("Send: %v", err)
	}
	method, path, auth, ctype, ua, body := cap.snapshot()
	if method != http.MethodPost || path != "/ok" {
		t.Fatalf("request = %s %s", method, path)
	}
	if auth != "Bearer re_secret_test_key" {
		t.Fatalf("Authorization = %q", auth)
	}
	if !strings.HasPrefix(ctype, "application/json") {
		t.Fatalf("Content-Type = %q", ctype)
	}
	if !strings.HasPrefix(ua, "DeepWrite/") {
		t.Fatalf("User-Agent = %q", ua)
	}
	if from, _ := body["from"].(string); !strings.Contains(from, "no-reply@deepwrite.local") || !strings.Contains(from, "DeepWrite") {
		t.Fatalf("from = %v", body["from"])
	}
	to, _ := body["to"].([]any)
	if len(to) != 1 || to[0] != "student@university.edu" {
		t.Fatalf("to = %v", body["to"])
	}
	if body["subject"] != msg.Subject || body["text"] != msg.Text || body["html"] != msg.HTML {
		t.Fatalf("payload = %v", body)
	}

	// API error: sanitized message includes status/name, never the API key.
	m, _ = newResendMailer(baseCfg, 2*time.Second, srv.URL+"/fail")
	err = m.Send(context.Background(), msg)
	if err == nil {
		t.Fatalf("422 should fail")
	}
	if !strings.Contains(err.Error(), "422") || !strings.Contains(err.Error(), "validation_error") || !strings.Contains(err.Error(), "Invalid") {
		t.Fatalf("422 error = %v", err)
	}
	if strings.Contains(err.Error(), "re_secret_test_key") {
		t.Fatalf("error leaked the API key: %v", err)
	}
	// Non-JSON error body: status + truncated text, still no key.
	m, _ = newResendMailer(baseCfg, 2*time.Second, srv.URL+"/plainfail")
	err = m.Send(context.Background(), msg)
	if err == nil || !strings.Contains(err.Error(), "500") || !strings.Contains(err.Error(), "upstream exploded") {
		t.Fatalf("plain 500 error = %v", err)
	}
	if strings.Contains(err.Error(), "re_secret_test_key") {
		t.Fatalf("error leaked the API key: %v", err)
	}

	// Timeout is enforced by the HTTP client.
	m, _ = newResendMailer(baseCfg, 30*time.Millisecond, srv.URL+"/slow")
	start := time.Now()
	err = m.Send(context.Background(), msg)
	if err == nil {
		t.Fatalf("slow endpoint should time out")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("timeout took too long: %v", elapsed)
	}
	if strings.Contains(err.Error(), "re_secret_test_key") {
		t.Fatalf("timeout error leaked the API key: %v", err)
	}

	// Cancelled context fails before/while sending.
	m, _ = newResendMailer(baseCfg, 2*time.Second, srv.URL+"/ok")
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := m.Send(cctx, msg); err == nil {
		t.Fatalf("cancelled context should fail")
	}
	// Invalid recipient is rejected locally (no HTTP request).
	before := cap.hits.Load()
	if err := m.Send(context.Background(), Message{To: []string{"not-an-email"}, Subject: "x", Text: "x"}); err == nil {
		t.Fatalf("invalid recipient should fail")
	}
	if cap.hits.Load() != before {
		t.Fatalf("invalid recipient still hit the HTTP endpoint")
	}
}

// ---------------------------------------------------------------------------
// SMTP driver against an in-process fake SMTP server
// ---------------------------------------------------------------------------

type fakeSMTP struct {
	ln         net.Listener
	msgs       chan string
	mails      chan string
	rcpts      chan string
	auths      chan string
	rejectRcpt atomic.Bool
}

func newFakeSMTP(t *testing.T) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("fake SMTP listen: %v", err)
	}
	f := &fakeSMTP{
		ln:    ln,
		msgs:  make(chan string, 8),
		mails: make(chan string, 8),
		rcpts: make(chan string, 8),
		auths: make(chan string, 8),
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.handle(conn)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return f
}

func (f *fakeSMTP) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *fakeSMTP) handle(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)
	write := func(line string) {
		_, _ = w.WriteString(line + "\r\n")
		_ = w.Flush()
	}
	write("220 fake ESMTP DeepWrite test")
	inData := false
	var data strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if inData {
			if line == "." {
				inData = false
				f.msgs <- data.String()
				data.Reset()
				write("250 2.0.0 OK queued")
				continue
			}
			data.WriteString(line)
			data.WriteString("\r\n")
			continue
		}
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"):
			write("250-fake")
			write("250 AUTH PLAIN")
		case strings.HasPrefix(upper, "HELO"):
			write("250 fake")
		case strings.HasPrefix(upper, "AUTH PLAIN"):
			f.auths <- line
			write("235 2.7.0 Authentication successful")
		case strings.HasPrefix(upper, "MAIL FROM"):
			f.mails <- line
			write("250 2.1.0 OK")
		case strings.HasPrefix(upper, "RCPT TO"):
			f.rcpts <- line
			if f.rejectRcpt.Load() {
				write("550 5.1.1 No such user here")
			} else {
				write("250 2.1.5 OK")
			}
		case strings.HasPrefix(upper, "DATA"):
			inData = true
			write("354 End data with <CR><LF>.<CR><LF>")
		case strings.HasPrefix(upper, "QUIT"):
			write("221 2.0.0 Bye")
			return
		default:
			write("250 OK")
		}
	}
}

func recvLine(t *testing.T, ch chan string, what string) string {
	t.Helper()
	select {
	case s := <-ch:
		return s
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for fake SMTP %s", what)
		return ""
	}
}

func smtpConfig(f *fakeSMTP) config.MailConfig {
	cfg := testMailConfig()
	cfg.Driver = "smtp"
	cfg.SMTPHost = "127.0.0.1"
	cfg.SMTPPort = f.port()
	cfg.SMTPTLS = "none"
	return cfg
}

func TestSMTPMailerSendsMessage(t *testing.T) {
	f := newFakeSMTP(t)
	m, err := New(smtpConfig(f), discardLogger())
	if err != nil {
		t.Fatalf("New(smtp): %v", err)
	}
	msg := Message{
		To:      []string{"student@university.edu", "teacher@university.edu"},
		Subject: "DeepWrite 登录验证码",
		Text:    "验证码 123456，10 分钟内有效。请勿转发。",
		HTML:    "<html><body><p>验证码 <b>123456</b></p></body></html>",
	}
	if err := m.Send(context.Background(), msg); err != nil {
		t.Fatalf("Send: %v", err)
	}

	// Envelope.
	if got := recvLine(t, f.mails, "MAIL FROM"); !strings.Contains(strings.ToUpper(got), "MAIL FROM:<NO-REPLY@DEEPWRITE.LOCAL>") {
		t.Fatalf("MAIL FROM = %q", got)
	}
	rcpt1 := recvLine(t, f.rcpts, "RCPT TO 1")
	rcpt2 := recvLine(t, f.rcpts, "RCPT TO 2")
	for _, want := range []string{"<student@university.edu>", "<teacher@university.edu>"} {
		if !strings.Contains(rcpt1, want) && !strings.Contains(rcpt2, want) {
			t.Fatalf("RCPT TO lines %q / %q missing %s", rcpt1, rcpt2, want)
		}
	}

	// Message: proper MIME, both alternatives, encoded headers.
	raw := recvLine(t, f.msgs, "DATA")
	mh, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("read SMTP message: %v\n%s", err, raw)
	}
	if from := decodeHeader(t, mh.Header.Get("From")); from != "DeepWrite 团队 <no-reply@deepwrite.local>" {
		t.Fatalf("SMTP From = %q", from)
	}
	if subj := decodeHeader(t, mh.Header.Get("Subject")); subj != msg.Subject {
		t.Fatalf("SMTP Subject = %q", subj)
	}
	media, params, err := mime.ParseMediaType(mh.Header.Get("Content-Type"))
	if err != nil || media != "multipart/alternative" {
		t.Fatalf("SMTP Content-Type = %q, %v", mh.Header.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(mh.Body, params["boundary"])
	var parts []string
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("SMTP multipart: %v", err)
		}
		rawPart, _ := io.ReadAll(p)
		decoded, derr := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(rawPart), "\r\n", ""))
		if derr != nil {
			t.Fatalf("SMTP part base64: %v", derr)
		}
		parts = append(parts, string(decoded))
	}
	if len(parts) != 2 || parts[0] != msg.Text || parts[1] != msg.HTML {
		t.Fatalf("SMTP parts = %#v", parts)
	}
}

func TestSMTPMailerAuthenticatesWhenConfigured(t *testing.T) {
	f := newFakeSMTP(t)
	cfg := smtpConfig(f)
	cfg.SMTPUsername = "smtp-user"
	cfg.SMTPPassword = "smtp-pass"
	m, err := New(cfg, discardLogger())
	if err != nil {
		t.Fatalf("New(smtp auth): %v", err)
	}
	if err := m.Send(context.Background(), Message{To: []string{"student@university.edu"}, Subject: "Login code", Text: "123456"}); err != nil {
		t.Fatalf("Send with auth: %v", err)
	}
	authLine := recvLine(t, f.auths, "AUTH")
	want := base64.StdEncoding.EncodeToString([]byte("\x00smtp-user\x00smtp-pass"))
	if !strings.Contains(authLine, "AUTH PLAIN") || !strings.Contains(authLine, want) {
		t.Fatalf("AUTH line = %q, want PLAIN with encoded credentials", authLine)
	}
	recvLine(t, f.msgs, "DATA")

	// Starting a conversation with credentials but no AUTH support fails clearly.
	f2 := newFakeSMTPNoAuth(t)
	cfg2 := smtpConfig(f2)
	cfg2.SMTPUsername = "smtp-user"
	cfg2.SMTPPassword = "smtp-pass"
	m2, err := New(cfg2, discardLogger())
	if err != nil {
		t.Fatalf("New(smtp noauth): %v", err)
	}
	err = m2.Send(context.Background(), Message{To: []string{"student@university.edu"}, Subject: "x", Text: "x"})
	if err == nil || !strings.Contains(err.Error(), "AUTH") {
		t.Fatalf("missing AUTH support error = %v", err)
	}
}

// newFakeSMTPNoAuth is a tiny server that advertises no AUTH extension.
func newFakeSMTPNoAuth(t *testing.T) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	f := &fakeSMTP{ln: ln, msgs: make(chan string, 8), mails: make(chan string, 8), rcpts: make(chan string, 8), auths: make(chan string, 8)}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				r := bufio.NewReader(conn)
				w := bufio.NewWriter(conn)
				write := func(line string) { _, _ = w.WriteString(line + "\r\n"); _ = w.Flush() }
				write("220 fake ESMTP")
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					upper := strings.ToUpper(strings.TrimSpace(line))
					switch {
					case strings.HasPrefix(upper, "EHLO"):
						write("250 fake")
					case strings.HasPrefix(upper, "QUIT"):
						write("221 Bye")
						return
					default:
						write("250 OK")
					}
				}
			}(conn)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return f
}

func TestSMTPMailerErrors(t *testing.T) {
	// RCPT rejection surfaces as an error and never sends DATA.
	f := newFakeSMTP(t)
	f.rejectRcpt.Store(true)
	m, err := New(smtpConfig(f), discardLogger())
	if err != nil {
		t.Fatalf("New(smtp): %v", err)
	}
	err = m.Send(context.Background(), Message{To: []string{"student@university.edu"}, Subject: "x", Text: "x"})
	if err == nil || !strings.Contains(err.Error(), "RCPT") {
		t.Fatalf("RCPT rejection error = %v", err)
	}
	select {
	case <-f.msgs:
		t.Fatalf("DATA must not be sent after RCPT rejection")
	default:
	}

	// STARTTLS against a server that does not advertise it fails clearly.
	cfg := smtpConfig(f)
	cfg.SMTPTLS = "starttls"
	m, err = New(cfg, discardLogger())
	if err != nil {
		t.Fatalf("New(smtp starttls): %v", err)
	}
	err = m.Send(context.Background(), Message{To: []string{"student@university.edu"}, Subject: "x", Text: "x"})
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("STARTTLS error = %v", err)
	}

	// Cancelled context fails immediately without dialing.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := m.Send(cctx, Message{To: []string{"student@university.edu"}, Subject: "x", Text: "x"}); err == nil {
		t.Fatalf("cancelled context should fail")
	}

	// Invalid recipient fails locally.
	if err := m.Send(context.Background(), Message{To: []string{"bad"}, Subject: "x", Text: "x"}); err == nil {
		t.Fatalf("invalid recipient should fail")
	}

	// Unreachable server fails with a bounded timeout (port 1 is not listening).
	cfg = smtpConfig(f)
	cfg.SMTPPort = 1
	cfg.Timeout = 300 * time.Millisecond
	m, err = New(cfg, discardLogger())
	if err != nil {
		t.Fatalf("New(smtp unreachable): %v", err)
	}
	start := time.Now()
	if err := m.Send(context.Background(), Message{To: []string{"student@university.edu"}, Subject: "x", Text: "x"}); err == nil {
		t.Fatalf("unreachable SMTP server should fail")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("unreachable SMTP dial took too long: %v", elapsed)
	}
}
