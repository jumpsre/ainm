// The client API (/client/v1) on the real API, PostgreSQL and 3x-ui, used
// the way the desktop client will use it: a device with its own key signs
// in, proves possession of that key when it refreshes, verifies the signed
// configuration bundle with the published key, and follows the event
// stream. Every response is checked against client-v1.yaml, every event
// against its SseEvent schema; the last test fails if an operation of
// client-v1 never answered successfully. The passwords, tokens and device
// keys of this suite are written out for run.py, which checks that none of
// them appears in the API's own output.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { writeFileSync } from "node:fs";
import test from "node:test";
import { ClientApi, Device, devicePrivateKey, fingerprint, openBundle } from "../lib/clientapi.mjs";
import { loadContract, pathOf } from "../lib/contract.mjs";
import { clientFor, state } from "../lib/state.mjs";
import { addClient, addInbound, xui } from "../lib/xui.mjs";

const contract = loadContract(process.env.E2E_CLIENT_CONTRACT);
const adminContract = loadContract();
const root = clientFor("super_admin");
const api = new ClientApi(state.api);
const suffix = Date.now().toString(36);
const tokenSeconds = Number(process.env.E2E_ACCESS_TOKEN_SECONDS);
const covered = new Set();
const idempotent = () => ({ "Idempotency-Key": randomUUID() });
const code = (res) => res.body?.error?.code;
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
/** Passwords, tokens and device keys this suite handled: none may appear in audit, sign-in logs or the service log. */
const secrets = new Set();
const devices = [];
/** Every client response of this suite as text (a bundle decoded), with the user whose token asked; null when unauthenticated. */
const seen = [];
/** Which user each access and refresh token belongs to. */
const owner = new Map();
/** Each user's credential secrets (the 3x-ui client ids), by user id. */
const credentialSecrets = new Map();

/** Calls an operation of client-v1 by id and checks the answer against the contract. */
async function call(id, { params, token, body, headers, expect } = {}) {
  const operation = contract.byId.get(id);
  assert.ok(operation, `${id} is not an operation of client-v1`);
  const res = await api.request(operation.method, pathOf(operation, params), { token, body, headers });
  const problem = contract.mismatch(operation, res.status, res.body, res.status === 304 ? "" : res.type);
  assert.equal(problem, null, `${id} answered ${res.status} not as client-v1 says: ${problem}\n${JSON.stringify(res.body)?.slice(0, 400)}`);
  if (expect !== undefined) assert.equal(res.status, expect, `${id}: ${JSON.stringify(res.body)?.slice(0, 400)}`);
  if (res.status < 400) covered.add(id);
  record(id, token ? owner.get(token) ?? null : null, res);
  return res;
}

/** Notes a response for the end-of-suite scans, and the owner of any tokens it issues. */
function record(id, user, res) {
  let text = JSON.stringify(res.body ?? null);
  if (id === "getConfig" && res.status === 200) text += Buffer.from(res.body.payload, "base64url").toString("utf8");
  const issuedTo = res.body?.user?.id ?? (id === "refresh" ? user : null);
  for (const key of ["access_token", "refresh_token"]) {
    if (!res.body?.[key]) continue;
    secrets.add(res.body[key]);
    if (issuedTo) owner.set(res.body[key], issuedTo);
  }
  seen.push({ id, user, text });
}

/** Calls an operation of admin-v1 as the super admin, checked against that contract. */
async function admin(id, { params, query, body, headers, expect } = {}) {
  const operation = adminContract.byId.get(id);
  assert.ok(operation, `${id} is not an operation of admin-v1`);
  const res = await root.request(operation.method, pathOf(operation, params), { query, body, headers });
  assert.equal(adminContract.mismatch(operation, res.status, res.body, res.type), null, `${id} answered ${res.status}: ${JSON.stringify(res.body)?.slice(0, 300)}`);
  if (expect !== undefined) assert.equal(res.status, expect, `${id}: ${JSON.stringify(res.body)?.slice(0, 300)}`);
  return res;
}

