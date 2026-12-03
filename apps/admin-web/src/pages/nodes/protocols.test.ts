import { describe, expect, it } from "vitest";
import { PROTOCOLS, fieldsOfNode, transportOf, validateNode, visibleFields, withProtocol, type NodeFields, type Protocol } from "./protocols";

const form = (protocol: Protocol, over: Partial<NodeFields> = {}): NodeFields => ({ ...withProtocol({ ...fieldsOfNode(), name: "n1", serverAddress: "edge.example.test" }, protocol), ...over });

describe("which connection settings apply", () => {
  it("covers the six protocols of the contract", () => {
    expect(PROTOCOLS).toEqual(["vless", "vmess", "trojan", "shadowsocks", "socks5", "http"]);
  });

  it("VLESS: transport and security, with what each choice needs", () => {
    expect(visibleFields(form("vless", { security: "none" }))).toEqual(["network", "security"]);
    expect(visibleFields(form("vless", { security: "tls" }))).toEqual(["network", "security", "sni", "fingerprint", "alpn", "allowInsecure", "flow"]);
    expect(visibleFields(form("vless", { security: "reality" }))).toEqual(["network", "security", "sni", "realityPublicKey", "realityShortId", "fingerprint", "flow"]);
    expect(visibleFields(form("vless", { security: "tls", network: "ws" }))).toEqual(["network", "wsPath", "wsHost", "security", "sni", "fingerprint", "alpn", "allowInsecure"]);
    expect(visibleFields(form("vless", { security: "none", network: "grpc" }))).toEqual(["network", "grpcServiceName", "security"]);
  });

  it("VMess: its own encryption, no REALITY and no flow control", () => {
    expect(visibleFields(form("vmess", { security: "none" }))).toEqual(["cipher", "network", "security"]);
    expect(visibleFields(form("vmess"))).toEqual(["cipher", "network", "security", "sni", "fingerprint", "alpn", "allowInsecure"]);
    expect(form("vmess").cipher).toBe("auto");
    expect(withProtocol(form("vless", { security: "reality" }), "vmess").security).toBe("tls");
  });

  it("Trojan: always secured, never without TLS", () => {
    expect(form("trojan").security).toBe("tls");
    expect(withProtocol(form("vless", { security: "none" }), "trojan").security).toBe("tls");
    expect(visibleFields(form("trojan"))).toEqual(["network", "security", "sni", "fingerprint", "alpn", "allowInsecure"]);
    expect(visibleFields(form("trojan", { security: "reality" }))).toContain("realityPublicKey");
  });

  it("Shadowsocks: only an encryption method, which is required", () => {
    expect(visibleFields(form("shadowsocks"))).toEqual(["cipher"]);
    expect(validateNode(form("shadowsocks"))).toEqual({ cipher: "nodes.cipher.required" });
    expect(validateNode(form("shadowsocks", { cipher: "aes-256-gcm" }))).toEqual({});
    // An encryption of another protocol does not carry over.
    expect(withProtocol(form("vmess"), "shadowsocks").cipher).toBe("");
  });

  it("SOCKS5: no connection settings at all", () => {
    expect(visibleFields(form("socks5"))).toEqual([]);
    expect(transportOf(form("socks5", { sni: "x", flow: "y", cipher: "z", allowInsecure: true }))).toEqual({});
  });

  it("HTTP proxy: optionally over TLS, without the settings of a proxy protocol's handshake", () => {
    expect(visibleFields(form("http", { security: "none" }))).toEqual(["security"]);
    expect(visibleFields(form("http", { security: "tls" }))).toEqual(["security", "sni", "allowInsecure"]);
  });
});

