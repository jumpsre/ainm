import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it } from "vitest";
import type { Schemas } from "../../api/client";
import { useToastStore } from "../../components/ui";
import { useLangStore } from "../../i18n";
import { panel } from "../../test/data";
import { renderPage } from "../../test/render";
import { apiError, fakeServer, session } from "../../test/server";
import { PanelsPage, panelUrlProblem } from "./PanelsPage";

const admin = session(["panel:read", "panel:write"], ["network_admin"]);
const viewer = session(["panel:read"], ["auditor"]);
const READ_ONLY = "Your role can view this but not change it.";
const list = (items: Schemas["Panel"][]) => ({ body: { items } });
const result = (over: Partial<Schemas["SyncResult"]> = {}): Schemas["SyncResult"] => ({
  ok: true,
  error: null,
  started_at: "2026-12-03T03:00:00Z",
  finished_at: "2026-12-03T03:00:01Z",
  inbounds: 2,
  inbounds_skipped: 1,
  credentials_added: 3,
  credentials_updated: 1,
  credentials_missing: 0,
  allocations_released: 2,
  ...over,
});
/** A server that wants a fresh confirmation of identity before it does what `key` asks. */
function guarded(key: string, answer: (body: unknown) => { status?: number; body?: unknown }) {
  let fresh = false;
  return {
    [key]: (body: unknown) => (fresh ? answer(body) : apiError("REAUTH_REQUIRED", 403)),
    "POST /auth/reauth": () => ((fresh = true), { status: 204 }),
  };
}
async function reauth(ue: ReturnType<typeof userEvent.setup>) {
  const dialog = await screen.findByRole("dialog", { name: "Confirm it's you" });
  await ue.type(within(dialog).getByLabelText("6-digit code"), "123456");
  await ue.click(within(dialog).getByRole("button", { name: "Verify" }));
}

beforeEach(() => {
  useLangStore.setState({ choice: "en" });
  useToastStore.setState({ toasts: [] });
});

describe("a panel's address", () => {
  it("is HTTPS, or HTTP only to this same machine", () => {
    for (const ok of ["https://panel.example.test:2053/secret/", "http://127.0.0.1:2053/x", "http://localhost:2053", "http://[::1]:2053/x", " https://a.test "]) expect(panelUrlProblem(ok), ok).toBeNull();
    for (const plain of ["http://panel.example.test:2053/x", "http://10.0.0.5:2053", "http://127.0.0.1.evil.test/"]) expect(panelUrlProblem(plain), plain).toBe("panels.url.https");
    for (const bad of ["panel.example.test", "", "ftp://panel.example.test", "javascript:alert(1)"]) expect(panelUrlProblem(bad), bad).not.toBeNull();
  });
});

