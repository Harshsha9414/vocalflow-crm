# API

Version 1.0 · 2026-11-27

Two surfaces: a small REST API for CRUD, PDFs and exports, and one WebSocket for the voice loop.
The browser talks to both; the WS also carries TTS audio back.

---

## 1. Conventions

| Concern | Rule |
|---|---|
| Base URL | `http://localhost:8080` (`NEXT_PUBLIC_API_URL`) |
| Auth | `vocalflow_session` JWT in an **httpOnly, SameSite=Lax** cookie, 7-day expiry |
| Content type | `application/json` except binary frames and PDF |
| Money | **integer paise**, always. `₹100.00` → `100` |
| Quantities | decimal as a JSON **string** (`"10.5"`), never a float |
| Timestamps | RFC 3339 UTC |
| IDs | 24-char hex ObjectId strings |
| Idempotency | `Idempotency-Key: <uuid>` **required** on every POST/PATCH that mutates |
| Errors | `{"error":{"code":"...","message":"...","details":{...},"retryable":false}}` |
| Trace | `X-Turn-Id` echoed on every response; logged with structured fields |

### Error codes

| Code | HTTP | Meaning |
|---|---|---|
| `AUTH_REQUIRED` | 401 | No or expired session |
| `FORBIDDEN` | 403 | Resource belongs to another business |
| `VALIDATION_FAILED` | 422 | Field-level problem; `details.fields` lists them |
| `AMBIGUOUS` | 409 | Needs a clarification answer before proceeding |
| `DUPLICATE` | 409 | Phone already exists (customer) or idempotent replay mismatch |
| `INSUFFICIENT_STOCK` | 409 | Sale exceeds stock and override not set |
| `NOT_FOUND` | 404 | |
| `RATE_LIMITED` | 429 | `Retry-After` set |
| `PROVIDER_TIMEOUT` | 504 | STT/LLM/TTS deadline exceeded; turn may be retried |
| `INTERNAL` | 500 | Never leaks a stack trace; always says "your data is safe" client-side |

---

## 2. Auth

### `POST /auth/signup`

```json
{ "email": "rakesh@example.com", "password": "…", "name": "Rakesh Sharma" }
```

No email verification (T1). Returns a session cookie and `{ "user_id": "...", "business_id": null }`.
`business_id` is null until onboarding completes.

### `POST /auth/login`

```json
{ "email": "…", "password": "…" }
```

Rate limit: 5 attempts / 15 min / IP + email. Constant-time comparison; identical error for unknown
email and wrong password.

### `POST /auth/logout`

Clears the cookie.

> **Password reset:** none, by decision. `vocalflow admin set-password --email …` on the host.
> Documented in the README because a user *will* ask.

---

## 3. Onboarding

### `GET /me`

```json
{
  "user": { "id": "...", "email": "...", "name": "..." },
  "business": null,
  "onboarding": { "required": true, "step": "language" }
}
```

`step` walks `language → company_name → industry → upi → done`. Onboarding is resumable (FR-ONB-05).
The UI is silent: there is no TTS. A voice answer is transcribed, sent to
`POST /onboarding/interpret`, and shown on a confirmation card.

### `PATCH /me/business`

Creates on the first call, updates afterwards. Partial body is valid — this is the document-
flexibility the product actually needs.

```json
{
  "ui_language": "hi",
  "name": "Sharma Hardware",
  "industry": "hardware",
  "gst_enabled": true,
  "gstin": "23ABCDE1234F1Z5",
  "upi_id": "sharma@okaxis",
  "state_code": "23"
}
```

Validation is a JSON schema; unknown fields are rejected (not silently dropped) so a client bug is
visible immediately.

### `POST /onboarding/interpret`

Turns one finalized transcript into one proposed answer. It never writes; the client saves the value
with `PATCH /me/business` only after the owner taps **Confirm** on the card.

```json
// request
{ "step": "company_name", "transcript": "mera dukaan ka naam Sharma Hardware hai", "language": "hinglish" }

// response
{ "value": "Sharma Hardware", "valid": true, "confidence": 0.99, "source": "llm", "reason": "" }
```

- The LLM extracts `language`, `company_name` and `industry`. `upi` is parsed deterministically and
  never sent to the LLM.
- `valid=false` means the client shows **Retry** / **Edit**, not **Confirm**.
- `source` is `llm`, `deterministic` or `fallback`. If the LLM is unavailable or returns an invalid
  value, a deterministic parser tries the answer; the card can still proceed.
