import { vi } from "vitest";

type Handler = (body: unknown, request: { url: URL; headers: Headers }) => { status?: number; body?: unknown } | Promise<{ status?: number; body?: unknown }>;

/**
 * Stands in for the admin API in component tests: routes fetch calls to
 * handlers keyed by "METHOD /path" and records what was asked. It exists in
 * tests only; the application has no mock data of its own.
 */
export function fakeServer(routes: Record<string, Handler>) {
  const calls: Array<{ key: string; body: unknown; headers: Headers }> = [];
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), "http://localhost");
    const method = (init?.method ?? "GET").toUpperCase();
    const key = `${method} ${url.pathname.replace(/^\/admin\/v1/, "")}`;
    const headers = new Headers(init?.headers);
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ key, body, headers });
    const handler = routes[key];
    if (!handler) {
      return new Response(JSON.stringify({ error: { code: "NOT_FOUND", message: key, request_id: "req-test" } }), { status: 404 });
    }
    const result = await handler(body, { url, headers });
    const status = result.status ?? 200;
    return new Response(status === 204 ? null : JSON.stringify(result.body ?? {}), { status });
  });
  vi.stubGlobal("fetch", fetchMock);
  return { calls, keys: () => calls.map((c) => c.key) };
}

export function apiError(code: string, status: number, details?: Record<string, unknown>) {
  return { status, body: { error: { code, message: code, request_id: "req-123", ...(details ? { details } : {}) } } };
}

export function session(permissions: string[] = [], roles: string[] = ["auditor"]) {
  return {
    admin: {
      id: "0193a000-0000-7000-8000-000000000001",
      username: "tester",
      display_name: "Test Admin",
      status: "active",
      roles,
      totp_enabled: true,
      created_at: "2026-12-01T00:00:00Z",
      last_login_at: null,
    },
    permissions,
    csrf_token: "csrf-abc",
    expires_at: "2026-12-02T12:00:00Z",
  };
}
