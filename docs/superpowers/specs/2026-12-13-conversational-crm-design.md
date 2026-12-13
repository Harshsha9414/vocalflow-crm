# Conversational CRM — design

- **Date:** 2026-12-13
- **Status:** draft for review; no implementation until approved
- **Scope:** the always-live conversational layer, the risk/confirmation model, the seven-language layer, and the retail coverage needed for a ₹499/month product.
- **Related:** [voice gap audit](../../audits/voice-gap.html), [ADR 0011](../../adr/0011-conversational-voice-layer.md), [ADR 0012](../../adr/0012-sarvam-only-speech.md), [voice UX](../../03-VOICE-UX.md), [roadmap](../../07-ROADMAP.md).

---

## 1. Intent and why

The product is for Indian retail shop owners and wholesalers who keep their business on paper or in Excel. They do not adopt traditional CRMs because the setup is heavy, the software expects a computer-literate operator, and the data entry is slower than the paper register. The product’s promise is different: **the owner speaks, the agent does the work, and the screen is optional.**

The current system already proves the hard accounting parts: draft-only tools, a Go-owned confirmation gate, deterministic billing and payment allocation, an append-only ledger, a transcript verifier, and Sarvam speech. What it does not yet do is hold a conversation. The browser sends one buffered utterance after speech ends, the server waits for another endpoint and a final gap, the model returns a complete reply before any audio starts, and the microphone is paused while the model thinks. It is a voice form with a confirmation card, not an agent.

This design keeps the accounting core and changes the conversation layer: an always-live local audio gate, a streaming turn protocol, token-to-clause speech, voice-complete confirmation, seven Indian languages, and the retail workflows needed before the ledger can replace paper.

**The one-line goal:** a retail owner can say “Ramesh ka 500 udhaar, do kilo chini, bill banao” in their language, see or hear the result, confirm by voice, and trust the books — without opening a form or typing.

---

## 2. Goals, non-goals, anti-goals

### Goals

- **G1 — Eyes-free core workflows.** Customer create/update, stock add, bill build/finalize, payment/udhaar, returns, supplier purchase, expense, and the common queries work by voice, with the screen optional.
- **G2 — Always-live local gate.** The microphone is live locally; adaptive VAD and a wake word decide when the cloud stream opens. Push-to-talk is the fallback in noise.
- **G3 — Conversational latency.** p95 under 1.5 s from end of speech to first audio; the first clause is spoken while the model is still generating.
- **G4 — Voice-complete trust.** Every material field is read back by voice; a voice confirmation is sufficient; the card is optional, never required.
- **G5 — Seven languages.** Hindi, Marathi, Gujarati, Tamil, Telugu, Bengali and English work end-to-end: STT, TTS, UI copy, number/unit formatting and evaluation.
- **G6 — Correct money.** Invoice idempotency, GST intra/inter-state, audit log, undo and destructive-target confirmation are correct before autonomy expands.
- **G7 — ₹499/month economics.** Local gating, model routing, caching and per-business quotas keep the cost per active business inside the price.

### Non-goals for this design

- A native app, PWA with background service, or wake word while the browser tab is suspended. The always-live web console works while the tab is open and foregrounded; the PWA/native shell is a later phase.
- Phone OTP, WhatsApp login, email verification or self-service password reset. The current email/password, owner-only identity stays for v1.
- CSV/paper import in v1. It is the first fast-follow because the setup-friction risk is real.
- Staff roles, accountant access, multi-business accounts.
- Manufacturers: BOM, production orders, raw-material consumption, wastage, job work.
- HSN/SAC, e-invoice, GSTR filing. Correct GST invoices are in scope; the full compliance program is not.
- Sales pipeline, leads, deals, tasks, marketing automation. This is a billing/udhaar/inventory business agent, not a sales CRM.
- Audio retention. Transcripts and structured records only.

### Anti-goals

- Auto-committing money, stock or destructive writes without a readback and a confirmation.
- Streaming every minute of shop audio to a cloud provider.
- Requiring a card tap to complete a write.
- Letting a model invent a price, quantity, total or customer identity.
- Replacing the Go ledger/commit safety boundary with a model or a workflow engine.
- Silent language switching or silent transliteration of names.

---

## 3. Locked decisions

