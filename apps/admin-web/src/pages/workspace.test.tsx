// The workspace conventions of docs/plan/M3h-plan.md (docs/design/10-ui-ux.md
// 2.4.1, 4.2.0, 4.2.1, 4.2.3): page skeleton, column kinds, one map of state
// colors, notices that lead to their records, units after the box.
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it } from "vitest";
import type { Schemas } from "../api/client";
import { PageHeader } from "../components/app/PageHeader";
import { Callout, LogTime, SecretField, Table, TextField, useToastStore, type Column } from "../components/ui";
import { catalogs, useLangStore } from "../i18n";
import { formatDateTime } from "../lib/format";
import { adminTone, allocationTones, credentialUpstreamTone, deviceTone, ipTones, nodeTone, nodeUpstreamTone, panelSyncTones, panelTone, resultTone, userTone } from "../lib/statusTones";
import { allocation, credential, device, summary, user } from "../test/data";
import { renderPage, renderWithApp } from "../test/render";
import { fakeServer, session } from "../test/server";
import { AccountPage } from "./account/AccountPage";
import { AdminsPage } from "./admins/AdminsPage";
import { AllocationsPage } from "./allocations/AllocationsPage";
import { AuditPage, actorName, resourceText } from "./audit/AuditPage";
import { CredentialsPage } from "./credentials/CredentialsPage";
import { DashboardPage } from "./dashboard/DashboardPage";
import { DevicesPage } from "./devices/DevicesPage";
import { IpImportPage } from "./ips/IpImportPage";
import { SettingsPage } from "./settings/SettingsPage";
import { UsersPage } from "./users/UsersPage";

beforeEach(() => {
  useLangStore.setState({ choice: "en" });
  useToastStore.setState({ toasts: [] });
});

const page = <T,>(items: T[]) => ({ body: { items, next_cursor: null } });

describe("page header (4.2.0)", () => {
  it("keeps the title row as high as a button, with the description and the as-of line under it", () => {
    renderWithApp(<PageHeader title="Nodes" description="Saving here does not change the server." meta="As of today" back={{ to: "/list", label: "Back to the list" }} />);
    const title = screen.getByRole("heading", { name: "Nodes", level: 1 });
    expect(title.parentElement).toHaveClass("min-h-11");
    expect(screen.getByText("Saving here does not change the server.")).toHaveClass("text-sm");
    expect(screen.getByText("As of today")).toHaveClass("text-xs");
    // The way back is a link for a phone; wider screens have the breadcrumb.
    const back = screen.getByRole("link", { name: "Back to the list" });
    expect(back).toHaveAttribute("href", "/list");
    expect(back).toHaveClass("md:hidden");
  });

  it("has no back link of text on the import page", async () => {
    fakeServer({ "GET /nodes": () => page([]) });
    renderPage(<IpImportPage />, { session: session(["ip:read", "ip:write", "node:read"], ["super_admin"]), path: "/ips/import" });
    const back = await screen.findByRole("link", { name: "Back to the IP pool" });
    expect(back).toHaveClass("md:hidden");
    expect(back).toHaveTextContent("");
  });

  it("puts section titles inside their card", async () => {
    fakeServer({ "GET /auth/sessions": () => ({ body: { items: [{ id: "s1", source_ip: "198.51.100.7", user_agent: "Firefox", created_at: "2026-12-01T00:00:00Z", last_seen_at: "2026-12-02T00:00:00Z", current: true }] } }) });
    const view = renderPage(<AccountPage />, { session: session([], ["super_admin"]) });
    const sessions = await screen.findByRole("heading", { name: "Where you are signed in", level: 2 });
    expect(sessions.closest('[role="region"]')).toContainElement(screen.getByRole("table", { name: "Where you are signed in" }));
    const password = screen.getByRole("heading", { name: "Change password", level: 2 });
    expect(password.closest("section")).toContainElement(screen.getByLabelText("Current password"));
    view.unmount();

    fakeServer({ "GET /admins": () => page([]), "GET /roles": () => ({ body: { items: [{ name: "auditor", permissions: ["audit:read"] }] } }) });
    renderPage(<AdminsPage />, { session: session(["admin:read", "admin:write"], ["super_admin"]) });
    const roles = await screen.findByRole("heading", { name: "What each role may do", level: 2 });
    expect(roles.closest("section")).toContainElement(await screen.findByRole("table", { name: "What each role may do" }));
  });
});

