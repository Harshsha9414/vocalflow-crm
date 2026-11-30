# ADR 0003 — Silent Mode instead of a bundled TTS

**Status:** accepted · 2026-11-27

## Context

The product is voice-first, but it must run with no keys. TTS is the stage with no acceptable
keyless default: a bad synthetic Hindi voice is worse than no voice, and bundling a model adds
hundreds of megabytes and CPU load to a laptop demo.

## Decision

When no TTS provider is configured, run **Silent Mode**: every prompt renders as text in the same
position and wording as it would be spoken, the frozen record is shown, and confirmation is a
**Yes / No** pair. Spoken "haan" / "nahi" still works, because STT is on. TTS is exposed as
`TTS_PROVIDER=off|sarvam|browser` so enabling voice later is configuration, not a refactor.

## Consequences

**Positive.** Zero infrastructure, zero cost, no latency budget consumed by synthesis, and an honest
demo — nothing pretends to work. The confirmation design is identical with and without audio, so
there is one product, not two.

**Negative.** Silent Mode requires reading, which is the weakest link for a low-literacy user. It
also weakens the "no mouse or keyboard" promise, since Yes/No are taps. Mitigations: large
Devanagari, iconography, 56 px targets, and a spoken alternative that never requires reading a
button. This is a real product cost, recorded here rather than hidden.

## Alternatives rejected

- **Piper / Kokoro in Compose** — consistent and keyless, but adds ~100–300 MB and CPU contention on
  the same box that is running STT; quality on Hindi is poor.
- **Browser Web Speech API by default** — free, but voice availability varies by device and some
  Android builds require a network round-trip; a demo that speaks on one phone and not another is
  worse than a demo that is honest about being silent.
- **Ship with no fallback at all** — no prompts, no product.

## Follow-up

If field tests show Silent Mode blocks adoption, flip `TTS_PROVIDER=browser` for the demo build and
measure completion rates against the Sarvam build.
