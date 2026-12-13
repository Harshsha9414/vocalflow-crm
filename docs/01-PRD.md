# PRD — Vocalflow MVP

Version 1.0 · 2026-11-27 · Status: approved for build

---

## 1. Problem

A hardware shop in Bhopal, a garment wholesaler in Jaipur, a medical store in Coimbatore: they run
on a printed bill book and one Excel file that a relative made once. They are not avoiding software
because they can't afford it — ₹500/month is nothing. They avoid it because:

1. **Every CRM starts with a form.** A form demands that you know what fields exist, what format a
   GSTIN takes, and where "customer" ends and "invoice" begins. They don't, and nobody at the shop
   can teach them.
2. **They cannot type.** Hindi keyboard layouts, transliteration, and 6-inch screens make data entry
   slower than writing in a ledger with a pen. So they never do it, and the software stays empty.
3. **Software assumes a quiet office and a clear accent.** A shop counter has a fan, a TV, three
   people talking, and a customer speaking Bhojpuri-flavoured Hindi. Voice products built in
   California fall apart here.

The result: the ledger is still paper, udhaar is remembered or forgotten, and stock is a guess.

## 2. Users

### Primary persona — Rakesh, 41

Hardware and sanitaryware, Bhopal. 3 people in the shop counting himself. ~60 regular customers,
~300 SKUs, ₹8–15 lakh monthly turnover. Android phone, 4G, patchy indoors. Speaks Hindi; uses
English words naturally ("bill", "GST", "payment", "stock"). Reads Devanagari slowly, English
poorly. Has never used a CRM. Has used WhatsApp Business and Paytm.

**What he will actually do on day one:** press one big button, talk, and check that the app heard
him right. If it gets his customer's name wrong twice, he stops using it — permanently.

### Secondary persona — Sunita, 34

Saree wholesale, Jaipur. More literate, uses WhatsApp catalogue and a notebook. Wants speed, not
hand-holding. Will adopt anything that makes billing faster than her notebook.

### Anti-persona

A funded D2C brand wanting a sales pipeline, lead scoring, and email sequences. Building for them
would produce a product Rakesh abandons in a week.

## 3. Jobs to be done

| When… | I want to… | So that… |
|---|---|---|
| a customer buys something | make a bill in under a minute, hands-free | the queue doesn't grow and I don't lose the sale |
| someone takes goods on credit | record the udhaar accurately at that moment | I'm not arguing about ₹2,000 six weeks later |
| stock arrives or runs low | tell the app what came in, and be warned before I run out | I don't turn a customer away |
| I'm away from the counter | ask what today's sale was and who owes me | I know where I stand without opening a register |
| I don't remember a customer's details | find them by saying their name | I don't ask the customer to repeat himself |

## 4. Product principles

1. **Talk is the interface; the screen is the receipt.** Every voice action produces a visual
   artefact the user can verify at a glance.
2. **Nothing is written until it is confirmed.** No optimistic saves, ever. The record freezes, the
   user approves, then it commits.
3. **Never guess about money.** Ambiguity triggers exactly one question, not a silent assumption.
4. **Degrade, don't break.** No key, no internet, no TTS, bad accent — each has a defined fallback
   state, not an error page.
5. **The user's language, not ours.** "Udhaar", "bill", "jama", "baaki" — not "receivable",
   "transaction", "outstanding balance".
6. **Zero configuration.** If a shop owner has to visit a settings page, we have failed.

## 5. Scope

### In scope

Customers · stock (quantity, movements, opening stock, low-stock) · GST invoicing with PDF (A4 +
80mm) + UPI QR · walk-in cash bills · udhaar, advances and payments (ledger) · opening balances ·
voice read queries, voice navigation and 30-second undo · Hindi/English voice and UI · CSV export ·
keyless demo mode.

### Out of scope

