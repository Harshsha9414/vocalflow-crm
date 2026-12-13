# Speaker verification (voice lock) — design

- **Date:** 2026-12-13
- **Status:** Implemented (2026-12-13)
- **Branch:** `feat/conversational-crm-phase-0`
- **Related:** [conversational CRM design](2026-12-13-conversational-crm-design.md), `api/internal/voice/gateway.go`, `api/internal/httpapi/gateway_wire.go`, `web/app/(workspace)/settings/page.tsx`, `web/lib/voice.ts`
- **External service:** `voice-auth-service` (Python, `http://localhost:8000` on the host; `http://host.docker.internal:8000` from the API container)

## 1. Intent

Add an optional per-user **voice lock** so that, once the owner enrolls their voice, a voice command is only executed if the live audio matches the enrolled voiceprint. The check is server-side, uses the authenticated `user_id`, and fails closed: a mismatch, a malformed response, a timeout, or an unreachable service must never let a command reach the brain or a money write.

The feature is a safety net for the owner's own account. It is **1-to-1 verification**, not identification across users, and it does not transcribe or evaluate speech content.

## 2. Goals

- Enroll a user's voice with one 10-second recording from Settings.
- Store the enrollment as a 256-d embedding in the Python service, keyed by the user's Mongo ID.
- On every **spoken conversation turn**, verify the utterance audio before `Reply` runs.
- Block the turn with a clear “User not verified.” message when verification fails.
- Make the behavior opt-in per user and removable at any time.
- Keep the API key and voiceprints server-side; never expose them to the browser.
- Keep the feature additive: no audio retention in the Go API, no new database collection, no change to existing voice turns when the lock is off.

## 3. Non-goals

- Speaker identification across all users (1-to-N).
- Wake-word or liveness detection.
- Verifying typed commands, on-screen buttons (`Finalize`, `Cancel`), or onboarding dictation.
- Transcribing or storing the enrollment recording beyond the forward to the Python service.
- A per-business shared voice lock. The voiceprint is tied to one user.
- Changing the existing confirmation gate, draft logic, or tool permissions.

## 4. Anti-goals

- **Fail open.** If the verification service is down or returns an unexpected response, the voice turn must be blocked, not allowed.
- **Client-supplied identity.** The service must receive the `user_id` from the authenticated session, never from a query parameter or request body.
- **Client-side enforcement.** A malicious client must not be able to skip verification by not calling the service.
- **Raw audio persistence.** No WAV/webm files written to disk or object storage by the Go API.
- **Logging audio or API keys.** Log only the outcome, similarity score, threshold, and a session identifier.

## 5. Current state (what the change touches)

- The browser VAD records one utterance and sends 16 kHz mono PCM16 frames over `/ws/voice`; it sends `start` when speech begins, the audio frames after speech ends, and `utterance_end` after the frames.
- `Gateway.Serve` authenticates the socket and builds `SessionInfo` with `UserID` and `BusinessID`.
- `readLoop` writes binary frames to the live Sarvam STT session, applying the echo gate.
- `onFinal` buffers final transcripts and arms a final-gap timer; `dispatch` joins the text and calls `runTurn`.
- `runTurn` begins a voice turn, then calls `Gateway.Reply` (the brain) and speaks the reply.
- `users` has no preference fields; `mePayload` returns user + business + onboarding.
- Settings are business-level today. The owner is the only user per business (`role: "owner"`), but the voiceprint is per user.

The natural enforcement point is `runTurn`, between `Manager.Begin` and `Reply`. The audio buffer is filled by `readLoop` from the same frames the STT receives, so verification checks exactly what the recogniser heard.

## 6. Decisions already taken

| Decision | Choice | Why |
|---|---|---|
| Short-command policy | **Hybrid** | Every utterance with at least 2s of speech is verified. A short utterance (the service returns 400 “speak at least 2 seconds”) is allowed only within the current session's trust window opened by a successful verification. |
| Trust window | **5 minutes**, refreshed by each successful verification | Long enough to make “haan” usable, short enough that a walk-away does not leave the account open. Cleared on a mismatch, a 404, or a new socket. |
| Coverage | **Voice conversation turns only** | Typed commands, on-screen buttons, and dictation keep working. This is the user's explicit choice. |
| Turn-off behavior | **Delete the voiceprint** | Turning the lock off calls the service's `DELETE /users/{user_id}` and clears the flag. Re-enabling requires recording again. |
| Flag location | **`users` document** | The service keys voiceprints by `user_id`; a business-level flag would be wrong as soon as staff roles exist. |
| Enforcement location | **Server-side gateway before the brain** | Trusted identity, same audio as STT, cannot be bypassed by the client, and a failure cannot reach a tool. |

