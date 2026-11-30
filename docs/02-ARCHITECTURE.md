# Architecture

Version 1.0 · 2026-11-27

---

## 1. Shape of the system

One Go binary, one Next.js app, MongoDB, Redis, and an optional local model server. Deliberately
few moving parts: every extra service is another thing that can be down when a shop owner is trying
to bill a customer.

```
┌──────────────────────────── Browser (Android Chrome / desktop) ────────────────────────────┐
│  Mic ──▶ AEC/NS/AGC ──▶ RNNoise ──▶ Silero VAD ──▶ PCM16 16 kHz frames                     │
│                                                                                            │
│  UI: live transcript · frozen record card · Yes/No · type-in panel · PDF                    │
└───────────────────────────────────┬────────────────────────────────────────────────────────┘
                                    │  WSS /ws/voice   (binary audio up, JSON events down)
┌───────────────────────────────────▼────────────────────────────────────────────────────────┐
│                                   Go API (single binary)                                   │
│                                                                                            │
│  ┌──────────────┐   ┌──────────────┐   ┌──────────────┐   ┌──────────────┐                 │
│  │ WS Gateway   │──▶│ Turn Manager │──▶│ NLU          │──▶│ Domain       │                 │
│  │ auth, frames │   │ state machine│   │ deterministic│   │ invoices     │                 │
│  │ backpressure │   │              │   │ → LLM        │   │ stock        │                 │
│  └──────────────┘   └──────┬───────┘   └──────────────┘   │ ledger       │                 │
│                            │                              │ customers    │                 │
│                     ┌──────▼───────┐                      └──────┬───────┘                 │
│                     │ STT Provider │                             │                          │
│                     │ moonshine /  │                             │                          │
│                     │ sarvam       │                             │                          │
│                     └──────┬───────┘                             │                          │
│                     ┌──────▼───────┐                             │                          │
│                     │ TTS Provider │                             │                          │
│                     │ off/sarvam/  │                             │                          │
│                     │ browser      │                             │                          │
│                     └──────────────┘                             │                          │
└──────────────────────────────┬───────────────────────────────────┼──────────────────────────┘
                               │                                   │
                    ┌──────────▼──────────┐             ┌──────────▼──────────┐
                    │ Redis               │             │ MongoDB (rs0)       │
                    │ sessions, idempot-  │             │ businesses, users,  │
                    │ ency, rate limits,  │             │ customers, items,   │
                    │ hot cache           │             │ movements, invoices,│
                    └─────────────────────┘             │ ledger, sessions    │
                                                        └─────────────────────┘
        External (only when a key exists): Sarvam STT/TTS · Cloud LLM · llama.cpp (local profile)
```

## 2. Why these components

**Go for the API.** One binary that holds an ONNX session (Moonshine), a WebSocket fan-out, and
the domain logic. No Python sidecar for STT means one less process, one less network hop on the
latency-critical path, and one less container to keep alive on a laptop.

**Next.js for the web app.** Server components for the authenticated shell, client components for
the voice surface. The voice UI is a state machine with heavy local state — it belongs in the
browser, not in server-rendered HTML.

**MongoDB.** Not because "schemaless is cool", but because the unit of data is a *business that
decides its own fields*: one shop tracks `gstin`, `pack_size`, `batch_no`; the next tracks none of
them. Documents per tenant let both exist without migrations. We still enforce a JSON schema —
the flexibility we need is optional fields, not arbitrary shapes.

**Redis.** Turn state lives here because a turn spans several WebSocket frames and must survive a
reconnect within its TTL. Also idempotency keys (fast reject), rate limits, and a hot cache of item
and customer lookups for the parser.

**No message queue.** The MVP has no async work that justifies one. Invoice PDFs are rendered in the
browser from invoice JSON (ADR 0008), so there is no server-side render job to queue.

## 3. Request paths

### 3.1 Voice turn (the hot path)

```
1  Browser  : VAD detects end of speech; flushes remaining frames; sends {type:"utterance_end"}
2  Gateway  : reassembles buffer from Redis, closes the turn's audio stream
3  STT      : transcribe(buffer) → text + confidence + language     [local ~90 ms · Sarvam ~250 ms]
4  NLU      : deterministic parse → intent + slots + per-slot confidence
              ↳ if unparsed and LLM available → constrained JSON extraction
5  Resolve  : match item/customer names against Mongo/Redis (fuzzy, syllable-aware)
6  Validate : money/quantity/unit rules; detect ambiguity
7  Compose  : build a "proposal" (frozen record) — never a write
8  Reply    : push {type:"proposal", ...} to the client, plus TTS audio if enabled
9  Commit   : only on {type:"confirm"} → transaction → {type:"committed", ...}
```

Steps 1–8 must never write to the database. Step 9 is the only write. This is what makes
"nothing is saved until confirmed" a structural guarantee rather than a code convention.

