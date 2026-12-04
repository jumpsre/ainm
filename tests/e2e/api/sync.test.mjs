// The 3x-ui chain, on the real API, PostgreSQL and 3x-ui (once on each
// supported series, 3.12 and 3.4): ops create a
// client in 3x-ui, the platform synchronises it, an admin gives it to a
// user and reclaims it, ops disable the client in 3x-ui, and the next
// synchronisation releases the IP. Nobody states anything to the platform:
// the release comes from what the platform read on the panel.
//
// Every response is checked against the contract. At the end, the record
// of the proxy in front of the panel shows that the platform only read.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import test from "node:test";
import { loadContract, pathOf } from "../lib/contract.mjs";
import { clientFor, state } from "../lib/state.mjs";
import { addClient, addInbound, PANELS, recorded, setClientEnabled, writes } from "../lib/xui.mjs";

const contract = loadContract();
const root = clientFor("super_admin");
const suffix = Date.now().toString(36);
const idempotent = () => ({ "Idempotency-Key": randomUUID() });

async function call(id, { params, query, body, headers, expect } = {}) {
  const operation = contract.byId.get(id);
  const res = await root.request(operation.method, pathOf(operation, params), { query, body, headers });
  assert.equal(contract.mismatch(operation, res.status, res.body, res.type), null, `${id} answered ${res.status} not as the contract says: ${JSON.stringify(res.body)?.slice(0, 400)}`);
  if (expect !== undefined) assert.equal(res.status, expect, `${id}: ${JSON.stringify(res.body)?.slice(0, 400)}`);
  return res;
}
const errorCode = (res) => res.body?.error?.code;

/** Every audit entry of an action, all pages. */
async function audit(action) {
  const items = [];
  let cursor;
  do {
    const page = (await call("listAuditLogs", { query: { action, page_size: 100, cursor }, expect: 200 })).body;
    items.push(...page.items);
    cursor = page.next_cursor;
  } while (cursor);
  return items;
}

