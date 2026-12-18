-- 0001_init.sql — DeepWrite core schema.
--
-- Conventions:
--   * IDs are application-generated UUID strings (text) — easy to generate in
--     services and portable across stores.
--   * Timestamps are timestamptz (UTC instants), defaulted to now().
--   * JSON payloads are jsonb; nil/absent values are SQL NULL.
--   * Enum-like columns are text with a CHECK constraint instead of Postgres
--     enums so adding a value is a simple forward migration.
--   * "Actor" references (created_by / updated_by / user_id on runs, usage,
--     audit) are nullable FKs with ON DELETE SET NULL so history survives a
--     deleted user and system/worker rows can leave them empty.
--   * Every child table cascades from its space so deleting a space (not yet
--     exposed by the API) is complete.
--
-- Vector search: embeddings.embedding is an unconstrained `vector` because
-- different embedding models have different dimensions. Search filters with
-- vector_dims(embedding) = <query dims>, so an ANN index cannot be used on the
-- polymorphic column; MVP search is an exact cosine scan inside a space/KB.
-- If a single dimension becomes the norm, add a partial HNSW index in a later
-- migration: CREATE INDEX ... ON embeddings USING hnsw (embedding vector_cosine_ops).

CREATE EXTENSION IF NOT EXISTS vector;

-- ---------------------------------------------------------------------------
-- users, spaces, memberships, sessions
-- ---------------------------------------------------------------------------

