import asyncio
import io
import json
import os
import subprocess
import threading
from contextlib import asynccontextmanager
from typing import Optional

import numpy as np
import sherpa_onnx
import soundfile as sf
from fastapi import FastAPI, File, Form, HTTPException, Security, UploadFile
from fastapi.middleware.cors import CORSMiddleware
from fastapi.security import APIKeyHeader

MODEL_PATH = os.getenv("MODEL_PATH", "/app/models/wespeaker_en_voxceleb_resnet34.onnx")
DB_FILE = os.getenv("DB_FILE", "/app/data/voiceprints.json")
API_KEY = os.getenv("VOICE_AUTH_API_KEY", "")
DEFAULT_THRESHOLD = float(os.getenv("DEFAULT_THRESHOLD", "0.51"))
NUM_THREADS = int(os.getenv("ONNX_THREADS", "2"))

extractor: Optional[sherpa_onnx.SpeakerEmbeddingExtractor] = None
db_lock = threading.Lock()
VOICE_CACHE: dict[str, np.ndarray] = {}

# Registers X-API-Key in Swagger UI (/docs) so the "Authorize" lock button appears
api_key_header = APIKeyHeader(name="X-API-Key", auto_error=False)


def verify_api_key(api_key: Optional[str] = Security(api_key_header)) -> None:
    if API_KEY and api_key != API_KEY:
        raise HTTPException(status_code=401, detail="Invalid or missing X-API-Key")


def load_db_from_disk() -> dict[str, np.ndarray]:
    if not os.path.exists(DB_FILE):
        return {}
    with open(DB_FILE, "r", encoding="utf-8") as f:
        raw = json.load(f)
    return {uid: np.array(vec, dtype=np.float32) for uid, vec in raw.items()}


def save_db_to_disk(db: dict[str, np.ndarray]) -> None:
    os.makedirs(os.path.dirname(DB_FILE), exist_ok=True)
    tmp_file = f"{DB_FILE}.tmp"
    serializable = {uid: vec.tolist() for uid, vec in db.items()}
    with open(tmp_file, "w", encoding="utf-8") as f:
        json.dump(serializable, f)
    os.replace(tmp_file, DB_FILE)


@asynccontextmanager
async def lifespan(app: FastAPI):
    global extractor, VOICE_CACHE
    config = sherpa_onnx.SpeakerEmbeddingExtractorConfig(
        model=MODEL_PATH,
        num_threads=NUM_THREADS,
        provider="cpu",
    )
    if not config.validate():
        raise RuntimeError(f"Invalid Sherpa-ONNX model config at {MODEL_PATH}")

    extractor = sherpa_onnx.SpeakerEmbeddingExtractor(config)

    # Pre-warm ONNX inference graph at startup
    dummy_stream = extractor.create_stream()
    dummy_stream.accept_waveform(sample_rate=16000, waveform=np.zeros(32000, dtype=np.float32))
    dummy_stream.input_finished()
    _ = extractor.compute(dummy_stream)

    with db_lock:
        VOICE_CACHE = load_db_from_disk()

    yield


app = FastAPI(
    title="Speaker Verification API",
    description="1-to-1 Voice Biometric Verification Service for Golang Integration",
    version="1.0.0",
    docs_url="/docs",
    redoc_url="/redoc",
    lifespan=lifespan,
)

app.add_middleware(
    CORSMiddleware,
    allow_origins=["*"],
    allow_credentials=True,
    allow_methods=["*"],
    allow_headers=["*"],
)


def convert_to_16k_wav(audio_bytes: bytes) -> np.ndarray:
    """Converts any audio format (.opus, .webm, .ogg, .mp3, .m4a, .wav) to 16kHz mono float32."""
    process = subprocess.run(
        [
            "ffmpeg",
            "-hide_banner",
            "-loglevel", "error",
            "-i", "pipe:0",
            "-af", "silenceremove=start_periods=1:start_silence=0.1:start_threshold=-38dB:"
                   "stop_periods=-1:stop_duration=0.25:stop_threshold=-38dB,"
                   "dynaudnorm=f=150:g=15",
            "-ar", "16000",
            "-ac", "1",
            "-f", "wav",
            "pipe:1",
        ],
        input=audio_bytes,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        timeout=10,
    )
    if process.returncode != 0:
        err = process.stderr.decode("utf-8", errors="ignore").strip()
        raise HTTPException(status_code=400, detail=f"Audio decoding failed: {err}")

    samples, _ = sf.read(io.BytesIO(process.stdout), always_2d=True, dtype="float32")
    return np.ascontiguousarray(samples[:, 0])


