# ADR 0011 — Native conversational voice layer

- **Status:** accepted, implementation started (Phase 0)
- **Date:** 2026-12-08
- **Supersedes:** the deterministic-parser turn machine described in ADR 0010,
  for the conversational path.

## Context

The shipped voice pipeline is `STT → deterministic Go parser → LLM only when the
parser fails`. The parser is a hand-written slot filler with ordered keyword
rules. It works on the phrasings it was written for and fails on everything
else: "Shyam 10 kg wheat" is read as a stock movement while "10 kg wheat Shyam
ke liye bill" is read as a bill. In shop use this shows up as roughly a coin
flip on natural sentences.

Two further problems follow from the same design:

1. Confirmation is a keyword map (`haan`, `theek`, `ok`…). Any confirmation
   phrasing outside the map is dropped or misread.
2. The LLM, when consulted at all, is fed a schema shaped by the parser's own
   limitations, so its understanding is discarded whenever the parser is
   confident and wrong.

Adding phrasings means adding keywords, forever.

## Decision

Replace the voice layer with a native conversational architecture:

```
audio → Sarvam streaming STT → (confirmation gate | conversational brain) →
Go tool layer (draft only) → Decisions gate → Go commit → Sarvam streaming TTS
```

**Zero Go NLU.** Go never classifies intent, generates candidate spans, or
guesses a word. It is a ledger, a tool executor and a security boundary.

**The conversational brain** (Groq, tool calling) holds the dialogue, calls
tools, and speaks. It receives a draft, a bounded window of recent turns, and
retrieved business memory.

**The precision gate** (Gemini Decisions API) answers closed-set questions only:
confirmation, destructive-action consent, and entity disambiguation. It returns
probabilities, not text.

**Audio** is Sarvam for both directions: streaming STT (code-mixed Indian
languages) and streaming TTS.

## Invariants

These are the load-bearing rules. Losing any one of them makes the design unsafe.

1. **The brain cannot touch the ledger.** Every write tool Groq holds mutates the
   Redis draft only. The single path to MongoDB is the Go commit that runs after
   the gate returns `accept`. The tool registry and the commit path are separate
   packages.
2. **Go opens the gate, not the model.** Any draft mutation sets
   `pending_proposal` in Go. The next turn is routed to the gate by a state
   check. The model cannot decide that a confirmation is unnecessary.
3. **Echo gating.** Inbound microphone frames are dropped while TTS is playing,
   plus a tail. A persistent STT socket with a speaker will otherwise transcribe
   the bot and interrupt it forever.
4. **Acknowledgements are templated from the committed record.** No model may
   state an amount it did not read back from the ledger. Amounts above ₹99 are
   spoken in words and digits ("chhah sau rupaye — 600").
5. **Memory is context, never authority.** User-fed memory may inform the
   conversation; it may never auto-fill a price, quantity or customer on a draft.

## Turn safety

Each session carries a monotonic `turn_seq` and a CAS `version`.

* A new utterance claims the session and cancels the in-flight turn's context.
* A stale turn may not write (`ErrStaleTurn`).
* A cancelled turn may restore its snapshot; a turn that completed normally may
  not be rolled back once a newer turn has claimed the session.
* A newer mutation always wins over an older rollback.

## Consequences

* Conversation quality becomes a model property, not a keyword inventory. New
  phrasings need no code.
* Every turn is an LLM turn, so cost is materially higher than the parser path:
  roughly 5–7k input tokens per turn, mitigated by prompt caching and dynamic
  tool subsetting.
* The accounting core (`billing`, `repo`, `models`, `auth`) is untouched. Only
  `httpapi/voice.go`, `internal/nlu/` and the old turn machine are replaced.
* A vendor outage is now a voice outage. A typed escape hatch feeds the same
  pipeline so a broken microphone does not trap the user.
* The old `eval/corpus.json` regresses tools, not conversation. Conversation is
  evaluated with scripted multi-turn scenarios asserted against database state.

## Implementation notes (Phase 0)

* `api/internal/voice` — turn sequence, CAS store (Redis + in-memory), snapshot
  and rollback, echo gate.
* `api/internal/ai/decisions.go` — gate client and the pure threshold logic
  (`InterpretConfirm`, `InterpretDestructive`, `InterpretEntity`).
* `api/cmd/phase0` — harness: `decisions`, `embeddings`, `echo`, `stt`,
  `selfcheck`.
* `scripts/recorder` — browser recorder for the 20-clip eval set.
