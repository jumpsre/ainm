#!/usr/bin/env bash
set -euo pipefail
umask 077
if (( $# != 3 )); then echo 'usage: bash backup.sh CONTAINER DATABASE OUTPUT.gpg' >&2; exit 2; fi
: "${BACKUP_KEY_FILE:?set backup passphrase file}"
tmp=$(mktemp -- "$3.tmp.XXXXXXXX")
trap 'rm -f -- "$tmp"' EXIT
docker exec "$1" pg_dump -U postgres --format=custom --dbname="$2" |
  gpg --batch --yes --pinentry-mode loopback --passphrase-file "$BACKUP_KEY_FILE" \
    --symmetric --cipher-algo AES256 --output "$tmp"
# Publish atomically without overwriting an existing backup.
ln -- "$tmp" "$3"
