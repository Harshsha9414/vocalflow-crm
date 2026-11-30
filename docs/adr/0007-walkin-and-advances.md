# ADR 0007 — Walk-in cash customer and customer advances

**Status:** accepted · 2026-11-28

## Context

Two things happen constantly at an Indian counter and break naive ledgers:

1. **Anonymous sales.** Most bills are to someone who is not, and never will be, a customer record.
   Forcing a customer makes the owner create junk records ("Cash", "Customer", "aaa") until the
   database is unusable.
2. **Overpayment.** A customer pays ₹1,100 against a ₹1,000 bill. Rejecting it is technically
   correct and practically hostile — the money is already in the owner's hand.

## Decision

**Walk-in:** each business gets exactly one auto-created customer document named "Cash Customer"
with `is_walkin: true` and no phone. It is hidden from the customer list and excluded from the
duplicate-phone index. Every anonymous bill points at it, so cash sales still appear in sales
totals, the ledger, and exports.

**Advances:** a payment larger than the outstanding amount is accepted; the excess becomes a
`credit` ledger entry with `reason: "advance"`. The next invoice for that customer automatically
applies available advance before creating a receivable.

## Consequences

**Positive.** No junk customers, no rejected cash, no unreconciled overpayment sitting outside the
books. Reporting stays uniform because every invoice has a customer.

**Negative.** "Cash Customer" accumulates a large ledger over time, so per-customer statements for
it are meaningless and must be suppressed in the UI. Advances add an allocation step to invoice
commit (consume available credit before writing a debit), which is one more thing to test.

## Alternatives rejected

- **Nullable `customer_id`** — every query and report then needs two code paths.
- **Reject overpayment** — pushes real money outside the system.
- **Create a new "Cash" customer per walk-in bill** — thousands of junk documents.
