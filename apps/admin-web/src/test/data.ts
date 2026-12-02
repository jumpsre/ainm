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
    allocations: { active: 9, revoking: 0 },
    expiring: [{ kind: "user", id: id(), label: "bob", expires_at: "2026-12-05T23:59:59Z" }],
    recent_logins: [
      { id: id(), occurred_at: "2026-12-02T02:00:00Z", subject_type: "admin", login_name: "root-admin", result: "success", reason: "", source_ip: "198.51.100.7" },
      { id: id(), occurred_at: "2026-12-02T01:50:00Z", subject_type: "user", login_name: "carol", result: "failure", reason: "device limit", source_ip: "198.51.100.8" },
    ],
    ...over,
  };
}
