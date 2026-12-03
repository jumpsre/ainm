// The real 3x-ui panel of this run, as the people who run it use it: they
// create inbounds and clients and disable clients in 3x-ui itself, with the
// panel's own API and an admin token. The platform never does any of this;
// it is given the recording proxy and a node-sync token instead.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";

/** { direct, proxy, adminToken, syncToken, record, elsewhere, elsewhereRecord } written by run.py. */
export const xui = JSON.parse(readFileSync(process.env.E2E_XUI, "utf8"));

/** Paths the platform's connector reads. Anything else on the record is a failure. */
export const READ_PATHS = ["/panel/api/server/status", "/panel/api/inbounds/list"];

async function ops(path, body) {
  const res = await fetch(`${xui.direct}/panel/api/${path}`, {
    method: "POST",
    headers: { Authorization: `Bearer ${xui.adminToken}`, "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const answer = await res.json();
  assert.equal(res.status, 200, `3x-ui ${path}: HTTP ${res.status}`);
  assert.equal(answer.success, true, `3x-ui ${path}: ${answer.msg}`);
  return answer.obj;
}

/**
 * A port no inbound of the panel uses yet. Several processes of one run add
 * inbounds (the API suites, the browser flows), so the panel is asked rather
 * than each process keeping its own count.
 */
async function freePort() {
  const res = await fetch(`${xui.direct}/panel/api/inbounds/list`, { headers: { Authorization: `Bearer ${xui.adminToken}` } });
  assert.equal(res.status, 200, `3x-ui inbounds/list: HTTP ${res.status}`);
  const answer = await res.json();
  assert.equal(answer.success, true, `3x-ui inbounds/list: ${answer.msg}`);
  const used = new Set((answer.obj ?? []).map((inbound) => inbound.port));
  let port = 22000;
  while (used.has(port)) port++;
  return port;
}

/** Adds a VLESS inbound over plain TCP, as an operator does in 3x-ui. Returns its id. */
export async function addInbound(remark) {
  const created = await ops("inbounds/add", {
    enable: true,
    remark,
    port: await freePort(),
    protocol: "vless",
    settings: { clients: [], decryption: "none" },
    streamSettings: { network: "tcp", security: "none" },
    sniffing: { enabled: false },
  });
  assert.ok(created.id > 0, "3x-ui returned the new inbound's id");
  return created.id;
}

/**
 * Adds an inbound whose account everyone shares (HTTP), which the platform
 * cannot give to one user and leaves out. Returns its id.
 */
export async function addSharedInbound(remark) {
  const created = await ops("inbounds/add", {
    enable: true,
    remark,
    port: await freePort(),
    protocol: "http",
    settings: { accounts: [] },
    streamSettings: { network: "tcp", security: "none" },
    sniffing: { enabled: false },
  });
  assert.ok(created.id > 0, "3x-ui returned the new inbound's id");
  return created.id;
}

/** Adds a client to an inbound. Returns the client as 3x-ui stores it. */
export async function addClient(inboundId, email) {
  const client = { email, id: randomUUID(), enable: true, subId: randomUUID().slice(0, 16) };
  await ops("clients/add", { inboundIds: [inboundId], client });
  return client;
}

/** Disables (or enables again) a client in 3x-ui: what ops do after a reclaim. */
export async function setClientEnabled(client, enable) {
  await ops(`clients/update/${encodeURIComponent(client.email)}`, { ...client, enable });
}

/** Every request the platform sent to the panel so far; with `elsewhere`, to the panel as another host. */
export function recorded({ elsewhere = false } = {}) {
  return readFileSync(elsewhere ? xui.elsewhereRecord : xui.record, "utf8")
    .split("\n")
    .filter(Boolean)
    .map((line) => JSON.parse(line));
}

/** The requests on the record that are not reads of the panel. */
export const writes = (requests) => requests.filter((r) => r.method !== "GET" || !READ_PATHS.includes(r.path));