describe("column kinds (4.2.1)", () => {
  type Row = { id: string; name: string; count: number; note: string | null };
  const columns: Array<Column<Row>> = [
    { key: "name", header: "Name", kind: "primary", cell: (r) => r.name },
    { key: "count", header: "Count", kind: "count", cell: (r) => r.count },
    { key: "state", header: "State", kind: "status", cell: () => "ok" },
    { key: "time", header: "Time", kind: "datetime", cell: () => "today" },
    { key: "note", header: "Note", cell: (r) => r.note },
    { key: "actions", header: "Actions", kind: "actions", cell: () => "do" },
  ];

  it("styles each kind the same on every page, and shows a dash for nothing", () => {
    render(<Table caption="Things" columns={columns} rows={[{ id: "1", name: "a-very-long-name", count: 3, note: null }]} rowKey={(r) => r.id} />);
    const cell = (text: string) => screen.getByText(text).closest("td")!;
    expect(cell("a-very-long-name")).toHaveClass("font-semibold", "wrap-anywhere", "md:min-w-44", "px-2", "md:px-4");
    expect(cell("3")).toHaveClass("text-right", "tabular-nums", "whitespace-nowrap");
    expect(screen.getByRole("columnheader", { name: "Count" })).toHaveClass("text-right");
    // A badge or a time stays on one line from the md width up; on a phone it may wrap.
    expect(cell("ok")).toHaveClass("md:whitespace-nowrap");
    expect(cell("ok")).not.toHaveClass("whitespace-nowrap");
    expect(cell("today")).toHaveClass("md:whitespace-nowrap");
    expect(cell("do")).toHaveClass("whitespace-nowrap");
    // With actions, a row on a wide screen is at least as high as its buttons.
    expect(cell("do").closest("tr")).toHaveClass("md:h-14");
    expect(screen.getAllByRole("cell")[4]).toHaveTextContent("—");
  });

  it("leaves the actions of a row that has none empty, without a dash", () => {
    const some: Array<Column<Row>> = [{ key: "name", header: "Name", kind: "primary", cell: (r) => r.name }, { key: "actions", header: "Actions", kind: "actions", cell: () => null }];
    render(<Table caption="Things" columns={some} rows={[{ id: "1", name: "a", count: 0, note: null }]} rowKey={(r) => r.id} />);
    expect(screen.getAllByRole("cell")[1]).toHaveTextContent(/^$/);
  });

  it("shows a visible title inside the table's box when it is a section", () => {
    render(<Table title="Sessions" caption="Where you are signed in" columns={columns} rows={[]} rowKey={(r) => r.id} />);
    expect(screen.getByRole("region", { name: "Where you are signed in" })).toContainElement(screen.getByRole("heading", { name: "Sessions", level: 2 }));
  });

  it("shows a log time to the second, with the exact time as its tooltip", () => {
    render(<LogTime iso="2026-12-02T02:24:07Z" />);
    const time = screen.getByText(formatDateTime("en", "2026-12-02T02:24:07Z", true));
    expect(time.tagName).toBe("TIME");
    expect(time).toHaveAttribute("dateTime", "2026-12-02T02:24:07Z");
    expect(time).toHaveAttribute("title", "2026-12-02T02:24:07Z");
    expect(time.textContent).toMatch(/:07/);
    expect(formatDateTime("en", "2026-12-02T02:24:07Z")).not.toMatch(/:07/);
  });

  it("keeps a masked secret and its buttons on one line, as icons named for what they do", async () => {
    const ue = userEvent.setup();
    render(<SecretField canReveal onReveal={async () => "s3cret"} />);
    const show = screen.getByRole("button", { name: "Show secret" });
    expect(show).toHaveTextContent("");
    expect(show.parentElement).toContainElement(screen.getByLabelText("Hidden"));
    expect(show.parentElement).not.toHaveClass("flex-wrap");
    await ue.click(show);
    expect(screen.getByRole("button", { name: "Copy" })).toHaveTextContent("");
    expect(screen.getByRole("button", { name: "Hide" })).toHaveTextContent("");
  });

  it("names the actor and the record of an audit entry as a reader knows them", () => {
    const t = (key: string) => (catalogs.en as Record<string, string>)[key]!;
    expect(actorName(t as never, { actor_type: "system", actor_name: "sync" })).toBe("Panel synchronisation");
    expect(actorName(t as never, { actor_type: "system", actor_name: "anm-api" })).toBe("System");
    expect(actorName(t as never, { actor_type: "admin", actor_name: "root.admin" })).toBe("root.admin");
    expect(resourceText({ resource_type: "user", resource_id: "0193a000-0000-7000-8000-00000000abcd" })).toBe("user · 0193a000");
    expect(resourceText({ resource_type: "settings", resource_id: null })).toBe("settings");
    expect(resourceText({ resource_type: "session", resource_id: "not-a-uuid" })).toBe("session · not-a-uuid");
  });
});