**Discounts and promotional pricing** (a negotiated price is a total, not a discount) · **HSN/SAC
codes** (ADR 0006) · credit notes and partial returns · customer merge · profit/margin reports ·
business logo on invoices · per-customer credit limits · WhatsApp sharing · e-invoice/IRN · payment
gateway reconciliation · multiple users/roles · purchase orders and suppliers as first-class
entities · batch/expiry · iOS Safari · offline mode · regional languages beyond Hindi/English ·
PWA install · mobile app store builds.

## 6. Functional requirements

Each requirement is testable. IDs are stable and referenced by tests.

### 6.1 Onboarding — `FR-ONB`

| ID | Requirement |
|---|---|
| FR-ONB-00 | **Before** onboarding begins, a visual language gate offers हिंदी / English / Hinglish, each label in its own script. It is the only text-first screen; the remaining steps are silent confirmation cards |
| FR-ONB-01 | After signup and language selection, the app asks for the company name. A voice answer is transcribed, sent to the LLM for extraction, and shown on a confirmation card |
| FR-ONB-02 | The card offers Confirm, Say again and Edit. Nothing is saved until Confirm; an invalid extraction never shows Confirm |
| FR-ONB-03 | The same card loop applies to industry. The LLM maps the answer to one of 12 Indian SMB categories plus "other", and the server validates the stable id |
| FR-ONB-04 | The chosen language drives every subsequent string and the default STT language hint |
| FR-ONB-05 | Onboarding is resumable: a dropped connection resumes at the same step, not from the start |
| FR-ONB-06 | Onboarding is silent: no TTS. Every question is text on a card, the card shows the raw transcript and the extracted value, and a Type answer path is always available |
| FR-ONB-07 | The UPI ID for the invoice QR is captured by voice or typing, parsed deterministically (never sent to the LLM), pattern-validated, skippable, and editable later |
| FR-ONB-08 | A DPDP consent screen (terms, privacy notice, voice-processing disclosure) precedes the language gate and records its accepted version |
| FR-ONB-09 | Every step can be skipped. The server stores `en`, "`<owner>'s Shop`", `other` and `upi_deferred` respectively; the owner can edit these later in Settings |

### 6.2 Customers — `FR-CUS`

| ID | Requirement |
|---|---|
| FR-CUS-01 | A single utterance can carry name, phone, email, address, and notes; missing fields are allowed |
| FR-CUS-02 | Only a name **or** a phone number is required; a customer with only a name is valid |
| FR-CUS-03 | Before saving, the parsed record is frozen and displayed; nothing is written until confirmed |
| FR-CUS-04 | Phone numbers are normalised to 10 digits (+91 stripped); invalid lengths are flagged, not silently accepted |
| FR-CUS-05 | If the phone matches an existing customer, the app asks "update or add new?" before writing |
| FR-CUS-06 | An existing customer can be amended by voice ("Rakesh ka number badal do") |
| FR-CUS-07 | Customer list is searchable by name and phone, and shows outstanding balance |
| FR-CUS-08 | Exactly one "Cash Customer" per business, auto-created, hidden from lists and search, used for walk-in bills |
| FR-CUS-09 | An existing outstanding balance can be entered by voice ("Rakesh ka puraana baaki paanch hazaar"), creating an `opening` ledger entry |
| FR-CUS-10 | A customer GSTIN is captured only for B2B bills, and only when the owner says "GST bill" |

### 6.3 Stock — `FR-STK`

