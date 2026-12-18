package mailer

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/textproto"
	"strings"
	"time"
)

// parseAddress parses a single email address and returns its canonical form.
// It rejects display-name forms and anything containing control characters so
// it is safe for envelope (SMTP MAIL FROM/RCPT TO) use.
func parseAddress(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("empty address")
	}
	if strings.ContainsAny(raw, "\r\n") {
		return "", fmt.Errorf("address contains a newline")
	}
	addr, err := mail.ParseAddress(raw)
	if err != nil {
		return "", err
	}
	if addr.Name != "" {
		return "", fmt.Errorf("address must not include a display name")
	}
	return addr.Address, nil
}

// formatFrom renders "DeepWrite <no-reply@example.com>" with RFC 2047 encoding
// and quoting handled by net/mail when the display name is non-ASCII.
func formatFrom(fromAddress, fromName string) (string, error) {
	addr, err := parseAddress(strings.TrimSpace(fromAddress))
	if err != nil {
		return "", fmt.Errorf("mailer: invalid sender address: %w", err)
	}
	name := singleLine(fromName)
	if name == "" {
		return addr, nil
	}
	return (&mail.Address{Name: name, Address: addr}).String(), nil
}

func formatRecipients(addrs []string) string {
	parts := make([]string, 0, len(addrs))
	for _, a := range addrs {
		parts = append(parts, (&mail.Address{Address: a}).String())
	}
	return strings.Join(parts, ", ")
}

func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand failure is practically impossible; fall back to a time
		// based value so message construction still yields a unique id.
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// base64Lines encodes body as base64 wrapped at 76 characters per line. Using
// base64 keeps us clear of SMTP dot-stuffing and 8-bit transport issues.
func base64Lines(body string) string {
	enc := base64.StdEncoding.EncodeToString([]byte(body))
	var b strings.Builder
	b.Grow(len(enc) + len(enc)/76*2 + 2)
	for len(enc) > 76 {
		b.WriteString(enc[:76])
		b.WriteString("\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc)
	b.WriteString("\r\n")
	return b.String()
}

// buildMIME renders a complete RFC 5322 message. When HTML is non-empty the
// message is multipart/alternative with text/plain first (clients prefer the
// last supported alternative), otherwise it is a single text/plain part.
// Header values are encoded with RFC 2047 when needed; every header is forced
// onto a single line to prevent injection.
func buildMIME(msg Message, fromAddress, fromName string) ([]byte, error) {
	from, err := formatFrom(fromAddress, fromName)
	if err != nil {
		return nil, err
	}
	to, err := validateRecipients(msg.To)
	if err != nil {
		return nil, err
	}

	subject := singleLine(msg.Subject)
	if subject == "" {
		subject = "DeepWrite"
	}
	subject = mime.QEncoding.Encode("utf-8", subject)

	text := msg.Text
	if text == "" && msg.HTML != "" {
		// Text-only fallback for clients that cannot render HTML.
		text = stripHTML(msg.HTML)
	}

	var body bytes.Buffer
	var contentType string

	if msg.HTML != "" {
		mw := multipart.NewWriter(&body)
		contentType = "multipart/alternative; boundary=\"" + mw.Boundary() + "\""

		textHeader := make(textproto.MIMEHeader)
		textHeader.Set("Content-Type", "text/plain; charset=utf-8")
		textHeader.Set("Content-Transfer-Encoding", "base64")
		part, err := mw.CreatePart(textHeader)
		if err != nil {
			return nil, fmt.Errorf("mailer: build text part: %w", err)
		}
		if _, err := part.Write([]byte(base64Lines(text))); err != nil {
			return nil, fmt.Errorf("mailer: write text part: %w", err)
		}

		htmlHeader := make(textproto.MIMEHeader)
		htmlHeader.Set("Content-Type", "text/html; charset=utf-8")
		htmlHeader.Set("Content-Transfer-Encoding", "base64")
		htmlPart, err := mw.CreatePart(htmlHeader)
		if err != nil {
			return nil, fmt.Errorf("mailer: build html part: %w", err)
		}
		if _, err := htmlPart.Write([]byte(base64Lines(msg.HTML))); err != nil {
			return nil, fmt.Errorf("mailer: write html part: %w", err)
		}
		if err := mw.Close(); err != nil {
			return nil, fmt.Errorf("mailer: close multipart: %w", err)
		}
	} else {
		contentType = "text/plain; charset=utf-8"
		body.WriteString(base64Lines(text))
	}

	domain := "deepwrite.local"
	if at := strings.LastIndex(fromAddress, "@"); at >= 0 && at+1 < len(fromAddress) {
		domain = strings.TrimSpace(fromAddress[at+1:])
	}
	msgID := "<" + randomToken(12) + "." + fmt.Sprintf("%d", time.Now().UnixNano()) + "@" + domain + ">"

	var out bytes.Buffer
	writeHeader := func(k, v string) {
		out.WriteString(k)
		out.WriteString(": ")
		out.WriteString(v)
		out.WriteString("\r\n")
	}
	writeHeader("From", from)
	writeHeader("To", formatRecipients(to))
	writeHeader("Subject", subject)
	writeHeader("Date", time.Now().Format(time.RFC1123Z))
	writeHeader("Message-ID", msgID)
	writeHeader("MIME-Version", "1.0")
	writeHeader("Content-Type", contentType)
	if msg.HTML == "" {
		// A multipart entity must not declare base64; each part does instead.
		writeHeader("Content-Transfer-Encoding", "base64")
	}
	out.WriteString("\r\n")
	out.Write(body.Bytes())
	return out.Bytes(), nil
}

// stripHTML produces a very small plain-text fallback from simple HTML. It is
// only used when a caller supplies HTML without text; it is not a general
// purpose HTML-to-text converter.
func stripHTML(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch r {
		case '<':
			inTag = true
		case '>':
			inTag = false
			b.WriteRune(' ')
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	// Collapse excessive whitespace from removed tags.
	lines := strings.Split(b.String(), "\n")
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(l), " ")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
