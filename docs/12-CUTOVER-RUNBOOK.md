# Cutover and rollback runbook — conversational voice

Status: **§0 code tasks are complete.** Only the manual live browser smoke
check remains before deploying. There is no `SARVAM_STREAMING` flag: the
streaming gateway is the only voice path.

---

## 0. Client and server protocol unification — complete

The gateway and the browser now speak one contract, and it is the only contract:

| Direction | Frame |
|---|---|
| → server | binary PCM16 |
| → server | `{"type":"text"}` / `{"type":"barge_in"}` |
| ← client | `ready`, `partial`, `final`, `speaking`, `idle` |
| ← client | `audio` (base64, tagged `turn_seq` / `sentence_index`) |
| ← client | `flush_audio`, `interrupted`, `error` |

What is in place:

* `web/lib/voice.ts` delegates every server frame to `handleServerFrame` and
  plays audio through the gapless `WebAudioSink`; the legacy `proposal`,
  `clarify` and `answer` dispatch and cards are deleted from `voice.ts`,
  `voice/page.tsx` and `VoiceDock.tsx`.
* `web/lib/voiceStream.ts` holds the framework-free protocol core
  (`TurnTracker`, `AudioQueue`, `bargeIn`), covered by 7 Node tests.
* Both voice surfaces (the full console and `VoiceDock`) request
  `echoCancellation`, `noiseSuppression` and `autoGainControl` on
  `getUserMedia` alongside the 16 kHz mono capture used for PCM.
* Both surfaces compute frame RMS in `onFrameProcessed`. While the assistant is
  `speaking`, RMS above `0.03` for 120 ms calls `bargeInNow()` exactly once:
  playback stops locally first, then `{"type":"barge_in"}` is sent. The timer is
  cleared on `idle`/`interrupted`, and capture resumes for the interrupting
  utterance.
* The voice console and the dock render interim captions live, lock them on
  `interim: false`, and drop any transcript whose `turn_seq` is older than the
  active turn. Both show a Speaking…/Interrupted — listening… status indicator.
* Confirmation is **voice-only**: the assistant speaks a readback and the owner
  answers *"haan"*. There is no clickable confirmation card on the voice
  console. The server verifier still refuses any quantity or price that was not
  actually spoken.

Code tasks:

- [x] Mic constraints (`echoCancellation`, `noiseSuppression`, `autoGainControl`,
      mono) on every capture path.
- [x] Debounced RMS barge-in while speaking, one frame per turn, reset on
      idle/interrupted.
- [x] `speaking` / `idle` / `interrupted` subscription and status indicator in
      both voice surfaces.
- [x] Interim captions with `turn_seq` staleness protection in both surfaces.
- [x] `make voice-protocol`, `make voice-eval`, `tsc` and the production build
      green.

Remaining before cutover:

- [ ] Manual live browser smoke in Chrome with a real microphone (§3). If it
      passes, deploy the release image (§2); there is no flag to flip.


---

## 1. Preconditions

* `SARVAM_API_KEY`, `GROQ_API_KEY` (or `LLM_API_KEY`) present.
* `LLM_MODEL=openai/gpt-oss-120b`. `llama-3.3-70b-versatile` is **not on this
  account** and rejects tool calls; the API warns at startup if it is set.
* `SARVAM_TTS_SPEAKER_HI` / `SARVAM_TTS_SPEAKER_EN` set (defaults:
  `sanchita_hi_assistant`, `simran_en_customer`).
* Client and server from the same release are deployed.
* Rollback verified once in staging.

The API refuses to start without the speech and LLM keys
(`config.Validate`), and logs warnings for known-bad settings. There is no
streaming-mode flag to configure.

## 2. Cutover

```bash
# 1. Take a database snapshot (no schema changes are involved, but bills are money)
scripts/backup.sh                       # or your usual dump

# 2. Pre-flight, tag rollback images, deploy api+web, and verify voice health.
#    The script tags the currently running images as :rollback-pre-streaming
#    before replacing them, then checks /healthz, /v1/voice/stats and a live
#    /ws/voice `ready` handshake.
CUTOVER_EMAIL=you@example.com CUTOVER_PASSWORD='...' ./scripts/cutover-verify.sh
# or, if you already have a session:
VOICE_COOKIE='vocalflow_session=...' ./scripts/cutover-verify.sh
# verify an already-deployed stack without rebuilding:
SKIP_DEPLOY=1 VOICE_COOKIE='...' ./scripts/cutover-verify.sh
```