| Area | Decision | Consequence |
|---|---|---|
| Surface | Web console first | Foreground tab only; no background wake word; PWA/native later. |
| Interaction | Always-live local gate + push-to-talk fallback | Mic live locally; adaptive VAD + wake word opens the cloud; button for noise. |
| Languages | Hindi, Marathi, Gujarati, Tamil, Telugu, Bengali, English | STT, TTS, UI copy and eval per language. |
| Autonomy | Risk-tiered | Low-risk auto-commit; money/stock readback + voice yes; destructive target echo. |
| Beachhead | Retail shop / wholesaler | No BOM/production rewrite. Returns, suppliers, purchases, expenses, reminders. |
| Price | ₹499/month | Cheap routing, local gating, quota, caching. |
| GST | Correct CGST/SGST vs IGST | Capture seller/buyer state and GSTIN; no HSN/e-invoice yet. |
| Identity | Email/password, owner-only | No OTP, verification, staff roles or recovery in v1. |
| Privacy | No audio retention | On-device gate; transcripts/structured records only. |
| Migration | Later | Accepted setup-friction risk; CSV import is the first fast-follow. |

### Architecture choice

Three architectures were considered:

- **A — evolve the stitched pipeline (chosen).** Keep Sarvam STT/TTS, Groq and the Go tool/gate/commit core. Add the local gate, the streaming turn, token-to-clause TTS and the language layer.
- **B — realtime speech-to-speech first.** A Gemini-Live-style model in the conversational layer. Best natural feel, but six Indian languages, tool-call reliability, cost and vendor lock-in are unresolved; it also puts the safe money path behind a model.
- **C — hybrid.** Stitched for Indian languages and money/stock actions, realtime for English/Hinglish or a premium tier. Best long-term shape, but two pipelines and two eval/cost systems.

A wins because the existing accounting and tool layer is the asset, Sarvam already covers the target languages, push-to-talk/always-live gate removes the worst latency, and ₹499 cannot support a premium realtime model on every turn. B and C remain later options behind flags.

---

## 4. Current baseline and what to preserve

### What exists

- **Voice gateway:** `api/internal/voice/gateway.go` — authenticated WebSocket, echo gate, Sarvam realtime STT, final-gap collector, brain, TTS pool, barge-in, turn state in Redis.
- **Brain:** `api/internal/brain` — Groq tool calling, ReAct loop, domain router, Gemini Decisions gate, draft-only tools.
- **Tools:** `api/internal/tools/registry.go` — customer create/search, item lookup, stock add, bill start/set/add/update/finalize/cancel, payment, ledger, sales, receivables, top customers, invoice by number, note, delete, void, memory.
- **Commit:** `api/internal/commit/commit.go` — the only writer; billing and payment allocation are deterministic.
- **Verifier:** `api/internal/verifier` — refuses money/quantity that was not spoken.
- **Memory:** `api/internal/memory` — three summaries, five facts, scoped to the business.
- **Client:** `web/components/crm/VoiceDock.tsx`, `web/app/(workspace)/voice/page.tsx`, `web/lib/voice.ts`, `voiceStream.ts`, `useDictation.ts` — client VAD, PCM framing, playback, transcript, card.
- **Speech:** Sarvam only (ADR 0012); TTS default is off in `businesses` and browser speech is the current output path; the gateway TTS pool exists but the client path is ambiguous.
- **Auth:** email/password, 7-day JWT, one owner per business.

### What must be preserved

- The **draft-only boundary**: tools mutate a Redis draft; only the committer writes Mongo.
- The **Go-owned gate**: any write opens a pending gate; the model cannot decide a confirmation is unnecessary.
- **Deterministic money**: `billing.Compute` and `payments.Allocate` remain the only money calculators.
- **Transcript verifier**: no model-generated amount, name or quantity reaches the ledger.
- **Idempotency and tenant scoping** on every write.
- **Redis session/turn state** with snapshot/rollback.
- **Sarvam speech** and the Go API; no new runtime service unless a phase proves it necessary.

### What must change

- Half-duplex client audio and the 800 ms VAD + 500 ms endpointing + 900 ms final gap.
- Full-reply-then-TTS.
- Microphone paused while thinking.
- Screen-first readback and the dead Finalize/Cancel buttons.
- Three-language hardcoding and the Hinglish-first live socket.
- The workspace copy is only partially localized: the shell, navigation and most analytics, activity, report and detail pages are hardcoded English.
- Missing update/returns/supplier/expense/reminder tools.
- Invoice idempotency, audit log, GST intra-state, general undo.
- Session memory that loses entity references after ten minutes.

---

## 5. Target architecture

