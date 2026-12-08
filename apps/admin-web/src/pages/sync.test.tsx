// How the pages that existed before show what comes from a 3x-ui panel.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it } from "vitest";
import { useToastStore } from "../components/ui";
import { useLangStore } from "../i18n";
import { allocation, credential, ip, node, panel, summary, user } from "../test/data";
import { shownInColumnAndNarrow } from "../test/narrow";
import { renderPage } from "../test/render";
import { apiError, fakeServer, session } from "../test/server";
import { AllocationsPage } from "./allocations/AllocationsPage";
import { CredentialsPage } from "./credentials/CredentialsPage";
import { DashboardPage } from "./dashboard/DashboardPage";
import { NodesPage } from "./nodes/NodesPage";
import { SettingsPage } from "./settings/SettingsPage";
import { rowAction } from "../test/actions";

const all = ["ip:read", "node:read", "node:write", "credential:read", "credential:write", "credential:reveal", "allocation:read", "allocation:write", "user:read", "panel:read", "panel:write", "dashboard:read", "system:read", "system:write"];
const admin = session(all, ["super_admin"]);
const page = <T,>(items: T[]) => ({ body: { items, next_cursor: null } });
const SYNCED = "Synced from 3x-ui; change it in the panel";

beforeEach(() => {
  useLangStore.setState({ choice: "en" });
  useToastStore.setState({ toasts: [] });
});

describe("nodes from a panel", () => {
  it("are marked with their panel and state, and cannot be changed here; manual nodes can", async () => {
    const tokyo = panel({ name: "tokyo-panel" });
    const synced = node({ name: "jp-vless", source: "xui", panel_id: tokyo.id, panel_name: tokyo.name, upstream_state: "ok" });
    const gone = node({ name: "jp-old", source: "xui", panel_id: tokyo.id, panel_name: tokyo.name, upstream_state: "missing" });
    const off = node({ name: "jp-off", source: "xui", panel_id: tokyo.id, panel_name: tokyo.name, upstream_state: "disabled" });
    const manual = node({ name: "by-hand" });
    fakeServer({ "GET /nodes": () => page([synced, gone, off, manual]) });
    const ue = userEvent.setup();
    renderPage(<NodesPage />, { session: admin });
    const table = await screen.findByRole("table", { name: "Nodes" });
    const row = (name: string) => within(table).getByText(name).closest("tr")!;
    shownInColumnAndNarrow(row("jp-vless"), "3x-ui");
    shownInColumnAndNarrow(row("jp-vless"), "tokyo-panel");
    shownInColumnAndNarrow(row("jp-old"), "No longer on the panel");
    shownInColumnAndNarrow(row("jp-off"), "Disabled on the panel");
    // A node that works says nothing more than where it comes from.
    expect(row("jp-vless")).not.toHaveTextContent("on the panel");
    shownInColumnAndNarrow(row("by-hand"), "Manual");
    // No changes offered for a synchronised node, but a note on where it is changed (10-ui-ux 4.2.1).
    for (const name of ["jp-vless", "jp-old", "jp-off"]) {
      expect(within(row(name)).queryByRole("button"), name).not.toBeInTheDocument();
      expect(row(name), name).toHaveTextContent(SYNCED);
    }
    for (const name of ["Edit by-hand", "Disable by-hand", "Delete by-hand"]) expect(await rowAction(ue, name), name).toBeEnabled();
    expect(row("by-hand")).not.toHaveTextContent(SYNCED);
  });
});

