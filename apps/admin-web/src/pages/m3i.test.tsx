// The third batch of the console (docs/plan/M3i-plan.md 5.2): lists as cards
// on a phone, one filter bar for every list, the audit log in the reader's
// words, and what each role may do as a grid.
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Schemas } from "../api/client";
import { FilterBar, type Filter } from "../components/app/FilterBar";
import { useToastStore } from "../components/ui";
import { catalogs, useLangStore } from "../i18n";
import { allocation, device, ip } from "../test/data";
import { renderPage } from "../test/render";
import { fakeServer, session } from "../test/server";
import { AdminsPage } from "./admins/AdminsPage";
import { PERMISSION_GROUPS } from "./admins/PermissionMatrix";
import { AllocationsPage } from "./allocations/AllocationsPage";
import { AuditPage, rangeStart } from "./audit/AuditPage";
import { AUDIT_ACTIONS, AUDIT_GROUPS, AUDIT_RESOURCES } from "./audit/auditActions";
import vocabulary from "./audit/audit-vocabulary.json";
import { LoginLogsPage } from "./audit/LoginLogsPage";
import { DevicesPage } from "./devices/DevicesPage";
import { IpsPage } from "./ips/IpsPage";

const page = <T,>(items: T[]) => ({ body: { items, next_cursor: null } });
const en = catalogs.en as Record<string, string>;
const zh = catalogs.zh as Record<string, string>;

beforeEach(() => {
  useLangStore.setState({ choice: "en" });
  useToastStore.setState({ toasts: [] });
});
afterEach(() => {
  vi.unstubAllGlobals();
});

/** A phone: every width query below 768px is false. */
function asPhone() {
  vi.stubGlobal("matchMedia", (query: string) => ({ matches: !query.includes("min-width"), media: query, addEventListener: () => undefined, removeEventListener: () => undefined }));
}

function entry(over: Partial<Schemas["AuditEntry"]> = {}): Schemas["AuditEntry"] {
  return { id: crypto.randomUUID(), occurred_at: "2026-12-02T02:00:00Z", actor_type: "admin", actor_id: "0193a000-0000-7000-8000-00000000000a", actor_name: "nina", action: "user.disable", resource_type: "user", resource_id: "0193a000-0000-7000-8000-0000000000aa", result: "success", before: null, after: null, source_ip: "198.51.100.7", request_id: "req-1", ...over } as Schemas["AuditEntry"];
}

