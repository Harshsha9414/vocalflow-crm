# Vocalflow

**A voice-first CRM for Indian small businesses that still run on ledgers, notebooks and Excel.**

Vocalflow lets a shop owner add a customer, add stock, raise a GST bill, record *udhaar*, take a
payment, and ask “how much did I sell today?” by speaking. It is designed for an Android phone on a
noisy shop counter, in English first, with Hindi and Hinglish available when a remote speech provider
is configured.

The product is deliberately **not** a generic sales CRM. There are no leads, deals, pipelines, tasks
or territory management. It is a working shop system: customers, inventory, bills, payments, ledger,
analytics and reports.

> **Status:** `v1.0.0-rc2` — feature-complete MVP, production-shaped Compose stack, hardened auth.
>
> **Verified in this repository:** 16/16 browser checks, 15/15 adversarial auth checks, 100% eval
> intent/slot accuracy, zero money errors, and a 250-turn load test with no failures.
>
> **Current validation boundary:** the voice path has been tested with real microphone audio in
> desktop Chrome. A physical Android device, TalkBack, HTTPS microphone access, a physical printer and
> Android PDF rendering are still field-validation items.

---

## Contents

1. [What Vocalflow does](#1-what-vocalflow-does)
2. [Who it is for](#2-who-it-is-for)
3. [Product rules](#3-product-rules)
4. [Feature tour by page](#4-feature-tour-by-page)
5. [Voice: how a turn actually works](#5-voice-how-a-turn-actually-works)
6. [Provider modes and graceful degradation](#6-provider-modes-and-graceful-degradation)
7. [Data correctness](#7-data-correctness)
8. [Authentication and security](#8-authentication-and-security)
9. [Data model](#9-data-model)
10. [HTTP API](#10-http-api)
11. [Voice WebSocket protocol](#11-voice-websocket-protocol)
12. [Repository layout](#12-repository-layout)
13. [Quickstart](#13-quickstart)
14. [First-run walkthrough](#14-first-run-walkthrough)
15. [Environment variables — every variable explained](#15-environment-variables--every-variable-explained)
16. [Production deployment](#16-production-deployment)
17. [Operations](#17-operations)
18. [Development and tests](#18-development-and-tests)
19. [Troubleshooting](#19-troubleshooting)
20. [Known limitations and roadmap](#20-known-limitations-and-roadmap)
21. [Documentation](#21-documentation)
22. [Licence](#22-licence)

---

## 1. What Vocalflow does

Vocalflow is a small-business CRM with a voice turn machine in front of it. The important flows are:

- **Customers** — add by name and phone, search, see lifetime sales and open bills, open a customer
  record with bills, ledger, notes and a timeline. When the phone question appears, speaking the
  10-digit number attaches it to that customer; a wrong-length number is asked again (the name
  stays in context), and Skip shows the card immediately. Delete by voice (“delete Shyam”), from
  the record page or list, or via `DELETE /v1/customers/{id}` — blocked with `409
  CUSTOMER_HAS_HISTORY` when bills, payments or ledger entries exist, since history is never deleted.
- **Stock** — add opening stock or purchases, adjust quantities, ask what is left, get low-stock
  warnings, and view an append-only movement history. Delete untouched items by voice (“delete
  wheat from stock”), from the record page or list, or via `DELETE /v1/items/{id}` — blocked with
  `409 ITEM_HAS_HISTORY` when the item has bills or sales.
- **Bills** — say the whole bill in one breath (“bill for Shaan, 10 kg wheat at 20 rupees per kg”)
  and the confirmation card appears directly; “bus / theek hai / okay” confirms the visible card,
  and confirms a draft into a card when no card is shown yet. When a line is
  missing its item, quantity or price, the CRM asks for exactly that piece —
  including item-first phrasings like “wheat ka bill banao Sham ke naam par”.
  “Cancel” abandons what is in flight,
  while “void / delete bill” erases a saved bill. Build a GST bill line by line by voice, choose
  rate or total pricing, apply CGST/SGST or IGST, get per-financial-year numbering, render a PDF,
  show a UPI QR, print, and void with reversal (voice “void Sham's bill”, record-page Void button,
  or `POST /v1/invoices/{id}/void` — unpaid bills only).
- **Payments and udhaar** — record a payment by customer, allocate it FIFO across open bills, keep
  overpayment as an advance, show a running ledger, and answer “how much is pending?”. Void a
  receipt by voice (“void Sham's 500 payment”), from the payments list, or via `POST
  /v1/payments/{id}/void` — dues and bill balances are restored, nothing is erased.
- **Analytics** — server-computed sales, collections, receivables aging, GST, top customers/items,
  payment modes, inventory value, low stock and dead stock.
- **Reporting** — CSV exports that open correctly in Excel, low-stock reporting, and a 12-month demo
  workspace for walkthroughs.
- **Activity** — one derived feed across bills, payments, customers, stock and notes.
- **Voice everywhere** — a floating mic on every authenticated page, with page-aware context.

The UI is **English-first**. Hindi/Hinglish UI copy is available on key screens. Hindi/Hinglish
**speech** requires `SARVAM_API_KEY`; without it, voice input is disabled and typed entry still works.

---

## 2. Who it is for

The primary user is an owner-operator of a Tier-2/Tier-3 Indian shop:

- a hardware, kirana, provision, cloth, medicine, mobile-accessory or similar small business;
- an Android phone is the main computer;
- the counter is noisy and the owner is busy;
- the owner speaks a mix of Hindi, English and local words;
- the owner may read slowly or prefer not to type;
- the business already has a paper ledger, a notebook, or an Excel sheet.

The product therefore optimizes for **fast confirmation**, **large touch targets**, **plain language**,
**Indian money/units**, and **never losing a transaction because a model or network failed**.

---

## 3. Product rules

These rules explain most of the implementation choices:

1. **Voice is primary, but never the only path.** Every voice screen has a type-in fallback. Two
   consecutive failures automatically open the typed input so a user is never trapped in a voice loop.
2. **Financial and inventory writes require confirmation.** Speech becomes a proposal card. Invoices,
   payments, customer records and stock movements are only written after “yes” (or an explicit confirm
   button). Plain-text notes are the deliberate low-risk exception: a customer-page note is saved
   immediately because it has no money or stock consequence.
3. **The server owns money.** All money is integer paise (`int64`), never floating point. The browser
   may display ₹, but the API stores and validates paise. Quantities use decimals carefully and are
   transported as strings where precision matters.
4. **The LLM is not an arithmetic engine.** The deterministic Go parser is the first choice. Groq/Qwen
   is used to clean a transcript and, only when the parser is unsure, to extract structured intent.
   Any model-produced money value is discarded unless the same number appears in the transcript.
5. **Sarvam is the only speech provider.** With `SARVAM_API_KEY` set, speech is transcribed and
   spoken in Hindi, Hinglish and English. Without it the API still boots, voice input is disabled
   with a clear reason, and typed turns, REST and the ledger are unaffected.
6. **A bad provider must not brick the shop.** A rejected Sarvam key disables voice input instead of
   failing typed turns. A failed LLM falls back to deterministic parsing. A failed TTS skips audio.
7. **Records are immutable and corrections are additive.** Bills are voided, not deleted. Stock and
   ledger entries are append-only; corrections are reversing entries.
8. **Every query is tenant-scoped.** Business ID always comes from the authenticated session, never
   from a request body.
9. **The UI is light mode only.** This is an intentional shop-counter decision, not a missing theme.
10. **No generic CRM objects.** No leads, deals, tasks, pipelines, forecasts or sales stages.

---

## 4. Feature tour by page

### Public/auth screens

| Route | Purpose |
|---|---|
| `/` | Public landing with sign-up and sign-in links |
| `/signup` | Name, email, password, DPDP consent version |
| `/login` | Email and password |
| `/onboarding` | Silent four-step setup: language, business name, industry, UPI. Voice answers go STT → LLM → confirmation card; there is no TTS |
| `/language` | Legacy route; redirects to `/onboarding` |

Signup creates the user and records `dpdp_consent_at` plus `dpdp_consent_version`. There is no email
verification in this MVP. The business record is created during onboarding, together with the hidden
“Cash Customer” used for walk-in bills.

### Workspace shell

The authenticated shell uses a Twenty-inspired layout:

- collapsible left sidebar, grouped into **Favorites**, **Workspace** and bottom utilities;
- top bar with business breadcrumb, search/command trigger, notifications and profile;
- `⌘K` / `Ctrl-K` command palette for navigation and record search;
- floating voice mic on every workspace page;
- mobile drawer and four-item bottom navigation;
- responsive tables and board views on customer, bill and inventory lists;
- notification button opens **Activity**; profile avatar opens **Settings**.

### `/app` — Dashboard

- Greeting and business context.
- Sales/revenue KPI for the selected range.
- Collections, outstanding balance, overdue amount, GST, stock value, average bill, bill count and
  customer count.
- Range switcher: 7 days, 30 days, 90 days, 12 months.
- Receivables aging.
- Top customers by outstanding balance.
- Low-stock list.
- Recent activity.
- Quick actions for the main voice flows.
- Empty states that link to the first useful action.

### `/customers` — Customers

- Search by name or phone.
- Table and board views.
- Filters for all/due/paid-style scopes supported by the page.
- KPI cards for customer count and balances.
- Create a customer by voice from this page; `POST /v1/customers` is available for typed API clients.
- Duplicate-phone guard: a phone number is unique inside a business.
- Walk-in “Cash Customer” is hidden from normal lists.
- The list includes derived stats: lifetime sales, open bills, average bill and last purchase.

### `/customers/[id]` — Customer record

A customer record behaves like a CRM account page:

- **Overview** — balance, contact details, recent activity and open bills.
- **Bills** — all bills for the customer.
- **Ledger** — append-only debit/credit statement with a running balance.
- **Notes** — plain-text notes created by typing or voice, with delete.
- **Timeline** — derived activity for the record.
- **Actions** — call link, start a payment, create a bill, or speak with the record as context.

Voice context on this page knows the customer. “Record five hundred rupees” and “add a note” apply to
that customer, without repeating the name.

### `/invoices` — Bills

- Search by bill number or customer.
- Table and board views; status filters for unpaid, partial, paid and void.
- KPI cards for billed value, paid value, outstanding and count.
- New bills are created through the voice turn machine, not through a second REST write path.
- Every row links to the bill record.

### `/invoices/[id]` — Bill record

- Full invoice header: number, FY, customer snapshot, status and dates.
- Line items with amount mode, rate, taxable value and CGST/SGST/IGST split.
- Totals, round-off, advance applied and receivable.
- UPI QR generated by the server.
- PDF download rendered in the browser.
- Print view.
- Payment history against the bill.
- Void action with a required reason; voiding reverses stock and ledger entries, and never deletes
  the original document.
- Voice context: ask “how much is pending on this bill?” or record a payment against it.

### `/stock` — Inventory

- Search by item name.
- Table and board views.
- KPI cards for stock value, item count, low stock and out-of-stock.
- Stock status filters.
- Open an item record.
- Add stock or adjust stock by voice.
- Low-stock thresholds per item.
- Supports one base unit per item plus optional pack size/label for spoken convenience.

### `/stock/[id]` — Item record

- Current quantity, unit, cost price, selling price, GST rate and low-stock threshold.
- Append-only movement history: opening, purchase, sale, adjustment and void reversal.
- Before/after quantity for each movement.
- Voice context: “add twenty kilos” applies to the item you are viewing.

### `/payments` — Payments

- Search by customer/reference.
- Filter by payment mode.
- KPI cards for collected value and counts.
- Payment rows link to the customer.
- “By mode” breakdown for the selected data.
- Payments are recorded by voice against a customer; FIFO allocation is done server-side.

### `/analytics` — Analytics

All numbers are computed on the server from the same records used by the CRM:

- sales and collections trends;
- previous-period sales and delta percentage;
- receivables aging buckets;
- top customers by sales and due;
- top items by quantity and revenue;
- GST taxable/CGST/SGST/IGST summary;
- payment-mode mix;
- current inventory value;
- low stock, out-of-stock and dead stock;
- operational snapshot and range switcher.

The UI never performs its own financial aggregation. It renders the server response.

### `/reports` — Reports

- CSV export for customers, stock items and bills.
- UTF-8 BOM so Excel opens Devanagari names correctly.
- CSV formula-injection escaping for user-controlled cells.
- Low-stock reorder list.
- Demo workspace controls: **Add demo data** and **Remove demo**.

### `/activity` — Activity

A unified, derived feed across:

- bills (`bills`);
- payments (`payments`);
- customers (`customers`);
- stock items (`stock`);
- notes (`notes`).

It supports type filters and a limit. It is derived from existing records rather than a separate
event store, so it cannot drift from the actual data.

### `/settings` — Workspace settings

- Business profile, phone, address and GST state.
- GST enabled/inclusive and GSTIN.
- UPI ID and UPI deferral.
- Invoice prefix.
- UI language: English, Hindi or Hinglish.
- Voice input language.
- Speech output preference: off, browser or Sarvam (see the TTS note in
  [§15](#15-environment-variables--every-variable-explained)).
- Account information and sign-out.
- Changes are permission-scoped to the authenticated user’s business.

### `/voice` — Voice console

The full-page voice surface includes:

- tap-to-start microphone;
- live transcript, raw transcript when refinement changed it;
- proposal cards with Yes/No and typed fallback;
- clarification cards;
- invoice draft table;
- answer cards for stock/sales/balance questions;
- recent customers for quick context;
- provider badges (Sarvam, deterministic/cloud LLM);
- recovery panel after repeated failures.

The floating voice dock on every other page is the compact version of the same turn machine.

---

## 5. Voice: how a turn actually works

### 5.1 Browser capture

```
Microphone
  → browser echo cancellation / noise suppression / gain control
  → Silero VAD (WASM, runs locally)
  → 16 kHz mono PCM16 frames
  → WebSocket binary frames to /ws/voice
```

The browser only sends audio after the user starts a turn. VAD detects the end of speech and sends
`utterance_end`. The server caps an utterance at roughly 60 seconds / 2 MB.

### 5.2 Server turn lifecycle

1. **Authenticate** the WebSocket using the session cookie.
2. **Check Origin** because WebSockets bypass normal CORS.
3. **Resolve page context** (customer, bill, item) against that user’s business.
4. **Buffer audio** for the turn.
5. **Transcribe** with Sarvam. The conversational path uses the streaming socket; the one-shot
   path posts the utterance as a WAV and waits for the transcript.
6. **Parse** with the deterministic Go NLU first.
7. **Refine** with the cloud LLM only if the parser is unknown/low-confidence and `LLM_REFINE=true`.
8. **Extract** with the LLM only if the raw/refined parse is still unknown or low-confidence.
9. **Resolve names** (customer/item) against the current business.
10. **Detect ambiguity** and ask a focused clarification.
11. **Latest command wins.** While a clarifying question is pending, a new confident command drops the stale question and runs instead of being swallowed by it; an explicit option tap (Skip / rate / total) always resolves through the remembered question. Nothing unexecuted is ever kept.
12. **Build a proposal** and store it in Redis for up to 10 minutes.
12. **Wait for confirmation.** No invoice, payment, stock movement or ledger entry exists yet.
13. **Commit on confirm** in a Mongo transaction, then return the committed record.
14. **Discard on deny/cancel**, or restore the pending proposal if the socket reconnects.

A text turn follows the same path with `{type:"text"}`. It is not a separate business-logic path.

### 5.3 Turn state machine

```
idle → listening → capturing → transcribing → parsing
     → proposing → committed
     → clarifying → parsing
     → recovering → proposing
```

Turn state lives in Redis under a turn/session key with a 10-minute TTL. The proposal survives a
short WebSocket reconnect; a new spoken turn does not accidentally resurrect an old proposal.

### 5.4 Context-aware voice

The client sends a small page context with every turn:

```json
{
  "page": "customer",
  "customer_id": "…",
  "invoice_id": "…",
  "item_id": "…"
}
```

The server only accepts context IDs that belong to the authenticated business. Examples:

- Customer page: “record five hundred rupees” → payment for that customer.
- Customer page: “add a note: prefers morning delivery” → note on that customer.
- Bill page: “how much is pending?” → that bill’s balance.
- Inventory item page: “add twenty kilos” → stock movement for that item.
- Any page: “open customers”, “show analytics”, “go to payments” → navigation intent.

Invalid or cross-tenant IDs are ignored/rejected, never trusted.

### 5.5 Confirmation and recovery

- A proposal is frozen: line items, quantities, rates, totals, tax and warnings.
- “Yes” / tapping Yes calls `confirm`; “no” discards. “Bus”, “theek hai” and “okay” also
  confirm: with a card on screen they commit it, with only an open bill draft they build
  the card first (committing still takes a second yes). “Cancel” abandons what is in
  flight; “void / delete bill” erases a saved bill instead.
- A double confirm cannot create two invoices: invoices and payments carry server-generated
  idempotency keys and the repository enforces them.
- Two consecutive failures open the typed input automatically.
- A reconnecting socket reloads the pending proposal on its first `start`.
- The mic is a toggle in the voice console and floating dock. Onboarding uses an explicit
  **Speak answer** button per card, plus a **Type answer** fallback; it never opens the mic
  automatically.
- Every confirmation card carries a `warnings` array (never null); the UI renders
  similar-name, no-phone, new-item and destructive warnings from it.

### 5.6 Clarifying questions

The server asks for exactly the missing piece instead of failing, and the answer stays
in context across turns:

- **Phone** (`customer_phone`) — “add customer Sham” asks for the number; spoken digits
  attach to Sham and go straight to the card. A wrong-length number is asked again with
  the name kept; Skip (tap or word) shows the card immediately.
- **Quantity / item** (`stock_qty`) — “create a stock of wheat” asks how much; “10 kilo”
  with no item asks which item. With an open bill draft the answered line joins the bill.
- **Price** (`line_price`) — a bill line with no price asks the rate (“…rate kya hai?”);
  a following rate-vs-total question (`amount_mode`) only appears if the answer has no cue.
- **Item-first bills** — “wheat ka bill banao Sham ke naam par bees kilo” resolves the
  customer after the bill word, the item before it, and the quantity from the anchor; a
  known customer embedded anywhere in the head is rescued from the catalogue, and a
  customer name that leaks into the item slot is stripped before matching.

### 5.7 Speech output

The shipped web client can use the browser’s `speechSynthesis` when the workspace setting is
`browser`. Default is silent mode: prompts and proposals render on screen, and confirmation is a
button. Speech output is treated as a convenience, never as the source of truth.

### 5.8 Human names vs product names

We do **not** run a generic “is this a person or a product?” classifier. That is deliberately too
unreliable for money records. The parser uses the command shape and anchors:

| Evidence | Interpretation |
|---|---|
| “add customer / ग्राहक जोड़ो …” | Following tokens are a customer name, stopped at a phone/address marker |
| “bill for Sham …” | Tokens before the first quantity/unit are the customer; tokens after are the first line |
| “10 kg wheat”, “2 bori chawal” | Quantity + known unit anchors a **product**; surrounding tokens form the item name |
| “Sham ne 500 jama kiye” | `Sham` is the customer; `500` is a payment amount |
| “Sham ka kitna baaki hai” | `Sham` is the customer; `baaki` marks a ledger question |
| Customer record page | The page context supplies the customer; “record 500” means that customer |
| Existing customer/item | Exact normalized name, alias, unique prefix, then bounded fuzzy match; ambiguity asks one question |

The LLM fallback receives a schema with separate `customer.name` and `stock.item` fields, but it is
only consulted when the deterministic parser is unknown/low-confidence. It cannot turn a number into
a bill amount unless that number appears in the transcript.

Known limitation: **“Sham 10 kg wheat” without a bill cue is a stock utterance**, because quantity +
unit is the product anchor. Say “bill for Sham, 10 kg wheat” or open Sham’s record first. We prefer a
clarifying question over silently charging the wrong customer.

### 5.9 Name consistency across accents

The microphone hears spellings; the shop owns canonical names. Every heard name is resolved through
the same deterministic chain, so गेहूँ / GEHU / GHEEUN always land on the one **Gehu** item, and
Sham / Shyam / श्याम resolve against the one customer list:

1. **Exact match** against the business's saved names.
2. **Alias and prefix match** (known transliterations, name prefixes).
3. **Phonetic match** — names are transliterated (Devanagari→Latin), digraphs folded (`sh`→`s`,
   `gh`→`g`, `ee`→`i`) and vowels dropped, so accents converge to one consonant skeleton. One match
   resolves; several become a “which one?” question.
4. **Warning before duplicates** — adding “Sham” when “Shyam” exists shows a similar-name warning
   on the confirmation card instead of silently creating a second customer.
5. **ASR bias** — your item and customer names are sent to Sarvam as keyterms on every streaming
   session, so the
   recognizer prefers the spellings you actually use.

Nothing here depends on luck: the same business vocabulary deterministically produces the same
record, whichever accent or script the transcript arrives in.

---

## 6. Provider modes and graceful degradation

### 6.1 Speech-to-text

Sarvam is the only speech provider. `SARVAM_API_KEY` enables it; there is no fallback chain.

- **Batch turn (shipped):** one WAV per utterance to `POST /speech-to-text` with
  `model=saaras:v4`. `language_code=unknown` lets Sarvam auto-detect Hindi/Hinglish/English per
  utterance. Measured at ~500 ms for a 4.5 s clip.
- **Streaming session (conversational path):** `saaras:v3-realtime` over the WebSocket with code-mix
  mode and VAD signals, so barge-in works. Keyterms (shop words plus this business's item and
  customer names) are pushed at session start, so `gehu` does not arrive as `gheeun`.
- `saarika:v2` is retired by Sarvam and is rejected with a deprecation error. `SARVAM_MODEL`
  overrides the model without a rebuild.

Without a key the API still boots: `/v1/meta` reports `modes.stt.name=sarvam` with
`available=false`, and a voice turn returns `SPEECH_UNAVAILABLE` telling the owner to type. Typed
turns, REST and the ledger are unaffected.

### 6.2 LLM cleanup and extraction

The LLM is **not** the ASR engine. It has two narrow jobs:

- **Refine** the transcript: fix obvious ASR spelling and normalise Hinglish while preserving every
  number, name, unit and negation. It runs only when the deterministic parser is unknown or
  low-confidence, not on every turn.
- **Extract** a structured command when the deterministic parser is still unknown or below
  confidence after the optional cleanup.

The LLM never invents money. `numbersSafe` rejects a cleaned transcript that changes digit runs or
long spoken digit strings, and extraction discards money fields that are not present in the spoken
text. If the LLM is absent or fails, deterministic parsing continues.

**Cost guardrail:** a normal valid command performs **zero** Groq requests. A low-confidence turn
gets at most one cleanup request and, if still unresolved, at most one extraction request. The turn
log includes `llm_calls`. The web voice surface also pauses VAD while a turn is processing so ambient
noise cannot become a stream of paid turns.

Provider modes:

| `LLM_PROVIDER` | Behaviour |
|---|---|
| `auto` | Cloud OpenAI-compatible endpoint when a key is set; otherwise deterministic |
| `cloud` | Cloud endpoint when a key is set; otherwise deterministic |
| `off` | Deterministic only |
| `local` | Accepted by the resolver as a reserved mode; the shipped client resolves this to deterministic. Use `cloud` + `LLM_BASE_URL` to point at the optional llama.cpp profile. |

To use the optional local llama.cpp profile, see [§13.4](#134-optional-local-llm-server). The
OpenAI-compatible client points at `LLM_BASE_URL`; `LOCAL_LLM_URL` is reserved for a future native
local path.

### 6.3 Text-to-speech

- `TTS_PROVIDER=off` or no Sarvam key → silent mode.
- `TTS_PROVIDER=browser` → browser speech synthesis is advertised.
- `TTS_PROVIDER=sarvam` → Sarvam is advertised when a key exists.
- The workspace setting `tts_provider` controls whether the current voice page speaks with the
  browser.
- The current web client does not stream server-rendered Sarvam audio. Treat Sarvam TTS as a
  configuration/provider placeholder, not a shipped audio path.

### 6.4 Mode summary

| Capability | No `SARVAM_API_KEY` | With keys |
|---|---|---|
| Speech → text | Disabled (`SPEECH_UNAVAILABLE`) | Sarvam, Hindi/Hinglish/English |
| Transcript cleanup | Deterministic only | Groq/Qwen cleanup when configured |
| Structured fallback | Deterministic only | Groq/Qwen JSON extraction |
| Spoken prompts | Silent by default | Browser speech when enabled; Sarvam TTS is the target path |
| Internet needed | No (typed/REST) | Yes for speech |
| Data model/flows | Identical | Identical |

---

## 7. Data correctness

### 7.1 Money and tax

- Stored as `int64` paise.
- API money fields are integer paise; the client formats Indian grouping and ₹.
- GST slabs are basis points: 0, 500, 1200, 1800, 2800 (0/5/12/18/28%).
- No cess, no HSN code and no discount field. A negotiated price is a total, not a discount.
- `gst_inclusive` is a business setting. Rate-mode lines follow it; total-mode lines are always
  treated as inclusive because the customer agreed to a final amount.
- Rounding happens once in the server calculation.

### 7.2 Invoices

Invoice commit is one MongoDB transaction covering:

- financial-year counter increment;
- invoice insert;
- stock movement inserts;
- item quantity updates;
- ledger debit;
- customer balance.

If any step fails, the transaction rolls back. Numbering is `{PREFIX}/{FY}/{0001}` and comes from the
transactional counter, not the client.

Invoices are immutable after issue. A correction is a void with reversing entries; the original
invoice remains for audit.

### 7.3 Payments, advances and ledger

- A payment is recorded against a customer.
- The server allocates it FIFO across open bills, oldest first.
- The unallocated remainder becomes an advance (negative customer balance).
- Applying an advance to a new bill writes an `advance_applied` entry, not a second credit.
- The ledger is append-only: `debit`, `credit`, `opening`, `invoice`, `payment`, `advance`,
  `advance_applied`, `void_reversal`, `adjustment`.
- `running_balance_paise` is a rendering convenience; the authoritative balance is the sum of
  debits minus credits.

### 7.4 Stock

- Every item has one base unit (`kg`, `litre`, `piece`, `metre`).
- Packs are a conversion (`1 bori = pack_size kg`), not a second unit.
- `qty_on_hand` is materialized for fast reads and reconciled against movements.
- Movements are append-only: `opening`, `purchase`, `sale`, `adjustment`, `void_reversal`.
- Sales are only created by an invoice transaction. There is no REST “sale stock” endpoint.
- Stock cannot go negative in the normal path.

### 7.5 Idempotency

Voice invoice and payment commits use server-generated idempotency keys stored with the domain
record, plus unique indexes. A repeated confirm returns the original result instead of creating a
second financial record. Customer and note creation are simpler scoped writes and rely on their own
uniqueness/validation rules.

### 7.6 Multi-tenancy

Every business-owned collection carries `business_id`. Repository queries are scoped by the business
derived from the session. Cross-tenant IDOR tests cover customers, bills, QR images, items, ledger,
notes, note deletion, void, search and CSV export.

---

## 8. Authentication and security

### 8.1 Accounts

- Email + password; email is lowercased and unique.
- Password minimum 8 characters, maximum 128 bytes.
- Argon2id with 64 MiB memory, 3 iterations, parallelism 2.
- Unknown emails still run a dummy Argon2 verification to reduce timing enumeration.
- Signup records DPDP consent version and timestamp.
- One business per account.
- No email verification, password reset or MFA in this MVP (see roadmap).

### 8.2 Sessions

- JWT HS256, 7-day fixed expiry.
- Cookie is `__Host-vocalflow_session` when Secure is enabled; development uses
  `vocalflow_session`.
- Flags: `HttpOnly`, `Secure` in production, `SameSite=Lax`, `Path=/`, no `Domain`.
- Logout revokes the current JWT ID in MongoDB `revoked_tokens` with a TTL index. Revocation survives
  a Redis restart; Redis is not the source of truth.
- JWT parsing enforces HS256, issuer, issued-at, expiry, not-before and a 30-second leeway. Tokens
  without a `jti` are rejected.
- Production refuses to start with the public development secret, a signing secret shorter than 32
  bytes, or `COOKIE_SECURE=false`.

### 8.3 Browser boundaries

- Unsafe methods reject a disallowed `Origin` and `Sec-Fetch-Site: cross-site`.
- CORS is an exact allowlist; credentials only for allowed origins; `Vary: Origin` is always sent.
- JSON endpoints require `application/json`, reject unknown fields and cap bodies at 1 MiB.
- API responses set `Cache-Control: no-store` for `/v1/*` and the voice WebSocket.
- API headers include no-sniff, frame denial, no-referrer, Permissions-Policy, `default-src 'none'`
  CSP and HSTS when Secure.
- Web headers include a CSP that restricts default/img/font/worker origins to self, allows the
  baked API/WS origins, permits Next.js inline bootstrap and `wasm-unsafe-eval` for VAD/ONNX, and
  sets frame denial, HSTS, no-sniff, referrer policy and a microphone-only Permissions-Policy.
- WebSocket handshakes require the session cookie and an allowed Origin.

### 8.4 Rate limits

| Action | Limit |
|---|---|
| Login per IP + account | 5 attempts / 15 minutes |
| Login per IP | 30 attempts / 15 minutes |
| Signup per IP | 30 / hour |
| Voice turn audio | ~60 seconds / 2 MB per utterance |

Auth rate-limiter failures fail closed with 503 rather than silently disabling protection.
`TRUST_PROXY_HEADERS` defaults to `false`; only enable it behind a proxy that overwrites
`X-Forwarded-For`.

### 8.5 Exports and rendering

- CSV cells are sanitized against spreadsheet formula injection.
- React escapes user-controlled names and note bodies; CSP is a second layer.
- PDF/QR are rendered from the invoice JSON; there is no server-side PDF job.
- UPI is QR display only. There is no payment gateway integration.

Adversarial details and the full auth test matrix are in
[`docs/10-AUTH-HARDENING.md`](docs/10-AUTH-HARDENING.md).

---

## 9. Data model

MongoDB 7 runs as a single-node replica set `rs0` because transactions require it.

| Collection | Purpose |
|---|---|
| `users` | Owner account, email, Argon2 hash, role, business link, consent |
| `businesses` | Shop profile, GST, UPI, language, invoice prefix, Cash Customer link |
| `customers` | Customer identity, phone, address, derived/stored balance, walk-in flag |
| `items` | Item master, base unit, pack size, prices, GST rate, quantity cache |
| `stock_movements` | Append-only stock history with before/after quantities |
| `invoices` | Immutable bill with customer snapshot, lines, tax, totals, status |
| `payments` | Payment, mode, reference, invoice allocations, unallocated advance |
| `ledger_entries` | Append-only customer ledger with running balance |
| `counters` | Financial-year invoice sequence, updated inside the invoice transaction |
| `notes` | Plain-text customer notes, typed or voice |
| `revoked_tokens` | JWT ID denylist with Mongo TTL |
| `voice_sessions` | Reserved session-metadata schema; no audio is ever stored |
| `audit_log` | Reserved mutation-audit schema; current flows use structured request/turn logs |
| `idempotency_keys` | Reserved generic idempotency schema; financial idempotency lives on invoice/payment records |
| `schema_migrations` | Applied migration versions |

Key invariants:

- money is paise;
- every business-owned document carries `business_id`;
- the ledger is append-only;
- stock is derived with a materialized cache;
- invoices are immutable;
- customer phone is unique per business when present;
- exactly one hidden walk-in customer per business;
- invoice numbering is transactional and gap-free per financial year.

The detailed collection schemas and indexes are in
[`docs/04-DATA-MODEL.md`](docs/04-DATA-MODEL.md).

---

## 10. HTTP API

Base URL: `NEXT_PUBLIC_API_URL`, default `http://localhost:8080`.

All protected routes require the session cookie. JSON errors have the shape:

```json
{
  "error": {
    "code": "VALIDATION_FAILED",
    "message": "Enter a valid phone number.",
    "details": { "field": "phone" }
  }
}
```

### 10.1 Public and auth

| Method | Path | Notes |
|---|---|---|
| `GET` | `/healthz` | Liveness; plain `ok` |
| `GET` | `/readyz` | Mongo/Redis/provider readiness and version |
| `GET` | `/v1/meta` | Version, environment, provider modes, silent/demo flags |
| `POST` | `/v1/auth/signup` | Creates user + session; consent required |
| `POST` | `/v1/auth/login` | Creates session; generic invalid-credential error |
| `POST` | `/v1/auth/logout` | Revokes current JWT and clears cookies |

### 10.2 Account and onboarding

| Method | Path | Notes |
|---|---|---|
| `GET` | `/v1/me` | User, business, onboarding step |
| `PATCH` | `/v1/me/business` | Creates on first call, updates afterwards; allowlisted fields |
| `POST` | `/v1/onboarding/interpret` | Turns one transcript into one proposed answer (LLM for name/industry/language, deterministic for UPI); never writes |
| `POST` | `/v1/onboarding/skip` | Applies the server-owned default for one step and returns the updated account |

### 10.3 Customers, notes and ledger

| Method | Path | Notes |
|---|---|---|
| `GET` | `/v1/customers` | List with derived stats; the UI searches locally |
| `POST` | `/v1/customers` | Name/phone/address/opening balance |
| `GET` | `/v1/customers/{id}` | Customer detail |
| `GET` | `/v1/customers/{id}/ledger` | Append-only statement with running balance |
| `DELETE` | `/v1/customers/{id}` | Delete with no history; `409 CUSTOMER_HAS_HISTORY` otherwise |
| `GET` | `/v1/customers/{id}/notes` | Notes |
| `POST` | `/v1/customers/{id}/notes` | Create a plain-text note |
| `DELETE` | `/v1/customers/{id}/notes/{noteId}` | Delete a note; second delete is 404 |

### 10.4 Inventory, bills and payments

| Method | Path | Notes |
|---|---|---|
| `GET` | `/v1/items` | Latest 500 items; the UI searches/filters locally |
| `GET` | `/v1/items/{id}` | Item detail and movement history |
| `DELETE` | `/v1/items/{id}` | Delete an untouched item; `409 ITEM_HAS_HISTORY` with bills/sales |
| `GET` | `/v1/invoices` | Latest 50 bills; the UI filters/search locally |
| `GET` | `/v1/invoices/{id}` | Bill detail |
| `GET` | `/v1/invoices/{id}/qr.png` | UPI QR PNG |
| `POST` | `/v1/invoices/{id}/void` | Void with reason; reversing transaction |
| `GET` | `/v1/payments` | Payment list |
| `POST` | `/v1/payments/{id}/void` | Void a receipt; dues and bill balances restored |

Bills and payments are created through the voice WebSocket turn machine. There is intentionally no
second public REST invoice/payment creation path.

### 10.5 Analytics, search, queries and exports

| Method | Path | Notes |
|---|---|---|
| `GET` | `/v1/analytics?range=7d\|30d\|90d\|12m` | Server-computed dashboard data |
| `GET` | `/v1/activity?type=&limit=` | Derived activity feed |
| `GET` | `/v1/search?q=` | Customers, items, invoices; minimum 2 characters |
| `GET` | `/v1/queries/sales?period=today\|yesterday\|week\|month\|year` | Sales summary |
| `GET` | `/v1/queries/stock?item=` | Stock lookup by item |
| `GET` | `/v1/queries/low-stock` | Low-stock list |
| `GET` | `/v1/export/customers.csv` | UTF-8 BOM CSV |
| `GET` | `/v1/export/items.csv` | UTF-8 BOM CSV |
| `GET` | `/v1/export/invoices.csv` | UTF-8 BOM CSV |
| `POST` | `/v1/demo/seed` | Twelve-month demo data |
| `DELETE` | `/v1/demo` | Remove demo data; blocked if real bills exist |

### 10.6 Conventions

- IDs are 24-character Mongo ObjectId hex strings.
- Timestamps are RFC 3339 UTC.
- Money is integer paise.
- Quantities are decimal strings where precision matters.
- `X-Request-Id` is echoed on responses; the API also logs it.
- Mutating JSON routes reject unknown fields and non-`application/json` content.
- `AUTH_REQUIRED` is 401; `FORBIDDEN`/cross-tenant is 403 or 404; validation is 422; rate limiting is
  429 with `Retry-After`; provider timeout is 504; unexpected failure is 500 without a stack trace.

---

## 11. Voice WebSocket protocol

Endpoint: `GET /ws/voice` upgraded to WebSocket.

> The authenticated socket is always served by the conversational gateway:
> partial and final transcripts, streamed reply audio tagged with `turn_seq`,
> `flush_audio` on barge-in, and a typed `text` escape hatch. The legacy NLU
> path and the `SARVAM_STREAMING` flag are removed. See
> `docs/12-CUTOVER-RUNBOOK.md` for the frame contract and cutover notes. Some
> sections below still describe the older typed message set; the gateway accepts
> `text`, `start`, `stop`, `ping` and `barge_in`.

Auth and origin are checked before the upgrade. There is no token in the query string.

### 11.1 Client → server

Binary messages are PCM16, 16 kHz, mono audio chunks.

JSON text messages:

```json
{ "type": "start", "session_id": "…", "turn_id": "…", "language": "en",
  "mode": "command", "context": { "page": "customer", "customer_id": "…" } }
```

```json
{ "type": "utterance_end" }
```

```json
{ "type": "text", "text": "add customer Sham 9876543210", "language": "en" }
```

```json
{ "type": "confirm", "proposal_id": "…" }
```

Other control messages: `deny`, `cancel`, `finalize`, `ping` with `t`, and `option` with
`option_id` for tapping a clarification choice (`skip`, `rate`, `total`). Option taps resolve the
pending question even if a stray turn consumed it first.

Append `?#debug` — i.e. open `/voice#debug` — for a debug panel showing every pipeline step per
turn: audio bytes/duration sent up, transcript in/out, STT provider and model, deterministic parse
input/intent/confidence, Groq calls with models and timings, page context, and which clarification
(if any) was active. The server emits a `debug` event per turn when the client sets
`"debug": true` on its messages.

`mode` is `command` by default. `dictation` is used during voice onboarding before a business exists:
audio is transcribed and returned, but no command is executed. Segments are joined after a short
gap and delivered as one final transcript so a name or UPI ID split by a pause is not truncated.

Context fields: `page`, `customer_id`, `invoice_id`, `item_id`. IDs are validated against the
authenticated business.

### 11.2 Server → client

| Event | Meaning |
|---|---|
| `ready` | Session accepted; provider modes, languages and business name |
| `listening` | Turn started / next input expected |
| `transcript` | Text, raw text, refinement flag, confidence, language, timing |
| `proposal` | Frozen record awaiting Yes/No |
| `draft` | Invoice draft after lines are added |
| `answer` | Read-only answer to a sales/stock/ledger question |
| `clarify` | One focused question with options |
| `debug` | Per-turn pipeline snapshot (only when the client asked with `"debug": true`) |
| `committed` | Transaction committed; entity ID/number |
| `error` | User-safe error with retryable/escalate flags |
| `pong` | Reply to ping |

Limits: ~2 MB / 60 seconds of audio per utterance, 10-minute turn state in Redis. Financial and
inventory writes require `confirm`; a plain-text note is saved immediately.

---

## 12. Repository layout

```text
.
├── api/                 Go 1.27.4 API, voice turn machine, domain logic, providers
│   ├── cmd/server/      Production API binary
│   ├── cmd/eval/        Accuracy eval harness
│   ├── cmd/loadtest/    Voice turn load generator
│   └── internal/        auth, billing, config, httpapi, migrate, models, nlu, repo, stt, store
├── web/                 Next.js 16.4 app (App Router, React 19, TypeScript, Tailwind)
│   ├── app/             Routes and pages
│   ├── components/      CRM shell, voice dock, UI primitives
│   ├── lib/             API client, voice client, i18n, context
│   └── public/          VAD/ONNX assets
├── tests/e2e/           Playwright product suite and audit scripts
├── eval/                NLU corpus and eval data
├── models/              Optional local LLM model (not committed)
├── deploy/              Caddy, deployment notes, backup notes
├── scripts/             Model fetch and backup scripts
├── docs/                PRD, architecture, data model, API, ADRs, audits
├── docker-compose.yml   Production-shaped local/VPS stack
├── Makefile             Common commands
└── .env.example         Every supported setting, all optional
```

Production containers run compiled artifacts:

- API: Debian slim, non-root `app` user, compiled Go binary — no CGO and no local model.
- Web: Node 22 Alpine, non-root `web` user, Next.js standalone output, no `next dev`.
- Mongo and Redis publish no host ports.
- The optional llama.cpp profile is not started by default.

---

## 13. Quickstart

### 13.1 Prerequisites

- Docker Desktop or Docker Engine with Compose v2.
- ~2 GB free disk for the images.
- Chrome for the microphone path. Safari/Firefox may work for typed flows but are not the target.
- For local microphone: use `http://localhost:3000` (localhost is a secure context) or HTTPS. A bare
  LAN IP will not get microphone permission.

### 13.2 Local mode

```bash
git clone <repo>
cd vocalflow-crm
docker compose up --build
```

Open **http://localhost:3000**.

The API now starts only when the conversational voice stack is configured. At
minimum, provide:

- `SARVAM_API_KEY` — realtime STT and streaming TTS;
- `GROQ_API_KEY` (or `LLM_API_KEY`) — the tool-calling brain;
- `LLM_MODEL=openai/gpt-oss-120b` — the Groq model; there is no separate
  `GROQ_MODEL` variable;
- `SARVAM_TTS_SPEAKER_HI` / `SARVAM_TTS_SPEAKER_EN` — optional, defaulting to
  `sanchita_hi_assistant` / `simran_en_customer`.

A missing speech or LLM key fails startup with a clear error instead of serving a
degraded, half-working voice path. Mongo and Redis are still initialized
automatically.

### 13.3 With remote providers

```bash
cp .env.example .env
chmod 600 .env
# edit .env
docker compose up -d --build
```

Recommended minimum:

```dotenv
SARVAM_API_KEY=...
GROQ_API_KEY=...
LLM_MODEL=openai/gpt-oss-120b
SARVAM_TTS_SPEAKER_HI=sanchita_hi_assistant
SARVAM_TTS_SPEAKER_EN=simran_en_customer
```

`DECISION_API_KEY` enables the confirmation gate; `EMBEDDING_API_KEY` enables semantic memory.
A rejected Sarvam key fails the relevant call and surfaces an error; it does not silently fall back
to a different speech provider.

### 13.4 Optional local LLM server

```bash
./scripts/fetch-llm-model.sh
docker compose --profile local-llm up -d
```

The profile serves Qwen3-0.6B GGUF through llama.cpp at `http://localhost:8090` (container
`http://llm:8080/v1`). It is experimental and competes with the API for CPU.

The current API client is OpenAI-compatible and uses `LLM_BASE_URL`. To point it at the local server,
set:

```dotenv
LLM_BASE_URL=http://llm:8080/v1
LLM_PROVIDER=cloud
LLM_API_KEY=local
```

`LLM_MODEL` may need to match the model name your local server expects. The local profile is not
required for the normal demo: deterministic parsing works without any LLM.

### 13.5 Ports

Default host ports:

- web: `3000` (all interfaces; put a proxy in front in production);
- API: `8080`, bound to `127.0.0.1` only;
- Mongo: no host port;
- Redis: no host port.

If 8080 is occupied:

```bash
API_PORT=8081 NEXT_PUBLIC_API_URL=http://localhost:8081 docker compose up --build
```

`NEXT_PUBLIC_API_URL` is **baked into the web build**, so changing the API port/origin requires
rebuilding `web`, not just restarting it.

### 13.6 Voice lock (speaker verification, optional)

Settings → Voice → **Enable voice recognition (speaker verification)** records
10 seconds of the owner's voice (any language, no fixed sentence) and enrolls it
with the local speaker-verification microservice (`POST /enroll`, keyed by the
authenticated user ID). From then on, every spoken command is verified against
that voiceprint before the assistant acts; a mismatch is refused with
“User not verified.” Typed commands and on-screen buttons are not gated.

Long utterances (2s+ of speech) are always verified. A short reply such as
“haan” is allowed only within 5 minutes of a successful verification
(`VOICE_AUTH_TRUST_SECONDS`); any mismatch, missing voiceprint or unreachable
service clears that window and blocks **closed**. Turning the lock off deletes
the voiceprint (`DELETE /users/{user_id}`).

The service is a separate local deployment (not in this Compose file) publishing
port 8000 on the host. Configure the API with `VOICE_AUTH_URL` and the shared
`VOICE_AUTH_API_KEY`; in Compose use `VOICE_AUTH_URL=http://host.docker.internal:8000`
(the `api` service already maps that host name). With no API key the feature is
off and Settings hides the toggle behind “not configured”. The browser never
sees the key, and the API stores no audio — only the on/off flag and enrollment
time on the user record.

---

## 14. First-run walkthrough

1. Open `http://localhost:3000`.
2. Sign up with name, email, password and consent.
3. Tap the microphone and complete the four voice steps:
   - language: English, Hindi or Hinglish;
   - business name;
   - industry;
   - UPI ID, or say “skip” to defer it.
4. The server creates the business and its hidden Cash Customer.
5. Open **Reports → Add demo data** to load the 12-month demo workspace, or start with a blank shop.
6. Try these first commands in the voice console:
   - “Add customer Rakesh Sharma, nine eight seven six five four three two one zero.”
   - “Five hundred kilo gehu, forty rupees kilo.”
   - “Rakesh ka bill banao.”
   - “Add ten kilo chawal.”
   - “Bas” / “Bill pakka karo.”
   - “Rakesh ne five hundred jama kiye.”
   - “Rakesh ka kitna baaki hai?”
   - “Aaj ki sale kitni hui?”
   - “Kya khatam ho raha hai?”

Voice requires `SARVAM_API_KEY`. Without it, use the typed input — every flow works by typing.

Demo data:

- 12 items, 7 customers, 63 bills, 52 payments, 12 months of history;
- created through normal invoice/payment transaction paths;
- tagged `is_demo`;
- “Remove demo” removes only demo-tagged records; it is blocked if real bills exist.

---

## 15. Environment variables — every variable explained

### 15.1 How configuration works

There are four layers:

1. **`.env` for API runtime** — passed into the API container with Compose `env_file`.
   This is authoritative for provider keys and API settings. A stale key exported in the shell no
   longer overrides the key in `.env`.
2. **Shell + `.env` for Compose interpolation** — `API_PORT`, `WEB_PORT` and the
   `NEXT_PUBLIC_API_URL` build argument still use normal Compose precedence (shell wins).
3. **Compose defaults** — e.g. `API_PORT=8080` when `.env` has no value.
4. **API defaults** — used when the variable is missing or empty.

Important rules:

- The API treats an empty value as unset and applies its fallback.
- Boolean values are parsed with Go's `strconv.ParseBool` (`true/false`, `1/0`, `t/f`, etc.).
- `APP_ENV` is production only when the value is exactly `production`.
- `NEXT_PUBLIC_API_URL` is a **build argument** for the web image. It is not read by the browser at
  runtime. Change it and rebuild.
- `ALLOWED_ORIGINS` is a comma-separated exact-match allowlist, not a glob.
- `GROQ_API_KEY` takes priority over `LLM_API_KEY` if both are set.
- The API container reads `.env` directly. After editing a provider key or auth secret, recreate the
  API container: `docker compose up -d --force-recreate api`. `docker compose restart api` does not
  reload environment values.
- `NEXT_PUBLIC_API_URL` is still a Compose build argument. Rebuild `web` after changing it.
- Never commit `.env`. Never put real keys in `.env.example`.

### 15.2 Host / Compose variables

| Variable | Default | Used by | What it does |
|---|---|---|---|
| `API_PORT` | `8080` | Compose | Host port mapped to API port 8080. Bound to `127.0.0.1`, not the LAN. Must match `NEXT_PUBLIC_API_URL`. |
| `WEB_PORT` | `3000` | Compose | Host port for the Next.js app. Usually placed behind a TLS proxy. |
| `APP_VERSION` | `1.0.0-rc2` | API/Compose | Version reported by `/v1/meta`, `/readyz` and logs. |
| `NEXT_PUBLIC_API_URL` | `http://localhost:8080` | Web build | Full browser-visible API origin. Baked into the Next.js build and CSP `connect-src`. Rebuild after changing. |

### 15.3 Core API and auth

| Variable | Default | Used by | What it does |
|---|---|---|---|
| `APP_ENV` | `development` | API | `production` enables hard startup checks: JWT secret length/non-default and `COOKIE_SECURE=true`. Any other value is development. |
| `JWT_SECRET` | public dev constant | API | HS256 signing key. Production requires at least 32 bytes and rejects the public dev value. Generate with `openssl rand -hex 32`. Changing it invalidates all existing sessions. |
| `COOKIE_SECURE` | `true` in production, `false` otherwise | API | Adds `Secure` and enables the `__Host-` cookie prefix. Production refuses `false`; localhost Chrome accepts Secure cookies over HTTP. If a browser refuses it in development, use a development `APP_ENV`. |
| `TRUST_PROXY_HEADERS` | `false` | API | When true, rate limiting uses the first valid `X-Forwarded-For` or `X-Real-IP`. Only enable behind a trusted proxy that overwrites these headers. When false, `RemoteAddr` is used, so all clients behind a proxy share one limit key. |
| `ALLOWED_ORIGINS` | `http://localhost:3000,http://127.0.0.1:3000` | API | Exact comma-separated CORS/CSRF allowlist. Add the real HTTPS web origin in production. No wildcards. |
| `ADDR` | `:8080` | API | Listen address inside the container. Set by the API Dockerfile; normally do not change. The healthcheck subcommand uses it. |

### 15.4 Speech, precision gate and memory

| Variable | Default | Used by | What it does |
|---|---|---|---|
| `SARVAM_API_KEY` | empty | API | The only speech key: batch transcription (`saaras:v4`) and TTS. Empty disables voice input with `SPEECH_UNAVAILABLE`. |
| `SARVAM_MODEL` | `saaras:v4` | API | Sarvam STT model. `saarika:v2` is retired by Sarvam. |
| `DECISION_API_KEY` | empty | API | Gemini Decisions gate only: confirmations, destructive consent, entity disambiguation. Never read by chat, embeddings or speech. |
| `DECISION_API_URL` | Gemini endpoint | API | Override only if the endpoint moves. |
| `DECISION_MODEL` | `gemini-decision-1` | API | Decisions model name. |
| `EMBEDDING_API_KEY` | empty | API | Tier 2 memory embeddings. No fallback key; empty leaves semantic memory off. |
| `EMBEDDING_MODEL` | `gemini-embedding-001` | API | Embedding model. |
| `VOICE_AUTH_URL` | `http://localhost:8000` | API | Speaker-verification service base URL. In Compose use `http://host.docker.internal:8000`. |
| `VOICE_AUTH_API_KEY` | empty | API | Shared secret (`X-API-Key`) with the verification service. Empty disables the voice lock entirely. |
| `VOICE_AUTH_THRESHOLD` | empty (service default 0.51) | API | Optional cosine-similarity cutoff, sent only when set. Invalid values are ignored with a boot warning. |
| `VOICE_AUTH_TIMEOUT_MS` | `6000` | API | Timeout for enrollment/verification calls. |
| `VOICE_AUTH_TRUST_SECONDS` | `300` | API | How long short utterances may ride on a recent successful verification. |

### 15.5 Text-to-speech

| Variable | Default | Used by | What it does |
|---|---|---|---|
| `TTS_PROVIDER` | `auto` | API metadata | `auto` chooses Sarvam if a key exists, otherwise silent; `off` = silent; `browser` = advertise browser speech; `sarvam` = advertise Sarvam with a key. The workspace `tts_provider` setting controls the actual browser speech in the shipped UI. Server-streamed Sarvam audio is not implemented in the current web client. |

### 15.6 LLM cleanup and extraction

| Variable | Default | Used by | What it does |
|---|---|---|---|
| `GROQ_API_KEY` | empty | API | Preferred key name for the OpenAI-compatible LLM. Takes priority over `LLM_API_KEY`. |
| `LLM_API_KEY` | empty | API | Generic fallback key name. Either key enables cleanup/extraction. |
| `LLM_PROVIDER` | `auto` | API | `auto`/`cloud` use the OpenAI-compatible endpoint when a key is set; `off` is deterministic-only; `local` is accepted by the resolver but the shipped client is configured through `LLM_BASE_URL`. |
| `LLM_BASE_URL` | `https://api.groq.com/openai/v1` | API | OpenAI-compatible base URL. The client appends `/chat/completions`. Point this at the local llama.cpp profile if desired. No trailing slash is required. |
| `LLM_MODEL` | `qwen/qwen3.8-27b` | API | Model used for structured extraction. Must be a model your account exposes; unavailable models fail gracefully to deterministic parsing. |
| `LLM_REFINE` | `true` | API | Enables fallback transcript cleanup when the deterministic parser is unknown/low-confidence. It does **not** clean every turn. Set false to disable cleanup entirely; structured extraction still works as a last resort. |
| `LLM_REFINE_MODEL` | `qwen/qwen3.8-27b` | API | Model used for transcript cleanup. Can be the same or a cheaper/faster model. |
| `LOCAL_LLM_URL` | `http://llm:8080/v1` | Compose/API | Reserved URL for a native local-model path; the current OpenAI-compatible client uses `LLM_BASE_URL`. The Compose `local-llm` profile listens at this container URL. |

### 15.7 MongoDB and Redis

| Variable | Default | Used by | What it does |
|---|---|---|---|
| `MONGO_URI` | `mongodb://mongo:27017/vocalflow?replicaSet=rs0` | API | MongoDB connection string. Must point at a replica set for transactions. The bundled Compose stack initializes `rs0`. |
| `MONGO_DB` | `vocalflow` | API | Database name selected after connecting. |
| `REDIS_URL` | `redis://redis:6379` | API | Redis URL for turn state, rate limiting, idempotency fast paths and caches. The bundled Redis is unauthenticated, non-persistent, and capped at 96 MB. |

### 15.8 Operational/test variables

These are not required by the app at runtime, but are used by scripts/tests:

| Variable | Default | Used by | What it does |
|---|---|---|---|
| `BACKUP_DIR` | `./backups` | `scripts/backup.sh` | Directory for nightly Mongo dumps; 7-day retention. |
| `API_BASE` | `http://localhost:8080` | `make e2e`, load test | API base URL for browser/load tests. |
| `WEB_BASE` | `http://localhost:3000` | `make e2e` | Web base URL for Playwright. |
| `E2E_AUDIO` | unset | `make e2e` | When `1`, includes the real microphone/audio check if `/tmp/cmd_loop.wav` exists. |
| `NODE_ENV` | `production` in image | Web container | Set by the web Dockerfile; do not switch to development in production. |
| `PORT` / `HOSTNAME` | `3000` / `0.0.0.0` | Web container | Internal Next.js listen settings; Compose maps `WEB_PORT` to 3000. |

### 15.9 Common environment recipes

**Local demo, no keys:**

```dotenv
APP_ENV=development
# leave provider keys empty
```

**Local with Sarvam + Groq:**

```dotenv
APP_ENV=development
COOKIE_SECURE=false
SARVAM_API_KEY=...
LLM_API_KEY=...
DECISION_API_KEY=...
EMBEDDING_API_KEY=...
ALLOWED_ORIGINS=http://localhost:3000
NEXT_PUBLIC_API_URL=http://localhost:8080
```

**Production behind HTTPS:**

```dotenv
APP_ENV=production
JWT_SECRET=<openssl rand -hex 32>
COOKIE_SECURE=true
TRUST_PROXY_HEADERS=true
ALLOWED_ORIGINS=https://app.example.com
NEXT_PUBLIC_API_URL=https://api.example.com
SARVAM_API_KEY=...
LLM_API_KEY=...
DECISION_API_KEY=...
EMBEDDING_API_KEY=...
```

Production must also have a valid TLS proxy in front of both web and API. HSTS at the app is not a
substitute for terminating TLS correctly.

---

## 16. Production deployment

The reference target is a 4 vCPU / 8 GB VPS. The full checklist is in
[`deploy/README.md`](deploy/README.md).

### 16.1 Required shape

- HTTPS for both the web app and the API.
- Two hostnames are simpler than path-prefix routing because the API sets a cookie and CORS needs an
  exact origin. Example:
  - `https://app.example.com` → `127.0.0.1:3000`
  - `https://api.example.com` → `127.0.0.1:8080`
- Mongo and Redis stay on the private Compose network, with no published ports.
- The API port is bound to `127.0.0.1` by Compose; the proxy is the only public entry point.
- `TRUST_PROXY_HEADERS=true` only if Caddy/nginx overwrites `X-Forwarded-For`.
- Set `COOKIE_SECURE=true`; production refuses to start otherwise.
- Set a 32+ byte `JWT_SECRET`; production refuses the dev default/short secrets.
- Set `ALLOWED_ORIGINS` to the exact public web origin.
- Set `NEXT_PUBLIC_API_URL` to the public API origin **before building** the web image.

### 16.2 Deploy

```bash
git clone <repo>
cd vocalflow-crm
cp .env.example .env
chmod 600 .env
# edit .env: APP_ENV, JWT_SECRET, COOKIE_SECURE, ALLOWED_ORIGINS,
#            NEXT_PUBLIC_API_URL, keys, TRUST_PROXY_HEADERS
docker compose up -d --build
```

Caddy example:

```caddyfile
app.example.com {
    encode zstd gzip
    reverse_proxy 127.0.0.1:3000
}

api.example.com {
    encode zstd gzip
    reverse_proxy 127.0.0.1:8080
}
```

After deploy:

```bash
curl -fsS https://api.example.com/healthz
curl -fsS https://api.example.com/readyz
curl -fsS https://api.example.com/v1/meta
```

`readyz` reports Mongo, Redis and the active provider modes. `meta` reports silent/demo/refine flags
and the provider model.

### 16.3 Backups

```bash
BACKUP_DIR=/var/backups/vocalflow ./scripts/backup.sh
```

The script uses `mongodump --archive --gzip`, keeps 7 days and prints the restore command. Put it in
cron. Back up before upgrades. Demo data and real data share collections, so restore is whole-database
restore, not per-tenant.

### 16.4 Resource limits

Compose defaults:

| Service | CPU | Memory |
|---|---|---|
| `api` | 2.5 | 3 GB |
| `web` | 0.5 | 512 MB |
| `mongo` | 1.0 | 1 GB |
| `redis` | 0.25 | 128 MB (96 MB maxmemory) |
| `llm` (optional) | not limited by profile | ~400 MB model + runtime |

The local `llm` profile competes with the API for CPU. Keep it off on a 4 vCPU pilot unless the cloud
LLM is unavailable.

### 16.5 Security checklist

- [ ] `.env` mode 600 and not in git.
- [ ] `JWT_SECRET` random and ≥ 32 bytes.
- [ ] `APP_ENV=production`.
- [ ] `COOKIE_SECURE=true`.
- [ ] `TRUST_PROXY_HEADERS` matches the proxy setup.
- [ ] `ALLOWED_ORIGINS` exact, no wildcard.
- [ ] HTTPS verified on an Android phone.
- [ ] Mongo/Redis have no host-published ports.
- [ ] Backups run and a restore has been tested.
- [ ] `make check`, `make eval`, `make evalvoice`, `make e2e` pass before deploy.
- [ ] Rate limits are using real client IPs (or knowingly shared behind a proxy).

Mongo/Redis currently have no application-level authentication. This is safe only while they remain
on a private Compose network and the host is not shared with untrusted workloads. Add auth/TLS before
that changes.

---

## 17. Operations

### 17.1 Logs

```bash
docker compose logs -f api web
docker compose logs --tail=200 api
```

The API logs structured JSON: startup providers, request method/path/status/latency/request ID, turn
intent/confidence/parse/STT timings, provider fallbacks and errors. It does not log passwords, session
tokens or raw audio.

### 17.2 Health and readiness

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
curl http://localhost:8080/v1/meta
```

`healthz` is liveness only. `readyz` checks Mongo and Redis; if either is down it returns 503 and
`status: degraded`. `meta` is safe to read provider mode without a session; it does not expose keys.

### 17.3 Reset and destructive operations

```bash
docker compose down -v   # deletes Mongo and Redis volumes permanently
make reset               # down -v + rebuild
```

`make reset` is destructive. It removes users, businesses, bills, payments and all history. Take a
backup first if the data matters.

### 17.4 Demo data

- Add: `POST /v1/demo/seed` or Reports → Add demo data.
- Remove: `DELETE /v1/demo` or Reports → Remove demo.
- Removal is allowed only when the business has no **real** bills. Demo bills are ignored by the
  guard. If the owner has started real billing, remove demo is blocked; void/reconcile first.
- Seed is idempotent from the owner’s perspective: it purges previous demo records and recreates the
  catalogue/history.

### 17.5 Rate limiting and 429s

Repeated logins return `429 RATE_LIMITED` with `Retry-After`. Wait for the window or clear Redis
rate-limit keys in a test environment:

```bash
docker compose exec -T redis sh -c \
  'for k in $(redis-cli --scan --pattern "rl:*"); do redis-cli DEL "$k" >/dev/null; done'
```

Do not clear production rate limits casually; they are part of the auth boundary.

### 17.6 Password and account recovery

There is no self-service password reset in this MVP (no email delivery). Account recovery is an
operator action. The roadmap adds token-based reset, password change with all-session revocation, and
session management. Until then, do not promise users a reset link.

### 17.7 Upgrades

```bash
git pull
docker compose up -d --build
```

Migrations run at API startup. The API waits for the Mongo replica-set initializer. Back up Mongo
before upgrading. If `NEXT_PUBLIC_API_URL` or `ALLOWED_ORIGINS` changed, rebuild/restart both web and
API as appropriate.

---

## 18. Development and tests

### 18.1 Common commands

```bash
make up              # docker compose up --build
make down            # stop
make logs            # follow api + web logs
make ps              # compose status
make check           # gofmt, Go tests, TypeScript typecheck
make eval            # NLU accuracy + zero-money-error gate
make evalvoice       # score the recorded shop clips (STT slots + confirmation gate)
make phase0          # turn/barge-in, Decisions gate, embeddings harness
make load            # 50 connections x 5 turns
make e2e             # 16-check browser suite (needs Chrome)
E2E_AUDIO=1 make e2e # include the real microphone path
make fetch-llm       # optional Qwen3-0.6B GGUF
make reset           # destructive: wipe volumes and rebuild
```

### 18.2 Direct development

API:

```bash
cd api
GOTOOLCHAIN=go1.27.4 go test ./...
GOTOOLCHAIN=go1.27.4 go run ./cmd/server
```

Web:

```bash
cd web
npm install
npm run dev        # http://localhost:3000
npm run typecheck
npm run build
```

The direct API expects Mongo/Redis reachable at the default URLs, or set `MONGO_URI`/`REDIS_URL`.
The web build reads `NEXT_PUBLIC_API_URL` at build time.

### 18.3 Test layers

| Layer | Command | What it proves |
|---|---|---|
| Go unit | `make check` | Auth/hash/token, billing, NLU, validation, invoice flow |
| TypeScript | `make check` / `npm run typecheck` | UI types |
| Accuracy | `make eval` | Intent/slot accuracy and zero money errors |
| Load | `make load` | Turn machine concurrency and latency |
| Browser | `make e2e` | Real Chrome signup, onboarding, voice, stock, invoice, payments, queries, export, demo, recovery, accessibility, mobile |
| Onboarding cards | `cd tests/e2e && npm run test:onboarding` | Skip-all to `/app`, typed card flow with zero speech calls, and the real LLM interpret endpoint |
| Auth attack suite | `node tests/e2e/audit-auth-security.mjs` | Token forgery/revocation, CSRF, IDOR, XSS, CSV injection, rate limits, WebSocket |
| CRM audits | `node tests/e2e/audit-*.mjs` | API contracts, UI actions, links, edge cases, auth UI |

The browser suite requires Chrome available to Playwright. `make e2e` installs test dependencies with
`npm install` and runs against the configured base URLs. The optional audio check uses
`/tmp/cmd_loop.wav`; on macOS you can generate one with:

```bash
say -v Rishi -o /tmp/cmd_loop.aiff "Add customer Sham, nine eight seven six five four three two one zero"
afconvert -f WAVE -d LEI16@16000 -c 1 /tmp/cmd_loop.aiff /tmp/cmd_loop.wav
```

There is no CI workflow in this repository. Run `make check`, `make eval` and `make e2e` manually
before deploying; the eval's zero-money-error gate is blocking.

### 18.4 Current verification snapshot

- `make check`: pass.
- `make eval`: 100% intent, 100% slots, 0 money errors.
- `make load`: 250 turns, 0 failures; p95 in the low tens of milliseconds in the local stack.
- `make e2e`: 16/16 on the clean rerun.
- Auth attack suite: 15/15, 0 open findings.
- CRM audit: 17/17 API checks, 22/22 browser actions, 18 routes, 96/96 internal links.
- The voice-page tests wait for the typed fallback or its toggle after hydration; this removes the
  earlier intermittent 30-second timeout in the recovery check.

### 18.5 Reproducible audits

```bash
node tests/e2e/audit-setup.mjs
node tests/e2e/audit-api.mjs
node tests/e2e/audit-ui.mjs
node tests/e2e/audit-links.mjs
node tests/e2e/audit-edge.mjs
node tests/e2e/audit-auth.mjs
node tests/e2e/audit-auth-security.mjs
E2E_AUDIO=1 make e2e
```

Audit scripts create dedicated test businesses. They are not a substitute for a clean production
database; test users remain in Mongo unless you reset the stack.

---

## 19. Troubleshooting

### The API refuses to start in production

Read the log line:

- `JWT_SECRET must be at least 32 bytes...` → generate `openssl rand -hex 32` and put it in `.env`.
- `COOKIE_SECURE must be true...` → set `COOKIE_SECURE=true`.
- `mongo unavailable` → wait for `mongo-init` or check the replica set.
- `redis unavailable` → check the Redis container.

With `APP_ENV=development`, the public dev JWT secret is allowed for local work only.

### Microphone does not start

Browsers require a secure context:

- `http://localhost:3000` works;
- HTTPS works;
- a bare `http://192.168.x.x` does not.

Also check site permissions and that no other app is holding the microphone.

### No spoken prompts

TTS is silent by default. Open Settings and choose **Browser voice** (the workspace `tts_provider`
must be `browser`), or leave it silent and read the cards. Server-streamed Sarvam TTS is not part of
the shipped client.

### Hindi is not recognized

Speech needs `SARVAM_API_KEY`. Without it `/v1/meta` reports `modes.stt.available=false` and a voice
turn returns `SPEECH_UNAVAILABLE`. Typed turns keep working.

### The Sarvam key in `.env` is ignored

The API reads `.env` through Compose `env_file`; after editing it, recreate the container:

```bash
docker compose up -d --force-recreate api
```

Check `/v1/meta`: `modes.stt.name` should be `sarvam`, `modes.stt.available` should be `true`, and
`modes.stt.model` should match `SARVAM_MODEL`. Also check the startup log:

```bash
docker compose logs --tail=80 api | grep -i sarvam
```

A `400` from Sarvam naming a deprecated model means `SARVAM_MODEL` points at a retired model; use
`saaras:v4`. Do not paste the key into chat or logs.

### The first build is slow

The API image is a plain Go build with no model download and no CGO, so the first build is mostly
module downloads. Subsequent builds are cached.

### Port 8080 is already in use

Use both variables together and rebuild web:

```bash
API_PORT=8081 NEXT_PUBLIC_API_URL=http://localhost:8081 docker compose up --build
```

Changing only `API_PORT` leaves the browser talking to the wrong origin.

### Login returns 429

The rate limiter is protecting the account. Wait 15 minutes. In a test stack you can clear `rl:*` in
Redis; do not do that in production.

### Mongo fails to initialize

The one-shot `mongo-init` service initiates `rs0`. If you wiped volumes mid-flight:

```bash
docker compose down -v
docker compose up
```

### Secure cookie problems in development

Production requires `COOKIE_SECURE=true`; localhost Chrome accepts Secure cookies over HTTP. If a
non-Chrome development browser refuses, use `APP_ENV=development` and `COOKIE_SECURE=false` for local
work only. Never weaken production cookies to work around a local browser.

### Demo removal says “Cannot remove demo data after billing”

At least one real (non-demo) bill exists. The guard protects real records. Void/reconcile the real
bills first, or keep the demo data.

### WebSocket opens then closes

Check:

- session cookie present and not revoked;
- `ALLOWED_ORIGINS` includes the exact page origin;
- `NEXT_PUBLIC_API_URL` points at the same API the page is using;
- reverse proxy is forwarding WebSocket upgrades for `/ws/voice`;
- API logs show the turn/provider error.

### “Could not transcribe that”

Check `docker compose logs api` for `stt:` entries. If the local model is missing,
`/v1/meta` reports `available: false`; rebuild the API image. If a remote provider is down, the
fallback should still recognize English. A silent or too-short utterance returns `NO_SPEECH`.

### The voice query test times out after a long suite run

Known intermittent browser-test timing flake in the query step. Rerun the suite. If it repeats, check
for a stale proposal, an open clarification card, or a page that did not finish loading; the typed
fallback should be present on `/voice`.

---

## 20. Known limitations and roadmap

### Current boundaries

- One owner account per business; no staff roles or permissions yet.
- No email verification, password reset, MFA or session-management UI.
- No payment gateway; UPI is a QR display only.
- No WhatsApp sharing.
- No HSN codes, cess or discount fields by design.
- No server-side PDF rendering; PDFs are browser-generated.
- No self-service account deletion; support/operator action is required to avoid destroying ledgers.
- The local STT is English-only.
- The local LLM profile is experimental and pointed through `LLM_BASE_URL`.
- Server-streamed Sarvam TTS is not implemented; browser speech is the shipped output path.
- Real Android device, TalkBack, HTTPS microphone, printer and Android PDF checks remain.
- List APIs have MVP caps (for example invoices default to 50; analytics reads up to 1,000) and are
  not intended for very large datasets without pagination work.
- Mongo and Redis have no auth/TLS; keep them private.

### Next hardening/product work

1. Email verification and password reset with single-use tokens.
2. Password change that revokes all sessions.
3. Active-session list and “sign out other devices”.
4. TOTP/WebAuthn MFA for owners.
5. Progressive lockout and auth audit-log events.
6. JWT key rotation with `kid`.
7. Nonce-based CSP to remove `'unsafe-inline'`.
8. Real Indian-accent recorded-audio corpus and accent evaluation against Sarvam, per
   `eval/dictation.json`.
9. Android device field validation: microphone over HTTPS, TalkBack, PDF rendering, printer output.
10. VPS deployment and restore drill.
11. Optional local LLM integration with first-class `LOCAL_LLM_URL` support.
12. External penetration test before handling real merchant money at scale.

### Explicit non-goals

Leads, deals, sales pipelines, tasks, territories, marketing automation, generic custom objects,
multi-tenant staff hierarchies, HSN/cess, discount engines, and offline-first sync are not part of
this build.

---

## 21. Documentation

| Document | What it covers |
|---|---|
| [`docs/00-DECISIONS.md`](docs/00-DECISIONS.md) | Locked product/engineering decisions and ADR index |
| [`docs/01-PRD.md`](docs/01-PRD.md) | Users, scope, requirements, acceptance criteria, metrics |
| [`docs/02-ARCHITECTURE.md`](docs/02-ARCHITECTURE.md) | Services, data flow, latency budget, failure modes |
| [`docs/03-VOICE-UX.md`](docs/03-VOICE-UX.md) | Turn model, confirmation rules, Hindi copy, recovery |
| [`docs/04-DATA-MODEL.md`](docs/04-DATA-MODEL.md) | Collections, validation, indexes, transactions |
| [`docs/05-API.md`](docs/05-API.md) | REST endpoints and WebSocket protocol |
| [`docs/06-AI-PIPELINE.md`](docs/06-AI-PIPELINE.md) | STT/LLM/TTS choices, prompts, eval plan |
| [`docs/07-ROADMAP.md`](docs/07-ROADMAP.md) | Milestones and definition of done |
| [`docs/08-HARDENING.md`](docs/08-HARDENING.md) | Eval gates, latency, recovery, accessibility, deploy |
| [`docs/09-CRM-AUDIT.md`](docs/09-CRM-AUDIT.md) | Full CRM audit: API, routes, browser actions, fixes |
| [`docs/10-AUTH-HARDENING.md`](docs/10-AUTH-HARDENING.md) | Auth threat model, attack matrix, hardening, roadmap |
| [`docs/adr/`](docs/adr/) | Architecture decision records |
| [`deploy/README.md`](deploy/README.md) | VPS, proxy, backups and production checklist |

The README is the current operational overview. The docs retain the deeper design history and may
use older provider names (for example Moonshine or Deepgram) where an ADR records a superseded
decision; the running code and this README use Sarvam for speech.

## 22. Licence

Apache 2.0 — see the [LICENSE](../LICENSE) file at the repository root. The project is open
source; the "Proprietary" note in earlier revisions predates the public release.
