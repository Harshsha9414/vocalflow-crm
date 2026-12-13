# ADR 0012 — Sarvam is the only speech provider

- **Status:** accepted
- **Date:** 2026-12-09
- **Supersedes:** ADR 0010 (Google Live / Deepgram / Sarvam / Parakeet chain) and ADR 0002

## Context

The voice stack carried four speech-to-text paths: Gemini Live transcription, Deepgram Nova-3,
Sarvam Saarika, and an in-process Parakeet model compiled with CGO and baked into the image. It also
carried a `Fallback` wrapper that folded them into a chain.

That breadth stopped paying for itself:

* The product's actual input is Indian code-mixed speech. Two of the four providers were tuned for a
  different distribution, and the local model was English-only.
* Four integrations meant four credential surfaces, four failure modes, four sets of tests, and a
  build that downloaded a 600M-parameter model and compiled ONNX bindings.
* Sarvam's batch endpoint now rejects `saarika:v2` with a deprecation error, and its model list
  includes a realtime transcription model, so the streaming requirement no longer justifies keeping
  a second vendor "just in case".
* The conversational rebuild needs speech in **and** out. One vendor for both is less work and a
  better fit for Hinglish than a stitched pair.

## Decision

Sarvam is the only speech provider, for both directions.

* **Speech in:** `saaras:v4` batch today; `saaras:v3-realtime` for the streaming conversational path.
  Keyterms are pushed at session start so shop vocabulary survives.
* **Speech out:** `bulbul` streaming, behind the same key.
* **Removed:** Gemini Live STT, Deepgram, Parakeet (including the local ONNX runtime and the model
  baked into the image), the `stt.Fallback` chain, and their configuration variables.
* **Kept:** the `Transcriber` and `LiveTranscriber` interfaces, so the audio layer stays swappable
  without touching the turn manager.

## Keys

Exactly four provider keys exist, and each is scoped to one purpose:

| Key | Purpose | Fallback |
|---|---|---|
| `SARVAM_API_KEY` | speech in and out | none |
| `GROQ_API_KEY` / `LLM_API_KEY` | tool calling and replies | none |
| `DECISION_API_KEY` | Gemini Decisions gate only | none |
| `EMBEDDING_API_KEY` | Tier 2 memory embeddings | none |

`DECISION_API_KEY` is deliberately never read by chat, embeddings or speech; the boundary is
enforced by tests, not by convention.

## Consequences

* **Without `SARVAM_API_KEY`, voice input is disabled.** `/v1/meta` reports
  `modes.stt.name=sarvam`, `available=false`; a voice turn returns `SPEECH_UNAVAILABLE`. Typed turns,
  REST endpoints and the ledger are unaffected. This replaces the old "keyless local path" promise,
  which the product no longer makes.
* One vendor outage is now a voice outage. Accepted: the alternative was four half-supported paths.
* The image is a plain Go build: no CGO, no ONNX runtime, no model download. The first build is much
  faster and the image much smaller.
* `STT_PROVIDER`, `GOOGLE_*`, `DEEPGRAM_*` and `MODEL_DIR` are gone. Setting them has no effect.
* Speech quality is now a vendor property that must be measured, not assumed. That is what
  `eval/dictation.json` and `scripts/recorder` exist for.