describe("lists on a phone (3.1)", () => {
  it("show an allocation as a card: the IP and its state, who and where, the credential and expiry, the same actions", async () => {
    asPhone();
    const a = allocation({ ip_address: "203.0.113.31", username: "web-user", node_name: "tokyo-1", credential_label: "cred-7" });
    fakeServer({ "GET /allocations": () => page([a]), "GET /nodes": () => page([]), "GET /panels": () => ({ body: { items: [] } }) });
    renderPage(<AllocationsPage />, { session: session(["allocation:read", "allocation:write", "node:read", "panel:read"], ["super_admin"]), path: "/allocations" });
    const list = await screen.findByRole("list", { name: "IP allocations" });
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    const card = within(list).getByRole("article");
    expect(card).toHaveTextContent("203.0.113.31");
    expect(card).toHaveTextContent("In effect");
    // A link in a line of grey text is underlined, not told apart by its color alone.
    expect(within(card).getByRole("link", { name: "web-user" })).toHaveClass("underline");
    expect(card).toHaveTextContent("tokyo-1");
    expect(card).toHaveTextContent("cred-7");
    // The actions have the names they have in the table.
    expect(within(card).getByRole("button", { name: "Replace 203.0.113.31" })).toBeInTheDocument();
    expect(within(card).getByRole("button", { name: "Reclaim 203.0.113.31" })).toHaveClass("text-(--color-danger)");
  });

  it("show an IP as a card with its label, place, node and holder", async () => {
    asPhone();
    fakeServer({ "GET /ips": () => page([ip({ address: "198.51.100.40", label: "Tokyo B", node_name: "tokyo-1" })]), "GET /nodes": () => page([]) });
    renderPage(<IpsPage />, { session: session(["ip:read", "ip:write", "node:read"], ["super_admin"]), path: "/ips" });
    const card = within(await screen.findByRole("list", { name: "IP pool" })).getByRole("article");
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(card).toHaveTextContent("198.51.100.40");
    expect(card).toHaveTextContent("Tokyo B");
    expect(card).toHaveTextContent("tokyo-1");
    expect(within(card).getByRole("button", { name: "Edit 198.51.100.40" })).toBeInTheDocument();
  });

  it("show a device as a card, with no actions once it is unbound", async () => {
    asPhone();
    fakeServer({ "GET /devices": () => page([device({ name: "Laptop", username: "ada" }), device({ name: "Sold tablet", status: "unbound", online: false })]) });
    renderPage(<DevicesPage />, { session: session(["device:read", "device:write"], ["super_admin"]), path: "/devices" });
    const cards = within(await screen.findByRole("list", { name: "Devices" })).getAllByRole("article");
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(cards[0]).toHaveTextContent("Laptop");
    expect(within(cards[0]!).getByRole("link", { name: "ada" })).toBeInTheDocument();
    expect(within(cards[0]!).getByRole("button", { name: "Disable Laptop" })).toBeInTheDocument();
    expect(within(cards[1]!).queryByRole("button")).not.toBeInTheDocument();
  });

  it("show sign-ins as compact rows without buttons, and the reason of a failure", async () => {
    asPhone();
    const failed: Schemas["LoginLog"] = { id: "l1", occurred_at: "2026-12-02T02:00:07Z", subject_type: "admin", login_name: "mallory", result: "failure", reason: "INVALID_CREDENTIALS", source_ip: "203.0.113.99" } as Schemas["LoginLog"];
    fakeServer({ "GET /login-logs": () => page([failed]) });
    renderPage(<LoginLogsPage />, { session: session(["audit:read"], ["auditor"]) });
    const list = await screen.findByRole("list", { name: "Sign-in log" });
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(list).toHaveTextContent("mallory");
    expect(list).toHaveTextContent("Failed");
    expect(list).toHaveTextContent(en["loginLogs.reason.INVALID_CREDENTIALS"]!);
    expect(within(list).queryByRole("button")).not.toBeInTheDocument();
    // Two filters and no search box: side by side, no panel.
    expect(screen.getByLabelText("Kind of account")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Filters" })).not.toBeInTheDocument();
  });

  it("show audit entries as rows that each open the entry", async () => {
    asPhone();
    fakeServer({ "GET /audit-logs": () => page([entry()]) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: session(["audit:read"], ["auditor"]) });
    const list = await screen.findByRole("list", { name: "Audit log" });
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    // Its name is what it shows, after "Details" for a screen reader.
    const row = within(list).getByRole("button", { name: /^Details:\s?Disable a user/ });
    expect(row).toHaveTextContent("Disable a user");
    expect(row).toHaveTextContent("User · 0193a000");
    await ue.click(row);
    expect(screen.getByRole("dialog", { name: "Details" })).toHaveTextContent("user.disable");
  });

  it("keep the table from the md width up", async () => {
    fakeServer({ "GET /devices": () => page([device()]) });
    renderPage(<DevicesPage />, { session: session(["device:read"], ["auditor"]), path: "/devices" });
    expect(await screen.findByRole("table", { name: "Devices" })).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Devices" })).not.toBeInTheDocument();
  });
});

describe("the filter bar (3.2)", () => {
  function Bar({ onStatus = vi.fn(), onNode = vi.fn(), status = "", node = "", search = "", onClear = vi.fn() }: { onStatus?: (v: string) => void; onNode?: (v: string) => void; status?: string; node?: string; search?: string; onClear?: () => void }) {
    const filters: Filter[] = [
      { key: "status", label: "Status", value: status, onChange: onStatus, options: [{ value: "", label: "All" }, { value: "on", label: "On" }, { value: "off", label: "Off" }] },
      { key: "node", label: "Node", value: node, onChange: onNode, options: [{ value: "", label: "All" }, { value: "n1", label: "Tokyo" }] },
    ];
    return <FilterBar search={{ label: "Search", value: search, onChange: vi.fn(), placeholder: "Name" }} filters={filters} onClear={onClear} />;
  }

  it("labels each drop-down inside its box, stands it out while it filters, and offers to clear", async () => {
    const onClear = vi.fn();
    const ue = userEvent.setup();
    const { rerender } = render(<Bar onClear={onClear} />);
    const status = screen.getByLabelText("Status");
    expect(status.tagName).toBe("SELECT");
    expect(status.closest("div")).toHaveTextContent("Status:");
    expect(status.closest("div")).not.toHaveClass("bg-(--tint-primary)");
    expect(screen.queryByRole("button", { name: "Clear filters" })).not.toBeInTheDocument();
    rerender(<Bar status="on" onClear={onClear} />);
    expect(screen.getByLabelText("Status").closest("div")).toHaveClass("bg-(--tint-primary)");
    await ue.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(onClear).toHaveBeenCalledOnce();
    // The search box has no visible label, only its name, and is up to 280px wide (narrower when the row needs the room, M3k).
    expect(screen.getByRole("searchbox", { name: "Search" }).closest(".max-w-70")).not.toBeNull();
  });

  it("on a phone, shows only the search box where a page has no other filter", () => {
    asPhone();
    render(<FilterBar search={{ label: "Search", value: "", onChange: vi.fn(), placeholder: "Name" }} filters={[]} onClear={vi.fn()} />);
    expect(screen.getByRole("searchbox", { name: "Search" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Filters/ })).not.toBeInTheDocument();
  });

  it("on a phone, puts the filters behind a button that counts them, and applies them only with Show results", async () => {
    asPhone();
    const onStatus = vi.fn();
    const onNode = vi.fn();
    const ue = userEvent.setup();
    render(<Bar status="on" onStatus={onStatus} onNode={onNode} />);
    expect(screen.queryByLabelText("Status")).not.toBeInTheDocument();
    await ue.click(screen.getByRole("button", { name: "Filters (1)" }));
    const sheet = screen.getByRole("dialog", { name: "Filters" });
    await ue.selectOptions(within(sheet).getByLabelText("Status"), "off");
    await ue.selectOptions(within(sheet).getByLabelText("Node"), "n1");
    expect(onStatus).not.toHaveBeenCalled();
    // Closed without Show results: nothing changes.
    await ue.click(within(sheet).getByRole("button", { name: "Close" }));
    expect(onStatus).not.toHaveBeenCalled();
    expect(onNode).not.toHaveBeenCalled();
    await ue.click(screen.getByRole("button", { name: "Filters (1)" }));
    const again = screen.getByRole("dialog", { name: "Filters" });
    expect(within(again).getByLabelText("Status")).toHaveValue("on");
    await ue.selectOptions(within(again).getByLabelText("Node"), "n1");
    await ue.click(within(again).getByRole("button", { name: "Show results" }));
    expect(onNode).toHaveBeenCalledWith("n1");
    expect(onStatus).not.toHaveBeenCalled();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("clears every filter of a list, and offers it again when a filtered list is empty", async () => {
    const asked: Record<string, string>[] = [];
    fakeServer({ "GET /devices": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), page(url.searchParams.get("status") ? [] : [device()])) });
    const ue = userEvent.setup();
    renderPage(<DevicesPage />, { session: session(["device:read"], ["auditor"]), path: "/devices" });
    await screen.findByRole("table", { name: "Devices" });
    await ue.selectOptions(screen.getByLabelText("Status"), "disabled");
    const empty = await screen.findByRole("heading", { name: "Nothing matches" });
    await ue.click(within(empty.parentElement!).getByRole("button", { name: "Clear filters" }));
    await waitFor(() => expect(asked[asked.length - 1]).toEqual({ page_size: "20" }));
    expect(await screen.findByRole("table", { name: "Devices" })).toBeInTheDocument();
  });
});

describe("the audit log in the reader's words (3.3)", () => {
  it("names every action and kind of record in both languages, the same list the browser tests read", () => {
    expect(AUDIT_GROUPS).toEqual(vocabulary.groups);
    expect(AUDIT_RESOURCES).toEqual(vocabulary.resources);
    expect(AUDIT_ACTIONS).toHaveLength(new Set(AUDIT_ACTIONS).size);
    for (const code of AUDIT_ACTIONS) {
      const key = `audit.action.${code.replaceAll(".", "-")}`;
      expect(en[key], code).toBeTruthy();
      expect(zh[key], code).toBeTruthy();
    }
    for (const g of AUDIT_GROUPS) expect(en[`audit.group.${g.group}`], g.group).toBeTruthy();
    for (const r of AUDIT_RESOURCES) expect(zh[`audit.resource.${r}`], r).toBeTruthy();
    expect(AUDIT_RESOURCES).toHaveLength(13);
    expect(AUDIT_ACTIONS).toContain("allocation.sync-release");
  });

  it("shows the name with the code under it, and a request refused for a permission as such", async () => {
    fakeServer({ "GET /audit-logs": () => page([entry(), entry({ action: "PATCH /ips/:id", result: "failure", resource_type: "ip" }), entry({ action: "future.thing" })]) });
    renderPage(<AuditPage />, { session: session(["audit:read"], ["auditor"]) });
    const table = await screen.findByRole("table", { name: "Audit log" });
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows[0]).toHaveTextContent("Disable a user");
    expect(rows[0]).toHaveTextContent("user.disable");
    expect(rows[1]).toHaveTextContent("Refused request");
    expect(rows[1]).toHaveTextContent("PATCH /ips/:id");
    // A code this version does not know is shown as it is.
    expect(within(rows[2]!).getAllByText("future.thing").length).toBeGreaterThan(0);
  });

  it("starts today at local midnight and the other presets at the moment they are picked", () => {
    const now = new Date(2026, 11, 9, 15, 30, 0);
    const midnight = new Date(2026, 11, 9, 0, 0, 0);
    expect(rangeStart("today", now)).toBe(midnight.toISOString());
    expect(rangeStart("7d", now)).toBe(new Date(now.getTime() - 7 * 86400000).toISOString());
    expect(rangeStart("30d", now)).toBe(new Date(now.getTime() - 30 * 86400000).toISOString());
    expect(rangeStart("", now)).toBeUndefined();
    expect(rangeStart("custom", now)).toBeUndefined();
  });

  it("sends the time preset and the result, and keeps the query the same between renders", async () => {
    const asked: Record<string, string>[] = [];
    fakeServer({ "GET /audit-logs": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), page([entry()])) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: session(["audit:read"], ["auditor"]) });
    await screen.findByRole("table", { name: "Audit log" });
    await ue.selectOptions(screen.getByLabelText("Time"), "today");
    await ue.selectOptions(screen.getByLabelText("Result"), "failure");
    await waitFor(() => expect(asked[asked.length - 1]).toMatchObject({ result: "failure" }));
    const last = asked[asked.length - 1]!;
    expect(new Date(last.from!).getHours()).toBe(0);
    expect(new Date(last.from!).getMinutes()).toBe(0);
    const count = asked.length;
    await new Promise((r) => setTimeout(r, 50));
    expect(asked).toHaveLength(count);
  });

  it("offers the actor drop-down only to those who may list admins; others filter by a click on a name, shown as a tag", async () => {
    const asked: Record<string, string>[] = [];
    fakeServer({ "GET /audit-logs": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), page([entry(), entry({ actor_type: "system", actor_id: null, actor_name: "sync" })])) });
    const ue = userEvent.setup();
    const view = renderPage(<AuditPage />, { session: session(["audit:read"], ["auditor"]) });
    const table = await screen.findByRole("table", { name: "Audit log" });
    expect(screen.queryByLabelText("Who")).not.toBeInTheDocument();
    // A system job is not a name to filter by.
    expect(within(table).queryByRole("button", { name: "Show only entries by Panel synchronisation" })).not.toBeInTheDocument();
    await ue.click(within(table).getByRole("button", { name: "Show only entries by nina" }));
    await waitFor(() => expect(asked[asked.length - 1]).toMatchObject({ actor_id: "0193a000-0000-7000-8000-00000000000a" }));
    expect(screen.getByText("By: nina")).toBeInTheDocument();
    await ue.click(screen.getByRole("button", { name: "Stop filtering by nina" }));
    await waitFor(() => expect(asked[asked.length - 1]!.actor_id).toBeUndefined());
    view.unmount();

    fakeServer({ "GET /audit-logs": () => page([entry()]), "GET /admins": () => ({ body: { items: [{ id: "0193a000-0000-7000-8000-00000000000a", username: "nina", display_name: "", status: "active", roles: ["network_admin"], totp_enabled: true, created_at: "2026-11-01T00:00:00Z", last_login_at: null }] } }) });
    renderPage(<AuditPage />, { session: session(["audit:read", "admin:manage"], ["super_admin"]) });
    await screen.findByRole("option", { name: "nina" });
    expect(screen.getByLabelText("Who")).toBeInTheDocument();
  });

  it("shows an actor picked from the table in the drop-down even when the admin list does not have them", async () => {
    fakeServer({ "GET /audit-logs": () => page([entry({ actor_id: "0193a000-0000-7000-8000-0000000000ff", actor_name: "gone" })]), "GET /admins": () => ({ body: { items: [] } }) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: session(["audit:read", "admin:manage"], ["super_admin"]) });
    const table = await screen.findByRole("table", { name: "Audit log" });
    await ue.click(within(table).getByRole("button", { name: "Show only entries by gone" }));
    expect(screen.getByLabelText("Who")).toHaveValue("0193a000-0000-7000-8000-0000000000ff");
    expect(within(screen.getByLabelText("Who")).getByRole("option", { name: "gone" })).toBeInTheDocument();
  });
});