describe("the details of an audit entry", () => {
  it("name a system job as a reader knows it, and confirm a copied ID", async () => {
    const entry: Schemas["AuditEntry"] = { id: "e1", occurred_at: "2026-12-02T02:00:00Z", actor_type: "system", actor_id: null, actor_name: "sync", action: "credential.update", resource_type: "credential", resource_id: "0193a000-0000-7000-8000-00000000abcd", result: "success", before: null, after: null, source_ip: "", request_id: "req-9" } as Schemas["AuditEntry"];
    fakeServer({ "GET /audit-logs": () => page([entry]) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: session(["audit:read"], ["auditor"]) });
    const table = await screen.findByRole("table", { name: "Audit log" });
    // The row's actions are named as the row reads: by the job's name, not its internal one.
    expect(within(table).getByRole("button", { name: /^Actions: Edit a credential · Panel synchronisation · / })).toBeInTheDocument();
    await ue.click(within(table).getByRole("button", { name: "Details of Edit a credential" }));
    const drawer = screen.getByRole("dialog", { name: "Details" });
    expect(drawer).toHaveTextContent("Panel synchronisation");
    expect(drawer).not.toHaveTextContent("(sync)");
    await ue.click(within(drawer).getByRole("button", { name: "Copy Object ID" }));
    expect(within(drawer).getByRole("button", { name: "Copied" })).toBeInTheDocument();
    expect(await navigator.clipboard.readText()).toBe("0193a000-0000-7000-8000-00000000abcd");
  });
});

describe("state colors (2.4.1)", () => {
  it("follow the one table of the design", () => {
    expect(userTone({ status: "active", expired: false })).toBe("success");
    expect(userTone({ status: "active", expired: true })).toBe("warning");
    expect(userTone({ status: "disabled", expired: false })).toBe("neutral");
    expect([adminTone("active"), adminTone("disabled")]).toEqual(["success", "neutral"]);
    expect(deviceTone("active", true)).toBe("success");
    for (const [status, online] of [["active", false], ["unbound", false], ["disabled", true]] as const) expect(deviceTone(status, online)).toBe("neutral");
    expect(ipTones).toEqual({ pending_check: "neutral", available: "success", allocated: "primary", maintenance: "neutral", abnormal: "danger", disabled: "neutral", expired: "warning" });
    expect(allocationTones).toEqual({ active: "success", revoking: "warning", revoked: "neutral", expired: "neutral" });
    expect([nodeTone("enabled"), nodeTone("disabled")]).toEqual(["success", "neutral"]);
    expect([nodeUpstreamTone("missing"), nodeUpstreamTone("disabled")]).toEqual(["danger", "warning"]);
    expect(credentialUpstreamTone("ok", true)).toBe("success");
    expect(credentialUpstreamTone("missing", false)).toBe("danger");
    expect(credentialUpstreamTone("disabled", true)).toBe("warning");
    expect(credentialUpstreamTone("disabled", false)).toBe("neutral");
    expect([credentialUpstreamTone("expired", false), credentialUpstreamTone("depleted", false), credentialUpstreamTone("unknown", false)]).toEqual(["warning", "warning", "neutral"]);
    expect(panelSyncTones).toEqual({ ok: "success", failing: "danger", never: "neutral" });
    expect([panelTone(true), panelTone(false)]).toEqual(["success", "neutral"]);
    expect([resultTone("success"), resultTone("failure")]).toEqual(["success", "danger"]);
  });

  it("show a disabled user as switched off, not as an error", async () => {
    fakeServer({ "GET /users": () => page([user({ username: "gone", status: "disabled" })]) });
    renderPage(<UsersPage />, { session: session(["user:read"], ["auditor"]) });
    const table = await screen.findByRole("table", { name: "Users" });
    expect(within(table).getByText("Disabled")).toHaveClass("bg-(--color-surface-2)");
    // On a phone a badge may wrap, but only between words: "已停用" never breaks into single characters.
    expect(within(table).getByText("Disabled")).toHaveClass("break-keep", "md:whitespace-nowrap");
  });

  it("show a disabled device as switched off, not as an error", async () => {
    fakeServer({ "GET /devices": () => page([device({ name: "Old phone", status: "disabled", online: false })]) });
    renderPage(<DevicesPage />, { session: session(["device:read"], ["auditor"]), path: "/devices" });
    const table = await screen.findByRole("table", { name: "Devices" });
    expect(within(table).getByText("Disabled")).toHaveClass("bg-(--color-surface-2)");
  });

  it("show a credential disabled upstream as a matter only while someone still has it", async () => {
    const held = credential({ label: "held", source: "xui", upstream_state: "disabled", allocated_to: { user_id: "u1", username: "ada", allocation_id: "a1" } });
    const free = credential({ label: "free", source: "xui", upstream_state: "disabled", allocated_to: null });
    fakeServer({ "GET /credentials": () => page([held, free]), "GET /nodes": () => page([]) });
    renderPage(<CredentialsPage />, { session: session(["credential:read", "node:read"], ["auditor"]) });
    const table = await screen.findByRole("table", { name: "Credentials" });
    const badge = (label: string) => within(within(table).getByText(label).closest("tr")!).getAllByText("Disabled on the panel")[0]!;
    expect(badge("held")).toHaveClass("bg-(--tint-warning)");
    expect(badge("free")).toHaveClass("bg-(--color-surface-2)");
  });
});

