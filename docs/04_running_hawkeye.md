# 04 · Running Hawkeye

The orchestrator. Go · Fiber v3 · bun over PostgreSQL. Port 8080.

Start the engine first ([03](03_running_the_stack.md)) — hawkeye is useless without it.

---

## Run it

```bash
go build ./... && go vet ./...
go run . db up            # optional — serve applies them itself unless FF_RUN_MIGRATION=false
go run . serve            # HTTP presenter on :8080
```

`serve` builds `lib → infra → repository → service → usecase → presenter` and blocks until
SIGINT/SIGTERM, then shuts the HTTP server down gracefully.

```bash
curl localhost:8080/health
# {"status":"ok","version":"…"}
```

Postgres and an S3 bucket must both be reachable — the object store is checked at boot, not on
the first upload. `docker compose up -d hawkeye-postgres hawkeye-garage hawkeye-liteparse`
gives you all three; see [03](03_running_the_stack.md).

### In a container

```bash
docker build -t hawkeye:dev --build-arg VERSION=$(git describe --tags --always) .
docker run --rm -p 8080:8080 -e HAWKEYE_LITEPARSE_URL=http://host.docker.internal:5707 hawkeye:dev
```

The image is distroless and CGO-free (every dependency is pure Go), and builds with
`-tags libgo_envy_slim` so `.env`/godotenv support is dropped — in a container the environment
comes from the orchestrator, and reading a stray `.env` would be a surprise. `db up` is the
same binary: `docker run --rm hawkeye:dev db up`.

---

## Configuration

