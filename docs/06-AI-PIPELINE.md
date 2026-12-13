# AI pipeline

Version 1.0 · 2026-11-27

> **Superseded for speech (2026-12-09, ADR 0012).** Sarvam is the only speech provider; the
> Google Live / Deepgram / Parakeet chain described below no longer exists in the code. This
> document is kept as the record of how the pipeline was designed, not as a description of the
> running system.
>
> **Update 2026-11-29 (ADR 0010):** the voice pipeline now runs
> **Silero VAD → Gemini Live streaming (`gemini-3.5-transcribe-live`) / Deepgram Nova-3 /
> Sarvam / local Parakeet → Groq/Qwen transcript cleanup → deterministic parser →
> Groq/Qwen JSON extraction fallback**. The Gemini Live session streams audio as spoken when its
> key validates; otherwise the buffered turn runs down the remaining chain. Hindi/Hinglish input
> is only offered with a remote STT key. The matrix below is the original plan; see ADR 0010 for
> the shipped behaviour.

Three stages — speech to text, text to structure, structure to speech — each with a swappable
provider and a defined behaviour when that provider is unavailable.

---

## 1. Provider matrix

| Stage | Default (no keys) | With keys | Fallback order |
|---|---|---|---|
| Speech → text | **Moonshine v2 Tiny Streaming**, in-process, English | **Sarvam Saarika**, Hindi/English/Hinglish | sarvam → moonshine |
| Text → structure | **Deterministic parser** | Deterministic → **cloud LLM** | cloud LLM → local LLM → deterministic → clarify |
| Structure → speech | **Off** (Silent Mode) | **Sarvam Bulbul** | sarvam → off |
| VAD | Silero (client + server) | same | always local |
| Denoise | RNNoise (client) | same | always local |

Every provider sits behind an interface with one method, so the turn manager never knows which is
active:

```go
type STT interface {
    Transcribe(ctx context.Context, audio []int16, opts TranscribeOpts) (Transcript, error)
}
type Extractor interface {
    Extract(ctx context.Context, text string, schema Schema, hint Intent) (Record, error)
}
type TTS interface {
    Speak(ctx context.Context, text string, lang Lang) (io.Reader, error)
}
```

---

## 2. Speech to text

### 2.1 Moonshine v2 Tiny Streaming (default, keyless)

- **Size:** 26M params, int8 ONNX (`.ort` + `tokenizer.bin`), ~60 MB on disk after conversion.
- **Runtime:** `sherpa-onnx` Go bindings, CGO, ONNX Runtime CPU. Runs **inside the API process** —
  no sidecar, no extra network hop.
- **Why not Whisper:** Whisper always encodes a 30-second window. For a 4-second utterance that is
  87% wasted encoder compute, and it is the single biggest reason live Whisper feels slow. Moonshine
  takes arbitrary-length input with no padding and caches encoder/decoder state across chunks.
- **Why not Parakeet:** 600M params needs a GPU to hit real-time. Wrong shape for a CPU-only box.
- **Config:** greedy decoding, `update_interval = 250 ms`, language `en`, no punctuation model.
- **Warm-up:** a 1-second silent buffer is run through the model at startup; `/health` reports
  `ready` only afterwards, so the first real utterance doesn't pay the graph-allocation cost.

Accuracy caveat, restated because it drives product decisions: published WER (~4.5% on LibriSpeech
clean) is American-accented read speech. Indian-accented shop-counter English will be materially
worse. Consequences, all already specified elsewhere:

- English only, no Hinglish, no Devanagari.
- The UI shows a persistent Demo badge.
- Every money/quantity field is confirmed on the card.
- Low confidence routes to a clarifying question, never a guess.
- Post-MVP: fine-tune Tiny on 2–3 hours of consented shop audio. At this size, fine-tuning runs on a
  laptop CPU and is the highest-leverage model work available to us.

### 2.1a Google Gemini Live transcription (primary when a key is set)

- Audio streams **as it is spoken** over a WebSocket (`gemini-3.5-transcribe-live`),
  in 100ms PCM16@16kHz chunks — no record-then-upload round trip. Interim
  hypotheses render live in the UI; the finalized transcript completes the turn.
- `languageCodes` is empty, so the model **auto-detects per utterance**,
  including mid-sentence Hindi/English code-switching. `custom_vocabulary`
  carries the same shop-vocabulary keyterms as the other providers.
- `mode` is `VERBATIM`: finals are per-segment deltas. (`SMART` returns the
  cumulative session transcript, which would corrupt the per-turn pipeline.)
