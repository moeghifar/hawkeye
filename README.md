# Hawkeye

A Go service that owns documents end to end: **upload → parse every page (text + page image) →
store**. It orchestrates, it does not parse — layout extraction is delegated to
[liteparse](https://github.com/run-llama/liteparse), and OCR to a PaddleOCR sidecar that
liteparse itself calls.

Upload a document once (deduplicated by SHA-256); hawkeye stores the bytes in switchable object
storage and the metadata in one `docs` row. Parsing is an async, idempotent job that expands the
document into one `parses` row **per page**, each holding that page's raw image and raw text,
while `docs` carries live progress (`parse_state`, `total_page`, `page_parsed`,
`page_parsed_percentage`). The same schema runs on SQLite and PostgreSQL.

## Why

Most document-parsing stacks make you choose between a cloud API you can't run offline and a
pile of Python you have to babysit. Hawkeye is neither: three containers, no API keys, no GPU
required, and the parsed output lands in your own database in a shape you can query.

## Stack

| | |
|---|---|
| Language / framework | Go · [Fiber v3](https://github.com/gofiber/fiber) · [sqlx](https://github.com/jmoiron/sqlx) (no ORM) |
| Database | SQLite **and** PostgreSQL, switched by `DB_DRIVER` |
| Parsing | [liteparse-server](https://github.com/run-llama/liteparse-server) over HTTP |
| OCR | [PaddleOCR](https://github.com/run-llama/liteparse/tree/main/ocr/paddleocr) sidecar, called by liteparse |
| Object storage | `local` today; `s3` (GarageFS, MinIO, AWS, OSS, GCS) next |
| IDs | UUIDv7 — time-sortable, so keyset pagination is free |

## Quick start

```bash
docker compose up -d      # hawkeye-liteparse :5707 + hawkeye-paddleocr :8829 — no .env, no secrets
go run . migration up     # migrations never run on boot
go run . serve            # hawkeye on :8080
```

```bash
curl -F "file=@invoice.pdf" http://localhost:8080/docs
curl http://localhost:8080/docs
```

First boot builds the PaddleOCR image and the first OCR request downloads its models — both are
one-time. Full walkthrough, configuration, and troubleshooting: **[docs/](docs/README.md)**.

## API

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/health` | Liveness + version |
| `POST` | `/docs` | Upload a document (multipart `file`, optional `name`) |
| `GET` | `/docs` | List — offset (`?page=&limit=`, max 10k) or cursor (`?cursor=`) |
| `GET` | `/docs/:id` | Document detail + parse progress |
| `DELETE` | `/docs/:id` | Soft delete |

Planned, not yet built: `POST/GET /docs/:id/parses`, `/reasons`, `/prompts`.

## Status

**MVP, under active development.** Working: the `docs` module end to end (upload, SHA-256 dedup,
extension validation, offset + cursor pagination, soft delete, local storage, dual-driver
migrations), and the parser engine — `/screenshots` → `/is-complex` → `/parse` with OCR through
PaddleOCR, verified against the pinned upstream image.

Not yet built: the `parses` module and table, the liteparse client under
`integrations/liteparse/`, the async parse worker, a `Dockerfile`, `STORAGE_TYPE=s3`, and the
`/reasons` + `/prompts` features. (There is no OCR client — liteparse calls PaddleOCR itself.)

## Documentation

Everything lives in **[docs/](docs/README.md)**, meant to be read in order:

| # | Document | Covers |
|---|---|---|
| [00](docs/00_usecase.md) | What liteparse can do | Capabilities, output shapes, worked examples — **start here** |
| [01](docs/01_running_liteparse.md) | Running liteparse | Image choice, pinning, endpoints, every config option |
| [02](docs/02_running_paddleocr.md) | Running PaddleOCR | Build, OCR contract, wiring, languages |
| [03](docs/03_running_the_stack.md) | Running the stack | `docker compose up`, verified end to end |
| [04](docs/04_running_hawkeye.md) | Running hawkeye | Config, migrations, parse flow, caching |
| [05](docs/05_troubleshooting.md) | Troubleshooting | Real failures with exact error text |
| [06](docs/06_next_grpc.md) | Next: gRPC | The `liteparse-grpc` swap and when it pays off |

- **[AGENTS.md](AGENTS.md)** — repository conventions and architecture rules

## License

[Apache License 2.0](LICENSE) — see [NOTICE](NOTICE) for the third-party services hawkeye
orchestrates but does not bundle.
