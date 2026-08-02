# 03 · Running the Stack

Bring up the parser engine with `docker compose`, verify it works, **then** start hawkeye.

The engine is independent of hawkeye by design: if parsing breaks, you debug two containers and
a `curl`, not a Go service on top of them.

---

## What compose starts

```
┌─────────────────────┐        ┌─────────────────────┐
│  hawkeye-liteparse  │───────▶│  hawkeye-paddleocr  │
│  :5707              │  /ocr  │  :8829              │
└─────────────────────┘        └─────────────────────┘
     pulled, pinned                 built from git
```

| Service | Image | Ports | State |
|---|---|---|---|
| `hawkeye-liteparse` | `ghcr.io/run-llama/liteparse-server:main@sha256:fdc2a40d…` | 5707 | stateless |
| `hawkeye-paddleocr` | built from `liteparse.git#main:ocr/paddleocr` | 8829 | `paddle-models` volume |

No `.env`, no secrets, no database. `hawkeye-liteparse` waits for `hawkeye-paddleocr` to be
**healthy** before starting, so a cold `up` is ordered correctly.

Both set `container_name`, so the container and the service share one name — that name is also
the DNS hostname inside the compose network, which is why `ocrServerUrl` below is
`http://hawkeye-paddleocr:8829/ocr`.

---

## Start it

```bash
docker compose up -d
docker compose ps
```

First run builds `hawkeye-paddleocr` (~3.8 GB, several minutes) and pulls `hawkeye-liteparse`
(~962 MB). Wait for **both** to report `(healthy)`:

```
NAME                SERVICE             STATUS
hawkeye-liteparse   hawkeye-liteparse   Up 5 seconds (healthy)
hawkeye-paddleocr   hawkeye-paddleocr   Up 16 seconds (healthy)
```

`healthy` for `hawkeye-paddleocr` means the process is up — **not** that models are downloaded.
The first OCR request still pays that cost.

Watch progress:

```bash
docker compose logs -f hawkeye-paddleocr
```

---

## Verify the engine

Run these in order; each proves one link in the chain.

### 1. liteparse is listening

```bash
curl -sf -X POST "http://localhost:5707/parse?text=true" -F "file=@any.pdf" \
  -F 'config={"ocrEnabled":false}' | head -c 200
```

`curl -sf` exiting 0 means the server answered `200` — that is the liveness signal. There is no
`/health` to curl ([01](01_running_liteparse.md#endpoints)).

Use a **digital** PDF here and you also get text back. A *scanned* PDF correctly returns an
empty body, because `ocrEnabled:false` disables the only thing that could read it — that is a
pass, not a failure.

`ocrEnabled:false` keeps this a pure liveness check. Without it, OCR is on by default and a
scanned PDF would try bundled Tesseract, which downloads language data from GitHub at request
time and 500s on a container without egress
([05](05_troubleshooting.md#parse-returns-500-internal-server-error-on-a-scanned-document)).

### 2. PaddleOCR is listening

```bash
curl -sf http://localhost:8829/health && echo OK
```

### 3. Triage works

```bash
curl -s -X POST http://localhost:5707/is-complex -F "file=@scan.pdf" | jq '.pages[0].needsOcr, .pages[0].reasons'
```

### 4. The full OCR path — the one that matters

Use a **scanned PDF** (one whose pages are page-sized images). Step 3 tells you if you have one:
`needsOcr: true` with `reasons: ["scanned"]`.

```bash
curl -X POST "http://localhost:5707/parse?text=true" \
  -F "file=@scan.pdf" \
  -F 'config={"ocrEnabled":true,"ocrServerUrl":"http://hawkeye-paddleocr:8829/ocr","ocrLanguage":"en"}'
```

Then confirm PaddleOCR — not bundled Tesseract — did the work:

```bash
docker compose logs hawkeye-paddleocr | grep "POST /ocr"
# hawkeye-paddleocr  | INFO:  192.168.0.3:53348 - "POST /ocr HTTP/1.1" 200 OK
```

**No `POST /ocr` line means `ocrServerUrl` didn't reach liteparse** and you silently got
Tesseract output — or the request failed. That log line is the only proof.

> Do **not** verify with a bare `.png` / `.jpg`: direct image uploads return 500 on this version
> ([05](05_troubleshooting.md#known-limitation-direct-image-uploads-pngjpg-return-500)). Scanned
> pages *inside* a PDF are fine — they are rasterised internally rather than converted.

This is exactly how the stack was verified: `/is-complex` returning
`{"needsOcr":true,"reasons":["scanned"]}`, then `/parse` returning **6464 characters** of OCR
text with a matching `POST /ocr 200 OK` in the sidecar log.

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
docker compose logs -f hawkeye-liteparse      # follow one service
docker compose restart hawkeye-liteparse      # restart without touching OCR models
docker compose down                           # stop; keeps the model volume
docker compose down -v                        # also delete models — forces a re-download
docker compose pull && docker compose up -d   # after changing the pinned digest
```

`docker compose down -v` is the expensive one: it throws away the PaddleOCR models and the next
parse pays the download again.

---

## A note on exposure

Neither service has authentication, and the published image has **no rate limiting**
([01](01_running_liteparse.md#two-things-to-know-about-the-published-rest-image)). Anyone who can
reach `:5707` can submit arbitrary documents and spend your OCR capacity.

The compose file publishes both ports to the host for local development. For anything shared,
either drop the `ports:` entries so the services are reachable only on the compose network — the
only client is hawkeye, which resolves them by service name — or bind them to loopback:

```yaml
ports:
  - "127.0.0.1:5707:5707"
```

In Kubernetes, use ClusterIP services and no Ingress.

---

## Moving to Kubernetes

Your team converts this to a chart. Three things do not translate directly:

| Compose | Kubernetes |
|---|---|
| `build:` for `hawkeye-paddleocr` | Build in CI, push to your registry, reference by tag ([02](02_running_paddleocr.md#it-is-built-not-pulled)) |
| `paddle-models` volume | PVC, or accept a re-download per pod start |
| `depends_on: healthy` | No equivalent — use readiness probes and let liteparse retry |

liteparse is stateless and scales horizontally. PaddleOCR is the expensive replica; consider
`ocrHedgeDelaysMs` on the liteparse side once you run more than one
([01](01_running_liteparse.md#ocr)).

---

## Next

- [04 · Running hawkeye](04_running_hawkeye.md)
- [05 · Troubleshooting](05_troubleshooting.md) when any check above fails