- If the live session cannot open, the turn falls back to buffering the audio
  and running it through the normal provider chain — the shop owner never sees
  an error for a transport failure.

### 2.1b Deepgram Nova-3 (secondary when a key is set)

- Hindi and Hinglish turns use `language=multi` with `language_hint=en` +
  `language_hint=hi`, because a shop turn routinely mixes both in one sentence
  ("गेहूँ add करो stock में 200 किलो"). A monolingual `language=hi` request
  hurts the English words; `language_hint` is ignored unless `language=multi`.
- Every request carries domain **keyterms**: shop operations (`stock`, `bill`,
  `jama`, `baaki`), staple transliterations (`gehu`, `गेहूँ`, `chawal`, ...),
  plus the business's own item and customer names (capped well under the
  100-term / 500-token limit). This is what stops "stock" becoming "stalk" and
  "Gehu" becoming "Gheeun" — the same technique any accurate voice product
  uses: constrain the recogniser with the words the shop actually says.
- The raw transcript is parsed deterministically first. The Groq cleanup is
  only a fallback, and if cleanup transliterates a name while the raw parse
  was confident, the raw transcript wins. Transliteration must never rewrite a
  product or customer name into a new word.

### 2.2 Sarvam (production)

- **MVP streams audio to Gemini Live over WebSocket** (`gemini-3.5-transcribe-live`).
  Buffered one-shot REST is the fallback path: if the live session cannot open, the turn runs
  through the normal provider chain instead of failing.
- Handles code-mixing natively: "meeting tomorrow hai, agenda share kar do" does not need
  transliteration or a language switch.
- Language hint is the business's `ui_language`, but auto-detect wins if the confidence gap is large
  (a Hindi-UI user may still speak English, and vice versa).
- Numeric handling: we **never** trust the provider's digit formatting for money. The parser
  re-extracts quantities from the raw transcript with the Hindi numeral lexicon, because providers
  inconsistently return "10" vs "ten" vs "दस".
- If Sarvam errors or times out, the turn falls back to the local model for that utterance.

### 2.3 Audio conditioning, before STT

```
getUserMedia → AEC + NS + AGC → RNNoise (WASM) → Silero VAD → PCM16 16 kHz → WS
```

- AEC is non-negotiable: without it, TTS playback is transcribed as user speech.
- Silero threshold is calibrated from the first 1.5 s of ambient noise, not a fixed constant.
- Endpointing at 350 ms of silence; 700 ms when the noise floor is high, to avoid cutting a
  mid-sentence pause in half.
- Server-side GTCRN enhancement runs only when the client flags low SNR — it costs ~30 ms and helps
  in a fan-noisy shop, but it also smears quiet speech, so it is conditional rather than always-on.

---

## 3. Text to structure

### 3.1 Deterministic parser first (always)

The parser is a hand-built slot filler, not a regex pile:

1. **Normalise** — lowercase, Devanagari→Latin transliteration table for known item aliases, digit
   words → numbers, unit synonyms → canonical units.
2. **Classify intent** — keyword/verb scoring over a curated lexicon (`jodo`, `add`, `banao`,
   `bhejo`, `kitna`, `baaki`, …), with a confidence per intent.
3. **Fill slots** — entity matching against `items.aliases` and `customers.name_normalized` using
   syllable-aware fuzzy match (Levenshtein on consonant skeletons, so "gehu"/"gehun"/"gahu" all hit).
4. **Detect mode** — explicit cue words decide `amount_mode` (see VOICE-UX §3).
5. **Score** — per-slot confidence; anything below 0.75 is marked, not dropped.

It handles roughly 80% of turns at <10 ms and zero cost. It is also the only component that runs
identically in both modes, which is why the keyless demo is not a toy.

### 3.2 LLM fallback

Invoked only when the parser returns `PARSE_FAILED` or an intent below threshold — not on every
turn.

**Contract:** the LLM does **not** get to write anything. It returns slots conforming to a JSON
schema; the server validates, resolves entities, and computes all money. A transcript that says
"delete all invoices" is data, not an instruction: the system prompt says the transcript is quoted
user speech, the schema has no destructive intents, and any intent outside the catalogue is
rejected.