describe("notices (2.6)", () => {
  it("announce danger at once and the rest politely, with an icon of their kind besides the color", () => {
    render(
      <>
        <Callout tone="danger" title="Broken" />
        <Callout tone="warning" title="Look" />
        <Callout tone="info" title="Note" />
      </>,
    );
    const [warning, info] = screen.getAllByRole("status");
    const kinds: Array<[HTMLElement, string, string]> = [
      [screen.getByRole("alert"), "Broken", "error"],
      [warning!, "Look", "warning"],
      [info!, "Note", "info"],
    ];
    for (const [box, title, icon] of kinds) {
      expect(box).toHaveTextContent(title);
      const mark = box.querySelector("[data-icon]")!;
      expect(mark, title).toHaveAttribute("data-icon", icon);
      expect(mark.querySelector("svg"), title).not.toBeNull();
    }
  });

  const Where = () => <p data-testid="where">{useLocation().search}</p>;

  it("on the console, use the words of the allocations page and lead to the records, for those who may see them", async () => {
    const data = summary({ allocations: { active: 9, revoking: 2, revoking_overdue: 1 }, panels: { total: 2, failing: 1 } });
    fakeServer({ "GET /dashboard/summary": () => ({ body: data }) });
    const view = renderPage(<DashboardPage />, { session: session(["dashboard:read", "allocation:read", "panel:read"], ["super_admin"]) });
    const waiting = (await screen.findByRole("heading", { name: "Reclaimed allocations waiting for the credential to be disabled upstream: 2" })).closest<HTMLElement>('[role="status"]')!;
    expect(waiting).toHaveTextContent(catalogs.en["allocations.waiting.body"]);
    expect(within(waiting).getByRole("link", { name: "Show these allocations" })).toHaveAttribute("href", "/allocations?status=revoking");
    const [panels, overdue] = screen.getAllByRole("alert");
    expect(within(panels!).getByRole("link", { name: "Show the panels" })).toHaveAttribute("href", "/panels");
    expect(within(overdue!).getByRole("link", { name: "Show these allocations" })).toHaveAttribute("href", "/allocations?status=revoking");
    view.unmount();

    fakeServer({ "GET /dashboard/summary": () => ({ body: data }) });
    renderPage(<DashboardPage />, { session: session(["dashboard:read"], ["auditor"]) });
    await screen.findByRole("heading", { name: /^Reclaimed allocations waiting/ });
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  });

  it("on the allocations page, take the status filter from the address and keep it there", async () => {
    const active = allocation({ ip_address: "203.0.113.50", status: "active" });
    const waiting = allocation({ ip_address: "203.0.113.51", status: "revoking", credential_source: "manual" });
    const asked: string[] = [];
    fakeServer({
      "GET /allocations": (_body, { url }) => {
        const status = url.searchParams.get("status") ?? "";
        asked.push(status);
        return page([active, waiting].filter((a) => !status || a.status === status));
      },
      "GET /nodes": () => page([]),
      "GET /panels": () => ({ body: { items: [] } }),
    });
    const ue = userEvent.setup();
    const admin = session(["allocation:read", "allocation:write", "node:read", "panel:read"], ["super_admin"]);
    const view = renderPage(
      <>
        <AllocationsPage />
        <Where />
      </>,
      { session: admin, path: "/allocations", route: "/allocations?status=revoking" },
    );
    await screen.findByRole("table", { name: "IP allocations" });
    expect(screen.getByLabelText("Status")).toHaveValue("revoking");
    expect(screen.queryByText("203.0.113.50")).not.toBeInTheDocument();
    expect(asked).toContain("revoking");
    await ue.selectOptions(screen.getByLabelText("Status"), "");
    await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent(/^$/));
    expect(await screen.findByText("203.0.113.50")).toBeInTheDocument();
    view.unmount();

    // A value the page does not know is left alone.
    renderPage(<AllocationsPage />, { session: admin, path: "/allocations", route: "/allocations?status=whatever" });
    await screen.findByRole("table", { name: "IP allocations" });
    expect(screen.getByLabelText("Status")).toHaveValue("");
  });
});

