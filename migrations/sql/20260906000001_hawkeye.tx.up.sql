-- hawkeye: documents, their parsed pages, and the classification vocabulary.
--
-- One migration, not one per table: these four tables ship together and have no
-- independent lifecycle. The --bun:split markers separate statements for bun's
-- migrator; any other tool can ignore them, since they are SQL comments.

-- hawkeye_documents: uploaded documents, their parse progress, and the measurements that
-- explain a run after the fact.
CREATE TABLE IF NOT EXISTS hawkeye_documents (
    id                     TEXT PRIMARY KEY,
    filename               TEXT NOT NULL,
    name                   TEXT NOT NULL,
    ext                    TEXT NOT NULL,
    -- mime_type is what the client declared; ext is derived from a filename the
    -- client also controls, so neither is trusted alone.
    mime_type              TEXT NOT NULL DEFAULT '',
    hashed                 TEXT NOT NULL,

    object_key             TEXT NOT NULL,
    size_bytes             BIGINT NOT NULL DEFAULT 0,

    parse_state            TEXT NOT NULL DEFAULT 'IDLE',
    -- parse_attempt is incremented when a parse is claimed, not when it ends: a
    -- process that dies mid-parse must still have consumed an attempt, or a
    -- crash-looping document is invisible. Reset to 0 on success.
    parse_attempt          INTEGER NOT NULL DEFAULT 0,
    -- parse_error holds the terminal reason only. Not a history — one bounded
    -- string is what makes a failure actionable.
    parse_error            TEXT NOT NULL DEFAULT '',

    total_page             INTEGER NOT NULL DEFAULT 0,
    page_parsed            INTEGER NOT NULL DEFAULT 0,
    page_parsed_percentage DOUBLE PRECISION NOT NULL DEFAULT 0,
    -- ocr_page_count comes from /is-complex, which runs for every document.
    -- It is the number that explains why one document took 50 minutes and
    -- another took 2.
    ocr_page_count         INTEGER NOT NULL DEFAULT 0,

    -- Wall clock for the whole run. Duration is derived, never stored, so the
    -- two can never disagree. TIMESTAMPTZ everywhere: the app writes UTC, and a
    -- naive column would make that a convention instead of a guarantee.
    parse_started_at       TIMESTAMPTZ,
    parse_finished_at      TIMESTAMPTZ,

    created_at             TIMESTAMPTZ NOT NULL,
    updated_at             TIMESTAMPTZ NOT NULL,
    deleted_at             TIMESTAMPTZ
);

--bun:split

-- Dedup is enforced over live rows only, so a soft-deleted doc can be re-uploaded.
CREATE UNIQUE INDEX IF NOT EXISTS ux_hawkeye_documents_hashed_live
    ON hawkeye_documents (hashed) WHERE deleted_at IS NULL;

--bun:split

-- Backs the keyset pagination ordering.
CREATE INDEX IF NOT EXISTS ix_hawkeye_documents_created_at_id
    ON hawkeye_documents (created_at DESC, id DESC);

--bun:split

-- Backs the worker's "what needs parsing" scan: IDLE work, and PARSING rows
-- whose updated_at has gone stale.
CREATE INDEX IF NOT EXISTS ix_hawkeye_documents_parse_claimable
    ON hawkeye_documents (parse_state, updated_at) WHERE deleted_at IS NULL;

--bun:split

-- hawkeye_pages: one row per document page — its text, a key to its rendered image in
-- object storage, and the provenance of how it was extracted.
CREATE TABLE IF NOT EXISTS hawkeye_pages (
    id          TEXT PRIMARY KEY,
    document_id TEXT NOT NULL REFERENCES hawkeye_documents (id),
    page        INTEGER NOT NULL,

    raw_img     TEXT NOT NULL DEFAULT '',
    raw_txt     TEXT NOT NULL DEFAULT '',
    -- raw_md is the same page with its structure intact: headings, tables and
    -- lists survive it where raw_txt flattens them.
    raw_md      TEXT NOT NULL DEFAULT '',

    -- Provenance from /is-complex, which runs for every document before any
    -- page is parsed. needs_ocr routed the batch; ocr_reasons is liteparse's
    -- own explanation and the only record of why a page was expensive.
    needs_ocr   BOOLEAN NOT NULL DEFAULT FALSE,
    ocr_reasons TEXT NOT NULL DEFAULT '[]',

    -- Measurements. char_count answers "was this page actually extracted?"
    -- without fetching raw_txt; parse_dpi records what produced this row,
    -- because empty text is a DPI problem and nothing used to record the DPI.
    char_count  INTEGER NOT NULL DEFAULT 0,
    img_bytes   BIGINT NOT NULL DEFAULT 0,
    parse_dpi   INTEGER NOT NULL DEFAULT 0,
    duration_ms BIGINT NOT NULL DEFAULT 0,

    -- When this page was parsed, as wall clock rather than only a duration.
    -- duration_ms says how long it took; these say when, which is what makes
    -- throughput — pages per minute, and where a run slowed down — answerable
    -- by a query instead of by inference. Pages are parsed in batches, so a
    -- batch's pages share one window.
    parse_started_at  TIMESTAMPTZ,
    parse_finished_at TIMESTAMPTZ,

    -- The rest of the /is-complex verdict. Only needs_ocr changed how a page was
    -- parsed; these explain the outcome afterwards. text_coverage near zero with
    -- full_page_image is a scan OCR should have caught; is_garbled is a broken
    -- font encoding, which looks like a clean parse and is not one. Those need
    -- opposite fixes and would otherwise be indistinguishable in the stored row.
    text_length            INTEGER NOT NULL DEFAULT 0,
    text_coverage          DOUBLE PRECISION NOT NULL DEFAULT 0,
    has_substantial_images BOOLEAN NOT NULL DEFAULT FALSE,
    image_block_count      INTEGER NOT NULL DEFAULT 0,
    image_coverage         DOUBLE PRECISION NOT NULL DEFAULT 0,
    largest_image_coverage DOUBLE PRECISION NOT NULL DEFAULT 0,
    full_page_image        BOOLEAN NOT NULL DEFAULT FALSE,
    is_garbled             BOOLEAN NOT NULL DEFAULT FALSE,
    page_area              DOUBLE PRECISION NOT NULL DEFAULT 0,

    -- Describe the PNG actually stored, so a bounding box read off it later has
    -- something to be relative to.
    img_width   INTEGER NOT NULL DEFAULT 0,
    img_height  INTEGER NOT NULL DEFAULT 0,
    img_mime    TEXT NOT NULL DEFAULT '',

    created_at  TIMESTAMPTZ NOT NULL,
    updated_at  TIMESTAMPTZ NOT NULL,
    deleted_at  TIMESTAMPTZ
);

