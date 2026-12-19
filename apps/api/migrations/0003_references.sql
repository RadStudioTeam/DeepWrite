-- 0003_references.sql — CSL-style reference library per space.
--
-- References are cited in documents by their citation key (`\cite{key}`). Keys
-- are unique per space, case-insensitively, so BibTeX/CSL-JSON imports can
-- upsert deterministically. Authors/editors are stored as a JSON array of
-- {family, given, literal} objects to keep order and support CJK names.

CREATE TABLE reference_items (
    id              text PRIMARY KEY,
    space_id        text NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    cite_key        text NOT NULL,
    type            text NOT NULL CHECK (type IN ('article', 'book', 'inproceedings', 'incollection', 'thesis', 'report', 'misc')),
    title           text NOT NULL DEFAULT '',
    authors         jsonb NOT NULL DEFAULT '[]'::jsonb,
    editors         jsonb NOT NULL DEFAULT '[]'::jsonb,
    year            text NOT NULL DEFAULT '',
    container_title text NOT NULL DEFAULT '',
    publisher       text NOT NULL DEFAULT '',
    publisher_place text NOT NULL DEFAULT '',
    institution     text NOT NULL DEFAULT '',
    volume          text NOT NULL DEFAULT '',
    issue           text NOT NULL DEFAULT '',
    pages           text NOT NULL DEFAULT '',
    edition         text NOT NULL DEFAULT '',
    doi             text NOT NULL DEFAULT '',
    url             text NOT NULL DEFAULT '',
    isbn            text NOT NULL DEFAULT '',
    note            text NOT NULL DEFAULT '',
    created_by      text REFERENCES users (id) ON DELETE SET NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

-- Citation keys are unique inside a space (case-insensitive).
CREATE UNIQUE INDEX reference_items_space_cite_key_lower_key ON reference_items (space_id, lower(cite_key));

-- Reference list: newest updated first inside a space.
CREATE INDEX reference_items_space_updated_idx ON reference_items (space_id, updated_at DESC, id);
CREATE INDEX reference_items_created_by_idx ON reference_items (created_by);
