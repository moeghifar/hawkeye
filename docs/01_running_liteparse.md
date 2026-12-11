# 01 · Running liteparse

> **Where its pieces live:** the container definition is
> [`integrations/liteparse/compose.yaml`](../integrations/liteparse/compose.yaml) (with the
> ImageMagick `policy.xml` it needs), the Go client is `infra/liteparse.go`, and every
> `HAWKEYE_LITEPARSE_*` setting is annotated in the root [`.env.example`](../.env.example).
> This document is the deep reference for liteparse's own options and endpoints.

The parser service. Stateless, HTTP, port 5707.

Upstream: [run-llama/liteparse-server](https://github.com/run-llama/liteparse-server) (MIT),
wrapping [`@llamaindex/liteparse`](https://github.com/run-llama/liteparse) (Apache-2.0).

---

## Which image, and why

Upstream publishes four images. Only two are servers:

| Image | What it is | Port | Verdict |
|---|---|---|---|
| `ghcr.io/run-llama/liteparse-server:main` | Express REST | 5707 | **what we run** |
| `ghcr.io/run-llama/liteparse-grpc:main` | gRPC, same three operations | 50051 | [next iteration](06_next_grpc.md) |
| `ghcr.io/run-llama/liteparse:main` | Rust `lit` CLI, `CMD /bin/sh` | — | not a server |
| `ghcr.io/run-llama/liteparse-base:main` | same CLI, no LibreOffice | — | not a server |

All four are multi-arch (`linux/amd64` + `linux/arm64`) and cosign-signed.

### Two things to know about the published REST image

**1. It is the "slim" build** (`CMD node dist/slim.js`). The Redis result cache and the
Redis-backed rate limiter are *compiled out* — not disabled, **absent**. Setting `REDIS_URI` on
it does nothing; no code reads it. This is deliberate on our side: caching belongs to hawkeye
([04](04_running_hawkeye.md)).

**2. There is no rate limiting**, despite upstream's README claiming slim "keeps rate limiting".
`src/slim.ts` imports no limiter at all. Only hawkeye talks to liteparse on an internal network,
so concurrency control belongs in hawkeye's worker (`numWorkers` also caps OCR fan-out).

**3. It bundles `@llamaindex/liteparse` 2.4.0.** That matters for one thing: 2.4.0 still converts
image inputs to PDF via ImageMagick, whose Debian policy blocks the PDF coder, so **direct
PNG/JPG uploads return 500**
([05](05_troubleshooting.md#known-limitation-direct-image-uploads-pngjpg-return-500)). PDFs,
Office documents, and scanned pages inside PDFs are unaffected. Check it after any digest bump:

```bash
docker compose exec hawkeye-liteparse \
  node -e "console.log(require('/app/node_modules/@llamaindex/liteparse/package.json').version)"
```

It **does** ship LibreOffice 7.4.7.2, ImageMagick, and libvips, so Office formats work.

### Don't build it yourself

The full (Redis-enabled) build exists only in upstream's `examples/docker-compose/` and **does
not run under Node**:

- `pnpm run start` triggers a deps-status check that shells out to `pnpm install` inside the
  container and dies on `[ERR_PNPM_IGNORED_BUILDS]`.
- The underlying `node --import ./src/instrumentation.ts src/index.ts` dies on
  `ERR_MODULE_NOT_FOUND: '/app/src/utils'` — `src/index.ts` uses extensionless imports that
  Node's ESM resolver rejects. Upstream presumably only ran it under Bun.

Both were reproduced. Pull the published image.

---

## Pinning

`main` is the **only** tag upstream publishes on any of its images — there are no semver tags.
An unpinned `:main` silently changes what you deploy, so `docker-compose.yml` pins the digest:

```yaml
image: ghcr.io/run-llama/liteparse-server:main@sha256:fdc2a40d68a0e38c0bc9c304e8ef534ad03cd62abf83a18f454b0fa4ba217ac4
```

To move to a newer build:

```bash
docker pull ghcr.io/run-llama/liteparse-server:main
docker inspect --format '{{index .RepoDigests 0}}' ghcr.io/run-llama/liteparse-server:main
```

Paste the result into the compose file, re-run the checks in
[03](03_running_the_stack.md#verify-the-engine), and commit.

---

## Running it standalone

Usually you want the whole stack ([03](03_running_the_stack.md)), but liteparse runs alone with
bundled Tesseract for OCR:

```bash
docker run --rm -p 5707:5707 \
  ghcr.io/run-llama/liteparse-server:main
curl -X POST "http://localhost:5707/parse?markdown=true" -F "file=@doc.pdf"
```

Note that direct image uploads (PNG/JPG) return 500 on this version — see
[05 · Troubleshooting](05_troubleshooting.md#known-limitation-direct-image-uploads-pngjpg-return-500).
PDFs and Office documents are unaffected.

---

## Endpoints

All three take `multipart/form-data` with a `file` field and an optional `config` field holding
a JSON-serialized `LiteParseConfig`.

| Endpoint | Query params | Returns |
|---|---|---|
| `POST /parse` | `text=true` → `text/plain`; `markdown=true` → markdown; neither → JSON pages | see [00](00_usecase.md#use-case-2--structured-pages-with-coordinates) |
| `POST /screenshots` | `pages=1,2,3` (1-based; default all) | NDJSON, one line per page |
| `POST /is-complex` | — | `{ "pages": [ …stats… ] }` |

`400` when `file` is missing. **There is no `/health` endpoint** — the compose healthcheck opens
a TCP connection with `node` instead, because the image has no curl or wget:

```yaml
test: ["CMD", "node", "-e", "require('net').connect(5707,'127.0.0.1')…"]
```

### Response casing is inconsistent — verified

| Endpoint | Casing | Example keys |
|---|---|---|
| `/parse` | **camelCase** | `pageNum`, `textItems`, `fontName` |
| `/is-complex` | **camelCase** | `pageNumber`, `needsOcr`, `textLength` |
| `/screenshots` | **snake_case** | `page_number`, plus `index`, `mimetype`, `data` |

Note `pageNum` (parse) vs `pageNumber` (is-complex) vs `page_number` (screenshots) — three
spellings of the same concept across three endpoints of one service. The Go client must map each
explicitly, and its tests must use hand-written upstream JSON literals so a wrong field name
fails loudly.

---

## Configuration

Passed per request as the `config` form field, camelCase. Full list in
[`config.rs`](https://github.com/run-llama/liteparse/blob/main/crates/liteparse/src/config.rs);
the options that matter day to day:

### OCR

| Option | Default | Notes |
|---|---|---|
| `ocrEnabled` | **`true`** | On because a built-in engine is compiled in |
| `ocrServerUrl` | unset → **bundled Tesseract** | Point at PaddleOCR ([02](02_running_paddleocr.md)). Unset means Tesseract downloads `.traineddata` from GitHub at parse time — a 500 with no egress |
| `ocrLanguage` | `"eng"` | Tesseract-style ISO 639-3 |
| `ocrServerHeaders` | `[]` | Auth headers; ignored unless `ocrServerUrl` is set |
| `ocrFailureFatal` | `true` | Keep it: `false` returns partial documents that look complete |
| `ocrHedgeDelaysMs` | `[]` | e.g. `[0,5000,10000]` — duplicate requests, first wins. For multi-replica OCR in k8s |
| `numWorkers` | cores − 1 | Parallel OCR workers; lower it to protect the OCR server |

### Output

| Option | Default | Notes |
|---|---|---|
| `outputFormat` | `Json` | `?markdown=true` / `?text=true` override it |
| `dpi` | `150` | Render DPI for OCR inputs and screenshots |
| `imageMode` | `Placeholder` | `Off` strips image refs; `Embed` also extracts bytes |
| `extractLinks` | `true` | Renders `[text](url)` in markdown |
| `keepHeadersFooters` | `false` | `true` keeps running header/footer chrome |

### Scope

| Option | Default | Notes |
|---|---|---|
| `targetPages` | all | `"1-5,10,15-20"` |
| `maxPages` | `1000` | |
| `cropBox` | none | Fractions cropped per side |
| `password` | none | Encrypted PDFs |
| `skipDiagonalText` | `false` | Drops watermark-style rotated text |

### Opt-in extraction

`extractImages`, `extractAnnotations`, `extractFormFields`, `extractStructureTree`,
`extractVectorGraphics`, `extractXfaPackets`, `extractTextMetadata`, `emitWordBoxes`,
`includeComplexity` — all `false`. See
[00 · use case 6](00_usecase.md#use-case-6--extract-the-parts-of-a-pdf-nobody-thinks-about).

---

## Resource notes

- **Image size ~962 MB** — LibreOffice and ImageMagick dominate. Budget for it in k8s image pulls.
- **Stateless.** Scale horizontally; no volumes, no affinity.
- **Memory scales with page count and DPI**, since pages rasterise for OCR.
- Parsing is CPU-bound; OCR dominates wall-clock on scanned documents
  (~32 s for one 648×426 page, CPU-only).

---

## Next

- [02 · Running PaddleOCR](02_running_paddleocr.md) — better OCR than bundled Tesseract
- [03 · Running the stack](03_running_the_stack.md) — both together