describe("what each role may do (3.4)", () => {
  it("on a phone, is a card per role with what it may do by area", async () => {
    asPhone();
    fakeServer({ "GET /admins": () => ({ body: { items: [] } }), "GET /roles": () => ({ body: { items: [{ name: "auditor", permissions: ["dashboard:read", "audit:read", "audit:export"] }] } }) });
    renderPage(<AdminsPage />, { session: session(["admin:manage"], ["super_admin"]) });
    const cards = await screen.findByRole("list", { name: "What each role may do" });
    expect(screen.queryByRole("table", { name: "What each role may do" })).not.toBeInTheDocument();
    const card = within(cards).getByRole("article");
    expect(card).toHaveTextContent("Read-only auditor");
    expect(card).toHaveTextContent("Overview: See the operations console");
    expect(card).toHaveTextContent("Audit and system: See the audit log, Export the audit log");
  });

  it("shows five roles by twenty-three permissions, ticked from the roles the server lists", async () => {
    const all = PERMISSION_GROUPS.flatMap((g) => g.permissions);
    expect(all).toHaveLength(23);
    const roles = [
      { name: "auditor", permissions: ["dashboard:read", "audit:read", "audit:export", "system:read"] },
      { name: "super_admin", permissions: all },
      { name: "user_admin", permissions: ["dashboard:read", "user:read", "user:write"] },
      { name: "network_admin", permissions: ["dashboard:read", "ip:write"] },
      { name: "ops_admin", permissions: ["dashboard:read", "audit:read", "future:thing"] },
    ];
    fakeServer({ "GET /admins": () => ({ body: { items: [] } }), "GET /roles": () => ({ body: { items: roles } }) });
    renderPage(<AdminsPage />, { session: session(["admin:manage"], ["super_admin"]) });
    const matrix = await screen.findByRole("table", { name: "What each role may do" });
    expect(within(matrix).getAllByRole("columnheader").map((h) => h.textContent)).toEqual(["Permission", "Super admin", "User admin", "Network admin", "Operations admin", "Read-only auditor"]);
    // 23 known permissions, and one this version does not know, under Other.
    expect(within(matrix).getAllByRole("rowheader").filter((h) => h.getAttribute("scope") === "row")).toHaveLength(24);
    expect(within(matrix).getByRole("rowheader", { name: "Other" })).toBeInTheDocument();
    const row = (name: RegExp) => within(matrix).getByRole("rowheader", { name }).closest("tr")!;
    expect(within(row(/^Export the audit log/)).getAllByRole("cell").map((c) => c.textContent)).toEqual(["Yes", "—No", "—No", "—No", "Yes"]);
    expect(within(row(/^Change users/)).getAllByRole("cell").map((c) => c.textContent)).toEqual(["Yes", "Yes", "—No", "—No", "—No"]);
  });
});
