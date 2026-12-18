package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"deepwrite/api/migrations"
)

// migrateLockKey is the arbitrary constant key for the session-level
// advisory lock that serialises migrations across processes.
const migrateLockKey int64 = 0x4457_0001 // "DW" + 1

// Migrate opens its own short-lived pool, takes a PostgreSQL advisory lock and
// applies the embedded migrations in lexical order, each inside its own
// transaction. Applied versions and SHA-256 checksums are recorded in
// schema_migrations, so calling Migrate repeatedly (or concurrently from
// several API instances) is safe and idempotent.
//
// It is an error to modify an already-applied migration (checksum mismatch) or
// to run a binary that is missing a migration the database has already
// applied. schema_migrations itself is created here, outside the numbered
// migrations.
func Migrate(ctx context.Context, databaseURL string) error {
	if strings.TrimSpace(databaseURL) == "" {
		return errors.New("postgres: migrate: empty database URL")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return fmt.Errorf("postgres: migrate: parse database URL: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("postgres: migrate: create pool: %w", err)
	}
	defer pool.Close()

	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("postgres: migrate: acquire connection: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrateLockKey); err != nil {
		return fmt.Errorf("postgres: migrate: acquire advisory lock: %w", err)
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock($1)`, migrateLockKey)
	}()

	if _, err := conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    text PRIMARY KEY,
			checksum   text NOT NULL,
			applied_at timestamptz NOT NULL DEFAULT now()
		)`); err != nil {
		return fmt.Errorf("postgres: migrate: create schema_migrations: %w", err)
	}

	applied := make(map[string]string)
	rows, err := conn.Query(ctx, `SELECT version, checksum FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("postgres: migrate: read schema_migrations: %w", err)
	}
	for rows.Next() {
		var version, checksum string
		if err := rows.Scan(&version, &checksum); err != nil {
			rows.Close()
			return fmt.Errorf("postgres: migrate: scan schema_migrations: %w", err)
		}
		applied[version] = checksum
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("postgres: migrate: read schema_migrations: %w", err)
	}
	rows.Close()

	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return fmt.Errorf("postgres: migrate: read embedded migrations: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	if len(names) == 0 {
		return errors.New("postgres: migrate: no embedded migrations found")
	}

	embedded := make(map[string]struct{}, len(names))
	for _, name := range names {
		embedded[name] = struct{}{}
		body, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			return fmt.Errorf("postgres: migrate: read %s: %w", name, err)
		}
		sum := sha256.Sum256(body)
		checksum := hex.EncodeToString(sum[:])

		if prev, ok := applied[name]; ok {
			if prev != checksum {
				return fmt.Errorf("postgres: migrate: migration %s was modified after it was applied (recorded checksum %s, file checksum %s); migrations are forward-only, add a new migration instead", name, prev, checksum)
			}
			continue
		}

		tx, err := conn.Begin(ctx)
		if err != nil {
			return fmt.Errorf("postgres: migrate: begin %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, string(body)); err != nil {
			_ = tx.Rollback(context.Background())
			return fmt.Errorf("postgres: migrate: apply %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version, checksum) VALUES ($1, $2)`, name, checksum); err != nil {
			_ = tx.Rollback(context.Background())
			return fmt.Errorf("postgres: migrate: record %s: %w", name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("postgres: migrate: commit %s: %w", name, err)
		}
	}

	// Refuse to run against a database that has migrations this binary does
	// not know about: silently continuing could corrupt data written by a
	// newer release.
	unknown := make([]string, 0)
	for version := range applied {
		if _, ok := embedded[version]; !ok {
			unknown = append(unknown, version)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return fmt.Errorf("postgres: migrate: database has applied migrations not embedded in this binary: %s", strings.Join(unknown, ", "))
	}
	return nil
}