--bun:split

-- One live row per (document, page), so a re-parse updates instead of duplicating.
CREATE UNIQUE INDEX IF NOT EXISTS ux_hawkeye_pages_doc_page_live
    ON hawkeye_pages (document_id, page) WHERE deleted_at IS NULL;

--bun:split

-- Every listing is document-scoped and keyset-ordered.
CREATE INDEX IF NOT EXISTS ix_hawkeye_pages_doc_created_id
    ON hawkeye_pages (document_id, created_at DESC, id DESC);

--bun:split

-- hawkeye_taxonomies: every named thing a document can be classified by, in one table
-- discriminated by `type`. Tags and categories differ in how they are used, not
-- in what they are, so a third kind later is a row rather than a migration.
--
-- Hierarchy is stored twice on purpose: parent_id is the truth, path is derived
-- from it. Subtree queries are the common read ("everything under kepegawaian")
-- and a LIKE on path answers them with one index, without a recursive CTE.
-- Renaming a node rewrites its descendants' paths.
CREATE TABLE IF NOT EXISTS hawkeye_taxonomies (
    id         TEXT PRIMARY KEY,
    -- type is the discriminator: 'tag' is a flat label, many per document;
    -- 'category' is where a document is filed, at most one per document.
    type       TEXT NOT NULL,
    name       TEXT NOT NULL,
    -- slug is one path segment, never a path. path is the full slug chain and is
    -- what callers address a node by.
    slug       TEXT NOT NULL,
    path       TEXT NOT NULL,
    parent_id  TEXT REFERENCES hawkeye_taxonomies (id),
    -- visibility gates who is shown the entry: PUBLIC is listed to everyone,
    -- HIDDEN is internal and omitted from the default listing. It describes the
    -- entry, not the documents wearing it — a hidden entry never hides a document.
    visibility TEXT NOT NULL DEFAULT 'PUBLIC',

    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    deleted_at TIMESTAMPTZ
);

--bun:split

-- Paths identify a node within its own kind, so a tag and a category may share
-- one. Live rows only, so a deleted path can be reused.
CREATE UNIQUE INDEX IF NOT EXISTS ux_hawkeye_taxonomies_type_path_live
    ON hawkeye_taxonomies (type, path) WHERE deleted_at IS NULL;

--bun:split

-- Backs the default listing, which is per type and PUBLIC only.
CREATE INDEX IF NOT EXISTS ix_hawkeye_taxonomies_type_visibility
    ON hawkeye_taxonomies (type, visibility) WHERE deleted_at IS NULL;

--bun:split

-- Backs walking one level down, and the path rewrite a rename performs.
CREATE INDEX IF NOT EXISTS ix_hawkeye_taxonomies_parent
    ON hawkeye_taxonomies (parent_id);

--bun:split

-- hawkeye_document_taxonomies: the many-to-many edge. type is denormalised from the
-- taxonomy row for one reason — it is what lets the partial unique index below
-- enforce "at most one category per document". Without it the table would give
-- many-to-many for everything and a document could sit in three categories.
CREATE TABLE IF NOT EXISTS hawkeye_document_taxonomies (
    document_id TEXT NOT NULL REFERENCES hawkeye_documents (id),
    taxonomy_id TEXT NOT NULL REFERENCES hawkeye_taxonomies (id),
    type        TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL,

    PRIMARY KEY (document_id, taxonomy_id)
);

--bun:split

-- The cardinality rule, in the schema rather than in a service that can be
-- bypassed: many tags, at most one category.
CREATE UNIQUE INDEX IF NOT EXISTS ux_hawkeye_document_one_category
    ON hawkeye_document_taxonomies (document_id) WHERE type = 'category';

--bun:split

-- The primary key already serves document -> hawkeye_taxonomies; this serves the
-- reverse, which is how documents are filtered.
CREATE INDEX IF NOT EXISTS ix_hawkeye_document_taxonomies_taxonomy
    ON hawkeye_document_taxonomies (taxonomy_id);

--bun:split

-- The default tag. Seeded rather than created by the application, so it exists
-- from the first migration and an upload that names no tags always has
-- something to resolve. Its id is fixed: re-running this must not mint a second
-- one, and ON CONFLICT makes the insert idempotent.
INSERT INTO hawkeye_taxonomies (id, type, name, slug, path, visibility, created_at, updated_at)
VALUES ('01a00000-0000-7000-8000-00000000dead', 'tag', 'default', 'default', 'default',
        'PUBLIC', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
ON CONFLICT DO NOTHING;
