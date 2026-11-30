# Hardening and deployment

Version 1.0 · 2026-11-28 · the M6 record

---

## 1. Evaluation harness

`make eval` runs 50 hand-written utterances through the deterministic parser and fails on:

| Gate | Threshold | Result |
|---|---|---|
| Intent accuracy | ≥ 92% | **100% (50/50)** |
| Slot accuracy | ≥ 90% | **100% (106/106)** |
| Money errors | **0** | **0** |

The corpus (`eval/corpus.json`) covers customers, stock (Hindi numerals, fractions, quintal, dozen,
GST cues, ambiguity), invoice starts, payments, queries, confirm/deny and negatives. Twenty-one
cases are money-sensitive: any mismatch in quantity, unit, mode, rate or amount fails the build.

```bash
make eval
# corpus: 50 cases · money-sensitive: 21
# intent accuracy : 100.0% (50/50)
# slot accuracy   : 100.0% (106/106)
# money errors    : 0
# EVAL PASSED
```

This is a text-level harness. Audio-level WER and end-to-end task success need recorded clips; the
manifest and gates are defined in `docs/06-AI-PIPELINE.md`, and the clips are the next investment.

## 2. Latency

Every turn logs one structured line:

```json
{"msg":"turn","source":"voice","intent":"customer.create","parse_ms":1,"stt_ms":89,"total_ms":412,"session":"..."}
```

- `stt_ms` is also returned on the `transcript` event, so the UI can show it in diagnostics.
- `parse_ms` is the deterministic parser.
- `total_ms` is from `start` (or the typed utterance) to the decision.

Load test (`api/cmd/loadtest`, typed turns so STT is excluded):

```
connections: 50 · turns/conn: 5 · total turns: 250
elapsed: 66ms · failures: 0
p50: 4ms · p95: 23ms · p99: 27ms · max: 28ms
```

STT is deliberately serialised behind one recogniser mutex. At pilot scale that bounds CPU, and a
single 5-second utterance still costs ~89 ms. If throughput matters more than memory, run N API
instances or add a second recogniser per instance.

## 3. Error recovery

Two consecutive failures trigger the keyboard, not a third question:

1. First failure: re-ask with a different example, narrowed to the missing slot.
2. Second failure: the server sets `escalate: true`; the UI opens the type-in panel and **focuses
   the field**.
3. Any success resets the counter (Redis `fails:{user}:{session}`, 10-minute TTL).

Verified in the browser: two "hello" utterances open and focus the type-in panel; a subsequent
query succeeds without a reload.

The first two failures are announced with `aria-live`, so a screen-reader user hears the change.

## 4. Accessibility

| Check | Status |
|---|---|
| Body text ≥ 18 px, primary amounts 24–32 px | done |
| Tap targets ≥ 44 px, primary actions 56 px | done |
| Focus visible (3 px outline, offset) | done |
| Status announced (`role="status"`, `aria-live`) | done |
| Transcript/answer/clarify announced | done |
| Mic button labelled (`aria-label`) | done |
| Type-in input labelled, auto-focused on escalation | done |
| Errors never colour-only | done (glyph + text) |
| Reduced motion respected | done (`prefers-reduced-motion`) |
| Contrast | checked by eye; not yet machine-verified with axe |
| Screen-reader pass on Android TalkBack | **not done** — needs a real device |

## 5. Deployment

The stack is ready for the 4 vCPU VPS:

- Healthchecks on Mongo, Redis, API (`curl /healthz`) and web (`wget /`).
- `depends_on` uses `service_healthy` / `service_completed_successfully`, so nothing races.
- Per-service CPU and memory limits: api 2.5 / 3 GB (Parakeet is ~1.3 GB resident), web 0.5 /
  512 MB, mongo 1.0 / 1 GB, redis 0.25 / 128 MB.
- **MongoDB and Redis publish no host ports.** They live only on the Compose network; use
  `docker compose exec mongo mongosh` for debugging.
- **Startup is ~5.5 s** on this machine (mongo 20 ms, migrations 20 ms, Redis 3 ms, Parakeet
  load + warm-up ~4.5 s). The web UI boots independently and is available immediately. The API
  healthcheck is a subcommand of the server binary, so it does not depend on curl or wget, and the
  web service no longer waits for API health before booting. An earlier `depends_on:
  service_healthy` plus a curl-based check made a cold start look like a 90 s hang.