describe("credentials from a panel", () => {
  it("show their state on the panel, its expiry there and when it was checked, and cannot be changed here", async () => {
    const synced = credential({ label: "alice@panel", source: "xui", upstream_state: "ok", upstream_checked_at: "2026-12-03T02:00:00Z", upstream_expires_at: "2027-01-31T00:00:00Z" });
    const disabled = credential({ label: "bob@panel", source: "xui", upstream_state: "disabled", upstream_checked_at: "2026-12-03T02:00:00Z" });
    const manual = credential({ label: "by-hand" });
    fakeServer({ "GET /credentials": () => page([synced, disabled, manual]), "GET /nodes": () => page([]) });
    renderPage(<CredentialsPage />, { session: admin });
    const table = await screen.findByRole("table", { name: "Credentials" });
    const row = (label: string) => within(table).getByText(label).closest("tr")!;
    shownInColumnAndNarrow(row("alice@panel"), "Working");
    expect(row("alice@panel")).toHaveTextContent(/Expires on the panel .*2027/);
    expect(row("alice@panel")).toHaveTextContent(/Checked .*2026/);
    shownInColumnAndNarrow(row("bob@panel"), "Disabled");
    expect(row("bob@panel")).not.toHaveTextContent("Expires on the panel");
    shownInColumnAndNarrow(row("by-hand"), "Not known");
    expect(row("by-hand")).not.toHaveTextContent("Checked");
    for (const name of ["Edit alice@panel", "Delete alice@panel"]) expect(screen.queryByRole("button", { name }), name).not.toBeInTheDocument();
    expect(row("alice@panel")).toHaveTextContent(SYNCED);
    for (const name of ["Edit by-hand", "Delete by-hand"]) expect(screen.getByRole("button", { name }), name).toBeEnabled();
    expect(row("by-hand")).not.toHaveTextContent(SYNCED);
    // Its secret can still be looked at, with the same safeguards.
    expect(within(row("alice@panel")).getByRole("button", { name: "Show secret" })).toBeInTheDocument();
  });

  it("say that a client which only ran out of traffic or expired is not released", async () => {
    const depleted = credential({ label: "dan@panel", source: "xui", upstream_state: "depleted" });
    const expired = credential({ label: "eve@panel", source: "xui", upstream_state: "expired" });
    const working = credential({ label: "alice@panel", source: "xui", upstream_state: "ok" });
    const disabled = credential({ label: "bob@panel", source: "xui", upstream_state: "disabled" });
    fakeServer({ "GET /credentials": () => page([depleted, expired, working, disabled]), "GET /nodes": () => page([]) });
    renderPage(<CredentialsPage />, { session: admin });
    const table = await screen.findByRole("table", { name: "Credentials" });
    const row = (label: string) => within(table).getByText(label).closest("tr")!;
    const NOTE = "When reclaimed, only disabling or deleting this client in 3x-ui releases the IP. Running out of traffic or expiring does not.";
    expect(row("dan@panel")).toHaveTextContent(NOTE);
    expect(row("eve@panel")).toHaveTextContent(NOTE);
    expect(row("alice@panel")).not.toHaveTextContent(NOTE);
    expect(row("bob@panel")).not.toHaveTextContent(NOTE);
  });
});

describe("on a narrow screen", () => {
  // jsdom applies no CSS: what shows at which width is read from the classes.
  const narrowCopy = (row: HTMLElement, kind: string) => row.querySelector<HTMLElement>(`[data-narrow="${kind}"]`)!;
  const columnCell = (el: HTMLElement) => el.closest("td")!;

  it("a credential's state on the panel, its expiry, check time and release note show in its name cell, and only there", async () => {
    const synced = credential({ label: "dan@panel", source: "xui", upstream_state: "depleted", upstream_checked_at: "2026-12-03T02:00:00Z", upstream_expires_at: "2027-01-31T00:00:00Z" });
    fakeServer({ "GET /credentials": () => page([synced]), "GET /nodes": () => page([]) });
    renderPage(<CredentialsPage />, { session: admin });
    const table = await screen.findByRole("table", { name: "Credentials" });
    const row = within(table).getByText("dan@panel").closest("tr")!;
    const upstream = narrowCopy(row, "upstream");
    // In the name cell, which is always shown; hidden from medium width up, where the state column appears.
    expect(columnCell(upstream)).toBe(columnCell(within(row).getByText("dan@panel")));
    expect(upstream).toHaveClass("md:hidden");
    expect(upstream).toHaveTextContent("Out of traffic");
    expect(upstream).toHaveTextContent(/Expires on the panel .*2027/);
    expect(upstream).toHaveTextContent(/Checked .*2026/);
    expect(upstream).toHaveTextContent("Running out of traffic or expiring does not.");
    // The state column itself is left out below medium width.
    const column = within(row).getAllByText("Out of traffic").find((e) => !e.closest("[data-narrow]"))!;
    expect(columnCell(column)).toHaveClass("hidden", "md:table-cell");
    // The source likewise: in the name cell below large width, where its column appears.
    const source = narrowCopy(row, "source");
    expect(source).toHaveClass("lg:hidden");
    expect(source).toHaveTextContent("3x-ui");
    expect(columnCell(within(row).getAllByText("3x-ui").find((e) => !e.closest("[data-narrow]"))!)).toHaveClass("hidden", "lg:table-cell");
  });

  it("a node's source, panel and state on the panel show in its name cell, and only there", async () => {
    const tokyo = panel({ name: "tokyo-panel" });
    const off = node({ name: "jp-off", source: "xui", panel_id: tokyo.id, panel_name: tokyo.name, upstream_state: "disabled" });
    fakeServer({ "GET /nodes": () => page([off]) });
    renderPage(<NodesPage />, { session: admin });
    const table = await screen.findByRole("table", { name: "Nodes" });
    const row = within(table).getByText("jp-off").closest("tr")!;
    const source = narrowCopy(row, "source");
    expect(columnCell(source)).toBe(columnCell(within(row).getByText("jp-off")));
    expect(source).toHaveClass("md:hidden");
    expect(source).toHaveTextContent("3x-ui");
    expect(source).toHaveTextContent("tokyo-panel");
    expect(source).toHaveTextContent("Disabled on the panel");
    expect(columnCell(within(row).getAllByText("Disabled on the panel").find((e) => !e.closest("[data-narrow]"))!)).toHaveClass("hidden", "md:table-cell");
  });
});

