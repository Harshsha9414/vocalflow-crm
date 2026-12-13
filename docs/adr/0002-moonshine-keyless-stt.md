# ADR 0002 — Moonshine v2 Tiny Streaming as the keyless STT

**Status:** superseded by ADR 0012 (Sarvam-only speech), and earlier by ADR 0010 · 2026-11-27

## Context

The product must work with no API key, on a plain CPU, with low latency, and it must not require a
second language runtime alongside the Go API. English-only is acceptable for this fallback because
Hindi/Hinglish is served by Sarvam when a key exists.

## Decision

Moonshine v2 Tiny Streaming (26M params, int8 ONNX), loaded **in-process** in the Go API through
`sherpa-onnx` Go bindings. Model files are baked into the image at build time. Greedy decoding,
250 ms update interval, warm-up before `/health` reports ready.

## Consequences

**Positive.** No Python sidecar, no extra network hop, no runtime download. ~10× real-time on one
core, so a 4-second utterance transcribes in ~90 ms. MIT-licensed, keyless, offline. It is built for
live audio (arbitrary-length input, cached encoder/decoder state), unlike Whisper's fixed 30-second
window.

**Negative.** English only. Accuracy on Indian-accented English will be materially worse than the
published clean-speech numbers, so the fallback is badged "Demo" and never trusted for money without
the confirmation gate. CGO and an ONNX Runtime dependency complicate the build. The model is small
enough that it will mishear names; that is why the phone number, not the name, is the identity
anchor.

## Alternatives rejected

- **whisper.cpp `base.en`** — mature Go bindings, but the 30-second window wastes 87% of encoder
  compute on a 4-second utterance and dominates latency.
- **Parakeet TDT 0.6B** — better WER, but 600M params needs a GPU for real-time; wrong for a
  CPU-only box.
- **Vosk small EN** — truly tiny and streaming, but a generation behind on accuracy.
- **Sarvam-only** — violates the zero-key requirement.
- **Running Moonshine in the browser (WASM)** — attractive later (zero server CPU), but the MVP
  keeps STT server-side for consistent behaviour and easier evaluation.

## Follow-up

Fine-tune Tiny on consented Indian-accented shop audio. At this size it trains on a laptop CPU and
is the highest-leverage model work available.