- **A remote STT key is validated at startup.** A 401/403 from Deepgram is logged and the API
  switches to local English instead of offering Hindi/Hinglish turns that cannot succeed. During a
  turn, any remote failure also falls back to the local model automatically.
- Caddy example in `deploy/Caddyfile.example` (two hostnames, auto-HTTPS).
- `scripts/backup.sh` — `mongodump` with 7-day retention, plus the restore command.
- `deploy/README.md` — proxy expectations, env, release checklist.

What remains for the actual deploy: run it on the VPS, put the proxy in front, and verify the mic
on a real Android phone over HTTPS. Those need the host, not the repo.

## 6. Known limitations

- The invoice PDF is a raster image rendered in the browser (ADR 0008); no server-side archive.
- No recorded-audio corpus yet, so accent WER is measured anecdotally. The local Parakeet model
  fixed the observed "Sham" failure and transcribes spoken phone digits reliably; a consented
  Indian-accent corpus is still the next measurement step.
- The Groq account used here exposes `qwen/qwen3.8-27b` and `openai/gpt-oss-*`, not the Llama
  models. The default is Qwen; if your account has different models, set `LLM_MODEL` and
  `LLM_REFINE_MODEL`.
- TTS is off by design; barge-in is therefore untested.
- Demo purge is blocked after any invoice exists, to avoid dangling item references.
- Payment receipts, reminders, refunds and credit notes are not in the MVP.
- iOS Safari is not a target.

---

## 7. Local end-to-end verification

Run on a **clean stack** (`docker compose down -v`, no `.env`, images rebuilt), in Chrome, against
the real API, Mongo, Redis, Parakeet and Groq. **16/16 checks passed**, including the microphone
path. A separate four-step voice-onboarding run (language → name → industry → UPI) and a Settings
save/switch test also passed.

| Check | What it proves |
|---|---|
| Health / readiness / modes | Mongo, Redis and STT up; Silent Mode and the active provider reported |
| Auth edges | 401 unauthorised, 401 wrong password, 409 duplicate, 422 missing consent, CORS 204 |
| UI onboarding | Signup, consent, voice-only first screen, no text input, dashboard |
| Voice onboarding | Spoken language, business name, industry and UPI; all four confirmed and saved |
| Real audio | Mic → VAD → WebSocket → Parakeet → Groq cleanup → proposal → confirmed customer |
| Settings | Business, phone, GST, GSTIN, state, UPI, TTS saved; Hindi UI switch |
| Stock | Purchase, per-kg vs total clarification, total mode, adjustment, GST rate |
| Invoice | Two lines, GST split, number, PDF, QR, void, stock restored |
| Stock guard | Selling 500 against 90 is refused with the real quantity |
| Payments | ₹1,000 split across a ₹620 bill and the opening balance, statement, balance |
| Queries | Sales ₹620 / 1 bill, Chawal 90, low stock, balance ₹4,620 |
| Export | Three CSVs with UTF-8 BOM; invoice number present |
| Demo | Seed; purge blocked after billing with the server's message; purge works on a clean business |
| Recovery | Two failures open and focus the type-in panel |
| Accessibility | Live regions, status role, labelled mic and type-in |
| Mobile | 390×844, no horizontal overflow on six pages |
| Walk-in | Cash bill commits, `is_walkin: true`, Cash Customer hidden from the list |

### Bugs this found (all fixed)

1. **The idempotency key was lost through Redis.** `invoiceProposal.IdempotencyKey` had
   `json:"-"`, so the field was dropped when the proposal was stored. Every invoice got an empty
   key; the **second invoice for any business** hit the unique index and failed with a generic
   "could not save". Fixed by persisting the key and stripping it only from the client-facing record.
   Regression test: `TestInvoiceProposalKeepsIdempotencyKeyAcrossJSON`.
2. **Demo seed collided with real item names.** Seeding after a real "Chawal" existed violated the
   unique name index and returned 500. Seed now skips items and phones that already exist.
3. **Demo purge hid the server's refusal.** The reports page replaced a 409 with a generic message;
   it now shows the API message ("Billing ke baad demo data nahi hata sakte…").

### Test-only note

Clicking the "बिल देखिए" link in the same frame the commit card appears can miss the navigation
because React replaces the anchor mid-click. The suite waits for the URL; a human clicking a moment
later is unaffected.

Run it yourself with `make e2e` (needs Chrome). Add `E2E_AUDIO=1` for the microphone check.
