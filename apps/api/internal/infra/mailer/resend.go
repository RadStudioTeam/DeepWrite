package mailer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"deepwrite/api/internal/config"
)

const (
	resendDefaultEndpoint = "https://api.resend.com/emails"
	resendMaxErrorBody    = 64 << 10
)

// ResendMailer delivers mail through Resend's HTTP API.
type ResendMailer struct {
	apiKey   string
	from     string
	endpoint string
	client   *http.Client
}

func newResendMailer(cfg config.MailConfig, timeout time.Duration, endpoint string) (Mailer, error) {
	key := strings.TrimSpace(cfg.ResendAPIKey)
	if key == "" {
		return nil, fmt.Errorf("mailer: resend: RESEND_API_KEY is not configured: %w", ErrNotConfigured)
	}
	from, err := formatFrom(cfg.FromAddress, cfg.FromName)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(endpoint) == "" {
		endpoint = resendDefaultEndpoint
	}
	return &ResendMailer{
		apiKey:   key,
		from:     from,
		endpoint: endpoint,
		client:   &http.Client{Timeout: timeout},
	}, nil
}

// Name identifies the driver.
func (m *ResendMailer) Name() string { return "resend" }

type resendRequest struct {
	From    string   `json:"from"`
	To      []string `json:"to"`
	Subject string   `json:"subject"`
	Text    string   `json:"text,omitempty"`
	HTML    string   `json:"html,omitempty"`
}

type resendError struct {
	StatusCode int    `json:"statusCode"`
	Name       string `json:"name"`
	Message    string `json:"message"`
}

// Send posts one message to the Resend API. Errors are sanitized: the API key
// is never included, and the upstream message is truncated to a single line.
func (m *ResendMailer) Send(ctx context.Context, msg Message) error {
	to, err := validateRecipients(msg.To)
	if err != nil {
		return err
	}
	subject := singleLine(msg.Subject)
	if subject == "" {
		subject = "DeepWrite"
	}
	payload, err := json.Marshal(resendRequest{
		From:    m.from,
		To:      to,
		Subject: subject,
		Text:    msg.Text,
		HTML:    msg.HTML,
	})
	if err != nil {
		return fmt.Errorf("mailer: resend: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("mailer: resend: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+m.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "DeepWrite/1.0")

	resp, err := m.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("mailer: resend: %w", ctx.Err())
		}
		// url.Error includes the URL but never the Authorization header.
		return fmt.Errorf("mailer: resend: request failed: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, resendMaxErrorBody))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	var apiErr resendError
	detail := ""
	if json.Unmarshal(body, &apiErr) == nil && apiErr.Message != "" {
		detail = singleLine(apiErr.Message)
		if apiErr.Name != "" {
			detail = singleLine(apiErr.Name) + ": " + detail
		}
	} else {
		detail = singleLine(string(body))
	}
	if len(detail) > 300 {
		detail = detail[:300] + "…"
	}
	if detail == "" {
		detail = http.StatusText(resp.StatusCode)
	}
	return fmt.Errorf("mailer: resend: status %d: %s", resp.StatusCode, detail)
}

var _ Mailer = (*ResendMailer)(nil)