CREATE TABLE users (
    id         text PRIMARY KEY,
    email      text NOT NULL,
    name       text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Emails are unique case-insensitively; lookups also compare lower(email).
CREATE UNIQUE INDEX users_email_lower_key ON users (lower(email));

CREATE TABLE spaces (
    id         text PRIMARY KEY,
    name       text NOT NULL,
    kind       text NOT NULL CHECK (kind IN ('personal', 'team')),
    plan       text NOT NULL DEFAULT 'free',
    created_by text REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX spaces_created_by_idx ON spaces (created_by);

CREATE TABLE memberships (
    space_id   text NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    user_id    text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role       text NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (space_id, user_id)
);

CREATE INDEX memberships_user_id_idx ON memberships (user_id);

CREATE TABLE sessions (
    id              text PRIMARY KEY,
    user_id         text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    active_space_id text REFERENCES spaces (id) ON DELETE SET NULL,
    token_hash      text NOT NULL,
    user_agent      text NOT NULL DEFAULT '',
    ip              text NOT NULL DEFAULT '',
    expires_at      timestamptz NOT NULL,
    revoked_at      timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT sessions_token_hash_key UNIQUE (token_hash)
);

CREATE INDEX sessions_user_id_idx ON sessions (user_id);
CREATE INDEX sessions_active_space_id_idx ON sessions (active_space_id);

-- ---------------------------------------------------------------------------
-- documents + immutable version snapshots
-- ---------------------------------------------------------------------------

CREATE TABLE documents (
    id           text PRIMARY KEY,
    space_id     text NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    title        text NOT NULL DEFAULT '',
    content_md   text NOT NULL DEFAULT '',
    content_json jsonb,
    word_count   integer NOT NULL DEFAULT 0,
    version      integer NOT NULL DEFAULT 1,
    created_by   text REFERENCES users (id) ON DELETE SET NULL,
    updated_by   text REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

-- Document list: newest updated first inside a space.
CREATE INDEX documents_space_updated_idx ON documents (space_id, updated_at DESC, id);
CREATE INDEX documents_created_by_idx ON documents (created_by);
CREATE INDEX documents_updated_by_idx ON documents (updated_by);

CREATE TABLE document_versions (
    document_id  text NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    version      integer NOT NULL,
    title        text NOT NULL DEFAULT '',
    content_md   text NOT NULL DEFAULT '',
    content_json jsonb,
    word_count   integer NOT NULL DEFAULT 0,
    label        text NOT NULL DEFAULT '',
    created_by   text REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    -- One snapshot per (document, version): concurrent writers cannot create
    -- duplicate version rows; the loser gets a unique violation → ErrConflict.
    PRIMARY KEY (document_id, version)
);

CREATE INDEX document_versions_created_by_idx ON document_versions (created_by);

-- ---------------------------------------------------------------------------
-- knowledge bases, kb_sources, chunks, embeddings
-- ---------------------------------------------------------------------------

CREATE TABLE knowledge_bases (
    id          text PRIMARY KEY,
    space_id    text NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    name        text NOT NULL,
    description text NOT NULL DEFAULT '',
    created_by  text REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX knowledge_bases_space_created_idx ON knowledge_bases (space_id, created_at DESC, id);
CREATE INDEX knowledge_bases_created_by_idx ON knowledge_bases (created_by);

CREATE TABLE kb_sources (
    id          text PRIMARY KEY,
    kb_id       text NOT NULL REFERENCES knowledge_bases (id) ON DELETE CASCADE,
    space_id    text NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    type        text NOT NULL CHECK (type IN ('file', 'url', 'note')),
    title       text NOT NULL DEFAULT '',
    uri         text NOT NULL DEFAULT '',
    status      text NOT NULL CHECK (status IN ('pending', 'processing', 'ready', 'failed')),
    error       text NOT NULL DEFAULT '',
    mime_type   text NOT NULL DEFAULT '',
    size_bytes  bigint NOT NULL DEFAULT 0,
    chunk_count integer NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- Source list per KB: newest first.
CREATE INDEX kb_sources_kb_created_idx ON kb_sources (kb_id, created_at DESC, id);
-- Case-insensitive search (ListDocuments/ListSources) and space sweep.
CREATE INDEX kb_sources_space_id_idx ON kb_sources (space_id);
-- Worker recovery: ListSourcesByStatus(statuses, limit) oldest first.
CREATE INDEX kb_sources_status_created_idx ON kb_sources (status, created_at ASC, id);
-- DeleteSource / DeleteKnowledgeBase cascades.
CREATE INDEX kb_sources_kb_id_idx ON kb_sources (kb_id);

CREATE TABLE chunks (
    id          text PRIMARY KEY,
    source_id   text NOT NULL REFERENCES kb_sources (id) ON DELETE CASCADE,
    kb_id       text NOT NULL REFERENCES knowledge_bases (id) ON DELETE CASCADE,
    space_id    text NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    ordinal     integer NOT NULL DEFAULT 0,
    content     text NOT NULL,
    token_count integer NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now()
);

-- Retrieval joins and ordered reads per source.
CREATE INDEX chunks_source_ordinal_idx ON chunks (source_id, ordinal, id);
CREATE INDEX chunks_kb_id_idx ON chunks (kb_id);
CREATE INDEX chunks_space_id_idx ON chunks (space_id);

-- One vector row per chunk. chunk_id is the primary key so replacing chunks
-- deletes the old embeddings by cascade and a chunk can never have two vectors.
-- The dimension is intentionally unconstrained (see header).
CREATE TABLE embeddings (
    chunk_id   text PRIMARY KEY REFERENCES chunks (id) ON DELETE CASCADE,
    embedding  vector NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- ---------------------------------------------------------------------------
-- research conversations + messages
-- ---------------------------------------------------------------------------

CREATE TABLE conversations (
    id         text PRIMARY KEY,
    space_id   text NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    user_id    text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    title      text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- "My conversations in this space", newest activity first.
CREATE INDEX conversations_space_user_updated_idx ON conversations (space_id, user_id, updated_at DESC, id);

CREATE TABLE messages (
    id              text PRIMARY KEY,
    conversation_id text NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,
    role            text NOT NULL CHECK (role IN ('user', 'assistant')),
    content         text NOT NULL,
    citations       jsonb NOT NULL DEFAULT '[]'::jsonb,
    run_id          text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now()
);

-- Conversation history ascending; also serves the cascade from conversations.
CREATE INDEX messages_conversation_created_idx ON messages (conversation_id, created_at ASC, id);

-- ---------------------------------------------------------------------------
-- runs, billing usage, audit
-- ---------------------------------------------------------------------------

CREATE TABLE runs (
    id                text PRIMARY KEY,
    space_id          text NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    user_id           text REFERENCES users (id) ON DELETE SET NULL,
    kind              text NOT NULL CHECK (kind IN ('compose', 'chat', 'ingest')),
    status            text NOT NULL CHECK (status IN ('running', 'succeeded', 'failed', 'cancelled')),
    provider          text NOT NULL DEFAULT '',
    model             text NOT NULL DEFAULT '',
    prompt_tokens     integer NOT NULL DEFAULT 0,
    completion_tokens integer NOT NULL DEFAULT 0,
    total_tokens      integer NOT NULL DEFAULT 0,
    cost_micros       bigint NOT NULL DEFAULT 0,
    latency_ms        bigint NOT NULL DEFAULT 0,
    trace_id          text NOT NULL DEFAULT '',
    input_snapshot    jsonb,
    output_snapshot   jsonb,
    trace             jsonb,
    error             text NOT NULL DEFAULT '',
    document_id       text REFERENCES documents (id) ON DELETE SET NULL,
    conversation_id   text REFERENCES conversations (id) ON DELETE SET NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    finished_at       timestamptz
);

-- Run history: newest first, optionally filtered by kind/status.
CREATE INDEX runs_space_created_idx ON runs (space_id, created_at DESC, id);
CREATE INDEX runs_space_kind_created_idx ON runs (space_id, kind, created_at DESC, id);
CREATE INDEX runs_space_status_created_idx ON runs (space_id, status, created_at DESC, id);
CREATE INDEX runs_user_id_idx ON runs (user_id);
-- Keep ON DELETE SET NULL cheap when a document/conversation is removed.
CREATE INDEX runs_document_id_idx ON runs (document_id);
CREATE INDEX runs_conversation_id_idx ON runs (conversation_id);

CREATE TABLE billing_usage (
    id                text PRIMARY KEY,
    space_id          text NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    user_id           text REFERENCES users (id) ON DELETE SET NULL,
    -- Not an FK: usage rows may carry the id of a run that is inserted/updated
    -- around the same time, and embedding usage rides on its ingest run's id.
    run_id            text NOT NULL DEFAULT '',
    kind              text NOT NULL DEFAULT '',
    provider          text NOT NULL DEFAULT '',
    model             text NOT NULL DEFAULT '',
    prompt_tokens     integer NOT NULL DEFAULT 0,
    completion_tokens integer NOT NULL DEFAULT 0,
    total_tokens      integer NOT NULL DEFAULT 0,
    cost_micros       bigint NOT NULL DEFAULT 0,
    created_at        timestamptz NOT NULL DEFAULT now()
);

-- UsageSummary: [from,to) scan per space plus daily grouping; run_id supports
-- COUNT(DISTINCT NULLIF(run_id, '')).
CREATE INDEX billing_usage_space_created_idx ON billing_usage (space_id, created_at, run_id);
CREATE INDEX billing_usage_user_id_idx ON billing_usage (user_id);

CREATE TABLE audit_logs (
    id            text PRIMARY KEY,
    space_id      text NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    user_id       text REFERENCES users (id) ON DELETE SET NULL,
    action        text NOT NULL,
    resource_type text NOT NULL DEFAULT '',
    resource_id   text NOT NULL DEFAULT '',
    metadata      jsonb,
    ip            text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now()
);

-- Audit list: newest first per space.
CREATE INDEX audit_logs_space_created_idx ON audit_logs (space_id, created_at DESC, id);
CREATE INDEX audit_logs_user_id_idx ON audit_logs (user_id);
