import type { Schemas } from "../../api/client";
import type { MessageKey } from "../../i18n";
import { isoToDateInput } from "../../lib/format";

export type Node = Schemas["Node"];
export type Protocol = Schemas["Protocol"];
type Transport = Schemas["Transport"];
type Network = NonNullable<Transport["network"]>;
type Security = NonNullable<Transport["security"]>;

export const PROTOCOLS: Protocol[] = ["vless", "vmess", "trojan", "shadowsocks", "socks5", "http"];

/** What each protocol can be combined with. An empty list means the protocol has no such setting. */
const spec: Record<Protocol, { networks: Network[]; securities: Security[]; ciphers?: string[]; cipherRequired?: boolean }> = {
  vless: { networks: ["tcp", "ws", "grpc"], securities: ["none", "tls", "reality"] },
  vmess: { networks: ["tcp", "ws", "grpc"], securities: ["none", "tls"], ciphers: ["auto", "aes-128-gcm", "chacha20-poly1305", "none", "zero"] },
  trojan: { networks: ["tcp", "ws", "grpc"], securities: ["tls", "reality"] },
  shadowsocks: {
    networks: [],
    securities: [],
    ciphers: ["aes-128-gcm", "aes-256-gcm", "chacha20-ietf-poly1305", "2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305"],
    cipherRequired: true,
  },
  socks5: { networks: [], securities: [] },
  http: { networks: [], securities: ["none", "tls"] },
};

export const networksOf = (protocol: Protocol) => spec[protocol].networks;
export const securitiesOf = (protocol: Protocol) => spec[protocol].securities;
export const ciphersOf = (protocol: Protocol) => spec[protocol].ciphers ?? [];

/** Whether credentials of the protocol have a username besides the secret. */
export const hasUsername = (protocol: Protocol) => protocol === "socks5" || protocol === "http";
/** Whether the secret of a credential of the protocol is a UUID. */
export const secretIsUuid = (protocol: Protocol) => protocol === "vless" || protocol === "vmess";

export type NodeFields = {
  name: string;
  groupName: string;
  protocol: Protocol;
  serverAddress: string;
  serverPort: string;
  network: Network;
  security: Security;
  sni: string;
  alpn: string;
  wsPath: string;
  wsHost: string;
  grpcServiceName: string;
  flow: string;
  realityPublicKey: string;
  realityShortId: string;
  fingerprint: string;
  cipher: string;
  allowInsecure: boolean;
  expires: string;
  note: string;
};

/** The connection settings of the form. Which of them apply depends on the protocol and on each other. */
export type TransportField = "network" | "security" | "sni" | "alpn" | "wsPath" | "wsHost" | "grpcServiceName" | "flow" | "realityPublicKey" | "realityShortId" | "fingerprint" | "cipher" | "allowInsecure";

/** The connection settings that apply to what the form holds now, in the order they are shown. */
export function visibleFields(form: Pick<NodeFields, "protocol" | "network" | "security">): TransportField[] {
  const { protocol } = form;
  const fields: TransportField[] = [];
  const hasNetwork = networksOf(protocol).length > 0;
  const security = securitiesOf(protocol).length > 0 ? form.security : "none";
  if (ciphersOf(protocol).length > 0) fields.push("cipher");
  if (hasNetwork) fields.push("network");
  if (hasNetwork && form.network === "ws") fields.push("wsPath", "wsHost");
  if (hasNetwork && form.network === "grpc") fields.push("grpcServiceName");
  if (securitiesOf(protocol).length > 0) fields.push("security");
  if (security !== "none") fields.push("sni");
  if (security === "reality") fields.push("realityPublicKey", "realityShortId");
  // The settings below are part of a proxy protocol's TLS handshake; a plain HTTP proxy over TLS has none of them.
  if (security !== "none" && hasNetwork) fields.push("fingerprint");
  if (security === "tls" && hasNetwork) fields.push("alpn");
  if (security === "tls") fields.push("allowInsecure");
  if (protocol === "vless" && form.network === "tcp" && security !== "none") fields.push("flow");
  return fields;
}