The script also prints the two rollback image tags. Alternatively, deploy
manually and then run the checks:

```bash
docker compose up -d --build api web
curl -fsS localhost:8080/healthz
curl -fsS localhost:8080/v1/voice/stats
docker compose logs --tail=50 api | grep -E 'conversational gateway enabled|startup:'
curl -s localhost:8080/v1/meta | python3 -m json.tool | grep -A2 '"stt"'
```

Expected: `voice: conversational gateway enabled`, `/v1/meta` shows
`modes.stt.name=sarvam`, `available=true`, and `/v1/voice/stats` returns the five
voice counters.

## 3. Live smoke (5 minutes)

0. Run the opt-in vendor suite (real Sarvam STT/TTS, real Groq, real Mongo):

   ```bash
   make voice-live-smoke
   ```

   It performs three round-trips: a multi-item Hinglish invoice with a spoken
   readback and *"haan"* commit; a read query with a < 200 ms Mongo read; and a
   mid-reply barge-in with clean draft rollback. It skips when the provider keys
   are unset.

1. Open the voice console and speak: *"Shyam ka bill bees packet biscuits tees
   rupaye"* → transcript appears, then a spoken question.
2. *"bas, pakka karo"* → confirmation question is **spoken**.
3. *"haan"* → billed ack speaks the amount in two forms; the bill exists in
   `/invoices`.
4. Speak again **while the bot is talking** → playback stops mid-sentence, and the
   draft is unchanged (no partial bill).
5. Say *"yaad rakho Shyam ko pandrah din ka udhaar"* → readback → *"haan"* →
   reopen the session → ask *"Shyam ka udhaar?"* → the fact is recalled.

## 4. Rollback (no schema change)

Rollback is redeploying the previous container image. `scripts/cutover-verify.sh`
tags the running api/web images as `:rollback-pre-streaming` before deploying the
new build. There is no flag to flip and no alternate voice path.

```bash
# Put the saved tag back on the service image, then recreate without building.
repo=$(docker inspect --format '{{.Config.Image}}' "$(docker compose ps -q api)" | sed 's/:[^:]*$//')
docker tag "${repo}:rollback-pre-streaming" "${repo}:latest"
docker compose up -d --force-recreate --no-build api web
docker compose logs --tail=20 api | grep -c 'conversational gateway enabled'   # expect 1
```

Nothing is migrated, no collection is dropped, no document is rewritten. Bills
and payments committed by the current release remain valid.

## 5. What rollback does **not** undo

* Bills and payments already committed stay committed. Reverse them through void,
  not by redeploying.
* `memories` and `session_summaries` stay in the database. They are inert if the
  previous image predates the memory tiers and can be inspected or deleted
  independently.


## 6. Post-cutover checks

| Check | Command |
|---|---|
| Health | `curl -s localhost:8080/readyz` |
| Provider modes | `curl -s localhost:8080/v1/meta` |
| Voice counters | `curl -s localhost:8080/v1/voice/stats` |
| Turn telemetry | `docker compose logs api \| grep '"msg":"voice.turn"' \| tail` |
| Vendor smoke | `make voice-live-smoke` |
| Error rate | `docker compose logs api \| grep -c '"level":"ERROR"'` |
| Stuck drafts | Redis keys `voice:turns:*` should expire within the session TTL |

`/v1/voice/stats` returns process-local counters:

```json
{
  "active_sessions": 0,
  "turns_completed": 0,
  "turns_barge_in": 0,
  "stt_reconnects": 0,
  "tts_errors": 0
}
```

Every settled, interrupted or failed turn logs one `voice.turn` line with no
transcript or customer data:

| Field | Meaning |
|---|---|
| `turn_seq` | Monotonic turn number in the session |
| `turn_outcome` | `committed`, `read`, `clarify`, `barge_in` or `error` |
| `stt_to_brain_ms` | Final transcript → brain start |
| `brain_ms` | Brain + tool execution |
| `first_audio_ms` | Turn start → first TTS audio frame (`-1` if none) |
| `total_turn_ms` | Turn start → settle/rollback |
| `prompt_bytes` | Latest prompt size |
| `prefix_hash` | Static system + tool-schema hash; must stay stable per release |

If `turns_completed` stops rising while `active_sessions` is non-zero, inspect the
`voice.turn` outcomes and the API error log before rolling back.