```
┌──────────────────────────── Web console (foreground tab) ────────────────────────────┐
│  AudioWorklet 16 kHz 20 ms frames                                                    │
│    → browser AEC/NS (AGC off) → optional RNNoise → adaptive Silero VAD              │
│    → 500 ms pre-roll ring buffer → wake word (openWakeWord) → local gate             │
│    → push-to-talk button (bypasses the wake word)                                    │
│  UI: mic state · mute · optional card · transcript · push-to-talk                    │
└───────────────────────────────────┬──────────────────────────────────────────────────┘
                                    │ WSS: PCM only after the local gate
┌───────────────────────────────────▼──────────────────────────────────────────────────┐
│                                   Go API                                             │
│  Gateway: auth · echo/AEC · turn IDs · STT (Sarvam) · endpointing · TTS pool         │
│       │                                                                              │
│       ▼                                                                              │
│  Orchestrator: intent/plan router → LLM token stream → tool router → risk policy      │
│       │                         │                    │                               │
│       │                         ▼                    ▼                               │
│       │                    Gemini gate          draft-only tools                     │
│       │                                              │                               │
│       └──────────────► templated readback ◄──────────┘                               │
│                              │                                                       │
│                              ▼                                                       │
│                    Go commit → Mongo transaction → audit                             │
│                              │                                                       │
│                    clause TTS → audio frames                                         │
└──────────────────────────────┬───────────────────────────────────────────────────────┘
                               │
              ┌────────────────▼────────────────┐
              │ Mongo: ledger, invoices, returns │
              │ Redis: turn state, quota, cache  │
              └──────────────────────────────────┘
```

### Components

1. **Client audio layer.** Continuous local capture, noise suppression, adaptive VAD, pre-roll, wake word, push-to-talk, visible mic state, barge-in.
2. **Turn protocol.** Explicit `speech_start`, `end_of_turn`, `barge_in`, `cancel`; one `turn_id` per attempt; server sequence for stale frames.
3. **Gateway.** Language-aware Sarvam STT session, semantic endpointing, speculative turn start/cancel, TTS pool per language, echo/AEC.
4. **Orchestrator.** Intent/plan routing, model selection, token streaming, tool subsetting, risk policy, readback.
5. **Domain services.** Existing customer/stock/bill/payment/ledger plus returns, suppliers/purchases, expenses, reminders, reports.
6. **Language layer.** Locale, STT/TTS voices, UI copy, number/unit/date formatting, per-language eval.
7. **Ops.** Per-turn latency and cost metrics, per-business quota, provider fallback, audit, offline/degraded behavior later.

---

## 6. Interaction modes and turn protocol

### 6.1 Always-live local gate

The microphone is always capturing **locally**. The cloud stream opens only after the local gate.

```
armed (mic live locally, cloud closed)
  → adaptive VAD detects speech
  → 500 ms pre-roll retained
  → wake word detected ("Hey Vocal")
  → open cloud STT; send pre-roll + live PCM
  → conversation window (90–120 s): subsequent turns need no wake word
  → end of window or "stop": close cloud STT, return to armed
```

- The wake word is a **local model** (openWakeWord first; a custom “Hey Vocal” model). It never sends audio before detection.
- After the wake word, the owner can talk naturally for the window. A silence timeout returns to `armed`.
- Push-to-talk bypasses the wake word: press starts the cloud stream, release sends `end_of_turn`.
- A visible mic indicator and a mute control are always present. No audio is retained.
- If the local gate is unsure (noise, other speakers), the owner can press push-to-talk.

### 6.2 Push-to-talk fallback

- Press/hold: open the cloud stream and send PCM immediately.
- Release: send `end_of_turn` and finalize immediately. No client VAD redemption and no 900 ms final gap.
- This is the deterministic mode for a loud counter and the first mode to ship behind a flag.

### 6.3 Turn protocol

Client → server:

| Frame | Meaning |
|---|---|
| binary | PCM16, 16 kHz mono, 20–100 ms frames |
| `{type:"wake", mode, language, turn_id}` | local gate opened; start a turn |
| `{type:"speech_start", turn_id}` | speech onset after wake/PTT |
| `{type:"end_of_turn", turn_id}` | silence or PTT release; finalize |
| `{type:"barge_in", turn_id}` | owner spoke while TTS was playing |
| `{type:"cancel", turn_id}` | abandon the turn |
| `{type:"text", text, turn_id}` | typed fallback, same pipeline |
| `{type:"ping"}` | keepalive |

Server → client:

