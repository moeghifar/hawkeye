# AGENTS.md

Entrypoint for AI coding agents working in this repo. Read this first.

This file holds **how we write code here** — nothing else. Product scope, data model, API
design, and milestones live in the brain vault (`research/` → `plan/` → `backlog/`), whose
location is in `.specify/AGENTS.md` (gitignored, never pushed). Read the current `backlog/`
card at the start of a session for *what* to build; read this file for *how*.

---

## Stack

Go · [Fiber v3](https://github.com/gofiber/fiber) · [bun](https://bun.uptrace.dev) with
`pgdialect`/`pgdriver` over PostgreSQL · `github.com/moeghifar/libgo` (shared toolkit).

Repositories use bun as a query runner, not as an ORM: raw SQL through `bun.NewRaw`, scanned
into repository models. There is no second driver — PostgreSQL is the only store.

Reference implementation of the structure below: `github.com/moeghifar/mariana`. When a
layout or wiring question comes up, copy mariana rather than inventing a variant.

### libgo — use it instead of rolling your own

| Need | Use |
| --- | --- |
| Env/config loading | `libgo/pkg/envy` — `envy.Load(&cfg)`, tags `env` / `default` / `required` |
| CLI commands | `libgo/pkg/climd` — `climd.AppConfig{Commands: []climd.Command{...}}`, `climd.Execute(app)` |

Build with `-tags libgo_envy_slim` in containers to drop `.env`/godotenv support.

---

## Layout

```
main.go          entry point: config.Load() -> inject AppVersion -> cmd.Init(conf)
api/             openapi.yaml (hand-written, the contract) + the routes serving it
cmd/             one file per command (cmd.go, serve.go, migration.go); built on climd
config/          typed Config struct, loaded by envy; imports only libgo + stdlib
infra/           external handles: Postgres (bun + pgdialect), object storage, and the
                 liteparse client. One file per resource, each behind an interface
integrations/    deploy assets for third-party services (liteparse compose.yaml, policy.xml)
lib/             process-wide foundation: slog setup, dependency-free helpers (paginate)
migrations/      embedded bun SQL migrations (migrations/sql); run via `db up`, and on boot
                 when FF_RUN_MIGRATION is on
module/hawkeye/  the module: docs and parses bounded contexts, plus stats
```

Each module is a vertical slice with five layers:

| Layer | Role | May import |
| --- | --- | --- |
| `entity` | pure domain types | nothing inward (stdlib / `lib` only) |
| `repository` | persistence for one model/table | `entity`, `infra`, `integrations`, `lib` |
| `service` | domain logic for one aggregate | `entity`, its own `repository`, `lib` |
| `usecase` | application logic; orchestrates services | `entity`, `service` interfaces, `lib` |
| `presenter` | transport adapters (api/cli/worker) | `entity`, `usecase` interfaces, `lib` |

`module.go` wires the layers. Each layer's `interface.go` declares the contract it exposes
upward; the layer above depends on that interface, never the concrete struct.

### Non-negotiable boundaries

1. **`entity` imports nothing inward.** Repository/service map *into* entity types. This is
   what keeps the graph acyclic.
2. **Only `repository` may import `infra`.** No service, usecase, or presenter ever touches a
   raw `*bun.DB`, an HTTP sidecar client, or a storage handle.
3. **A module never imports another module's internals** — cross-module calls go through the
   other module's published `usecase` interface (or a job on a queue).
4. **`lib` imports no app package.** It may import third-party libs including libgo; pass it
   plain option structs, not `config.Config`.
5. **Construction is bottom-up, data flow is top-down.** `serve` builds
   `lib → infra → repository → service → usecase → presenter`; a request travels the reverse.

### Persistence rule

PostgreSQL only, through bun. There is no second driver and no runtime switch.

- One repository interface, one implementation. SQL is written for Postgres — `RETURNING`,
  partial unique indexes and `ON CONFLICT` are all fair game.
- Migrations live in `migrations/sql/` in bun's format: `<timestamp>_<name>.tx.up.sql` and a
  matching `.down.sql`. Statements are separated with `--bun:split`.
- Tables are prefixed `hawkeye_` — the module is designed to be lifted into a host service
  whose other modules share the database.

---

## Conventions

- **Errors:** always wrap — `fmt.Errorf("docs.GetByID: %w", err)`. Never a bare `return` with
  named error returns; never a swallowed error. Domain errors live in `entity/errors.go` and
  are matched with `errors.Is` at the presenter, which maps them to status codes.
- **Context first:** every method that does I/O takes `ctx context.Context` as its first arg.
- **DB access is bun only** — no raw `database/sql` handles outside `infra`, and raw SQL
  through `bun.NewRaw` rather than the query builder.
- **Migrations are append-only.** Never edit one that has been applied; add a new one.
- **Config fails fast:** `Load()` panics on a bad env. Don't add fallbacks that let the service
  boot half-configured — an unsupported `SASN_STORAGE_TYPE` is a startup error.
- **Logging** is stdlib `slog`, configured once in `lib.Init`. No `fmt.Println`, no logger
  passed through function signatures.
- **IDs are UUIDv7** — time-sortable, which is what keyset pagination leans on.
- **Pagination** uses `lib/paginate`: offset (capped at 10k) and cursor (`created_at`,`id`).
  Don't hand-roll a third scheme.
- **A new route means an `api/openapi.yaml` edit in the same change.** The spec is hand-written
  and is the contract; `api/api_test.go` fails when it and the router disagree, in either
  direction. Descriptions containing a comma must be quoted — inside a `{ }` flow mapping an
  unquoted comma silently becomes a second key.
- **Naming:** a package's entrypoint file matches the package name (`cmd/cmd.go`, `lib/lib.go`,
  `module/hawkeye/module.go`).
