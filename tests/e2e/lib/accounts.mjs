// Signing admins in the way a person does: password, then the first-time
// steps or a code from the authenticator.
import assert from "node:assert/strict";
import { Client } from "./client.mjs";
import { freshCode, markUsed } from "./totp.mjs";

/** A password no weak-password list contains. */
export const newPassword = (name) => `E2e!${name}-${Math.random().toString(36).slice(2, 12)}-Zq7`;

/**
 * First sign-in with a one-time initial password: sets a new password,
 * binds an authenticator and ends with a session. Returns everything needed
 * to sign in again. `check(operationId, response)` sees every response.
 */
export async function enroll(origin, username, initialPassword, check = () => {}) {
  const client = new Client(origin);
  const password = newPassword(username);
  let res = await client.request("POST", "/auth/login", { body: { username, password: initialPassword } });
  check("login", res);
  assert.equal(res.status, 200, `login of ${username}: ${JSON.stringify(res.body)}`);
  assert.equal(res.body.next, "password_change");
  res = await client.request("POST", "/auth/password/initial", { body: { new_password: password } });
  check("changeInitialPassword", res);
  assert.equal(res.status, 200, JSON.stringify(res.body));
  assert.equal(res.body.next, "totp_setup");
  res = await client.request("POST", "/auth/totp/setup");
  check("totpSetup", res);
  assert.equal(res.status, 200, JSON.stringify(res.body));
  const secret = res.body.secret;
  res = await client.request("POST", "/auth/totp/confirm", { body: { code: await freshCode(secret) } });
  check("totpConfirm", res);
  assert.equal(res.status, 200, JSON.stringify(res.body));
  return { username, password, secret, recoveryCodes: res.body.recovery_codes, admin: res.body.session.admin, ...client.save() };
}

/**
 * Signs in an enrolled admin with password and authenticator code.
 *
 * The server accepts a code once. Another process of this run (the step that
 * prepared the accounts, an earlier suite) may have used the code of the
 * current 30-second step for this account, which this process cannot know;
 * the server then answers TOTP_INVALID, and the sign-in is made once more
 * with the code of the next step. A second refusal is a failure.
 */
export async function signIn(origin, account, check = () => {}) {
  for (const attempt of [1, 2]) {
    const client = new Client(origin);
    let res = await client.request("POST", "/auth/login", { body: { username: account.username, password: account.password } });
    check("login", res);
    assert.equal(res.status, 200, JSON.stringify(res.body));
    assert.equal(res.body.next, "totp");
    res = await client.request("POST", "/auth/totp", { body: { code: await freshCode(account.secret) } });
    check("totpVerify", res);
    if (attempt === 1 && res.status === 401 && res.body?.error?.code === "TOTP_INVALID") {
      markUsed(account.secret);
      continue;
    }
    assert.equal(res.status, 200, JSON.stringify(res.body));
    return client;
  }
  throw new Error("unreachable");
}
