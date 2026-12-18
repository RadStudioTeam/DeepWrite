package mailer

import (
	"context"
	"log/slog"
)

// LogMailer is the development driver: it "delivers" by writing the message
// to the structured logger instead of sending it. The full text body is logged
// at INFO because it carries the one-time sign-in code, which is exactly what
// local development needs; the log driver is rejected in production by
// config validation (MAIL_DRIVER=log) and OTP_DEV_MODE is disallowed there too.
// It never logs the HTML part, credentials or raw HTTP data.
type LogMailer struct {
	logger *slog.Logger
}

// Name identifies the driver.
func (m *LogMailer) Name() string { return "log" }

// Send logs the message. It fails only on cancellation or invalid input.
func (m *LogMailer) Send(ctx context.Context, msg Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	to, err := validateRecipients(msg.To)
	if err != nil {
		return err
	}
	logger := m.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Info("mail (log driver; not sent externally)",
		"driver", "log",
		"to", to,
		"subject", singleLine(msg.Subject),
		"text", msg.Text,
	)
	return nil
}

var _ Mailer = (*LogMailer)(nil)