- A stale step returns `409 STEP_MISMATCH` with `details.current_step`; the client reloads `/me`.
- Transcripts are capped at 1,000 characters and the endpoint is rate-limited per user.

### `POST /onboarding/skip`

Applies the server-owned default for one step and returns the updated `me` payload.

```json
{ "step": "company_name" }
```

| Step | Default |
|---|---|
| `language` | `ui_language: "en"`, `voice_language: "en"` |
| `company_name` | `"<owner's signup name>'s Shop"` |
| `industry` | `"other"` |
| `upi` | `upi_deferred: true` |

The default goes through the same allowlist, validation and `SaveBusiness` path as a typed answer.
A stale step returns `409 STEP_MISMATCH` just like interpret.

---

## 4. Customers

| Method | Path | Notes |
|---|---|---|
| `GET` | `/customers?q=&limit=&cursor=` | Search by name prefix or phone; `q` above 2 chars |
| `POST` | `/customers` | Requires name or phone |
| `GET` | `/customers/{id}` | Includes `balance_paise` and last 5 ledger entries |
| `PATCH` | `/customers/{id}` | Voice edits land here |
| `DELETE` | `/customers/{id}` | Blocked if the customer has invoices; suggest voiding instead |

```json
// POST /customers
{ "name": "Rakesh Sharma", "phone": "9876543210", "email": null,
  "address": { "line1": "MG Road" }, "notes": null,
  "opening_balance_paise": 500000 }
```

`opening_balance_paise` writes a single `opening` ledger entry in the same request. It is accepted
only during the first 30 days after onboarding; afterwards the server returns `422` and suggests an
adjustment. `gstin` is accepted only when the request also carries `"b2b": true`.

`409 DUPLICATE` with `details.existing_id` when the phone matches — the client renders D2
("update or add new?") and either PATCHes or retries with `{"allow_duplicate_name": true}`.

---

## 5. Items and stock

| Method | Path | Notes |
|---|---|---|
| `GET` | `/items?q=&low_stock=true` | |
| `POST` | `/items` | name, unit, optional `pack_size`/`pack_label`, prices, gst rate |
| `PATCH` | `/items/{id}` | |
| `GET` | `/items/{id}/movements?limit=` | Append-only history |
| `POST` | `/stock/movements` | `{item_id, type, qty, unit, unit_price_paise?, reason?}` |
| `GET` | `/stock/low` | Items at or below threshold |

`POST /stock/movements` with `type: "sale"` is rejected — sales are only ever created by an invoice,
inside its transaction. Direct sale movements would create a second write path and break the
invariant.

---

## 6. Invoices

### `POST /invoices`

```json
{
  "customer_id": "...",
  "is_walkin": false,
  "lines": [
    { "item_id": "...", "qty": "10", "unit": "kg", "amount_mode": "rate",  "rate_paise": 1000 },
    { "item_id": "...", "qty": "3",  "unit": "kg", "amount_mode": "total", "line_amount_paise": 10000 }
  ],
  "gst_enabled": true,
  "gst_inclusive": false,
  "place_of_supply": "23",
  "allow_negative_stock": false,
  "notes": ""
}
```

When `is_walkin` is true, `customer_id` is omitted and the server attaches the business's Cash
Customer. `gst_inclusive` defaults to the business setting; total-mode lines are always treated as
inclusive regardless. No `hsn_code` field exists — it is rejected if sent (ADR 0006).

The server recomputes every amount. A client-supplied `total_paise` is ignored — never trusted.

```json
// 201
{ "id": "...", "number": "SH/2026-27/0001", "fy": "2026-27", "seq": 1,
  "total_paise": 20000, "status": "unpaid", "pdf_url": "/invoices/....pdf" }
```

| Method | Path | Notes |
|---|---|---|
| `GET` | `/invoices?status=&customer_id=&from=&to=&limit=` | |
| `GET` | `/invoices/{id}` | |
| `GET` | `/invoices/{id}.pdf` | `Content-Type: application/pdf`; `?lang=hi|en|bi` |
| `POST` | `/invoices/{id}/void` | Requires a reason; writes a reversal, never deletes |
| `POST` | `/invoices/{id}/payments` | See below |

### `POST /invoices/{id}/payments`