## 7. Approaches considered

### 7.1 Where to enforce

- **Client-side before sending audio.** Rejected: the API key would have to reach the browser, the client could skip the call, and the browser does not have the exact PCM stream the server sees.
- **Server-side after the brain reply.** Rejected: the brain and tools would already have run. Even though money writes need confirmation, a read or a draft mutation could happen before the check.
- **Server-side in `runTurn` before `Reply`.** Chosen. The gateway owns the authenticated identity, the utterance audio, and the turn context; a blocked turn is rolled back before anything else runs.

### 7.2 How to capture the audio for verification

- **Buffer the same binary frames the STT receives.** Chosen. No extra client work, no second recording prompt, and the audio is exactly what the recogniser heard. The buffer is capped at 10 seconds of 16 kHz PCM16 (320,000 bytes), memory-only, and reset per utterance.
- **Re-record on the client for verification.** Rejected: a second prompt per command and a new client protocol.
- **Send a rolling 10-second ambient buffer with every command.** Rejected: it would mix previous speech into the check, weakening the match, and it sends more audio than needed.

### 7.3 Enrollment capture

- **`MediaRecorder` (webm/opus on Android Chrome, m4a on Safari) forwarded as-is.** Chosen. The Python service already converts `.wav`, `.webm`, `.ogg`, `.opus`, `.mp3`, `.m4a` with ffmpeg; preserving the filename extension is the documented contract. The browser stops at 10 seconds.
- **WebAudio PCM captured in the browser and encoded as WAV.** Viable, but more code and another audio path. The service converts webm/opus fine; we can add a WAV fallback later if a browser lacks `MediaRecorder`.

### 7.4 Short-command policies

- **Strict per command.** Every utterance must contain 2s+ of active speech. Strongest, but “haan”, “cancel”, and “theek hai” are rejected until the owner says a full sentence. Rejected for this product's confirmation flow.
- **Session unlock.** Verify once, then trust the whole session. Convenient, but an unattended session stays open for its duration.
- **Hybrid.** Chosen. Long utterances are always checked; short ones ride a short, explicitly opened window. A mismatch clears the window immediately, so a different speaker cannot keep using it after a long command.

## 8. Design

### 8.1 Data model

Add two fields to `models.User` (Mongo `users`; the validator is permissive, so no migration is required):

```go
VoiceVerificationEnabled bool       `bson:"voice_verification_enabled,omitempty"`
VoiceEnrolledAt          *time.Time `bson:"voice_enrolled_at,omitempty"`
```

`userDTO` exposes them as `voice_verification_enabled` and `voice_enrolled_at`. `mePayload` already returns the user, so no other read path changes.

The Go API stores **no audio and no embedding**. The embedding lives only in the Python service (`DB_FILE`, persisted in its Docker volume).

### 8.2 Configuration

Add to `config.Config` and `config.Load`:

| Env | Default | Purpose |
|---|---|---|
| `VOICE_AUTH_URL` | `http://localhost:8000` | Service base URL. In Compose use `http://host.docker.internal:8000`. |
| `VOICE_AUTH_API_KEY` | empty | Shared secret sent as `X-API-Key`. Empty disables the feature. |
| `VOICE_AUTH_THRESHOLD` | empty | Optional cosine threshold. Empty lets the service use its `DEFAULT_THRESHOLD` (0.51). Invalid values are ignored with a boot warning. |
| `VOICE_AUTH_TIMEOUT_MS` | `6000` | Dedicated HTTP client timeout. |
| `VOICE_AUTH_TRUST_SECONDS` | `300` | Hybrid trust window. |

The feature is optional: `Config.Validate` does **not** require these keys. If `VOICE_AUTH_API_KEY` is set but the service is unreachable, the API still boots and logs a warning.

`docker-compose.yml` adds `extra_hosts: ["host.docker.internal:host-gateway"]` to the `api` service so the published port on the host is reachable from the container on Linux as well as Docker Desktop. The Python container is not added to this Compose file because its build context is not in this repository.

