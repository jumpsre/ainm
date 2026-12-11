// The console brought in line with its design (docs/plan/M3k-plan.md 4.1).
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Schemas } from "../api/client";
import { FilterBar, type Filter } from "../components/app/FilterBar";
import { useToastStore } from "../components/ui";
import { useLangStore } from "../i18n";
import { formatLogTime, systemName } from "../lib/format";
import { allocation, device, ip } from "../test/data";
import { renderPage } from "../test/render";
import { fakeServer, session } from "../test/server";
import { AdminsPage } from "./admins/AdminsPage";
import { AllocationsPage } from "./allocations/AllocationsPage";
import { AuditPage } from "./audit/AuditPage";
import { DevicesPage } from "./devices/DevicesPage";
import { IpsPage } from "./ips/IpsPage";

const page = <T,>(items: T[]) => ({ body: { items, next_cursor: null } });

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

describe("the audit log on a phone (2.1–2.3)", () => {
  it("has the time on the page next to the button, and in the panel the time as choices, the result as segments and the object ID", async () => {
    asPhone();
    const asked: Record<string, string>[] = [];
    fakeServer({ "GET /audit-logs": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), page([entry()])) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: session(["audit:read"], ["auditor"]) });
    await screen.findByRole("list", { name: "Audit log" });
    // On the page: the time drop-down and the button, no search box.
    expect(screen.getByLabelText("Time")).toBeInTheDocument();
    expect(screen.queryByRole("searchbox")).not.toBeInTheDocument();
    await ue.click(screen.getByRole("button", { name: "Filters" }));
    const sheet = screen.getByRole("dialog", { name: "Filters" });
    const time = within(sheet).getByRole("group", { name: "Time" });
    expect(within(time).getAllByRole("radio").map((r) => r.closest("label")!.textContent)).toEqual(["Any time", "Today", "Last 7 days", "Last 30 days", "Custom"]);
    const result = within(sheet).getByRole("group", { name: "Result" });
    expect(within(result).getAllByRole("radio").map((r) => r.closest("label")!.textContent)).toEqual(["All", "Success", "Failed"]);
    // Without admin:manage there is no "Who" in the panel either.
    expect(within(sheet).queryByLabelText("Who")).not.toBeInTheDocument();
    await ue.click(within(time).getByRole("radio", { name: "Today" }));
    await ue.click(within(result).getByRole("radio", { name: "Failed" }));
    // An ID that is not one is left out of the request.
    await ue.type(within(sheet).getByLabelText("Object or request ID"), "not-an-id");
    await ue.click(within(sheet).getByRole("button", { name: "Show results" }));
    await waitFor(() => expect(asked[asked.length - 1]).toMatchObject({ result: "failure" }));
    const last = asked[asked.length - 1]!;
    expect(new Date(last.from!).getHours()).toBe(0);
    expect(asked.some((q) => "object_or_request_id" in q)).toBe(false);
    // Said once typing pauses (docs/plan/M3n-plan.md 2.1).
    expect(await screen.findByRole("alert")).toHaveTextContent("An ID looks like");
    // The time is shown on the page; the others as tags. The count says all three in force: time, result and the object ID.
    expect(screen.getByLabelText("Time")).toHaveValue("today");
    expect(screen.getByRole("button", { name: "Filters (3)" })).toBeInTheDocument();
    await ue.click(screen.getByRole("button", { name: "Remove the filter Object or request ID: not-an-id" }));
    await ue.click(screen.getByRole("button", { name: "Filters (2)" }));
    const valid = "0193a000-0000-7000-8000-0000000000aa";
    await ue.type(within(screen.getByRole("dialog", { name: "Filters" })).getByLabelText("Object or request ID"), valid);
    await ue.click(within(screen.getByRole("dialog", { name: "Filters" })).getByRole("button", { name: "Show results" }));
    await waitFor(() => expect(asked[asked.length - 1]).toMatchObject({ object_or_request_id: valid, result: "failure" }), { timeout: 2000 });
  });

  it("puts \"Who\" last in the panel for those who may list admins", async () => {
    asPhone();
    fakeServer({ "GET /audit-logs": () => page([entry()]), "GET /admins": () => ({ body: { items: [] } }) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: session(["audit:read", "admin:manage"], ["super_admin"]) });
    await screen.findByRole("list", { name: "Audit log" });
    await ue.click(screen.getByRole("button", { name: "Filters" }));
    const sheet = screen.getByRole("dialog", { name: "Filters" });
    const fields = Array.from(sheet.querySelectorAll("legend, label")).map((e) => e.textContent);
    expect(within(sheet).getByLabelText("Who")).toBeInTheDocument();
    expect(fields.indexOf("Who")).toBeGreaterThan(fields.indexOf("Result"));
  });
});