/** Opens a stream through the helper and records what it received, as the user of the token. */
async function events(token, options) {
  const got = await api.events(token, options);
  for (const e of got.events) seen.push({ id: "streamEvents", user: owner.get(token) ?? null, text: JSON.stringify(e) });
  return got;
}

/** Checks one received event against client-v1's SseEvent. */
const sseValidator = (() => {
  const schema = contract.doc.components.schemas.SseEvent;
  const check = { event: "sse" };
  return (event) => {
    const problem = contract.mismatch({ responses: { 200: { types: ["application/json"], json: schema } } }, 200, { event: event.event, data: event.data });
    assert.equal(problem, null, `event ${event.event} not as SseEvent says: ${problem} ${JSON.stringify(event.data)}`);
    return check;
  };
})();

/** A user with one IP allocated through a credential synchronised from the 3.12 panel. */
async function userWithAllocation(tag) {
  const name = `e2e-cl-${tag}-${suffix}`;
  const created = (await admin("createUser", { body: { username: name }, headers: idempotent(), expect: 201 })).body;
  secrets.add(created.initial_password);
  const inbound = await addInbound(name);
  const upstream = await addClient(inbound, name);
  await admin("reauth", { body: { password: state.root.password }, expect: 204 });
  const panel = (await admin("createPanel", { body: { name, base_url: xui.proxy, token: xui.syncToken, server_address: "proxy.e2e.test", note: "" }, expect: 201 })).body;
  const node = (await admin("listNodes", { query: { q: name }, expect: 200 })).body.items.find((n) => n.panel_id === panel.id);
  assert.ok(node, "the inbound became a node");
  const credential = (await admin("listCredentials", { query: { node_id: node.id }, expect: 200 })).body.items.find((c) => c.label === upstream.email);
  assert.ok(credential, "the client became a credential");
  const address = `198.19.${1 + Math.floor(Math.random() * 250)}.${10 + Math.floor(Math.random() * 200)}`;
  const ip = (await admin("createIp", { body: { address, label: `cl-${tag}`, country: "US", ip_type: "datacenter", node_id: node.id }, headers: idempotent(), expect: 201 })).body;
  await admin("setIpStatus", { params: { id: ip.id }, body: { status: "available", note: "e2e" }, expect: 200 });
  const allocation = (await admin("createAllocation", { body: { user_id: created.user.id, ip_id: ip.id, credential_id: credential.id }, headers: idempotent(), expect: 201 })).body;
  // Stop synchronising: the suites ask for what they need, and a scheduled read must not race them.
  const latest = (await admin("getPanel", { params: { id: panel.id }, expect: 200 })).body;
  await admin("updatePanel", { params: { id: panel.id }, body: { version: latest.version, enabled: false }, expect: 200 });
  credentialSecrets.set(created.user.id, [upstream.id]);
  return { user: created.user, password: created.initial_password, upstream, node, credential, ip, allocation };
}

/** A new device of this run. */
function device(name) {
  const d = new Device({ name });
  devices.push(d);
  return d;
}

/** Signs in; when the password must change, changes it. Returns the login result and the password now valid. */
async function signIn(subject, d) {
  const first = await call("login", { body: { login: subject.user.username, password: subject.password, device: d.info, remember: true }, expect: 200 });
  if (first.body.user.must_change_password) {
    const password = `E2e-${randomUUID()}`;
    secrets.add(password);
    await call("changePassword", { token: first.body.access_token, body: { current_password: subject.password, new_password: password }, expect: 204 });
    subject.password = password;
  }
  return first.body;
}

/** Challenge, device signature, refresh: through the contract-checked calls. */
async function refreshVia(session, d, expect) {
  const challenge = (await call("refreshChallenge", { body: { device_id: session.device_id }, expect: 200 })).body.challenge;
  const operation = contract.byId.get("refresh");
  const res = await api.request(operation.method, pathOf(operation), { body: { refresh_token: session.refresh_token, device_id: session.device_id, challenge, signature: d.sign(challenge, session.device_id) } });
  assert.equal(contract.mismatch(operation, res.status, res.body, res.type), null, `refresh answered ${res.status} not as client-v1 says`);
  if (expect !== undefined) assert.equal(res.status, expect, `refresh: ${JSON.stringify(res.body)?.slice(0, 300)}`);
  if (res.status < 400) covered.add("refresh");
  record("refresh", owner.get(session.refresh_token) ?? null, res);
  return res;
}

