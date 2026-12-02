#!/bin/sh
set -eu
PGPASSWORD=$(cat /run/secrets/db_api_password)
export PGPASSWORD
exec anm-api "$@"
