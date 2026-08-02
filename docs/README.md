# Hawkeye Documentation

Start here. The parser engine (liteparse + PaddleOCR) runs on its own and can be explored
**before** hawkeye exists — that is the fastest way to understand what the system does.

## Read in order

| # | Document | What it covers |
|---|---|---|
| [00](00_usecase.md) | **What liteparse can do** | Capabilities, output shapes, and worked examples. Read first if you're exploring. |
| [01](01_running_liteparse.md) | **Running liteparse** | Which image, why, pinning, endpoints, every config option |
| [02](02_running_paddleocr.md) | **Running PaddleOCR** | Building it, the OCR contract, wiring it to liteparse, languages |
| [03](03_running_the_stack.md) | **Running the stack** | `docker compose up` — the engine, end to end, before hawkeye |
| [04](04_running_hawkeye.md) | **Running hawkeye** | Config, migrations, the parse flow, where caching lives |
| [05](05_troubleshooting.md) | **Troubleshooting** | Every failure we've actually hit, with its exact error text |
| [06](06_next_grpc.md) | **Next: gRPC** | The `liteparse-grpc` swap, and when it's worth doing |

## The short version

```bash
docker compose up -d      # hawkeye-liteparse :5707 + hawkeye-paddleocr :8829

curl -X POST "localhost:5707/parse?markdown=true" -F "file=@doc.pdf" \
  -F 'config={"ocrEnabled":true,"ocrServerUrl":"http://hawkeye-paddleocr:8829/ocr","ocrLanguage":"en"}'
```

That is a working document parser with OCR, with no hawkeye and no configuration.
Hawkeye adds storage, deduplication, per-page persistence, and progress tracking on top.

## Ground rules these docs follow

- **Verified, not transcribed.** Where upstream's documentation disagrees with upstream's code
  or with observed behaviour, these docs follow what the running system does and say so.
- **Errors are quoted exactly**, so you can search for the string you actually saw.
- Conventions for contributors live in [AGENTS.md](../AGENTS.md), not here.
