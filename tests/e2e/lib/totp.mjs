// Time-based one-time passwords (RFC 6238), as an authenticator app computes them.
import { createHmac } from "node:crypto";

const ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";

function base32(text) {
  let bits = "";
  for (const ch of text.replace(/=+$/, "").toUpperCase()) {
    const value = ALPHABET.indexOf(ch);
    if (value < 0) throw new Error("not a base32 secret");
    bits += value.toString(2).padStart(5, "0");
  }
  const bytes = [];
  for (let i = 0; i + 8 <= bits.length; i += 8) bytes.push(parseInt(bits.slice(i, i + 8), 2));
  return Buffer.from(bytes);
}

export const STEP_SECONDS = 30;
export const currentStep = (now = Date.now()) => Math.floor(now / 1000 / STEP_SECONDS);

export function totp(secret, step = currentStep()) {
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(step));
  const mac = createHmac("sha1", base32(secret)).update(counter).digest();
  const offset = mac[mac.length - 1] & 0x0f;
  return String((mac.readUInt32BE(offset) & 0x7fffffff) % 1_000_000).padStart(6, "0");
}

/**
 * A code for a time step that was not used before for this secret. The
 * server accepts each code once, so a second sign-in waits for the next step.
 */
const lastStep = new Map();
export async function freshCode(secret) {
  while (lastStep.get(secret) === currentStep()) await new Promise((r) => setTimeout(r, 500));
  // Not in the last second of a step: the code must still be current when it arrives.
  while (Date.now() / 1000 % STEP_SECONDS > STEP_SECONDS - 2) await new Promise((r) => setTimeout(r, 300));
  if (lastStep.get(secret) === currentStep()) return freshCode(secret);
  lastStep.set(secret, currentStep());
  return totp(secret);
}

/** Tells this module that a code of the current step was used elsewhere, such as in the browser. */
export function markUsed(secret) {
  lastStep.set(secret, currentStep());
}