### 8.3 `internal/voiceauth` client

A small, testable HTTP client with a dedicated `http.Client{Timeout: 6s}`:

```go
type Client struct { /* baseURL, apiKey, threshold, http */ }

type EnrollResult struct {
    Status         string `json:"status"`
    UserID         string `json:"user_id"`
    ChunksAveraged int    `json:"chunks_averaged"`
}

type VerifyResult struct {
    Verified        bool    `json:"verified"`
    ActionAllowed   bool    `json:"action_allowed"`
    SimilarityScore float64 `json:"similarity_score"`
    ThresholdUsed   float64 `json:"threshold_used"`
    UserID          string  `json:"user_id"`
}

func (c *Client) Enroll(ctx context.Context, userID string, audio []byte, filename string) (EnrollResult, error)
func (c *Client) Verify(ctx context.Context, userID string, pcm []byte) (VerifyResult, error)
func (c *Client) Delete(ctx context.Context, userID string) error
func (c *Client) Health(ctx context.Context) (HealthResult, error)
```

Rules:

- Every protected call sends `X-API-Key`.
- `/enroll` uses multipart field **`audios`** (one file) and `user_id`; the filename keeps its original extension.
- `/verify` uses multipart field **`audio`**, filename `utterance.wav`, and `user_id`; it sends `threshold` only when configured.
- `Verify` wraps the gateway's raw PCM16 bytes in a RIFF/WAVE header at 16 kHz mono. Add an in-memory encoder to `internal/audio` (the existing `WritePCM16WAV` can share it).
- `/users/{user_id}` DELETE is idempotent: a 404 means already gone and is treated as success.
- Typed errors: `ErrUnauthorized`, `ErrNotEnrolled`, `ErrTooShort`, `ErrInvalidAudio`, `ErrUnavailable`, with the service's `detail` retained for the user-facing message.
- **400 discriminator.** The service document has no machine-readable error code, only `{"detail": "..."}`. Classify a verify 400 as `ErrTooShort` only when the detail contains a recognised phrase (`"at least 2 seconds"`, `"at least 2.0s"`, `"2 seconds"`, or `"2.0s"`, case-insensitive). Any other 400 is `ErrInvalidAudio` and fails closed. If the service changes its wording, the safe failure is a blocked turn, not an unverified turn.
- **Confirmed live (2026-12-13).** Against the running `voice-auth-service`: an unknown `user_id` returns `404 {"detail":"User voiceprint not found"}`; the enrolled test user with a 0.5s silent WAV returns `400 {"detail":"Speak for at least 2 seconds to verify."}`. The service checks the voiceprint before duration, so a 404 means “not enrolled” regardless of clip length; the hybrid must map 404 to `VOICE_ENROLLMENT_REQUIRED`, not to “too short”.
- **Contract source.** The service's source/OpenAPI is not in this repository; the API and `/health` behaviour above are taken from the service specification supplied by the owner. The manual acceptance test is the check that the live wording still matches.
- Never log the API key, audio, or the raw `detail` for 401s.
- Normalise a trailing slash on the base URL.

### 8.4 Enrollment and disable endpoints

Both are authenticated and use `userIDFrom(ctx)`; neither accepts a user ID from the client.

**`POST /v1/me/voice/enroll`** (`multipart/form-data`)

1. Rate-limit softly per user (10 attempts/hour) so a flaky recording does not hammer the service.
2. Cap the body at 8 MB, parse multipart, read field `audio`.
3. Preserve the extension from the upload filename; allow `.wav`, `.webm`, `.ogg`, `.opus`, `.mp3`, `.m4a`, `.mp4`; default `.webm` when the name has no extension. Never use the filename as a path.
4. Call `voiceauth.Enroll(ctx, uid.Hex(), data, filename)`.
5. On success: set `voice_verification_enabled = true`, `voice_enrolled_at = now`; write an audit event `voice.enroll` (business-scoped, no audio); return `{enabled: true, enrolled_at, chunks_averaged}`.
6. On a service 400 (speech too short / decode failure): return `422 VOICE_ENROLLMENT_REJECTED` with the service's detail, and leave the existing flag/voiceprint untouched.
7. On 401/5xx/network/timeout: return `503 VOICE_UNAVAILABLE` (“Voice verification is unavailable right now. Try again.”).
8. If the client was not configured (`voiceauth == nil`): `503 VOICE_UNAVAILABLE`.

