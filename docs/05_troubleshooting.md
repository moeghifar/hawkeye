# 05 · Troubleshooting

Failures we have actually hit, with the exact error text. Search for the string you saw.

---

## Known limitation: direct image uploads (PNG/JPG) return 500

```
Error: conversion error: Command failed: convert: attempt to perform an operation
not allowed by the security policy `PDF' @ error/constitute.c/IsCoderAuthorized/426
```

**Cause.** liteparse 2.4.0 converts image inputs to PDF by shelling out to ImageMagick, and the
Debian base ships a hardened policy that denies the PDF coder outright. The compose file follows
upstream's example, which does not override that policy.

**Scope — this only affects images uploaded directly.** PDFs and Office documents parse
normally, and OCR of scanned *pages inside a PDF* is unaffected, because those are rasterised
internally rather than converted by ImageMagick. `POST /screenshots` is also unaffected.

**Workarounds today:**

- Convert images to PDF before upload (one-page PDF wrapper), then parse that.
- Or mount a permissive policy at `/etc/ImageMagick-6/policy.xml` re-enabling PDF read/write.
  Verified to fix it — the same image, run with and without such a mount, parsing one PNG:

  ```
  WITH policy override    -> HTTP 200 OK
  WITHOUT policy override -> HTTP 500 (the error above)
  ```

**The real fix is a version bump.** liteparse ≥ 2.8.0 converts images to PDF natively in Rust and
drops the ImageMagick dependency entirely. The build currently resolves **2.4.0**:

```bash
docker compose exec hawkeye-liteparse \
  node -e "console.log(require('/app/node_modules/@llamaindex/liteparse/package.json').version)"
```

Re-check after any rebuild — once it crosses 2.8.0 this limitation disappears with no config
change. Upstream's `package.json` declares `"@llamaindex/liteparse": "^2.4.0"`, so a rebuild with
a refreshed lockfile is what moves it.

---

## The OCR sidecar is healthy but every /ocr returns 500

> Applies only when you have restored an OCR sidecar — there is none in the compose stack
> right now ([03](03_running_the_stack.md#ocr-is-not-in-the-stack)).

```
NotImplementedError: (Unimplemented) ConvertPirAttribute2RuntimeAttribute
not support [pir::ArrayAttribute<pir::DoubleAttribute>] (onednn_instruction.cc)
```

**Cause.** PaddlePaddle's oneDNN (MKL-DNN) kernels crash under the new PIR executor on some
CPUs. `GET /health` still passes, so the container reports **healthy while every request fails**.

**Fix.** Set this on the OCR service:

```yaml
environment:
  PADDLE_PDX_ENABLE_MKLDNN_BYDEFAULT: "False"
