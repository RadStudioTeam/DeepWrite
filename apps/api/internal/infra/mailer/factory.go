package mailer

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"deepwrite/api/internal/config"
)

const defaultTimeout = 10 * time.Second

// New builds the mailer selected by cfg.Driver ("log", "smtp" or "resend").
// A nil logger falls back to slog.Default. The log driver is intended for
// development only (config validation rejects it in production); it writes
// the full message body, including the OTP, at INFO so developers can test
// sign-in locally. The SMTP and resend drivers never log message bodies or
// credentials.
func New(cfg config.MailConfig, logger *slog.Logger) (Mailer, error) {
	if logger == nil {
		logger = slog.Default()
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Driver)) {
	case "", "log":
		return &LogMailer{logger: logger}, nil
	case "smtp":
		return newSMTPMailer(cfg, timeout)
	case "resend":
		return newResendMailer(cfg, timeout, resendDefaultEndpoint)
	default:
		return nil, fmt.Errorf("mailer: unsupported driver %q", cfg.Driver)
	}
}

// validateRecipients checks that there is at least one recipient and that
// every address parses. It prevents header injection via newlines.
func validateRecipients(to []string) ([]string, error) {
	if len(to) == 0 {
		return nil, fmt.Errorf("mailer: at least one recipient is required")
	}
	out := make([]string, 0, len(to))
	for _, raw := range to {
		addr := strings.TrimSpace(raw)
		parsed, err := parseAddress(addr)
		if err != nil {
			return nil, fmt.Errorf("mailer: invalid recipient address: %w", err)
		}
		out = append(out, parsed)
	}
	return out, nil
}

// singleLine removes CR/LF so header values cannot be injected. It is used for
// subjects, which are not addresses.
func singleLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}