describe("the audit filters on a wide screen", () => {
  it("keep \"Who\" before the result, as drawn", async () => {
    fakeServer({ "GET /audit-logs": () => page([entry()]), "GET /admins": () => ({ body: { items: [] } }) });
    renderPage(<AuditPage />, { session: session(["audit:read", "admin:manage"], ["super_admin"]) });
    await screen.findByRole("table", { name: "Audit log" });
    const selects = Array.from(document.querySelectorAll("main select, select")).map((e) => e.getAttribute("aria-label"));
    expect(selects.indexOf("Who")).toBeGreaterThan(-1);
    expect(selects.indexOf("Who")).toBeLessThan(selects.indexOf("Result"));
  });
});

describe("filters in force on a phone (2.4)", () => {
  function Bar({ status, onStatus }: { status: string; onStatus: (v: string) => void }) {
    const filters: Filter[] = [
      { key: "status", label: "Status", value: status, onChange: onStatus, options: [{ value: "", label: "All" }, { value: "revoking", label: "Awaiting upstream disable" }] },
      { key: "node", label: "Node", value: "", onChange: vi.fn(), options: [{ value: "", label: "All" }] },
    ];
    return <FilterBar search={{ label: "Search", value: "", onChange: vi.fn(), placeholder: "IP" }} filters={filters} onClear={vi.fn()} />;
  }

  it("shows each as a tag that removes it", async () => {
    asPhone();
    const onStatus = vi.fn();
    const ue = userEvent.setup();
    render(<Bar status="revoking" onStatus={onStatus} />);
    const tag = screen.getByRole("button", { name: "Remove the filter Status: Awaiting upstream disable" });
    expect(tag.parentElement).toHaveTextContent("Status: Awaiting upstream disable");
    await ue.click(tag);
    expect(onStatus).toHaveBeenCalledWith("");
  });

  it("asks for the list again without the filter whose tag was removed", async () => {
    asPhone();
    const asked: Record<string, string>[] = [];
    fakeServer({ "GET /devices": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), page([device()])) });
    const ue = userEvent.setup();
    renderPage(<DevicesPage />, { session: session(["device:read"], ["auditor"]), path: "/devices" });
    await screen.findByRole("list", { name: "Devices" });
    await ue.click(screen.getByRole("button", { name: "Filters" }));
    const sheet = screen.getByRole("dialog", { name: "Filters" });
    const status = within(sheet).getByLabelText("Status") as HTMLSelectElement;
    await ue.selectOptions(status, status.options[1]!.value);
    await ue.click(within(sheet).getByRole("button", { name: "Show results" }));
    await waitFor(() => expect(asked[asked.length - 1]).toHaveProperty("status"));
    await ue.click(screen.getByRole("button", { name: /^Remove the filter Status: / }));
    await waitFor(() => expect(asked[asked.length - 1]).not.toHaveProperty("status"));
  });
});

