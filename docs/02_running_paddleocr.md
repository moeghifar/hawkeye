# 02 · Running PaddleOCR

> ⚠️ **Not in the compose stack right now.** PaddleOCR was removed from
> `docker-compose.yml` — it is a ~3.8 GB build and the slowest part of a cold start. This
> document is kept as the reference for putting it back, and everything in it is still
> accurate; only the compose service is gone. See
> [03 · OCR is not in the stack](03_running_the_stack.md#ocr-is-not-in-the-stack) for what
> that costs you and the three ways to get OCR back.

The OCR service. Port 8829. **liteparse calls it — hawkeye never does.**

Upstream:
[run-llama/liteparse/ocr/paddleocr](https://github.com/run-llama/liteparse/tree/main/ocr/paddleocr) —
a Flask server wrapping [PaddleOCR](https://github.com/PaddlePaddle/PaddleOCR) (Apache-2.0),
implementing liteparse's
[`OCR_API_SPEC`](https://github.com/run-llama/liteparse/blob/main/OCR_API_SPEC.md).

---

## Why a separate OCR service at all

liteparse ships **bundled Tesseract**, which works with zero setup and is the default. PaddleOCR
is a deliberate upgrade:

| | Bundled Tesseract | PaddleOCR sidecar |
|---|---|---|
| Setup | none | separate container, model download |
| Accuracy on scans | acceptable | better |
| CJK (Chinese/Japanese/Korean) | weak | its main strength |
| Scaling | inside the parser process | independent service, own replicas |
| GPU | no | optional |

The tradeoff is one more container and a first-run model download. For anything with scanned
or non-Latin documents, it's worth it.

---

## It is built, not pulled

Upstream publishes **no OCR image** — `.github/workflows/ocr_servers.yml` only runs pytest.
There is nothing on GHCR to pull, so the compose file builds from the git subdirectory:

```yaml
hawkeye-paddleocr:
  build:
    context: https://github.com/run-llama/liteparse.git#main:ocr/paddleocr
```

**For Kubernetes this must change.** A chart cannot build from a git context at deploy time.
Build it once in CI and push to your own registry:

```bash
docker build -t registry.example.com/hawkeye/hawkeye-paddleocr:2026-08-02 \
  https://github.com/run-llama/liteparse.git#main:ocr/paddleocr
docker push registry.example.com/hawkeye/hawkeye-paddleocr:2026-08-02
```

Pin a date or commit tag, not `latest` — the upstream subdirectory tracks `main`.

Image size is ~3.8 GB (PaddlePaddle plus its model runtime).

---

## The contract

Any engine implementing this can replace PaddleOCR — EasyOCR and Surya servers live beside it
in the same upstream directory.

```
POST /ocr
Content-Type: multipart/form-data
  file      binary   required   image (PNG, JPG, …)
  language  string   optional   language code, default "en"
```

```json
{
  "results": [
    { "text": "recognized text", "bbox": [12, 40, 220, 62], "confidence": 0.95 }
  ]
}
```

- `bbox` is `[x1, y1, x2, y2]` in **pixels**, origin top-left, axis-aligned.
  Rotated boxes must be converted by taking min/max.
- `confidence` is 0.0–1.0; return `1.0` if your engine has no score.
- Return `{"results": []}` when nothing is detected — not an error.
- Results should be in reading order (top-to-bottom, left-to-right).

`GET /health` also exists — that's what the compose healthcheck probes.

Test it directly:

```bash
curl -X POST http://localhost:8829/ocr -F "file=@page.png" -F "language=en" | jq .
```

---

## Wiring it to liteparse

One field, sent by whoever calls `/parse`:

```json
{
  "ocrEnabled": true,
  "ocrServerUrl": "http://hawkeye-paddleocr:8829/ocr",
  "ocrLanguage": "en"
}
```

```bash
curl -X POST "http://localhost:5707/parse?markdown=true" \
  -F "file=@scan.pdf" \
  -F 'config={"ocrEnabled":true,"ocrServerUrl":"http://hawkeye-paddleocr:8829/ocr","ocrLanguage":"en"}'
```

Three things people get wrong:

1. **Use the compose service name** (`http://hawkeye-paddleocr:8829/ocr`), not `localhost` — liteparse
   resolves it from inside its own container.
2. **Omitting `ocrServerUrl` is not an error.** liteparse falls back to bundled Tesseract. That
   either quietly lowers quality, or fails the whole parse with a 500 when Tesseract cannot
   download its language data
   ([05](05_troubleshooting.md#parse-returns-500-internal-server-error-on-a-scanned-document)).
3. **Send liteparse a PDF, not a PNG.** Direct image uploads to `/parse` return 500 on the
   version we run ([05](05_troubleshooting.md#known-limitation-direct-image-uploads-pngjpg-return-500)).
   PaddleOCR's own `/ocr` endpoint takes images directly — that is a different service and
   unaffected.

### The language gotcha

liteparse forwards whatever `ocrLanguage` says, defaulting to Tesseract-style **`eng`**.
PaddleOCR expects **`en`**. The bundled server maps `eng → en` for you — but the mapping covers
common cases only, so **pass `en` explicitly** and stop thinking about it.

Codes: `en`, `zh` / `zh-cn`, `zh-tw` / `zh-hant`, `ja`, `ko`, `fr`, `de`, `es`, `pt`, `ru`, `ar`,
`hi`. 80+ supported; CJK is the reason to choose PaddleOCR.

---

## When OCR actually runs

liteparse is selective — OCR fires **only** on:

- pages whose native text extraction found little or nothing (`scanned`, `sparse-text`, `no-text`)
- embedded raster images inside otherwise-digital pages

A fully digital PDF with `ocrEnabled: true` costs approximately nothing extra. That's why
enabling OCR globally is reasonable, and why `/is-complex` matters for *estimating* rather than
*controlling* cost.

Pages are OCR'd **in parallel**, `numWorkers` at a time (default: cores − 1). Lower it if you're
protecting a shared OCR deployment; raise it for a GPU-backed one.

---

## Performance

- **First request is slow.** Models download on demand into `/root/.paddlex`, persisted in the
  `paddle-models` volume. Allow several minutes; the healthcheck uses `start_period: 60s` and
  30 retries for exactly this reason.
- **Measured, small page:** one 648×426 scanned page, CPU-only ≈ **32 s** end to end (including
  liteparse's rasterisation, not just OCR).
- **Measured, full-size pages:** 27 pages of a 1275×1650 (DPI 150) report ≈ **46m43s** with
  `numWorkers: 4` — about 1.7 min per page. Page area dominates: budget by pixels, not by pages.
- Later restarts are fast — models are cached.

### Concurrency limits

This sidecar is a single Flask process. liteparse defaults `numWorkers` to CPU cores − 1, so on
a 22-core host it fires **21 concurrent OCR requests** at it. Measured outcome: the whole parse
failed after 12 minutes with `OCR failed for all 27 page(s): error sending request` — the
container never crashed or restarted, it was simply overwhelmed. The identical request with
`numWorkers: 4` succeeded.

Always set `numWorkers` explicitly against a single replica. To go faster, add OCR replicas
behind a load balancer and consider `ocrHedgeDelaysMs` on the liteparse side, rather than raising
worker count against one process.

### GPU

Set `use_gpu=True` in upstream's `server.py` and build on a CUDA base image. Then raise
`numWorkers` on the liteparse side, since the bottleneck moves.

### The MKL-DNN flag

```yaml
environment:
  PADDLE_PDX_ENABLE_MKLDNN_BYDEFAULT: "False"
```

This is **not optional** on affected CPUs. Without it the container reports healthy while every
`/ocr` returns 500. See
[05 · Troubleshooting](05_troubleshooting.md#the-ocr-sidecar-is-healthy-but-every-ocr-returns-500).

---

## Swapping in a different engine

Because the contract is one endpoint, replacing PaddleOCR means changing one URL:

| Engine | Where | Port |
|---|---|---|
| EasyOCR | `liteparse/ocr/easyocr` | 8828 |
| Surya | `liteparse/ocr/suryaocr` | — |
| Your own | implement `POST /ocr` per the contract above | any |

Point `ocrServerUrl` at it. Authenticated endpoints take `ocrServerHeaders`
(`{"Authorization": "Bearer …"}`), which is ignored unless `ocrServerUrl` is set.

Per [AGENTS.md](../AGENTS.md), a replacement lives in its own `integrations/<tool>/` directory.

---

## Next

- [03 · Running the stack](03_running_the_stack.md) — both services together, verified
