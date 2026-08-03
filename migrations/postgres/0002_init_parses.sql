-- parses: one row per document page, with its text and a key to its rendered
-- image in object storage (postgres)
CREATE TABLE IF NOT EXISTS parses (
	id         TEXT PRIMARY KEY,
	docs_id    TEXT NOT NULL REFERENCES docs (id),
	page       INTEGER NOT NULL,
	raw_img    TEXT NOT NULL DEFAULT '',
	raw_txt    TEXT NOT NULL DEFAULT '',
	status     TEXT NOT NULL DEFAULT 'PARSING',
	created_at TIMESTAMP NOT NULL,
	updated_at TIMESTAMP NOT NULL,
	deleted_at TIMESTAMP
);

-- One live row per (document, page), so a re-parse updates instead of duplicating.
CREATE UNIQUE INDEX IF NOT EXISTS ux_parses_doc_page_live
	ON parses (docs_id, page) WHERE deleted_at IS NULL;

-- Every listing is document-scoped and keyset-ordered.
CREATE INDEX IF NOT EXISTS ix_parses_doc_created_id
	ON parses (docs_id, created_at DESC, id DESC);
