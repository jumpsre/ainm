#!/bin/sh
set -eu
umask 077
: "${SECRETS_DIR:?set an absolute secrets directory outside the repository}"
case "$SECRETS_DIR" in /*) ;; *) exit 2 ;; esac
# Exclusive directory creation also prevents concurrent initializers.
mkdir -- "$SECRETS_DIR"
for name in db_owner_password db_api_password backup_key master_key; do
  if [ "$name" = master_key ]; then
    openssl rand -base64 32 > "$SECRETS_DIR/$name"
  else
    openssl rand -hex 32 > "$SECRETS_DIR/$name"
  fi
  # Compose bind-mounts individual files without translating their owner.
  # The private parent directory restricts access on the host.
  chmod 0444 "$SECRETS_DIR/$name"
done
