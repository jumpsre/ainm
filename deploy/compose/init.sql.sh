# Sourced by the official PostgreSQL entrypoint on first initialization.
(
  set -eu
  export ANM_LOGIN_PASSWORD="$(cat /run/secrets/db_api_password)"
  psql --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" --set ON_ERROR_STOP=1 <<'SQL'
\getenv password ANM_LOGIN_PASSWORD
CREATE ROLE anm_app NOLOGIN;
CREATE ROLE anm_service LOGIN PASSWORD :'password' IN ROLE anm_app;
SQL
)
