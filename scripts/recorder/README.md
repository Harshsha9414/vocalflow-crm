# Eval clip recorder

Records the Phase 0 audio set used to measure Sarvam streaming STT and the
Decisions confirmation gate.

## Run it

From the repository root:

```bash
python3 -m http.server 8099
```

Then open <http://localhost:8099/scripts/recorder/>. `localhost` is required —
the browser only grants microphone access on a secure context, and this page
also needs `crypto.subtle` for clip hashing.

## What it produces

* `bill-01.wav` … `num-03.wav` — 16 kHz mono PCM16, downloaded one per take.
* `manifest.json` — id, category, transcript, expected slots, SHA-256, sample
  rate, duration and byte count for each clip.

Keep the WAV files **out of the repository**. They contain voices. Commit only
`manifest.json`, and store the clips in the shared drive next to the repo, per
the policy in `docs/06-AI-PIPELINE.md` §6.1.

## Recording rules

These clips are the measurement, so the conditions matter:

* record in the shop, fan or cooler running — not in a quiet room;
* hold the phone at counter distance (~30–40 cm), the way the owner actually
  speaks, not close to the mouth;
* read the line once, naturally, without pausing to plan it;
* if you stumble, press **Redo** — a clean take is worth the extra second.

Aim for 2–6 seconds per clip. Under 1.2 s or over 15 s is rejected by the page.

## How the set is scored

| Metric | Gate |
|---|---|
| Item name correct (catalogue vocabulary) | ≥ 18 / 20 |
| Indian number forms (`dedh`, `sawa`, `dhai`, `paune do`) | 20 / 20 |
| Customer name correct | ≥ 18 / 20 |
| Transcript latency for a 5 s clip | < 1.2 s |
| Decisions outcome on the three `conf-*` clips | accept, accept, modify |

`num-03` carries both a total (`dhai sau rupaye`) and a quantity (`paune do
kilo`); it is the hardest clip in the set and the one that catches a provider
that silently rounds spoken fractions.

## Adding lines

Edit `eval/dictation.json`. Keep the `expect` block minimal: it is an assertion
target, not a specification of the whole turn.