const keys = async () => (await call("getSigningKeys", { expect: 200 })).body.keys;

test("the configuration signing key is published with its fingerprint", async () => {
  const published = await keys();
  assert.ok(published.length >= 1);
  for (const k of published) assert.equal(k.fingerprint, fingerprint(k.public_key));
});

test("first sign-in: the password is changed first, then the signed bundle carries exactly this user's allocation", async () => {
  const a = await userWithAllocation("first");
  const d = device("e2e laptop");
  const login = await call("login", { body: { login: a.user.username, password: a.password, device: d.info, remember: false }, expect: 200 });
  assert.equal(login.body.user.must_change_password, true, "signing in works while the password must change");
  const token = login.body.access_token;
  assert.equal(code(await call("getConfig", { token, expect: 403 })), "PASSWORD_CHANGE_REQUIRED");
  assert.equal(code(await call("heartbeat", { token, body: { state: "disconnected", allocation_id: null, client_version: "e2e" }, expect: 403 })), "PASSWORD_CHANGE_REQUIRED");
  assert.equal((await call("getMe", { token, expect: 200 })).body.must_change_password, true);
  // Shorter than 12 characters, and equal to the current password: both refused, nothing changes.
  assert.equal(code(await call("changePassword", { token, body: { current_password: a.password, new_password: "Short-1" }, expect: 400 })), "VALIDATION_FAILED");
  assert.equal(code(await call("changePassword", { token, body: { current_password: a.password, new_password: a.password }, expect: 400 })), "VALIDATION_FAILED");
  const fresh = `E2e-${randomUUID()}`;
  secrets.add(fresh);
  await call("changePassword", { token, body: { current_password: a.password, new_password: fresh }, expect: 204 });
  const me = (await call("getMe", { token, expect: 200 })).body;
  assert.deepEqual([me.must_change_password, me.id, me.device.id, me.device_count], [false, a.user.id, login.body.device_id, 1]);

  const res = await call("getConfig", { token, expect: 200 });
  const published = await keys();
  const payload = openBundle(res.body, published);
  // One changed byte of the payload no longer verifies.
  const bytes = Buffer.from(res.body.payload, "base64url");
  bytes[Math.floor(bytes.length / 2)] ^= 1;
  assert.throws(() => openBundle({ ...res.body, payload: bytes.toString("base64url") }, published), /bad signature/);
  assert.equal(contract.mismatch({ responses: { 200: { types: ["application/json"], json: contract.doc.components.schemas.ConfigPayload } } }, 200, payload), null, "the payload matches ConfigPayload");
  assert.deepEqual([payload.user_id, payload.device_id], [a.user.id, login.body.device_id]);
  assert.deepEqual(payload.allocations.map((x) => x.allocation_id), [a.allocation.id]);
  const [allocation] = payload.allocations;
  assert.deepEqual([allocation.ip.address, allocation.label, allocation.node.protocol], [a.ip.address, "cl-first", "vless"]);
  assert.deepEqual(allocation.node.credential, { uuid: a.upstream.id }, "only the field VLESS needs");
  assert.ok(new Date(payload.lease_expires_at) > new Date(payload.issued_at), "a lease ahead");
  assert.equal(res.headers.get("etag"), `W/"${payload.version}"`);
  assert.equal(res.headers.get("cache-control"), "no-store");
  // Unchanged: 304 with the same tag, for the weak tag, the strong form, a list and `*`.
  for (const match of [`W/"${payload.version}"`, `"${payload.version}"`, `"0", W/"${payload.version}"`, "*"]) {
    const again = await call("getConfig", { token, headers: { "If-None-Match": match }, expect: 304 });
    assert.equal(again.headers.get("etag"), `W/"${payload.version}"`, match);
  }
  assert.equal((await call("getConfig", { token, headers: { "If-None-Match": `"0${payload.version}"` }, expect: 200 })).status, 200, "compared character for character");

  await call("heartbeat", { token, body: { state: "connected", allocation_id: a.allocation.id, client_version: "e2e" }, expect: 204 });
  await call("ackConfig", { token, body: { version: payload.version, status: "applied", measured_egress_ip: a.ip.address, error_code: null }, expect: 204 });
  assert.equal(code(await call("ackConfig", { token, body: { version: payload.version + 1, status: "applied", measured_egress_ip: null, error_code: null }, expect: 400 })), "VALIDATION_FAILED");
  const listed = (await admin("listDevices", { query: { q: a.user.username, page_size: 100 }, expect: 200 })).body.items;
  assert.equal(listed.find((x) => x.id === login.body.device_id)?.online, true, "the heartbeat shows the device online to admins");

  const probe = (await call("getProbeConfig", { token, expect: 200 })).body;
  assert.equal(probe.probe_host, payload.control_plane.probe_host);
  assert.ok(!payload.control_plane.api_hosts.includes(probe.probe_host), "the probe is on another host name");
  const echoed = await (await fetch(probe.egress_url)).json();
  assert.equal(echoed.ip, "127.0.0.1", "the probe answers the caller's address");

  await call("logout", { token, expect: 204 });
  await call("logout", { token, expect: 204 });
  assert.equal(code(await call("getMe", { token, expect: 401 })), "SESSION_REVOKED");
});

