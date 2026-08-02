# 06 · Next: gRPC

`ghcr.io/run-llama/liteparse-grpc:main` — the same parser over gRPC instead of REST.
Deferred to a later iteration; this file records why, and what changing costs.

---

## What it is

| | REST (today) | gRPC (later) |
|---|---|---|
| Image | `ghcr.io/run-llama/liteparse-server:main` | `ghcr.io/run-llama/liteparse-grpc:main` |
| Port | 5707 | 50051 (`GRPC_BIND_ADDR=0.0.0.0:50051`) |
| Operations | `/parse`, `/screenshots`, `/is-complex` | `Parse`, `Screenshot`, `IsComplex` |
| Transport | multipart upload, JSON / NDJSON | protobuf |
| Cache | none | none |
| Parser core | `@llamaindex/liteparse` | identical |

Same parser, same three operations, same absence of caching. **This is a transport change and
nothing more** — it buys no features.

Proto:
[`parser.proto`](https://github.com/run-llama/liteparse-server/blob/main/packages/liteparse-grpc/proto/parser.proto).

---

## Why not now

REST is the cheaper first integration:

- Go's stdlib does `multipart/form-data` and `encoding/json` with no code generation.
- Response shapes can be checked against upstream source by reading JSON, and faked in tests with
  hand-written literals — which [AGENTS.md](../AGENTS.md) requires.
- No new toolchain step in CI.

gRPC adds `protoc` plus Go plugins to the build, a generated-code checkin or generation step, and
a second thing to keep in sync with upstream's proto. That is real cost for zero features while
the parse pipeline itself is still being written.

---

## When it becomes worth it

Switch when **payload size** starts to hurt, which shows up as memory pressure or latency in the
worker rather than as parser slowness:

- `/screenshots` returns **base64-encoded PNGs over NDJSON** — roughly 33% overhead on every page
  image, and hawkeye stores one per page in `raw_img`. A 200-page document moves a lot of bytes
  through that encoding.
- Large `textItems` arrays with `emitWordBoxes` enabled roughly double again.

If you profile the worker and find time going to JSON decode and base64, that's the signal.
Until then it's speculative optimisation.

---

## What changing costs

Because of the layering rules, the blast radius is small:

1. Add protobuf codegen from upstream's `parser.proto` to the build.
2. Write `integrations/liteparse/` gRPC client behind the **same interface** the REST client
   implements.
3. Swap the constructor in the repository that consumes it.
4. Change the compose/chart service to the gRPC image and port.

Nothing in `service`, `usecase`, `presenter`, or `entity` changes — only a repository may import
`integrations`, so the transport is invisible above that line. That property is the reason to
keep the interface honest now, before there are two implementations.

---

## Running both

They're separate images on separate ports and can run side by side — useful for A/B measurement
before committing:

```yaml
liteparse-grpc:
  image: ghcr.io/run-llama/liteparse-grpc:main
  ports:
    - "50051:50051"
```

Pin it by digest like the REST image ([01](01_running_liteparse.md#pinning)) — `main` is the only
tag published here too.

The OCR wiring is unchanged: PaddleOCR is configured through the parse request either way, and
liteparse still calls it directly.
