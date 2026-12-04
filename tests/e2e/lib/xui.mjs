// The real 3x-ui panels of this run, one of each supported series (3.12 and
// 3.4), as the people who run them use them: they create inbounds and clients
// and disable clients in 3x-ui itself, with the panel's own API and an admin
// token. The platform never does any of this; it is given the recording proxy
// and, on 3.12, a node-sync token. 3.4 has a single token with full rights.
//
// Every helper acts on the 3.12 panel unless it is given another one.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";

/** Per series: { release, version, direct, proxy, adminToken, syncToken, record }, written by run.py; 3.12 also has { elsewhere, elsewhereRecord }. */
const panels = JSON.parse(readFileSync(process.env.E2E_XUI, "utf8"));
export const xui = panels["3.12"];
export const legacy = panels["3.4"];
/** Both panels, for tests that run on each. */
export const PANELS = [xui, legacy];

/** Paths the platform's connector reads. Anything else on the record is a failure. */
export const READ_PATHS = ["/panel/api/server/status", "/panel/api/inbounds/list"];

async function ops(path, body, panel = xui) {
  const res = await fetch(`${panel.direct}/panel/api/${path}`, {
    method: "POST",
    headers: { Authorization: `Bearer ${panel.adminToken}`, "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const answer = await res.json();
  assert.equal(res.status, 200, `3x-ui ${panel.release} ${path}: HTTP ${res.status}`);
  assert.equal(answer.success, true, `3x-ui ${panel.release} ${path}: ${answer.msg}`);
  return answer.obj;
}

/**
 * A port no inbound of the panel uses yet. Several processes of one run add
 * inbounds (the API suites, the browser flows), so the panel is asked rather
 * than each process keeping its own count.
 */
async function freePort(panel) {
  const res = await fetch(`${panel.direct}/panel/api/inbounds/list`, { headers: { Authorization: `Bearer ${panel.adminToken}` } });
  assert.equal(res.status, 200, `3x-ui ${panel.release} inbounds/list: HTTP ${res.status}`);
  const answer = await res.json();
  assert.equal(answer.success, true, `3x-ui ${panel.release} inbounds/list: ${answer.msg}`);
  const used = new Set((answer.obj ?? []).map((inbound) => inbound.port));
  let port = 22000;
  while (used.has(port)) port++;
  return port;
}

/** Adds a VLESS inbound over plain TCP, as an operator does in 3x-ui. Returns its id. */
export async function addInbound(remark, panel = xui) {
  const created = await ops("inbounds/add", {
    enable: true,
    remark,
    port: await freePort(panel),
    protocol: "vless",
    settings: { clients: [], decryption: "none" },
    streamSettings: { network: "tcp", security: "none" },
    sniffing: { enabled: false },
  }, panel);
  assert.ok(created.id > 0, "3x-ui returned the new inbound's id");
  return created.id;
}

/**
 * Adds an inbound whose account everyone shares (HTTP), which the platform
 * cannot give to one user and leaves out. Returns its id.
 */
export async function addSharedInbound(remark, panel = xui) {
  const created = await ops("inbounds/add", {
    enable: true,
    remark,
    port: await freePort(panel),
    protocol: "http",
    settings: { accounts: [] },
    streamSettings: { network: "tcp", security: "none" },
    sniffing: { enabled: false },
  }, panel);
  assert.ok(created.id > 0, "3x-ui returned the new inbound's id");
  return created.id;
}

/** Adds a client to an inbound. Returns the client as 3x-ui stores it. */
export async function addClient(inboundId, email, panel = xui) {
  const client = { email, id: randomUUID(), enable: true, subId: randomUUID().slice(0, 16) };
  await ops("clients/add", { inboundIds: [inboundId], client }, panel);
  return client;
}

/** Disables (or enables again) a client in 3x-ui: what ops do after a reclaim. */
export async function setClientEnabled(client, enable, panel = xui) {
  await ops(`clients/update/${encodeURIComponent(client.email)}`, { ...client, enable }, panel);
}

/** Every request the platform sent to a panel so far; with `elsewhere`, to the 3.12 panel as another host. */
export function recorded({ elsewhere = false, panel = xui } = {}) {
  return readFileSync(elsewhere ? xui.elsewhereRecord : panel.record, "utf8")
    .split("\n")
    .filter(Boolean)
    .map((line) => JSON.parse(line));
}

/** The base path the tests give on purpose as a wrong secret path: the platform reads the status there, and is refused. */
export const WRONG_SECRET_PATH = "/not-the-secret-path";

/** The requests on the record that are not reads of the panel: anything but a GET of the two paths, at the panel's base path or at the deliberately wrong one. */
export const writes = (requests) => requests.filter((r) => r.method !== "GET" || !READ_PATHS.some((p) => r.path === p || r.path === WRONG_SECRET_PATH + p));
