# ADR 0006 — HSN/SAC is not captured

**Status:** accepted · 2026-11-28

## Context

Indian GST invoices conventionally carry an HSN (goods) or SAC (services) code per line. It is
required for GST-registered businesses above a turnover threshold, and accountants expect it. But a
kirana owner does not know the HSN code for "chawal", cannot be taught it by a voice prompt in the
middle of a sale, and will abandon the product rather than look it up.

## Decision

No HSN/SAC field anywhere: not on items, not on invoice lines, not in the PDF, not in the entity
extractor, not in the API. The invoice carries GSTIN, place of supply, taxable value and the tax
split — everything except HSN.

## Consequences

**Positive.** One less required field in the only flow that matters. No dead-end at the counter. The
schema, the parser, the PDF and the LLM contract all get simpler.

**Negative.** A GST-registered buyer's accountant may reject the invoice, and the business may be
non-compliant for B2B supplies above the HSN threshold. This is a **product trade-off, not an
oversight**: we are optimising for "the bill gets made at all" over "the bill satisfies a CA".

## Reversal path

If B2B becomes the primary segment, add HSN as an **optional per-item field with autocomplete from a
bundled code list**, surfaced only when the owner says "GST bill" — never as a blocking prompt. The
schema change is additive, which is why it is cheap to defer.

## Alternatives rejected

- **Required HSN** — blocks the core flow for the target user.
- **Warn but allow** — considered and rejected by the product owner; a warning still costs a turn
  and a decision at the counter.
- **Auto-assign a default HSN** — inventing a tax code is worse than omitting one.
