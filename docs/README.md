# Hawkeye Documentation

Start here. The parser engine (liteparse + PaddleOCR) runs on its own and can be explored
**before** hawkeye exists — that is the fastest way to understand what the system does.

## Read in order

| # | Document | What it covers |
|---|---|---|
| [00](00_usecase.md) | **What liteparse can do** | Capabilities, output shapes, and worked examples. Read first if you're exploring. |
| [01](01_running_liteparse.md) | **Running liteparse** | Which image, why, pinning, endpoints, every config option |
| [02](02_running_paddleocr.md) | **Running PaddleOCR** | Building it, the OCR contract, wiring it to liteparse, languages. **Not in the stack right now** — kept as the reference for restoring it |
| [03](03_running_the_stack.md) | **Running the stack** | `docker compose up` — the full stack from scratch: hawkeye, Postgres, Garage, liteparse |
| [04](04_running_hawkeye.md) | **Running hawkeye** | Config, migrations, the parse flow, where caching lives |
| [05](05_troubleshooting.md) | **Troubleshooting** | Every failure we've actually hit, with its exact error text |
| [06](06_next_grpc.md) | **Next: gRPC** | The `liteparse-grpc` swap, and when it's worth doing |
| [07](07_single_document_extraction.md) | **Single-document extraction** | Copy-paste walkthrough: one PDF → per-page text and images |

## The short version

The whole stack — hawkeye, PostgreSQL, Garage (S3), liteparse — is two commands. Migrations run
at boot; Garage has to be provisioned once, which [03](03_running_the_stack.md) explains.

```bash
docker compose up -d
./infra/garage/garage-init.sh     # cluster layout, bucket and the dev key — once per machine
```

Just the parser engine, without hawkeye or any configuration:

```bash
docker compose up -d hawkeye-liteparse

curl -X POST "localhost:5707/parse?markdown=true" -F "file=@doc.pdf" \
  -F 'config={"ocrEnabled":false}'
```

That is already a working document parser. Hawkeye adds storage, deduplication, per-page
persistence, resumable parsing, and progress tracking on top.

> **No OCR sidecar is in the stack right now**, so scanned pages need one added first —
> [03](03_running_the_stack.md#ocr-is-not-in-the-stack) covers the options. Digital PDFs are
> unaffected.

## Ground rules these docs follow

- **Verified, not transcribed.** Where upstream's documentation disagrees with upstream's code
  or with observed behaviour, these docs follow what the running system does and say so.
- **Errors are quoted exactly**, so you can search for the string you actually saw.
- Conventions for contributors live in [AGENTS.md](../AGENTS.md), not here.
