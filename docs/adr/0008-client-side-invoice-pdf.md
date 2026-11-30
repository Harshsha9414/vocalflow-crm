# ADR 0008 — The invoice PDF is rendered in the browser

**Status:** accepted · 2026-11-28

## Context

The invoice must be a real PDF: printable, shareable, with correct Devanagari (**कर बिल**, **ग्राहक**,
**कुल**) and a UPI QR. Every Go PDF library we could use (gofpdf, gopdf, maroto, benoitkugler/pdf)
draws glyphs without complex-script shaping. Devanagari without shaping renders as disconnected
consonants and misplaced matras — visibly broken on a document the customer keeps.

The alternatives were:

1. A headless Chromium or WeasyPrint sidecar — correct shaping, but ~300–500 MB and a second runtime
   on a 4 vCPU box.
2. A raster fallback in Go using HarfBuzz + textlayout + a manual PDF writer — weeks of work.
3. Render the sheet in the browser, where shaping already works, and emit the PDF there.

## Decision

The API returns structured invoice JSON. The web app renders a print-ready A4 sheet and produces the
PDF with `html2canvas` + `jsPDF`, embedding a JPEG of the rendered sheet. The browser's own layout
and shaping engine does the hard part.

## Consequences

**Positive.** Devanagari is correct. No new service, no extra memory, no second runtime. The same
sheet prints correctly and works offline once loaded. The PDF is generated in under a second for a
one-page bill.

**Negative.** The PDF is a **raster image**: text is not selectable or searchable, and a one-page
invoice is ~500 KB–1 MB. Generation needs the page open in a browser, so it cannot be produced by a
background job — which blocks "send the PDF on WhatsApp automatically" until a server renderer
exists. Long invoices paginate by slicing the image, which can cut a row in half.

## Reversal path

When WhatsApp delivery or server-side archiving arrives, add a small PDF service with Chromium or
WeasyPrint behind a queue. The structured JSON is already the source of truth, so the renderer is
swappable without touching the invoice domain.

## Alternatives rejected

- **Go PDF library** — broken Devanagari, the one thing we cannot ship.
- **Headless Chromium in the API** — correct, but heavy for a 4 vCPU box and a large attack surface.
- **English-only PDF** — contradicts the bilingual decision (P11) and the audience.
