import { renderHook, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError, type Schemas } from "../api/client";
import { useToastStore } from "../components/ui";
import { catalogs, useLangStore } from "../i18n";
import { useIdempotent } from "../lib/useIdempotencyKey";
import { credential } from "../test/data";
import { renderPage } from "../test/render";
import { apiError, fakeServer, session } from "../test/server";
import { AccountPage } from "./account/AccountPage";
import { AdminsPage } from "./admins/AdminsPage";
import { AuditPage } from "./audit/AuditPage";
import { diffRows, valueText } from "./audit/diff";
import { LoginLogsPage } from "./audit/LoginLogsPage";
import { CredentialsPage } from "./credentials/CredentialsPage";
import { SettingsPage } from "./settings/SettingsPage";
import { expectUnusable, rowAction } from "../test/actions";

const superAdmin = session(["audit:read", "audit:export", "admin:manage", "system:read", "system:write", "credential:read", "credential:write", "node:read"], ["super_admin"]);
const opsAdmin = session(["audit:read", "system:read"], ["ops_admin"]);
const page = <T,>(items: T[]) => ({ body: { items, next_cursor: null } });
const FORBIDDEN = "You don't have access to this page";
let n = 0;
const id = () => `0193b000-0000-7000-8000-${String(++n).padStart(12, "0")}`;

function entry(over: Partial<Schemas["AuditEntry"]> = {}): Schemas["AuditEntry"] {
  return { id: id(), occurred_at: "2026-12-02T02:00:00Z", actor_type: "admin", actor_id: id(), actor_name: "root-admin", action: "user.update", resource_type: "user", resource_id: id(), result: "success", before: null, after: null, source_ip: "198.51.100.7", request_id: "req-9", ...over };
}
function adminOf(over: Partial<Schemas["Admin"]> = {}): Schemas["Admin"] {
  return { id: id(), username: "nina", display_name: "Nina", status: "active", roles: ["network_admin"], totp_enabled: true, created_at: "2026-11-01T00:00:00Z", last_login_at: "2026-12-01T00:00:00Z", ...over };
}