| Frame | Meaning |
|---|---|
| `{type:"ready", session_id, mode, language, tts_sample_rate, wake_word_required}` | session accepted |
| `{type:"partial", turn_id, text}` | interim transcript |
| `{type:"final", turn_id, text, language, confidence}` | final transcript |
| `{type:"state", turn_id, state}` | listening/thinking/speaking/review/committed/cancelled |
| `{type:"audio", turn_id, sentence_index, sample_rate, audio}` | play this clause |
| `{type:"flush_audio", turn_id}` | stop playback now |
| `{type:"committed", turn_id, kind, id, number, total_paise, readback}` | write complete |
| `{type:"error", turn_id, code, message}` | user-safe failure |
| `{type:"metrics", turn_id, stt_first_partial_ms, stt_final_ms, llm_first_token_ms, tts_first_audio_ms, total_ms}` | diagnostics |

Rules:

- `turn_id` is client-generated per attempt; the server echoes it. Frames for an older turn are ignored.
- The server never mixes two turns’ audio.
- A `barge_in` flushes local playback and cancels the speaking TTS socket; the new turn starts with pre-roll.
- `end_of_turn` is the only trigger for finalization. The server may extend the turn if the partial looks incomplete, but never beyond a hard cap (e.g., 30 s).
- `cancel` discards the draft and rolls back to the turn’s base.
- The typed path uses the same `turn_id` and pipeline.

### 6.4 Endpointing

- **Push-to-talk:** release is the endpoint. Finalize immediately.
- **Always-live:** local VAD sends `end_of_turn` after 400–600 ms of silence. The server may use a semantic endpoint (partial stability + command-like shape) to start the brain earlier; if the final is noise, cancel.
- The server’s final gap is reduced to 200–300 ms for always-live and zero for PTT.
- Speculative start is feature-flagged: the server starts the brain on a stable partial and cancels if the final is unrelated or empty. Measure false starts before enabling by default.

---

## 7. Client audio design

### Capture

- `AudioWorklet` at 16 kHz, mono, 20 ms frames; no deprecated `ScriptProcessor`.
- `getUserMedia` constraints: `echoCancellation: true`, `noiseSuppression: true`, `autoGainControl: false`, `channelCount: 1`.
- Optional RNNoise WASM after the worklet; measure CPU on a mid-range Android.
- 500 ms pre-roll ring buffer; when the gate opens, send the pre-roll before the live frames so the first word is not lost.

### Adaptive VAD

- Silero VAD probability plus an energy gate.
- Rolling noise floor: 10 s window, 10th percentile. Speech threshold = max(noise + 8 dB, −55 dBFS).
- Require 200–300 ms of speech-like frames; hangover 300–500 ms.
- Do not pause VAD while the model thinks. The mic stays live; the cloud stream may stay open for the conversation window.
- If the assistant is speaking, AEC plus a client-side barge-in threshold; the server echo gate remains the second line of defense.
- The current fixed 0.45/0.3 thresholds and 800 ms redemption are replaced.

### Wake word

- openWakeWord (Apache-2.0, ONNX) first; Porcupine only if the false-accept rate is unacceptable.
- Custom “Hey Vocal” model; target false accepts < 1/hour in a shop and false rejects < 5% for the owner.
- Local only; no audio leaves the device before detection.
- A wake word is an intent gate, not speaker ID. If customers trigger it, owner voice verification is the next phase.

### Push-to-talk

- A large button, spacebar, or a Bluetooth pedal/keyboard. Press starts, release ends.
- No wake word, no VAD wait, no final gap.
- The button state is visible; the mic indicator stays on while pressed.

### Playback and barge-in

- Gapless PCM playback (existing `WebAudioSink`).
- Local barge-in stops playback and sends `barge_in` immediately.
- Do not play audio in a background tab; the tab must be foregrounded.
- No TTS in onboarding; the existing silent onboarding stays.

### Browser constraints

- The tab must stay open and foregrounded. Background tabs are throttled; a locked phone ends capture.
- Always-on VAD costs battery and heat; a mid-range Android must be tested.
- A PWA/native shell is the later path for background wake word and offline queue.

---

## 8. Gateway and streaming cognition

### Speech-to-text

- Sarvam realtime only. The session language must match the turn language; if the language changes, re-dial the STT socket (the current socket is dialled before the client language is known and never re-dialled).
- Language codes: `hi-IN`, `mr-IN`, `gu-IN`, `ta-IN`, `te-IN`, `bn-IN`, `en-IN`; Hinglish uses codemix/auto.
- Consume partials and finals. If the live STT reader errors mid-session, surface a retryable error, redial, and resume the turn within its TTL; do not silently hang.
- Keyterms from the business’s items/customers remain; refresh by re-dialling or the `prompt` hint.

### Endpointing

