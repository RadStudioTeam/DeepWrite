// Package mailer sends transactional email through a pluggable driver: SMTP
// (Mailpit, university mail relays, SES SMTP…) or an HTTP API (Resend). The
// log driver is for local development only.
package mailer

import (
	"context"
	"errors"
)

type Message struct {
	To      []string
	Subject string
	Text    string
	HTML    string
}

type Mailer interface {
	// Name identifies the driver for logs and health output.
	Name() string
	Send(ctx context.Context, msg Message) error
}

// ErrNotConfigured is returned when a driver cannot send (e.g. no credentials).
var ErrNotConfigured = errors.New("mailer not configured")