test("refresh: one-time challenge signed by the device; rotation; reusing a refresh token revokes the session", async () => {
  const s = await userWithAllocation("refresh");
  const d = device("e2e refresh");
  const session = await signIn(s, d);
  // A wrong signature, then a challenge already presented.
  const challenge = (await call("refreshChallenge", { body: { device_id: session.device_id }, expect: 200 })).body.challenge;
  const wrong = new Device();
  assert.equal(code(await call("refresh", { body: { refresh_token: session.refresh_token, device_id: session.device_id, challenge, signature: wrong.sign(challenge, session.device_id) }, expect: 401 })), "PROOF_INVALID");
  assert.equal(code(await call("refresh", { body: { refresh_token: session.refresh_token, device_id: session.device_id, challenge, signature: d.sign(challenge, session.device_id) }, expect: 401 })), "PROOF_INVALID", "the challenge was used up");
  // An unknown device gets a challenge, and then no refresh.
  const ghost = randomUUID();
  const ghostChallenge = (await call("refreshChallenge", { body: { device_id: ghost }, expect: 200 })).body.challenge;
  assert.equal(code(await call("refresh", { body: { refresh_token: session.refresh_token, device_id: ghost, challenge: ghostChallenge, signature: d.sign(ghostChallenge, ghost) }, expect: 401 })), "PROOF_INVALID");
  // A refresh token belongs to its device: another user's device, with that device's own valid proof, is refused.
  const other = await userWithAllocation("refresh-other");
  const od = device("e2e other");
  const otherSession = await signIn(other, od);
  const crossed = await refreshVia({ ...otherSession, refresh_token: session.refresh_token }, od, 401);
  assert.equal(code(crossed), "UNAUTHENTICATED");
  await call("getMe", { token: otherSession.access_token, expect: 200 });
  // Rotation.
  const first = await refreshVia(session, d, 200);
  assert.notEqual(first.body.refresh_token, session.refresh_token);
  assert.equal((await call("getMe", { token: first.body.access_token, expect: 200 })).body.id, s.user.id);
  // The old refresh token again: the whole session is revoked.
  const reused = await refreshVia(session, d, 401);
  assert.equal(code(reused), "SESSION_REVOKED");
  assert.equal(code(await call("getMe", { token: first.body.access_token, expect: 401 })), "SESSION_REVOKED", "the session's access tokens stop at once");
  await refreshVia({ ...session, refresh_token: first.body.refresh_token }, d, 401);
});

