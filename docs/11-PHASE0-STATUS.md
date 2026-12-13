# Phase 0 status — conversational voice layer

Date: 2026-12-09 · See [ADR 0011](adr/0011-conversational-voice-layer.md) and
[ADR 0012](adr/0012-sarvam-only-speech.md).

Phase 0 proves the risky parts of the conversational architecture before any of it is wired into the
product. The old voice path is still the one serving traffic; the accounting core is untouched.

## Delivered

| Piece | Path | State |
|---|---|---|
| Turn sequence, CAS store (Redis + in-memory), snapshot/rollback | `api/internal/voice` | done, tested |
| Echo gate (mute while speaking + ring-out tail) | `api/internal/voice/echo.go` | done, tested |
| Decisions gate client + pure threshold logic | `api/internal/ai/decisions.go` | done, live-tested |
| Gemini embeddings + cosine + vector packing | `api/internal/ai/embeddings.go` | done |
| Phase 0 harness | `api/cmd/phase0` | working |
| Eval recorder + 20 recorded clips + scorer | `scripts/recorder`, `eval/`, `api/cmd/evalvoice` | done, 20/20 scored |
| Sarvam-only speech stack | `api/internal/stt`, `api/internal/ai/providers.go` | done |
| Realtime STT client (`saaras:v4`) | `api/internal/stt/sarvam_live.go` | done, live-tested |
| Streaming TTS client (`bulbul:v4-flash`) | `api/internal/tts/sarvam.go` | done, live-tested |

`make phase0` runs the harness; `make recorder` serves the recorder.

## Verified live

**Decisions gate** — real calls, 355–416 ms, 259 input tokens, **0 output tokens** (≈$0.000026/gate):

| Owner said | Outcome | Confidence |
|---|---|---|
| "haanji kar do" | commit | 0.996 |
| "ha ha theek hai" | commit | 0.997 |
| "ok boss chal jao" | commit | 0.982 |
| "nahi ruko mat karo" | reject | 0.995 |
| "nahi tees packet karo" | modify | 0.988 |
| "aaj kitni sale hui" | unrelated | 0.832 |
| "haan ise delete kar do" (noul) | commit | yes 0.962 |
| "Shyam ka bill" vs `Shyam,Sham,Shyama` | entity = Shyam | 0.883 |
| "hmm" / "haan par nahi" / "ek minute" | disambiguate | below threshold or no margin |

**Sarvam, on the 20 recorded shop clips** (`make evalvoice`):

| Metric | Result | Gate |
|---|---|---|
| Clips transcribed | 20 / 20 | 20 |
| Names (customer, item, mode, period) | 28 / 28 (100%) | ≥ 90% |
| Numbers incl. `dedh`, `sawa sau`, `dhai sau`, `paune do` | 21 / 21 (100%) | 100% |
| Confirmation gate | 3 / 3 | 3 / 3 |
| STT latency | 251 / 344 / 504 / 766 ms (min/median/p90/max) | median ≤ 800 ms |

`saarika:v2` is retired and returns a deprecation error; the client uses `saaras:v4`. The API's model
list exposes `saaras:v3-realtime`, the streaming model the conversational path will use.

What the clips taught us:

* **Sarvam answers in Devanagari even for Hinglish.** "bees packet biscuits" arrives as
  "20 पैकेट बिस्किट्स". Nothing downstream may assume Latin script or ASCII digits.
* **Short phrases can be mis-detected as Punjabi.** `conf-01` ("haanji kar do") came back in
  Gurmukhi. The Decisions gate still returned `commit` at 0.996 because it reads meaning, not
  spelling — the clearest evidence yet that a keyword list would have failed here.
* **Names stay ambiguous.** "Shyam" is transcribed as "शाम" (evening). Phonetic resolution against
  the business's customer list is still required; a transcript is not an identity.
* **Numbers survive, including mixed scripts.** `num-03` arrives as "पौने 2 किलो", and the
  normaliser resolves it to 1.75 kg.