**`DELETE /v1/me/voice`**

1. Set `voice_verification_enabled = false` and clear `voice_enrolled_at` first, so the lock stops gating even if the service is down.
2. Call `voiceauth.Delete(ctx, uid.Hex())`. A 404 is success.
3. Write an audit event `voice.disable`.
4. Return `{enabled: false, voiceprint_deleted: true}`. If the delete failed, return `200` with `voiceprint_deleted: false` and a `warning`; the flag is still off and the next enrollment overwrites the old print.

`GET /v1/me` exposes the new user fields. `GET /v1/meta` adds `voice_verification: {available: <client configured>}` so Settings can show or disable the control without a live health call.

### 8.5 Gateway enforcement (the core)

`SessionInfo` gains:

```go
RequireSpeakerVerification bool
```

`gatewayWS` sets it from `user.VoiceVerificationEnabled`. The gateway gains:

```go
type SpeakerVerifier interface {
    Verify(ctx context.Context, userID string, pcm []byte) (SpeakerCheck, error)
}

type SpeakerCheck struct {
    Allowed     bool
    Reason      string // "ok" | "mismatch" | "too_short" | "not_enrolled" | "unavailable"
    Score       float64
    Threshold   float64
}

type Gateway struct {
    // ...
    Verifier SpeakerVerifier // nil means the feature is not configured
    TrustWindow time.Duration // default 5m
}
```

The `voiceauth.Client` is adapted to this interface in `main.go` (or a tiny adapter package) so the `voice` package does not import the HTTP client.

**Buffer.** `gwSession` gets a memory-only buffer guarded by its own mutex. The security invariant is: **only `dispatch` consumes the audio; no client control message can clear it.**

- On each binary frame that passes the echo gate: if `RequireSpeakerVerification`, append up to 10s (320,000 bytes). `hadAudio = true`.
- On `utterance_end` (a new case in `readLoop`): snapshot the buffer and start `Verify` in the background with a 6s context. The snapshot records the byte length it covered; the buffer itself is **not** cleared.
- Because verification starts at `utterance_end`, it overlaps the 900 ms final-gap wait and usually finishes before `dispatch`.
- `start`, `barge_in`, and typed `text` do **not** clear the buffer or cancel an in-flight check. `start` only updates language/dictation; `barge_in` only cancels the currently speaking turn. This closes the race where a client could send `start` (a message the normal client also uses for typed turns) after `utterance_end` and drop the pending voice check. See §8.5.1.
- If the client never sends `utterance_end`, `dispatch` starts the check from the current buffer; this keeps older clients safe.

**Dispatch.** `dispatch` takes the whole buffer accumulated since the previous dispatch and clears it. If the early check's snapshot length equals the buffer length, reuse its result; otherwise start a new check on the full buffer and wait. `hadAudio` is `len(buffer) > 0` at that moment. This guarantees the check covers every audio frame that belongs to the pending transcript, even if extra control messages arrived during the final gap.

**8.5.1 Protocol hardening (why the buffer is not reset on `start`)**

The client sends `start` for both voice and typed turns. `onFinal` and the 900 ms `dispatch` timer are independent of the message loop. A client could therefore send `utterance_end` (audio captured, check started) and then a `start` or `text` message before `dispatch`; if `start` reset `hadAudio`, the joined turn would skip verification. The rule above removes that path:

- The buffer is only cleared by `dispatch`, after the check result is consumed.
- A pending transcript always dispatches with the audio captured since the last dispatch; if any audio exists, verification is required.
- A typed turn is simply a turn with no audio. Because typed commands are outside the chosen voice-only coverage, they are allowed without a check. A turn that mixes voice audio and typed text still has audio and is checked.

This keeps the anti-goal "a client cannot skip verification by not calling the service" true for every turn that contains speech.

**`runTurn` order:**

1. `Manager.Begin` and identity as today.
2. If `RequireSpeakerVerification` and `hadAudio`:
   - If `Verifier == nil`, treat as `unavailable`.
   - Otherwise wait for the pending `Verify` (or start one from the captured PCM).
   - Apply the hybrid policy below.
   - On a block: send the error frame, speak the message through the existing TTS pool, `Manager.Rollback`, and return **before** `Reply`.
