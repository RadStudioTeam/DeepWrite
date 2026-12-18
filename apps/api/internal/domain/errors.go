// Package domain holds DeepWrite's core entities and sentinel errors shared by
// repositories, services and the HTTP layer. It must not import any other
// internal package.
package domain

import "errors"

var (
	// ErrNotFound is returned when a resource does not exist or is outside the
	// caller's space. Handlers map it to 404 without leaking existence.
	ErrNotFound = errors.New("not found")
	// ErrConflict is returned for uniqueness or optimistic-concurrency conflicts.
	ErrConflict = errors.New("conflict")
	// ErrForbidden is returned when a repository enforces an ownership invariant
	// (e.g. removing the last owner of a space).
	ErrForbidden = errors.New("forbidden")
)