* **Batch latency is variable.** One turn took 1.5 s during an earlier run; the median is stable.
  This is why the conversational path needs streaming rather than a longer timeout.

**Turn safety** — barge-in claims the session, stale writes are rejected, stale rollbacks are
refused, a cancelled turn can restore its snapshot, a completed turn cannot be rolled back once a
newer turn owns the session.

## Live socket verification

**STT — `wss://api.sarvam.ai/speech-to-text-realtime/ws`**

`make sarvam` streams a real clip through the socket. On `bill-01.wav` (9.7 s):

```
final    शाम का bill बनाओ, 20 पैकेट biscuits. ₹30 पैकेट।
latency  902 ms after the last frame, 15 partials
```

The protocol is not what the model card implies, and four things had to be handled:

* **Config is in the query string**, not a first message: `model`, `mode`, `stream_type`,
  `endpointing`, `encoding`, `sample_rate`, `language_code`, and `keyterms` as a **JSON array**
  (`keyterms=["gehu","chawal"]`), not a comma list. Audio goes up as JSON
  `{"event":"audio_input","audio":"<base64>"}`, capped at 16,000 bytes per frame in `fast` mode.
* **There is no `vad_signals` parameter.** `endpointing=vad` (the default) is what produces
  `vad.speech_start` / `vad.speech_end`.
* **Keyterms cannot be refreshed with `config.update`.** The update schema accepts `language_code`,
  `prompt`, `mode`, `stream_type`, `endpointing` and the VAD knobs only. Live vocabulary refresh
  means reconnecting (or updating `prompt`, a free-text context hint).
* **A turn is not one final.** VAD closes an utterance at every pause longer than
  `silence_duration_ms`, so one spoken turn yields several `transcript.final` events. `Finish`
  collects them across a 900 ms gap and joins them.
* Two silent failure modes found and fixed: audio must not be sent before `session.begin`; and
  `language_confidence` arrives as a number or a string, and a strict field was silently dropping
  entire final transcripts.

**TTS — `wss://api.sarvam.ai/text-to-speech/ws?model=bulbul:v4-flash`**

```
dial     184ms
first    first audio 148ms · 2.48s of speech
reuse    first audio 102ms · 1.93s of speech
```

* v4 persona speakers work (`simran_en_customer`); the v3 short names are rejected.
* **Flush-and-reuse works**: a second sentence on the same socket starts audio in 102 ms. No
  reconnect is needed between replies.
* There is **no cancel frame**. Barge-in therefore means closing the socket and reopening it, or
  swapping to a pre-dialled spare, which is what the gateway will do.
* Default codec is `mp3`; the client asks for `linear16` so the browser can play PCM directly.
* Round trip confirms intelligibility: the synthesized audio transcribes back as
  "नमस्ते, आपका बिल तैयार है। ठीक है, अगला आइटम बोलिए।"

The streaming path is wired but **off by default** (`SARVAM_STREAMING=false`) so the deterministic
turn machine keeps its batch transcript until Phase 1 replaces it.

## Phase 1 — full-duplex gateway

Behind `SARVAM_STREAMING=true`. With the flag off the deterministic turn machine
still serves `/ws/voice`, unchanged.

```
client PCM ─► echo gate ─► Sarvam realtime STT ─► finals ─► gap collector
                                                              │
                                                    Responder (Groq in Phase 2)
                                                              │
client playback ◄─ audio frames ◄─ bulbul TTS ◄─ sentences ───┘
```

**Frame contract** (JSON text; audio is base64 PCM16 at 16 kHz, max 8 KB per frame):