Loaded once at boot by [`libgo/pkg/envy`](https://github.com/moeghifar/libgo), from the
environment and from a `.env` file if one is present.
**`Load()` panics on a bad value** — a service that boots half-configured is worse than one that
refuses to start.

```bash
cp .env.example .env      # every variable below, with its default and why it matters
```

`.env` support is compiled out of the container image (`-tags libgo_envy_slim`), so it is a
local-development convenience only — in a container the environment comes from the
orchestrator.

| Variable | Default | Notes |
|---|---|---|
| `APP_NAME` | `hawkeye` | |
| `APP_ENV` | `local` | |
| `APP_PORT` | `8080` | |
| `SASN_DB_DSN` | `postgres://postgres:postgres@localhost:5432/hawkeye?sslmode=disable` | The only store |
| `SASN_DB_MAX_POOL` | `10` | |
| `SASN_STORAGE_TYPE` | `s3` | `s3` \| `local` — anything else is a startup error |
| `SASN_STORAGE_LOCAL_PATH` | `./storage` | `local` only |
| `SASN_S3_BUCKET` | `hawkeye` | The bucket must already exist — hawkeye never creates one |
| `SASN_S3_ENDPOINT` | *(unset)* | Leave unset for real AWS. Garage/MinIO need it, e.g. `http://hawkeye-garage:3900` |
| `SASN_S3_REGION` | `garage` | Set to the real region on AWS |
| `SASN_S3_ACCESS_KEY` | *(unset)* | Unset falls back to the SDK's default chain (env, shared config, instance role) |
| `SASN_S3_SECRET_KEY` | *(unset)* | |
| `SASN_S3_PATH_STYLE` | `true` | Garage and MinIO have no per-bucket DNS. Set `false` for real AWS |
| `HAWKEYE_UPLOAD_MAX_SIZE_MB` | `64` | Also sets Fiber's body limit |
| `HAWKEYE_UPLOAD_ALLOWED_EXT` | `pdf,xlsx,docx,txt,pptx,csv,png,jpg,jpeg` | Validated on upload |
| `LOG_LEVEL` | `info` | stdlib `slog` |
| `LOG_FORMAT` | `json` | |
| `HAWKEYE_LITEPARSE_URL` | `http://localhost:5707` | The parser service |
| `HAWKEYE_LITEPARSE_OCR_SERVER_URL` | *(unset)* | Passed to liteparse, which dials it — the address must resolve from **liteparse's** network, not hawkeye's. Unset means liteparse uses its bundled Tesseract. There is **no OCR sidecar in the compose stack right now**, so set this to your own OCR endpoint before parsing scanned documents ([03](03_running_the_stack.md#ocr-is-not-in-the-stack)) |
| `HAWKEYE_LITEPARSE_OCR_LANGUAGE` | `en` | PaddleOCR's code, not Tesseract's `eng` |
| `HAWKEYE_LITEPARSE_TIMEOUT_SECONDS` | `3600` | Covers a whole batch; OCR of five pages takes minutes |
| `HAWKEYE_LITEPARSE_NUM_WORKERS` | `4` | Caps OCR fan-out inside one request |
| `HAWKEYE_LITEPARSE_TRIAGE_MAX_BATCH_SIZE` | `250` | Pages per `/is-complex` window |
| `HAWKEYE_LITEPARSE_PARSE_DPI` | `150` | **Do not lower below 120** — see the note under the parse flow |
| `HAWKEYE_LITEPARSE_SCREENSHOT_DPI` | `100` | Stored page image only; never OCR'd |

## Storage backends

### PostgreSQL

```bash
export SASN_DB_DSN="postgres://user:pass@localhost:5432/hawkeye?sslmode=disable"
go run . db up
```

Postgres is the only store — there is no second driver and no runtime switch, so SQL is written
for Postgres and uses `RETURNING`, partial unique indexes and `ON CONFLICT` freely.

Migrations live in `migrations/sql/` in bun's format — `<timestamp>_<name>.tx.up.sql` plus a
matching `.down.sql`, statements separated by `--bun:split` — and are embedded in the binary.
`serve` applies any pending ones at boot unless `FF_RUN_MIGRATION=false`; bun's lock table keeps
replicas that start together from racing. Scaffold a new one with `go run . db create -n name`.

Every table is prefixed `hawkeye_`, so the module can be lifted into a host service whose other
modules share the database.

### S3-compatible object storage

`SASN_STORAGE_TYPE=s3` covers GarageFS, MinIO, AWS S3, Alibaba OSS and GCS through one
implementation — they differ only in endpoint, region and bucket addressing.

```bash
export SASN_STORAGE_TYPE=s3
export SASN_S3_BUCKET=hawkeye
export SASN_S3_ENDPOINT=http://localhost:3900   # omit for real AWS
export SASN_S3_ACCESS_KEY=… SASN_S3_SECRET_KEY=…
```

The bucket must already exist — hawkeye never creates it, so a missing bucket is a startup
failure rather than a surprise write to a name nobody expected. Boot lists the bucket, so a
wrong endpoint, region or key fails immediately with `storage.Check: …` instead of on the first
upload. The key needs `ListObjects`, `GetObject`, `PutObject` and `DeleteObject`; one without
`DeleteObject` boots and serves reads, then fails `DELETE /doc/:id` and leaves the object
behind.

`SASN_S3_PATH_STYLE` defaults to `true` because Garage and MinIO have no per-bucket DNS.
Set it `false` for real AWS. `SASN_S3_ENDPOINT` takes either a URL (`http://host:3900`) or
a bare `host:port`; the scheme is what decides TLS.

With the keys unset, the IAM/environment credential chain applies — which is what an EC2 or
EKS deployment wants.

---

## API

The contract is an **OpenAPI 3.1 spec**, hand-written at `api/openapi.yaml` and served by the
running service:

| URL | What |
|---|---|
| `localhost:8080/docs` | Browsable reference (Stoplight Elements) — needs egress for the viewer bundle |
| `localhost:8080/openapi.yaml` | The spec itself, for generating clients |

```bash
npx openapi-typescript http://localhost:8080/openapi.yaml -o src/api.d.ts   # typed client
```

A Go test (`api/api_test.go`) compares the spec against the routes the app actually registers
and fails in **both** directions — an undocumented route, or a documented path nothing serves.
That is what makes a hand-written spec safe to trust.

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/health` | Liveness + version |
| `GET` | `/docs`, `/openapi.yaml` | API reference and spec |
| `POST` | `/api/hawkeye/doc` | Upload (multipart `file`, optional `name`, `tags`, `category`, `auto_parse`) |
| `GET` | `/api/hawkeye/doc` | List — offset or cursor |
| `GET` | `/api/hawkeye/doc/:id` | Detail + parse progress |
| `DELETE` | `/api/hawkeye/doc/:id` | Soft delete |
| `PUT` | `/api/hawkeye/doc/:id/tags`, `/category` | Classify a document |
| `POST` | `/api/hawkeye/doc/parse` | Queue one or many documents; `202` immediately |
| `GET` | `/api/hawkeye/doc/:id/parse` | Parse progress for one document |
| `GET` | `/api/hawkeye/doc/:id/page` | Pages of a document — offset or cursor |
| `GET` | `/api/hawkeye/doc/:id/page/{id,no}/…` | One page, by page id or page number |
| `GET` | `/api/hawkeye/doc/:id/page/{id,no}/…/image` | Page render as `image/png` |
| `GET`/`POST`/`PATCH`/`DELETE` | `/api/hawkeye/taxonomy…` | Tags and categories |
| `GET` | `/api/hawkeye/stats` | Instance-wide counters |

```bash
curl -F "file=@invoice.pdf" localhost:8080/api/hawkeye/doc
curl "localhost:8080/api/hawkeye/doc?limit=20&offset=0"    # offset, capped at 10k
curl "localhost:8080/api/hawkeye/doc?cursor=<cursor>"      # keyset on (created_at, id)
curl localhost:8080/api/hawkeye/doc/<id>
```

`POST /doc/parse` takes **many** ids and is partially acceptable: an unknown id does not reject
its neighbours, and each entry reports its own outcome.

```jsonc
// 202 Accepted
{ "data": [
    { "doc_id": "0193…a1", "accepted": true,  "parse_state": "PARSING" },
    { "doc_id": "0193…b7", "accepted": false, "reason": "already_parsing" },
    { "doc_id": "nope",    "accepted": false, "reason": "not_found" }
  ],
  "meta": { "requested": 3, "accepted": 1 } }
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

`POST /doc/parse` returns in milliseconds; the work happens in background pools, because a
real document takes minutes.

1. `POST /doc` — upload, dedup, store bytes, one `hawkeye_documents` row.
2. `POST /doc/parse` with `{"doc_id": [...]}` — claim each document (atomically, so a
   double-submit cannot start two jobs), queue it, return `202` with `parse_state=PARSING`.
   This is the only way to start a parse, for one document or for fifty; a list of one is the
   same request.
3. A triage runner walks the document with `/is-complex` in windows of
   `HAWKEYE_LITEPARSE_TRIAGE_MAX_BATCH_SIZE` pages → page count, per-page `needsOcr`, and
   liteparse's `reasons`. It runs **on every attempt**: it is the only source of that metadata,
   so running it unconditionally keeps it uniform across every document and every retry.
4. Pages already stored are subtracted — a retry re-parses only what is missing.
5. `total_page`, `ocr_page_count` and `parse_started_at` are written **before any page**, so the
   percentage has a denominator from the first poll and a resumed run reports its real progress
   instead of dropping back to 0%.
6. Each window's pages are handed to the parse pools as they are discovered, so parsing overlaps
   triage instead of waiting for the whole walk. OCR and non-OCR pages go to **separate pools**
   and are never mixed in one call.
7. Per batch: `/parse` for text and markdown, and — on its own pool — `/screenshots` for images,
   then one `hawkeye_pages` row per page and a progress bump on the document. A batch that comes
   back **short** is an error, not a success.
8. `parse_state=FINISHED` only once the stored page count equals `total_page`.

Step 8 is the invariant worth knowing: a document cannot reach `FINISHED` while pages are
missing. A failure instead resets it to `IDLE` with the reason in `parse_error`, keeping every
page already written — so the next run resumes rather than restarts. On startup, anything left
in `PARSING` by a dead process is released the same way.

| Table | Holds |
|---|---|
| `hawkeye_documents` | the document, its progress (`parse_state`, `total_page`, `page_parsed`, `page_parsed_percentage`, `ocr_page_count`) and its run record (`parse_attempt`, `parse_error`, `parse_started_at`, `parse_finished_at`) |
| `hawkeye_pages` | one page: `page`, `raw_txt`, `raw_md`, `raw_img` (an object-storage key), plus provenance — `needs_ocr`, `ocr_reasons`, `char_count`, `img_bytes`, `parse_dpi`, `duration_ms` |
| `hawkeye_taxonomies` | tags and categories in one table, told apart by `type`; `hawkeye_document_taxonomies` is the edge, with at most one category per document |

### Reading the metadata

Everything above is on the API, which is what makes a run measurable rather than merely
watchable:

```bash
curl -s localhost:8080/api/hawkeye/doc/$DOC | jq '{ocr_page_count, total_page, parse_duration_ms, parse_attempt, parse_error}'
# {"ocr_page_count": 27, "total_page": 121, "parse_duration_ms": 186000, "parse_attempt": 1, "parse_error": ""}

curl -s "localhost:8080/api/hawkeye/doc/$DOC/page?limit=3" | jq '.data[] | {page, needs_ocr, ocr_reasons, char_count, duration_ms}'
# {"page": 1, "needs_ocr": true, "ocr_reasons": ["scanned"], "char_count": 1840, "duration_ms": 102000}
```

`ocr_page_count` is what explains a slow run: OCR pages take ~1.7 min each, plain pages return
in milliseconds. `parse_dpi` on each row records what produced it — the one time `raw_txt` came
back empty, DPI was the cause and nothing recorded which DPI had been used.

### Why OCR and non-OCR pages run in separate pools

Measured on a 121-page report where 27 pages needed OCR: **94 pages were done in 30 seconds**,
taking the bar to 78% while the OCR batches ground through the rest. One shared pool would let
the slowest kind of work starve the rest, and the UI would crawl from 0%. The pools are sized
independently for the same reason — the OCR one is deliberately small, because OCR is what
saturates the parser's sidecar and queueing more of it does not make it finish sooner.

### Why there are two DPI settings

`HAWKEYE_LITEPARSE_PARSE_DPI` renders the raster OCR reads; `HAWKEYE_LITEPARSE_SCREENSHOT_DPI` renders the image
you store. They are separate because **OCR silently returns nothing at low DPI** — measured on a
scanned page: 72 and 100 produced *zero* text items, 120 produced text, 150 is the default with
margin. Lowering the parse DPI to save space empties `raw_txt` without any error. The screenshot
is never OCR'd, so it can stay at 100.

---

## Where caching lives

**In hawkeye, in the `hawkeye_pages` table.** Every parsed page is persisted with its text and image,
and `parse_state` makes re-parse requests idempotent. A document is parsed once and read from
the database forever after.

We deliberately did **not** use liteparse's Redis cache:

| | liteparse + Redis | hawkeye's `hawkeye_pages` table |
|---|---|---|
| Lifetime | 1 hour TTL | permanent |
| Availability | only in an unpublished build that doesn't run under Node | already in the schema |
| Cost | extra service, password, volume, chart complexity | none — the rows exist anyway |
| Queryable | no | yes, it's your data |

Measured for reference: a Redis-warm repeat parse was 9 ms against 33 s cold. A `SELECT` on
`hawkeye_pages` is in the same class, without the moving part. Two documents with identical bytes never
reach liteparse twice anyway — SHA-256 dedup stops that at upload.

Re-parsing the same document with *different* options is a genuine re-parse. That's correct: a
page row holds one representation.

---

## Architecture rules that matter here

Full detail in [AGENTS.md](../AGENTS.md); the ones that bite:

- **`entity` imports nothing inward.** This is what keeps the dependency graph acyclic.
- **Only `repository` may import `infra`.** No service, usecase, or presenter ever touches a raw
  `*bun.DB` or an HTTP sidecar client.
- **`infra/`** holds every external handle, the liteparse client included (`infra/liteparse.go`):
  a repository reaches for it exactly the way it reaches for the database. What is not Go —
  a sidecar's `compose.yaml` and its config files — lives under `integrations/<tool>/`.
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
