# Data model

Version 1.2 · 2026-11-28 · MongoDB 7, single-node replica set `rs0`

---

## 1. Principles

1. **Schemaless where it helps, validated where it matters.** Every collection has a `$jsonSchema`
   validator. Optional fields are the flexibility we need; arbitrary shapes are a bug.
2. **Every document carries `business_id`** except `businesses` and `users`. A repository-layer guard
   rejects any query without it.
3. **Money is `int64` paise.** Field names end in `_paise`. No floats anywhere.
4. **The ledger is append-only.** No updates, no deletes. Corrections and undos are new entries.
5. **Stock on hand is derived**, with a materialised cache that is reconciled, never trusted blindly.
6. **Writes are idempotent.** Every mutating request carries a key; unique indexes enforce it.
7. **No discount fields exist.** A negotiated price is a *total*, not a discount (P9).
8. **No HSN field exists** (P19, ADR 0006). GST is captured as rate + split, nothing else.

---

## 2. Collections

```
businesses          users
customers           items
stock_movements     invoices
payments            ledger_entries
counters            voice_sessions
audit_log           idempotency_keys
```

### 2.1 `businesses`

```json
{
  "_id": ObjectId,
  "name": "Sharma Hardware",
  "name_normalized": "sharma hardware",
  "industry": "hardware",
  "ui_language": "hi",              // hi | en | hinglish — chosen before onboarding
  "gst_enabled": true,
  "gst_inclusive": false,           // rate-mode default; total-mode is always inclusive
  "gstin": "23ABCDE1234F1Z5",
  "state_code": "23",
  "address": { "line1": "", "line2": "", "city": "Bhopal", "state": "Madhya Pradesh", "pincode": "462001" },
  "phone": "9876543210",
  "upi_id": "sharma@okaxis",
  "invoice_prefix": "SH",
  "walkin_customer_id": ObjectId,   // the "Cash Customer", created once
  "low_stock_default": 5,
  "demo_seeded_at": null,
  "dpdp_consent_at": ISODate,       // set by the signup consent screen
  "created_at": ISODate,
  "updated_at": ISODate
}
```

Validation: `name` 1–120 chars; `industry` enum (12 values + `other`); `gstin` matches
`^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$` when present; `state_code` 2 digits; `upi_id`
matches a VPA pattern when present; `invoice_prefix` 2–4 uppercase alphanumerics.

`state_code` drives CGST/SGST vs IGST (P: default to business state; ask only when the customer's
state differs or is unknown).

### 2.2 `users`

```json
{
  "_id": ObjectId,
  "business_id": ObjectId,
  "email": "rakesh@example.com",
  "password_hash": "$argon2id$...",
  "role": "owner",
  "name": "Rakesh Sharma",
  "created_at": ISODate,
  "last_login_at": ISODate
}
```

Unique `{email: 1}` (lowercased). One business per account (T18). Unlimited concurrent sessions
(T11) — JWT expiry is the only control. Password policy: minimum 8 characters, nothing else.

### 2.3 `customers`

```json
{
  "_id": ObjectId,
  "business_id": ObjectId,
  "name": "Rakesh Sharma",              // required (or phone)
  "name_normalized": "rakesh sharma",
  "phone": "9876543210",                // optional; the identity anchor when present
  "gstin": null,                        // B2B only (P23)
  "email": null,
  "address": { "line1": "", "city": "", "state_code": "" },
  "notes": "",
  "balance_paise": 5000000,              // signed: positive = owes, negative = advance
  "is_walkin": false,                    // exactly one true per business (P16)
  "is_demo": false,
  "created_via": "voice",                // voice | typed | seed
  "created_at": ISODate,
  "updated_at": ISODate
}
```

Validators: at least one of `name` / `phone`; `phone` matches `^[6-9][0-9]{9}$` when present.

Indexes:
- `{business_id: 1, phone: 1}` unique **partial** (`phone` exists, not null, `is_walkin: false`)
- `{business_id: 1, name_normalized: 1}`
- `{business_id: 1, balance_paise: -1}`
- `{business_id: 1, is_walkin: 1}` unique partial (`is_walkin: true`) — enforces exactly one

The walk-in customer is hidden from list and search results, and its ledger statement is suppressed
in the UI (it is only an aggregation bucket).

### 2.4 `items`