| Direction | Frame | Meaning |
|---|---|---|
| → server | binary | microphone PCM16, 100 ms chunks |
| → server | `{"type":"text","text":…}` | typed turn, same pipeline |
| → server | `{"type":"barge_in"}` | client VAD heard the owner; interrupt |
| ← client | `{"type":"ready","session_id","tts_sample_rate"}` | session accepted |
| ← client | `{"type":"partial","text","turn_seq"}` | interim transcript |
| ← client | `{"type":"final","text","turn_seq"}` | finalized segment |
| ← client | `{"type":"speaking"}` / `{"type":"idle"}` | reply started / finished |
| ← client | `{"type":"audio","turn_seq","sentence_index","sample_rate","audio"}` | play this |
| ← client | `{"type":"flush_audio","turn_seq"}` | stop playback now |
| ← client | `{"type":"interrupted","turn_seq"}` | turn cancelled |
| ← client | `{"type":"error","code","message"}` | user-safe failure |

**Barge-in sequence:** `flush_audio` → cancel the turn context → roll the draft
back to its `Base` → close the speaking TTS socket → promote the pre-dialled
spare → dial a fresh spare in the background. An interrupted socket is reported
as a cancellation, never as an error card.

**Echo gate vs barge-in.** Dropping every mic frame during playback also blocks
the owner from interrupting, so the two paths are explicit:

* `VOICE_ECHO_GATE=true` (default): mic frames are dropped while audio is queued
  plus the 250 ms tail; the browser's VAD sends `barge_in`, which is a JSON
  control frame and is never gated.
* `VOICE_ECHO_GATE=false`: for hardware with solid AEC. The mic stays open and
  the server's own `vad.speech_start` triggers the interrupt.

**Verified end to end.** `TestGatewayFullDuplexAndBargeIn` runs the real gateway
against fake Sarvam sockets and a real client: transcript → audio → barge-in →
flush → no stale frames → turn 2 on the promoted socket → spare refilled.
`TestGatewayServerVADBargeIn` covers the AEC path. `make converse` repeats the
loop against the live vendor APIs:

```
streamed 6.5s of audio in 6.7s
final    रमेश के लिए 5 kg चावल और 2 L तेल का bill.
audio    first frame 6.84s after streaming began   (≈120 ms after the final)
barge    flush_audio turn_seq=1
barge    PASS — no stale frames after the flush
```

Two framing bugs were found by that live run and fixed: a single synthesis chunk
could exceed a client's read limit (now split into 8 KB frames), and barge-in was
surfacing `TTS_FAILED` because the reply ran on a context the cancellation could
not reach.

## Phase 2 — tools, verifier, brain

Behind the same flag. Draft-only tools, a deterministic verifier, the Groq ReAct
loop, and the Go-owned confirmation gate.

| Piece | Path | Verified by |
|---|---|---|
| Number canonicalisation, transcript checks, Hindi amounts | `internal/verifier` | unit tests |
| Draft-only tool registry + auto-open gate | `internal/tools` | brain scenarios |
| Read-only CRM adapter | `internal/tools/crm_repo.go` | DB scenarios |
| Groq tool-calling client | `internal/brain/groq.go` | live smoke |
| ReAct brain: gate → tools → commit | `internal/brain` | scenarios |
| Destructive gate (invoice void) | `internal/brain`, `internal/tools` | DB scenarios |
| Invoice builder / committer | `internal/commit` | unit + DB scenarios |

**DB-backed scenarios** (`make db-scenarios`) run inside the API container because
Mongo publishes no host port:

```
--- PASS: TestInvoiceCommitPersistsEverything
--- PASS: TestVoidRequiresDestructiveGateAndReverses
--- PASS: TestUnspokenNumberNeverReachesTheLedger
```

They assert the persisted record, not the wording: invoice total ₹600 for 20 × ₹30,
one `sale` movement, one `debit` of ₹600, a second "haan" producing **no** second
invoice; a rejected destructive gate leaving the bill intact; an accepted one
setting `status=void`, restoring stock to 100, writing a `void_reversal` stock
movement and a `credit` ledger entry with `reason=void_reversal`, and **keeping the
original document**.

**Live Groq smoke** (`make brain-smoke`) found two real integration quirks on the
first run:

* An empty `required` array was marshalled as JSON `null`, which Groq rejects
  against the 2020-12 metaschema (`get_low_stock`). Fixed in the schema builder.