beforeEach(() => {
  useLangStore.setState({ choice: "en" });
  useToastStore.setState({ toasts: [] });
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

/** Loading, a failure with a retry that works, the empty state, and no access. */
async function expectStates(element: React.ReactNode, route: string, emptyTitle: string, others: Record<string, () => { body: unknown }> = {}) {
  let failing = true;
  fakeServer({ ...others, [`GET ${route}`]: () => (failing ? apiError("SERVICE_UNAVAILABLE", 503) : page([])) });
  let view = renderPage(element, { session: superAdmin });
  expect(screen.getAllByRole("status", { name: "Loading…" }).length).toBeGreaterThan(0);
  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent("The service is temporarily unavailable.");
  expect(alert).toHaveTextContent("Request ID: req-123");
  failing = false;
  await userEvent.click(within(alert).getByRole("button", { name: "Try again" }));
  expect(await screen.findByRole("heading", { name: emptyTitle })).toBeInTheDocument();
  view.unmount();
  fakeServer({ ...others, [`GET ${route}`]: () => apiError("PERMISSION_DENIED", 403) });
  view = renderPage(element, { session: superAdmin });
  expect(await screen.findByRole("heading", { name: FORBIDDEN })).toBeInTheDocument();
  view.unmount();
}

describe("before and after of an audit record", () => {
  it("lines the fields up and marks the ones that changed, were added or were removed", () => {
    expect(diffRows({ name: "a", limit: 3, note: "x" }, { name: "b", limit: 3, tags: ["t"] })).toEqual([
      { field: "limit", before: "3", after: "3", changed: false },
      { field: "name", before: "a", after: "b", changed: true },
      { field: "note", before: "x", after: "", changed: true },
      { field: "tags", before: "", after: '["t"]', changed: true },
    ]);
    expect(diffRows(null, { a: 1 })).toEqual([{ field: "a", before: "", after: "1", changed: true }]);
    expect(diffRows(null, null)).toEqual([]);
    // A field that was empty and is now absent did change.
    expect(diffRows({ a: "" }, {})).toEqual([{ field: "a", before: "", after: "", changed: true }]);
  });

  it("turns every value into text", () => {
    expect(valueText("plain")).toBe("plain");
    expect(valueText(null)).toBe("null");
    expect(valueText(false)).toBe("false");
    expect(valueText({ a: [1] })).toBe('{"a":[1]}');
    expect(valueText(undefined)).toBe("");
  });
});

/** Every row's menu button has a name of its own (docs/plan/M3g-plan.md 2.3). */
function expectDistinctMenus(table: HTMLElement) {
  const names = within(table).getAllByRole("button").filter((b) => b.getAttribute("aria-haspopup") === "menu").map((b) => b.getAttribute("aria-label"));
  expect(names.length).toBeGreaterThan(1);
  expect(new Set(names).size, names.join(" / ")).toBe(names.length);
}

describe("audit log", () => {
  it("names each row's actions apart, also among rows of the same action", async () => {
    fakeServer({ "GET /audit-logs": () => page([entry({ action: "user.login", occurred_at: "2026-12-02T01:00:00Z" }), entry({ action: "user.login", occurred_at: "2026-12-02T02:00:00Z" })]) });
    renderPage(<AuditPage />, { session: opsAdmin });
    expectDistinctMenus(await screen.findByRole("table", { name: "Audit log" }));
  });

  it("has the loading, error, empty and no-access states", async () => {
    await expectStates(<AuditPage />, "/audit-logs", "Nothing has been recorded yet");
  });

  it("lists records and sends the filters, leaving out an ID that is not one", async () => {
    // The four text boxes became drop-downs, a search box and a click on a name (docs/plan/M3i-plan.md 3.3, 5.2).
    const asked: Record<string, string>[] = [];
    const nina = adminOf({ username: "nina" });
    fakeServer({
      "GET /audit-logs": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), page([entry(), entry({ actor_type: "system", actor_name: "", action: "allocation.expire", result: "failure" })])),
      "GET /admins": () => ({ body: { items: [nina] } }),
    });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: superAdmin });
    const table = await screen.findByRole("table", { name: "Audit log" });
    expect(within(table).getByText("root-admin")).toBeInTheDocument();
    expect(within(table).getByText("System")).toBeInTheDocument();
    expect(within(table).getByText("Failed")).toBeInTheDocument();

    const resource = "0193a000-0000-7000-8000-000000000042";
    await ue.selectOptions(screen.getByLabelText("Action"), "user.disable");
    await ue.selectOptions(screen.getByLabelText("Kind of object"), "user");
    await ue.type(screen.getByLabelText("Object or request ID"), "not-an-id");
    // Said once typing pauses (docs/plan/M3n-plan.md 2.1).
    expect(await screen.findByText("An ID looks like 0193a000-0000-7000-8000-000000000001.")).toBeInTheDocument();
    // An ID that is not one is left out of the request.
    await new Promise((r) => setTimeout(r, 400));
    expect(asked.some((q) => "object_or_request_id" in q)).toBe(false);
    await ue.clear(screen.getByLabelText("Object or request ID"));
    await ue.type(screen.getByLabelText("Object or request ID"), resource);
    await screen.findByRole("option", { name: "nina" });
    await ue.selectOptions(screen.getByLabelText("Who"), nina.id);
    await ue.selectOptions(screen.getByLabelText("Result"), "failure");
    // A custom range is set in its panel and applies from there (docs/plan/M3n-plan.md 2.4).
    await ue.selectOptions(screen.getByLabelText("Time"), "custom");
    const range = screen.getByRole("dialog", { name: "Custom time range" });
    await ue.type(within(range).getByLabelText("From"), "2026-12-01T00:00");
    await ue.type(within(range).getByLabelText("Until"), "2026-12-02T00:00");
    await ue.click(within(range).getByRole("button", { name: "Apply" }));
    await waitFor(() =>
      expect(asked[asked.length - 1]).toEqual({ action: "user.disable", resource_type: "user", object_or_request_id: resource, actor_id: nina.id, result: "failure", from: new Date("2026-12-01T00:00").toISOString(), to: new Date("2026-12-02T00:00").toISOString(), page_size: "20" }),
    );
  });

  it("shows before and after side by side, and shows what they hold as text, whatever it is", async () => {
    const attack = '<script>window.__pwned = true</script><img src=x onerror="window.__pwned = true">';
    const changed = entry({ before: { display_name: "Ada", device_limit: 3, note: "old" }, after: { display_name: attack, device_limit: 3, note: "=HYPERLINK(\"http://evil.test\")" } });
    fakeServer({ "GET /audit-logs": () => page([changed, entry({ action: "user.login" })]) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: superAdmin });
    await screen.findByRole("table", { name: "Audit log" });
    await ue.click(await rowAction(ue, "Details of Edit a user"));
    const drawer = screen.getByRole("dialog", { name: "Details" });
    expect(drawer).toHaveTextContent("req-9");
    const diff = within(drawer).getByRole("table", { name: "Before and after" });
    const row = (field: string) => within(diff).getByText(field).closest("tr")!;
    expect(row("device_limit")).toHaveTextContent("device_limit33");
    expect(within(row("device_limit")).queryByText("Changed")).not.toBeInTheDocument();
    expect(within(row("display_name")).getByText("Changed")).toBeInTheDocument();
    expect(within(row("display_name")).getByText("Ada")).toBeInTheDocument();
    expect(within(row("note")).getByText("old")).toBeInTheDocument();

    // The markup an attacker put in a name is on screen as the characters it is made of...
    expect(within(row("display_name")).getByText(attack)).toBeInTheDocument();
    // ...and made nothing: no element, no script run, no link.
    expect(document.querySelector("script")).toBeNull();
    expect(document.querySelector("img")).toBeNull();
    expect(diff.querySelector("a")).toBeNull();
    expect((window as unknown as { __pwned?: boolean }).__pwned).toBeUndefined();

    await ue.click(within(drawer).getByRole("button", { name: "Close" }));
    await ue.click(await rowAction(ue, "Details of user.login"));
    expect(within(screen.getByRole("dialog", { name: "Details" })).getByText("This record has no before or after state.")).toBeInTheDocument();
  });

  it("exports what the time range and the action select, as a file", async () => {
    const asked: Array<{ query: Record<string, string>; accept: string | null }> = [];
    const csv = "occurred_at,actor,action\n2026-12-02T02:00:00Z,root-admin,user.disable\n";
    // The stand-in server answers in JSON; the client hands a text body through as it is.
    fakeServer({
      "GET /audit-logs": () => page([entry()]),
      "GET /audit-logs/export": (_b, { url, headers }) => (asked.push({ query: Object.fromEntries(url.searchParams), accept: headers.get("Accept") }), { body: csv }),
    });
    const blobs: Blob[] = [];
    vi.stubGlobal("URL", Object.assign(URL, { createObjectURL: (b: Blob) => (blobs.push(b), "blob:audit"), revokeObjectURL: () => undefined }));
    const clicked: Array<{ download: string; href: string }> = [];
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      clicked.push({ download: this.download, href: this.href });
    });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: superAdmin });
    await screen.findByRole("table", { name: "Audit log" });
    await ue.selectOptions(screen.getByLabelText("Time"), "custom");
    const range = screen.getByRole("dialog", { name: "Custom time range" });
    await ue.type(within(range).getByLabelText("From"), "2026-12-01T00:00");
    await ue.click(within(range).getByRole("button", { name: "Apply" }));
    await ue.selectOptions(screen.getByLabelText("Kind of object"), "user");
    await ue.selectOptions(screen.getByLabelText("Action"), "user.disable");
    // Clicked at once: the export uses what the fields hold now, not what the list has settled on.
    // It first says what it takes (docs/plan/M3n-plan.md 2.6).
    await ue.click(screen.getByRole("button", { name: "Export CSV" }));
    const confirm = screen.getByRole("dialog", { name: "Export the audit log" });
    expect(within(confirm).getByText(/The export contains the records in the chosen time range with the chosen action/)).toBeInTheDocument();
    expect(within(confirm).getByText("Time: From 12-01 00:00. Action: Disable a user.")).toBeInTheDocument();
    // A filter the export does not have is said not to apply to the file.
    expect(within(confirm).getByText("Not applied to the export: Kind of object: User.")).toBeInTheDocument();
    await ue.click(within(confirm).getByRole("button", { name: "Export CSV" }));

    await waitFor(() => expect(clicked).toHaveLength(1));
    expect(asked).toEqual([{ query: { from: new Date("2026-12-01T00:00").toISOString(), action: "user.disable" }, accept: "text/csv" }]);
    expect(clicked[0]!.download).toMatch(/^audit-\d{4}-\d{2}-\d{2}\.csv$/);
    expect(blobs[0]!.type).toBe("text/csv");
    expect(await blobs[0]!.text()).toBe(csv);
  });

  it("says why when the export fails, and does not offer it to a role without the permission", async () => {
    fakeServer({ "GET /audit-logs": () => page([entry()]), "GET /audit-logs/export": () => apiError("PERMISSION_DENIED", 403) });
    const ue = userEvent.setup();
    const view = renderPage(<AuditPage />, { session: superAdmin });
    await screen.findByRole("table", { name: "Audit log" });
    await ue.click(screen.getByRole("button", { name: "Export CSV" }));
    await ue.click(within(screen.getByRole("dialog", { name: "Export the audit log" })).getByRole("button", { name: "Export CSV" }));
    expect(await screen.findByText("You don't have permission to do that.")).toBeInTheDocument();
    view.unmount();
    renderPage(<AuditPage />, { session: opsAdmin });
    await screen.findByRole("table", { name: "Audit log" });
    expect(screen.getByRole("button", { name: "Export CSV" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Export CSV" })).toHaveAccessibleDescription("Your role cannot export the audit log.");
  });
});

describe("a text answer from the server", () => {
  it("comes back as the text it is: a CSV export is not parsed as JSON", async () => {
    const csv = 'occurred_at,actor\n2026-12-02T02:00:00Z,"O\'Brien, ""root"""\n';
    const asked: Array<{ url: string; accept: string | null }> = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        asked.push({ url: String(input), accept: new Headers(init?.headers).get("Accept") });
        return new Response(csv, { status: 200, headers: { "Content-Type": "text/csv; charset=utf-8" } });
      }),
    );
    const { api } = await import("../api/client");
    const body = await api.get<string>("/audit-logs/export", { query: { action: "user.disable" }, headers: { Accept: "text/csv" } });
    expect(body).toBe(csv);
    expect(asked).toEqual([{ url: "/admin/v1/audit-logs/export?action=user.disable", accept: "text/csv" }]);
  });
});

