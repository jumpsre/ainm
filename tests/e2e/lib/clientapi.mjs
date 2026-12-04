// A client of the /client/v1 API that behaves like an installed desktop
// client: it has its own install id and Ed25519 device key, signs refresh
// challenges with that key, and reads the event stream. Every response is
// returned raw, so the tests check it against client-v1.yaml themselves.
import { createHash, generateKeyPairSync, randomUUID, sign, verify, createPublicKey } from "node:crypto";

const b64url = (buf) => Buffer.from(buf).toString("base64url");

/** The raw 32-byte public key of an Ed25519 KeyObject, base64url. */
function rawPublicKey(publicKey) {
  // SPKI DER for Ed25519 is a fixed 12-byte prefix followed by the key.
  return b64url(publicKey.export({ format: "der", type: "spki" }).subarray(12));
}

/** A KeyObject for a raw base64url Ed25519 public key. */
export function publicKeyFromRaw(raw) {
  const prefix = Buffer.from("302a300506032b6570032100", "hex");
  return createPublicKey({ key: Buffer.concat([prefix, Buffer.from(raw, "base64url")]), format: "der", type: "spki" });
}

export class Device {
  constructor({ name = "e2e-device", os = "linux", arch = "amd64" } = {}) {
    const { publicKey, privateKey } = generateKeyPairSync("ed25519");
    this.installId = randomUUID();
    this.privateKey = privateKey;
    this.publicKey = rawPublicKey(publicKey);
    this.info = { install_id: this.installId, public_key: this.publicKey, name, os, arch, client_version: "e2e" };
  }
  /** A new key for the same installation, as after a reinstall that kept the install id. */
  rekey() {
    const { publicKey, privateKey } = generateKeyPairSync("ed25519");
    this.privateKey = privateKey;
    this.publicKey = rawPublicKey(publicKey);
    this.info = { ...this.info, public_key: this.publicKey };
  }
  sign(challenge, deviceId) {
    return b64url(sign(null, Buffer.from(`ainm-refresh-v1\n${challenge}\n${deviceId.toLowerCase()}`, "utf8"), this.privateKey));
  }
}

export class ClientApi {
  constructor(base) {
    this.base = base.replace(/\/$/, "") + "/client/v1";
  }

  async request(method, path, { token, body, headers = {} } = {}) {
    const res = await fetch(this.base + path, {
      method,
      headers: { ...(body === undefined ? {} : { "Content-Type": "application/json" }), ...(token ? { Authorization: `Bearer ${token}` } : {}), ...headers },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    const text = await res.text();
    let parsed = text;
    try {
      parsed = text ? JSON.parse(text) : undefined;
    } catch {
      /* not JSON */
    }
    return { status: res.status, body: parsed, type: res.headers.get("content-type") ?? "", headers: res.headers };
  }

  login(login, password, device, remember = true) {
    return this.request("POST", "/auth/login", { body: { login, password, device: device.info, remember } });
  }

  /** Challenge, sign, refresh: the whole proof of possession. */
  async refresh(session, device) {
    const challenge = await this.request("POST", "/auth/refresh/challenge", { body: { device_id: session.device_id } });
    if (challenge.status !== 200) return challenge;
    return this.request("POST", "/auth/refresh", {
      body: { refresh_token: session.refresh_token, device_id: session.device_id, challenge: challenge.body.challenge, signature: device.sign(challenge.body.challenge, session.device_id) },
    });
  }

  /**
   * Opens the event stream and collects events until `until` returns true,
   * the stream ends, or `timeoutMs` passes. `onOpen` runs once the response
   * headers have arrived, i.e. once the server has the stream: a test
   * triggers what it waits for from there, so no event is sent too early.
   */
  async events(token, { lastEventId, until = () => false, timeoutMs = 15000, onOpen = async () => {} } = {}) {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), timeoutMs);
    const got = [];
    let status;
    let closedByServer = false;
    try {
      const res = await fetch(this.base + "/events", {
        headers: { Authorization: `Bearer ${token}`, Accept: "text/event-stream", ...(lastEventId ? { "Last-Event-ID": lastEventId } : {}) },
        signal: controller.signal,
      });
      status = res.status;
      if (status !== 200) return { status, events: got, closedByServer, body: await res.text() };
      const headers = res.headers;
      await onOpen(headers);
      const decoder = new TextDecoder();
      let buffer = "";
      for await (const chunk of res.body) {
        buffer += decoder.decode(chunk, { stream: true });
        let end;
        while ((end = buffer.indexOf("\n\n")) >= 0) {
          const block = buffer.slice(0, end);
          buffer = buffer.slice(end + 2);
          const event = { id: undefined, event: "message", data: "" };
          for (const line of block.split("\n")) {
            if (line.startsWith("id:")) event.id = line.slice(3).trim();
            else if (line.startsWith("event:")) event.event = line.slice(6).trim();
            else if (line.startsWith("data:")) event.data += line.slice(5).trim();
          }
          event.data = event.data ? JSON.parse(event.data) : undefined;
          got.push(event);
          if (until(event, got)) {
            controller.abort();
            return { status, events: got, closedByServer };
          }
        }
      }
      closedByServer = true;
    } catch (error) {
      if (error.name !== "AbortError" && error.cause?.name !== "AbortError") throw error;
    } finally {
      clearTimeout(timer);
    }
    return { status, events: got, closedByServer };
  }
}

/** The raw 32-byte private key of a device, base64url: one of the secrets that must never leave it. */
export const devicePrivateKey = (device) => Buffer.from(device.privateKey.export({ format: "der", type: "pkcs8" }).subarray(16)).toString("base64url");

/** Verifies a config bundle with a published key and returns the parsed payload, or throws. */
export function openBundle(bundle, keys) {
  const key = keys.find((k) => k.kid === bundle.kid);
  if (!key) throw new Error(`no published key ${bundle.kid}`);
  const bytes = Buffer.from(bundle.payload, "base64url");
  if (!verify(null, bytes, publicKeyFromRaw(key.public_key), Buffer.from(bundle.signature, "base64url"))) throw new Error("bad signature");
  return JSON.parse(bytes.toString("utf8"));
}

export const fingerprint = (raw) => createHash("sha256").update(Buffer.from(raw, "base64url")).digest("hex");
