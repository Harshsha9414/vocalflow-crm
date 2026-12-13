# 🎙️ Vocalflow — the voice-first CRM for Indian shops

<p align="center">
  <img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue.svg" />
  <img alt="Backend" src="https://img.shields.io/badge/backend-Go-00ADD8?logo=go&logoColor=white" />
  <img alt="Frontend" src="https://img.shields.io/badge/frontend-Next.js-000000?logo=nextdotjs&logoColor=white" />
  <img alt="Database" src="https://img.shields.io/badge/db-MongoDB-47A248?logo=mongodb&logoColor=white" />
  <img alt="Infra" src="https://img.shields.io/badge/deploy-Docker%20Compose-2496ED?logo=docker&logoColor=white" />
  <img alt="Voice" src="https://img.shields.io/badge/voice-EN%20%2F%20HI%20%2F%20Hinglish-orange" />
  <img alt="PRs" src="https://img.shields.io/badge/PRs-welcome-brightgreen.svg" />
</p>

**Vocalflow is a CRM a shop owner can *talk* to.** Say *"add a customer named Aman"*, *"20 kilo
chawal, 40 rupaye kilo"*, *"make a bill for Aman"*, *"aaj cash kitna mila?"* — and the system
listens, understands, confirms the money details back, and writes it into a real bookkeeping
database: customers, inventory, GST invoices, payments, udhaar (credit), ledger, reports.

It is built for a small Indian shop on a noisy counter: every money write is confirmed by voice,
verified against what the owner actually said, committed transactionally with an idempotency key
and an audit trail, and reversible from the activity timeline. It is deliberately **not** a
generic sales CRM — no leads, pipelines or territories. It is a working shop system.

## 🎬 See it in action

![Vocalflow walkthrough — dashboard, customers, ledger, activity and the voice console](docs/assets/demo.gif)

The full-quality video: [`docs/assets/demo.mp4`](docs/assets/demo.mp4)

| Dashboard | Customer record with ledger & udhaar |
|---|---|
| ![Dashboard](docs/assets/dashboard.png) | ![Customer record](docs/assets/customer-detail.png) |
| **Activity timeline with Revert** | **GST invoice** |
| ![Activity](docs/assets/activity.png) | ![Invoice](docs/assets/invoice.png) |

---

## ✨ Highlights

| | |
|---|---|
| 🗣️ **Talk, don't type** | Always-on mic with client VAD, natural barge-in, echo rejection, and streaming TTS replies shown as cards while they are spoken. |
| 🌐 **Auto language detection** | Hindi, English and Hinglish are auto-detected per utterance by the speech recogniser; replies are English today, with the multi-language pipeline already scaffolded. |
| 🧠 **Zero-LLM fast paths** | Common reads ("aaj ki sale", "udhaar") answer without an LLM call; the LLM handles the rest with a domain-restricted tool subset per turn. |
| ✅ **Confirmation gates** | Every write opens a gate: *"Add Aman as a new customer? Say yes or no."* Nothing is saved until the owner confirms. Bills verify the spoken quantity and price before committing. |
| 🔐 **Hardened money writes** | Idempotency keys (session-scoped), transactional writes with in-transaction audit events, "history is never deleted" guards, and a 30-second undo window. |
| ↩️ **Revert button** | The activity timeline can void a bill (stock restored, ledger reversal written), or delete a customer/item — only when the guards say it is safe, with disabled buttons explaining why when it is not. |
| 🧾 **Real retail accounting** | GST (CGST/SGST intra-state, IGST inter-state), partial payments with allocations, receivables, stock movements with before/after quantities, demo-data separation. |
| 🧩 **Graceful degradation** | Missing a provider key? Voice turns off, typed turns keep working; the LLM can also run **fully locally** (`LLM_PROVIDER=local`). |
| 🕵️ **No telemetry** | Transcripts and amounts never leave the process as metrics; voiceprint and eval voice clips stay out of git by policy. |

---

## 🏗️ How a voice turn works

```mermaid
flowchart LR
    A[Browser mic\n+ client VAD] -->|PCM over WS| B[Gateway\necho gate · barge-in\nspeaker buffer]
    B --> C[Sarvam streaming STT\nauto: HI / EN / Hinglish]
    C --> D{Zero-LLM router}
    D -->|reads & slot prompts| R[Instant Go answer]
    D -->|writes & complex| E[LLM brain\nGroq · tool calling\n+ working memory\n+ facts & summaries]
    E --> F[Typed tool registry\ndraft tools only —\nno DB access]
    F --> G{Confirmation gate\n+ deterministic verifier}
    G -->|yes + verified| H[Committer\ntransactional · idempotent\naudited]
    G -->|no| X[Nothing written]
    H --> I[Sarvam TTS stream\n+ reply card]
    I -->|audio + text| A
```

The LLM can never touch the database directly. It drafts; the owner confirms; a deterministic
verifier checks the draft against what the owner actually said; only then does the committer
write — inside one Mongo transaction, with an idempotency key and an audit event.

---

## 🚀 Quickstart

