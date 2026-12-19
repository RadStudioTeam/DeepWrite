-- 0002_document_content_tex.sql — LaTeX becomes the canonical document format.
--
-- New and migrated documents store their LaTeX source in content_tex. Legacy
-- rows keep their Markdown in content_md; reads derive a LaTeX view for them
-- until the first LaTeX save. content_json is retained for backward
-- compatibility with older snapshots and is no longer written by the editor.

ALTER TABLE documents ADD COLUMN content_tex text NOT NULL DEFAULT '';
ALTER TABLE document_versions ADD COLUMN content_tex text NOT NULL DEFAULT '';
