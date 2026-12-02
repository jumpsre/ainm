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
    archive pre-migration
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
