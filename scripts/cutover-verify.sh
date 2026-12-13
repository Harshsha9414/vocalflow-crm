#!/usr/bin/env bash
# Cutover pre-flight, rollback tagging and post-deploy voice health checks.
#
#   ./scripts/cutover-verify.sh              # tag, deploy api+web, verify
#   SKIP_DEPLOY=1 ./scripts/cutover-verify.sh # verify the running stack only
#
# The WebSocket check needs a signed-in session. Provide VOICE_COOKIE, or
# CUTOVER_EMAIL + CUTOVER_PASSWORD so the script can log in once.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

read_env() {
  local key="$1" val=""
  val="$(printenv "$key" 2>/dev/null || true)"
  if [[ -z "$val" && -f .env ]]; then
    val="$(grep -E "^[[:space:]]*(export[[:space:]]+)?${key}=" .env | tail -n 1 \
      | sed -E 's/^[[:space:]]*(export[[:space:]]+)?//' | cut -d= -f2- || true)"
    val="${val%$'\r'}"
    val="${val%\"}"; val="${val#\"}"
    val="${val%\'}"; val="${val#\'}"
  fi
  printf '%s' "$val"
}

API_PORT="$(read_env API_PORT)"; API_PORT="${API_PORT:-8080}"
API="http://127.0.0.1:${API_PORT}"
WS="ws://127.0.0.1:${API_PORT}/ws/voice"

# --- 1. Required provider configuration ------------------------------------
missing=()
[[ -n "$(read_env SARVAM_API_KEY)" ]] || missing+=("SARVAM_API_KEY")
if [[ -z "$(read_env GROQ_API_KEY)" && -z "$(read_env LLM_API_KEY)" ]]; then
  missing+=("GROQ_API_KEY (or LLM_API_KEY)")
fi
[[ -n "$(read_env LLM_MODEL)" ]] || missing+=("LLM_MODEL")
if (( ${#missing[@]} > 0 )); then
  printf 'cutover preflight failed; missing: %s\n' "${missing[*]}" >&2
  exit 1
fi
echo "preflight: provider keys present (LLM_MODEL=$(read_env LLM_MODEL))"

# --- 2. Tag the running images before replacing them -----------------------
ROLLBACK_API=""
ROLLBACK_WEB=""

tag_rollback() {
  local svc="$1" cid img repo
  cid="$(docker compose ps -q "$svc" 2>/dev/null || true)"
  if [[ -z "$cid" ]]; then
    echo "rollback tag: $svc is not running, skipped"
    return 0
  fi
  img="$(docker inspect --format '{{.Config.Image}}' "$cid")"
  repo="${img%:*}"
  if [[ "$repo" == "$img" ]]; then
    repo="$img"
    docker tag "$img" "${img}:rollback-pre-streaming"
    echo "rollback tag: ${img}:rollback-pre-streaming"
  else
    docker tag "$img" "${repo}:rollback-pre-streaming"
    echo "rollback tag: ${repo}:rollback-pre-streaming"
  fi
  if [[ "$svc" == "api" ]]; then ROLLBACK_API="${repo}:rollback-pre-streaming"; fi
  if [[ "$svc" == "web" ]]; then ROLLBACK_WEB="${repo}:rollback-pre-streaming"; fi
}

tag_rollback api
tag_rollback web

# --- 3. Deploy unless explicitly verifying the running stack ---------------
if [[ "${SKIP_DEPLOY:-0}" != "1" ]]; then
  echo "deploying api and web"
  docker compose up -d --build api web
fi

# --- 4. HTTP health -------------------------------------------------------
ok=0
for _ in $(seq 1 90); do
  if curl -fsS "$API/healthz" >/dev/null 2>&1; then ok=1; break; fi
  sleep 2
done
if [[ "$ok" != "1" ]]; then
  echo "cutover verify: /healthz did not become ready" >&2
  docker compose logs --tail=60 api >&2 || true
  exit 1
fi
echo "healthz: ok"

# --- 5. Voice counters ----------------------------------------------------
stats="$(curl -fsS "$API/v1/voice/stats")"
printf 'voice stats: %s\n' "$stats"
python3 - "$stats" <<'PY'
import json, sys
data = json.loads(sys.argv[1])
keys = ["active_sessions", "turns_completed", "turns_barge_in", "stt_reconnects", "tts_errors"]
missing = [k for k in keys if k not in data]
if missing:
    print("missing voice counters: " + ", ".join(missing), file=sys.stderr)
    sys.exit(1)
PY

# --- 6. Authenticated WebSocket ready handshake ---------------------------
if [[ "${SKIP_WS:-0}" == "1" ]]; then
  echo "ws ready: skipped (SKIP_WS=1)"
else
  cookie="$(read_env VOICE_COOKIE)"
  if [[ -z "$cookie" ]]; then
    email="$(read_env CUTOVER_EMAIL)"
    password="$(read_env CUTOVER_PASSWORD)"
    if [[ -n "$email" && -n "$password" ]]; then
      jar="$(mktemp)"
      payload="$(CUTOVER_EMAIL="$email" CUTOVER_PASSWORD="$password" python3 -c \
        'import json, os; print(json.dumps({"email": os.environ["CUTOVER_EMAIL"], "password": os.environ["CUTOVER_PASSWORD"]}))')"
      curl -fsS -c "$jar" -H 'Content-Type: application/json' -d "$payload" "$API/v1/auth/login" >/dev/null
      cookie="$(awk '$6 ~ /vocalflow_session$/ {print $6"="$7; exit}' "$jar")"
      rm -f "$jar"
    fi
  fi
  if [[ -z "$cookie" ]]; then
    echo "cutover verify: no session for /ws/voice; set VOICE_COOKIE or CUTOVER_EMAIL + CUTOVER_PASSWORD" >&2
    exit 1
  fi
  (cd api && GOTOOLCHAIN=go1.27.4 go run ./cmd/wsprobe -url "$WS" -cookie "$cookie" -timeout 20s)
fi

echo "cutover verify: OK"
if [[ -n "$ROLLBACK_API" ]]; then echo "rollback API image: $ROLLBACK_API"; fi
if [[ -n "$ROLLBACK_WEB" ]]; then echo "rollback web image: $ROLLBACK_WEB"; fi