export function fieldsOfNode(node?: Node): NodeFields {
  const protocol = node?.protocol ?? "vless";
  const tr = node?.transport ?? {};
  return {
    name: node?.name ?? "",
    groupName: node?.group_name ?? "",
    protocol,
    serverAddress: node?.server_address ?? "",
    serverPort: node ? String(node.server_port) : "443",
    network: tr.network ?? "tcp",
    security: tr.security ?? defaultSecurity(protocol),
    sni: tr.sni ?? "",
    alpn: (tr.alpn ?? []).join(", "),
    wsPath: tr.ws_path ?? "",
    wsHost: tr.ws_host ?? "",
    grpcServiceName: tr.grpc_service_name ?? "",
    flow: tr.flow ?? "",
    realityPublicKey: tr.reality_public_key ?? "",
    realityShortId: tr.reality_short_id ?? "",
    fingerprint: tr.fingerprint ?? "",
    cipher: tr.cipher ?? defaultCipher(protocol),
    allowInsecure: tr.allow_insecure ?? false,
    expires: isoToDateInput(node?.expires_at),
    note: node?.note ?? "",
  };
}

function defaultSecurity(protocol: Protocol): Security {
  const options = securitiesOf(protocol);
  return options.includes("tls") ? "tls" : (options[0] ?? "none");
}

function defaultCipher(protocol: Protocol): string {
  return protocol === "vmess" ? "auto" : "";
}

/** The form after another protocol was chosen: settings the new protocol does not have go back to its defaults. */
export function withProtocol(form: NodeFields, protocol: Protocol): NodeFields {
  return {
    ...form,
    protocol,
    network: networksOf(protocol).includes(form.network) ? form.network : "tcp",
    security: securitiesOf(protocol).includes(form.security) ? form.security : defaultSecurity(protocol),
    cipher: ciphersOf(protocol).includes(form.cipher) ? form.cipher : defaultCipher(protocol),
  };
}

const HOST = /^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$/;
const IPV6 = /^[0-9A-Fa-f:.]+$/;

/** What is wrong with the form, by field. Empty when it can be saved. */
export function validateNode(form: NodeFields): Partial<Record<keyof NodeFields, MessageKey>> {
  const errors: Partial<Record<keyof NodeFields, MessageKey>> = {};
  const shown = new Set(visibleFields(form));
  if (form.name.trim() === "") errors.name = "nodes.name.required";
  const address = form.serverAddress.trim();
  // A host name or an IP address: no scheme, port or path.
  if (!(HOST.test(address) || (address.includes(":") && IPV6.test(address)))) errors.serverAddress = "nodes.address.invalid";
  const port = Number(form.serverPort);
  if (!/^\d{1,5}$/.test(form.serverPort.trim()) || port < 1 || port > 65535) errors.serverPort = "nodes.port.invalid";
  if (shown.has("cipher") && spec[form.protocol].cipherRequired && form.cipher === "") errors.cipher = "nodes.cipher.required";
  if (shown.has("wsPath") && form.wsPath !== "" && !form.wsPath.startsWith("/")) errors.wsPath = "nodes.wsPath.invalid";
  if (shown.has("realityPublicKey")) {
    if (form.network === "ws") errors.network = "nodes.reality.noWs";
    if (form.realityPublicKey.trim() === "") errors.realityPublicKey = "nodes.realityPublicKey.required";
    if (form.sni.trim() === "") errors.sni = "nodes.sni.required";
    if (!/^([0-9A-Fa-f]{2}){0,8}$/.test(form.realityShortId.trim())) errors.realityShortId = "nodes.realityShortId.invalid";
  }
  return errors;
}

/** The connection settings to save: only those that apply, and of those only the ones that were filled in. */
export function transportOf(form: NodeFields): Transport {
  const shown = new Set(visibleFields(form));
  const tr: Transport = {};
  const text = (field: TransportField, value: string, assign: (v: string) => void) => {
    if (shown.has(field) && value.trim() !== "") assign(value.trim());
  };
  if (shown.has("network")) tr.network = form.network;
  if (shown.has("security")) tr.security = form.security;
  text("cipher", form.cipher, (v) => (tr.cipher = v));
  text("sni", form.sni, (v) => (tr.sni = v));
  text("wsPath", form.wsPath, (v) => (tr.ws_path = v));
  text("wsHost", form.wsHost, (v) => (tr.ws_host = v));
  text("grpcServiceName", form.grpcServiceName, (v) => (tr.grpc_service_name = v));
  text("flow", form.flow, (v) => (tr.flow = v));
  text("realityPublicKey", form.realityPublicKey, (v) => (tr.reality_public_key = v));
  text("realityShortId", form.realityShortId, (v) => (tr.reality_short_id = v));
  text("fingerprint", form.fingerprint, (v) => (tr.fingerprint = v));
  if (shown.has("alpn")) {
    const alpn = form.alpn.split(",").map((a) => a.trim()).filter(Boolean);
    if (alpn.length > 0) tr.alpn = alpn;
  }
  if (shown.has("allowInsecure") && form.allowInsecure) tr.allow_insecure = true;
  return tr;
}
