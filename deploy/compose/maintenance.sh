#!/usr/bin/env bash
set -euo pipefail
umask 077
PGPASSWORD=$(cat /run/secrets/db_owner_password)
export PGPASSWORD
GNUPGHOME=$(mktemp -d)
export GNUPGHOME
trap 'rm -rf -- "$GNUPGHOME"' EXIT

archive() (
  tmp=$(mktemp /backups/.dump.XXXXXXXX)
  trap 'rm -f -- "$tmp"' EXIT
  pg_dump --format=custom |
    gpg --batch --yes --pinentry-mode loopback --passphrase-file /run/secrets/backup_key \
      --symmetric --cipher-algo AES256 --output "$tmp"
  ln "$tmp" "/backups/$1-$(date -u +%Y%m%dT%H%M%SZ)-${tmp##*.}.dump.gpg"
)

case "$1" in
  migrate)
    keep=${PRE_MIGRATION_KEEP:-7}
    if [[ ! $keep =~ ^[1-9][0-9]*$ ]]; then
      echo "PRE_MIGRATION_KEEP must be a positive integer" >&2
      exit 2
    fi
    archive pre-migration
    # Only completed pre-migration archives, newest modification time first.
    cd /backups
    TZ=UTC stat -c '%y %n' -- pre-migration-*.dump.gpg | LC_ALL=C sort -r |
      awk -v keep="$keep" '$4 ~ /^pre-migration-[0-9]+T[0-9]+Z-[[:alnum:]]+\.dump\.gpg$/ && ++count > keep {print $4}' |
      while IFS= read -r expired; do
      rm -f -- "$expired"
    done
    anm-api migrate up
    ;;
  daily)
    while true; do
      archive daily
      find /backups -type f -name 'daily-*.dump.gpg' -mtime +29 -delete
      sleep 86400
    done
    ;;
  *) exit 2 ;;
esac
