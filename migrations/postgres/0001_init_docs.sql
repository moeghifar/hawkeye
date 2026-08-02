-- docs: uploaded documents and their parse progress (postgres)
CREATE TABLE IF NOT EXISTS docs (
	id                     TEXT PRIMARY KEY,
	filename               TEXT NOT NULL,
	name                   TEXT NOT NULL,
	ext                    TEXT NOT NULL,
	hashed                 TEXT NOT NULL,
	object_key             TEXT NOT NULL,
	size_bytes             BIGINT NOT NULL DEFAULT 0,
	parse_state            TEXT NOT NULL DEFAULT 'IDLE',
	total_page             INTEGER NOT NULL DEFAULT 0,
	page_parsed            INTEGER NOT NULL DEFAULT 0,
	page_parsed_percentage DOUBLE PRECISION NOT NULL DEFAULT 0,
	created_at             TIMESTAMPTZ NOT NULL,
	updated_at             TIMESTAMPTZ NOT NULL,
	deleted_at             TIMESTAMPTZ
);

-- Dedup is enforced over live rows only, so a soft-deleted doc can be re-uploaded.
CREATE UNIQUE INDEX IF NOT EXISTS ux_docs_hashed_live
	ON docs (hashed) WHERE deleted_at IS NULL;

-- Backs the keyset pagination ordering.
CREATE INDEX IF NOT EXISTS ix_docs_created_at_id
	ON docs (created_at DESC, id DESC);
