#!/usr/bin/env bash
# Nightly MongoDB backup with 7-day retention. There is no automated backup in
# the MVP (decision T21); put this in cron.
set -euo pipefail

DIR="${BACKUP_DIR:-./backups}"
mkdir -p "$DIR"
FILE="$DIR/vocalflow-$(date +%F-%H%M).gz"

docker compose exec -T mongo mongodump --archive --gzip > "$FILE"
find "$DIR" -name 'vocalflow-*.gz' -mtime +7 -delete

echo "backup written: $FILE"
echo "restore with: docker compose exec -T mongo mongorestore --archive --gzip < $FILE"