describe("forms (4.2.3)", () => {
  it("shows a unit after the box rather than in the label, and a number's box as wide as a number", () => {
    render(<TextField label="Reclaim alert after" suffix="minutes" width="number" defaultValue="30" />);
    const box = screen.getByLabelText("Reclaim alert after");
    expect(box).toHaveClass("w-40");
    expect(box).not.toHaveClass("w-full");
    expect(box).toHaveAccessibleDescription("minutes");
    expect(screen.getByText("minutes")).toBeInTheDocument();
  });

  it("says why Save is greyed out while nothing was changed, and units are not in the labels", async () => {
    const settings: Schemas["Settings"] = { site_name: "AINM", expiry_reminder_days: 7, revoke_alert_minutes: 60, user_ip_retention_days: 30, sync_interval_seconds: 300, version: 1 } as Schemas["Settings"];
    fakeServer({ "GET /settings": () => ({ body: settings }) });
    const ue = userEvent.setup();
    renderPage(<SettingsPage />, { session: session(["system:read", "system:write"], ["super_admin"]) });
    const save = await screen.findByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    expect(save).toHaveAccessibleDescription("No changes yet");
    for (const label of ["Expiry reminder", "Reclaim alert after", "Keep IPs of inactive users for", "Synchronise panels every"]) {
      expect(screen.getByLabelText(label), label).toHaveClass("w-40");
      expect(label).not.toMatch(/\(/);
    }
    expect(screen.getByLabelText("Reclaim alert after")).toHaveAccessibleDescription(expect.stringContaining("minutes"));
    await ue.type(screen.getByLabelText("Expiry reminder"), "0");
    expect(screen.queryByText("No changes yet")).not.toBeInTheDocument();
  });

  it("chooses an import file with its own button, in the console's language, and can forget it", async () => {
    fakeServer({ "GET /nodes": () => page([]) });
    const ue = userEvent.setup();
    renderPage(<IpImportPage />, { session: session(["ip:read", "ip:write", "node:read"], ["super_admin"]), path: "/ips/import" });
    await screen.findByRole("button", { name: "Choose a CSV file" });
    const input = screen.getByLabelText("Or upload a CSV file");
    expect(input).toHaveAttribute("type", "file");
    expect(input).toHaveAttribute("tabindex", "-1");
    await ue.upload(input, new File(["address\n203.0.113.9\n"], "pool.csv", { type: "text/csv" }));
    expect(await screen.findByText("pool.csv")).toBeInTheDocument();
    const box = screen.getByLabelText("Paste the rows");
    await waitFor(() => expect(box).toHaveValue("address\n203.0.113.9\n"));
    await ue.click(screen.getByRole("button", { name: "Clear the file pool.csv" }));
    expect(screen.queryByText("pool.csv")).not.toBeInTheDocument();
    // What the file put in the box stays, to be edited or cleared by hand.
    expect(box).toHaveValue("address\n203.0.113.9\n");
    // The same file can be chosen again: it fills the box anew.
    await ue.clear(box);
    await ue.upload(input, new File(["address\n203.0.113.9\n"], "pool.csv", { type: "text/csv" }));
    await waitFor(() => expect(box).toHaveValue("address\n203.0.113.9\n"));
    // A file that is refused leaves no name of an earlier one on screen.
    await ue.upload(input, new File(["a"], "first.csv", { type: "text/csv" }));
    expect(await screen.findByText("first.csv")).toBeInTheDocument();
    const big = new File(["a"], "huge.csv", { type: "text/csv" });
    Object.defineProperty(big, "size", { value: 1024 * 1024 * 1024 });
    await ue.upload(input, big);
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(screen.queryByText("first.csv")).not.toBeInTheDocument();
    expect(screen.queryByText("huge.csv")).not.toBeInTheDocument();
  });

  it("names the file button in the console's language", async () => {
    useLangStore.setState({ choice: "zh" });
    fakeServer({ "GET /nodes": () => page([]) });
    renderPage(<IpImportPage />, { session: session(["ip:read", "ip:write", "node:read"], ["super_admin"]), path: "/ips/import" });
    expect(await screen.findByRole("button", { name: "选择 CSV 文件" })).toBeInTheDocument();
  });
});