```json
{ "amount_paise": 110000, "mode": "upi", "reference": "TXN123", "received_at": "2026-11-27T10:00:00Z" }
```

Allocation is FIFO by oldest unpaid invoice. Any remainder becomes a **customer advance**
(`unallocated_paise`), which the next invoice consumes automatically. A refund is still out of scope —
the money stays in the books as credit.

---

## 7. Ledger and payments

| Method | Path | Notes |
|---|---|---|
| `GET` | `/customers/{id}/ledger?from=&to=` | Statement with running balance |
| `POST` | `/payments` | Lump-sum against a customer, allocated FIFO by oldest unpaid invoice |
| `GET` | `/payments?from=&to=` | |

FIFO allocation is deliberate: it is what a shop owner means by "das hazaar jama karo" without
naming an invoice. The response lists exactly which invoices were settled, so the card can show it.

### `POST /undo`

```json
{ "turn_id": "turn_01J..." }
```

Reverses the last committed action if it is within 30 seconds: opposite stock movements, a reversing
ledger entry, and the invoice marked `void`. It never deletes anything. Returns `409` with
`details.reason: "undo_window_expired"` after the window, and the client then offers the void flow
instead. Payments that were already allocated across invoices are not undoable — they need an
explicit correction.

---

## 8. Queries

### `POST /queries`

```json
{ "kind": "sales_total", "period": "today" }
{ "kind": "stock", "item_id": "..." }
{ "kind": "balance", "customer_id": "..." }
{ "kind": "low_stock" }
```

```json
{ "kind": "sales_total", "period": "today",
  "value_paise": 1245000, "count": 14,
  "speech_hi": "आज की बिक्री बारह हज़ार चार सौ पचास रुपये हुई, चौदह बिल।",
  "speech_en": "Today's sales: ₹12,450, 14 bills." }
```

Numbers are computed in Go and rendered into a template. The LLM never produces a figure
(FR-QRY-02); at most it selects which template to use.

---

## 9. Queries, export and demo data

| Method | Path | Notes |
|---|---|---|
| `GET` | `/v1/queries/sales?period=today` | `today`, `yesterday`, `week`, `month`, `year` (FY). Server-computed |
| `GET` | `/v1/queries/stock?item=` | Fuzzy item match |
| `GET` | `/v1/queries/low-stock` | Items at or below their threshold, lowest first |
| `GET` | `/export/customers.csv` | UTF-8 BOM so Excel opens Devanagari correctly |
| `GET` | `/export/items.csv` | |
| `GET` | `/export/invoices.csv?from=&to=` | One row per invoice |
| `POST` | `/v1/demo/seed` | Inserts 12 items and 5 customers with `is_demo: true` |
| `DELETE` | `/v1/demo` | Deletes only `is_demo: true` records |

Query answers are also delivered over the WebSocket as `{"type":"answer", "kind":...}` events with
`speech_hi`/`speech_en` and the raw numbers. The client renders the card; it never computes money.

---

## 10. WebSocket — `/ws/voice`

Authenticated by the session cookie during the HTTP upgrade. **No token in the query string** — it
ends up in proxy logs.

One socket per tab. Turn state lives server-side in Redis under `turn:{session_id}`, so a reconnect
resumes mid-turn.

### 10.1 Client → server

| Frame | Payload | Notes |
|---|---|---|
| binary | raw **PCM16LE, mono, 16 kHz**, 20 ms chunks | No container, no base64. ~640 bytes/frame |
| `start` | `{"type":"start","turn_id":"..."}` | Opens a turn; client generates the id |
| `utterance_end` | `{"type":"utterance_end","turn_id":"..."}` | VAD closed the utterance |
| `text` | `{"type":"text","text":"...","turn_id":"..."}` | Type-in path — identical downstream |
| `confirm` | `{"type":"confirm","proposal_id":"...","idempotency_key":"..."}` | The only way to commit |
| `deny` | `{"type":"deny","proposal_id":"..."}` | Discards; context may be carried |
| `cancel` | `{"type":"cancel"}` | Abandons the turn |
| `set_language` | `{"type":"set_language","language":"hi"}` | Mid-session change |
| `ping` | `{"type":"ping","t":123}` | Every 20 s; server replies `pong` |

Audio limits: 60 s or 2 MB per turn, whichever comes first. Exceeding either closes the turn with
`TURN_TOO_LONG`.

### 10.2 Server → client

