// The permission matrix: every operation of the contract, as each of the
// five built-in roles, on the real API. What the server allows must be
// exactly what the contract's x-permissions grants. Also: every operation
// without a session, and every changing operation without a CSRF token.
//
// Requests carry ids that do not exist and empty bodies, so that an allowed
// request changes nothing: what is examined is whether the server lets the
// role through to the operation, not what the operation does. Allowed means
// anything but 401 and but 403 PERMISSION_DENIED; refused means exactly
// 403 PERMISSION_DENIED.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import test from "node:test";
import { Client } from "../lib/client.mjs";
import { loadContract, pathOf } from "../lib/contract.mjs";
import { clientFor, state } from "../lib/state.mjs";

const contract = loadContract();
const clients = Object.fromEntries(contract.roles.map((role) => [role, clientFor(role)]));

function send(client, operation, options = {}) {
  const params = Object.fromEntries(operation.pathParams.map((name) => [name, randomUUID()]));
  return client.request(operation.method, pathOf(operation, params), { body: operation.hasBody ? {} : undefined, ...options });
}
const code = (res) => res.body?.error?.code;

test("the sessions prepared for the five roles hold exactly the permissions the contract grants", async () => {
  assert.deepEqual(Object.keys(state.roles).sort(), [...contract.roles].sort());
  for (const role of contract.roles) {
    const me = await clients[role].request("GET", "/auth/me");
    assert.equal(me.status, 200, `${role}: ${JSON.stringify(me.body)}`);
    assert.deepEqual(me.body.admin.roles, [role]);
    const granted = Object.entries(contract.grants).filter(([, holders]) => holders.includes(role)).map(([permission]) => permission);
    assert.deepEqual([...me.body.permissions].sort(), granted.sort(), `permissions of ${role}`);
  }
});

test("every permission an operation names is one the contract defines", () => {
  for (const operation of contract.operations) {
    assert.ok(["none", "authenticated"].includes(operation.permission) || contract.grants[operation.permission], `${operation.id}: unknown permission ${operation.permission}`);
  }
});

test("five roles x every operation: allowed exactly where the contract grants the permission", async (t) => {
  // Signing out as a role would end the session the rest of the matrix uses; it is examined for each role in the last test.
  const examined = contract.operations.filter((o) => o.permission !== "none" && o.id !== "logout");
  let checks = 0;
  const wrong = [];
  for (const operation of examined) {
    for (const role of contract.roles) {
      const allowed = operation.permission === "authenticated" || contract.grants[operation.permission].includes(role);
      const res = await send(clients[role], operation);
      const refused = res.status === 403 && code(res) === "PERMISSION_DENIED";
      const got = res.status === 401 ? "not signed in" : refused ? "refused" : "allowed";
      // Being let through to the operation must not end in a server error either.
      if (res.status >= 500) wrong.push(`${operation.id} as ${role}: server error ${res.status}`);
      if (got !== (allowed ? "allowed" : "refused")) wrong.push(`${operation.id} as ${role}: contract says ${allowed ? "allowed" : "refused"}, server answered ${res.status} ${code(res) ?? ""}`);
      checks++;
    }
  }
  t.diagnostic(`${checks} role and operation pairs examined`);
  assert.deepEqual(wrong, []);
  assert.equal(checks, examined.length * contract.roles.length);
  // All of the contract is in the matrix, except what needs no permission and signing out.
  assert.equal(examined.length, contract.operations.filter((o) => o.permission !== "none").length - 1);
});

test("an operation that needs a fresh confirmation of identity asks for it only from a role that may perform it", async () => {
  const guarded = contract.operations.filter((o) => o.reauth);
  assert.ok(guarded.length >= 6);
  // The auditor may do none of them and the network admin only one: neither has confirmed identity in this run.
  for (const operation of guarded) {
    for (const role of ["auditor", "network_admin"]) {
      const res = await send(clients[role], operation);
      const allowed = contract.grants[operation.permission].includes(role);
      assert.equal(res.status, 403, `${operation.id} as ${role}`);
      assert.equal(code(res), allowed ? "REAUTH_REQUIRED" : "PERMISSION_DENIED", `${operation.id} as ${role}`);
    }
  }
});

test("without a session, every operation that needs one answers 401", async () => {
  const anonymous = new Client(state.api);
  let checks = 0;
  for (const operation of contract.operations.filter((o) => o.security !== "none")) {
    const res = await send(anonymous, operation);
    assert.equal(res.status, 401, `${operation.id}: ${JSON.stringify(res.body)}`);
    assert.equal(code(res), "UNAUTHENTICATED", operation.id);
    checks++;
  }
  assert.equal(checks, contract.operations.filter((o) => o.security !== "none").length);
  // A cookie that is not a session is no better than none.
  const forged = new Client(state.api, { cookies: { anm_admin_session: "forged" }, csrf: "forged" });
  assert.equal((await forged.request("GET", "/auth/me")).status, 401);
  assert.equal((await forged.request("GET", "/users")).status, 401);
});

test("without the CSRF token, every changing operation of a session is refused, and nothing is done", async () => {
  const root = clients.super_admin;
  const changing = contract.operations.filter((o) => o.security === "session" && o.method !== "GET");
  assert.ok(changing.length >= 35);
  for (const operation of changing) {
    for (const options of [{ csrf: false }, { headers: { "X-CSRF-Token": "not-the-token" } }]) {
      const res = await send(root, operation, options);
      assert.equal(res.status, 403, `${operation.id}: ${JSON.stringify(res.body)}`);
      assert.equal(code(res), "CSRF_FAILED", operation.id);
    }
  }
  // Signing out was among them, and the session is still there.
  assert.equal((await root.request("GET", "/auth/me")).status, 200);
});

test("signing out is allowed to each of the five roles, and ends that session only", async () => {
  // The matrix above leaves signing out aside, because it would end the
  // sessions the matrix uses. Here every role signs in to a session of its
  // own and signs out of it.
  const logout = contract.byId.get("logout");
  assert.equal(logout.permission, "authenticated");
  const { signIn } = await import("../lib/accounts.mjs");
  for (const role of contract.roles) {
    const client = await signIn(state.api, state.roles[role]);
    assert.equal((await client.request("GET", "/auth/me")).status, 200, role);
    const res = await send(client, logout);
    assert.equal(res.status, 204, `logout as ${role}: ${JSON.stringify(res.body)}`);
    assert.equal(contract.mismatch(logout, res.status, res.body, res.type), null, role);
    assert.equal((await client.request("GET", "/auth/me")).status, 401, role);
    // The session the matrix used is another one, and still valid.
    assert.equal((await clients[role].request("GET", "/auth/me")).status, 200, role);
  }
});
