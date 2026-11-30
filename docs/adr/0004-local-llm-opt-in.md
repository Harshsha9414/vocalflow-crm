# ADR 0004 — Local LLM behind an opt-in Compose profile

**Status:** accepted · 2026-11-27

## Context

Parsing free-form speech into slots is handled deterministically for ~80% of turns. The remainder
needs a model. A cloud LLM key gives the best quality, but the keyless build must still parse
messy utterances, and the product should work offline.

## Decision

Ship **Qwen3-0.6B-Instruct (Q4_K_M, ~400 MB)** served by `ghcr.io/ggml-org/llama.cpp:server` under
the Compose profile `local-llm`, defaulting to **off**. When enabled, it is reached through the
same OpenAI-compatible client as the cloud provider, chosen by `LLM_PROVIDER`.

Three hard requirements:

1. `response_format` JSON-schema constrained decoding — never prompt-only JSON.
2. `enable_thinking: false` — Qwen3's reasoning block destroys the latency budget at this size.
3. Never on the hot path — deterministic parser first, local LLM only for unparsed turns.

## Consequences

**Positive.** Keyless builds still handle messy input. Offline demos work. The provider interface
stays single — one client, two base URLs.

**Negative.** ~400 MB of image, ~1.2 GB RAM, 1–2 s per extraction on CPU. On a 2-core host it
competes with the API process and pushes p95 past the 1.5 s target, which is why it is opt-in and
why a `thinking` event fires at 400 ms. A 0.6B model also hallucinates plausible field values; the
schema guarantees shape, not truth, so semantic validation (plausibility, entity resolution) is
mandatory and is the actual safety boundary.

## Alternatives rejected

- **LFM2.5-350M** — smaller and purpose-built for extraction; the pick if 400 MB or 2 cores is too
  much. Kept as a documented swap.
- **Gemma 3 270M** — smallest viable, but near-useless without fine-tuning.
- **Needle 2 (45M)** — remarkable footprint, but a ~256-token input cap and too little production
  evidence.
- **Ollama** — easier ergonomics, but a large image and runtime model pulls, which breaks the
  "images are self-contained" promise.
- **No local LLM** — degrades the keyless demo on exactly the messy utterances this product exists
  to handle.
