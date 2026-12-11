#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "$0")"
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
mkdir "$tmp/admin-dist" "$tmp/secrets"
cat > "$tmp/example.env" <<ENV
ADMIN_DOMAIN=admin.example.test
CLIENT_API_DOMAIN=api.example.test
PROBE_DOMAIN=probe.example.test
ADMIN_DIST=$tmp/admin-dist
SECRETS_DIR=$tmp/secrets
ENV

render() {
  local files=$1
  shift
  env -i PATH="$PATH" HOME="$HOME" DOCKER_HOST="unix://$tmp/no-daemon.sock" \
    COMPOSE_FILE="$files" docker compose --env-file "$tmp/example.env" config "$@"
}

render compose.yaml --quiet
echo 'PASS: direct Compose configuration'
variant=compose.yaml:compose.nginx.yaml
render "$variant" --quiet
render "$variant" --format json > "$tmp/nginx.json"
python3 - "$tmp/nginx.json" <<'PY'
import json
import sys
from pathlib import Path

caddy = json.loads(Path(sys.argv[1]).read_text())["services"]["caddy"]
ports = caddy["ports"]
bindings = [(p.get("host_ip"), str(p["published"]), p["target"], p["protocol"]) for p in ports]
if bindings != [("127.0.0.1", "18480", 80, "tcp")]:
    sys.exit(f"Unexpected Caddy ports: {ports}")
mounts = [v for v in caddy["volumes"] if v["target"] == "/etc/caddy/Caddyfile"]
source = Path("Caddyfile.nginx").resolve(strict=True)
expected_mount = {"type": "bind", "source": str(source), "read_only": True}
if len(mounts) != 1 or any(mounts[0].get(k) != v for k, v in expected_mount.items()):
    sys.exit(f"Unexpected Caddyfile mount: {mounts}")
print("PASS: nginx Compose configuration, 127.0.0.1:18480 -> 80/tcp, read-only Caddyfile.nginx")
PY