describe("3x-ui panels", () => {
  const tokyo = panel({ name: "tokyo-panel" });
  const failing = panel({ name: "osaka-panel", last_sync_ok: false, last_sync_error: "PANEL_UNREACHABLE", last_sync_at: "2026-12-02T20:00:00Z" });
  const off = panel({ name: "old-panel", enabled: false });
  const fresh = panel({ name: "new-panel", last_sync_ok: null, last_sync_at: null, xui_version: "" });
  const routes = { "GET /panels": () => list([tokyo, failing, off, fresh]) };
  const row = (name: string) => screen.getByText(name).closest("tr")!;

  it("has the loading, error, empty and no-access states", async () => {
    let failingServer = true;
    fakeServer({ "GET /panels": () => (failingServer ? apiError("SERVICE_UNAVAILABLE", 503) : list([])) });
    const view = renderPage(<PanelsPage />, { session: admin });
    expect(screen.getByRole("status", { name: "Loading…" })).toBeInTheDocument();
    expect(await screen.findByRole("alert")).toHaveTextContent("The service is temporarily unavailable.");
    failingServer = false;
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("heading", { name: "No panels yet" })).toBeInTheDocument();
    expect(screen.getByText(/Without a panel, nodes and credentials can still be added by hand\./)).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Register panel" })).toHaveLength(2);
    view.unmount();
    fakeServer({ "GET /panels": () => apiError("PERMISSION_DENIED", 403) });
    renderPage(<PanelsPage />, { session: admin });
    expect(await screen.findByRole("heading", { name: "You don't have access to this page" })).toBeInTheDocument();
  });

  it("says that it only reads, and shows for each panel when it was last read and whether that fails now", async () => {
    fakeServer(routes);
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    expect(screen.getByText(/The platform only reads from a panel.*It never creates, changes, disables or deletes anything there\./)).toBeInTheDocument();
    expect(within(row("tokyo-panel")).getByText("Up to date")).toBeInTheDocument();
    expect(row("tokyo-panel")).toHaveTextContent("2026");
    expect(row("tokyo-panel")).toHaveTextContent("3.12.0");
    // A failing panel says why, and how old its data is.
    expect(within(row("osaka-panel")).getByText("Failing")).toBeInTheDocument();
    expect(row("osaka-panel")).toHaveTextContent("The panel cannot be reached.");
    expect(row("osaka-panel")).toHaveTextContent(/Data as of .*2026/);
    expect(within(row("old-panel")).getByText("Switched off")).toBeInTheDocument();
    expect(within(row("new-panel")).getByText("Not yet synchronised")).toBeInTheDocument();
    // A panel that is switched off is not synchronised by hand either.
    expect(within(row("old-panel")).getByRole("button", { name: "Sync now: old-panel" })).toBeDisabled();
    // No token is anywhere on the page.
    expect(document.body.textContent).not.toMatch(/token/i);
  });

  it("registers a panel after confirming identity, without clicking again, and does not keep the token on the page", async () => {
    const server = fakeServer({ ...routes, ...guarded("POST /panels", (body) => ({ status: 201, body: panel(body as object) })) });
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    await ue.click(screen.getByRole("button", { name: "Register panel" }));
    const form = screen.getByRole("dialog", { name: "Register panel" });
    const save = within(form).getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    await ue.type(within(form).getByLabelText("Name"), "seoul-panel");
    await ue.type(within(form).getByLabelText("Panel address"), "http://panel.example.test:2053/s3cret");
    expect(within(form).getByText("Use an HTTPS address. Plain HTTP is accepted only for a panel on this same machine.")).toBeInTheDocument();
    await ue.clear(within(form).getByLabelText("Panel address"));
    await ue.type(within(form).getByLabelText("Panel address"), "https://panel.example.test:2053/s3cret");
    const token = within(form).getByLabelText("API token");
    expect(token).toHaveAttribute("type", "password");
    expect(token).toHaveAttribute("autocomplete", "new-password");
    await ue.type(token, "tok-ABC-123");
    await ue.type(within(form).getByLabelText("Address clients connect to"), "kr.example.test");
    expect(save).toBeEnabled();
    await ue.click(save);
    await reauth(ue);
    expect(await screen.findByText("The panel was registered and is being synchronised.")).toBeInTheDocument();
    const posts = server.calls.filter((c) => c.key === "POST /panels");
    // Asked once, refused for want of the confirmation, and sent again by itself with the same body.
    expect(posts).toHaveLength(2);
    expect(posts[1]!.body).toEqual({ name: "seoul-panel", base_url: "https://panel.example.test:2053/s3cret", token: "tok-ABC-123", server_address: "kr.example.test", note: "" });
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(document.body.innerHTML).not.toContain("tok-ABC-123");
    // Opening the form again starts empty.
    await ue.click(screen.getByRole("button", { name: "Register panel" }));
    expect(within(screen.getByRole("dialog", { name: "Register panel" })).getByLabelText("API token")).toHaveValue("");
  });

  it("says what is wrong with a panel that cannot be registered, and keeps the form", async () => {
    const answers = [apiError("PANEL_UNREACHABLE", 502), apiError("PANEL_REJECTED", 502), apiError("PANEL_UNSUPPORTED", 409)];
    fakeServer({ ...routes, "POST /panels": () => answers.shift()! });
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    await ue.click(screen.getByRole("button", { name: "Register panel" }));
    const form = screen.getByRole("dialog", { name: "Register panel" });
    await ue.type(within(form).getByLabelText("Name"), "seoul-panel");
    await ue.type(within(form).getByLabelText("Panel address"), "https://panel.example.test/x");
    await ue.type(within(form).getByLabelText("API token"), "tok");
    await ue.type(within(form).getByLabelText("Address clients connect to"), "kr.example.test");
    for (const message of ["The panel cannot be reached. Check the address and that the panel is running.", "The panel refused the token.", "This version of 3x-ui is not supported. Version 3.12 is."]) {
      await ue.click(within(form).getByRole("button", { name: "Save" }));
      expect(await within(form).findByText(message)).toBeInTheDocument();
      expect(within(form).getByLabelText("Name")).toHaveValue("seoul-panel");
      expect(within(form).getByLabelText("API token")).toHaveValue("tok");
    }
  });

  it("edits a panel: the address and the token are sent only when they were changed", async () => {
    const server = fakeServer({ ...routes, [`PATCH /panels/${tokyo.id}`]: () => ({ body: tokyo }) });
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    const edit = async (change: (form: HTMLElement) => Promise<void>) => {
      await ue.click(screen.getByRole("button", { name: "Edit tokyo-panel" }));
      const form = screen.getByRole("dialog", { name: "Edit panel" });
      expect(within(form).getByLabelText("New API token")).toHaveValue("");
      await change(form);
      await ue.click(within(form).getByRole("button", { name: "Save" }));
      await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    };
    await edit(async (form) => ue.type(within(form).getByLabelText("Note"), "moved"));
    await edit(async (form) => {
      await ue.type(within(form).getByLabelText("New API token"), "tok-NEW");
      await ue.type(within(form).getByLabelText("Panel address"), "2");
    });
    const bodies = server.calls.filter((c) => c.key === `PATCH /panels/${tokyo.id}`).map((c) => c.body);
    expect(bodies[0]).toEqual({ version: 1, name: "tokyo-panel", server_address: "jp.example.test", note: "moved" });
    expect(bodies[1]).toEqual({ version: 1, name: "tokyo-panel", server_address: "jp.example.test", note: "", base_url: `${tokyo.base_url}2`, token: "tok-NEW" });
  });

  it("synchronises now and shows what was found, or why it could not be read", async () => {
    const answers = [result(), result({ ok: false, error: "PANEL_REJECTED", inbounds: 0, inbounds_skipped: 0, credentials_added: 0, credentials_updated: 0, allocations_released: 0 })];
    const server = fakeServer({ ...routes, [`POST /panels/${tokyo.id}/sync`]: () => ({ body: answers.shift() }) });
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    await ue.click(screen.getByRole("button", { name: "Sync now: tokyo-panel" }));
    let dialog = await screen.findByRole("dialog", { name: "Synchronisation of tokyo-panel" });
    expect(within(dialog).getByRole("status")).toHaveTextContent("2 inbounds are nodes (1 skipped). Credentials: 3 new, 1 changed, 0 no longer on the panel. 2 reclaimed allocations were released.");
    await ue.click(within(dialog).getByRole("button", { name: "Done" }));
    await ue.click(screen.getByRole("button", { name: "Sync now: tokyo-panel" }));
    dialog = await screen.findByRole("dialog", { name: "Synchronisation of tokyo-panel" });
    expect(within(dialog).getByRole("alert")).toHaveTextContent("The panel could not be read, and nothing was changed. The panel refused the token.");
    // The list is asked for again each time, so the state shown is current.
    expect(server.keys().filter((k) => k === "GET /panels").length).toBeGreaterThanOrEqual(3);
  });

  it("switches a panel off and on with its version, saying what switching off means", async () => {
    const server = fakeServer({ ...routes, [`PATCH /panels/${tokyo.id}`]: () => ({ body: tokyo }), [`PATCH /panels/${off.id}`]: () => ({ body: off }) });
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    await ue.click(screen.getByRole("button", { name: "Disable tokyo-panel" }));
    const dialog = screen.getByRole("dialog", { name: "Stop synchronising tokyo-panel?" });
    expect(dialog).toHaveTextContent("Reclaimed allocations on it then have to be released by an admin's statement.");
    expect(server.keys()).not.toContain(`PATCH /panels/${tokyo.id}`);
    await ue.click(within(dialog).getByRole("button", { name: "Disable" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    await ue.click(screen.getByRole("button", { name: "Enable old-panel" }));
    await ue.click(within(screen.getByRole("dialog", { name: "Synchronise old-panel again?" })).getByRole("button", { name: "Enable" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(server.calls.find((c) => c.key === `PATCH /panels/${tokyo.id}`)!.body).toEqual({ version: 1, enabled: false });
    expect(server.calls.find((c) => c.key === `PATCH /panels/${off.id}`)!.body).toEqual({ version: 1, enabled: true });
  });

  it("deletes only with the name typed and identity confirmed, and says why a panel in use stays", async () => {
    const server = fakeServer({ ...routes, ...guarded(`DELETE /panels/${tokyo.id}`, () => apiError("RESOURCE_IN_USE", 409)) });
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    await ue.click(screen.getByRole("button", { name: "Delete tokyo-panel" }));
    const dialog = screen.getByRole("dialog", { name: "Delete tokyo-panel?" });
    expect(dialog).toHaveTextContent("Nothing is changed on the panel itself.");
    const confirm = within(dialog).getByRole("button", { name: "Delete" });
    expect(confirm).toBeDisabled();
    await ue.type(within(dialog).getByLabelText("Type the panel's name to confirm"), "tokyo-panel");
    await ue.click(confirm);
    await reauth(ue);
    expect(await screen.findByText("This is still in use and can't be removed.")).toBeInTheDocument();
    expect(server.keys().filter((k) => k === `DELETE /panels/${tokyo.id}`)).toHaveLength(2);
  });

  it("is read-only for a role that may not change panels", async () => {
    fakeServer(routes);
    renderPage(<PanelsPage />, { session: viewer });
    await screen.findByRole("table", { name: "3x-ui panels" });
    for (const name of ["Register panel", "Sync now: tokyo-panel", "Edit tokyo-panel", "Disable tokyo-panel", "Delete tokyo-panel", "Enable old-panel"]) {
      expect(screen.getByRole("button", { name }), name).toBeDisabled();
      expect(screen.getByRole("button", { name }), name).toHaveAccessibleDescription(READ_ONLY);
    }
  });
});