| ID | Requirement |
|---|---|
| FR-STK-01 | Stock entry accepts quantity, unit, item name, and cost price in one utterance |
| FR-STK-02 | "₹40" with a quantity and a unit is resolved as per-unit or total; if both readings are plausible, the app asks exactly one question |
| FR-STK-03 | Unit conversions are supported for kg/g/quintal, litre/ml, and dozen/piece; unknown units are stored as free text |
| FR-STK-04 | Every stock change writes an immutable movement (`purchase` / `sale` / `adjustment`) with before/after quantity |
| FR-STK-05 | Selling more than available is blocked by default, with an explicit "allow negative stock" override |
| FR-STK-06 | A low-stock threshold per item drives an alert surfaced on the dashboard and in voice query answers |
| FR-STK-07 | Stock on hand is derived from movements, not stored as a mutable counter, and is reconciled nightly |
| FR-STK-08 | Existing stock is entered as an `opening` movement, so on-hand is correct on day one |
| FR-STK-09 | An unknown item name triggers a one-confirm creation proposal ("naya item banaun?"), never a silent SKU |
| FR-STK-10 | One base unit per item plus an optional pack conversion (1 bori = 50 kg); packs convert at parse time |
| FR-STK-11 | Selling below zero is allowed only after an explicit spoken confirmation |

### 6.4 Invoicing — `FR-INV`

| ID | Requirement |
|---|---|
| FR-INV-01 | A bill can be built line by line by voice, with each line confirmed as it is added |
| FR-INV-02 | GST is on/off per business; when on, GSTIN, slab (0/5/12/18/28), and CGST/SGST/IGST (or IGST for inter-state) are applied. **HSN/SAC is never captured** (ADR 0006) |
| FR-INV-03 | Invoice numbers are sequential per business per financial year, with no gaps, allocated at commit time |
| FR-INV-04 | Totals are computed in integer paise; the displayed total must equal the sum of lines plus tax, always |
| FR-INV-05 | Committing an invoice atomically decrements stock for every tracked line |
| FR-INV-06 | The PDF contains business details, GST breakup, amount in words (Indian numbering), and a UPI QR code |
| FR-INV-07 | An invoice can be marked paid, partially paid, or unpaid; each payment writes a ledger entry |
| FR-INV-08 | A duplicate submit (same idempotency key) returns the original invoice, never a second one |
| FR-INV-09 | Each line is `rate` mode (rate authoritative) or `total` mode (amount authoritative); explicit cues decide, and true ambiguity triggers exactly one question |
| FR-INV-10 | There is no discount field; a negotiated price is a total-mode line, and round-off is the only invoice-level adjustment |
| FR-INV-11 | Total mode extracts GST from inside the stated amount (tax-inclusive) and stores the amount, never a derived rate, as authoritative |
| FR-INV-12 | A bill can be raised without a named customer; it is attached to the business's single "Cash Customer" (`is_walkin`) |
| FR-INV-13 | An issued invoice is immutable; corrections are void + reissue |
| FR-INV-14 | Voiding writes reversing ledger and stock entries and marks the invoice `void`; nothing is deleted |
| FR-INV-15 | A customer advance is consumed automatically before a new receivable is created |

### 6.5 Udhaar, ledger and payments — `FR-LED`

| ID | Requirement |
|---|---|
| FR-LED-01 | Every credit sale creates a receivable against the customer |
| FR-LED-02 | A payment can be recorded against a specific invoice or as a lump sum against the customer |
| FR-LED-03 | Customer balance = sum of debit entries − sum of credit entries, in paise |
| FR-LED-04 | The ledger is append-only; corrections are new entries, never edits |
| FR-LED-05 | A customer's ledger is readable by voice ("Rakesh ka kitna baaki hai") and on screen |

### 6.6 Voice queries — `FR-QRY`

| ID | Requirement |
|---|---|
| FR-QRY-01 | Supported queries: stock of an item, customer balance, today's sales, this month's sales, top items, low stock |
| FR-QRY-02 | Answers are generated from templates with server-computed numbers; the LLM never produces a figure |
| FR-QRY-03 | Every answer is shown as a card as well as spoken (or shown only, in Silent Mode) |
| FR-QRY-04 | An unrecognised query asks one clarifying question, then falls back to the type-in panel |

### 6.7 Voice interaction — `FR-VOX`