- Client `end_of_turn` + server semantic check. Do not use the 900 ms conversation gap for PTT.
- Hard cap 30 s per utterance; reject empty/noise turns with a short spoken prompt.

### Brain

- Keep the `tools`/`commit`/gate separation.
- Replace the single `TurnMode` with a **plan**: a turn can contain ordered steps within one domain (and, later, a plan across domains).
- Model routing:
  - Cheap/fast model for routing, classification, and simple single-tool calls.
  - Premium model for multi-step, ambiguous, or mixed-language turns.
  - Prompt caching for the system prompt, business context, and tool specs.
  - Hard per-turn token budget; fail to a clarification rather than an unbounded loop.
- Streaming:
  - New `StreamingResponder` interface yielding clauses.
  - The gateway sends a templated filler (“theek hai, dekh raha hoon…”) immediately while the brain works.
  - The final acknowledgement is **templated from the committed record**, never model-generated.
  - Queries stream deterministic answers.
- Tool coverage in this design: update customer/item; returns/credit notes; suppliers/purchases/payables; expenses; reminders; reports; CSV import fast-follow. The tool schemas are draft-only; the committer writes.

### Text-to-speech

- Sarvam Bulbul, one voice per language; pre-dial a pool per language.
- Clause-level synthesis: start on the first clause; continue while the owner hears the beginning.
- Templated acknowledgements and common prompts may be cached as audio.
- Barge-in flushes the current playback and cancels the TTS socket; a fresh spare is promoted.

### Memory

- Session TTL 60 minutes (not 10) for a counter session.
- Durable entity pointers: last customer, last item, last invoice, last payment; cleared on explicit subject change.
- Rolling summary per session; up to five user facts; summaries across sessions.
- Memory is context, never authority: it cannot auto-fill a price, quantity or customer.
- Pronoun resolution uses the entity pointers; “uska”, “wahi bill”, “same as yesterday” must work within the TTL.

---

## 9. Risk-tiered autonomy and money safety

### Tiers

| Tier | Actions | Behavior |
|---|---|---|
| 0 | Queries, notes, navigation, memory save, read-only reports | Auto-commit; short spoken acknowledgment. No card required. |
| 1 | Customer create/update, stock add/adjust, bill start/add/finalize, payment, return/credit note, supplier purchase, expense | Spoken readback of every material field; voice yes; optional card. |
| 2 | Void, delete, refund, payment void, stock write-off | Target echo (“Ramesh ka ₹500 payment void karna hai — haan?”); explicit yes; audit; undo window. |

No money, stock or destructive write auto-commits. This is an invariant.

### Readback

Read aloud, every time, for Tier 1/2:

- Customer name and phone (if the action involves a customer).
- Item names, quantities, units, rates, line totals.
- Subtotal, tax, total, amount due/advance.
- The invoice/payment number after commit.
- The target record for a destructive action.

Amounts are spoken in words and digits (“chhah sau rupaye — 600”). Names are spoken as heard, in the owner’s language; no silent transliteration. The card is optional; the voice is authoritative for confirmation.

### Gate

- Keep the Gemini Decisions gate and the 0.90/0.20 thresholds.
- If the gate is unavailable, require a second explicit yes after the readback; never commit on ambiguity.
- The model cannot open or skip the gate.
- Entity ambiguity uses persisted candidates; “first one” resolves against the stored list, not a new model guess.

### Audit and undo

- Write `audit_log` on every invoice, payment, void, delete and update in Phase 0. Stock-add, customer-create and note audit rows land in Phase 1, before the autonomy expansion.
- Audit fields: business, user, turn, action, target, before/after summary, amount, request id, timestamp.
- Undo: “undo” within 30 s creates a reversing entry for the last bill or payment (never a delete); the audit shows both. Phase 0 returns a spoken “not reversible” for other actions; stock/customer/expense undo arrives with those modules.
- Invoice idempotency: the committer must use the request’s idempotency key, not a new one.
- A duplicate confirm returns the original result.

### GST

- `IntraState = sellerState == buyerState`; `PlaceOfSupply` from the buyer (walk-in defaults to the seller).
- Capture seller state/GSTIN and buyer state/GSTIN when GST is enabled.
- Correct CGST/SGST vs IGST; retain the existing round-off and amount-in-words.
- No HSN/SAC, cess, e-invoice or GSTR in this design.

---

## 10. Language layer

### Scope

Seven languages: `en`, `hi`, `mr`, `gu`, `ta`, `te`, `bn`. Hinglish remains an additional code-mix mode on top of Hindi/English; it is a `voice_language`/copy mode, not a separate language count. UI copy for Hinglish uses the Hindi/English mix deck.

