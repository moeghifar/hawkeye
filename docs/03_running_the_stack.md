# 03 · Running the Stack

Bring up the parser engine with `docker compose`, verify it works, **then** start hawkeye.

The engine is independent of hawkeye by design: if parsing breaks, you debug two containers and
a `curl`, not a Go service on top of them.

---

## What compose starts

```
┌──────────────┐        ┌──────────────┐
│  liteparse   │───────▶│  paddle-ocr  │
│  :5707       │  /ocr  │  :8829       │
└──────────────┘        └──────────────┘
   pulled, pinned          built from git
```

| Service | Image | Ports | State |
|---|---|---|---|
| `liteparse` | `ghcr.io/run-llama/liteparse-server:main@sha256:fdc2a40d…` | 5707 | stateless |
| `paddle-ocr` | built from `liteparse.git#main:ocr/paddleocr` | 8829 | `paddle-models` volume |

No `.env`, no secrets, no database. `liteparse` waits for `paddle-ocr` to be **healthy** before
starting, so a cold `up` is ordered correctly.

---

## Start it

```bash
docker compose up -d
docker compose ps
```

First run builds `paddle-ocr` (~3.8 GB, several minutes) and pulls `liteparse` (~962 MB).
Wait for **both** to report `(healthy)`:

```
NAME                   SERVICE      STATUS
hawkeye-liteparse-1    liteparse    Up 40 seconds (healthy)
hawkeye-paddle-ocr-1   paddle-ocr   Up 50 seconds (healthy)
```

`healthy` for `paddle-ocr` means the process is up — **not** that models are downloaded. The
first OCR request still pays that cost.

Watch progress:

```bash
docker compose logs -f paddle-ocr
```

---

## Verify the engine

Run these in order; each proves one link in the chain.

### 1. liteparse is listening

```bash
curl -sf -X POST "http://localhost:5707/parse?text=true" -F "file=@any.pdf" | head -c 200
```

Text back = the parser works. There is no `/health` to curl ([01](01_running_liteparse.md#endpoints)).

### 2. PaddleOCR is listening

```bash
curl -sf http://localhost:8829/health && echo OK
```

### 3. Triage works

```bash
curl -s -X POST http://localhost:5707/is-complex -F "file=@scan.pdf" | jq '.pages[0].needsOcr, .pages[0].reasons'
```

### 4. The full OCR path — the one that matters

```bash
curl -X POST "http://localhost:5707/parse?markdown=true" \
  -F "file=@scan.png" \
  -F 'config={"ocrEnabled":true,"ocrServerUrl":"http://paddle-ocr:8829/ocr","ocrLanguage":"en"}'
```

Then confirm PaddleOCR — not bundled Tesseract — did the work:

```bash
docker compose logs paddle-ocr | grep "POST /ocr"
# paddle-ocr-1 | INFO: 192.168.0.5:53116 - "POST /ocr HTTP/1.1" 200 OK
```

**No `POST /ocr` line means `ocrServerUrl` didn't reach liteparse** and you silently got
Tesseract output. That log line is the only proof.

### No scanned document handy?

Make one from any PDF — render a page to PNG and feed it back. A raster has no text layer, so
parsing it *must* go through OCR:

```bash
curl -s -X POST "http://localhost:5707/screenshots?pages=1" -F "file=@any.pdf" \
  | head -1 | jq -r .data | base64 -d > page1.png
curl -X POST "http://localhost:5707/parse?markdown=true" -F "file=@page1.png" \
  -F 'config={"ocrEnabled":true,"ocrServerUrl":"http://paddle-ocr:8829/ocr","ocrLanguage":"en"}'
```

This is exactly how the stack was verified: `/screenshots` → `/is-complex`
(`needsOcr=true, reasons=["scanned"]`) → `/parse` returning 5289 characters of OCR text.

---

## Then start hawkeye

Only once the four checks pass:

```bash
go run . migration up     # migrations never run on boot
go run . serve            # :8080
curl localhost:8080/health
```

Details in [04 · Running hawkeye](04_running_hawkeye.md).

> Hawkeye is **not yet** in `docker-compose.yml` and has no `Dockerfile` — it runs from source
> today. Both land with the parse worker.

---

## Everyday operations

```bash
docker compose logs -f liteparse          # follow one service
docker compose restart liteparse          # restart without touching OCR models
docker compose down                       # stop; keeps the model volume
docker compose down -v                    # also delete models — forces a re-download
docker compose pull && docker compose up -d   # after changing the pinned digest
```

`docker compose down -v` is the expensive one: it throws away the PaddleOCR models and the next
parse pays the download again.

---

## Moving to Kubernetes

Your team converts this to a chart. Four things do not translate directly:

| Compose | Kubernetes |
|---|---|
| `build:` for `paddle-ocr` | Build in CI, push to your registry, reference by tag ([02](02_running_paddleocr.md#it-is-built-not-pulled)) |
| `policy.xml` bind mount | ConfigMap mounted at `/etc/ImageMagick-6/policy.xml` — **easy to lose; only fails on image inputs** |
| `paddle-models` volume | PVC, or accept a re-download per pod start |
| `depends_on: healthy` | No equivalent — use readiness probes and let liteparse retry |

liteparse is stateless and scales horizontally. PaddleOCR is the expensive replica; consider
`ocrHedgeDelaysMs` on the liteparse side once you run more than one
([01](01_running_liteparse.md#ocr)).

---

## Next

- [04 · Running hawkeye](04_running_hawkeye.md)
- [05 · Troubleshooting](05_troubleshooting.md) when any check above fails