describe("checking a node before it is saved", () => {
  it("needs a name, a host or IP without scheme or port, and a real port", () => {
    expect(validateNode(form("socks5"))).toEqual({});
    expect(validateNode(form("socks5", { name: " " }))).toEqual({ name: "nodes.name.required" });
    for (const bad of ["", "https://edge.example.test", "edge.example.test:443", "edge example", "edge/path", "-edge"]) {
      expect(validateNode(form("socks5", { serverAddress: bad })), bad).toEqual({ serverAddress: "nodes.address.invalid" });
    }
    for (const good of ["edge.example.test", "203.0.113.10", "2001:db8::1", "localhost"]) expect(validateNode(form("socks5", { serverAddress: good })), good).toEqual({});
    for (const bad of ["0", "65536", "", "44a", "-1", "4.5"]) expect(validateNode(form("socks5", { serverPort: bad })), bad).toEqual({ serverPort: "nodes.port.invalid" });
    expect(validateNode(form("socks5", { serverPort: "65535" }))).toEqual({});
  });

  it("REALITY needs a public key and a server name, a short ID in hex pairs, and not WebSocket", () => {
    expect(validateNode(form("vless", { security: "reality" }))).toEqual({ realityPublicKey: "nodes.realityPublicKey.required", sni: "nodes.sni.required" });
    const ok = { security: "reality" as const, realityPublicKey: "pk", sni: "www.example.test" };
    expect(validateNode(form("vless", ok))).toEqual({});
    expect(validateNode(form("vless", { ...ok, realityShortId: "abc" }))).toEqual({ realityShortId: "nodes.realityShortId.invalid" });
    expect(validateNode(form("vless", { ...ok, realityShortId: "ab12cd34ef567890" }))).toEqual({});
    expect(validateNode(form("vless", { ...ok, network: "ws" }))).toEqual({ network: "nodes.reality.noWs" });
  });

  it("a WebSocket path starts with a slash, and is not checked when WebSocket is not used", () => {
    expect(validateNode(form("vless", { security: "none", network: "ws", wsPath: "ws" }))).toEqual({ wsPath: "nodes.wsPath.invalid" });
    expect(validateNode(form("vless", { security: "none", network: "ws", wsPath: "/ws" }))).toEqual({});
    expect(validateNode(form("vless", { security: "none", network: "tcp", wsPath: "ws" }))).toEqual({});
  });
});

describe("what is saved", () => {
  it("only the settings that apply, and of those only the ones filled in", () => {
    const filled: Partial<NodeFields> = { sni: " www.example.test ", alpn: "h2, http/1.1", wsPath: "/ws", wsHost: "h", grpcServiceName: "g", flow: "xtls-rprx-vision", realityPublicKey: "pk", realityShortId: "ab", fingerprint: "chrome", cipher: "auto", allowInsecure: true };
    expect(transportOf(form("vless", { ...filled, security: "reality" }))).toEqual({ network: "tcp", security: "reality", sni: "www.example.test", flow: "xtls-rprx-vision", reality_public_key: "pk", reality_short_id: "ab", fingerprint: "chrome" });
    expect(transportOf(form("vmess", { ...filled, network: "ws" }))).toEqual({ network: "ws", security: "tls", cipher: "auto", sni: "www.example.test", ws_path: "/ws", ws_host: "h", fingerprint: "chrome", alpn: ["h2", "http/1.1"], allow_insecure: true });
    expect(transportOf(form("trojan", { ...filled, network: "grpc" }))).toEqual({ network: "grpc", security: "tls", sni: "www.example.test", grpc_service_name: "g", fingerprint: "chrome", alpn: ["h2", "http/1.1"], allow_insecure: true });
    expect(transportOf(form("shadowsocks", { ...filled, cipher: "aes-256-gcm" }))).toEqual({ cipher: "aes-256-gcm" });
    expect(transportOf(form("http", { ...filled, security: "tls" }))).toEqual({ security: "tls", sni: "www.example.test", allow_insecure: true });
    expect(transportOf(form("vless", { security: "none" }))).toEqual({ network: "tcp", security: "none" });
  });

  it("an existing node fills the form with what it has", () => {
    const fields = fieldsOfNode({ id: "i", name: "n", group_name: "g", source: "manual", panel_id: null, panel_name: null, upstream_state: "unknown", protocol: "trojan", server_address: "a.example.test", server_port: 8443, transport: { network: "grpc", security: "tls", alpn: ["h2"], grpc_service_name: "svc" }, status: "enabled", credential_count: 0, ip_count: 0, expires_at: "2027-01-31T23:59:59Z", note: "x", version: 3, created_at: "2026-11-01T08:00:00Z" });
    expect(fields).toMatchObject({ protocol: "trojan", serverPort: "8443", network: "grpc", security: "tls", alpn: "h2", grpcServiceName: "svc", expires: "2027-01-31" });
    expect(transportOf(fields)).toEqual({ network: "grpc", security: "tls", alpn: ["h2"], grpc_service_name: "svc" });
  });
});