def compute_window_embedding(samples: np.ndarray) -> np.ndarray:
    assert extractor is not None
    stream = extractor.create_stream()
    stream.accept_waveform(sample_rate=16000, waveform=samples)
    stream.input_finished()
    if not extractor.is_ready(stream):
        raise HTTPException(status_code=400, detail="Could not extract speaker features.")

    emb = np.array(extractor.compute(stream), dtype=np.float32)
    norm = np.linalg.norm(emb)
    if norm == 0:
        raise HTTPException(status_code=400, detail="Silent or invalid audio.")
    return emb / norm


def process_enrollment(audio_bytes_list: list[bytes]) -> tuple[np.ndarray, int]:
    embeddings = []
    window_size = 16000 * 3
    step_size = int(16000 * 1.5)

    for audio_bytes in audio_bytes_list:
        mono_samples = convert_to_16k_wav(audio_bytes)
        if len(mono_samples) < 32000:
            raise HTTPException(status_code=400, detail="Enrollment speech too short (< 2.0s active speech).")

        if len(mono_samples) <= window_size:
            embeddings.append(compute_window_embedding(mono_samples))
        else:
            for start in range(0, len(mono_samples) - window_size + 1, step_size):
                embeddings.append(compute_window_embedding(mono_samples[start : start + window_size]))

    centroid = np.mean(embeddings, axis=0)
    centroid = centroid / np.linalg.norm(centroid)
    return centroid, len(embeddings)


def process_verification(audio_bytes: bytes) -> np.ndarray:
    mono_samples = convert_to_16k_wav(audio_bytes)
    if len(mono_samples) < 32000:
        raise HTTPException(status_code=400, detail="Speak for at least 2 seconds to verify.")
    return compute_window_embedding(mono_samples)


@app.get("/health", tags=["System"])
async def health():
    return {
        "status": "ok",
        "model_loaded": extractor is not None,
        "enrolled_users": len(VOICE_CACHE),
    }


@app.post("/enroll", dependencies=[Security(verify_api_key)], tags=["Voice Biometrics"])
async def enroll_user(
    user_id: str = Form(..., description="Unique user ID from your Golang database"),
    audios: list[UploadFile] = File(..., description="One or more audio files (>= 2.0s active speech)"),
):
    raw_files = [await a.read() for a in audios]
    if not raw_files:
        raise HTTPException(status_code=400, detail="At least one audio file is required.")

    centroid, chunks = await asyncio.to_thread(process_enrollment, raw_files)

    with db_lock:
        VOICE_CACHE[user_id] = centroid
        save_db_to_disk(VOICE_CACHE)

    return {
        "status": "enrolled",
        "user_id": user_id,
        "chunks_averaged": chunks,
    }


@app.post("/verify", dependencies=[Security(verify_api_key)], tags=["Voice Biometrics"])
async def verify_user(
    user_id: str = Form(..., description="Claimed user ID to verify against (O(1) lookup)"),
    threshold: float = Form(DEFAULT_THRESHOLD, description="Cosine similarity threshold (default 0.51)"),
    audio: UploadFile = File(..., description="Live voice sample (>= 2.0s active speech)"),
):
    with db_lock:
        enrolled_emb = VOICE_CACHE.get(user_id)

    if enrolled_emb is None:
        raise HTTPException(status_code=404, detail="User voiceprint not found")

    live_emb = await asyncio.to_thread(process_verification, await audio.read())
    similarity_score = float(np.dot(enrolled_emb, live_emb))
    is_verified = similarity_score >= threshold

    return {
        "verified": is_verified,
        "action_allowed": is_verified,
        "similarity_score": round(similarity_score, 4),
        "threshold_used": threshold,
        "user_id": user_id,
    }


@app.delete("/users/{user_id}", dependencies=[Security(verify_api_key)], tags=["Voice Biometrics"])
async def delete_user(user_id: str):
    with db_lock:
        if user_id not in VOICE_CACHE:
            raise HTTPException(status_code=404, detail="User voiceprint not found")
        del VOICE_CACHE[user_id]
        save_db_to_disk(VOICE_CACHE)
    return {"status": "deleted", "user_id": user_id}