3. Only on allow: call `Reply` and settle as today.

**Hybrid policy:**

| Service result | Behavior |
|---|---|
| 200, `verified && action_allowed` | Allow; set `verifiedUntil = now + TrustWindow`; refresh on every success. |
| 200, not allowed | Block “User not verified.”; clear `verifiedUntil`. |
| 400, detail says “speak at least 2 seconds” | If `now < verifiedUntil`, allow (short command inside the window). Otherwise block “User not verified. Please say the full command — at least two seconds.” |
| 400, any other detail (invalid/undecodable audio) | Block; clear `verifiedUntil`. Fail closed. |
| 404 (not enrolled) | Block; clear `verifiedUntil`; use `VOICE_ENROLLMENT_REQUIRED` so the UI can point to Settings. |
| 401, 5xx, timeout, network, malformed JSON | Block; clear `verifiedUntil`; `VOICE_UNAVAILABLE`. Fail closed. Do not reveal the upstream detail. Clearing the window means a recovered service requires a fresh long verification rather than letting a short command ride a pre-outage window. |

The window is per `gwSession` (per WebSocket), not persisted. A reconnect, a new socket, or turning the lock off/on starts with no trust. That is deliberate: a new socket must prove the voice again.

**What counts as a voice turn:** a turn is a voice turn when the buffer accumulated since the previous dispatch contains audio (`hadAudio`). A typed `text` message or a `finalize`/`cancel` control that arrives with no pending audio bypasses the check, matching the chosen voice-only coverage. If any audio is pending, the turn is checked even when a typed message is joined into it. Dictation (`info.Dictation`) never buffers or verifies.

**Failure message and speech:**

Send an error frame the existing clients already understand:

```json
{
  "type": "error",
  "code": "VOICE_NOT_VERIFIED",
  "message": "User not verified.",
  "message_en": "User not verified.",
  "message_hi": "आपकी आवाज़ की पुष्टि नहीं हुई।",
  "retryable": true,
  "escalate": false
}
```

`escalate` is always `false`: verification failure must not auto-open the typed fallback. The gateway also speaks the localized message through the existing TTS pool (best-effort; a TTS failure still leaves the error frame). The voice page and `VoiceDock` already read `message_en`; no protocol change is needed.

`VOICE_ENROLLMENT_REQUIRED` uses the same shape with a message telling the owner to record their voice in Settings.

**Logging.** Log one line per checked turn with the session ID, outcome reason, similarity score, and threshold. Never log the audio, the user's name, or the API key. The score is the tuning signal: if legitimate owners sit just below 0.51, lower the threshold; if impostors pass, raise it.

### 8.6 Settings UI

`web/app/(workspace)/settings/page.tsx` gets a `VoiceLockSettings` client component inside the existing Voice section:

- **Off:** a toggle titled “Enable voice recognition (speaker verification)” with the description “Only your voice can run voice commands on this account.”
- Turning it on reveals the recorder:
  - “Record 10 seconds of your voice. Speak naturally, in any language. There is no fixed sentence.”
  - Start → a 10-second countdown (auto-stop at 10s; an early Stop is allowed after 2s).
  - On stop: “Use this recording” / “Record again”; optional playback.
  - Confirm → `POST /v1/me/voice/enroll` as `multipart/form-data` with the blob and a filename matching its MIME extension (`webm`, `ogg`, `m4a`, `wav`).
- **On:** “Voice lock is on” plus “Record again” (re-enroll, overwrites) and “Turn off” (DELETE).
- Errors show the API message (for example, “Enrollment speech too short (< 2.0s active speech)”).
- If `meta.voice_verification.available` is false, show “Voice verification is not configured on this server” and hide the toggle.
- `VOICE_ENROLLMENT_REQUIRED` is display-only: the existing error handlers already render `message_en`, so no new branch or action button is required. The message tells the owner to open Settings and record again. Adding a deep link to Settings is a later polish item, not part of this change.
- After a successful enroll or disable, reload the page. A reload guarantees every open voice socket reconnects with the new `RequireSpeakerVerification` value; a client-side navigation would leave the persistent `VoiceDock` socket on the old flag.

`web/lib/api.ts`:

