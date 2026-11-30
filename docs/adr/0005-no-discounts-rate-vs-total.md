# ADR 0005 — No discounts; rate mode vs total mode

**Status:** accepted · 2026-11-27

## Context

Shop owners negotiate. The obvious model is a discount field on the line or the invoice. But the
actual utterance is not "apply a 10% discount" — it is *"10 kilo chawal, total sau rupaye"*. The
owner thinks in a final amount, not a discount off a list price. Modelling it as a discount forces
the app to invent a list price the user never mentioned.

## Decision

There is **no discount field anywhere** in the schema or the UI. Every line carries an
`amount_mode`:

- `rate` — the rate is authoritative, `line_amount = qty × rate`.
- `total` — the amount is authoritative, the rate is derived for display only.

Rules:

- Explicit cues ("per kilo" / "total") decide the mode.
- No cue and both readings plausible → ask exactly one question.
- Total mode with more than one line → ask which item the total belongs to; never distribute
  silently.
- Total mode treats the amount as **tax-inclusive** by default; GST is extracted from inside it.
- Total mode stores the amount, not a computed rate, so a non-divisible case (₹100 ÷ 3 kg) cannot
  produce a row that fails to add up.

## Consequences

**Positive.** The model matches how people actually speak and think. No fabricated list prices. No
"discount vs rate adjustment" ambiguity. Round-off is the only invoice-level adjustment, which
keeps the arithmetic auditable.

**Negative.** Two line shapes instead of one, so the parser, the invoice validator, the PDF, and the
proposal card all branch on `amount_mode`. Total mode is restricted to single-line bills, which will
occasionally frustrate a user building a multi-item bill with a lump-sum price — they will be asked
a question they consider obvious.

## Alternatives rejected

- **Discount field (line or invoice)** — rejected: it forces a list price the user never said, and
  "total ₹100" is not a discount.
- **Derive rate from total and store it** — rejected: rounding drift produces rows that don't sum to
  the printed total, which is the fastest way to lose an owner's trust.
- **Allow both discount and total mode** — rejected: two ways to express the same thing means the
  user has to understand our model, which is the original sin this product exists to avoid.
