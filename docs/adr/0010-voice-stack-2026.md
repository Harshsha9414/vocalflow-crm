# ADR 0010 — Voice stack after the first field test

- Status: superseded by ADR 0012 (Sarvam-only speech)
- Date: 2026-11-29
- Supersedes: ADR 0002 (Moonshine as the keyless STT)

## Context

The first real attempts to use the product failed on the thing the product is named for. Moonshine
Tiny is English-only and too weak for Indian-accented names: "Sham" was not recognised, and the
same phrase failed repeatedly. The onboarding flow was also typed, the UI defaulted to Hindi, and
the Groq key was read but never used for cleanup or parsing.

## Decision

1. **English-first UI.** The app starts in English. The first voice setup question asks English,
   Hindi or Hinglish and the UI switches after that answer. Hindi is a choice, not a default.
2. **Voice-only post-signup onboarding.** Language, business name, industry and UPI are captured by
   speaking and confirmed on screen. There is no text input on the onboarding screen. Signup and
   login remain forms because email/password entry by voice is not reliable enough.
3. **Local STT is Parakeet TDT 0.6B v2 int8.** It is English-only, CPU-fast (~0.5–1.8 s for a
   five-second turn on the target box) and substantially better on names and spoken digits than
   Moonshine Tiny. It is baked into the Debian image.
4. **Remote STT priority is Deepgram > Sarvam > local.** Deepgram Nova-3 with `language=multi`
   handles Hindi/English code-switching. Hindi/Hinglish are only offered when a remote key is
   accepted; the local model is English only.
5. **A bad remote key must not brick the product.** The API validates the Deepgram key at startup.
   A 401/403 logs the problem and uses local English. During a turn, any remote failure falls back
   to the local recogniser.
6. **Groq/Qwen cleans every transcript before parsing.** `LLM_REFINE=true` by default when a key is
   present. Cleanup fixes names and normalises Hinglish but preserves every digit; if digits change,
   the raw transcript is used. When the deterministic parser is unknown or unsure, a strict JSON
   extraction runs as a fallback. The model may never invent an amount: money and quantity fields are
   discarded unless the number appears in the transcript.
7. **Settings is a first-class screen.** Business profile, GST, GSTIN, state code, UPI, invoice
   prefix, app language, spoken input language and browser voice can be changed after onboarding.
8. **The mic is visibly alive.** While listening it is a vermillion/orange/rose gradient with a
   breathing glow, rings and a live level waveform. It is never a dead grey circle.

## Consequences

- The demo works with no keys (local English), with a Groq key (cleanup + extraction), and with a
  Deepgram or Sarvam key (Hindi/Hinglish).
- The API image is ~600 MB larger and needs ~3 GB of memory for the local model. The Compose limits
  were raised accordingly.
- The local model cannot understand Hindi. The UI must keep saying so, and must not offer Hindi
  input until a remote key is validated.
- A recorded, consented Indian-accent corpus is still needed to measure WER and to decide whether
  the local model should be fine-tuned.
