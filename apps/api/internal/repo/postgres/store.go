// Package postgres implements repo.Store on PostgreSQL 15+ with pgx/v5 and the
// pgvector extension. It is the production persistence backend; behaviour
// (ordering, pagination, cascades, atomic operations, usage bucketing) mirrors
// package memory exactly.
package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
)

// Compile-time check that the postgres store satisfies the persistence port.
var _ repo.Store = (*Store)(nil)

// Store is a pgx-backed repo.Store. It is safe for concurrent use: all
// operations go through the pgxpool and multi-aggregate mutations run in
// database transactions.
type Store struct {
	pool *pgxpool.Pool
}

// Open connects to PostgreSQL, verifies the connection with a ping and returns
// a ready Store. It does NOT run migrations; call Migrate first (or run it at
// startup before Open).
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return nil, errors.New("postgres: open: empty database URL")
	}
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("postgres: open: parse database URL: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: open: create pool: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: open: ping: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close releases all pooled connections. It is safe to call multiple times.
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

// Ping verifies database connectivity.
func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return errors.New("postgres: store is not open")
	}
	return s.pool.Ping(ctx)
}

// ---------------------------------------------------------------------------
// error mapping
// ---------------------------------------------------------------------------

// mapErr translates PostgreSQL errors into the repository's sentinel errors:
// unique and check violations become domain.ErrConflict, foreign-key
// violations become domain.ErrNotFound (referenced actor/parent missing).
// Sentinel errors are returned bare so both errors.Is and == comparisons work.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505": // unique_violation
			return domain.ErrConflict
		case "23503": // foreign_key_violation
			return domain.ErrNotFound
		case "23514": // check_violation (invalid enum-like value)
			return domain.ErrConflict
		}
	}
	return err
}

// withTx runs fn in a transaction, rolling back on any error. Errors returned
// by fn are passed through unchanged (they are already mapped sentinels or
// descriptive errors).
func (s *Store) withTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return mapErr(err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// parameters & scan helpers shared by all queries
// ---------------------------------------------------------------------------

// jsonParam normalises a caller-provided JSON document for a jsonb parameter:
// nil / empty / the literal null mean SQL NULL; valid JSON is passed through
// as raw text (pgx's JSON codec sends a Go string verbatim for jsonb).
func jsonParam(raw json.RawMessage) (any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if !json.Valid(trimmed) {
		return nil, fmt.Errorf("postgres: invalid JSON value")
	}
	return string(trimmed), nil
}

// jsonParamValue marshals an arbitrary value for a jsonb parameter. A nil
// value yields SQL NULL.
func jsonParamValue(v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("postgres: encode JSON: %w", err)
	}
	if string(b) == "null" {
		return nil, nil
	}
	return string(b), nil
}

// nullableText converts an empty string to SQL NULL for optional text columns.
func nullableText(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// rawBytes converts a scanned jsonb value into a defensive json.RawMessage.
func rawBytes(b []byte) json.RawMessage {
	if b == nil {
		return nil
	}
	out := make(json.RawMessage, len(b))
	copy(out, b)
	return out
}

// clampLimit maps the store's pagination convention (limit <= 0 means "no
// limit") onto the NULLIF($n, 0) LIMIT idiom used by the list queries.
func clampLimit(limit int) int {
	if limit < 0 {
		return 0
	}
	return limit
}

func clampOffset(offset int) int {
	if offset < 0 {
		return 0
	}
	return offset
}

func utc(t time.Time) time.Time { return t.UTC() }

func nowUTC() time.Time { return time.Now().UTC() }

// vectorLiteral renders a float32 embedding in pgvector's text input format,
// e.g. "[0.125,-0.5,1]". Query/insert parameters are cast to ::vector in SQL.
func vectorLiteral(v []float32) string {
	var b strings.Builder
	b.Grow(len(v)*10 + 2)
	b.WriteByte('[')
	for i, f := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(formatFloat32(f))
	}
	b.WriteByte(']')
	return b.String()
}

// scanCounts is a tiny helper for count queries.
func (s *Store) count(ctx context.Context, query string, args ...any) (int, error) {
	var n int64
	if err := s.pool.QueryRow(ctx, query, args...).Scan(&n); err != nil {
		return 0, mapErr(err)
	}
	return int(n), nil
}

// formatFloat32 renders the shortest decimal that round-trips to the same
// float32 value, which keeps vector literals compact and exact.
func formatFloat32(f float32) string {
	return strconv.FormatFloat(float64(f), 'g', -1, 32)
}