for (const xp of PANELS) {
  const tag = `${suffix}-${xp.release.replace(".", "")}`;
  test(`on 3x-ui ${xp.release}: a client created in 3x-ui is synchronised, allocated, reclaimed, disabled by ops and released by the synchronisation`, async () => {
    // Only the synchronisations this test asks for: the scheduled one would make the counts below depend on timing.
    const interval = (await call("getSettings", { expect: 200 })).body.sync_interval_seconds;
    await call("updateSettings", { body: { sync_interval_seconds: 3600 }, expect: 200 });

    // ---- Ops, in 3x-ui: an inbound with two clients.
    const remark = `e2e-chain-${tag}`;
    const inbound = await addInbound(remark, xp);
    const held = await addClient(inbound, `e2e-chain-${tag}-a`, xp);
    const spare = await addClient(inbound, `e2e-chain-${tag}-b`, xp);

    // ---- The platform registers the panel through the recording proxy, with the node-sync token, and reads it.
    await call("reauth", { body: { password: state.root.password }, expect: 204 });
    const panel = (await call("createPanel", { body: { name: `e2e-chain-${tag}`, base_url: xp.proxy, token: xp.syncToken, server_address: "proxy.e2e.test", note: "" }, expect: 201 })).body;
    const sync = async () => {
      const result = (await call("syncPanel", { params: { id: panel.id }, expect: 200 })).body;
      assert.equal(result.ok, true, JSON.stringify(result));
      return result;
    };
    await sync();
    // The version it reports, and whether its token can do everything there (3.4 has one token with full rights).
    const read = (await call("getPanel", { params: { id: panel.id }, expect: 200 })).body;
    assert.equal(read.xui_version.replace(/^v/, ""), xp.version.replace(/^v/, ""));
    assert.equal(read.token_full_access, xp.release === "3.4");
    const node = (await call("listNodes", { query: { q: remark }, expect: 200 })).body.items.find((n) => n.panel_id === panel.id);
    assert.ok(node, "the inbound became a node");
    const credentials = (await call("listCredentials", { query: { node_id: node.id }, expect: 200 })).body.items;
    const credentialOf = (client) => credentials.find((c) => c.label === client.email);
    const [credential, other] = [credentialOf(held), credentialOf(spare)];
    assert.ok(credential && other, "both clients became credentials");
    for (const c of [credential, other]) assert.deepEqual([c.source, c.upstream_state, c.allocated_to], ["xui", "ok", null]);

    // ---- An IP on that node, and a user.
    const address = `198.18.${1 + Math.floor(Math.random() * 250)}.${10 + Math.floor(Math.random() * 200)}`;
    const ip = (await call("createIp", { body: { address, label: "chain", country: "US", ip_type: "datacenter", node_id: node.id }, headers: idempotent(), expect: 201 })).body;
    await call("setIpStatus", { params: { id: ip.id }, body: { status: "available", note: "checked by e2e" }, expect: 200 });
    const user = (await call("createUser", { body: { username: `e2e-chain-${tag}` }, headers: idempotent(), expect: 201 })).body.user;
    const second = (await call("createUser", { body: { username: `e2e-chain2-${tag}` }, headers: idempotent(), expect: 201 })).body.user;

    // ---- Allocate the synchronised credential, then reclaim it.
    const allocation = (await call("createAllocation", { body: { user_id: user.id, ip_id: ip.id, credential_id: credential.id }, headers: idempotent(), expect: 201 })).body;
    assert.equal(allocation.status, "active");
    assert.equal((await call("revokeAllocation", { params: { id: allocation.id }, body: { reason: "e2e chain" }, expect: 200 })).body.status, "revoking");
    // Held: the IP cannot be given to anyone else yet.
    assert.equal((await call("getIp", { params: { id: ip.id }, expect: 200 })).body.status, "allocated");
    assert.equal(errorCode(await call("createAllocation", { body: { user_id: second.id, ip_id: ip.id, credential_id: other.id }, headers: idempotent(), expect: 409 })), "IP_ALREADY_ALLOCATED");
    // While the client still works in 3x-ui, a synchronisation releases nothing.
    assert.equal((await sync()).allocations_released, 0);
    assert.equal((await call("getAllocation", { params: { id: allocation.id }, expect: 200 })).body.status, "revoking");

    // ---- Ops disable the client in 3x-ui. The next synchronisation sees it and releases the IP.
    await setClientEnabled(held, false, xp);
    const released = await sync();
    assert.equal(released.allocations_released, 1, JSON.stringify(released));
    const revoked = (await call("getAllocation", { params: { id: allocation.id }, expect: 200 })).body;
    assert.equal(revoked.status, "revoked");
    assert.equal(revoked.upstream_disabled_confirmed_by, "sync");
    assert.ok(revoked.upstream_disabled_confirmed_at);
    assert.equal((await call("getIp", { params: { id: ip.id }, expect: 200 })).body.status, "available");
    const disabled = (await call("listCredentials", { query: { node_id: node.id }, expect: 200 })).body.items.find((c) => c.id === credential.id);
    assert.equal(disabled.upstream_state, "disabled");
    // A credential that no longer works on the proxy server is not given out again.
    assert.equal(errorCode(await call("createAllocation", { body: { user_id: second.id, ip_id: ip.id, credential_id: credential.id }, headers: idempotent(), expect: 409 })), "CREDENTIAL_NOT_AVAILABLE");
    // The IP is free again, with a working credential.
    const again = (await call("createAllocation", { body: { user_id: second.id, ip_id: ip.id, credential_id: other.id }, headers: idempotent(), expect: 201 })).body;
    assert.equal(again.status, "active");

    // ---- The release is in the audit log as the system's, and nobody stated anything.
    const releases = (await audit("allocation.sync-release")).filter((e) => e.resource_id === allocation.id);
    assert.equal(releases.length, 1, "one audit entry for the release");
    assert.deepEqual([releases[0].actor_type, releases[0].result, releases[0].before?.status, releases[0].after?.status], ["system", "success", "revoking", "revoked"]);
    assert.deepEqual((await audit("allocation.confirm-upstream-disabled")).filter((e) => e.resource_id === allocation.id), [], "no admin statement for this allocation");
    for (const action of ["panel.create", "panel.sync", "allocation.sync-release"]) {
      const text = JSON.stringify(await audit(action));
      for (const secret of [xp.syncToken, xp.adminToken, held.id, spare.id]) assert.ok(!text.includes(secret), `a secret appears in the audit entries of ${action}`);
    }

    // ---- Stop synchronising this panel, so the browser runs see only their own panels; restore the interval.
    const latest = (await call("getPanel", { params: { id: panel.id }, expect: 200 })).body;
    assert.ok(!JSON.stringify(latest).includes(xp.syncToken));
    await call("updatePanel", { params: { id: panel.id }, body: { version: latest.version, enabled: false }, expect: 200 });
    await call("updateSettings", { body: { sync_interval_seconds: interval }, expect: 200 });
  });
}

for (const xp of PANELS) {
  test(`the platform's requests to 3x-ui ${xp.release} so far are all reads`, () => {
    const requests = recorded({ panel: xp });
    assert.ok(requests.length >= 6, `the record holds the requests of the synchronisations (${requests.length})`);
    assert.ok(requests.some((r) => r.path === "/panel/api/inbounds/list"), "the inbounds were read through the proxy");
    assert.deepEqual(writes(requests), [], "requests that are not reads of the panel");
  });
}