```json
{
  "_id": ObjectId,
  "business_id": ObjectId,
  "name": "Chawal",
  "name_normalized": "chawal",
  "aliases": ["rice", "chaawal", "चावल"],
  "unit": "kg",                    // the ONE base unit (P25)
  "unit_kind": "weight",
  "pack_size": 50,                 // optional: 1 bori = 50 kg
  "pack_label": "bori",
  "qty_on_hand": 700,
  "low_stock_threshold": 50,
  "cost_price_paise": 4000,        // per base unit; stored for later margin work (P26)
  "sell_price_paise": 4500,        // per base unit
  "gst_rate_bp": 500,              // 0 | 500 | 1200 | 1800 | 2800 (P: slabs, no cess)
  "is_demo": false,
  "created_at": ISODate,
  "updated_at": ISODate
}
```

No `hsn_code` (P19). `pack_size` is a convenience, not a second unit: a sale of "2 bori" converts to
100 kg at parse time, and the spoken unit is preserved on the movement.

Indexes: `{business_id: 1, name_normalized: 1}` unique; `{business_id: 1, aliases: 1}`;
`{business_id: 1, qty_on_hand: 1}`.

### 2.5 `stock_movements` (append-only)

```json
{
  "_id": ObjectId,
  "business_id": ObjectId,
  "item_id": ObjectId,
  "type": "purchase",            // opening | purchase | sale | adjustment | void_reversal
  "qty_delta": 500,              // signed, base unit
  "qty_before": 200,
  "qty_after": 700,
  "unit": "kg",
  "spoken_unit": "bori",         // preserved for receipts
  "unit_price_paise": 4000,
  "total_paise": 2000000,
  "reference": { "kind": "invoice", "id": ObjectId },
  "reason": "maal aaya",
  "created_by": ObjectId,
  "turn_id": "turn_01J...",
  "created_at": ISODate
}
```

`opening` is its own type (P18) so on-hand can be correct on day one without pretending a purchase
happened. No updates, no deletes; a correction is a new movement with the opposite delta.

Indexes: `{business_id: 1, item_id: 1, created_at: -1}`; `{business_id: 1, created_at: -1}`;
`{business_id: 1, "reference.id": 1}`.

### 2.6 `invoices`

```json
{
  "_id": ObjectId,
  "business_id": ObjectId,
  "number": "SH/2026-27/0001",       // {PREFIX}/{FY}/{0001}
  "fy": "2026-27",
  "seq": 1,
  "customer_id": ObjectId,            // may be the walk-in customer
  "is_walkin": false,
  "customer_snapshot": {
    "name": "Sharma Ji", "phone": "9876543210", "gstin": null, "state_code": "23"
  },
  "lines": [
    {
      "item_id": ObjectId,
      "name": "Chawal",
      "qty": 10,
      "unit": "kg",
      "amount_mode": "rate",          // rate | total
      "rate_paise": 1000,             // authoritative in rate mode; derived/nullable in total mode
      "line_amount_paise": 10000,     // authoritative in both modes
      "rate_is_derived": false,
      "gst_rate_bp": 500,
      "taxable_paise": 9524,
      "cgst_paise": 238,
      "sgst_paise": 238,
      "igst_paise": 0,
      "line_total_paise": 10000
    }
  ],
  "gst_enabled": true,
  "gst_inclusive": false,            // per-business default, snapshotted
  "place_of_supply": "23",
  "subtotal_paise": 9524,
  "tax_paise": 476,
  "round_off_paise": 0,
  "total_paise": 10000,
  "advance_applied_paise": 0,        // consumed from a customer advance (P17)
  "receivable_paise": 10000,         // total − advance_applied
  "amount_in_words": "Ten thousand rupees only",
  "status": "unpaid",                // unpaid | partial | paid | void
  "paid_paise": 0,
  "voided_at": null,
  "void_reason": null,
  "reverses_invoice_id": null,
  "notes": "",
  "idempotency_key": "01J...",
  "created_by": ObjectId,
  "turn_id": "turn_01J...",
  "issued_at": ISODate,
  "created_at": ISODate
}
```

- **No `hsn_code`** (P19). **No `discount_paise`** (P9). `round_off_paise` is the only adjustment.
- An invoice is **immutable** once issued (P20). Corrections are a void + reissue.
- `voided_at` set with a reversal pair of entries; the original document is never deleted.
- `customer_snapshot` means the invoice renders identically in five years.