| ID | Requirement |
|---|---|
| FR-VOX-01 | Audio is captured at 16 kHz mono PCM16 and streamed over a binary WebSocket |
| FR-VOX-02 | Client-side VAD (Silero) segments utterances; end-of-speech is detected within 400 ms of silence |
| FR-VOX-03 | While TTS is playing, user speech stops playback within 200 ms (barge-in) |
| FR-VOX-04 | Self-echo is suppressed: input captured during TTS playback is ignored unless it exceeds the barge-in threshold |
| FR-VOX-05 | After two failed attempts, a type-in panel appears; it disappears again on the next successful voice turn |
| FR-VOX-06 | All destructive or irreversible actions require an explicit spoken/tapped confirmation |
| FR-VOX-07 | The transcript is displayed live, and the last utterance is always visible and re-readable |
| FR-VOX-08 | Six destinations are reachable by voice ("naya bill kholo", "grahak list", "dashboard") |
| FR-VOX-09 | "Undo karo" reverses the last committed action within 30 seconds, as a new reversing entry — never a delete |
| FR-VOX-10 | List answers speak the top three, then ask "aur bataun?" |
| FR-VOX-11 | Long-press on the mic gives push-to-talk, for noisy moments when VAD misfires |
| FR-VOX-12 | At most two clarification options are spoken at once |
| FR-VOX-13 | No wake word: listening begins after the tap-to-start gesture |

### 6.8 Fallback and mode behaviour — `FR-MODE`

| ID | Requirement |
|---|---|
| FR-MODE-01 | With no `SARVAM_API_KEY`, STT falls back to local Moonshine (English) and the UI shows a persistent "Demo" badge |
| FR-MODE-02 | With no TTS provider, all prompts render as text and confirmations as Yes / No |
| FR-MODE-03 | With no `LLM_API_KEY`, parsing uses the deterministic parser only; no feature becomes unavailable |
| FR-MODE-04 | Any provider failure mid-turn is retried once, then degrades, with a visible but non-blocking notice |
| FR-MODE-05 | The app is fully usable with an empty `.env` file and no internet connection (Demo mode) |

### 6.9 Export — `FR-EXP`

| ID | Requirement |
|---|---|
| FR-EXP-01 | Customers, items and invoices export as CSV (UTF-8 with BOM) that opens correctly in Excel with Devanagari intact |
| FR-EXP-02 | Export is available from the UI and by voice ("Excel mein do") |
| FR-EXP-03 | Export is never blocked by missing optional fields |

## 7. Acceptance criteria

### AC-1 — Add a customer in one breath

```
Given I am signed in and have tapped to start
When I say "Rakesh Sharma, phone 9876543210, Sharma hardware, MG road"
Then within 1.5 s the app shows a frozen customer card with name, phone, address
And nothing is written to the database
When I say "haan" or tap Yes
Then exactly one customer document exists with that phone
And the app says/asks "Rakesh Sharma saved. Aur kuch?"
```

### AC-2 — Ambiguous cost price

```
Given I have no item called "gehu"
When I say "500 kilo gehu, 40 rupaye"
Then the app does not save
And it asks exactly one question: "40 rupaye per kilo, ya total 40?"
When I answer "per kilo"
Then the card shows 500 kg at ₹40/kg = ₹20,000 and asks for confirmation
```

### AC-3 — Bill with stock decrement

```
Given item "gehu" has 700 kg on hand and GST is on at 5%
When I build a bill of 100 kg at ₹45/kg for Rakesh and confirm
Then one invoice is created with number <FY>/0001
And stock on hand becomes 600 kg
And a stock movement of type "sale" references the invoice
And a ledger debit of ₹4,725 exists against Rakesh
And the two writes are atomic — no partial state is observable
```

### AC-4 — Duplicate protection

```
Given an invoice submit that timed out
When the client retries with the same Idempotency-Key
Then the server returns the original invoice with HTTP 200
And exactly one invoice exists
```

### AC-5 — Failure recovery

```
Given the STT confidence is below threshold twice for the same intent
Then the type-in panel appears within 300 ms of the second failure
And the typed submission produces the same frozen-record confirmation as voice
```

### AC-6 — Silent Mode

