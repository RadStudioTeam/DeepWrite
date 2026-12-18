package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deepwrite/api/internal/config"
)

func TestLocalPutGetDelete(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	l, err := NewLocal(root)
	if err != nil {
		t.Fatalf("NewLocal: %v", err)
	}
	if l.Name() != "local" {
		t.Fatalf("Name = %q", l.Name())
	}
	ctx := context.Background()
	key := "sources/space-1/src-1.txt"
	content := []byte("hello 存储 world")
	if err := l.Put(ctx, key, bytes.NewReader(content), int64(len(content)), "text/plain"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	// The object lives under the root.
	if _, err := os.Stat(filepath.Join(root, "sources", "space-1", "src-1.txt")); err != nil {
		t.Fatalf("stored file missing: %v", err)
	}
	rc, err := l.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, content) {
		t.Fatalf("Get content = %q", got)
	}
	// Overwrite is atomic and replaces content.
	content2 := []byte("replacement")
	if err := l.Put(ctx, key, bytes.NewReader(content2), int64(len(content2)), "text/plain"); err != nil {
		t.Fatalf("Put overwrite: %v", err)
	}
	rc, _ = l.Get(ctx, key)
	got, _ = io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, content2) {
		t.Fatalf("overwrite content = %q", got)
	}
	// Unknown size streams fine.
	if err := l.Put(ctx, "sources/space-1/streamed.bin", bytes.NewReader(content), -1, "application/octet-stream"); err != nil {
		t.Fatalf("Put unknown size: %v", err)
	}
	// Missing object -> ErrNotFound.
	if _, err := l.Get(ctx, "sources/space-1/missing.txt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get missing error = %v, want ErrNotFound", err)
	}
	// Delete is idempotent.
	if err := l.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := l.Delete(ctx, key); err != nil {
		t.Fatalf("Delete missing: %v", err)
	}
	if _, err := l.Get(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after delete = %v, want ErrNotFound", err)
	}
	// No temp files are left behind.
	entries, _ := os.ReadDir(filepath.Join(root, "sources", "space-1"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Errorf("leftover temp file %q", e.Name())
		}
	}
	// Presign is not supported for local storage.
	if _, err := l.PresignGet(ctx, key, time.Minute); !errors.Is(err, ErrNotSupported) {
		t.Errorf("PresignGet error = %v, want ErrNotSupported", err)
	}
}

func TestLocalRejectsUnsafeKeys(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	l, err := NewLocal(root)
	if err != nil {
		t.Fatalf("NewLocal: %v", err)
	}
	ctx := context.Background()
	unsafe := []string{
		"", ".", "..", "../evil.txt", "a/../../evil.txt", "/etc/passwd", "/abs.txt",
		"a//b.txt", "a/./b.txt", "a/../b.txt", `a\b.txt`, "a\x00b.txt", "sources/space/",
		"..", "sources/../../etc/passwd", "a b.txt", "a;b.txt",
	}
	for _, key := range unsafe {
		if err := ValidateKey(key); err == nil {
			t.Errorf("ValidateKey(%q) should fail", key)
		}
		if err := l.Put(ctx, key, strings.NewReader("x"), 1, "text/plain"); err == nil {
			t.Errorf("Put(%q) should fail", key)
		}
		if _, err := l.Get(ctx, key); err == nil {
			t.Errorf("Get(%q) should fail", key)
		}
		if err := l.Delete(ctx, key); err == nil {
			t.Errorf("Delete(%q) should fail", key)
		}
	}
	// Nothing escaped the root: no evil.txt in the parent, no /abs.txt.
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "evil.txt")); err == nil {
		t.Fatalf("path traversal wrote outside the storage root")
	}
	if _, err := os.Stat("/abs.txt"); err == nil {
		t.Fatalf("absolute key wrote outside the storage root")
	}
	// Valid keys pass.
	for _, key := range []string{"sources/space-1/src-1.md", "a/b/c-d_e.f.txt", "file.bin"} {
		if err := ValidateKey(key); err != nil {
			t.Errorf("ValidateKey(%q) = %v, want nil", key, err)
		}
	}
}

func TestLocalSizeMismatchDoesNotCorrupt(t *testing.T) {
	l, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocal: %v", err)
	}
	ctx := context.Background()
	key := "sources/s/a.txt"
	if err := l.Put(ctx, key, strings.NewReader("original"), 8, "text/plain"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	// Declared size larger than what the reader yields -> error, original kept.
	if err := l.Put(ctx, key, strings.NewReader("short"), 100, "text/plain"); err == nil {
		t.Fatalf("Put with size mismatch should fail")
	}
	rc, err := l.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if string(got) != "original" {
		t.Fatalf("failed Put corrupted the existing object: %q", got)
	}
	// Canceled context fails before writing.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := l.Put(cctx, "sources/s/b.txt", strings.NewReader("x"), 1, "text/plain"); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled Put error = %v", err)
	}
}

func TestNewFactory(t *testing.T) {
	if _, err := NewLocal(""); err == nil {
		t.Errorf("NewLocal(\"\") should fail")
	}
	if _, err := New(config.StorageConfig{Driver: "bogus"}); err == nil {
		t.Errorf("unsupported driver should fail")
	}
	dir := filepath.Join(t.TempDir(), "stored")
	st, err := New(config.StorageConfig{Driver: "local", LocalDir: dir})
	if err != nil {
		t.Fatalf("New(local): %v", err)
	}
	if st.Name() != "local" {
		t.Errorf("driver = %q", st.Name())
	}
	// S3 validation fails fast without network access.
	if _, err := NewS3(config.StorageConfig{Driver: "s3"}); err == nil {
		t.Errorf("NewS3 without endpoint should fail")
	}
	if _, err := NewS3(config.StorageConfig{Driver: "s3", S3Endpoint: "http://127.0.0.1:1", S3AccessKey: "a", S3SecretKey: "b", S3Bucket: "b"}); err == nil {
		t.Errorf("NewS3 with unreachable endpoint should fail")
	}
	// Local config through the factory.
	if _, err := New(config.StorageConfig{Driver: "local", LocalDir: filepath.Join(t.TempDir(), "x")}); err != nil {
		t.Fatalf("New(local) factory: %v", err)
	}
}