**Prerequisites:** Docker + Docker Compose, and API keys from [Sarvam](https://sarvam.ai)
(speech), [Groq](https://groq.com) (LLM), and optionally Google AI Studio (confirmation gate +
embeddings). No keys? The app still runs — voice is disabled and typed turns work.

```bash
git clone https://github.com/Harshsha9414/vocalflow-crm.git
cd vocalflow-crm

cp .env.example .env      # then fill in the keys you have
docker compose up -d --build
```

- Web app → http://localhost:3000
- API → http://localhost:8080 (`/healthz`)
- Sign up on first run; a guided onboarding (with voice dictation) sets up the shop.

To develop without Docker: `make check` runs the Go test suite (Mongo scenario tests run inside
the compose container), and `cd web && npm run dev` starts the frontend. See the
[docs](#📚-documentation) for the full walkthrough.

> 💡 **Fully local LLM:** set `LLM_PROVIDER=local` and run `./scripts/fetch-llm-model.sh` — the
> brain then runs on a local GGUF model with no cloud LLM key at all.

---

## 🧱 Tech stack

| Layer | Choice |
|---|---|
| Voice gateway, tools, committer | **Go** (std lib + mongo-driver), zero framework |
| Speech in / out | [Sarvam](https://sarvam.ai) — `saaras:v4` streaming STT, `bulbul` TTS |
| LLM brain | [Groq](https://groq.com) `openai/gpt-oss-120b` (or a local GGUF model) |
| Confirmation gate | Gemini Decisions API (confirmations, destructive consent, entity disambiguation) |
| Memory | Tier 1 working window (last 8 turns) · Tier 2 semantic facts · Tier 3 session summaries |
| Frontend | **Next.js** App Router, TypeScript, Tailwind |
| Data | **MongoDB** (transactions, indexes) + **Redis** |
| Deploy | Docker Compose; `deploy/` ships a Caddy reverse-proxy example |

---

## 📁 Repository layout

```
api/            Go backend: voice gateway, brain, tools, committer, HTTP API
  internal/brain/       LLM turn loop, gates, routing, memory tiers
  internal/tools/       typed tool registry (draft tools, reads)
  internal/commit/      transactional, idempotent, audited money writes
  internal/repo/        Mongo repositories
  internal/voice/       gateway, sessions, echo gate, speaker verification
  internal/verifier/    deterministic speech-vs-draft verification
  internal/stt/ tts/    provider adapters
  internal/voiceauth/   optional speaker-verification service client
web/            Next.js frontend (workspace pages + voice console)
docs/           product documentation (see below)
eval/           voice eval corpus manifests (audio stays local by policy)
deploy/         Caddy example + production checklist
models/         local-LLM binaries (fetched, never committed)
scripts/        db scenarios, model fetch, cutover verification
tests/          browser E2E checks
```

---

## 📚 Documentation

Deep documentation lives in [`docs/`](docs) — the full product tour, data model, API and
protocols are in [`docs/PRODUCT.md`](docs/PRODUCT.md).

| Doc | Contents |
|---|---|
| [00-DECISIONS](docs/00-DECISIONS.md) | Why it is built this way — the decision log |
| [01-PRD](docs/01-PRD.md) | Product requirements |
| [02-ARCHITECTURE](docs/02-ARCHITECTURE.md) | System architecture |
| [03-VOICE-UX](docs/03-VOICE-UX.md) | The voice turn machine, UX rules |
| [04-DATA-MODEL](docs/04-DATA-MODEL.md) | Collections, indexes, money fields |
| [05-API](docs/05-API.md) | HTTP API reference |
| [06-AI-PIPELINE](docs/06-AI-PIPELINE.md) | STT → router → brain → verifier → committer |
| [07-ROADMAP](docs/07-ROADMAP.md) | Roadmap |
| [08-HARDENING](docs/08-HARDENING.md) | Money-write hardening |
| [09-CRM-AUDIT](docs/09-CRM-AUDIT.md) | Feature audit |
| [10-AUTH-HARDENING](docs/10-AUTH-HARDENING.md) | Auth hardening |
| [11-PHASE0-STATUS](docs/11-PHASE0-STATUS.md) | Conversational phase status |
| [12-CUTOVER-RUNBOOK](docs/12-CUTOVER-RUNBOOK.md) | Production cutover runbook |
| [PRODUCT](docs/PRODUCT.md) | The full product deep-dive (feature tour, protocols, env vars, operations) |

---

## 🧪 Testing

```bash
make check          # Go unit + integration tests (incl. voice scenario fakes)
make db-scenarios   # Mongo-backed scenario tests (transactions, money paths) in Compose
cd web && npm run build && npm run test:voice   # frontend build + voice unit tests
```

The repo also ships a recorded voice-eval harness (`eval/`) for intent/slot accuracy and a
browser E2E suite (`tests/e2e/`). Voice recordings never leave your machine.

---

## 🗺️ Roadmap

- [ ] **Seven Indian languages** — the pipeline is language-agnostic; quality work (TTS voices, locale formatters, eval sets) remains
- [ ] **PWA / offline mode** and a background-usable shell for counter phones
- [ ] **Staff roles** and phone-OTP login for non-owner staff
- [ ] **Speaker verification** ("voice lock") — backend scaffolding is present, being finished
- [ ] **Hindi replies** — multi-language replies return after the English-only hardening settles
- [ ] WhatsApp reminders, supplier/purchase side, CSV import

See [docs/07-ROADMAP.md](docs/07-ROADMAP.md) for the full plan.

---

## 🤝 Contributing

Contributions are welcome! See [CONTRIBUTING.md](CONTRIBUTING.md) for how to get started, and
please read the [Code of Conduct](CODE_OF_CONDUCT.md). Good first issues: docs, tests, and the
roadmap items above. Security issues: please follow [SECURITY.md](SECURITY.md) — do not open
public issues for them.

## 📄 License

Apache 2.0 — see [LICENSE](LICENSE).