describe("cards as drawn (2.5–2.8)", () => {
  it("puts the holder of an IP on its own line beside the actions, and \"More\" is the icon alone with the same name", async () => {
    asPhone();
    fakeServer({ "GET /ips": () => page([ip({ address: "198.51.100.40", label: "Tokyo B", node_name: "tokyo-1" })]), "GET /nodes": () => page([]) });
    renderPage(<IpsPage />, { session: session(["ip:read", "ip:write", "node:read"], ["super_admin"]), path: "/ips" });
    const card = within(await screen.findByRole("list", { name: "IP pool" })).getByRole("article");
    const edit = within(card).getByRole("button", { name: "Edit 198.51.100.40" });
    const footer = edit.closest("article > div:last-child")!;
    expect(footer).toHaveTextContent(/^Allocated to/);
    expect(card.querySelector("article > div:nth-child(3)")).not.toHaveTextContent("Allocated to");
    const more = within(card).getByRole("button", { name: /^More actions/ });
    expect(more).toHaveTextContent("");
    expect(more.querySelector("svg")).not.toBeNull();
  });

  it("names the credential of an allocation, and the client of a device with its system as people write it", async () => {
    asPhone();
    fakeServer({ "GET /allocations": () => page([allocation({ credential_label: "cred-7" })]), "GET /nodes": () => page([]), "GET /panels": () => ({ body: { items: [] } }) });
    renderPage(<AllocationsPage />, { session: session(["allocation:read", "node:read", "panel:read"], ["auditor"]), path: "/allocations" });
    expect(within(await screen.findByRole("list", { name: "IP allocations" })).getByRole("article")).toHaveTextContent("Credential cred-7 · Expires");
  });

  it("writes a device's system and client the way the design does", async () => {
    asPhone();
    fakeServer({ "GET /devices": () => page([device({ name: "Laptop", os: "darwin", arch: "arm64", client_version: "0.1.1" })]) });
    renderPage(<DevicesPage />, { session: session(["device:read"], ["auditor"]), path: "/devices" });
    expect(within(await screen.findByRole("list", { name: "Devices" })).getByRole("article")).toHaveTextContent("macOS arm64 · Client 0.1.1 · Last seen");
    expect([systemName("linux"), systemName("windows"), systemName("macos"), systemName("freebsd"), systemName("")]).toEqual(["Linux", "Windows", "macOS", "freebsd", ""]);
  });
});

describe("times in log lists (2.9)", () => {
  it("leave out the current year and write out another", () => {
    const now = new Date(2026, 11, 10, 12);
    const thisYear = new Date(2026, 11, 9, 11, 52, 40).toISOString();
    const lastYear = new Date(2025, 11, 9, 11, 52, 40).toISOString();
    expect(formatLogTime("en", thisYear, now)).not.toContain("2026");
    expect(formatLogTime("en", thisYear, now)).toContain("11:52:40");
    expect(formatLogTime("zh", thisYear, now)).toMatch(/^12月9日/);
    expect(formatLogTime("en", lastYear, now)).toContain("2025");
    expect(formatLogTime("en", null, now)).toBe("—");
  });

  it("show the full time in the details and as a tooltip", async () => {
    const at = new Date(new Date().getFullYear(), 0, 2, 3, 4, 5).toISOString();
    fakeServer({ "GET /audit-logs": () => page([entry({ occurred_at: at })]) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: session(["audit:read"], ["auditor"]) });
    const table = await screen.findByRole("table", { name: "Audit log" });
    const time = table.querySelector("time")!;
    expect(time).not.toHaveTextContent(String(new Date().getFullYear()));
    expect(time).toHaveAttribute("title", at);
    await ue.click(within(table).getByRole("button", { name: /^Details of/ }));
    expect(screen.getByRole("dialog", { name: "Details" }).querySelector("time")).toHaveTextContent(String(new Date().getFullYear()));
  });
});

describe("the signed-in admin's own row (2.11)", () => {
  it("says once, at the top of its More menu, why disabling and resetting cannot be used", async () => {
    const me = session(["admin:manage"], ["super_admin"]);
    const self = { ...me.admin, roles: ["super_admin"] } as Schemas["Admin"];
    fakeServer({ "GET /admins": () => ({ body: { items: [self] } }), "GET /roles": () => ({ body: { items: [] } }) });
    const ue = userEvent.setup();
    renderPage(<AdminsPage />, { session: me });
    const table = await screen.findByRole("table", { name: "Admins and roles" });
    await ue.click(within(table).getByRole("button", { name: /^More actions/ }));
    const menu = screen.getByRole("menu");
    const reason = "This cannot be done to your own account. Ask another super admin when it is needed.";
    expect(within(menu).getAllByText(reason)).toHaveLength(1);
    expect(menu.firstElementChild).toHaveTextContent(reason);
    for (const item of within(menu).getAllByRole("menuitem").filter((i) => i.getAttribute("aria-disabled") === "true")) expect(item).toHaveAccessibleDescription(reason);
  });
});