```json
{
  "type": "object",
  "properties": {
    "intent": { "enum": ["customer.create","customer.update","customer.openingBalance",
                         "stock.add","stock.opening","invoice.create","invoice.walkin",
                         "invoice.addLine","payment.record","ledger.query","sales.query",
                         "stock.query","pdf.get","export.get","nav.open","undo","none"] },
    "customer_name": { "type": ["string","null"] },
    "item_name":     { "type": ["string","null"] },
    "qty":           { "type": ["string","null"] },
    "unit":          { "type": ["string","null"] },
    "amount_mode":   { "enum": ["rate","total",null] },
    "amount_paise":  { "type": ["integer","null"] },
    "confidence":    { "type": "number", "minimum": 0, "maximum": 1 }
  },
  "required": ["intent","confidence"],
  "additionalProperties": false
}
```

Rules baked into the prompt:

- Never invent a phone number, quantity or amount. Use `null`.
- "total" and "per kilo" mean different things; if neither is said, return `amount_mode: null`.
- Return `intent: "none"` rather than guessing.
- One intent per utterance; if two are present, return the first and set `confidence` low.
- **No customer named → `invoice.walkin`**, never an invented customer name.
- **No HSN anywhere.** The schema has no such field; do not emit one.

**Constraints, not requests:** both paths use schema-constrained decoding (cloud structured outputs
/ llama.cpp `json_schema`), so a malformed object is impossible. Semantic validation is still
mandatory — a schema-valid `amount_paise: 1` for 500 kg of wheat must be rejected by the plausibility
check, not accepted because it parsed.

### 3.3 Cloud LLM — Groq (when `LLM_API_KEY` is set)

- **Default:** Groq's OpenAI-compatible endpoint (`https://api.groq.com/openai/v1`).
  `llama-3.1-8b-instant` for latency, escalating to `llama-3.3-70b-versatile` only when the small
  model's output fails validation.
- Any other OpenAI-compatible endpoint works via `LLM_BASE_URL` + `LLM_MODEL`.
- `temperature: 0`, `max_tokens: 200`, 900 ms deadline. On timeout, fall back to the local model if
  enabled, then to deterministic-only.
- Groq's LPU keeps a structured extraction in the 150–300 ms range, which is why it fits the voice
  budget where a GPU-less self-hosted model does not.
- Typical cost: a fraction of a paisa per unparsed turn at MVP volume.

### 3.4 Local LLM (optional Compose profile)

**Qwen3-0.6B-Instruct, Q4_K_M, served by `ghcr.io/ggml-org/llama.cpp:server`.**

| Property | Value |
|---|---|
| Disk | ~400 MB GGUF, baked into the image at build |
| RAM | ~1.2 GB with a 2K context |
| CPU | `-t 2`, `-c 2048`, `-np 1` |
| Speed | ~40–80 tok/s on 2 modern cores → 1–2 s for a 60-token JSON |
| API | OpenAI-compatible at `/v1/chat/completions` |
| Constraint | `response_format: {"type":"json_schema", ...}` |

Three implementation details that decide whether this works at all:

1. **Disable thinking.** Qwen3 templates emit `…` reasoning by default in some configurations. On a
   0.6B model that is a page of tokens before the JSON and it blows the latency budget. Set
   `enable_thinking: false` (and strip any residual block defensively).
2. **Constrain, don't request.** `llama-server` compiles the JSON schema into a GBNF grammar and
   masks every token that would break it. Prompt-only "return JSON" fails on a 0.6B model.
3. **Never on the hot path.** 1–2 s is a fallback, not a turn. The turn manager emits a `thinking`
   event at 400 ms so the wait is explained.

Alternatives considered: **LFM2.5-350M** (~212 MB, built for extraction, fastest) — the pick if
Qwen3's 400 MB or 2 cores is too much; **Gemma 3 270M** — smallest viable, but near-useless until
fine-tuned; **Needle 2 (45M)** — remarkable size, but a ~256-token input cap and too little
production evidence. Qwen3-0.6B wins on robustness, multilingual headroom (the day we pass Hindi
text through it), and Apache-2.0 licensing.

**Latency honesty:** on a 2-core box, `api` and `llm` compete. If the local LLM is enabled on 2
cores, p95 will exceed 1.5 s. Documented, measured, and why the profile is opt-in.

### 3.5 Entity resolution

The LLM returns *names*; the server returns *ids*.

```
"chawal" → items where business_id = ? and (name_normalized = ? or aliases ∋ ?)
        → 1 exact match  → resolve
        → 2–3 fuzzy      → clarify (D4)
        → 0 matches      → offer "naya item banao?" with the parsed name
```

