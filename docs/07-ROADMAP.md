# Roadmap

Version 1.0 · 2026-11-27

Estimates assume **one engineer** (full-stack Go + TypeScript) working with AI assistance,
full-time. Calendar time is **6–8 weeks**. Sequencing is risk-first: the voice loop is built before
anything that depends on it, because if the loop feels bad, the rest doesn't matter.

There is no CI (T13). `make check` and `make eval` are run by hand before every deploy, and the
release checklist treats the zero-money-error gate as blocking.

---

## Build order, and why

| # | Milestone | Why here |
|---|---|---|
| M0 | Skeleton | Nothing can be tested until Compose boots and auth works |
| M1 | Voice loop | **The riskiest thing in the product.** Prove it in week one, not week five |
| M2 | Customers + stock | The two simplest write flows; they exercise the full proposal→commit path |
| M3 | Invoicing | Highest value, highest correctness bar (money, GST, transactions) |
| M4 | Udhaar + payments | Depends on invoices existing |
| M5 | Queries + export | Depends on data existing; cheap once the pipeline is solid |
| M6 | Hardening | Eval corpus, failure paths, accessibility, latency |

A deliberate consequence: **no horizontal layer is finished end-to-end until M3.** Every milestone
ships a working vertical slice through the real UI, not a stub.

---

## M0 — Skeleton (3–4 days) ✅

Done. Compose boots with no `.env`; auth, consent, language gate, onboarding and the walk-in
customer exist.

- Compose: `web`, `api`, `mongo` (rs0), `mongo-init`, `redis`. Boots with no `.env`.
- Go: config loader with defaults, health endpoint reporting provider readiness, structured logging,
  migrations runner.
- Next.js: app shell, language gate, signup/login, session cookie handling.
- CI: **none** (T13). `make check` runs `go test`, `tsc --noEmit` and a compose smoke test locally.

**Done when:** `docker compose up --build` on a clean machine shows the language gate, signup works,
`/health` reports `stt: moonshine (ready), tts: off, llm: deterministic`, and a wrong password
returns 401 with the same message as an unknown email.

---

## M1 — Voice loop (5–6 days) ✅

Done, with one deliberate slice of M2 pulled forward: `customer.create` is the action that proves the
loop. `stock.add` and the rest stay in M2.

- WS gateway with cookie auth, origin check, 60 s / 2 MB turn cap.
- Browser capture: AEC/NS/AGC constraints, Silero VAD (self-hosted worklet + model), PCM16 framing.
- Moonshine v2 Tiny served in-process via sherpa-onnx, model baked into the Debian image, warmed up
  before readiness.
- Turn state in Redis; proposal → confirm → commit; reconnect restores a pending card.
- Silent Mode confirm (Yes / No) and the type-in path, both through the same pipeline.

**Measured:** 89 ms for a 5-second utterance on 2 threads. Browser E2E passes with a synthetic
microphone, including the commit and the customer appearing in the list.

**Deferred:** streaming partials (Sarvam), barge-in (needs TTS), voice navigation and undo (V9–V11).

- WS gateway with cookie auth, backpressure, 60 s turn cap.
- Browser capture: AEC/NS/AGC constraints, RNNoise WASM, Silero VAD, PCM16 framing.
- Moonshine served in-process via sherpa-onnx; model baked at image build; warm-up before `ready`.
- Turn manager state machine in Redis; `start` / `utterance_end` / `transcript` / `error`.
- Silent Mode: prompts as text, Yes/No confirm, spoken "haan" also commits.
- Type-in fallback path feeding the same pipeline.
- Demo badge, "Voice off" badge.

**Done when:** a user can say a canned sentence, see the transcript in under 1 s, get a proposal
card, and confirm it — and the same works by typing, through the same code path. Killing the socket
mid-turn and reconnecting resumes the turn.

**This is the go/no-go gate.** If the loop isn't pleasant here, we do not proceed to M2 with the
same design; we change the design.

---

## M2 — Customers and stock (5 days) ✅

Done. Stock is the second write path, and it exercises the two hardest parts of the parser:
quantities and the per-unit vs total ambiguity.

- `items` + `stock_movements` collections, validators, indexes; movements are append-only with
  `qty_before`/`qty_after`.
- Quantity parser: digits, English and Hindi numerals, `dedh`/`dhai`/`sava`/`paune`, and conversions
  for gram/quintal/dozen.
- `stock.add` and `stock.adjust`, item auto-creation on confirm, opening stock.
- **No cue → exactly one question**, with both readings shown; the answer is a one-turn
  clarification, then the normal proposal card.
- Fuzzy item matching (alias + Levenshtein ≤ 2) with an "which item?" prompt instead of a wrong pick.
- Customer list and stock list screens.

**Done when:** AC-1 and AC-2 from the PRD pass by voice, and a fabricated amount is rejected by
validation rather than stored. **Passed:** verified through the WebSocket with typed and real audio,
plus a browser run of the clarify → propose → commit flow.

---

## M3 — Invoicing (7–8 days) ✅

Done. This is the correctness milestone: money is computed in one pure package and written in one
transaction.

- `internal/billing`: line modes, GST inclusive/exclusive, intra/inter-state split, round-off,
  Indian amount-in-words, FY and numbering. Invariants are asserted across a table of cases.
- **One transaction** for counter → invoice → sale movements → item quantities → ledger debit →
  customer balance. A failure anywhere rolls back all of it.
