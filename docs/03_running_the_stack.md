# 03 · Running the Stack

`docker compose` brings up everything: hawkeye, the resources it owns (PostgreSQL, Garage),
and the parser it calls (liteparse).

Two things are **not** automatic, on purpose: migrations never run on boot, and Garage has to
issue you a key before hawkeye can store anything. Both are one command each, below.

> ⚠️ **There is no OCR sidecar in this stack right now.** PaddleOCR was removed — it is a
> ~3.8 GB build and by far the slowest part of a cold start. Digital PDFs parse normally;
> **scanned pages will not.** See [OCR is not in the stack](#ocr-is-not-in-the-stack) before
> parsing anything scanned.

---

## What compose starts

```
┌───────────┐   ┌──────────────────┐
│  hawkeye  │──▶│ hawkeye-postgres │
│  :8080    │   └──────────────────┘
│           │   ┌──────────────────┐
│           │──▶│  hawkeye-garage  │
│           │   │  :3900  (S3)     │
│           │   └──────────────────┘
│           │   ┌─────────────────────┐
│           │──▶│  hawkeye-liteparse  │──▶ (no OCR server configured)
└───────────┘   │  :5707              │
                └─────────────────────┘
```

| Service | Image | Ports | State |
|---|---|---|---|
| `hawkeye` | built from this repo | 8080 | stateless |
| `hawkeye-postgres` | `postgres:17-alpine`, pinned by digest | 5432 | `postgres-data` volume |
| `hawkeye-garage` | `dxflrs/garage:v2.1.0` | 3900 | `garage-meta`, `garage-data` volumes |
| `hawkeye-liteparse` | `ghcr.io/run-llama/liteparse-server:main@sha256:fdc2a40d…` | 5707 | stateless |

Migrations are applied by `serve` itself at boot (`FF_RUN_MIGRATION`, on by default), guarded by
bun's lock table so replicas starting together do not race. `hawkeye-migrate` sits behind the
`tools` profile for deployments that turn that flag off: it applies migrations and exits. Garage
provisioning is a host-side script (`infra/garage/garage-init.sh`) rather than a service, because
the Garage image is built `FROM scratch` and has no shell to run one in.

`hawkeye-liteparse` is **not defined in `docker-compose.yml`** — it comes from
`integrations/liteparse/compose.yaml` via compose's `include:`, so the parser's container,
container definition and its ImageMagick `policy.xml` live in one directory. The Go client for
it lives in `infra/liteparse.go`, with the other external handles. Swapping parsers touches
those two places and nothing else.

### Using a liteparse you already deployed

The sidecar is **optional**. It sits behind the `local-parser` profile, so pointing hawkeye at
an existing parser is two lines in `.env` — no compose edits:

```dotenv
COMPOSE_PROFILES=          # was local-parser — the sidecar no longer starts
HAWKEYE_LITEPARSE_URL=https://liteparse-dev.example.com
```

`docker compose up -d` then brings up hawkeye, Postgres and Garage only. A deployed parser
usually brings its own OCR too, which is the easiest fix for the OCR gap below — leave
`HAWKEYE_LITEPARSE_OCR_SERVER_URL` empty and it will use its own.

> `HAWKEYE_LITEPARSE_URL` is unset by default because the local sidecar has **two** correct addresses:
> `localhost:5707` when you run hawkeye from source, `hawkeye-liteparse:5707` inside compose.
> Each consumer defaults to the right one; setting it in `.env` breaks the other. A deployed
> host has no such split, which is why mode B sets it explicitly.

Every service sets `container_name`, so the container name is also its DNS name on the compose
network — which is why hawkeye reaches the database at `hawkeye-postgres:5432`.

### OCR is not in the stack

`HAWKEYE_LITEPARSE_OCR_SERVER_URL` is empty, so liteparse falls back to its **bundled Tesseract**,
which downloads language data from GitHub at parse time — on a container without egress that
surfaces as a bare `500`
([05](05_troubleshooting.md#parse-returns-500-internal-server-error-on-a-scanned-document)).
`ocrFailureFatal` is `true` upstream, so an OCR failure fails the batch and the document
returns to `IDLE` with the reason in `parse_error`.

What still works unchanged: any document whose pages carry a real text layer. Triage
(`/is-complex`) also runs normally, so `needs_ocr` and `ocr_reasons` are still recorded — you
can see exactly which pages *would* need OCR before deciding whether to bring it back.

Three ways to get OCR when you need it:

| Option | Do this |
|---|---|
| **Hosted liteparse** | Point `HAWKEYE_LITEPARSE_URL` at it and leave `HAWKEYE_LITEPARSE_OCR_SERVER_URL` unset — it brings its own OCR |
| **Any OCR endpoint** | Set `HAWKEYE_LITEPARSE_OCR_SERVER_URL` to an address that resolves from **liteparse's** network, implementing liteparse's OCR API spec |
| **Restore the sidecar** | Uncomment the `hawkeye-paddleocr` block in [`integrations/liteparse/compose.yaml`](../integrations/liteparse/compose.yaml) — the steps are in its comment, background in [02](02_running_paddleocr.md) |

> **Prefer to run hawkeye from source?** Bring up only the dependencies —
> `docker compose up -d hawkeye-postgres hawkeye-garage hawkeye-liteparse` — and follow
> [04 · Running hawkeye](04_running_hawkeye.md). Everything below still applies.

---

## From scratch, in order

Each step is one command, and each has a check that tells you it worked.

### 1. Start everything

```bash
cp .env.example .env      # compose reads COMPOSE_PROFILES and HAWKEYE_VERSION from it
docker compose up -d
docker compose ps
```

> **`.env` serves two masters.** Compose reads only `COMPOSE_PROFILES` and `HAWKEYE_VERSION`
> from it; the hawkeye *container* takes its configuration from the `environment:` block in
> `docker-compose.yml`, which points at compose service names. The rest of `.env` is for running
> hawkeye **from source** against these dependencies. The file says so at the top.

First run builds hawkeye itself and pulls the rest — a couple of minutes, most of it the
liteparse image. Wait for everything to report `(healthy)`:

```
NAME                SERVICE             STATUS
hawkeye             hawkeye             Up 10 seconds (healthy)
hawkeye-garage      hawkeye-garage      Up 30 seconds (healthy)
hawkeye-liteparse   hawkeye-liteparse   Up 20 seconds (healthy)
hawkeye-postgres    hawkeye-postgres    Up 40 seconds (healthy)
```

hawkeye lists its bucket at boot, so on a first run it will restart-loop with
`storage.Check: bucket "hawkeye": …` until step 2 has provisioned Garage. That is deliberate: a
service that starts without reachable storage only fails later, on someone's upload.

### 2. Provision Garage

A fresh Garage node has no cluster layout, no bucket and no key, and refuses every write until
it has all three. The init script assigns them and is idempotent, so re-running it is safe.

```bash
./infra/garage/garage-init.sh
docker compose up -d hawkeye     # it will now pass its storage check
```

The key it imports is the fixed dev pair already in `.env.example` and `docker-compose.yml`, so
there is nothing to copy back — never reuse it for anything real.

> **Why this can't be automatic.** The bucket lives in a service that must already be running,
> so it cannot be created by the compose file that starts it. This is the one manual step in
> the stack.

Migrations need no step of their own: `serve` applies them at boot. Check the schema landed:

```bash
docker compose exec hawkeye-postgres psql -U hawkeye -d hawkeye -c '\dt'
# hawkeye_documents | hawkeye_pages | hawkeye_taxonomies | hawkeye_document_taxonomies | bun_migrations
```

### 3. Verify hawkeye end to end

```bash
curl -s localhost:8080/health
# {"status":"ok","version":"dev"}

DOC=$(curl -s -F "file=@your-document.pdf" -F "name=smoke" localhost:8080/api/hawkeye/doc | jq -r .id)
curl -s "localhost:8080/api/hawkeye/doc/$DOC" | jq '{parse_state, size_bytes, mime_type}'
```

A `201` here proves the whole chain: Postgres accepted the row **and** Garage accepted the
bytes. A `500` almost always means step 3 was skipped or the keys were not picked up —
`docker compose exec hawkeye env | grep STORAGE_S3` tells you which.

`409` is also success: uploads are deduplicated by SHA-256 and the conflict body is the
existing document.

Then parse it — [07 · Single-document extraction](07_single_document_extraction.md) is the
copy-paste walkthrough.

---

## Verify the parser engine on its own

Worth doing when parsing misbehaves: it isolates the sidecars from hawkeye, so you are
debugging two containers and a `curl` rather than a Go service on top of them.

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

### 2. Triage works

```bash
curl -s -X POST http://localhost:5707/is-complex -F "file=@scan.pdf" | jq '.pages[0].needsOcr, .pages[0].reasons'
```

hawkeye calls this for **every** document, and stores both fields per page — so what you see
here is what ends up in `parses.needs_ocr` and `parses.ocr_reasons`.

### 3. The OCR path — only once an OCR server is configured

Not applicable to this stack as it stands: with no OCR server, a scanned page falls back to
bundled Tesseract and 500s without egress. The check below is what to run **after** restoring a
sidecar or pointing at a hosted OCR endpoint.

Use a **scanned PDF** (one whose pages are page-sized images). Step 2 tells you if you have one:
`needsOcr: true` with `reasons: ["scanned"]`.

```bash
curl -X POST "http://localhost:5707/parse?text=true" \
  -F "file=@scan.pdf" \
  -F 'config={"ocrEnabled":true,"ocrServerUrl":"http://your-ocr:8829/ocr","ocrLanguage":"en"}'
```

Then confirm your OCR server — not bundled Tesseract — did the work, by looking for a
`POST /ocr 200 OK` in **its** log. No such line means `ocrServerUrl` never reached liteparse and
you silently got Tesseract output, or the request failed. That log line is the only proof.

> Do **not** verify with a bare `.png` / `.jpg`: direct image uploads return 500 on this version
> ([05](05_troubleshooting.md#known-limitation-direct-image-uploads-pngjpg-return-500)). Scanned
> pages *inside* a PDF are fine — they are rasterised internally rather than converted.

This is how the stack was verified when PaddleOCR was present: `/is-complex` returning
`{"needsOcr":true,"reasons":["scanned"]}`, then `/parse` returning **6464 characters** of OCR
text with a matching `POST /ocr 200 OK` in the sidecar log.

---

## Everyday operations

```bash
docker compose logs -f hawkeye                # follow one service
docker compose restart hawkeye                # restart without touching OCR models
docker compose down                           # stop; keeps every volume
docker compose down -v                        # also delete data — see the warning below
docker compose pull && docker compose up -d   # after changing a pinned digest
docker compose build hawkeye && docker compose up -d hawkeye   # after a code change
```

⚠️ **`docker compose down -v` deletes the database and the object store.** Every uploaded
document and every parsed page goes with it. After it you start again from step 2 — including a
**new** Garage key, because the old one lived in the volume you just removed.

---

## A note on exposure

Nothing in the stack authenticates anything. The parser image also has **no rate limiting**
([01](01_running_liteparse.md#two-things-to-know-about-the-published-rest-image)), and the
Postgres and Garage credentials in `docker-compose.yml` are development defaults in plain text.

The compose file publishes ports to the host for local development. For anything shared:

- Drop the `ports:` entries for `hawkeye-postgres`, `hawkeye-garage` and `hawkeye-liteparse` —
  only hawkeye talks to them, and it resolves them by service name.
- Keep `8080` if you need the API, ideally bound to loopback: `- "127.0.0.1:8080:8080"`.
- Replace every default credential.

In Kubernetes, use ClusterIP services and no Ingress for the three internal services.

---

## Moving to Kubernetes

Your team converts this to a chart. What does not translate directly:

| Compose | Kubernetes |
|---|---|
| `depends_on: healthy` | No equivalent — use readiness probes and let clients retry |
| `hawkeye-migrate` one-shot | A `Job`, or an init container that must complete before rollout |
| `garage-init` + `.env` | A managed object store, or a Secret provisioned out of band |
| single-node Garage | A real S3 (or a multi-node Garage with `replication_factor > 1`) |

liteparse is stateless and scales horizontally. Once OCR is back in the picture it is the
expensive replica, not liteparse — build its image in CI rather than from git
([02](02_running_paddleocr.md#it-is-built-not-pulled)), give its model cache a PVC, and consider
`ocrHedgeDelaysMs` on the liteparse side once you run more than one
([01](01_running_liteparse.md#ocr)).

---

## Next

- [04 · Running hawkeye](04_running_hawkeye.md) — config reference and the parse flow
- [07 · Single-document extraction](07_single_document_extraction.md) — one PDF, end to end
- [05 · Troubleshooting](05_troubleshooting.md) when any check above fails
