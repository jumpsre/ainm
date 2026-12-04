// Sample records for component tests, shaped like the contract's schemas.
import type { Schemas } from "../api/client";

let n = 0;
const id = () => `0193a000-0000-7000-8000-${String(++n).padStart(12, "0")}`;

export function user(over: Partial<Schemas["User"]> = {}): Schemas["User"] {
  return {
    id: id(),
    username: "ada",
    email: "ada@example.test",
    display_name: "Ada Lovelace",
    status: "active",
    disabled_reason: null,
    expires_at: "2027-06-30T23:59:59Z",
    expired: false,
    device_limit: 3,
    device_count: 1,
    traffic_quota_bytes: 10 * 1024 ** 3,
    allocation_count: 2,
    note: "",
    version: 4,
    created_at: "2026-11-01T08:00:00Z",
    last_login_at: "2026-12-01T09:30:00Z",
    ...over,
  };
}

export function device(over: Partial<Schemas["Device"]> = {}): Schemas["Device"] {
  return {
    id: id(),
    user_id: id(),
    username: "ada",
    name: "Ada's laptop",
    os: "macOS",
    arch: "arm64",
    client_version: "0.3.0",
    status: "active",
    online: true,
    last_seen_at: "2026-12-02T01:00:00Z",
    created_at: "2026-11-02T08:00:00Z",
    ...over,
  };
}

export function allocation(over: Partial<Schemas["Allocation"]> = {}): Schemas["Allocation"] {
  return {
    id: id(),
    user_id: id(),
    username: "ada",
    ip_id: id(),
    ip_address: "203.0.113.10",
    node_id: id(),
    node_name: "us-west-01",
    credential_id: id(),
    credential_label: "ada-1",
    credential_source: "manual",
    mode: "exclusive",
    status: "active",
    is_default: true,
    starts_at: "2026-11-20T00:00:00Z",
    expires_at: null,
    allocated_by: "tester",
    revoked_at: null,
    revoke_reason: null,
    upstream_disabled_confirmed_by: null,
    upstream_disabled_confirmed_at: null,
    ...over,
  };
}

export function summary(over: Partial<Schemas["DashboardSummary"]> = {}): Schemas["DashboardSummary"] {
  return {
    generated_at: "2026-12-02T02:24:00Z",
    users: { total: 12, active: 10, disabled: 2 },
    devices: { total: 20, online: 7 },
    ips: { total: 16, by_status: { allocated: 9, available: 5, abnormal: 2, disabled: 0 } },
    nodes: { total: 4, enabled: 3, disabled: 1 },
    allocations: { active: 9, revoking: 0, revoking_overdue: 0 },
    panels: { total: 1, failing: 0 },
    expiring: [{ kind: "user", id: id(), label: "bob", expires_at: "2026-12-05T23:59:59Z" }],
    recent_logins: [
      { id: id(), occurred_at: "2026-12-02T02:00:00Z", subject_type: "admin", login_name: "root-admin", result: "success", reason: "", source_ip: "198.51.100.7" },
      { id: id(), occurred_at: "2026-12-02T01:50:00Z", subject_type: "user", login_name: "carol", result: "failure", reason: "device limit", source_ip: "198.51.100.8" },
    ],
    ...over,
  };
}

export function ip(over: Partial<Schemas["Ip"]> = {}): Schemas["Ip"] {
  return {
    id: id(),
    address: "203.0.113.10",
    ip_version: 4,
    label: "US West 01",
    country: "US",
    region: "California",
    city: "Los Angeles",
    asn: 64500,
    isp: "Example Net",
    ip_type: "residential",
    node_id: null,
    node_name: null,
    status: "available",
    allocation_mode: "exclusive",
    allocated_to: null,
    expires_at: "2027-06-30T23:59:59Z",
    note: "",
    version: 2,
    created_at: "2026-11-01T08:00:00Z",
    ...over,
  };
}

export function node(over: Partial<Schemas["Node"]> = {}): Schemas["Node"] {
  return {
    id: id(),
    name: "us-west-01",
    group_name: "US",
    source: "manual",
    panel_id: null,
    panel_name: null,
    upstream_state: "unknown",
    protocol: "vless",
    server_address: "edge.example.test",
    server_port: 443,
    transport: { network: "tcp", security: "reality", sni: "www.example.test", reality_public_key: "pubkey123", reality_short_id: "ab12" },
    status: "enabled",
    credential_count: 2,
    ip_count: 3,
    expires_at: null,
    note: "",
    version: 7,
    created_at: "2026-11-01T08:00:00Z",
    ...over,
  };
}

export function credential(over: Partial<Schemas["Credential"]> = {}): Schemas["Credential"] {
  return {
    id: id(),
    node_id: id(),
    node_name: "us-west-01",
    label: "ada-1",
    source: "manual",
    secret_masked: "••••••••",
    username: null,
    upstream_state: "unknown",
    upstream_checked_at: null,
    upstream_expires_at: null,
    allocated_to: null,
    note: "",
    version: 1,
    created_at: "2026-11-01T08:00:00Z",
    ...over,
  };
}

export function panel(over: Partial<Schemas["Panel"]> = {}): Schemas["Panel"] {
  return {
    id: id(),
    name: "tokyo-panel",
    base_url: "https://panel.example.test:2053/secret-path",
    server_address: "jp.example.test",
    enabled: true,
    xui_version: "3.12.0",
    last_sync_at: "2026-12-03T02:00:00Z",
    last_sync_ok: true,
    last_sync_error: null,
    last_sync_skipped: [],
    token_full_access: false,
    node_count: 2,
    credential_count: 5,
    note: "",
    version: 1,
    created_at: "2026-12-01T08:00:00Z",
    ...over,
  };
}