```

A global `FLAGS_use_mkldnn=0` does **not** work — paddlex re-enables it at the predictor level,
so this is the flag that wins.

---

## /parse returns 500 Internal Server Error on a scanned document

```
[ocr] failed for page 1: error sending request for url
(https://github.com/tesseract-ocr/tessdata_best/raw/main/eng.traineddata)
Error: OCR failed: OCR failed for all 1 page(s)
```

**Cause.** No `ocrServerUrl`, so OCR fell back to bundled Tesseract — and bundled
Tesseract **downloads its language data from GitHub on first use**. A fresh container with no
egress (air-gapped, firewalled, rate-limited, or offline) cannot fetch `eng.traineddata`, every
page's OCR fails, and because `ocrFailureFatal` defaults to `true` the whole parse returns 500
rather than silently emitting blank pages.

The HTTP response body is a generic `Internal Server Error` HTML page — the real reason is only
in the container log:

```bash
docker compose logs hawkeye-liteparse | grep -i ocr
```

**This is the expected failure for scanned documents right now**, because the compose stack has
no OCR sidecar ([03](03_running_the_stack.md#ocr-is-not-in-the-stack)).

**Fix**, in order of preference:

- Route OCR at a server that needs no download at parse time — a restored PaddleOCR sidecar, or
  a hosted liteparse that brings its own:

  ```bash
  -F 'config={"ocrEnabled":true,"ocrServerUrl":"http://your-ocr:8829/ocr","ocrLanguage":"en"}'
  ```

- `{"ocrEnabled": false}` if the document has a real text layer and you don't need OCR.
- Pre-seed `.traineddata` into the image and set `TESSDATA_PREFIX`, if you must use Tesseract.

This is the strongest practical argument for a sidecar: the bundled engine's default path
depends on a runtime download from the public internet, on every cold container.

---

## Parsing succeeds but raw_txt is empty

**Cause.** The parse DPI is too low. OCR needs a raster it can actually read, and below roughly
120 DPI it returns *nothing at all* — no error, no warning, just an empty page.

Measured on one scanned page, `/parse` with OCR enabled:

| DPI | text | text items |
|---|---|---|
| 72 | 0 chars | 0 |
| 100 | 0 chars | 0 |
| 120 | 6117 chars | 87 |
| 150 (default) | 6462 chars | 83 |

**Fix.** Keep `HAWKEYE_LITEPARSE_PARSE_DPI` at 150. To shrink stored images, lower
`HAWKEYE_LITEPARSE_SCREENSHOT_DPI` instead — that raster is never OCR'd, which is exactly why hawkeye
keeps the two settings apart.

This is worth knowing when tuning for cost: DPI looks like a pure size/quality dial, and it is
one for screenshots, but for OCR it is a cliff.

---

## OCR output is poor, or in the wrong language

**First check `ocrServerUrl` actually reached liteparse.** Without it, liteparse falls back to
bundled Tesseract, succeeds, and reports nothing. Proof lives in the OCR server's own log —
look for `POST /ocr`; no such line means your OCR server was never called.

**Then check `ocrLanguage`.** It defaults to Tesseract-style `eng`, while PaddleOCR expects `en`.
The bundled server maps `eng → en`, but pass `en` (or `zh`, `ja`, …) explicitly.

---

## The first parse takes minutes

With an OCR sidecar restored, it is downloading models on first use — watch its log. PaddleOCR
persists them in a volume, so this is a once-per-volume cost and `docker compose down -v`
forces a re-download.

Without OCR in the stack, a slow first parse is liteparse rendering pages, and
`ocr_page_count` on the document tells you how much of it needed OCR it could not do.

---

## Repeat parses are not faster

Expected. The published liteparse image has **no cache** — it is compiled out
([01](01_running_liteparse.md#two-things-to-know-about-the-published-rest-image)). Caching is
hawkeye's `hawkeye_pages` table ([04](04_running_hawkeye.md#where-caching-lives)). If repeat requests
are reaching liteparse at all, hawkeye's lookup is being skipped.

---

## liteparse crashes on boot with ERR_MODULE_NOT_FOUND

```
Error [ERR_MODULE_NOT_FOUND]: Cannot find module '/app/src/utils' imported from /app/src/index.ts
```

**Cause.** You are running the *full* server (`src/index.ts`) instead of the published slim
image. `src/index.ts` uses extensionless imports that Node's ESM resolver rejects; upstream
presumably only ran it under Bun.

**Fix.** Use the published image (`CMD node dist/slim.js`). If you genuinely need the full build,
`node --import jiti/register src/index.ts` boots it — but you lose nothing by using slim, since
its only extra is the Redis cache we deliberately don't use.

---

## liteparse exits with ERR_PNPM_IGNORED_BUILDS

```
[ERR_PNPM_IGNORED_BUILDS] Ignored build scripts: esbuild@0.28.1, protobufjs@7.6.4
[ERROR] Command failed with exit code 1: … pnpm.mjs install
```

**Cause.** `pnpm run start` performs a deps-status check that shells out to `pnpm install`
*inside the container*. Same root cause as above: you're on a self-built full image.

**Fix.** Use the published image.

---

## Compose says the image is not found or the digest doesn't match

The pinned digest no longer exists, or you're on a platform it wasn't built for (it is
`linux/amd64` + `linux/arm64` only).

```bash
docker pull ghcr.io/run-llama/liteparse-server:main
docker inspect --format '{{index .RepoDigests 0}}' ghcr.io/run-llama/liteparse-server:main
```

Update the digest in `docker-compose.yml`, then re-run the checks in
[03](03_running_the_stack.md#verify-the-engine) before committing — `main` is a moving tag and
upstream has shipped a broken `main` before.

---

## Office documents fail to parse

The image must contain LibreOffice. Confirm:

```bash
docker compose exec hawkeye-liteparse soffice --version
# LibreOffice 7.4.7.2 40(Build:2)
```

If this is empty you are on `liteparse-base` or another image without it
([01](01_running_liteparse.md#which-image-and-why)).

---

## A field is missing from the parse output

Most PDF extras are **opt-in**: images, annotations, form fields, structure trees, vector
graphics, word boxes, text metadata. If you know the data is in the file, you're missing a flag —
see [00 · use case 6](00_usecase.md#use-case-6--extract-the-parts-of-a-pdf-nobody-thinks-about).

Also check casing before concluding a field is absent: `/parse` returns `pageNum`, `/is-complex`
returns `pageNumber`, `/screenshots` returns `page_number`
([01](01_running_liteparse.md#response-casing-is-inconsistent--verified)).

---

## Hawkeye panics at startup

Config is fail-fast by design — `Load()` panics rather than booting half-configured. Usual
causes: an unsupported `SASN_STORAGE_TYPE` (only `s3` and `local`), an unreachable
`SASN_DB_DSN`, or a bucket the configured key cannot list. The message names the variable.

---

## Upload returns 500 with the compose stack

Almost always the Garage keys. hawkeye starts before they exist — it has to, because they are
issued by a service that must already be running — so it serves `/health` happily and fails at
the first write.

```bash
docker compose exec hawkeye env | grep STORAGE_S3
```

Empty `SASN_S3_ACCESS_KEY` means `garage-init` was never run, or its output never reached
compose:

```bash
./infra/garage/garage-init.sh                         # idempotent, prints the keys
# put them in .env, then:
docker compose up -d hawkeye                          # re-reads the environment
```

`docker compose restart hawkeye` is **not** enough — restart reuses the old environment.

If the keys are set and it still fails, the bucket is missing: hawkeye never creates one, on
purpose. `garage-init` creates it, so re-running it fixes that too.

---

## Upload returns 500 after `docker compose down -v`

`-v` deletes the Garage volumes, and the key you saved in `.env` lived in them. The old
credentials now point at nothing. Re-run `garage-init`, replace both values in `.env`, and
`docker compose up -d hawkeye`. The database is gone too — re-run `hawkeye-migrate` first.

---

## Migrations fail with `syntax error at end of input`

The migration runner splits a file on `;`. It strips comments **before** splitting, so a
semicolon inside a `--` comment is safe — but a semicolon inside a **string literal** still
cuts a statement in half, and the resulting error points at the fragment, not the cause.

`go test ./migrations/...` walks every embedded migration and checks the statements are
balanced, so this is caught before it reaches a database.

---

## A parse fails and the document goes back to IDLE

Expected: there is no `FAILED` state yet. The reason is on the API rather than only in the log:

```bash
curl -s "localhost:8080/api/hawkeye/doc/$DOC/parse" | jq -r '.error'
```

`liteparse returned 4 of 5, page 13 missing` means a short response — the batch is rejected
rather than silently storing a gap. Re-submit `POST /parse`: the run resumes from the pages
already stored, so it costs one batch, not the whole document.

An `IDLE` document with an empty `error` was simply never parsed.
