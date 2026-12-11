-- Reverse of 20260906000001_hawkeye.tx.up.sql. Dropped in dependency order:
-- hawkeye_document_taxonomies references both hawkeye_documents and
-- hawkeye_taxonomies, hawkeye_pages references hawkeye_documents, and
-- hawkeye_taxonomies references itself.

DROP TABLE IF EXISTS hawkeye_document_taxonomies;

--bun:split

DROP TABLE IF EXISTS hawkeye_pages;

--bun:split

DROP TABLE IF EXISTS hawkeye_taxonomies;

--bun:split

DROP TABLE IF EXISTS hawkeye_documents;
