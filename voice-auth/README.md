# voice-auth — speaker verification microservice

A small FastAPI service that performs **1-to-1 speaker verification**: it stores a voiceprint
per user and answers *"is this utterance from the enrolled owner?"* with a cosine similarity
score. It backs the optional **voice lock** feature in the main API (`api/internal/voiceauth/`).

- Model: [WeSpeaker ResNet34](https://github.com/k2-fsa/sherpa-onnx/releases/tag/speaker-recongition-models)
  ONNX via [sherpa-onnx](https://github.com/k2-fsa/sherpa-onnx), pre-downloaded at image build
- Audio: any format (`opus`, `webm`, `ogg`, `mp3`, `m4a`, `wav`) — converted to 16 kHz mono with ffmpeg
- Storage: voiceprints as JSON in a named volume; nothing leaves the machine

## Endpoints

| Method | Path | Purpose |
|---|---|---|
| GET | `/health` | Liveness (used by the Compose healthcheck) |
| POST | `/enroll` | Store/replace a user's voiceprint from an audio upload |
| POST | `/verify` | Verify an utterance against a user's stored voiceprint |
| DELETE | `/users/{user_id}` | Delete a voiceprint (also fired when a user disables voice lock) |

All three are protected by an `X-API-Key` header when `VOICE_AUTH_API_KEY` is set.

## Run

```bash
cd voice-auth
VOICE_AUTH_API_KEY=$(openssl rand -hex 16) docker compose up -d --build
```

Then point the main API at it (see `.env.example` in the repository root):

```bash
VOICE_AUTH_URL=http://host.docker.internal:8000
VOICE_AUTH_API_KEY=<the same key>
VOICE_AUTH_THRESHOLD=0.51   # optional cosine cutoff, empty = service default
```

## Configuration

| Variable | Default | Meaning |
|---|---|---|
| `VOICE_AUTH_API_KEY` | *(empty)* | Shared secret; empty disables key checks |
| `DEFAULT_THRESHOLD` | `0.51` | Cosine-similarity cutoff for a verified match |
| `ONNX_THREADS` | `2` | CPU threads for the embedding model |
| `MODEL_PATH` | WeSpeaker ResNet34 | Embedding model inside the image |
| `DB_FILE` | `/app/data/voiceprints.json` | Voiceprint store (named volume) |

> ⚠️ Voiceprints are biometric data. The volume lives only on the machine running this
> container; keep it that way, and use the `DELETE /users/{id}` endpoint when a user
> disables voice lock in the CRM settings.