* The configured `qwen/qwen3.8-27b` emitted a legacy `<function=...>` tool call
  with a missing property, and Groq rejected it with `tool_use_failed`. Tool-call
  serialisation is model-specific; the model has to be chosen for it, not assumed.
* `llama-3.3-70b-versatile`, the model named in the plan, is **not in this
  account's model list**; `openai/gpt-oss-120b` and `qwen/qwen3.8-27b` are.
* With `openai/gpt-oss-120b` the walkthrough completes. It also exposed a
  self-deadlock: `start_bill` called `turn.BusinessID()` inside the draft
  mutation, which already holds the turn lock. Fixed.

Live walkthrough, four turns, real Groq and real MongoDB:

```
turn 1  "Shyam ka bill banao"                    → start_bill(Shyam)
turn 2  "bees packet biscuits, tees rupaye packet" → add_bill_item(biscuits, 20, packet, 3000)
turn 3  "bas, pakka karo"                        → finalize_bill → gate opens
turn 4  "haan kar do"                            → gate accept → commit
ack     "Shyam का बिल, छह सौ रुपये — 600 रुपये, सेव हो गया। VF/2026-27/0001"
result  invoices=1, total 60000, one sale movement
```

## Phase 2C — entity resolution

The matcher is now a shared package, `internal/match`, used by both the legacy
turn machine and the tool layer:

* `../httpapi/match.go` keeps its function names but delegates, so there is one
  implementation of the phonetic skeleton rather than two.
* `RepoCRM` ranks names by exact → prefix → phonetic and returns up to 5
  candidates. It never picks.
* When 2–5 candidates come back, the registry asks the `EntityGate` (the
  Decisions `choice` gate) to pick using the conversation. If the gate is unsure,
  the candidates go back to the model to ask verbally. Go never chooses by edit
  distance.

One safety tightening: phonetic closeness now requires the **same initial
consonant**. The old one-edit rule matched `tel` (oil) with `dal` (lentils), which
would have been a wrong item on a bill. `Shyam`/`Sham`/`Shyama` and
`gehu`/`gheeun` still match.

Tests: `TestAmbiguousCustomerIsResolvedByTheGate`,
`TestAmbiguousCustomerWithoutGateAsks`, `TestExactCustomerSkipsTheGate`, plus the
matcher's own tables.

## Phase 2C — payments

**FIFO allocation is now a pure package**, `internal/payments.Allocate`, and the
legacy HTTP path delegates to it, so the two paths cannot diverge. Eleven table
tests cover partial and exact settlement, three bills oldest-first, a deterministic
tie-break on invoice number, overpayment into advance, zero/negative amounts,
paid and void skips, and the conservation invariant `allocated + advance +
uninvoiced == amount`.

Two things worth recording:

* The signature is `Allocate(amount, customerBalance, invoices)`. The balance is
  required because the product distinguishes an **uninvoiced debit** from an
  **advance** by whether the customer's balance goes negative — not by what could
  not be matched to a bill.
* The invariant test found a latent double-count: with a customer already in
  credit, the old formula derived the advance from the resulting balance, so
  credit they already held was counted again as new advance. Advance is now
  clamped to the unallocated part of the receipt. For customers not already in
  credit the result is unchanged.

**`record_payment_draft`** freezes the allocation in the draft, opens its gate
immediately, and commits through `repo.CreatePayment` via the committer. The
receipt amount is verified against what the owner said, exactly like a bill line.

`make db-scenarios` now covers it:

```
--- PASS: TestPaymentFIFOAndIdempotency
```

Three unpaid bills (₹100/₹200/₹300); a ₹250 receipt allocates ₹100 to the oldest
and ₹150 to the next; statuses become `paid` and `partial`; two `credit` ledger
entries sum to exactly ₹250; a second "haan" creates no second payment.

### Composite bill + payment