### 3.2 Text turn

The type-in panel posts the same `utterance` shape to the same pipeline with `source: "typed"`.
Identical parsing, identical proposal, identical commit path. No second code path to keep in sync.

### 3.3 Read query

Steps 1–4 as above, then a **query resolver** that maps intent + entity to a Mongo aggregation.
The answer is a template rendered from server-computed numbers. The LLM is never allowed to
produce a figure; at most it rephrases around a value it is given.

## 4. Latency budget

Target: **p50 ≤ 800 ms, p95 ≤ 1.5 s** from end of speech to first response.

| Stage | p50 | p95 | Notes |
|---|---|---|---|
| Endpointing (VAD silence window) | 350 ms | 400 ms | Tunable; shorter increases false cuts |
| Frame flush + network | 25 ms | 60 ms | Same-host in Compose |
| STT — Moonshine tiny | 90 ms | 180 ms | RTF ≈ 0.08 on 2 cores for a 5 s utterance |
| STT — Sarvam | 180 ms | 350 ms | Streaming; partials arrive earlier |
| Deterministic parse | 2 ms | 5 ms | Pure Go, in-memory lexicon |
| LLM fallback (cloud) | 250 ms | 600 ms | Only on ~20% of turns |
| LLM fallback (local Qwen3-0.6B) | 900 ms | 2200 ms | Only on unparsed turns, only when keyless |
| Entity resolution | 8 ms | 30 ms | Redis-cached |
| Validation + proposal build | 3 ms | 10 ms | |
| TTS first byte (Sarvam) | 150 ms | 300 ms | Silent Mode: 0 |

Two budgets matter:

- **Happy path** (deterministic parse, TTS on): 350 + 25 + 90 + 2 + 8 + 3 + 150 ≈ **630 ms**.
- **Worst realistic path** (local LLM, no TTS): 350 + 25 + 90 + 900 + 30 + 10 ≈ **1.4 s** — at the
  edge of p95, which is why the local LLM is a *fallback* and not the default parser.

Because the local LLM can push past budget, the turn manager emits an immediate
`{type:"thinking", message:"एक सेकंड…"}` when it takes that branch. Perceived latency is what users
judge, and a filler at 150 ms buys 1.5 s of patience.

## 5. Turn state machine

```
idle ──tap──▶ listening ──speech──▶ capturing ──silence──▶ transcribing
                                                              │
                    ┌─────────────────────────────────────────┘
                    ▼
                 parsing ──needs_clarification──▶ clarifying ──▶ parsing
                    │
                    ▼
                proposing ──"no"/edit──▶ listening (with carried context)
                    │
                 "yes" / tap Yes
                    ▼
                 committing ──▶ committed ──▶ listening
                    │
                   error (retryable) ──▶ recovering ──▶ proposing
```

State lives in Redis under `turn:{session_id}` with a 10-minute TTL, holding the pending proposal,
its idempotency key, and the carried context (last customer/item mentioned). A dropped connection
resumes at the same state — no re-asking the company name because the wifi blinked.

## 6. Consistency and correctness

**Atomic invoice commit.** One MongoDB transaction covers: invoice insert, stock movement inserts,
item quantity reconciliation, ledger debit insert, counter increment. Either all of it lands or
none of it does.

**Invoice numbering.** A `counters` document `{business_id, fy, seq}` is incremented inside the same
transaction with `$inc`. No gaps, no duplicates, no client-side numbering.

**Idempotency.** Every write requires `Idempotency-Key`. The key is written to Redis (`SETNX`, 24 h)
*and* to a unique index on the invoice/ledger collection, so a Redis flush cannot produce a
duplicate. Replays return the original result with HTTP 200.

**Money.** `type Money int64` in paise. No floats anywhere, including JSON — the API serialises money
as integer paise and the client formats. Rounding happens once, at tax computation, using
half-up on paise.

**Stock.** On-hand is derived (`sum(movements)`), with a materialised `qty_on_hand` on the item for
fast reads, reconciled by a startup job and after every transaction's read. A nightly job logs any
drift rather than silently fixing it.

**Audit.** Every mutation appends to `audit_log` with actor, turn ID, and before/after diff. The
ledger is append-only; corrections are new entries.

## 7. Security

- Passwords: argon2id, per-user salt, tuned for ~50 ms on target hardware.
- Sessions: JWT (HS256) in an httpOnly, SameSite=Lax cookie; 7-day expiry with sliding renewal.
- WebSocket auth: the cookie is validated during the upgrade. No token in the query string (it
  leaks into logs).
- Authorisation: every query is scoped by `business_id` from the session, never from a request
  body. A repository-layer guard rejects any query lacking that scope.