```
Given no TTS provider is configured
When the app needs confirmation
Then no audio is played
And the frozen record is displayed with a "Yes" and "No" control, each at least 48 px tall
And a spoken "haan" also confirms
```

### AC-7 — Total-mode billing

```
Given item "chawal" has 50 kg on hand and GST is 5%, tax-inclusive
When I say "Sharma ji ke liye das kilo chawal, total sau rupaye" and confirm
Then exactly one line exists with amount_mode "total" and line_amount_paise 10000
And the stored rate is marked derived and is never used to recompute the amount
And taxable_paise + tax_paise equals 10000 exactly
And the invoice has no discount field and a zero round-off
```

### AC-8 — Language gate

```
Given a new signup with no business
When the app loads
Then the first screen offers हिंदी / English / Hinglish, each rendered in its own script
And no audio is played before a choice is made
When I choose हिंदी
Then every subsequent prompt is spoken and displayed in Hindi
```

## 8. Non-functional requirements

| Area | Requirement |
|---|---|
| Latency | p50 ≤ 800 ms, p95 ≤ 1.5 s end-of-speech → first response (audio or card) |
| Availability | Single-node Compose; a provider outage must degrade, never 500 the turn |
| Data safety | Every write is transactional or idempotent; no partial invoice/stock states |
| Security | Passwords hashed with argon2id, minimum 8 characters; JWT in httpOnly cookie, 7-day sliding; all tenant data scoped by `business_id` |
| Privacy | DPDP consent recorded at signup; no audio stored; transcripts retained 30 days; deletion via support/CLI after export |
| Accessibility | Minimum 18 px body text, 48 px tap targets, WCAG AA contrast, full keyboard operability of the type-in panel |
| Browser support | Android Chrome ≥ 120, desktop Chrome/Firefox. iOS Safari unsupported in MVP |
| Localisation | Every user-facing string exists in Hindi and English; no hardcoded copy in components |
| Observability | Structured logs with turn IDs; per-stage latency metrics; failure taxonomy counters |

## 9. Success metrics

| Metric | Target | How measured |
|---|---|---|
| Turns completed without typing | > 80% | `typein_used` / `turns` |
| Median time to create a bill | < 60 s | turn timestamps, bill intent start → commit |
| Wrong-record save rate | < 2% | records edited or deleted within 24 h of creation |
| First-attempt confirmation rate | > 95% | confirmed without a re-prompt |
| p95 turn latency | < 1.5 s | server-side histogram |
| Demo-mode task success (English) | > 85% | scripted eval corpus |
| Week-2 return rate (pilot) | > 40% | sessions per business |

## 10. Risks

| Risk | Impact | Mitigation |
|---|---|---|
| Indian-accent accuracy on the local model | Demo feels broken | Demo badge, confirmation gate, eval corpus, Sarvam as the real path, fine-tuning later |
| Silent Mode requires reading | Low-literacy users blocked | Large Devanagari, icons, spoken "haan/nahi" still works, TTS one env var away |
| User trusts a wrong record | Trust destroyed | Frozen-record confirmation, never guessing money, append-only ledger, easy correction by voice |
| GST rules misapplied | Legally wrong invoices | Conservative defaults, explicit place-of-supply question only when ambiguous, no e-invoice claims |
| Duplicate invoices from retries | Money and stock corrupted | Idempotency keys + unique index + transactional commit |
| Mic permission denied / insecure origin | Total failure with no explanation | Pre-flight check with a plain-language recovery screen |
| Scope creep into "real accounting" | MVP never ships | Decision log P1/P8; anything outside the four modules is a different release |
| No HSN on GST invoices | An accountant may reject a B2B invoice | Accepted trade-off (ADR 0006); reversal path is an optional per-item field surfaced only for "GST bill" |

## 11. Open questions (post-MVP)

WhatsApp delivery · supplier/purchase orders · returns and credit notes · multi-user roles ·
regional languages · offline queueing · audio capture for fine-tuning with consent.