- Stock cannot go negative: the item update is filtered on `qty_on_hand >= qty`.
- Idempotency: a server-generated key on the proposal, an atomic `GETDEL`, and a unique index on
  `business_id + idempotency_key`. A repeated confirm creates nothing.
- Multi-turn bill building: start with a customer (or "cash bill"), add lines, "bas", confirm.
- Per-item GST rate can be set by voice at stock entry ("gst 5 percent").
- Printable A4 invoice, UPI QR, and a client-rendered PDF (ADR 0008 — Go cannot shape Devanagari).
- Void reverses stock and the receivable; only unpaid invoices are voidable.

**Done when:** AC-3 and AC-4 pass, a concurrent double-submit produces exactly one invoice, and the
PDF opens with correct Devanagari and a scannable QR. **Passed:** end-to-end through the WebSocket
and through the browser, including PDF download and void; verified invoice `ITS/2026-27/0001`,
₹620.00 with CGST ₹14.76 + SGST ₹14.76, stock 100→90 and 50→45, then restored on void.

**Deferred:** partial payments and advances (M4), credit notes, WhatsApp delivery, server-rendered
PDF (ADR 0008).

---

## M4 — Udhaar, ledger, payments (4 days) ✅

Done. The ledger is the balance; nothing else is.

- Append-only `ledger_entries` with a computed running balance and a statement page.
- Payments by voice, allocated FIFO across the oldest bills, all inside one transaction with the
  invoice status changes and the balance update.
- Overpayment is kept as an advance; a payment that settles an uninvoiced debit (an opening balance)
  is recorded as a payment, not an advance (ADR 0009).
- Opening balances are written atomically with the customer.
- Balance by voice: "Rakesh ka kitna baaki hai".
- The invoice commit now applies an existing advance without writing a second credit, and void
  reverses the total (ADR 0009).

**Done when:** a credit bill followed by a partial payment yields a correct balance, statement and
spoken read-back. **Passed:** opening ₹5,000 + bill ₹620 − payment ₹1,000 → balance ₹4,620; statement
rows 5,000 / 5,620 / 5,000 / 4,620; voice answer "₹4,620"; full settlement leaves ₹0.

**Deferred:** payment receipts, reminders, cheque bouncing, refunds, per-invoice payment UI.

---

## M5 — Queries, export, demo data (3–4 days) ✅

Done. The model never produces a number: every answer is computed in Go and rendered through a
template.

- `sales.query` (today / yesterday / week / month / FY), `stock.query`, `low_stock`, `ledger.query`.
- Answers are returned as a structured event and spoken; the same computations back the reports page.
- CSV export for customers, stock and invoices, UTF-8 with BOM so Excel keeps Devanagari.
- Demo seed (12 items, 5 customers) and purge, tagged `is_demo` so real records are never touched.
- `/reports` with today's and the month's sales, low stock, exports and the demo controls.

**Done when:** "aap ki sale kitni hui" returns today's total and bill count matching the invoice
list to the paisa, and CSV opens in Excel with Devanagari intact. **Passed:** bill ₹525 → sales answer
₹525 / 1 bill; Chawal 180 − 10 = 170 kg; low stock listed Masala 4 piece; all three CSVs carried the
BOM and correct headers.

---

## M6 — Hardening and deployment (6–7 days) ✅

Done, except the parts that need the physical host and an Android phone.

- Eval corpus (50 cases) + `make eval` with intent, slot and **zero-money-error** gates. Passing at
  100% / 100% / 0.
- Per-turn structured latency logs (`stt_ms`, `parse_ms`, `total_ms`) and `stt_ms` on the transcript.
- Two-strike escalation: after two failures the type-in panel opens and is focused; success resets.
- Accessibility pass: live regions, labelled controls, focus rings, reduced motion, 44/56 px targets.
- Load test: 50 connections × 5 turns → p95 23 ms, zero failures.
- Compose healthchecks, CPU/memory limits, Caddy example, backup script, release checklist.
- Docs reconciled; version set to `1.0.0-rc1`.

**Remaining for the deploy:** run it on the VPS, put the proxy in front, verify the microphone on a
real Android phone over HTTPS, and do a TalkBack pass. These need the host and a device.

**Deferred beyond the MVP:** barge-in (needs TTS), recorded-audio eval corpus, accent fine-tuning,
server-side PDF, WhatsApp delivery, iOS Safari.

---

## Definition of done (applies to every milestone)

- [ ] Works with an empty `.env`
- [ ] Works with all keys present
- [ ] Hindi and English copy both present, no hardcoded strings
- [ ] Proposal → confirm → commit path used; no direct writes
- [ ] Idempotency key on every mutation
- [ ] Failure path defined and exercised by a test
- [ ] Latency measured, not assumed
- [ ] Accessibility checked at 200% zoom and with keyboard only
- [ ] Docs updated in the same PR

---

## Post-MVP backlog (ordered by expected value)

1. Fine-tune Moonshine Tiny on Indian-accented English.
2. WhatsApp invoice delivery (needs a BSP account, not a key).
3. Returns and credit notes — the first thing a real shop will ask for.
4. Regional languages (Marathi and Tamil first).
5. Multi-user with roles.
6. Supplier and purchase-order tracking.
7. Payment gateway reconciliation via UPI webhooks.
8. Offline queueing for patchy connectivity.
9. iOS Safari support.
10. Android app build, if the PWA proves insufficient.