`bill_with_payment_draft` confirms a bill and a receipt together. A single Mongo
transaction cannot span `CreateInvoice` and `CreatePayment` without new repository
code, so the composite **compensates**: the invoice is written first, the payment
second, and if the payment fails the invoice is voided immediately, which reverses
its stock and ledger entries. The store never keeps a bill whose payment was lost.

The FIFO rule falls out of ordering rather than special-casing: the invoice is
written first, then all of the customer's open bills are read (the new one sorts
last by `issued_at`), and `payments.Allocate` runs over them. Existing dues are
paid oldest-first, then the new bill takes the remainder.

Both halves are verified against `Draft.Said` before anything is written: the line
quantities and prices by `verifier.CheckBill`, the receipt by `Contains`.

```
--- PASS: TestCompositeBillWithPayment
```

20 biscuits at ₹30 plus ₹500 received: invoice ₹600, payment ₹500 allocated to
that invoice, status `partial`, stock 80, one ₹600 debit, one ₹500 credit, and a
second "haan" creating neither a second invoice nor a second payment.

### Voiding a receipt

`void_payment_draft` uses the destructive gate (its own yes/no, naming customer and
amount) and delegates to `repo.VoidPayment`, which restores each affected invoice's
`paid_paise` and status and writes a `debit` with `reason=payment_void`.

```
--- PASS: TestVoidPaymentRestoresInvoiceAndIsIdempotent
```

Rejected gate: payment, invoice and ledger untouched. Accepted: payment marked
void, invoice back to `0/unpaid`, exactly one ₹500 `payment_void` debit, and a
second attempt refuses because the receipt no longer qualifies.

The composite's compensating reversal is no longer silent: if the payment fails
and the invoice cannot be voided, the committer returns
`brain.ErrBillWithoutPayment` and the owner is told the bill is on the books.

### Deleting customers and items

Both use the destructive gate and refuse to erase history:

* `delete_customer_draft` → `Committer.DeleteCustomer`. The repository's delete has
  no guard of its own, so the history check is explicit: bills, payments or ledger
  entries block it with a spoken reason.
* `delete_item_draft` → `repo.DeleteItem`, whose `ErrItemHasHistory` is translated
  into the same kind of spoken reason.

```
--- PASS: TestDeleteCustomerCleanAndGuarded
--- PASS: TestDeleteCustomerWithHistoryIsBlocked
--- PASS: TestDeleteItemCleanAndGuarded
```

Rejected gate: record untouched. Accepted: clean record removed. With history:
blocked, record kept, and the owner hears why ("बिल या पेमेंट हैं" / "बिक्री हैं").

### Adding stock

`add_stock_draft` opens its gate immediately, verifies the quantity against the
owner's words, and writes one `purchase` movement through `repo.ApplyMovement`
(or `opening` when the owner says so).

```
--- PASS: TestAddStockPersistsAndIsIdempotent
--- PASS: TestAddStockRejectsUnspokenQuantity
```

100 + 20 packets → 120, one movement; double "haan" → still 120 and one movement.
A quantity the owner never said moves nothing.

### Creating a customer

`create_customer_draft` opens its gate immediately, refuses a name that already
resolves exactly, and writes through `repo.CreateCustomer` with the phone
normalised to digits. The unique-phone index is the last line of defence.

```
--- PASS: TestCreateCustomerPersistsAndIsIdempotent
--- PASS: TestCreateCustomerRejectedWritesNothing
```

Written once under the session's business, double "haan" creating nothing new;
a rejected draft writing nothing.

Not yet wired: the gateway vocabulary hook (`OnVocabAdded`). It belongs to the
gateway, not the tool: new keyterms cannot be pushed mid-session, so the hook
updates the Sarvam `prompt` hint instead, and it needs a small addition to
`SessionInfo`/`Gateway`.

### Notes

`create_note` is the deliberate exception: a plain note has no money or stock
consequence, so it opens no gate. The tool only prepares the draft
(`Kind="note"`); the brain commits it through the committer after the tool loop,
which keeps the tool layer unable to reach the database.