describe("sign-in log", () => {
  it("has the loading, error, empty and no-access states", async () => {
    await expectStates(<LoginLogsPage />, "/login-logs", "Nobody has tried to sign in yet");
  });

  it("lists attempts and filters by kind of account and result", async () => {
    const asked: Record<string, string>[] = [];
    const logs: Schemas["LoginLog"][] = [
      { id: id(), occurred_at: "2026-12-02T02:00:00Z", subject_type: "admin", login_name: "root-admin", result: "success", reason: "", source_ip: "198.51.100.7" },
      { id: id(), occurred_at: "2026-12-02T01:00:00Z", subject_type: "user", login_name: "carol", result: "failure", reason: "device limit", source_ip: "198.51.100.8" },
    ];
    fakeServer({ "GET /login-logs": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), page(logs)) });
    const ue = userEvent.setup();
    renderPage(<LoginLogsPage />, { session: opsAdmin });
    const table = await screen.findByRole("table", { name: "Sign-in log" });
    expect(within(table).getByText("carol").closest("tr")).toHaveTextContent("UsercarolFaileddevice limit198.51.100.8");
    await ue.selectOptions(screen.getByLabelText("Kind of account"), "user");
    await ue.selectOptions(screen.getByLabelText("Result"), "failure");
    await waitFor(() => expect(asked[asked.length - 1]).toEqual({ subject_type: "user", result: "failure", page_size: "20" }));
  });

  it("says why a sign-in failed in words, in both languages, and shows a reason it does not know as it is", async () => {
    const reasons = ["INVALID_CREDENTIALS", "ACCOUNT_DISABLED", "TOTP_INVALID", "SERVICE_EXPIRED", "DEVICE_LIMIT_REACHED", "DEVICE_DISABLED", "SOMETHING_NEW"];
    const logs: Schemas["LoginLog"][] = reasons.map((reason, n) => ({ id: id(), occurred_at: "2026-12-02T01:00:00Z", subject_type: "user", login_name: `who-${n}`, result: "failure", reason, source_ip: "198.51.100.8" }));
    fakeServer({ "GET /login-logs": () => page(logs) });
    renderPage(<LoginLogsPage />, { session: opsAdmin });
    const table = await screen.findByRole("table", { name: "Sign-in log" });
    const reasonOf = (reason: string) => within(table).getByText(`who-${reasons.indexOf(reason)}`).closest("tr")!;
    expect(reasonOf("INVALID_CREDENTIALS")).toHaveTextContent("Wrong username or password");
    expect(reasonOf("DEVICE_LIMIT_REACHED")).toHaveTextContent("Device limit reached");
    expect(reasonOf("SOMETHING_NEW")).toHaveTextContent("SOMETHING_NEW");
    for (const reason of reasons.slice(0, -1)) {
      expect(reasonOf(reason)).not.toHaveTextContent(reason);
      for (const catalog of Object.values(catalogs)) expect((catalog as Record<string, string>)[`loginLogs.reason.${reason}`], reason).toBeTruthy();
    }
  });
});

