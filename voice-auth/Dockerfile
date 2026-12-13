FROM python:3.12-slim

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    MODEL_PATH=/app/models/wespeaker_en_voxceleb_resnet34.onnx \
    DB_FILE=/app/data/voiceprints.json

WORKDIR /app

# Install ffmpeg and curl for model download + container healthcheck
RUN apt-get update && apt-get install -y --no-install-recommends \
    ffmpeg \
    curl \
    && rm -rf /var/lib/apt/lists/*

# Install Python dependencies
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

# Pre-download the WeSpeaker ResNet34 ONNX model into the image
RUN mkdir -p /app/models /app/data && \
    curl -fL -o /app/models/wespeaker_en_voxceleb_resnet34.onnx \
    https://github.com/k2-fsa/sherpa-onnx/releases/download/speaker-recongition-models/wespeaker_en_voxceleb_resnet34.onnx

COPY main.py .

EXPOSE 8000

CMD ["uvicorn", "main:app", "--host", "0.0.0.0", "--port", "8000", "--workers", "1"]