Per business:

- `ui_language`: the labels and screen copy.
- `voice_language`: the STT/TTS default. In v1 this is per business because the owner is the only user; it becomes per-user when staff roles arrive.
- A per-turn override (“Marathi mein bolo”) updates `voice_language` for the session.

### Speech

- STT: Sarvam language codes per locale; code-mix where appropriate.
- TTS: one Bulbul voice per language; define a voice map and test each on a mid-range Android.
- Scripts: Devanagari, Gujarati, Tamil, Telugu, Bengali; the LLM may return mixed scripts. Names are stored as heard and rendered per UI language (no silent transliteration).
- UPI, phone and GSTIN remain Latin/digits; the UPI step forces English STT.

### LLM and locale

- The system prompt, tool descriptions and readback templates are locale-aware.
- Tool arguments stay canonical (English ids, integer paise, ISO dates); the model must not translate names or ids.
- A locale formatter handles numbers (lakh/crore), units (kilo, quintal, dozen), currency, dates and confirmation phrases.
- If a language fails, the agent says so and offers Hindi/English; it never silently switches.
- The model must not invent a translation of a shop or customer name.

### UI copy

- The whole workspace, not just onboarding: navigation, empty states, errors, voice status, confirmations.
- No hardcoded English strings in components; use the translation dictionary.
- `lang` on the document follows the UI language.

### Evaluation

- 20–30 recorded clips per language covering customer, stock, bill, payment, query, confirmation and a noisy sample.
- Metrics: WER, intent accuracy, slot accuracy, confirmation accuracy, first-audio latency.
- A native speaker reviews the readback and the confirmations.
- Language rollout order: Hindi/English/Hinglish first (existing), then Marathi and Gujarati, then Tamil and Telugu, then Bengali. The order can change with the pilot geography.

---

## 11. Domain coverage and data model

### Existing

Customers, items, stock movements, invoices, payments, ledger, notes, queries, demo.

### Add for v1 retail

- **Update customer:** name, phone, address, GSTIN, state code.
- **Update item:** name, unit, pack, cost/sell price, GST rate, low-stock threshold, aliases.
- **Returns / credit notes:** a return against an invoice or a walk-in; lines, reason, stock restoration, ledger credit, print/QR; idempotent; audited. Decide whether a return is a credit note or a void+reissue; default: credit note linked to the original, no mutation of the issued invoice.
- **Suppliers and purchases:** supplier record, purchase bill, purchase lines, payables, stock-in movement, supplier ledger; idempotent.
- **Expenses:** category, amount, mode, note, date; no stock effect.
- **Reminders / outbound:** WhatsApp/SMS invoice send and payment reminder; an outbox with status; no payment gateway. This may be phase 3.
- **Reports:** per-item sales, daily cash, GST summary, payables, receivables; voice queries and a screen export.
- **CSV import (fast-follow):** customers, items, opening balances/stock; preview and validation.

### Data changes

- `businesses`: `voice_language` extended to the seven locales; `state_code`, `gstin`; no new tenant model.
- `customers`: `gstin`, `state_code`, `whatsapp_opt_in`.
- `items`: `aliases`, `pack_size`, `pack_label`; no HSN.
- `invoices`: `intra_state`, `place_of_supply`, `seller_state`, `buyer_state`; honor `idempotency_key`.
- `credit_notes` / `returns`: original invoice, lines, reason, totals, stock/ledger reversal, status, idempotency.
- `suppliers`, `purchases`, `purchase_lines`, `payables`, `expenses`.
- `reminders` / `outbox`.
- `audit_log`: write every mutation.
- Indexes: unique idempotency per business, supplier name, purchase number, credit-note number; audit lookup by business/time.
- Transactions: every write that affects stock/ledger/customer balance stays in one Mongo transaction; the composite bill+payment compensation remains.

### Migration

- No destructive migration. Add fields with defaults; backfill `intra_state` for existing invoices only if a reliable seller/buyer state exists; otherwise leave historical invoices as-is and correct only new ones. Document the choice.

---

## 12. Cost model for ₹499/month

Assume a target of < ₹120/month of provider cost per active business, leaving room for support and margin. At ~1,000 turns/month, that is < ₹0.12/turn.