describe("reclaimed allocations and the panel", () => {
  const tokyo = panel({ name: "tokyo-panel" });
  const stopped = panel({ name: "old-panel", enabled: false });
  const onTokyo = node({ name: "jp-vless", source: "xui", panel_id: tokyo.id, panel_name: tokyo.name });
  const onStopped = node({ name: "old-vless", source: "xui", panel_id: stopped.id, panel_name: stopped.name });
  const byHand = node({ name: "by-hand" });
  const synced = allocation({ ip_address: "203.0.113.61", status: "revoking", credential_source: "xui", credential_label: "alice@panel", node_id: onTokyo.id, node_name: onTokyo.name, is_default: false });
  const orphan = allocation({ ip_address: "203.0.113.62", status: "revoking", credential_source: "xui", credential_label: "carol@old", node_id: onStopped.id, node_name: onStopped.name, is_default: false });
  const manual = allocation({ ip_address: "203.0.113.63", status: "revoking", credential_source: "manual", credential_label: "acct-m", node_id: byHand.id, node_name: byHand.name, is_default: false });
  const routes = {
    "GET /allocations": () => page([synced, orphan, manual]),
    "GET /nodes": () => page([onTokyo, onStopped, byHand]),
    "GET /panels": () => ({ body: { items: [tokyo, stopped] } }),
  };
  const row = (address: string) => screen.getByText(address).closest("tr")!;

  it("asks for no statement where the synchronisation will see it, and says which client to disable in 3x-ui", async () => {
    fakeServer(routes);
    renderPage(<AllocationsPage />, { session: admin });
    await screen.findByRole("table", { name: "IP allocations" });
    await waitFor(() => expect(row("203.0.113.61")).toHaveTextContent("Disable client alice@panel on tokyo-panel in 3x-ui. The next synchronisation confirms it and releases the IP."));
    expect(row("203.0.113.61")).toHaveTextContent("Only disabling or deleting the client counts. A client that has only run out of traffic or expired keeps the IP held.");
    expect(within(row("203.0.113.61")).queryByRole("button", { name: /Confirm disabled upstream/ })).not.toBeInTheDocument();
    expect(within(row("203.0.113.61")).getByRole("button", { name: "Sync now: tokyo-panel" })).toBeInTheDocument();
    // A manual credential, and one whose panel was switched off, are released by an admin's statement.
    expect(within(row("203.0.113.63")).getByRole("button", { name: "Confirm disabled upstream: 203.0.113.63" })).toBeInTheDocument();
    expect(within(row("203.0.113.62")).getByRole("button", { name: "Confirm disabled upstream: 203.0.113.62" })).toBeInTheDocument();
  });

  it("says so and offers to try again when the panels cannot be loaded, instead of leaving the row without a way on", async () => {
    let panelsFail = true;
    const server = fakeServer({ ...routes, "GET /panels": () => (panelsFail ? apiError("SERVICE_UNAVAILABLE", 503) : { body: { items: [tokyo, stopped] } }) });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: admin });
    await screen.findByRole("table", { name: "IP allocations" });
    const UNKNOWN = "The panel of this credential could not be loaded, so what to do next cannot be shown.";
    await waitFor(() => expect(row("203.0.113.61")).toHaveTextContent(UNKNOWN));
    expect(row("203.0.113.62")).toHaveTextContent(UNKNOWN);
    // A manual credential does not depend on the panels.
    expect(row("203.0.113.63")).not.toHaveTextContent(UNKNOWN);
    expect(within(row("203.0.113.63")).getByRole("button", { name: "Confirm disabled upstream: 203.0.113.63" })).toBeInTheDocument();
    panelsFail = false;
    const before = server.keys().filter((k) => k === "GET /panels").length;
    await ue.click(within(row("203.0.113.61")).getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(within(row("203.0.113.61")).getByRole("button", { name: "Sync now: tokyo-panel" })).toBeInTheDocument());
    expect(within(row("203.0.113.62")).getByRole("button", { name: "Confirm disabled upstream: 203.0.113.62" })).toBeInTheDocument();
    expect(server.keys().filter((k) => k === "GET /panels").length).toBeGreaterThan(before);
  });

  it("does the same when the nodes cannot be loaded", async () => {
    fakeServer({ ...routes, "GET /nodes": () => apiError("SERVICE_UNAVAILABLE", 503) });
    renderPage(<AllocationsPage />, { session: admin });
    await screen.findByRole("table", { name: "IP allocations" });
    await waitFor(() => expect(row("203.0.113.61")).toHaveTextContent("The panel of this credential could not be loaded"));
    expect(within(row("203.0.113.61")).getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  it("synchronises from the row and says what that released", async () => {
    let released = false;
    const server = fakeServer({
      ...routes,
      "GET /allocations": () => page([released ? { ...synced, status: "revoked" as const, upstream_disabled_confirmed_by: "sync" } : synced, manual]),
      [`POST /panels/${tokyo.id}/sync`]: () => {
        released = true;
        return { body: { ok: true, error: null, started_at: "2026-12-03T03:00:00Z", finished_at: "2026-12-03T03:00:01Z", inbounds: 1, inbounds_skipped: 0, credentials_added: 0, credentials_updated: 1, credentials_missing: 0, allocations_released: 1 } };
      },
    });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: admin });
    await ue.click(await screen.findByRole("button", { name: "Sync now: tokyo-panel" }));
    expect(await screen.findByText(/Reclaimed allocations released: 1\./)).toBeInTheDocument();
    await waitFor(() => expect(within(row("203.0.113.61")).getByText("Reclaimed")).toBeInTheDocument());
    expect(server.keys()).toContain(`POST /panels/${tokyo.id}/sync`);
    expect(server.keys().some((k) => k.endsWith("/confirm-upstream-disabled"))).toBe(false);
  });

  it("after reclaiming a synchronised credential, says the panel is where to act and that nobody confirms here", async () => {
    const active = { ...synced, status: "active" as const };
    fakeServer({ ...routes, "GET /allocations": () => page([active]), [`POST /allocations/${active.id}/revoke`]: () => ({ body: synced }) });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: admin });
    await screen.findByRole("table", { name: "IP allocations" });
    await ue.click(await rowAction(ue, "Reclaim 203.0.113.61"));
    const dialog = screen.getByRole("dialog", { name: /^Reclaim 203\.0\.113\.61 from / });
    await ue.type(within(dialog).getByLabelText("Reason (kept in the audit log)"), "moved");
    await ue.click(within(dialog).getByRole("button", { name: "Reclaim" }));
    const after = await screen.findByRole("dialog", { name: "Reclaimed. One step is left" });
    expect(after).toHaveTextContent("Now disable client alice@panel on tokyo-panel in 3x-ui. Until a synchronisation sees that, 203.0.113.61 stays held and cannot be allocated again.");
    expect(after).toHaveTextContent("Nobody has to confirm it here");
    expect(after).toHaveTextContent("Only disabling or deleting the client counts.");
  });

  it("says why when the server refuses a statement for a synchronised credential", async () => {
    // Without the panel list (no permission to read panels) the page cannot tell, offers the statement, and the server decides.
    const noPanels = session(all.filter((p) => !p.startsWith("panel:")), ["user_admin"]);
    fakeServer({ "GET /allocations": () => page([manual]), "GET /nodes": () => page([byHand]), [`POST /allocations/${manual.id}/confirm-upstream-disabled`]: () => apiError("SYNCED_READ_ONLY", 409) });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: noPanels });
    await ue.click(await screen.findByRole("button", { name: "Confirm disabled upstream: 203.0.113.63" }));
    await ue.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Yes, it is disabled" }));
    expect(await screen.findByText("This comes from a 3x-ui panel and is changed there, not here.")).toBeInTheDocument();
  });

  it("offers only credentials that work on the proxy server when allocating", async () => {
    const ada = user({ username: "ada", display_name: "" });
    const free = ip({ address: "203.0.113.70", node_id: onTokyo.id, node_name: onTokyo.name });
    const creds = [
      credential({ label: "ok@panel", source: "xui", upstream_state: "ok" }),
      credential({ label: "manual-acct", upstream_state: "unknown" }),
      ...(["disabled", "expired", "depleted", "missing"] as const).map((state) => credential({ label: `${state}@panel`, source: "xui", upstream_state: state })),
    ];
    fakeServer({ ...routes, "GET /allocations": () => page([]), "GET /users": () => page([ada]), "GET /ips": () => page([free]), "GET /credentials": () => page(creds) });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: admin });
    await ue.click((await screen.findAllByRole("button", { name: "Allocate an IP" }))[0]!);
    const wizard = screen.getByRole("dialog", { name: "Allocate an IP" });
    await ue.click(await within(wizard).findByRole("radio", { name: "ada" }));
    await ue.click(within(wizard).getByRole("button", { name: "Continue" }));
    await ue.click(await within(wizard).findByRole("radio", { name: /203\.0\.113\.70/ }));
    await within(wizard).findByRole("radio", { name: "ok@panel" });
    const offered = within(within(wizard).getByRole("group", { name: "Free credentials on jp-vless" })).getAllByRole("radio").map((r) => r.closest("label")!.textContent);
    expect(offered).toEqual(["ok@panel", "manual-acct"]);
  });

  it("says there is no free credential when the only ones left do not work upstream", async () => {
    const ada = user({ username: "ada", display_name: "" });
    const free = ip({ address: "203.0.113.70", node_id: onTokyo.id, node_name: onTokyo.name });
    fakeServer({ ...routes, "GET /allocations": () => page([]), "GET /users": () => page([ada]), "GET /ips": () => page([free]), "GET /credentials": () => page([credential({ label: "gone@panel", source: "xui", upstream_state: "missing" })]) });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: admin });
    await ue.click((await screen.findAllByRole("button", { name: "Allocate an IP" }))[0]!);
    const wizard = screen.getByRole("dialog", { name: "Allocate an IP" });
    await ue.click(await within(wizard).findByRole("radio", { name: "ada" }));
    await ue.click(within(wizard).getByRole("button", { name: "Continue" }));
    await ue.click(await within(wizard).findByRole("radio", { name: /203\.0\.113\.70/ }));
    expect(await within(wizard).findByRole("heading", { name: "No free credential on this node" })).toBeInTheDocument();
    expect(within(wizard).getByRole("button", { name: "Continue" })).toBeDisabled();
  });
});

