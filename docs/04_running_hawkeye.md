# 04 · Running Hawkeye

The orchestrator. Go · Fiber v3 · SQLite or PostgreSQL. Port 8080.

Start the engine first ([03](03_running_the_stack.md)) — hawkeye is useless without it.

---

## Run it

```bash
go build ./... && go vet ./...
go run . migration up     # migrations NEVER run on boot — always explicit
go run . serve            # HTTP presenter on :8080
```

`serve` builds `lib → infra → repository → service → usecase → presenter` and blocks until
SIGINT/SIGTERM, then shuts the HTTP server down gracefully.

```bash
curl localhost:8080/health
# {"status":"ok","version":"…"}
```

> No `Dockerfile` yet — hawkeye runs from source today. When it lands, build with
> `-tags libgo_envy_slim` to drop `.env`/godotenv support in containers.

---

## Configuration

Loaded once at boot by [`libgo/pkg/envy`](https://github.com/moeghifar/libgo).
**`Load()` panics on a bad value** — a service that boots half-configured is worse than one that
refuses to start.

| Variable | Default | Notes |
|---|---|---|
| `APP_NAME` | `hawkeye` | |
| `APP_ENV` | `local` | |
| `APP_PORT` | `8080` | |
| `DB_DRIVER` | `sqlite` | `sqlite` \| `postgres` — anything else is a startup error |
| `DB_DSN` | `file:hawkeye.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)` | |
| `DB_MAX_POOL` | `10` | Ignored on SQLite — single writer by design |
| `STORAGE_TYPE` | `local` | `s3` returns "not implemented yet" |
| `STORAGE_LOCAL_PATH` | `./storage` | |
| `UPLOAD_MAX_SIZE_MB` | `64` | Also sets Fiber's body limit |
| `UPLOAD_ALLOWED_EXT` | `pdf,xlsx,docx,txt,pptx,csv,png,jpg,jpeg` | Validated on upload |
| `LOG_LEVEL` | `info` | stdlib `slog` |
| `LOG_FORMAT` | `json` | |

`LITEPARSE_URL` and the OCR URL are **not in the config struct yet** — they arrive with the parse
worker. Endpoints belong in config, never hardcoded in a client.

### PostgreSQL

```bash
export DB_DRIVER=postgres
export DB_DSN="postgres://user:pass@localhost:5432/hawkeye?sslmode=disable"
go run . migration up
```

Both drivers must stay working. Every migration ships in `migrations/sqlite/` **and**
`migrations/postgres/` with the same number and name — a Postgres-only feature (e.g. `pgvector`)
still gets a SQLite file, even if it's a no-op with a comment saying why.

SQLite runs `MaxOpenConns(1)` on purpose. Don't "fix" it with a bigger pool; more connections
only produce `SQLITE_BUSY` under concurrent writes.

---

## API

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/health` | Liveness + version |
| `POST` | `/docs` | Upload (multipart `file`, optional `name`) |
| `GET` | `/docs` | List — offset or cursor |
| `GET` | `/docs/:id` | Detail + parse progress |
| `DELETE` | `/docs/:id` | Soft delete |

```bash
curl -F "file=@invoice.pdf" localhost:8080/docs
curl "localhost:8080/docs?page=1&limit=20"     # offset, capped at 10k
curl "localhost:8080/docs?cursor=<cursor>"     # keyset on (created_at, id)
curl localhost:8080/docs/<id>
```

Upload is **idempotent by content**: files are hashed with SHA-256, and a duplicate returns
`409 Conflict` whose body is the existing document — so a retry is safe and still gives you the
id. Deletes soft-delete the row but **permanently remove the stored bytes**; the uniqueness index applies to
live rows only — so a deleted document can be re-uploaded.

Two pagination schemes exist and no third will be added: offset (max 10k) and cursor
(`created_at`, `id`, no filters). UUIDv7 IDs are time-sortable, which is what makes keyset
pagination free.

---

## The parse flow

**Not built yet** — this describes the target, and is the MVP-blocking work.

1. `POST /docs` — upload, dedup, store bytes, one `docs` row.
2. `POST /docs/:id/parses` — enqueue, return `202`, set `parse_state=PARSING`.
   Idempotent: a second call while `PARSING` returns the same job instead of starting another.
3. Worker calls `POST /is-complex` → per-page `needsOcr`.
4. Worker calls `POST /parse` with `ocrEnabled` + `ocrServerUrl` when OCR is warranted.
5. Worker calls `POST /screenshots` → one PNG per page.
6. One `parses` row per page (`page`, `raw_img`, `raw_txt`, `status`), counters updated on
   `docs`, then `parse_state=FINISHED`.

A failed job resets the document to `IDLE` so it stays retryable.

| Table | Holds |
|---|---|
| `docs` | uploaded document + progress (`parse_state`, `total_page`, `page_parsed`, `page_parsed_percentage`) |
| `parses` | one page: `page`, `raw_img`, `raw_txt`, `status` |

---

## Where caching lives

**In hawkeye, in the `parses` table.** Every parsed page is persisted with its text and image,
and `parse_state` makes re-parse requests idempotent. A document is parsed once and read from
the database forever after.

We deliberately did **not** use liteparse's Redis cache:

| | liteparse + Redis | hawkeye's `parses` table |
|---|---|---|
| Lifetime | 1 hour TTL | permanent |
| Availability | only in an unpublished build that doesn't run under Node | already in the schema |
| Cost | extra service, password, volume, chart complexity | none — the rows exist anyway |
| Queryable | no | yes, it's your data |

Measured for reference: a Redis-warm repeat parse was 9 ms against 33 s cold. A `SELECT` on
`parses` is in the same class, without the moving part. Two documents with identical bytes never
reach liteparse twice anyway — SHA-256 dedup stops that at upload.

Re-parsing the same document with *different* options is a genuine re-parse. That's correct: a
`parses` row holds one representation.

---

## Architecture rules that matter here

Full detail in [AGENTS.md](../AGENTS.md); the ones that bite:

- **`entity` imports nothing inward.** This is what keeps the dependency graph acyclic.
- **Only `repository` may import `infra` or `integrations`.** No service, usecase, or presenter
  ever touches a raw `*sqlx.DB` or an HTTP sidecar client.
- **`integrations/<tool>/`** holds everything for a third-party service — the client and its
  deploy assets. `infra/` is for what hawkeye owns (DB, storage). Swapping liteparse for another
  parser touches its directory and the repository consuming it, nothing else.
- **Errors are always wrapped** (`fmt.Errorf("docs.GetByID: %w", err)`); domain errors live in
  `entity/errors.go` and are matched with `errors.Is` at the presenter.
- **Sidecar fakes use hand-written upstream JSON literals**, never the client's own structs —
  sharing the struct makes the test pass even when the field names are wrong. Given that
  liteparse spells the same concept `pageNum`, `pageNumber`, and `page_number` across three
  endpoints ([01](01_running_liteparse.md#response-casing-is-inconsistent--verified)), this rule
  is doing real work.

---

## Next

- [05 · Troubleshooting](05_troubleshooting.md)
- [06 · Next: gRPC](06_next_grpc.md)
