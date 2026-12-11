# Hawkeye

A Go service that owns documents end to end: **upload → parse every page (text + markdown +
page image) → store**. It orchestrates, it does not parse — layout extraction is delegated to
[liteparse](https://github.com/run-llama/liteparse), and OCR to a PaddleOCR sidecar that
liteparse itself calls.

Upload a document once (deduplicated by SHA-256); hawkeye stores the bytes in S3-compatible
object storage and the metadata in one `hawkeye_documents` row. Parsing is an async, idempotent
job that expands the document into one `hawkeye_pages` row **per page** — raw text, raw
markdown, a key to the rendered page image, and the provenance of how it was extracted — while
the document row carries live progress (`parse_state`, `total_page`, `page_parsed`,
`page_parsed_percentage`). Documents are classified with tags and categories from one
`hawkeye_taxonomies` table.

## Why

Most document-parsing stacks make you choose between a cloud API you can't run offline and a
pile of Python you have to babysit. Hawkeye is neither: three containers, no API keys, no GPU
required, and the parsed output lands in your own database in a shape you can query.

## Stack

| | |
|---|---|
| Language / framework | Go · [Fiber v3](https://github.com/gofiber/fiber) · [bun](https://bun.uptrace.dev) as a query runner, raw SQL, no ORM |
| Database | PostgreSQL |
| Parsing | [liteparse-server](https://github.com/run-llama/liteparse) over HTTP |
| OCR | [PaddleOCR](https://github.com/run-llama/liteparse/tree/main/ocr/paddleocr) sidecar, called by liteparse — **removed from the stack for now**, see [03](docs/03_running_the_stack.md#ocr-is-not-in-the-stack) |
| Object storage | S3-compatible: Garage locally, MinIO / AWS / Alibaba OSS / GCS remote |
| IDs | UUIDv7 — time-sortable, so keyset pagination is free |

## Quick start

```bash
cp .env.example .env
docker compose up -d                  # hawkeye :8080, postgres :5432, garage :3900, liteparse :5707
./infra/garage/garage-init.sh         # cluster layout, bucket and the dev key — once per machine
```

Migrations run on boot (`FF_RUN_MIGRATION=true`), so there is no separate step. To run from
source against the compose dependencies — the fastest edit-run loop:

```bash
docker compose up -d hawkeye-postgres hawkeye-garage hawkeye-liteparse
go run . serve
```

```bash
curl -F "file=@invoice.pdf" http://localhost:8080/api/hawkeye/doc
curl http://localhost:8080/api/hawkeye/doc
```

The API reference is served by the app itself: **<http://localhost:8080/docs>** (Stoplight
Elements; also `/docs/scalar` and `/docs/redoc`), reading the hand-written
[`api/openapi.yaml`](api/openapi.yaml) from `/openapi.yaml`.

To take one document all the way to extracted text, follow
**[07 · Single-document extraction](docs/07_single_document_extraction.md)** — copy-paste
commands from upload to per-page output. Full configuration and troubleshooting:
**[docs/](docs/README.md)**.

## API

Everything below is mounted under `/api/hawkeye`. Set `API_TOKEN` and every one of them
requires `Authorization: Bearer <token>`; leave it empty and the gate is not mounted at all,
which is fine locally and never in a deployment.

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/health` | Liveness + version (unauthenticated, outside `/api`) |
| `POST` | `/doc` | Upload a document (multipart `file`, optional `name`, `tags`, `category`, `auto_parse`) |
| `GET` | `/doc` | List — offset (`?limit=&offset=`, max 10k) or cursor (`?paginate=cursor`) |
| `GET` | `/doc/:id` | Document detail + parse progress |
| `DELETE` | `/doc/:id` | Soft delete |
| `PUT` | `/doc/:id/tags` | Replace a document's tags |
| `PUT` | `/doc/:id/category` | Set or clear its category |
| `POST` | `/doc/parse` | Queue one or many documents (JSON `{"doc_id": [...]}`); per-document accept/reject |
| `GET` | `/doc/:id/parse` | Parse progress for one document |
| `GET` | `/doc/:id/page` | Pages of a document — offset or cursor |
| `GET` | `/doc/:id/page/id/:pageId` | One page by id: text, markdown, complexity |
| `GET` | `/doc/:id/page/no/:number` | The same page by page number |
| `GET` | `/doc/:id/page/{id,no}/…/image` | The rendered page as `image/png` |
| `GET` | `/taxonomy`, `POST /taxonomy` | List and create tags and categories |
| `GET`/`PATCH`/`DELETE` | `/taxonomy/:id` | Read, rename or remove one entry |
| `GET` | `/stats` | Instance-wide counters, read live from the tables |

```bash
BASE=localhost:8080/api/hawkeye
DOC=$(curl -s -F "file=@scan.pdf" $BASE/doc | jq -r .id)
curl -X POST "$BASE/doc/parse" -H 'content-type: application/json' \
     -d "{\"doc_id\":[\"$DOC\"]}"        # 202, parses in the background
curl "$BASE/doc/$DOC/parse"              # poll until parse_state is FINISHED
curl "$BASE/doc/$DOC/page"               # one entry per page
```

## How a parse runs

A parse moves through three pools, sized separately because their work is not interchangeable:

1. **Triage** calls liteparse's `/is-complex` in windows over the document, discovering the
   page count and which pages need OCR. Pages reach the parse pools one window into the run
   rather than one document, so parsing overlaps triage.
2. **The plain-text pool** takes the pages triage said are digital, in large batches — a
   `/parse` call is dominated by re-uploading the document, so pages are nearly free once a
   call is paid for.
3. **The OCR pool** takes the rest, in batches a fifth of the size: an OCR page costs minutes
   rather than milliseconds, so a smaller batch loses less to a failure.

A fourth pool renders page images via `/screenshots`, so a render never holds a parse runner.
Claiming a document is atomic, so two processes can never take the same one, and anything left
mid-parse by a previous process is released at boot.

## Status

**Working end to end**, verified on real scanned and digital documents: upload with SHA-256
dedup → background parse → one page row per page with text, markdown and a stored image →
progress visible while it runs → taxonomy filtering over the result.

Not yet built: the `/reason` and `/prompt` features, and a gRPC transport (see
[06](docs/06_next_grpc.md)).

## Documentation

Everything lives in **[docs/](docs/README.md)**, meant to be read in order:

| # | Document | Covers |
|---|---|---|
| [00](docs/00_usecase.md) | What liteparse can do | Capabilities, output shapes, worked examples — **start here** |
| [01](docs/01_running_liteparse.md) | Running liteparse | Image choice, pinning, endpoints, every config option |
| [02](docs/02_running_paddleocr.md) | Running PaddleOCR | Build, OCR contract, wiring, languages — not in the stack right now |
| [03](docs/03_running_the_stack.md) | Running the stack | `docker compose up`, verified end to end |
| [04](docs/04_running_hawkeye.md) | Running hawkeye | Config, migrations, parse flow, caching |
| [05](docs/05_troubleshooting.md) | Troubleshooting | Real failures with exact error text |
| [06](docs/06_next_grpc.md) | Next: gRPC | The `liteparse-grpc` swap and when it pays off |
| [07](docs/07_single_document_extraction.md) | Single-document extraction | Copy-paste walkthrough: upload → parse → per-page text and images |

- **[AGENTS.md](AGENTS.md)** — repository conventions and architecture rules

## License

[Apache License 2.0](LICENSE) — see [NOTICE](NOTICE) for the third-party services hawkeye
orchestrates but does not bundle.
