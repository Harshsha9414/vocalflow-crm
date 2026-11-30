# ADR 0009 — The ledger is the only balance; applying an advance creates no second credit

**Status:** accepted · 2026-11-28

## Context

A customer can pay more than they owe. That excess is kept as an advance, which shows up as a
negative balance. Later, when a new invoice is created, the advance should reduce what the customer
has to pay.

The naive implementation is: on invoice creation, write a debit for the total and a credit for the
advance applied. That is wrong. The advance is already a credit in the ledger. Adding another credit
counts it twice:

```
advance credit        A          balance = -A
invoice debit         T          balance = T - A
"apply" credit        A          balance = T - 2A   ← wrong
```

## Decision

The append-only ledger is the single source of balance. Credits and debits are the only things that
move it.

- A payment writes **credits** equal to the cash received.
- An invoice writes **one debit for the full total**.
- Applying an existing advance writes **nothing**. It is recorded on the invoice as
  `advance_applied_paise` (informational) and reduces `receivable_paise = total - advance_applied`.
  The balance is already correct because the existing credit offsets the debit.
- A payment that is not consumed by invoices but does not push the balance negative is recorded as
  `reason: payment` (it settled an uninvoiced debit, such as an opening balance).
- Only the part that pushes the balance below zero is `reason: advance`.
- Voiding an invoice credits the **total**, not the receivable, because the debit being reversed was
  the total.

## Consequences

**Positive.** Balance arithmetic is consistent with a single-entry ledger: `balance = Σ debits −
Σ credits`. A void, a payment and an advance all reconcile without special cases. The statement is
readable: every credit is real money received.

**Negative.** The invoice's `total` and `receivable` differ when an advance is applied, so every
consumer (UI, statement, future reports) must use the right one. Void eligibility is based on
`paid_paise == 0`, not on status, because an advance can fully cover an invoice without any cash
being paid.

## Alternatives rejected

- **Apply entry (credit + debit pair)** — double counts the advance, as shown above.
- **Recompute the balance from invoice states only** — loses opening balances and advances, and
  makes the ledger non-authoritative.
- **Reject overpayment** — pushes real money outside the books (rejected in ADR 0007 already).
