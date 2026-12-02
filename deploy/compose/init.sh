#!/bin/sh
set -eu
umask 077
: "${SECRETS_DIR:?set an absolute secrets directory outside the repository}"
case "$SECRETS_DIR" in
  /*) ;;
  *) echo "SECRETS_DIR must be an absolute path" >&2; exit 2 ;;
esac
if ! command -v openssl >/dev/null 2>&1; then
  echo "init.sh requires openssl on PATH" >&2
  exit 1
fi
# Exclusive directory creation also prevents concurrent initializers.
mkdir -- "$SECRETS_DIR"
trap 'rm -rf -- "$SECRETS_DIR"' EXIT
trap 'exit 1' HUP INT TERM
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
trap - EXIT HUP INT TERM
