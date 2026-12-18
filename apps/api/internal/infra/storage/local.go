package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Local stores objects under a configured directory. Writes are atomic
// (temp file + fsync + rename) and keys are validated to stay inside the root.
type Local struct {
	root string
}

// NewLocal creates the local storage root if needed and returns the driver.
func NewLocal(dir string) (*Local, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("storage: local dir is required")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("storage: resolve local dir: %w", err)
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, fmt.Errorf("storage: create local dir: %w", err)
	}
	return &Local{root: abs}, nil
}

// Name returns the driver name.
func (l *Local) Name() string { return "local" }

// Root returns the absolute storage root (used by tests/diagnostics only; it
// is never exposed over HTTP).
func (l *Local) Root() string { return l.root }

// path resolves a validated key to an absolute path inside the root.
func (l *Local) path(key string) (string, error) {
	if err := ValidateKey(key); err != nil {
		return "", err
	}
	full := filepath.Join(l.root, filepath.FromSlash(key))
	rel, err := filepath.Rel(l.root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("storage: unsafe key %q", key)
	}
	return full, nil
}

// Put atomically writes the object at key.
func (l *Local) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	full, err := l.path(key)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Reject a symlinked parent so a pre-planted link cannot redirect writes.
	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("storage: create dir: %w", err)
	}
	if resolvedDir, rerr := filepath.EvalSymlinks(dir); rerr == nil {
		rootResolved, rerr2 := filepath.EvalSymlinks(l.root)
		if rerr2 == nil {
			rel, rerr3 := filepath.Rel(rootResolved, resolvedDir)
			if rerr3 != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("storage: unsafe key %q", key)
			}
		}
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("storage: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	written, copyErr := io.Copy(tmp, r)
	if copyErr != nil {
		_ = tmp.Close()
		return fmt.Errorf("storage: write object: %w", copyErr)
	}
	if size >= 0 && written != size {
		_ = tmp.Close()
		return fmt.Errorf("storage: size mismatch: wrote %d bytes, expected %d", written, size)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("storage: sync object: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("storage: close object: %w", err)
	}
	if err := os.Chmod(tmpName, 0o640); err != nil {
		return fmt.Errorf("storage: chmod object: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, full); err != nil {
		return fmt.Errorf("storage: commit object: %w", err)
	}
	cleanup = false
	return nil
}

// Get opens the stored object; missing objects return ErrNotFound.
func (l *Local) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	full, err := l.path(key)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.Open(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("storage: open object: %w", err)
	}
	return f, nil
}

// Delete removes the object. Missing objects are treated as success.
func (l *Local) Delete(ctx context.Context, key string) error {
	full, err := l.path(key)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("storage: delete object: %w", err)
	}
	return nil
}

// PresignGet is not supported for local storage.
func (l *Local) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	return "", ErrNotSupported
}

var _ Storage = (*Local)(nil)
