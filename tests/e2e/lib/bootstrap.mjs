// Prepares the accounts the tests use, through the real sign-in flow: the
// first super admin, one admin for each built-in role, and one super admin
// per browser layout that has not signed in yet.
import assert from "node:assert/strict";
import { readFileSync, writeFileSync } from "node:fs";
import { enroll } from "./accounts.mjs";
import { Client } from "./client.mjs";
import { loadContract } from "./contract.mjs";

const api = process.env.E2E_API;
const first = JSON.parse(readFileSync(process.env.E2E_FIRST_ADMIN, "utf8"));
const contract = loadContract();

const root = await enroll(api, first.username, first.password);
const client = new Client(api, root);
// Managing admins needs a fresh confirmation of identity. The password is
// used: the authenticator code of this time step was spent on signing in.
let res = await client.request("POST", "/auth/reauth", { body: { password: root.password } });
assert.equal(res.status, 204, `reauth: ${JSON.stringify(res.body)}`);

// Panels are synchronised only when a test asks. A scheduled synchronisation
// running at the same moment as a test's "Sync now" makes that one answer
// 409, which the tests would read as a failure of what they check.
res = await client.request("PATCH", "/settings", { body: { sync_interval_seconds: 3600 } });
assert.equal(res.status, 200, `settings: ${JSON.stringify(res.body)}`);

const create = async (username, roles) => {
  const created = await client.request("POST", "/admins", { body: { username, display_name: username, roles } });
  assert.equal(created.status, 201, `create ${username}: ${JSON.stringify(created.body)}`);
  return { username, initialPassword: created.body.initial_password, id: created.body.admin.id };
};

const roles = {};
for (const role of contract.roles) {
  const username = `e2e.${role.replace("_", "-")}`;
  roles[role] = role === "super_admin" ? root : await enroll(api, username, (await create(username, [role])).initialPassword);
  console.log(`[bootstrap] ${role}: ${roles[role].username} signed in with a second factor`);
}
const web = {};
for (const layout of ["light", "dark", "phone"]) web[layout] = await create(`web.${layout}`, ["super_admin"]);

writeFileSync(process.env.E2E_STATE, JSON.stringify({ api, web: process.env.E2E_WEB, root, roles, browser: web }, null, 2), { mode: 0o600 });
console.log("[bootstrap] accounts ready");
