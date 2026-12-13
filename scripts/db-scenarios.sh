#!/usr/bin/env bash
# Runs the database-backed Phase 2 scenarios against the compose stack.
#
# Mongo publishes no host port, so the test binary is cross-compiled and executed
# inside the running API container, which is already on the compose network.
set -euo pipefail

CONTAINER="${API_CONTAINER:-vocalflow-api-1}"
RUN="${1:-}"
PKG="${2:-./internal/scenario/}"
BIN="${BIN:-vf-scenario}"
TAGS="${TAGS:-integration}"

arch="$(docker exec "$CONTAINER" uname -m)"
case "$arch" in
  aarch64|arm64) GOARCH=arm64 ;;
  x86_64|amd64)  GOARCH=amd64 ;;
  *) echo "unknown arch: $arch" >&2; exit 1 ;;
esac

echo "building scenario tests for linux/$GOARCH"
(cd api && GOOS=linux GOARCH="$GOARCH" GOTOOLCHAIN=go1.27.4 \
  go test -tags="$TAGS" -c -o "/tmp/$BIN.test" "$PKG")

docker cp "/tmp/$BIN.test" "$CONTAINER:/tmp/$BIN.test" >/dev/null

args=(-test.v)
if [[ -n "$RUN" ]]; then
  args+=(-test.run "$RUN")
fi

echo "running inside $CONTAINER"
docker exec \
  -e MONGO_URI='mongodb://mongo:27017/?replicaSet=rs0' \
  ${LLM_MODEL:+-e LLM_MODEL="$LLM_MODEL"} \
  "$CONTAINER" "/tmp/$BIN.test" "${args[@]}"