| Frame | Payload |
|---|---|
| `ready` | `{"type":"ready","turn_id":"...","mode":{"stt":"moonshine","llm":"deterministic","tts":"off"},"degraded":false}` |
| `listening` | `{"type":"listening"}` |
| `thinking` | `{"type":"thinking","after_ms":400,"message_hi":"एक सेकंड…","message_en":"One second…"}` |
| `partial` | `{"type":"partial","text":"..."}` — streaming STT only |
| `transcript` | `{"type":"transcript","text":"...","confidence":0.91,"language":"hi"}` |
| `clarify` | `{"type":"clarify","question_hi":"...","question_en":"...","options":[{"id":"a","label_hi":"..."}]}` |
| `proposal` | `{"type":"proposal","proposal_id":"...","intent":"invoice.create","record":{...},"warnings":[{"field":"rate","code":"LOW_CONFIDENCE"}],"readback_hi":"...","readback_en":"..."}` |
| `answer` | `{"type":"answer","card":{...},"speech_hi":"...","speech_en":"..."}` |
| `committed` | `{"type":"committed","proposal_id":"...","entity":{"kind":"invoice","id":"...","number":"SH/2026-27/0001"}}` |
| `degraded` | `{"type":"degraded","from":"sarvam","to":"moonshine","reason":"timeout"}` |
| `error` | `{"type":"error","code":"...","message_hi":"...","message_en":"...","retryable":true}` |
| `tts_start` / binary / `tts_end` | TTS audio as PCM16 16 kHz, same format as mic input |

**Direction disambiguates binary frames.** Client→server binary is microphone audio; server→client
binary is TTS audio. No envelope, no base64, no JSON overhead on the audio path.

### 10.3 The proposal contract

A `proposal` is the only object that can be committed, and `confirm` is the only message that can
commit it.

```json
{
  "type": "proposal",
  "proposal_id": "prop_01J...",
  "intent": "invoice.create",
  "record": {
    "customer": { "id": "...", "name": "Sharma Ji" },
    "lines": [
      { "name": "Chawal", "qty": "10", "unit": "kg", "amount_mode": "rate",
        "rate_paise": 1000, "line_amount_paise": 10000 }
    ],
    "subtotal_paise": 9524,
    "tax_paise": 476,
    "round_off_paise": 0,
    "total_paise": 10000
  },
  "warnings": [],
  "expires_at": "2026-11-27T10:10:00Z"
}
```

Guarantees:

- The proposal is **not** a database write. It is stored in Redis with a 10-minute TTL.
- `record` is fully computed server-side, including tax and totals.
- The client **must not** let the user edit `record` fields directly; edits go back through the
  pipeline (voice or `text`) so they are re-validated.
- `confirm` resolves the proposal by id; if it expired, the server returns
  `409 AMBIGUOUS` with `details.reason: "proposal_expired"` and re-asks.

### 10.4 Example session

```
C → {"type":"start","turn_id":"t1"}
S → {"type":"listening"}
C → <binary × ~120>                      // 2.4 s of speech
C → {"type":"utterance_end","turn_id":"t1"}
S → {"type":"transcript","text":"Sharma ji ke liye das kilo chawal das rupaye per kilo","confidence":0.88,"language":"hi"}
S → {"type":"proposal","proposal_id":"p1","intent":"invoice.create", ...}
S → {"type":"tts_start"} <binary × N> {"type":"tts_end"}      // silent mode: omitted
C → {"type":"confirm","proposal_id":"p1","idempotency_key":"01J..."}
S → {"type":"committed","proposal_id":"p1","entity":{"kind":"invoice","id":"...","number":"SH/2026-27/0001"}}
```

---

## 11. Rate limits

| Scope | Limit |
|---|---|
| Turns | 30 / minute / business |
| Auth | 5 / 15 min / IP+email |
| PDF render | 60 / hour / business |
| Export | 10 / hour / business |
| Concurrent sockets | 5 / user |

Limits live in Redis (`INCR` + `EXPIRE`). A 429 during a voice turn is spoken, not just returned:
"thoda ruk kar boliye" — a silent 429 looks like a broken app.

---

## 12. Contract testing

REST and WS payloads are defined once in `api/internal/contract/*.schema.json`. Go generates
validators from them; the web app generates TypeScript types from the same files. A contract test
fails the build if either side drifts. There is no second, hand-maintained type definition anywhere
in the repo.