- **Local gate:** no cloud cost for silence or shop noise. Only speech segments reach Sarvam.
- **STT:** Sarvam per-minute; push-to-talk and VAD gating cut minutes. Measure the median utterance length.
- **LLM:** cheap routing model for single-tool/simple turns; premium only for multi-step/ambiguous; prompt caching; per-turn token cap; no unbounded ReAct.
- **TTS:** clause streaming; cache common acknowledgements/questions; reuse the pool; avoid synthesizing text the owner does not need.
- **Gate:** ~$0.000026/gate; negligible, but cap.
- **Quota:** fair use, e.g., 1,500 turns/month; overage prompts a top-up or a typed fallback. The exact number is a billing decision; the system must enforce it.
- **Metrics:** per-turn and per-business cost estimate; a dashboard; a hard cap that degrades to text rather than overspending.
- **Routing policy:** measure intent confidence; if the cheap model is uncertain, escalate to premium; cache the result for repeated phrasings.

The builder must measure actual provider prices and update this model before launch; the design fixes the structure, not the final rate card.

---

## 13. Failure and recovery

| Failure | Behavior |
|---|---|
| Wake word false accept | Show the mic state; require a command; if the transcript is not a command, cancel with a short “phir se boliye” and no cloud cost beyond the short STT. |
| VAD misses | Push-to-talk fallback; visible button. |
| STT dial failure | Retry once; if it fails, speak/ask to type; never hang. |
| STT dies mid-session | Surface a retryable error, redial, resume the turn within its TTL. |
| LLM timeout | Cheap model fallback; then a clarification; never a half-written record. |
| TTS failure | Speak nothing, show the readback text; do not block a committed write. |
| Network drop | Client backoff, flush playback, resume the turn; the audio captured during the drop is lost. |
| Redis down | In-process turn state for the connection; idempotency falls back to the Mongo unique index. |
| Mongo down | Retryable error; no partial write. |
| Gate unavailable | Second explicit yes after the readback; never auto-commit. |
| Provider outage | Speech or brain degraded mode; typed path remains; badge the state. |
| Browser backgrounded | Pause capture, show “return to the tab”; the conversation window expires. |

Guiding rule: a provider outage may reduce quality or language coverage; it must never lose a committed transaction or block a write.

---

## 14. Security and privacy

- No audio retention. Raw audio exists in memory/streams only; no S3, no recordings.
- Transcripts: keep the last turns in Redis for the session; do not persist raw transcripts beyond the session. Audit stores structured actions and readbacks, not full conversations.
- DPDP notice: name Sarvam, Groq and Gemini as processors; state purpose, retention and the mic behavior; offer a mute and a visible indicator.
- Wake word runs locally; no audio is sent before it.
- Tenant isolation: every tool/commit is scoped by the authenticated business; cross-tenant tests remain.
- Prompt injection: transcripts are data; the system prompt says so; the tool layer validates every argument; the model cannot write directly.
- Auth: current email/password, 7-day JWT, HttpOnly cookie, CSRF/origin checks. No OTP in v1; document the recovery limitation.
- Rate limits: per business turns/minute, per-user sessions, per-business monthly quota. The existing auth rate limits stay.
- Audit: every write has an actor, turn, target, amount and timestamp.

---

## 15. Observability and evaluation

### Per-turn metrics

- Wake-to-cloud open, speech start, first partial, final, LLM first token, first audio, total.
- Tool steps, gate latency, commit latency, TTS first byte.
- Wake word false accept/reject (from labeled samples), barge-in success, cancelled turns.
- Cost estimate per turn and per business.

### Dashboards and alerts

- p50/p95 first audio by language and model.
- Error rate by provider/stage.
- Duplicate-commit attempts (must be zero successful duplicates).
- Quota burn and cost per active business.
- STT reconnect rate, TTS pool exhaustion, gate failures.

### Tests

- **Unit:** adaptive VAD gate, wake-word state, turn protocol, stale-frame rejection, risk tiers, readback formatting, locale formatting, idempotency, GST intra/inter, audit, undo.
- **Integration:** gateway with fake Sarvam sockets; DB scenarios with Mongo; duplicate commit; credit note; supplier purchase; expense.
- **Browser:** fake mic/WAV; wake word; always-live; push-to-talk; barge-in; noise clip; seven-language smoke; no TTS in onboarding; pause/resume.
- **Language eval:** recorded clips per locale; WER, intent, slots, confirmation; native review.
- **Load/cost:** concurrent sessions; per-turn cost; quota enforcement.
- **Acceptance:** a three-turn bill and payment complete without a screen; a duplicate confirm creates one record; a GST invoice is correct intra-state; a return restores stock and ledger.

---

## 16. Delivery phases

### Phase 0 — correctness and the turn boundary (1–2 weeks)