- Add `voice_verification_enabled` / `voice_enrolled_at` to `Me.user`.
- Add `voice_verification?: { available: boolean }` to `Meta`.
- Add `enrollVoice(blob, filename)` using a `fetch` that does **not** set `Content-Type` (the browser must set the multipart boundary), with the same error parsing as `request`.
- Add `disableVoice()` returning `{enabled, voiceprint_deleted, warning?}`.

The recorder uses `navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true, channelCount: 1 } })` and `MediaRecorder` with the first supported MIME from `audio/webm;codecs=opus`, `audio/webm`, `audio/ogg;codecs=opus`, `audio/mp4`. If `MediaRecorder` is unavailable, show a clear “This browser cannot record. Try Chrome.” message. No sentence or script is shown.

### 8.7 Privacy and security

- The voiceprint is biometric data. The Go API forwards the 10-second enrollment once and stores only the flag and timestamp. The Python service stores the embedding; its Docker volume already persists `DB_FILE`.
- No raw audio is written to disk, logs, or MongoDB by the Go API. The gateway buffer is capped, memory-only, and discarded after the check.
- The API key is only in the API environment. The browser never receives it and never calls the Python service.
- The `user_id` for enrollment/verification always comes from the authenticated context (`userIDFrom` / `SessionInfo.UserID`).
- The service is reached over the host/Compose network, not exposed publicly. `voicestats` remains PII-free.
- The DPDP notice should name the voice-verification service as a processor and state that the voice embedding is stored until the owner turns the lock off. Turning it off deletes the print.
- The audit log records `voice.enroll` and `voice.disable` with the actor and time, never audio or scores.

### 8.8 Startup and wiring

- `main.go` constructs `voiceauth.New(...)` only when `VOICE_AUTH_API_KEY` is non-empty. It logs “voiceauth: disabled” otherwise.
- A short startup `Health` call runs in a goroutine (3s timeout) and logs the model status and enrolled-user count, or a warning if unreachable. It never blocks startup or fails readiness.
- The unreachable warning includes the configured URL and the hint: “If the API runs in Docker, set `VOICE_AUTH_URL=http://host.docker.internal:8000`.” Enrollment cannot succeed while the service is unreachable, so the lock cannot be newly enabled against a dead URL; the warning protects an already-enabled user after a config change.
- `httpapi.WithVoiceAuth(client)` stores the client on `Handlers` (as a small interface so handler tests can fake it).
- `Gateway.Verifier` is set to the adapter; `Gateway.TrustWindow` comes from `VOICE_AUTH_TRUST_SECONDS`.
- `gatewayWS` reads `user.VoiceVerificationEnabled` into `SessionInfo.RequireSpeakerVerification`.
- `.env.example` documents the new variables; `docker-compose.yml` adds the `extra_hosts` entry.
- README: add a “Voice lock” subsection under Settings/Voice and the env-variable table, including the 2-second requirement and the hybrid window.

## 9. Tests

**`internal/voiceauth` (httptest, no network):**

- `/enroll` multipart has `user_id`, field `audios`, the API key header, and the original filename/extension.
- `/verify` multipart has `user_id`, field `audio`, `utterance.wav`, the API key, and the optional `threshold`.
- The WAV header is RIFF/WAVE, mono, 16-bit, 16 kHz, with the correct data length.
- 200 verified/allowed, 200 mismatch, 400 too-short, 400 invalid audio, 404, 401, 5xx, timeout, and malformed JSON map to the right typed errors.
- DELETE 404 is success.
- The client never includes the API key in an error string.

**Gateway (`internal/voice`):**

- A fake verifier records calls and returns scripted outcomes.
- Verified long utterance: `Reply` runs, and the trust window opens.
- Mismatch: `Reply` does not run; the error frame has `VOICE_NOT_VERIFIED`; the turn is rolled back; the window clears.
- Too short with no window: blocked.
- Too short inside the window: allowed.
- Too short after the window expires: blocked (inject a short `TrustWindow`).
- A long mismatch clears the window, so a following short utterance is blocked.
- Unavailable/timeout: blocked (fail closed), and the window clears.
- `RequireSpeakerVerification` with a nil verifier: blocked.
- Typed `text`, `finalize`, `cancel`, and dictation: verifier not called; existing behavior unchanged.
- **Race regression:** after audio + `utterance_end` but before the final-gap `dispatch`, send `start`, `text`, and `barge_in`; assert the verifier is still called with that audio and a mismatch still blocks the turn. This is the builder-check finding.
- A turn that mixes voice audio and a typed `text` message is still treated as voice and checked.
- Barge-in during a speaking reply: the new utterance is checked; the interrupted reply's cancellation does not clear the new utterance's audio.