- Rate limits: 30 turns/minute/business, 5 auth attempts/15 min/IP, 60 PDF renders/hour.
- Uploads: none in the MVP. The only inbound binary is audio, capped at 60 s / 2 MB per utterance.
- Secrets: env only; `.env` is gitignored; `.env.example` documents but never contains values.

## 8. Failure modes

| Failure | Detection | Behaviour |
|---|---|---|
| Sarvam 5xx / timeout | 2 consecutive errors | Fall back to Moonshine for the rest of the turn; badge "Demo" until the next success |
| Sarvam latency > 1.2 s | Per-request deadline | Abort, fall back, keep the proposal path alive |
| Cloud LLM timeout | 900 ms deadline | Fall back to local LLM if enabled, else to deterministic-only and ask a clarifying question |
| Local LLM unavailable | Health check | Deterministic-only; no user-visible error unless the turn genuinely cannot be parsed |
| MongoDB primary down | Driver state | Turn fails with a retryable error and a spoken/visual "phir se bolo" — never a partial write |
| Redis down | Connection error | Turn state falls back to an in-process map for the life of the connection; idempotency falls back to the Mongo unique index |
| WS drop mid-turn | Heartbeat | Client reconnects with `session_id`; state is restored; the interrupted proposal is re-sent |
| TTS failure | Synthesis error | Skip audio, show the card; log a counter, don't block the turn |
| Mic denied / insecure origin | `getUserMedia` rejection | Blocking screen with plain-language fix instructions (HTTPS / localhost / permissions) |

Guiding rule: **a provider outage may reduce quality or language coverage, but must never lose a
transaction or block the user from recording one.**

## 9. CPU and memory

**Deployment target:** the owner's VPS — **4 vCPU / 8 GB**, HTTPS terminated by the operator's own
proxy. Local Compose remains the development path. With 4 vCPU there is room for the `local-llm`
profile, but it will contend with the API for cores; the recommendation is still `LLM_PROVIDER=off`
unless the cloud key is unavailable.

| Container | CPU | RAM | Notes |
|---|---|---|---|
| `web` | 0.5 | 512 MB | Next.js production build |
| `api` | 1.5 | 1.2 GB | Moonshine tiny ~90 MB resident; rest is headroom |
| `mongo` | 1.0 | 1 GB | WT cache capped at 512 MB |
| `redis` | 0.25 | 128 MB | `maxmemory 96mb`, allkeys-lru |
| `llm` *(profile)* | **2.0** | 1.5 GB | Qwen3-0.6B Q4_K_M, `-t 2`, `-c 2048` |

Reserved total without `local-llm`: ~3.25 vCPU / 2.8 GB, which leaves headroom on a 4 vCPU box for
the OS and the operator's proxy. With `local-llm` enabled, the box is saturated; measure before
enabling it in the pilot.

## 10. Compose topology

```yaml
services:
  web:      # next start, :3000
  api:      # go binary, :8080, depends_on mongo(healthy), redis(healthy)
  mongo:    # mongodb:7, --replSet rs0, internal only (no host port)
  mongo-init: # one-shot: rs.initiate + create indexes, exits 0
  redis:    # redis:7-alpine, :6379
  llm:      # profile: local-llm, ghcr.io/ggml-org/llama.cpp:server, :8090
```

`api` waits on `mongo-init` completion (`service_completed_successfully`), not just on Mongo being
up — otherwise the first request races the replica-set election.

TLS and the public reverse proxy are **not** part of the Compose stack: the operator terminates
HTTPS on the VPS and forwards to `web:3000`. This keeps certificate management outside the repo and
avoids a Caddy container competing for the 4 vCPU. The only requirement the app imposes is that the
browser sees `https://` — otherwise `getUserMedia` is blocked and the entire product is dead.

There is **no CI pipeline**. `make check` (unit + types + compose smoke) and `make eval` (the
accuracy gate) are run by hand before a deploy; the release checklist requires both.

## 11. Testing strategy

| Layer | What | Tooling |
|---|---|---|
| Unit | Money maths, unit conversion, parser rules, GST split | Go `testing`, table-driven |
| Contract | WS message schemas, REST payloads | Go + JSON schema fixtures |
| Integration | Invoice commit atomicity, idempotent replay, stock decrement | `testcontainers-go` with real Mongo rs |
| Voice E2E | Recorded Hindi/Hinglish clips → transcript → proposal → commit | `scripts/eval` harness |
| UI | Onboarding, silent-mode confirm, type-in fallback | Playwright, microphone mocked via a WAV file |
| Load | 50 concurrent turns | `k6` WS scenario |

## 12. What we are deliberately not doing

- No microservices split: one API binary owns the domain.
- No event sourcing: append-only ledger plus audit log is enough.
- No read replicas, no sharding: one node, one tenant scope per query.
- No websocket pub/sub between API instances: single instance in the MVP. If we scale out, turn
  state is already in Redis, so sticky sessions are the only change.
