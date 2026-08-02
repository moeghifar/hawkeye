# 00 · What liteparse Can Do

Exploratory guide to the parser itself. Everything here runs against the engine alone —
no hawkeye, no database. Start the stack first ([03](03_running_the_stack.md)), then work
through this file.

Upstream: [run-llama/liteparse](https://github.com/run-llama/liteparse) (Apache-2.0) — a Rust
document parser with a Node binding, wrapped by an Express server.

---

## The one-sentence version

liteparse turns a document — PDF, Word, spreadsheet, slide deck, or image — into **text with
coordinates**, plus **page images**, and tells you **which pages need OCR**.

Three primitives, and everything below is a combination of them:

| Primitive | Endpoint | Gives you |
|---|---|---|
| Parse | `POST /parse` | text / markdown / structured pages with bounding boxes |
| Screenshot | `POST /screenshots` | one PNG per page |
| Triage | `POST /is-complex` | per-page `needsOcr` verdict + reasons |

---

## What it accepts

Non-PDF inputs are converted to PDF first, then parsed through one pipeline.

| Category | Extensions |
|---|---|
| PDF | `.pdf` |
| Word | `.doc`, `.docx`, `.docm`, `.odt`, `.rtf`, `.pages` |
| Presentations | `.ppt`, `.pptx`, `.pptm`, `.odp`, `.key` |
| Spreadsheets | `.xls`, `.xlsx`, `.xlsm`, `.ods`, `.csv`, `.tsv`, `.numbers` |
| Images ⚠️ | `.jpg`, `.jpeg`, `.png`, `.gif`, `.bmp`, `.tiff`, `.webp`, `.svg` |

Office formats need LibreOffice, which **is** included in the image we run
(LibreOffice 7.4.7.2, verified).

> ⚠️ **Direct image uploads return 500 on the version we run.** liteparse 2.4.0 converts images
> to PDF via ImageMagick, whose Debian policy blocks the PDF coder
> ([05](05_troubleshooting.md#known-limitation-direct-image-uploads-pngjpg-return-500)).
> Upstream fixed this in 2.8.0 by converting natively in Rust. Scanned pages *inside* a PDF are
> unaffected — they never take that path — so the OCR examples below all work.

---

## Use case 1 — Get clean markdown out of a document

The most common thing you'll want. One call:

```bash
curl -X POST "http://localhost:5707/parse?markdown=true" -F "file=@report.pdf"
```

Returns `text/plain` containing markdown. Headings, lists, and tables are reconstructed from
layout; hyperlinks become `[text](url)` (on by default).

Markdown output also **strips running headers and footers** — repeated top/bottom lines and
`Page N of M` chrome — which is usually what you want for an LLM and occasionally not. Keep
them with `{"keepHeadersFooters": true}`.

For plain text with no markdown syntax, use `?text=true` instead.

## Use case 2 — Structured pages with coordinates

Drop both query params and you get JSON instead:

```bash
curl -X POST http://localhost:5707/parse -F "file=@report.pdf" | jq '.pages[0]'
```

```jsonc
{
  "pageNum": 1,
  "width": 612,
  "height": 792,
  "text": "…",
  "markdown": "…",
  "textItems": [
    {
      "text": "Revenue grew 15%",
      "x": 72, "y": 200, "width": 150, "height": 12,
      "fontName": "Helvetica", "fontSize": 10.56,
      "confidence": 0.638, "rotation": 0, "words": []
    }
  ]
}
```

Coordinates are **PDF points** (1pt = 1/72"), origin top-left, x right, y down.
`confidence` is meaningful for OCR-sourced items; `fontName` is `"OCR"` when the item came from
an OCR engine rather than the text layer — a cheap way to tell reconstructed text from native
text.

> **Casing warning.** This endpoint returns **camelCase** (`pageNum`, `textItems`, `fontName`)
> because it goes through the Node binding — even though upstream's library docs show snake_case
> (`page_num`, `text_items`) for the Rust/Python APIs. `/screenshots` is inconsistent with it and
> returns **snake_case** `page_number`. Verified against the running server; don't trust the
> library docs here.

## Use case 3 — Decide whether OCR is worth it

Triage before you spend OCR time. This is the cheapest call of the three:

```bash
curl -X POST http://localhost:5707/is-complex -F "file=@doc.pdf" | jq '.pages[0]'
```

```jsonc
{
  "pageNumber": 1, "textLength": 0, "textCoverage": 0,
  "hasSubstantialImages": false, "imageBlockCount": 0, "imageCoverage": 0,
  "largestImageCoverage": 0, "fullPageImage": true, "isGarbled": false,
  "pageArea": 484704, "needsOcr": true, "reasons": ["scanned"]
}
```

`reasons` values:

| Reason | Meaning |
|---|---|
| `scanned` | One raster covers ~the whole page, little or no text behind it |
| `no-text` | Almost no extractable text and no full-page image — blank, cover, divider |
| `sparse-text` | Real text covering very little of the page — a figure with a caption |
| `embedded-images` | Substantial raster figures alongside native text |
| `garbled` | Native text decodes to garbage |
| `vector-text` | Text painted as vector outlines, absent from the text layer |
| `annotation-text` | Meaningful text lives in annotations, not the content stream |

Treat this as an **open-ended list** — upstream adds reasons over time. Route on the values you
care about rather than assuming exhaustiveness.

Use it to route documents to cheap vs expensive backends, to reject files you can't handle, or to
estimate cost up front by counting pages that need OCR.

> Upstream's docs describe a nested `layout` object (`multi-column`, `table-likely`,
> `dense-graphics`). The server version we pin returns **no `layout` key** — verified. Don't build
> on it yet.

## Use case 4 — Page images for visual citations

```bash
curl -X POST "http://localhost:5707/screenshots?pages=1,2,3" -F "file=@doc.pdf"
```

Streams NDJSON, one line per page:

```json
{ "index": 0, "mimetype": "image/png", "data": "<base64>",
  "page_number": 1, "height": 426, "width": 648 }
```

Combine with use case 2 and you can show *where* an answer came from: parse for `textItems`,
find your phrase, then draw its `x/y/width/height` box on that page's PNG. This is the standard
citation UI for document RAG, and it's why hawkeye stores `raw_img` per page.

Render DPI is `dpi` (default 150). Higher DPI means sharper crops and slower OCR.

## Use case 5 — OCR a scanned document properly

OCR is **on by default** and quietly uses bundled Tesseract — which downloads its language data
from GitHub on first use, so on a container without egress the parse fails with a bare
`500 Internal Server Error` ([05](05_troubleshooting.md#parse-returns-500-internal-server-error-on-a-scanned-document)).
Route it to PaddleOCR instead:

```bash
curl -X POST "http://localhost:5707/parse?markdown=true" \
  -F "file=@scan.pdf" \
  -F 'config={"ocrEnabled":true,"ocrServerUrl":"http://hawkeye-paddleocr:8829/ocr","ocrLanguage":"en"}'
```

OCR runs **selectively** — only on text-sparse pages and embedded images — so a mostly-digital
PDF stays fast even with OCR enabled. See [02](02_running_paddleocr.md).

To turn OCR off entirely for speed on known-digital documents: `{"ocrEnabled": false}`.

## Use case 6 — Extract the parts of a PDF nobody thinks about

All opt-in, all off by default, each costing parse time and payload size:

| Option | Adds |
|---|---|
| `extractImages` | embedded image bytes + metadata in `images[]` |
| `extractAnnotations` | comments, highlights, stamps per page |
| `extractFormFields` | AcroForm field names and values |
| `extractStructureTree` | tagged-PDF logical structure (accessibility tree) |
| `extractVectorGraphics` | vector shapes + merged horizontal/vertical lines |
| `extractXfaPackets` | raw XFA XML from XFA forms |
| `extractTextMetadata` | MCID, glyph widths, font weight, fill/stroke colours |
| `emitWordBoxes` | per-word sub-boxes on each text item (~2× payload) |
| `includeComplexity` | the use-case-3 signals inline, saving a second call |

If you know data is in the file and it isn't in the output, you're missing a flag.

`includeComplexity` deserves a special mention: it folds triage into the parse call, which is
worth it when you parse everything anyway and only want the verdict recorded.

## Use case 7 — Parse part of a document

| Option | Effect |
|---|---|
| `targetPages: "1-5,10,15-20"` | parse only these pages |
| `maxPages: 1000` | hard ceiling (this is the default) |
| `cropBox: {top,right,bottom,left}` | keep only a sub-region of every page; each value is the fraction cropped from that side |
| `skipDiagonalText: true` | drop watermark-style rotated text |
| `password: "…"` | encrypted PDFs |

`cropBox` is the tool for documents with a fixed layout — strip a known sidebar or footer band
before the text ever reaches your pipeline.

---

## Defaults worth memorising

Verified in [`config.rs`](https://github.com/run-llama/liteparse/blob/main/crates/liteparse/src/config.rs):

| Option | Default | Note |
|---|---|---|
| `ocrEnabled` | **`true`** in this build | On when a built-in engine is compiled in — it is here |
| `ocrLanguage` | `"eng"` | Tesseract-style ISO 639-3, **not** `"en"` |
| `ocrServerUrl` | unset | Unset means **bundled Tesseract**, silently |
| `ocrFailureFatal` | `true` | Systemic OCR failure aborts instead of returning blank pages |
| `outputFormat` | `Json` | `?markdown=true` / `?text=true` override per request |
| `dpi` | `150` | Render DPI for OCR inputs and screenshots |
| `maxPages` | `1000` | |
| `extractLinks` | `true` | The only extraction option on by default |
| `imageMode` | `Placeholder` | Emits `![](img_pN_K.png)` refs without extracting bytes |
| `numWorkers` | cores − 1 | Parallel OCR workers |

The first three are where surprises come from. "OCR quality is bad" is almost always
`ocrServerUrl` being unset, and "OCR returns nothing useful for Chinese" is almost always
`ocrLanguage` still being `eng`.

---

## What it deliberately does not do

- **No LLM, no cloud, no API key.** It extracts; it does not summarise, classify, or answer.
- **No table objects.** Tables are reconstructed into markdown, not returned as cell grids.
- **No caching.** The published server parses every request from scratch — which is why hawkeye
  keeps the results ([04](04_running_hawkeye.md)).
- **No document storage.** It is stateless; every call carries its file.

For anything in that list, the layer above it — hawkeye — is where it belongs.

---

## Where to go next

- Run it: [01 · Running liteparse](01_running_liteparse.md)
- Better OCR: [02 · Running PaddleOCR](02_running_paddleocr.md)
- Everything at once: [03 · Running the stack](03_running_the_stack.md)