```
--- PASS: TestCreateNoteWritesWithoutGate
```

The note is written immediately, scoped to the session's business, marked
`created_via=voice`, and no gate ever opens.

### Read and analytics tools

Five tools, each a thin adapter over the helpers the HTTP layer already uses:
`get_customer_ledger` (`repo.Statement`), `get_sales_summary`
(`repo.SalesSummary`), `get_pending_receivables` / `get_top_customers`
(customer balances), and `get_invoice` (business-scoped number lookup).

```
--- PASS: TestCrossTenantReadsAreIsolated
```

Two businesses seeded in one database. Business A's session sees only its own
₹10 bill and ₹10 ledger entry: no B customer in receivables or top customers, no
B total in the sales summary, and **B's exact invoice number resolves to
"not found"** while A's own number resolves. Every read completed in under 200 ms.

### Vocabulary hook

`Turn.SetVocabHook` lets a session react to a newly committed customer without
the brain knowing anything about the gateway. The gateway's hook pushes a Sarvam
`config.update` prompt hint, because keyterms are connection-scoped.

```
--- PASS: TestVocabHookFiresOnCommitOnly
```

Fires once with the new name on commit, and never on a rejected draft.

## Phase 3 — memory engine (started)

The bounded context assembler is in, because every other part of Phase 3 feeds it.
`internal/memory` enforces the caps in one place:

| Cap | Value |
|---|---|
| Working turns (Tier 1) | 8, newest kept, older dropped |
| Facts injected (Tier 2) | 5, strongest first, score ≥ 0.55 |
| Fact block | 300 tokens (≈4 chars/token ceiling) |
| Session summaries (Tier 3) | 150 tokens |

Memories are rendered inside an explicit `<business_context_only>` block that
states they never set a quantity, a price or a total — and the working window is
rendered separately, after the cacheable prefix, so it cannot break prompt caching
or grow the prompt.

Ten unit tests cover the caps, score filtering, token budget, label rendering, and
the empty case. One test failure was mine, not the code's: I mis-estimated the
token size of the fixture.

Still to build: the Mongo store and its in-memory cosine cache, the three tools
(`save_memory` with its own confirm, `search_memory`, `forget_memory`),
Go-generated Tier 3 summaries on session close, and the six DB scenarios.

Invariant 2.5 is already enforced structurally: `verifier.CheckBill` only reads
`Draft.Said`, so no injected memory can put a number into a bill.

### Tier 3 summaries (Go-generated)

`memory.Summarise` builds the session summary from the records Go actually
committed — bills, payments, stock movements, notes — so a summary can never
contain a number the ledger does not have.

```
2026-12-10: 2 bills (₹1,840), 1 payment (₹500 from Shyam).
```

Rules encoded in tests: `SessionActivity` with no records returns `""`, so an
empty session never pushes useful history out of the three-slot window; a payer is
named only when there is exactly one, so an amount can never be attributed to the
wrong customer; Indian digit grouping (1,84,000) is used because that is what a
shopkeeper reads.

### Semantic memory engine

`internal/memory.Engine` is interface-first: storage and embeddings are injected,
so ranking, caching and degradation are tested offline with a fake embedder.

* `Save` embeds, stores, and invalidates the business's cache. With no embedder, or
  a failed embedding, it returns `ErrNoEmbedding` and stores **nothing** — a zero
  vector would rank against every query.
* `Retrieve` ranks by cosine, filters below `MinScore`, caps the count, and returns
  `nil` on any embedding or storage failure. Memory is an enhancement; losing it
  never fails the turn.
* `Forget` deletes and invalidates immediately, so the next retrieval cannot
  resurrect a forgotten fact.
* The cache is keyed per business, so one shop can never score another's facts.

Ten engine tests plus the assembler and summary suites (24 passing in the package)
cover save/retrieve, unrelated facts staying out, forget invalidation, outage
degradation, loud save failure, business isolation, ordering and caps.

### Memory persistence

