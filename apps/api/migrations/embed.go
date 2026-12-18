// Package migrations embeds DeepWrite's forward-only SQL migrations.
//
// Files are named NNNN_slug.sql and applied in lexical order by
// postgres.Migrate, which records each version and its SHA-256 checksum in
// schema_migrations. Never edit an applied migration: add a new numbered file.
package migrations

import "embed"

// FS holds every *.sql migration in this directory.
//
//go:embed *.sql
var FS embed.FS
