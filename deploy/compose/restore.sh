#!/usr/bin/env bash
set -euo pipefail
umask 077
if (( $# != 3 )); then echo 'usage: bash restore.sh CONTAINER EMPTY_DATABASE INPUT.gpg' >&2; exit 2; fi
: "${BACKUP_KEY_FILE:?set backup passphrase file}"
empty=$(docker exec "$1" psql -XAt -v ON_ERROR_STOP=1 -U postgres -d "$2" -c \
  "SELECT NOT EXISTS (SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname NOT LIKE 'pg_%' AND n.nspname <> 'information_schema')")
[[ "$empty" == t ]] || { echo 'restore target must be empty' >&2; exit 1; }
# Verify the entire encrypted archive before applying its transaction.
tmp=$(mktemp)
trap 'rm -f -- "$tmp"' EXIT
gpg --batch --yes --pinentry-mode loopback --passphrase-file "$BACKUP_KEY_FILE" --output "$tmp" --decrypt -- "$3"
docker exec -i "$1" pg_restore -U postgres --exit-on-error --single-transaction --dbname="$2" < "$tmp"