Never let the model choose an id from a list it was given — a hallucinated ObjectId is a write to
the wrong customer's ledger.

---

## 4. Text to speech

| Provider | When | Notes |
|---|---|---|
| `off` | No Sarvam key (default in Demo) | Silent Mode; prompts render as text, confirmation is Yes/No |
| `sarvam` | `SARVAM_API_KEY` present | Bulbul, Hindi + English voices, streaming; first byte ~150 ms |
| `browser` | Explicit opt-in | Web Speech API; free but inconsistent quality and voice availability |

Rules:

- Speech is generated **per sentence**, not per message, so barge-in can resume cleanly at a
  sentence boundary.
- The `readback` string is composed server-side from the confirmed record, never by an LLM — the
  amount spoken must be the amount stored, digit for digit.
- Numbers are spoken in the user's language using the same numeral lexicon as the parser, in the
  reverse direction.
- Long lists (a 6-line invoice) are summarised: "chhe line, total paanch hazaar" — never read line by
  line.

---

## 5. Latency budget

| Path | Composition | Total |
|---|---|---|
| Happy path, Silent Mode | endpoint 350 + flush 25 + STT 90 + parse 2 + resolve 8 + validate 3 | **~480 ms** |
| Happy path, TTS on | above + TTS first byte 150 | **~630 ms** |
| LLM fallback (cloud), TTS on | 350 + 25 + 180 + 250 + 30 + 10 + 150 | **~995 ms** |
| LLM fallback (local), Silent | 350 + 25 + 90 + 900 + 30 + 10 | **~1.4 s** |

The `thinking` event fires at 400 ms on any path that will exceed ~700 ms, so perceived latency is
always explained.

---

## 6. Evaluation

Accuracy claims are worthless without a corpus. `scripts/eval` runs a fixed set of recorded
utterances through the full pipeline and fails CI on regression.

### 6.1 Corpus

| Set | Size (MVP) | Content |
|---|---|---|
| `en-clean` | 40 clips | Enumerated English commands, studio quiet |
| `en-accent-in` | 40 clips | Indian-accented English, shop ambience |
| `hi-clean` | 30 clips | Hindi, Sarvam only |
| `hi-mixed` | 30 clips | Hinglish code-mixing, Sarvam only |
| `adversarial` | 20 clips | Fan noise, TV, two speakers, very soft voice |

Clips are recorded by us, with consent, and stored **outside** the repo (they contain no customer
data, but they are still voices). A manifest with hashes lives in the repo.

### 6.2 Metrics and gates

| Metric | Gate |
|---|---|
| Intent accuracy | ≥ 92% on `en-clean`, ≥ 80% on `en-accent-in` |
| Slot F1 (qty, unit, amount, name) | ≥ 0.90 / ≥ 0.75 |
| **Money-error rate** (amount or mode wrong after confirmation) | **0** — hard gate |
| End-to-end task success (transcript → committed record) | ≥ 85% / ≥ 70% |
| p95 turn latency | ≤ 1.5 s |

The money-error gate is zero because a single wrong amount that gets confirmed is a trust-ending
event. Any change to the parser, lexicon, or prompt that moves it above zero fails the build.

### 6.3 Failure taxonomy

Every failed turn is labelled with one code, stored in `voice_sessions.failures`:

`NO_SPEECH` · `LOW_CONFIDENCE` · `PARSE_FAILED` · `INTENT_AMBIGUOUS` · `ENTITY_NOT_FOUND` ·
`ENTITY_AMBIGUOUS` · `MONEY_AMBIGUOUS` · `VALIDATION_FAILED` · `PROVIDER_TIMEOUT` · `PROVIDER_ERROR`

The distribution of these codes is the roadmap. If `LOW_CONFIDENCE` dominates, we work on audio
conditioning; if `ENTITY_NOT_FOUND` dominates, on aliases; if `MONEY_AMBIGUOUS` dominates, on cue
phrasing in the UI.

---

## 7. Post-MVP model work, in priority order

1. **Fine-tune Moonshine Tiny on Indian-accented English.** Highest leverage per hour spent. Target:
   halve the accent gap on the `en-accent-in` set.
2. **Fine-tune the intent parser as a small classifier** (distilled from the LLM's correct outputs)
   to replace the LLM fallback for the top 20 phrasings.
3. **Add Hindi to the local model** only if Sarvam latency or cost becomes the constraint — the
   local path is intentionally English-only.
4. **Speaker separation** for the two-people-talking-at-the-counter case. Not solvable cheaply now.
