#!/usr/bin/env bash
# Downloads the optional local extraction model (Qwen3-0.6B-Instruct, Q4_K_M).
# It is NOT required for the demo: without it, LLM_PROVIDER stays "deterministic".
set -euo pipefail

DEST="$(cd "$(dirname "$0")/.." && pwd)/models/llm"
FILE="qwen3-0.6b-q4_k_m.gguf"
URL="https://huggingface.co/Qwen/Qwen3-0.6B-GGUF/resolve/main/Qwen3-0.6B-Q4_K_M.gguf"

mkdir -p "$DEST"

if [[ -f "$DEST/$FILE" ]]; then
  echo "already present: $DEST/$FILE"
  exit 0
fi

echo "downloading ~400 MB to $DEST/$FILE"
curl -L --fail --progress-bar "$URL" -o "$DEST/$FILE"
echo "done. start with: docker compose --profile local-llm up --build"
