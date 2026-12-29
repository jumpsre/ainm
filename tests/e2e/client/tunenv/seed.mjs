// Prepares the data of one tun.py run on the real API and the real 3x-ui of
// the Windows test node, through the same admin and 3x-ui APIs that people
// use (as ../seed.mjs does for stack.py): the first super admin signs in,
// ops add one VMess inbound with one client to the node's 3x-ui, the
// platform learns of it by synchronising the panel (registered with the
// node's public address), and one user is given that client and an IP
// resource with the address the probe sees for the node: one allocation,
// the default.
//
// VMess, not VLESS: its payload is encrypted, so that a name looked up
// through the tunnel cannot be read off the client's network either
// (decision 7 A is checked by capturing the client's whole interface).
//
// Input (environment): STACK_API, STACK_FIRST_ADMIN (file), TUN_PANEL
// (file: {direct, adminToken, syncToken}), TUN_NODE_ADDRESS, TUN_EGRESS,
// TUN_PORT, TUN_RUN. Output: TUN_OUT (mode 0600):
// {username, password, allocation, expected_egress, inbound_id, remark}.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { readFileSync, writeFileSync } from "node:fs";
import { enroll } from "../../lib/accounts.mjs";
import { Client } from "../../lib/client.mjs";

const api = process.env.STACK_API;
const first = JSON.parse(readFileSync(process.env.STACK_FIRST_ADMIN, "utf8"));
const panel = JSON.parse(readFileSync(process.env.TUN_PANEL, "utf8"));
const nodeAddress = process.env.TUN_NODE_ADDRESS;
const egress = process.env.TUN_EGRESS;
const port = Number(process.env.TUN_PORT);
const run = process.env.TUN_RUN;
assert.ok(nodeAddress && egress && Number.isInteger(port) && run, "TUN_NODE_ADDRESS, TUN_EGRESS, TUN_PORT and TUN_RUN are set");

const root = await enroll(api, first.username, first.password);
const admin = new Client(api, root);

async function call(method, path, body, expect, { idempotent = false } = {}) {
  const headers = idempotent ? { "Idempotency-Key": randomUUID() } : {};
  const res = await admin.request(method, path, { body, headers });
  if (res.status === 403 && res.body?.error?.code === "REAUTH_REQUIRED") {
    const again = await admin.request("POST", "/auth/reauth", { body: { password: root.password } });
    assert.equal(again.status, 204, `reauth: ${JSON.stringify(again.body)}`);
    return call(method, path, body, expect, { idempotent });
  }
  assert.equal(res.status, expect, `${method} ${path}: ${res.status} ${JSON.stringify(res.body)?.slice(0, 400)}`);
  return res.body;
}

async function xui(path, body) {
  const res = await fetch(`${panel.direct}/panel/api/${path}`, {
    method: body === undefined ? "GET" : "POST",
    headers: { Authorization: `Bearer ${panel.adminToken}`, "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const answer = await res.json();
  assert.equal(res.status, 200, `3x-ui ${path}: HTTP ${res.status}`);
  assert.equal(answer.success, true, `3x-ui ${path}: ${answer.msg}`);
  return answer.obj;
}

await call("PATCH", "/settings", { sync_interval_seconds: 3600 }, 200);

const remark = `ainm-tun-${run}`;
const email = `tun-${run}`;
const added = await xui("inbounds/add", {
  enable: true, remark, port, protocol: "vmess",
  settings: { clients: [{ id: randomUUID(), email, enable: true, security: "auto" }] },
  streamSettings: { network: "tcp", security: "none" }, sniffing: { enabled: false },
});
console.log(`[seed] 3x-ui inbound ${remark} (id ${added.id}) on port ${port}`);

const registered = await call("POST", "/panels", { name: `tun-node-${run}`, base_url: panel.direct, token: panel.syncToken, server_address: nodeAddress, note: "tun.py" }, 201);
const listed = await call("GET", `/nodes?q=${encodeURIComponent(remark)}`, undefined, 200);
const node = listed.items.find((n) => n.panel_id === registered.id);
assert.ok(node, `the inbound ${remark} became a node`);
const credentials = await call("GET", `/credentials?node_id=${node.id}`, undefined, 200);
const credential = credentials.items.find((x) => x.label === email);
assert.ok(credential, `the client ${email} became a credential`);
// Synchronised once; scheduled synchronisation is not needed during the run.
const latest = await call("GET", `/panels/${registered.id}`, undefined, 200);
await call("PATCH", `/panels/${registered.id}`, { version: latest.version, enabled: false }, 200);

const created = await call("POST", "/users", { username: `tun-${run}`, device_limit: 5 }, 201, { idempotent: true });
const ip = await call("POST", "/ips", { address: egress, label: `tun-${run}`, country: "CN", ip_type: "datacenter", node_id: node.id }, 201, { idempotent: true });
await call("POST", `/ips/${ip.id}/status`, { status: "available", note: "tun.py" }, 200);
const allocation = await call("POST", "/allocations", { user_id: created.user.id, ip_id: ip.id, credential_id: credential.id, is_default: true }, 201, { idempotent: true });

writeFileSync(process.env.TUN_OUT, JSON.stringify({
  username: created.user.username, password: created.initial_password, allocation: allocation.id,
  expected_egress: egress, inbound_id: added.id, remark,
}), { mode: 0o600 });
console.log(`[seed] user ${created.user.username} with one allocation, egress ${egress} through ${nodeAddress}:${port}`);