describe("admins and roles", () => {
  const root = adminOf({ id: superAdmin.admin.id, username: "tester", display_name: "", roles: ["super_admin"] });
  const nina = adminOf({ username: "nina" });
  const off = adminOf({ username: "omar", status: "disabled", totp_enabled: false, roles: ["auditor"] });
  const roleList = [
    { name: "super_admin", permissions: ["admin:manage", "user:write"] },
    { name: "auditor", permissions: ["audit:read"] },
  ];
  const lists = { "GET /admins": () => ({ body: { items: [root, nina, off] } }), "GET /roles": () => ({ body: { items: roleList } }) };
  /** A server that wants a fresh confirmation of identity before it does what `key` asks. */
  const guarded = (key: string, answer: () => { status?: number; body?: unknown }) => {
    let fresh = false;
    return {
      [key]: () => (fresh ? answer() : apiError("REAUTH_REQUIRED", 403)),
      "POST /auth/reauth": (body: unknown) => ((body as { totp_code?: string }).totp_code === "123456" ? ((fresh = true), { status: 204 }) : apiError("TOTP_INVALID", 401)),
    };
  };
  const reauth = async (ue: ReturnType<typeof userEvent.setup>, code = "123456") => {
    const dialog = await screen.findByRole("dialog", { name: "Confirm it's you" });
    await ue.clear(within(dialog).getByLabelText("6-digit code"));
    await ue.type(within(dialog).getByLabelText("6-digit code"), code);
    await ue.click(within(dialog).getByRole("button", { name: "Verify" }));
    return dialog;
  };

  it("has the loading, error, empty and no-access states", async () => {
    await expectStates(<AdminsPage />, "/admins", "Nothing here yet", { "GET /roles": () => ({ body: { items: roleList } }) });
  });

  it("lists admins with roles and state, marks the signed-in one, and shows what each role may do", async () => {
    fakeServer(lists);
    renderPage(<AdminsPage />, { session: superAdmin });
    const table = await screen.findByRole("table", { name: "Admins and roles" });
    const row = (name: string) => within(table).getByText(name).closest("tr")!;
    expect(within(row("tester")).getByText("You")).toBeInTheDocument();
    expect(within(row("tester")).getByText("Super admin")).toBeInTheDocument();
    expect(row("nina")).toHaveTextContent("Network admin");
    expect(row("omar")).toHaveTextContent("Disabled");
    // Switched off by an admin is neutral, not an error (10-ui-ux 2.4.1).
    expect(within(row("omar")).getByText("Disabled")).toHaveClass("bg-(--color-surface-2)");
    expect(within(row("nina")).getByText("Active")).toHaveClass("bg-(--tint-success)");
    expect(row("omar")).toHaveTextContent("Not set up yet");
    // The first action in the row, the rest under More: enabling omar is one of them.
    expect(within(row("omar")).getByRole("button", { name: "Change roles of omar" })).toBeInTheDocument();
    await userEvent.click(within(row("omar")).getByRole("button", { name: "More actions: omar" }));
    expect(screen.getByRole("menuitem", { name: "Enable omar" })).toBeInTheDocument();
    await userEvent.keyboard("{Escape}");
    // What each role may do, as a grid: a tick where the role has the permission (docs/plan/M3i-plan.md 3.4).
    const matrix = await screen.findByRole("table", { name: "What each role may do" });
    expect(within(matrix).getAllByRole("columnheader").map((h) => h.textContent)).toEqual(["Permission", "Super admin", "Read-only auditor"]);
    const permission = (name: string) => within(matrix).getByRole("rowheader", { name: new RegExp(`^${name}`) }).closest("tr")!;
    expect(within(permission("Manage admins")).getAllByRole("cell").map((c) => c.textContent)).toEqual(["Yes", "—No"]);
    expect(within(permission("See the audit log")).getAllByRole("cell").map((c) => c.textContent)).toEqual(["—No", "Yes"]);
    expect(screen.getByText("Every change on this page asks you to confirm it's you, unless you did so in the last five minutes.")).toBeInTheDocument();
  });

  it("creates an admin: asks to confirm identity when the server wants it, then creates by itself and shows the password once", async () => {
    const created = adminOf({ username: "pia", roles: ["user_admin", "auditor"] });
    const server = fakeServer({ ...lists, ...guarded("POST /admins", () => ({ status: 201, body: { admin: created, initial_password: "Init-Admin-7781" } })) });
    const ue = userEvent.setup();
    renderPage(<AdminsPage />, { session: superAdmin });
    await screen.findByRole("table", { name: "Admins and roles" });
    await ue.click(screen.getByRole("button", { name: "Add admin" }));
    const form = screen.getByRole("dialog", { name: "Add admin" });
    const save = within(form).getByRole("button", { name: "Save" });
    await ue.type(within(form).getByLabelText("Username"), "pia");
    expect(save).toBeDisabled();
    expect(within(form).getByText("Choose at least one role.")).toBeInTheDocument();
    await ue.click(within(form).getByRole("switch", { name: "Read-only auditor" }));
    await ue.click(within(form).getByRole("switch", { name: "User admin" }));
    await ue.click(save);

    // A wrong code does not get through; the right one does, and nothing has to be clicked again.
    const dialog = await reauth(ue, "000000");
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("That code is wrong or was already used.");
    expect(screen.queryByTestId("one-time-secret")).not.toBeInTheDocument();
    await reauth(ue);
    expect(await screen.findByTestId("one-time-secret")).toHaveTextContent("Init-Admin-7781");
    expect(screen.getByText("Give this password to pia. They must change it and set up two-factor sign-in when they first sign in.")).toBeInTheDocument();
    const posts = server.calls.filter((c) => c.key === "POST /admins");
    expect(posts).toHaveLength(2);
    // Roles are sent in the order of the contract, whatever order they were switched on in.
    expect(posts[1]!.body).toEqual({ username: "pia", display_name: "", roles: ["user_admin", "auditor"] });
    await ue.click(screen.getByRole("button", { name: "I have saved it" }));
    expect(screen.queryByText("Init-Admin-7781")).not.toBeInTheDocument();
  });

  it("changes roles after the confirmation of identity, without a second click", async () => {
    const server = fakeServer({ ...lists, ...guarded(`PUT /admins/${nina.id}/roles`, () => ({ body: nina })) });
    const ue = userEvent.setup();
    renderPage(<AdminsPage />, { session: superAdmin });
    await screen.findByRole("table", { name: "Admins and roles" });
    await ue.click(await rowAction(ue, "Change roles of nina"));
    const form = screen.getByRole("dialog", { name: "Roles of nina" });
    expect(within(form).getByRole("switch", { name: "Network admin" })).toBeChecked();
    await ue.click(within(form).getByRole("switch", { name: "Operations admin" }));
    await ue.click(within(form).getByRole("button", { name: "Save" }));
    await reauth(ue);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const puts = server.calls.filter((c) => c.key === `PUT /admins/${nina.id}/roles`);
    expect(puts.map((c) => c.body)).toEqual([{ roles: ["network_admin", "ops_admin"] }, { roles: ["network_admin", "ops_admin"] }]);
  });

  it("does not offer to disable, reset or demote the signed-in admin, and says why", async () => {
    fakeServer(lists);
    const ue = userEvent.setup();
    renderPage(<AdminsPage />, { session: superAdmin });
    await screen.findByRole("table", { name: "Admins and roles" });
    const SELF = "This cannot be done to your own account. Ask another super admin when it is needed.";
    for (const name of ["Disable tester", "Reset password and two-factor sign-in of tester"]) expectUnusable(await rowAction(ue, name), SELF, name);
    await ue.keyboard("{Escape}");
    await ue.click(await rowAction(ue, "Change roles of tester"));
    const form = screen.getByRole("dialog", { name: "Roles of tester" });
    expect(within(form).getByRole("switch", { name: "Super admin" })).toBeDisabled();
    expect(within(form).getByRole("switch", { name: "Super admin" })).toBeChecked();
    expect(form).toHaveTextContent("You cannot take the super admin role away from yourself.");
    // The server says so too, in the reader's language.
    expect(catalogs.en["error.SELF_PROTECTED"]).toBe("This cannot be done to your own account. Ask another super admin.");
    expect(catalogs.zh["error.SELF_PROTECTED"]).toBe("不能对自己的账号执行此操作，请让另一位超级管理员操作。");
  });

  it("shows the server's refusal of a change to one's own account in words", async () => {
    // Should the console offer it anyway (a stale page), the server's 409 SELF_PROTECTED is shown as such.
    fakeServer({ ...lists, [`POST /admins/${nina.id}/disable`]: () => apiError("SELF_PROTECTED", 409) });
    const ue = userEvent.setup();
    renderPage(<AdminsPage />, { session: superAdmin });
    await screen.findByRole("table", { name: "Admins and roles" });
    await ue.click(await rowAction(ue, "Disable nina"));
    await ue.click(within(screen.getByRole("dialog", { name: "Disable nina?" })).getByRole("button", { name: "Disable" }));
    expect(await screen.findByText("This cannot be done to your own account. Ask another super admin.")).toBeInTheDocument();
  });

  it("says in the reader's language why the last super admin cannot lose the role or be disabled", async () => {
    // Done to another super admin: the signed-in one cannot do it to itself (docs/plan/M3i-plan.md 5.2).
    const sam = adminOf({ username: "sam", roles: ["super_admin"] });
    fakeServer({ ...lists, "GET /admins": () => ({ body: { items: [root, sam, nina, off] } }), [`PUT /admins/${sam.id}/roles`]: () => apiError("LAST_SUPER_ADMIN", 409), [`POST /admins/${sam.id}/disable`]: () => apiError("LAST_SUPER_ADMIN", 409) });
    const ue = userEvent.setup();
    renderPage(<AdminsPage />, { session: superAdmin });
    await screen.findByRole("table", { name: "Admins and roles" });
    await ue.click(await rowAction(ue, "Change roles of sam"));
    const form = screen.getByRole("dialog", { name: "Roles of sam" });
    await ue.click(within(form).getByRole("switch", { name: "Super admin" }));
    await ue.click(within(form).getByRole("switch", { name: "Read-only auditor" }));
    await ue.click(within(form).getByRole("button", { name: "Save" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent("At least one enabled super admin must remain.");
    await ue.click(within(form).getByRole("button", { name: "Cancel" }));

    await ue.click(await rowAction(ue, "Disable sam"));
    await ue.click(within(screen.getByRole("dialog", { name: "Disable sam?" })).getByRole("button", { name: "Disable" }));
    expect(await screen.findByText("At least one enabled super admin must remain.")).toBeInTheDocument();

    // The same, for a reader of Chinese.
    const zh = catalogs.zh["error.LAST_SUPER_ADMIN"];
    expect(zh).toBe("必须至少保留一个启用的超级管理员。");
    useToastStore.setState({ toasts: [] });
    useLangStore.setState({ choice: "zh" });
    await ue.click(await screen.findByRole("button", { name: catalogs.zh["common.more.of"].replace("{subject}", "sam") }));
    await ue.click(screen.getByRole("menuitem", { name: catalogs.zh["admins.disable.of"].replace("{username}", "sam") }));
    await ue.click(within(screen.getByRole("dialog")).getByRole("button", { name: catalogs.zh["devices.disable"] }));
    expect(await screen.findByText(zh)).toBeInTheDocument();
  });

  it("every business error of the contract has its own message in both languages", () => {
    for (const code of ["LAST_SUPER_ADMIN", "SELF_PROTECTED", "RESOURCE_IN_USE", "INVALID_STATE_TRANSITION", "IP_ALREADY_ALLOCATED", "IP_NOT_AVAILABLE", "CREDENTIAL_NOT_AVAILABLE", "VERSION_CONFLICT", "ALREADY_EXISTS", "REAUTH_REQUIRED"] as const) {
      const en = catalogs.en[`error.${code}`];
      const zh = catalogs.zh[`error.${code}`];
      expect(en, code).not.toBe(catalogs.en["error.INTERNAL"]);
      expect(zh, code).not.toBe(en);
      expect(zh, code).toMatch(/[一-鿿]/);
    }
  });

  it("disables and enables after a confirmation, and resets credentials showing the new password once", async () => {
    const server = fakeServer({
      ...lists,
      [`POST /admins/${nina.id}/disable`]: () => ({ body: { ...nina, status: "disabled" } }),
      [`POST /admins/${off.id}/enable`]: () => ({ body: { ...off, status: "active" } }),
      ...guarded(`POST /admins/${nina.id}/reset-credentials`, () => ({ body: { initial_password: "Reset-Admin-1190" } })),
    });
    const ue = userEvent.setup();
    renderPage(<AdminsPage />, { session: superAdmin });
    await screen.findByRole("table", { name: "Admins and roles" });

    await ue.click(await rowAction(ue, "Disable nina"));
    expect(server.keys()).not.toContain(`POST /admins/${nina.id}/disable`);
    await ue.click(within(screen.getByRole("dialog", { name: "Disable nina?" })).getByRole("button", { name: "Disable" }));
    expect(await screen.findByText("nina is disabled.")).toBeInTheDocument();
    await ue.click(await rowAction(ue, "Enable omar"));
    await ue.click(within(screen.getByRole("dialog", { name: "Enable omar?" })).getByRole("button", { name: "Enable" }));
    expect(await screen.findByText("omar is enabled.")).toBeInTheDocument();

    await ue.click(await rowAction(ue, "Reset password and two-factor sign-in of nina"));
    const confirm = screen.getByRole("dialog", { name: "Reset the password and two-factor sign-in of nina?" });
    expect(confirm).toHaveTextContent("the authenticator is removed and the admin is signed out everywhere");
    await ue.click(within(confirm).getByRole("button", { name: "Reset password and two-factor sign-in" }));
    await reauth(ue);
    expect(await screen.findByTestId("one-time-secret")).toHaveTextContent("Reset-Admin-1190");
    expect(server.keys().filter((k) => k === `POST /admins/${nina.id}/reset-credentials`)).toHaveLength(2);
  });

  it("leaves the form as it was, without an error, when the admin backs out of confirming identity", async () => {
    const server = fakeServer({ ...lists, "POST /admins": () => apiError("REAUTH_REQUIRED", 403), [`PUT /admins/${nina.id}/roles`]: () => apiError("REAUTH_REQUIRED", 403) });
    const ue = userEvent.setup();
    renderPage(<AdminsPage />, { session: superAdmin });
    await screen.findByRole("table", { name: "Admins and roles" });
    const backOut = async () => {
      const dialog = await screen.findByRole("dialog", { name: "Confirm it's you" });
      await ue.click(within(dialog).getByRole("button", { name: "Cancel" }));
      await waitFor(() => expect(screen.queryByRole("dialog", { name: "Confirm it's you" })).not.toBeInTheDocument());
    };

    await ue.click(screen.getByRole("button", { name: "Add admin" }));
    let form = screen.getByRole("dialog", { name: "Add admin" });
    await ue.type(within(form).getByLabelText("Username"), "pia");
    await ue.click(within(form).getByRole("switch", { name: "Read-only auditor" }));
    await ue.click(within(form).getByRole("button", { name: "Save" }));
    await backOut();
    // The form is still there with what was typed, says nothing went wrong, and can be saved again.
    expect(within(form).getByLabelText("Username")).toHaveValue("pia");
    expect(within(form).queryByRole("alert")).not.toBeInTheDocument();
    await waitFor(() => expect(within(form).getByRole("button", { name: "Save" })).toBeEnabled());
    await ue.click(within(form).getByRole("button", { name: "Cancel" }));

    await ue.click(await rowAction(ue, "Change roles of nina"));
    form = screen.getByRole("dialog", { name: "Roles of nina" });
    await ue.click(within(form).getByRole("switch", { name: "Operations admin" }));
    await ue.click(within(form).getByRole("button", { name: "Save" }));
    await backOut();
    expect(within(form).queryByRole("alert")).not.toBeInTheDocument();
    expect(within(form).getByRole("switch", { name: "Operations admin" })).toBeChecked();

    // Each change was asked for once, refused for want of the confirmation, and not sent again.
    expect(server.keys().filter((k) => k === "POST /admins")).toHaveLength(1);
    expect(server.keys().filter((k) => k === `PUT /admins/${nina.id}/roles`)).toHaveLength(1);
    expect(server.keys()).not.toContain("POST /auth/reauth");
    expect(useToastStore.getState().toasts).toEqual([]);
  });

  it("does nothing and reports no error when the admin backs out of confirming identity", async () => {
    const server = fakeServer({ ...lists, ...guarded(`POST /admins/${nina.id}/disable`, () => ({ body: nina })) });
    const ue = userEvent.setup();
    renderPage(<AdminsPage />, { session: superAdmin });
    await screen.findByRole("table", { name: "Admins and roles" });
    await ue.click(await rowAction(ue, "Disable nina"));
    await ue.click(within(screen.getByRole("dialog", { name: "Disable nina?" })).getByRole("button", { name: "Disable" }));
    const dialog = await screen.findByRole("dialog", { name: "Confirm it's you" });
    await ue.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Confirm it's you" })).not.toBeInTheDocument());
    expect(server.keys().filter((k) => k === `POST /admins/${nina.id}/disable`)).toHaveLength(1);
    expect(useToastStore.getState().toasts).toEqual([]);
  });
});

describe("system settings", () => {
  const settings: Schemas["Settings"] = { site_name: "AI Network Manager", expiry_reminder_days: 7, revoke_alert_minutes: 60, user_ip_retention_days: 3, sync_interval_seconds: 60 };

  it("has the loading, error and no-access states", async () => {
    let failing = true;
    fakeServer({ "GET /settings": () => (failing ? apiError("SERVICE_UNAVAILABLE", 503) : { body: settings }) });
    const view = renderPage(<SettingsPage />, { session: superAdmin });
    expect(screen.getByRole("status", { name: "Loading…" })).toBeInTheDocument();
    expect(await screen.findByRole("alert")).toHaveTextContent("The service is temporarily unavailable.");
    failing = false;
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByLabelText("Site name")).toHaveValue("AI Network Manager");
    view.unmount();
    fakeServer({ "GET /settings": () => apiError("PERMISSION_DENIED", 403) });
    renderPage(<SettingsPage />, { session: superAdmin });
    expect(await screen.findByRole("heading", { name: FORBIDDEN })).toBeInTheDocument();
  });

  it("checks the ranges of the contract and saves only what changed", async () => {
    const server = fakeServer({ "GET /settings": () => ({ body: settings }), "PATCH /settings": (body) => ({ body: { ...settings, ...(body as object) } }) });
    const ue = userEvent.setup();
    renderPage(<SettingsPage />, { session: superAdmin });
    const save = await screen.findByRole("button", { name: "Save" });
    // Nothing changed yet: nothing to save.
    expect(save).toBeDisabled();
    const reminder = screen.getByLabelText("Expiry reminder");
    await ue.clear(reminder);
    await ue.type(reminder, "91");
    expect(screen.getByText("Enter a whole number from 1 to 90.")).toBeInTheDocument();
    expect(save).toBeDisabled();
    await ue.clear(reminder);
    await ue.type(reminder, "14");
    const keep = screen.getByLabelText("Keep IPs of inactive users for");
    await ue.clear(keep);
    await ue.type(keep, "0");
    await ue.click(save);
    expect(await screen.findByText("The settings were saved.")).toBeInTheDocument();
    expect(server.calls.find((c) => c.key === "PATCH /settings")!.body).toEqual({ expiry_reminder_days: 14, user_ip_retention_days: 0 });
    // The form now starts from what was saved.
    await waitFor(() => expect(screen.getByRole("button", { name: "Save" })).toBeDisabled());
    expect(screen.getByLabelText("Expiry reminder")).toHaveValue("14");
  });

  it("says why when saving fails, and is read-only for a role that cannot write", async () => {
    fakeServer({ "GET /settings": () => ({ body: settings }), "PATCH /settings": () => apiError("VALIDATION_FAILED", 400) });
    const ue = userEvent.setup();
    const view = renderPage(<SettingsPage />, { session: superAdmin });
    await ue.type(await screen.findByLabelText("Site name"), " 2");
    await ue.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Some of the values are not valid.");
    view.unmount();
    renderPage(<SettingsPage />, { session: opsAdmin });
    expect(await screen.findByLabelText("Site name")).toHaveAttribute("readonly");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Save" })).toHaveAccessibleDescription("Your role can view this but not change it.");
  });
});

describe("my account", () => {
  const here: Schemas["AdminSession"] = { id: id(), created_at: "2026-12-02T00:00:00Z", last_seen_at: "2026-12-02T02:00:00Z", source_ip: "198.51.100.7", user_agent: "Firefox on Linux", current: true };
  const other: Schemas["AdminSession"] = { id: id(), created_at: "2026-12-01T00:00:00Z", last_seen_at: "2026-12-01T03:00:00Z", source_ip: "203.0.113.99", user_agent: "Safari on macOS", current: false };
  const sessions = { "GET /auth/sessions": () => ({ body: { items: [here, other] } }) };

  it("changes the password only when the new one is long enough and repeated, then forgets what was typed", async () => {
    const server = fakeServer({ ...sessions, "POST /auth/password": () => ({ status: 204 }) });
    const ue = userEvent.setup();
    renderPage(<AccountPage />, { session: opsAdmin });
    const submit = screen.getByRole("button", { name: "Change password" });
    expect(screen.getByText("Your other sessions are ended. This one stays signed in.")).toBeInTheDocument();
    await ue.type(screen.getByLabelText("Current password"), "old-password-1");
    await ue.type(screen.getByLabelText("New password"), "short");
    expect(screen.getByText("Use at least 10 characters.")).toBeInTheDocument();
    await ue.type(screen.getByLabelText("New password"), "-but-longer");
    await ue.type(screen.getByLabelText("Repeat the new password"), "short-but-longe");
    expect(screen.getByText("The two passwords are different.")).toBeInTheDocument();
    expect(submit).toBeDisabled();
    await ue.type(screen.getByLabelText("Repeat the new password"), "r");
    await ue.click(submit);
    expect(await screen.findByText("Your password was changed.")).toBeInTheDocument();
    expect(server.calls.find((c) => c.key === "POST /auth/password")!.body).toEqual({ current_password: "old-password-1", new_password: "short-but-longer" });
    for (const label of ["Current password", "New password", "Repeat the new password"]) {
      expect(screen.getByLabelText(label)).toHaveValue("");
      expect(screen.getByLabelText(label)).toHaveAttribute("type", "password");
    }
  });

  it("says so when the current password is wrong", async () => {
    fakeServer({ ...sessions, "POST /auth/password": () => apiError("INVALID_CREDENTIALS", 401) });
    const ue = userEvent.setup();
    renderPage(<AccountPage />, { session: opsAdmin });
    await ue.type(screen.getByLabelText("Current password"), "wrong");
    await ue.type(screen.getByLabelText("New password"), "long-enough-1");
    await ue.type(screen.getByLabelText("Repeat the new password"), "long-enough-1");
    await ue.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("The username or password is wrong.");
    expect(screen.getByLabelText("New password")).toHaveValue("long-enough-1");
  });

  it("names the actions of two sessions from one address apart", async () => {
    const again: Schemas["AdminSession"] = { ...other, id: id(), created_at: "2026-12-02T00:00:00Z" };
    fakeServer({ "GET /auth/sessions": () => ({ body: { items: [here, other, again] } }) });
    renderPage(<AccountPage />, { session: opsAdmin });
    expectDistinctMenus(await screen.findByRole("table", { name: "Where you are signed in" }));
  });

  it("lists the sessions, and ends another one after a confirmation but not the one in use", async () => {
    const server = fakeServer({ ...sessions, [`DELETE /auth/sessions/${other.id}`]: () => ({ status: 204 }) });
    const ue = userEvent.setup();
    renderPage(<AccountPage />, { session: opsAdmin });
    const table = await screen.findByRole("table", { name: "Where you are signed in" });
    const row = (ip: string) => within(table).getByText(ip).closest("tr")!;
    expect(within(row("198.51.100.7")).getByText("This session")).toBeInTheDocument();
    expect(within(row("198.51.100.7")).queryByRole("button")).not.toBeInTheDocument();
    expect(row("203.0.113.99")).toHaveTextContent("Safari on macOS");
    await ue.click(within(row("203.0.113.99")).getByRole("button", { name: "End session from 203.0.113.99" }));
    expect(server.keys()).not.toContain(`DELETE /auth/sessions/${other.id}`);
    await ue.click(within(screen.getByRole("dialog", { name: "End the session from 203.0.113.99?" })).getByRole("button", { name: "End session" }));
    expect(await screen.findByText("The session was ended.")).toBeInTheDocument();
    expect(server.keys()).toContain(`DELETE /auth/sessions/${other.id}`);
  });

  it("shows the loading and error states of the session list", async () => {
    fakeServer({ "GET /auth/sessions": () => apiError("INTERNAL", 500) });
    renderPage(<AccountPage />, { session: opsAdmin });
    expect(screen.getByRole("status", { name: "Loading…" })).toBeInTheDocument();
    expect(await screen.findByRole("alert")).toHaveTextContent("The server ran into a problem.");
  });
});

describe("carried over from the review of the resource pages", () => {
  it("a key kept for an unknown outcome is dropped when the form is opened anew", async () => {
    const keys: string[] = [];
    const { result, rerender } = renderHook(({ scope }) => useIdempotent(scope), { initialProps: { scope: 1 } });
    const send = () =>
      result.current({ a: 1 }, async (key) => {
        keys.push(key);
        throw new ApiError("SERVICE_UNAVAILABLE", 503);
      }).catch(() => undefined);
    await send();
    await send();
    rerender({ scope: 2 });
    await send();
    expect(keys[0]).toBe(keys[1]);
    expect(keys[2]).not.toBe(keys[0]);
  });

  it("says so in the form when the list of nodes could not be loaded", async () => {
    fakeServer({ "GET /credentials": () => page([credential()]), "GET /nodes": () => apiError("INTERNAL", 500) });
    const ue = userEvent.setup();
    renderPage(<CredentialsPage />, { session: superAdmin });
    await screen.findByRole("table", { name: "Credentials" });
    await ue.click(screen.getByRole("button", { name: "Add credential" }));
    expect(await within(screen.getByRole("dialog", { name: "Add credential" })).findByText("The list of nodes could not be loaded. Reload the page to try again.")).toBeInTheDocument();
  });
});