- Honor invoice idempotency; add a regression test.
- Write the audit log on commit/void/delete/update.
- Add undo for the last bill or payment (reversing entry, 30 s).
- Fix GST `IntraState` and place of supply; add tests.
- Add update-customer/update-item tools and tests.
- Remove or implement Finalize/Cancel; they must not be dead.
- Propagate the language choice to STT/TTS (at least en/hi/hinglish).
- Mid-session STT recovery; per-turn first-audio metrics.
- Keep the current interaction; push-to-talk can be added behind a flag.

**Exit:** no duplicate invoice on retry; every write auditable; GST correct; update paths exist; the language selector changes the voice; p95 measured.

### Phase 1 — always-live and streaming (4–6 weeks)

- AudioWorklet continuous capture, pre-roll, adaptive VAD, wake word, push-to-talk fallback.
- Turn protocol (`wake`, `speech_start`, `end_of_turn`, `cancel`, `barge_in`, `turn_id`).
- Gateway language-aware STT dial and re-dial; reduced final gap.
- Streaming responder and clause-level TTS; templated filler.
- Voice-complete readback; risk tiers; voice confirmation.
- Optional card; no required tap.
- Metrics and feature flags.
- Start in Hindi/English/Hinglish; other languages after Phase 2.

**Exit:** a three-turn bill/payment/query completes without looking at the screen; p95 first audio < 1.5 s on a mid-range Android in a quiet room; push-to-talk works in noise.

### Phase 2 — language layer (6–8 weeks)

- Locale formatter; STT/TTS voices; UI copy; tool prompts; readback.
- Marathi, Gujarati, Tamil, Telugu, Bengali; eval clips and native review.
- Per-turn language override; no silent switching.
- Language-specific onboarding and error copy.

**Exit:** each of the six languages completes a customer, stock, bill and payment flow with native-reviewed readbacks; WER/intent/slot gates met.

### Phase 3 — retail coverage (6–8 weeks)

- Returns/credit notes; suppliers/purchases/payables; expenses; reminders/WhatsApp; reports.
- CSV import fast-follow.
- Update tools and audit/undo for the new actions.
- Cost review; quota.

**Exit:** a real shop can migrate a small CSV, run a return, record a supplier purchase and an expense, and see the correct ledger/payables.

### Phase 4 — scale and later

- Per-business quotas and hard cost caps.
- Provider fallback; PWA/offline queue; background wake word/native shell.
- Owner voice verification if the wake word is too permissive.
- Staff roles, phone OTP, paper import, e-invoice/HSN if the market demands.

---

## 17. Risks and open questions

### Risks

- Browser tab suspension and battery drain undermine “always-live”; push-to-talk is the fallback, PWA/native is the fix.
- Wake word false accepts in a shop with customers; voice ID is the later fix.
- Six languages multiply STT/TTS quality, UI copy and evaluation; Sarvam coverage and voice quality must be tested per language.
- Groq tool-calling quality in Marathi/Tamil/Telugu/Bengali; the canonical tool arguments help, but eval is required.
- ₹499/month may not support premium models on every turn; routing/quota is load-bearing.
- No import means setup friction; CSV import should not slip too far.
- Returns and supplier purchases add accounting complexity; the ledger invariants must be extended carefully.
- No audio retention limits debugging; structured metrics and consented eval recordings are the substitute.

### Open questions for the builder/user

- Wake word engine: openWakeWord vs Porcupine; custom model training.
- Owner voice verification: phase 4 or earlier if false accepts are high.
- Returns: credit note vs void+reissue; default credit note.
- Supplier/purchase model: single supplier ledger vs full payables.
- Reminder channel: WhatsApp BSP vs SMS; no payment gateway in v1.
- Exact ₹499 quota and overage policy.
- Language rollout order and pilot geography.
- GST state capture: required at first GST bill or during onboarding.

---

## 18. What is left to the builder

- Exact VAD thresholds, pre-roll, wake-word threshold and false-accept targets from recorded shop audio.
- Wake-word engine/model choice and training data.
- The turn-protocol package and state machine; the full frame schema and error codes.
- Streaming responder interface and the model-routing policy.
- Tool schemas, data-model migrations, indexes and transaction boundaries for returns, suppliers, purchases and expenses.
- Locale formatter and the translation dictionary; per-language voice map.
- Readback templates and confirmation copy per language.
- Quota numbers and provider price model.
- The eval corpus and native-speaker review process.
- The feature-flag rollout and backout plan.

---

## 19. Approval

This document is the design, not the implementation plan. After it is approved, the next step is a written implementation plan that breaks the phases into packages, tests and milestones. No product code changes until that plan is approved.