test("tokens: an access token expires on time; a tampered one, an admin session and a client token in the wrong API are refused", async () => {
  const s = await userWithAllocation("tokens");
  const d = device("e2e tokens");
  const session = await signIn(s, d);
  await call("getMe", { token: session.access_token, expect: 200 });
  const [header, body, signature] = session.access_token.split(".");
  const claims = JSON.parse(Buffer.from(body, "base64url"));
  const forged = [header, Buffer.from(JSON.stringify({ ...claims, sub: randomUUID() })).toString("base64url"), signature].join(".");
  assert.equal(code(await call("getMe", { token: forged, expect: 401 })), "UNAUTHENTICATED");
  // The admin session cookie does not reach the client API, and the client token does not reach the admin API.
  const viaCookie = await fetch(`${state.api}/client/v1/me`, { headers: { Cookie: [...root.cookies].map(([k, v]) => `${k}=${v}`).join("; ") } });
  assert.equal(viaCookie.status, 401);
  const viaBearer = await fetch(`${state.api}/admin/v1/auth/me`, { headers: { Authorization: `Bearer ${session.access_token}` } });
  assert.equal(viaBearer.status, 401);
  // Expiry, with the server's lifetime shortened to a few seconds. The server's
  // clock decides; this machine's clock may jump, so the test asks until the
  // token is refused, within a bound well past the lifetime.
  const deadline = Date.now() + (tokenSeconds + 120) * 1000;
  let res;
  do {
    await sleep(1000);
    res = await api.request("GET", "/me", { token: session.access_token });
  } while (res.status === 200 && Date.now() < deadline);
  assert.deepEqual([res.status, code(res)], [401, "TOKEN_EXPIRED"]);
  await refreshVia(session, d, 200);
});

test("devices: the limit, signing in again, and a new key for the same installation", async () => {
  const s = await userWithAllocation("devices");
  const one = device("e2e one");
  const first = await signIn(s, one);
  const user = (await admin("getUser", { params: { id: s.user.id }, expect: 200 })).body;
  await admin("updateUser", { params: { id: s.user.id }, body: { version: user.version, device_limit: 1 }, expect: 200 });
  const two = device("e2e two");
  const refused = await call("login", { body: { login: s.user.username, password: s.password, device: two.info, remember: true }, expect: 403 });
  assert.equal(code(refused), "DEVICE_LIMIT_REACHED");
  assert.deepEqual([refused.body.error.details.device_limit, refused.body.error.details.device_count], [1, 1]);
  // The same installation signs in again: no new device, the earlier session stays.
  const again = await call("login", { body: { login: s.user.username, password: s.password, device: one.info, remember: true }, expect: 200 });
  assert.equal(again.body.device_id, first.device_id);
  await call("getMe", { token: first.access_token, expect: 200 });
  // A new key for the same installation revokes its earlier sessions.
  one.rekey();
  const rekeyed = await call("login", { body: { login: s.user.username, password: s.password, device: one.info, remember: true }, expect: 200 });
  assert.equal(rekeyed.body.device_id, first.device_id);
  assert.equal(code(await call("getMe", { token: again.body.access_token, expect: 401 })), "SESSION_REVOKED");
  await call("getMe", { token: rekeyed.body.access_token, expect: 200 });
});