**HTTP handlers:**

- Missing file → 422; service 400 → 422 with detail; service 401/5xx → 503; success sets the flag and writes the audit event; disable clears the flag and calls DELETE; a failed DELETE still disables locally and reports `voiceprint_deleted: false`.
- `GET /v1/me` returns the new fields; `/v1/meta` reports availability.
- The user ID is taken from auth even if the multipart body contains a different `user_id`.

**Frontend / manual:**

- `npm run typecheck`.
- In Chrome: enable the lock, record 10 seconds, confirm the enrollment succeeds; speak a 3-second command (allowed); say a short “haan” inside the window (allowed); wait past the window and say “haan” (blocked with the message); speak a long command in a different voice (blocked); type a command (still works); disable the lock (voiceprint deleted, voice commands work again).
- Verify `ENROLLED_USERS` increments on the service's `/health`, and that a wrong voice returns `verified: false`.

## 10. What is left to the builder

- Choose the exact package name/placement for the verifier adapter (`main.go` vs a small `internal/voiceauthadapter`).
- Decide whether the audit events are written for users without a business (skip if no `BusinessID`).
- Pick the exact localized Hindi/Hinglish strings, subject to the existing copy style.
- Decide whether to add verification counters to `GET /v1/voice/stats` (recommended: `speaker_verified`, `speaker_rejected`, `speaker_unavailable`).
- Confirm the MediaRecorder MIME fallback order on the target Android Chrome build during the manual test.
- Confirm the service's real enrollment latency on the pilot machine; if 6s is too tight for 10s audio, raise `VOICE_AUTH_TIMEOUT_MS` rather than changing the code.
- Confirm the live service's 400 detail text during the manual test. If it differs from the documented phrase, add the new phrase to the recogniser list. Never relax the mapping to “any 400 means too short”; that would let undecodable audio ride the trust window.
- The early-check/recheck-at-dispatch bookkeeping (`audioBuf`, `earlyCheck` length) is an implementation detail; the invariant is that the check covers every byte in the turn's buffer and no client message can clear it.

## 11. Acceptance criteria

1. With the lock off, voice behavior is byte-for-byte unchanged (no extra buffering, no extra HTTP calls).
2. With the lock on and no enrollment, voice turns are blocked with a clear “record your voice” message; typed commands still work.
3. A 10-second enrollment with at least 2s of active speech enables the lock; the service reports `enrolled_users` and the user record shows the flag.
4. A verified long utterance executes the command.
5. A different voice on a long utterance is blocked with “User not verified.” and cannot create or confirm any record.
6. A short “haan” is allowed only within 5 minutes of a successful verification. A mismatch clears the window.
7. Killing the Python service blocks all voice commands (fail closed) with a clear message; typed commands still work, and the trust window is cleared.
8. Turning the lock off deletes the voiceprint and commands work without verification again.
9. A client that sends `start`, `text`, or `barge_in` between `utterance_end` and dispatch cannot cause the voice turn to skip verification.
10. A 400 response with an unrecognised detail is blocked, not treated as a short command.
11. No audio, API key, or raw transcript is written to logs or MongoDB.
12. `go test ./...` and `npx tsc --noEmit` pass.

## 12. Known limitations

- **The trust window is a compromise.** A different person can say a short “haan” within 5 minutes of the owner's successful verification. The window is deliberately short and is cleared by any long mismatch, a not-enrolled response, invalid audio, or an unavailable service. If the owner wants zero tolerance, switch to strict per-command and require full-sentence confirmations.
- **Typed commands and screen buttons bypass the lock** by the chosen voice-only coverage. An unlocked screen remains a separate risk.
- **A socket opened before the setting change keeps its old flag.** Enroll/disable reloads the page to force a fresh socket; a client that never reloads is not covered until it reconnects.
- **The trust window resets on reconnect.** A network blip may require one long command to re-open it.
- **The Python service is a separate deployment.** Its data volume must persist; if the voiceprints are lost while the flag stays on, users get `VOICE_ENROLLMENT_REQUIRED` and must re-record.
- **No liveness detection.** A recording of the owner's voice could pass; this design matches the service's capabilities.
