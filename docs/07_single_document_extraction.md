# 07 · Single-document extraction — a copy-paste walkthrough

One document, from a file on disk to per-page text and page images you can query. Every
command is runnable as written; nothing here is pseudo-code.

Needs `curl` and `jq`.

---

## 0. Pick your parser

Hawkeye never parses; it calls liteparse. Choose one:

**A — hosted liteparse** (nothing to run locally)

```bash
export HAWKEYE_LITEPARSE_URL="https://your-liteparse-host"     # no trailing slash needed
unset HAWKEYE_LITEPARSE_OCR_SERVER_URL                          # important — see the note below
```

**B — local compose stack**

```bash
docker compose up -d hawkeye-liteparse                  # liteparse :5707
export HAWKEYE_LITEPARSE_URL="http://localhost:5707"
unset HAWKEYE_LITEPARSE_OCR_SERVER_URL                          # no OCR sidecar in the stack today
```

> ⚠️ **Option B has no OCR.** PaddleOCR is not in the compose stack right now, so a scanned
> page falls back to bundled Tesseract and fails without egress. **Use a digital PDF for this
> walkthrough**, or pick option A — a hosted liteparse brings its own OCR. To add one, see
> [03 · OCR is not in the stack](03_running_the_stack.md#ocr-is-not-in-the-stack).

> **Why the OCR variable is special.** Hawkeye passes that address *to liteparse*, which then
> dials it itself — so it must resolve from **liteparse's** network, not yours. Against a
> hosted liteparse a compose hostname does not exist, and the request hangs until it fails
> with a 500 after ~134s. Leave it unset there; the hosted liteparse already knows its own
> OCR server.

Check the parser is alive before going further:

```bash
curl -s -o /dev/null -w '%{http_code}\n' "$HAWKEYE_LITEPARSE_URL/health"    # expect 200
```

---

## 1. Prepare hawkeye

```bash
go build ./... && go vet ./...
go run . db up          # optional — serve applies them itself unless FF_RUN_MIGRATION=false
```

Postgres and the S3 bucket must both be reachable; the bucket is listed at boot, not on the
first upload. `docker compose up -d hawkeye-postgres hawkeye-garage` plus
`./infra/garage/garage-init.sh` gives you both.

## 2. Start it

```bash
go run . serve          # :8080, blocks — use a second terminal for the calls below
curl -s localhost:8080/health
```

Keep this terminal visible. The parse log is where failures actually surface today.

---

## 3. Upload

```bash
export PDF="$HOME/Downloads/your-document.pdf"

DOC=$(curl -s -F "file=@$PDF" -F "name=demo" localhost:8080/api/hawkeye/doc | jq -r .id)
echo "doc_id=$DOC"
```

`201` on success. **`409` is also success** — uploads are deduplicated by SHA-256 and the
conflict body *is* the existing document, so this line works either way:

```bash
DOC=$(curl -s -F "file=@$PDF" localhost:8080/api/hawkeye/doc | jq -r .id)   # 201 or 409, same shape
```

Rejections: `422 unsupported_extension` (see `HAWKEYE_UPLOAD_ALLOWED_EXT`), `422 empty_file`,
`413` over `HAWKEYE_UPLOAD_MAX_SIZE_MB` (64 by default).

## 4. Parse

```bash
curl -s -X POST localhost:8080/api/hawkeye/doc/parse \
     -H 'content-type: application/json' -d "{\"doc_id\":[\"$DOC\"]}" | jq
```

`202` immediately — the work runs in the background pools.

```jsonc
{ "data": [ { "doc_id": "0199…", "accepted": true, "parse_state": "PARSING" } ],
  "meta": { "requested": 1, "accepted": 1 } }
```

If `accepted` is `false`, the `reason` says why: `already_parsing` (poll, don't resubmit),
`not_found`, or `queue_full` (128 deep; one document parses at a time).

## 5. Watch it

```bash
while :; do
  curl -s "localhost:8080/api/hawkeye/doc/$DOC/parse" | jq -c '{parse_state, total_page, page_parsed, ocr_page_count, pct: .page_parsed_percentage}'
  sleep 10
done
```

```jsonc
{"parse_state":"PARSING","total_page":20,"page_parsed":15,"ocr_page_count":6,"pct":75}
{"parse_state":"FINISHED","total_page":20,"page_parsed":20,"ocr_page_count":6,"pct":100}
```

`total_page` and `ocr_page_count` are written before any page is parsed, so the percentage has
a denominator from the first poll — and you know immediately how much of the document needs
OCR, which is what sets the pace. Progress advances per batch, so a 10s interval is plenty.

**Budget ~40 pages/min when every page needs OCR** (measured). Text PDFs are far faster.
So: ~5 min for 200 pages, ~50 min for 2000.

⚠️ **If it goes back to `IDLE`, the parse failed.** There is no `FAILED` state yet, but the
reason is now on the API — no need to go digging in the terminal:

```bash
curl -s "localhost:8080/api/hawkeye/doc/$DOC/parse" | jq -r '.error'
# pages [11 12 13 14 15]: liteparse returned 4 of 5, page 13 missing
```

Re-submitting `POST /parse` resumes from the pages already stored, so a failure at 95% costs
one batch rather than the whole run.

## 6. Read the extraction

```bash
curl -s "localhost:8080/api/hawkeye/doc/$DOC/page?limit=5&offset=0" | jq '.data[] | {page, chars: (.raw_txt|length), image_url}'
curl -s "localhost:8080/api/hawkeye/doc/$DOC/page?limit=1" | jq -r '.data[0].raw_txt'   # page 1 text
```

One row per page, `limit` defaults to 20 and caps at 10000. For a large document, page
through it with the cursor mode instead:

```bash
curl -s "localhost:8080/api/hawkeye/doc/$DOC/page?paginate=cursor&limit=100" | jq '.meta'
# then follow .meta.next_cursor while .meta.has_more is true
```

Page images are referenced, never inlined — a render is hundreds of KB:

```bash
PARSE=$(curl -s "localhost:8080/api/hawkeye/doc/$DOC/page?limit=1" | jq -r '.data[0].id')
curl -s "localhost:8080/api/hawkeye/doc/$DOC/page/id/$PARSE/image" -o page1.png && file page1.png
```

## 7. Sanity-check the result

```bash
curl -s "localhost:8080/api/hawkeye/doc/$DOC" | jq '{parse_state, total_page, page_parsed, ocr_page_count, parse_duration_ms}'
```

`page_parsed` equalling `total_page` is now **enforced** — `FINISHED` is refused while pages
are missing, so a document that reports finished really is. The check is still worth running
once: it is the difference between trusting the invariant and verifying it.

`parse_duration_ms` against `ocr_page_count` is the pair that explains the runtime. A document
where every page needed OCR runs at ~40 pages/min; one where none did is minutes faster.

Empty `raw_txt` on a scanned page is a **DPI** problem, not a parse failure: below 120,
OCR returns nothing at all and reports no error. `HAWKEYE_LITEPARSE_PARSE_DPI` defaults to 150 —
do not lower it.

---

## The whole thing, as one script

```bash
#!/usr/bin/env bash
set -euo pipefail

: "${HAWKEYE_LITEPARSE_URL:?set HAWKEYE_LITEPARSE_URL first}"
PDF="${1:?usage: extract.sh <file.pdf>}"

DOC=$(curl -s -F "file=@$PDF" localhost:8080/api/hawkeye/doc | jq -r .id)
echo "doc_id=$DOC"

curl -s -X POST localhost:8080/api/hawkeye/doc/parse \
     -H 'content-type: application/json' -d "{\"doc_id\":[\"$DOC\"]}" | jq -c '.data[0]'

until [ "$(curl -s "localhost:8080/api/hawkeye/doc/$DOC/parse" | jq -r '.parse_state')" != "PARSING" ]; do
  curl -s "localhost:8080/api/hawkeye/doc/$DOC/parse" | jq -c '{page_parsed, total_page}'
  sleep 10
done

curl -s "localhost:8080/api/hawkeye/doc/$DOC" | jq '{parse_state, total_page, page_parsed}'
curl -s "localhost:8080/api/hawkeye/doc/$DOC/page?limit=3" | jq '.data[] | {page, chars: (.raw_txt|length)}'
```

`until` exits on `FINISHED` **and** on `IDLE`, which is what a failure looks like today —
the final `/doc/$DOC` line is what tells the two apart.

---

## Known rough edges for this run

Detail lives in the vault (`research/03-parse-loop-resilience.md`); what matters while you
watch a parse:

- **No retry.** One transient 5xx from liteparse still ends the run — you just resubmit, and
  the resume above makes that cheap.
- **A restart strands the document.** Anything left `PARSING` is released to `IDLE` on the next
  boot, but is never re-queued — resubmit `POST /parse` yourself.
- **Nothing picks work up on its own.** A document nobody submits is never parsed, and a
  `queue_full` rejection is the caller's problem to retry.

None of these lose *stored* data — `SavePage` upserts, and a re-run resumes from what is
already there.

**Fixed since the first version of this walkthrough:** a re-run now resumes instead of
restarting from page 1, a short response from liteparse is an error instead of a silent gap,
and `IDLE` is no longer ambiguous — a failed parse carries `parse_error` while a never-parsed
document does not.

## Next

- [04 · Running hawkeye](04_running_hawkeye.md) — full config reference
- [05 · Troubleshooting](05_troubleshooting.md) — real failures with exact error text