test("isolation and events: reclaiming reaches only the owner, then disabling closes the stream and every operation refuses", async () => {
  const a = await userWithAllocation("events-a");
  const b = await userWithAllocation("events-b");
  const da = device("e2e a");
  const db = device("e2e b");
  const sa = await signIn(a, da);
  const sb = await signIn(b, db);
  // A second device of A: its own bundle, bound to it, and A's events too.
  const da2 = device("e2e a second");
  const sa2 = (await call("login", { body: { login: a.user.username, password: a.password, device: da2.info, remember: true }, expect: 200 })).body;
  assert.notEqual(sa2.device_id, sa.device_id);
  assert.equal(openBundle((await call("getConfig", { token: sa2.access_token, expect: 200 })).body, await keys()).device_id, sa2.device_id);
  // Each bundle holds only its own user's allocation; another user's allocation id is refused in a heartbeat.
  const bundleA = openBundle((await call("getConfig", { token: sa.access_token, expect: 200 })).body, await keys());
  assert.deepEqual(bundleA.allocations.map((x) => x.allocation_id), [a.allocation.id]);
  assert.equal(code(await call("heartbeat", { token: sa.access_token, body: { state: "connected", allocation_id: b.allocation.id, client_version: "e2e" }, expect: 400 })), "VALIDATION_FAILED");

  // A's stream gets the reclaim of A's allocation; B's stream, open at the same time, gets nothing of it.
  let streamHeaders;
  // B's stream and A's second device's stream must be open on the server before anything happens:
  // each says so from its onOpen, and A's own stream triggers the reclaim only after both.
  const opened = () => {
    let done;
    const promise = new Promise((resolve) => (done = resolve));
    return { promise, done };
  };
  const bOpen = opened();
  const a2Open = opened();
  const bWatch = events(sb.access_token, { timeoutMs: 20000, until: (e) => e.event !== "ping", onOpen: async () => bOpen.done() });
  const a2Watch = events(sa2.access_token, { timeoutMs: 20000, until: (e, all) => all.some((x) => x.event === "config.changed"), onOpen: async () => a2Open.done() });
  await Promise.all([bOpen.promise, a2Open.promise]);
  const aWatch = events(sa.access_token, {
    timeoutMs: 20000,
    until: (e, all) => all.some((x) => x.event === "config.changed"),
    onOpen: async (headers) => {
      streamHeaders = headers;
      await admin("revokeAllocation", { params: { id: a.allocation.id }, body: { reason: "e2e reclaim with the admin's own words" }, expect: 200 });
    },
  });
  const [aGot, a2Got] = await Promise.all([aWatch, a2Watch]);
  // B's stream ran during the whole reclaim; it is ended by its timeout, having received nothing but pings.
  const bGot = await bWatch;
  // Access tokens live a few seconds in this run and the wait above outlasted them: refresh, as a client does.
  for (const [session, d] of [[sa, da], [sa2, da2], [sb, db]]) Object.assign(session, (await refreshVia(session, d, 200)).body);
  assert.deepEqual(a2Got.events.filter((e) => e.event !== "ping").map((e) => e.event), ["allocation.revoked", "config.changed"], "A's other device gets A's events");
  covered.add("streamEvents");
  assert.match(streamHeaders.get("content-type"), /^text\/event-stream/);
  assert.equal(streamHeaders.get("cache-control"), "no-store");
  const aEvents = aGot.events.filter((e) => e.event !== "ping");
  aEvents.forEach(sseValidator);
  assert.deepEqual(aEvents.map((e) => e.event), ["allocation.revoked", "config.changed"], "in this order");
  assert.deepEqual(aEvents[0].data, { allocation_id: a.allocation.id, reason: "admin" }, "a fixed reason, never the admin's text");
  assert.ok(aEvents.every((e) => /^[1-9][0-9]*$/.test(e.id)), "decimal ids");
  assert.deepEqual(bGot.events.filter((e) => e.event !== "ping"), [], "B saw nothing of A");
  // The new bundle no longer has it; resuming after the first event replays the second.
  const after = openBundle((await call("getConfig", { token: sa.access_token, expect: 200 })).body, await keys());
  assert.deepEqual(after.allocations, []);
  assert.equal(after.version, aEvents[1].data.version);
  const replay = await events(sa.access_token, { lastEventId: aEvents[0].id, timeoutMs: 4000, until: (e) => e.event === "config.changed" });
  assert.deepEqual(replay.events.filter((e) => e.event !== "ping").map((e) => [e.id, e.event]), [[aEvents[1].id, "config.changed"]]);

  // Signing one device out ends only that device's session: its stream gets session.revoked; the other device goes on.
  const loggedOut = await events(sa2.access_token, {
    timeoutMs: 8000,
    onOpen: async () => {
      await call("logout", { token: sa2.access_token, expect: 204 });
    },
  });
  assert.deepEqual(loggedOut.events.filter((e) => e.event !== "ping").map((e) => [e.event, e.data]), [["session.revoked", { reason: "logout" }]]);
  assert.equal(loggedOut.closedByServer, true);
  await call("getMe", { token: sa.access_token, expect: 200 });

  // Disabling A: the stream gets account.disabled last and is closed; then everything but logout refuses.
  const closing = await events(sa.access_token, {
    timeoutMs: 15000,
    onOpen: async () => {
      await admin("disableUser", { params: { id: a.user.id }, body: { reason: "e2e disable" }, expect: 200 });
    },
  });
  const tail = closing.events.filter((e) => e.event !== "ping");
  tail.forEach(sseValidator);
  assert.equal(closing.closedByServer, true, "the server closed the stream");
  assert.equal(tail.at(-1)?.event, "account.disabled", JSON.stringify(tail));
  assert.deepEqual(tail.at(-1).data, { reason: "e2e disable" });
  assert.equal(tail.filter((e) => e.event === "session.revoked").length, 0);
  for (const [id, args] of [["getConfig", {}], ["getMe", {}], ["heartbeat", { body: { state: "disconnected", allocation_id: null, client_version: "e2e" } }]]) {
    assert.equal(code(await call(id, { token: sa.access_token, ...args, expect: 403 })), "ACCOUNT_DISABLED", id);
  }
  assert.equal(code(await refreshVia(sa, da, 403)), "ACCOUNT_DISABLED");
  assert.equal(code(await call("login", { body: { login: a.user.username, password: a.password, device: da.info, remember: true }, expect: 403 })), "ACCOUNT_DISABLED");
  await call("logout", { token: sa.access_token, expect: 204 });
  // B is untouched.
  await call("getMe", { token: sb.access_token, expect: 200 });
});