Indexes:
- `{business_id: 1, fy: 1, seq: 1}` unique → numbering integrity
- `{business_id: 1, idempotency_key: 1}` unique → replay protection
- `{business_id: 1, customer_id: 1, issued_at: -1}`
- `{business_id: 1, status: 1, issued_at: -1}`
- `{business_id: 1, is_walkin: 1, issued_at: -1}`

### 2.7 `payments`

```json
{
  "_id": ObjectId,
  "business_id": ObjectId,
  "customer_id": ObjectId,
  "amount_paise": 110000,
  "mode": "cash",                 // cash | upi | bank | cheque | card
  "reference": "",
  "allocations": [
    { "invoice_id": ObjectId, "amount_paise": 100000 }
  ],
  "unallocated_paise": 10000,     // becomes a customer advance (P17)
  "received_at": ISODate,
  "idempotency_key": "01J...",
  "created_at": ISODate
}
```

Allocation is FIFO by oldest unpaid invoice. Anything not consumed by invoices but still covered by
the customer's overall balance is recorded as a plain `payment` credit (it settled an uninvoiced
debit such as an opening balance). Only the part that pushes the balance negative is recorded as
`advance`. Applying an advance to a new invoice writes no extra credit — see ADR 0009.

### 2.8 `ledger_entries` (append-only)

```json
{
  "_id": ObjectId,
  "business_id": ObjectId,
  "customer_id": ObjectId,
  "entry_type": "credit",          // debit (owes more) | credit (paid / advance)
  "amount_paise": 10000,
  "reason": "advance",             // invoice | payment | advance | advance_applied | opening | void_reversal | adjustment
  "reference": { "kind": "invoice", "id": ObjectId },
  "running_balance_paise": 10000,
  "created_at": ISODate
}
```

`running_balance_paise` is a rendering convenience; the authoritative balance is
`Σ debits − Σ credits`. A negative balance is an advance. Nightly recompute logs drift.

Index: `{business_id: 1, customer_id: 1, created_at: -1}`.

### 2.9 `counters`

```json
{ "_id": "invoice:67f...:2026-27", "business_id": ObjectId, "fy": "2026-27", "seq": 1 }
```

Incremented with `$inc` **inside the invoice transaction**; `seq` renders as zero-padded 4 digits in
`{PREFIX}/{FY}/{0001}`.

### 2.10 `voice_sessions`

```json
{
  "_id": "vs_01J...",
  "business_id": ObjectId,
  "user_id": ObjectId,
  "mode": "silent",               // silent | voice
  "started_at": ISODate,
  "ended_at": ISODate,
  "turn_count": 12,
  "nav_count": 2,
  "undo_count": 1,
  "stt_provider": "moonshine",
  "llm_provider": "deterministic",
  "failures": [ { "turn": 4, "code": "LOW_CONFIDENCE", "text": "..." } ]
}
```

**No audio, ever** (A8). TTL 30 days on `started_at`.

### 2.11 `audit_log`

```json
{
  "_id": ObjectId,
  "business_id": ObjectId,
  "actor_id": ObjectId,
  "action": "invoice.void",       // create | update | void | undo | payment | export | delete
  "entity": { "kind": "invoice", "id": ObjectId },
  "before": null,
  "after": { "total_paise": 10000, "status": "void" },
  "turn_id": "turn_01J...",
  "at": ISODate
}
```

Undo (V10) is recorded as `action: "undo"` with a reference to the reversing entries, plus a
`undoable_until` timestamp (commit + 30 s) used to reject late undos.

### 2.12 `idempotency_keys`

```json
{ "_id": "01J...", "business_id": ObjectId, "endpoint": "POST /invoices",
  "response_code": 201, "response_body": { "...": "..." }, "created_at": ISODate }
```

TTL 24 h. The unique index on the target collection is the second line of defence.

---

## 3. Units and conversion

One base unit per item (P25). Packs are a conversion, not a second unit.

| Kind | Base | Conversions |
|---|---|---|
| weight | `kg` | 1 g = 0.001 · 1 quintal = 100 · 1 bori/bag = `pack_size` (per item) |
| volume | `litre` | 1 ml = 0.001 |
| count | `piece` | 1 dozen = 12 · 1 peti/box = `pack_size` (per item) |
| length | `metre` | 1 cm = 0.01 · 1 ft = 0.3048 |

