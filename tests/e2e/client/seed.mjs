// Prepares the data the client tests use, on the real API and the real 3x-ui
// panels that stack.py started, through the same admin and 3x-ui APIs that
// people use: the first super admin signs in (password change, second
// factor), each panel gets one inbound with a client per user, the platform
// synchronises the panels, and every user is given allocations.
//
// Each panel is one egress host: its container has its own address on the
// stack's network, and that address is what the probe sees for traffic
// leaving through it. User i is given:
//   a      the panel 2i (VLESS over TCP), expected egress = that panel's address (default);
//   b      the panel 2i+1 (VMess over TCP), expected egress = that panel's address;
//   decoy  the panel 2i again, but an IP resource with another address
//          (203.0.113.x): traffic egresses through the panel, so the
//          measured egress differs from the expected one.
//
// Input (environment): STACK_API, STACK_FIRST_ADMIN (file), STACK_PANELS
// (file: [{name, direct, adminToken, syncToken, egress, port}]), STACK_USERS.
// Output: STACK_OUT, the parts of the fixture this script knows (see
// stackfix/fixture.go), written with mode 0600.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { readFileSync, writeFileSync } from "node:fs";
import { enroll } from "../lib/accounts.mjs";
import { Client } from "../lib/client.mjs";

const api = process.env.STACK_API;
const first = JSON.parse(readFileSync(process.env.STACK_FIRST_ADMIN, "utf8"));
const panels = JSON.parse(readFileSync(process.env.STACK_PANELS, "utf8"));
const users = Number(process.env.STACK_USERS);
assert.ok(Number.isInteger(users) && users >= 1, "STACK_USERS is a positive integer");
assert.ok(panels.length >= 2 * users, `${panels.length} panels for ${users} users: two are needed per user`);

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

// Scheduled synchronisation would race the tests; they ask when they need one.
await call("PATCH", "/settings", { sync_interval_seconds: 3600 }, 200);

async function xui(panel, path, body) {
  const res = await fetch(`${panel.direct}/panel/api/${path}`, {
    method: "POST",
    headers: { Authorization: `Bearer ${panel.adminToken}`, "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  const answer = await res.json();
  assert.equal(res.status, 200, `3x-ui ${panel.name} ${path}: HTTP ${res.status}`);
  assert.equal(answer.success, true, `3x-ui ${panel.name} ${path}: ${answer.msg}`);
  return answer.obj;
}

const suffix = Date.now().toString(36);
const out = { admin: { username: root.username, password: root.password, ...admin.save() }, users: [] };

for (let i = 0; i < users; i++) {
  const key = `u${i + 1}`;
  const created = await call("POST", "/users", { username: `stack-${key}-${suffix}`, device_limit: 5 }, 201, { idempotent: true });
  const user = { key, id: created.user.id, username: created.user.username, password: created.initial_password, allocations: [] };

  const vless = panels[2 * i];
  const vmess = panels[2 * i + 1];
  const clients = {
    a: { panel: vless, email: `${key}-a-${suffix}` },
    decoy: { panel: vless, email: `${key}-decoy-${suffix}` },
    b: { panel: vmess, email: `${key}-b-${suffix}` },
  };
  await xui(vless, "inbounds/add", {
    enable: true, remark: `stack-${key}-vless`, port: vless.port, protocol: "vless",
    settings: { clients: [clients.a, clients.decoy].map((c) => ({ id: randomUUID(), email: c.email, enable: true, flow: "" })), decryption: "none" },
    streamSettings: { network: "tcp", security: "none" }, sniffing: { enabled: false },
  });
  await xui(vmess, "inbounds/add", {
    enable: true, remark: `stack-${key}-vmess`, port: vmess.port, protocol: "vmess",
    settings: { clients: [{ id: randomUUID(), email: clients.b.email, enable: true, security: "auto" }] },
    streamSettings: { network: "tcp", security: "none" }, sniffing: { enabled: false },
  });

  // The platform learns of the inbounds and clients by synchronising the panels.
  const nodes = new Map();
  for (const [panel, remark] of [[vless, `stack-${key}-vless`], [vmess, `stack-${key}-vmess`]]) {
    const registered = await call("POST", "/panels", { name: panel.name, base_url: panel.direct, token: panel.syncToken, server_address: "127.0.0.1", note: "client stack" }, 201);
    const listed = await call("GET", `/nodes?q=${encodeURIComponent(remark)}`, undefined, 200);
    const node = listed.items.find((n) => n.panel_id === registered.id);
    assert.ok(node, `the inbound of ${panel.name} became a node`);
    nodes.set(panel, node);
    const latest = await call("GET", `/panels/${registered.id}`, undefined, 200);
    await call("PATCH", `/panels/${registered.id}`, { version: latest.version, enabled: false }, 200);
  }

  const plan = [
    { role: "a", address: vless.egress, protocol: "vless", isDefault: true },
    { role: "b", address: vmess.egress, protocol: "vmess", isDefault: false },
    { role: "decoy", address: `203.0.113.${10 + i}`, protocol: "vless", isDefault: false },
  ];
  for (const p of plan) {
    const c = clients[p.role];
    const node = nodes.get(c.panel);
    const credentials = await call("GET", `/credentials?node_id=${node.id}`, undefined, 200);
    const credential = credentials.items.find((x) => x.label === c.email);
    assert.ok(credential, `the client ${c.email} became a credential`);
    const ip = await call("POST", "/ips", { address: p.address, label: `${key}-${p.role}`, country: "US", ip_type: "datacenter", node_id: node.id }, 201, { idempotent: true });
    await call("POST", `/ips/${ip.id}/status`, { status: "available", note: "client stack" }, 200);
    const allocation = await call("POST", "/allocations", { user_id: user.id, ip_id: ip.id, credential_id: credential.id, is_default: p.isDefault }, 201, { idempotent: true });
    user.allocations.push({ role: p.role, id: allocation.id, ip_id: ip.id, node_id: node.id, label: `${key}-${p.role}`, protocol: p.protocol, expected_egress: p.address, is_default: p.isDefault, egress_matches: p.role !== "decoy" });
  }
  out.users.push(user);
  console.log(`[seed] ${key}: ${user.username} with allocations a (${vless.egress}), b (${vmess.egress}) and decoy`);
}

writeFileSync(process.env.STACK_OUT, JSON.stringify(out, null, 2), { mode: 0o600 });
console.log("[seed] done");
