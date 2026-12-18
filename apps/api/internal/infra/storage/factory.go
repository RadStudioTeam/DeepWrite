package storage

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"deepwrite/api/internal/config"
)

// New builds the configured storage driver: "local" (default) or "s3"
// (MinIO/S3-compatible).
func New(cfg config.StorageConfig) (Storage, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Driver)) {
	case "", "local":
		return NewLocal(cfg.LocalDir)
	case "s3":
		return NewS3(cfg)
	default:
		return nil, fmt.Errorf("storage: unsupported driver %q", cfg.Driver)
	}
}

// ValidateKey enforces the safe-key rules shared by every driver: keys are
// opaque slash-separated relative paths with no traversal, no absolute paths,
// no backslashes and no control characters. Callers generate keys, but the
// check is the last line of defense for the local filesystem driver.
func ValidateKey(key string) error {
	if key == "" {
		return errors.New("storage: empty key")
	}
	if len(key) > 512 {
		return errors.New("storage: key too long")
	}
	if strings.HasPrefix(key, "/") || strings.HasPrefix(key, "\\") || strings.Contains(key, "\\") {
		return fmt.Errorf("storage: unsafe key %q", key)
	}
	if strings.ContainsRune(key, 0) {
		return fmt.Errorf("storage: unsafe key %q", key)
	}
	for _, r := range key {
		if unicode.IsControl(r) {
			return fmt.Errorf("storage: unsafe key %q", key)
		}
	}
	segments := strings.Split(key, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("storage: unsafe key %q", key)
		}
	}
	for _, r := range key {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '/', r == '-', r == '_', r == '.':
		default:
			return fmt.Errorf("storage: unsafe key %q", key)
		}
	}
	return nil
}