Unknown units ("thaili") are stored verbatim with `unit_kind: "custom"` and never converted. A
slightly awkward record beats a silently wrong one.

---

## 4. Money and tax

- Storage: `int64` paise. API: integer paise. Client formats with Indian grouping.
- **Slabs: 0 / 5 / 12 / 18 / 28%**, stored as basis points `0 / 500 / 1200 / 1800 / 2800`. No cess.
- **Inclusive/exclusive is per business** (`gst_inclusive`), default **exclusive** for rate mode.
  Total mode is **always inclusive** — the amount the customer agreed to pay contains the tax.

```
rate mode, exclusive:  taxable = amount;                 tax = round(amount × bp / 10000)
rate mode, inclusive:  taxable = round(amount × 10000 / (10000 + bp)); tax = amount − taxable
total mode:            taxable = round(amount × 10000 / (10000 + bp)); tax = amount − taxable
```

Invariants asserted in tests: `Σ line_total == total − round_off`; `taxable + tax == line_total`;
`receivable == total − advance_applied`.

---

## 5. Transactions

**Invoice commit** (the only multi-document transaction):

```js
session.withTransaction(async () => {
  const counter = await counters.findOneAndUpdate(
    { _id: `invoice:${businessId}:${fy}` },
    { $inc: { seq: 1 } },
    { upsert: true, returnDocument: "after", session }
  );

  const invoice = await invoices.insertOne({ ...doc, seq: counter.seq }, { session });

  for (const line of trackedLines) {
    await stockMovements.insertOne({ ...movement, session });
    await items.updateOne({ _id: line.item_id }, { $inc: { qty_on_hand: -line.qty } }, { session });
  }

  // consume an existing advance first (P17)
  const applied = Math.min(Math.max(0, -customer.balance_paise), total);
  if (applied > 0) await ledgerEntries.insertOne({ ...advanceApplied, amount_paise: applied, session });

  await ledgerEntries.insertOne({ ...debitForTotal, session });
  await customers.updateOne({ _id: customerId }, { $inc: { balance_paise: total - applied } }, { session });
});
```

**Payment**: payment + per-invoice credits + advance credit for any unallocated remainder + invoice
status updates + customer balance, in one transaction.

**Void**: reversing stock movements + reversing ledger entries + `status: "void"` + customer
balance adjustment, in one transaction. Nothing is deleted.

---

## 6. Demo mode data

The "demo bharo" button (P14) inserts ~12 items and ~5 customers tagged `is_demo: true`, and sets
`businesses.demo_seeded_at`. "Demo hatao" deletes exactly those documents. Demo data is never
seeded automatically.

---

## 7. Reconciliation jobs

| Job | Cadence | Action |
|---|---|---|
| `recompute_item_qty` | nightly | `qty_on_hand` = Σ movements. Log drift, never auto-fix |
| `recompute_customer_balance` | nightly | Σ debits − Σ credits. Log drift |
| `audit_orphans` | weekly | movements/invoices/ledger entries referencing missing parents |
| `expire_voice_sessions` | TTL | Mongo TTL index |

---

## 8. Retention and privacy

| Data | Retention | Notes |
|---|---|---|
| Business, customers, items, invoices, ledger | Until deleted by support (T20) | Export required first |
| Voice sessions | 30 days (TTL) | No audio |
| Idempotency keys | 24 h (TTL) | |
| Audit log | 1 year | |
| Redis turn state | 10 min | |
| Auth session | 7 days, sliding | |

`dpdp_consent_at` on the business records that the signup consent screen was accepted; the notice
text version is stored alongside it so we can prove which version was agreed to.

---

## 9. Migrations

Versioned Go files in `api/internal/migrate`, applied at startup:

1. `20261128_001_init_validators` — schemas + indexes
2. `20261128_002_seed_industries` — the 12 industry values
3. `20261128_003_unit_table` — canonical units (code-only)
4. `20261128_004_walkin_customer` — creates one `is_walkin` customer per existing business

Adding an optional field needs no migration. Changing a field's meaning does, and must backfill in
resumable batches — never a blocking `updateMany` on a live collection.