`memory.MongoStore` adds two collections to the existing database — `memories` and
`session_summaries` — both indexed and filtered by `business_id`. Vectors are
stored as little-endian float32 bytes, not JSON: 3 KB instead of 9 KB and no float
parsing on read.

```
--- PASS: TestMemoryStoreScopedAndIsolated
--- PASS: TestMemoryEngineOverMongo
```

Business A lists only its own fact and summary, the vector survives the round trip
so ranking stays meaningful, an empty summary is never stored, and a cross-tenant
delete through the wrong business id removes nothing. The engine over Mongo
retrieves A's fact for A and returns nothing for B.

### Saving a memory

`save_memory` is the one write whose gate exists purely for truthfulness: a
misheard sentence must be confirmed as heard.

* the tool only stages `Draft.Kind="memory"` with the fact **verbatim**
* the gate prompt quotes it exactly: `याद रख लूँ: "<fact>"?`
* only a Decisions accept stores it, through the engine

```
--- PASS: TestSaveMemoryRequiresConfirmation   (unit: verbatim, reject writes nothing)
--- PASS: TestMemoryConfirmationAndPoison       (DB)
```

The DB scenario also pins Invariant 2.5 as a regression: with a poisoned memory
("Biscuits ₹5 per packet") seeded and fetched, a bill whose ₹5 was never spoken in
`Draft.Said` commits **nothing**. Memory can inform the conversation; it has no
path into the ledger.

### Phase 3 wiring

* `search_memory` / `forget_memory` are registered; both are scoped to the session's
  business, and forgetting deletes then invalidates the cache immediately.
* `State.Recent` is appended **only** on turns that return normally. The `Reply`
  wrapper records the owner's words and the spoken answer after `respond` succeeds;
  a cancelled or failed turn never reaches it.
* The prompt is assembled as: static system prompt + tool schemas (cacheable) →
  session summaries → `<business_context_only>` facts → Tier 1 window → utterance.
* On close, the gateway builds `memory.SessionActivity` from the session's committed
  counters and writes the Go-generated summary through a **detached** 5-second
  context, so a cancelled WebSocket context cannot abort the write. An empty
  session writes nothing.

```
--- PASS: TestMemoryCrossSessionRecall
--- PASS: TestSessionCloseSummaryRoundTrip
--- PASS: TestMemoryForgetAndBudgetCaps
```

Cold-cache recall finds a confirmed fact in a fresh engine and injects it inside
the labelled block; the summary read back is the exact Go string with the committed
figures (₹600 bill, ₹500 from Shyam) and an empty session adds nothing; forgetting
removes the fact immediately; Tier 1 stays at 8 turns and Tier 2 at 5 facts.

**Phase 3 closed: `make check` green, `make db-scenarios` 21/21.**

## Open

1. **Re-record `query-04`.** The clip is 10.2 s and contains the line about three times
   ("2 5 कस्टमर … टॉप 5 कस्टमर … टॉप 5 कस्टमर"), so it measures repetition, not recognition. It is
   the only clip in the set that is bad data. Everything else is usable.
2. **Phase 1 gateway** — full-duplex wiring: mic frames into the realtime socket, `vad.speech_start`
   cancelling the speaking turn, TTS audio back to the client, and a pre-dialled spare TTS socket so
   barge-in does not pay the reconnect penalty.
   Still to pick: the v4 persona per locale (`hi-IN` vs `en-IN`) and whether the same persona can
   speak Hinglish naturally.
3. **Gate calibration** — thresholds are reasoned, not fitted. Three confirmation samples all
   agreed with the expected outcome; broaden the set (slang, counter noise, interruptions) before
   adjusting `CommitThreshold` / `MarginThreshold`.

## Phase 1 entry criteria

* Streaming STT returns a transcript with keyterms applied.
* `make evalvoice -strict` passes on a clean 20-clip set (one bad clip re-recorded).
* Gate thresholds confirmed or adjusted on a broader set of recorded accept/reject/modify samples.