- Run `gofmt` and `go vet`; keep exported identifiers documented where the name isn't obvious.

## Sidecars

Parsing and OCR are **external services**, not Go code: `liteparse` (`POST /parse`,
`/screenshots`, `/is-complex`) and a PaddleOCR server that implements liteparse's OCR API spec.
hawkeye is the document/resource bridge — it never OCRs anything itself; liteparse calls the
OCR server, so there is no OCR client in Go at all.

The Go client for a sidecar lives in `infra/` alongside the other external handles
(`infra/liteparse.go`), because a repository reaches for it exactly the way it reaches for the
database or the object store. What is service-specific and *not* Go lives under
`integrations/<tool>/`: its `compose.yaml` (pulled into the root stack with compose's
`include:`) and any config file the container needs, such as liteparse's `policy.xml`.

Sidecar clients are consumed only by a repository, and every response shape must be checked
against upstream source before it is trusted. Runtime endpoints belong in `config`, never
hardcoded in the client.

## Testing

- Table-driven tests, stdlib `testing` — no assertion framework.
- Mock at layer interfaces (`interface.go`), not at the DB.
- Fakes for sidecars emit **hand-written upstream JSON literals**, never the client's own
  structs — sharing the struct makes the test vacuous (it passes even when the field names are
  wrong, which is how a whole parse pipeline once shipped broken).
- Anything touching real Postgres or a real sidecar is an integration test and must clean up
  after itself.
- **Run the tests and vet before reporting a task complete.** Report failures with their
  output; do not work around them. If something could not be run (no Docker, no Postgres), say
  so explicitly and call it unproven — not done.

## Working agreement

- **Ask before:** adding a dependency, editing an applied migration, changing the layer
  boundaries above, or widening scope beyond the task as stated.
- **Don't:** commit or push unless asked; create files the task doesn't need; add speculative
  abstractions (an interface with one implementation, a config knob for a constant).
- **Do:** read the backlog card for scope; match surrounding code style; keep the diff
  minimal and reviewable.