test("tokens appear only in the answer that issued them; credential secrets only in their own user's bundle", () => {
  for (const token of owner.keys()) {
    const where = seen.filter((r) => r.text.includes(token)).map((r) => r.id);
    assert.equal(where.length, 1, `a token appears in ${where.length} client answers (${where.join(", ")}), not only in the one that issued it`);
    assert.ok(["login", "refresh"].includes(where[0]), where[0]);
  }
  let bundles = 0;
  for (const [user, values] of credentialSecrets) {
    for (const value of values) {
      for (const r of seen.filter((x) => x.text.includes(value))) {
        assert.equal(r.id, "getConfig", `a credential secret appears in a ${r.id} answer`);
        assert.equal(r.user, user, "a credential secret appears in another user's bundle");
        bundles += 1;
      }
    }
  }
  assert.ok(bundles >= 3, `the scan saw bundles that carry credentials (${bundles})`);
});

test("no password, token, device key or credential secret of this suite appears in the audit or sign-in logs", async () => {
  for (const d of devices) secrets.add(devicePrivateKey(d));
  for (const values of credentialSecrets.values()) for (const v of values) secrets.add(v);
  const values = [...secrets].filter((v) => v.length >= 8);
  assert.ok(values.length >= 10, `the suite handled secrets to look for (${values.length})`);
  writeFileSync(process.env.E2E_SECRETS, JSON.stringify(values), { mode: 0o600 });
  for (const [id, query] of [["listAuditLogs", { page_size: 100 }], ["listLoginLogs", { page_size: 100 }]]) {
    let cursor;
    let pages = 0;
    do {
      const page = (await admin(id, { query: { ...query, cursor }, expect: 200 })).body;
      const text = JSON.stringify(page.items);
      for (const v of values) assert.ok(!text.includes(v), `${id} contains a secret of this suite (${v.slice(0, 6)}…)`);
      cursor = page.next_cursor;
      pages += 1;
    } while (cursor && pages < 50);
  }
});

test("every operation of client-v1 answered successfully at least once", () => {
  const missing = contract.operations.map((o) => o.id).filter((id) => !covered.has(id));
  assert.deepEqual(missing, []);
  assert.equal(contract.doc.info.version, "1.0.0-m3a");
});