describe("the console and the panels", () => {
  it("calls out panels that cannot be synchronised and reclaims that waited too long, and only then", async () => {
    fakeServer({ "GET /dashboard/summary": () => ({ body: summary({ panels: { total: 3, failing: 1 }, allocations: { active: 9, revoking: 4, revoking_overdue: 2 } }) }) });
    const view = renderPage(<DashboardPage />, { session: admin });
    expect(await screen.findByRole("heading", { name: "Panels that cannot be synchronised: 1 of 3" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Reclaimed allocations that have waited too long for the upstream: 2" })).toBeInTheDocument();
    expect(screen.getAllByRole("alert")).toHaveLength(2);
    view.unmount();
    fakeServer({ "GET /dashboard/summary": () => ({ body: summary() }) });
    renderPage(<DashboardPage />, { session: admin });
    await screen.findByRole("region", { name: "Overview" });
    expect(screen.queryByText(/cannot be synchronised/)).not.toBeInTheDocument();
    expect(screen.queryByText(/waited too long/)).not.toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});

describe("how often panels are synchronised", () => {
  it("is a system setting, held to 30 to 3600 seconds", async () => {
    const settings = { site_name: "ANM", expiry_reminder_days: 7, revoke_alert_minutes: 30, user_ip_retention_days: 0, sync_interval_seconds: 60 };
    const server = fakeServer({ "GET /settings": () => ({ body: settings }), "PATCH /settings": (body) => ({ body: { ...settings, ...(body as object) } }) });
    const ue = userEvent.setup();
    renderPage(<SettingsPage />, { session: admin });
    const field = await screen.findByLabelText("Synchronise panels every (seconds)");
    expect(field).toHaveValue("60");
    for (const bad of ["29", "3601", "1.5"]) {
      await ue.clear(field);
      await ue.type(field, bad);
      expect(screen.getByText("Enter a whole number from 30 to 3600."), bad).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Save" }), bad).toBeDisabled();
    }
    await ue.clear(field);
    await ue.type(field, "300");
    await ue.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("The settings were saved.")).toBeInTheDocument();
    expect(server.calls.find((c) => c.key === "PATCH /settings")!.body).toEqual({ sync_interval_seconds: 300 });
  });
});
