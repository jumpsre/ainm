import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it } from "vitest";
import type { Schemas } from "../../api/client";
import { useToastStore } from "../../components/ui";
import { useLangStore } from "../../i18n";
import { panel } from "../../test/data";
import { renderPage } from "../../test/render";
import { apiError, fakeServer, session } from "../../test/server";
import { hostChanged, PanelsPage, panelUrlProblem } from "./PanelsPage";
import { expectUnusable, rowAction } from "../../test/actions";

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
  skipped: [{ inbound_id: 7, remark: "socks-in", protocol: "socks", reason: "protocol_not_per_client" }],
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

describe("moving a panel to another host", () => {
  it("is another scheme, host or port; a new path on the same host is not", () => {
    const at = "https://panel.example.test:2053/secret";
    for (const other of ["https://evil.example.test:2053/secret", "https://panel.example.test:2054/secret", "http://panel.example.test:2053/secret", "https://sub.panel.example.test:2053/secret"]) expect(hostChanged(at, other), other).toBe(true);
    for (const same of ["https://panel.example.test:2053/other-path", "https://PANEL.example.test:2053/secret", " https://panel.example.test:2053/secret/ "]) expect(hostChanged(at, same), same).toBe(false);
    // The default port is the same port, written or not.
    expect(hostChanged("https://panel.example.test/x", "https://panel.example.test:443/y")).toBe(false);
    // An address that is not one yet is left to the address check.
    expect(hostChanged(at, "panel.example")).toBe(false);
  });
});

describe("3x-ui panels", () => {
  const tokyo = panel({ name: "tokyo-panel" });
  const failing = panel({ name: "osaka-panel", last_sync_ok: false, last_sync_error: "PANEL_UNREACHABLE", last_sync_at: "2026-12-02T20:00:00Z" });
  const off = panel({ name: "old-panel", enabled: false, last_sync_at: "2026-11-30T09:00:00Z" });
  const fresh = panel({ name: "new-panel", last_sync_ok: null, last_sync_at: null, xui_version: "" });
  const broken = panel({ name: "kyoto-panel", last_sync_ok: false, last_sync_error: "PANEL_BAD_RESPONSE", last_sync_at: null });
  const skipping = panel({
    name: "nara-panel",
    last_sync_skipped: [
      { inbound_id: 3, remark: "socks-in", protocol: "socks", reason: "protocol_not_per_client" },
      { inbound_id: 4, remark: "xhttp-in", protocol: "vless", reason: "transport_unsupported" },
      { inbound_id: 5, remark: "", protocol: "vmess", reason: "clients_malformed" },
    ],
  });
  const routes = { "GET /panels": () => list([tokyo, failing, off, fresh, broken, skipping]) };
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
    // Whether a panel is switched on is its own column (and, on a phone, a badge by its name); the sync column says only how syncing went.
    const status = (name: string) => within(row(name)).getAllByText(/^(Enabled|Disabled)$/).find((e) => e.closest("td")!.classList.contains("md:table-cell"))!;
    expect(status("old-panel")).toHaveTextContent("Disabled");
    expect(status("tokyo-panel")).toHaveTextContent("Enabled");
    // A panel that is switched off still says how old its data is.
    expect(row("old-panel")).toHaveTextContent(/Data as of .*2026/);
    expect(within(row("new-panel")).getByText("Not yet synchronised")).toBeInTheDocument();
    // One that never succeeded says so, rather than showing an empty date.
    expect(row("kyoto-panel")).toHaveTextContent("Never synchronised successfully");
    expect(row("kyoto-panel")).toHaveTextContent("The panel's answer is not in the format of the 3x-ui API. Check that the address is that of a 3x-ui panel.");
    expect(row("kyoto-panel")).not.toHaveTextContent("—");
    // A panel that is switched off is not synchronised by hand: it offers no Sync now, and editing comes first.
    expect(screen.queryByRole("button", { name: "Sync now: old-panel" })).not.toBeInTheDocument();
    expect(within(row("old-panel")).getByRole("button", { name: "Edit old-panel" })).toBeInTheDocument();
    expect(within(row("tokyo-panel")).getByRole("button", { name: "Sync now: tokyo-panel" })).toBeEnabled();
    // No token is anywhere on the page.
    expect(document.body.textContent).not.toMatch(/token/i);
  });

  it("while one panel synchronises from this page, says so on the others' Sync now", async () => {
    let finish: () => void = () => undefined;
    fakeServer({
      ...routes,
      [`POST /panels/${tokyo.id}/sync`]: () =>
        new Promise((resolve) => {
          finish = () => resolve({ body: result() });
        }),
    });
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    await ue.click(within(row("tokyo-panel")).getByRole("button", { name: "Sync now: tokyo-panel" }));
    const other = within(row("osaka-panel")).getByRole("button", { name: "Sync now: osaka-panel" });
    expect(other).toBeDisabled();
    expect(other).toHaveAccessibleDescription("Another synchronisation is under way.");
    expect(within(row("tokyo-panel")).getByRole("button", { name: "Sync now: tokyo-panel" })).toBeDisabled();
    finish();
    // Once it is done, its result is shown and the others can be synchronised again.
    await ue.click(await screen.findByRole("button", { name: "Close" }));
    await waitFor(() => expect(within(row("osaka-panel")).getByRole("button", { name: "Sync now: osaka-panel" })).toBeEnabled());
  });

  it("warns where the panel's token can do everything on it, and only there", async () => {
    const old = panel({ name: "legacy-panel", xui_version: "3.4.2", token_full_access: true });
    fakeServer({ "GET /panels": () => list([tokyo, old]) });
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    expect(within(row("legacy-panel")).getByText("Full-access token")).toBeInTheDocument();
    expect(within(row("tokyo-panel")).queryByText("Full-access token")).not.toBeInTheDocument();
    // What it means is said once, above the table, not in every row.
    const BODY = "The token of this 3x-ui version can do everything on the panel. The platform only reads, but keep the token safe; upgrading to 3.12 allows a token that can do less.";
    expect(screen.getAllByText(BODY)).toHaveLength(1);
    const notice = screen.getByRole("status");
    expect(notice).toHaveTextContent("Panels with a full-access token: 1");
    expect(notice).toHaveTextContent(BODY);
    expect(row("legacy-panel")).not.toHaveTextContent("can do everything");
  });

  it("says which token to use on each version, when registering and when editing", async () => {
    fakeServer(routes);
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    const VERSIONS = "On 3x-ui 3.12, use a token of the node-sync scope. 3x-ui 3.4 has a single token with full admin rights.";
    await ue.click(screen.getByRole("button", { name: "Register panel" }));
    expect(within(screen.getByRole("dialog", { name: "Register panel" })).getByLabelText("API token")).toHaveAccessibleDescription(expect.stringContaining(VERSIONS));
    await ue.click(within(screen.getByRole("dialog", { name: "Register panel" })).getByRole("button", { name: "Cancel" }));
    await ue.click(await rowAction(ue, "Edit tokyo-panel"));
    const token = within(screen.getByRole("dialog", { name: "Edit panel" })).getByLabelText("New API token");
    expect(token).toHaveAccessibleDescription(expect.stringContaining("Leave empty to keep the current token."));
    expect(token).toHaveAccessibleDescription(expect.stringContaining(VERSIONS));
  });

  it("lists the inbounds the last synchronisation skipped, and why", async () => {
    fakeServer(routes);
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    expect(within(row("tokyo-panel")).queryByText(/inbounds skipped/)).not.toBeInTheDocument();
    await ue.click(within(row("nara-panel")).getByText("Inbounds skipped: 3"));
    const items = within(row("nara-panel")).getAllByRole("listitem").map((li) => li.textContent);
    expect(items).toEqual([
      "socks-in (#3, socks): its protocol has no account per client",
      "xhttp-in (#4, vless): its transport is not supported",
      "— (#5, vmess): a client has invalid data; kept as last synchronised",
    ]);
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
    const answers = [apiError("PANEL_UNREACHABLE", 502), apiError("PANEL_REJECTED", 502), apiError("PANEL_BAD_RESPONSE", 502), apiError("PANEL_UNSUPPORTED", 409)];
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
    for (const message of ["The panel cannot be reached. Check the address and that the panel is running.", "The panel refused the token, or the secret path of the address is wrong.", "The panel's answer is not in the format of the 3x-ui API. Check that the address is that of a 3x-ui panel.", "This version of 3x-ui is not supported. Versions 3.4 and 3.12 are."]) {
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
      await ue.click(await rowAction(ue, "Edit tokyo-panel"));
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

  it("asks for the token again when the address moves to another host, and not for a new path on the same host", async () => {
    const server = fakeServer({ ...routes, [`PATCH /panels/${tokyo.id}`]: () => ({ body: tokyo }) });
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    const HOST_CHANGED = "The address is on another host. Enter that panel's token: the current token is only ever sent to the host it was entered for.";
    await ue.click(await rowAction(ue, "Edit tokyo-panel"));
    let form = screen.getByRole("dialog", { name: "Edit panel" });
    const address = within(form).getByLabelText("Panel address");
    await ue.clear(address);
    await ue.type(address, "https://elsewhere.example.test:2053/secret-path");
    expect(within(form).getByText(HOST_CHANGED)).toBeInTheDocument();
    expect(within(form).getByLabelText("New API token")).toBeRequired();
    expect(within(form).getByRole("button", { name: "Save" })).toBeDisabled();
    await ue.type(within(form).getByLabelText("New API token"), "tok-THERE");
    expect(within(form).queryByText(HOST_CHANGED)).not.toBeInTheDocument();
    await ue.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    // Only the path changes: the stored token is kept.
    await ue.click(await rowAction(ue, "Edit tokyo-panel"));
    form = screen.getByRole("dialog", { name: "Edit panel" });
    await ue.clear(within(form).getByLabelText("Panel address"));
    await ue.type(within(form).getByLabelText("Panel address"), "https://panel.example.test:2053/new-path");
    expect(within(form).queryByText(HOST_CHANGED)).not.toBeInTheDocument();
    expect(within(form).getByLabelText("New API token")).not.toBeRequired();
    await ue.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const bodies = server.calls.filter((c) => c.key === `PATCH /panels/${tokyo.id}`).map((c) => c.body);
    expect(bodies).toEqual([
      { version: 1, name: "tokyo-panel", server_address: "jp.example.test", note: "", base_url: "https://elsewhere.example.test:2053/secret-path", token: "tok-THERE" },
      { version: 1, name: "tokyo-panel", server_address: "jp.example.test", note: "", base_url: "https://panel.example.test:2053/new-path" },
    ]);
  });

  it("shows at the token when the server wants it for the new address, and keeps the form", async () => {
    fakeServer({ ...routes, [`PATCH /panels/${tokyo.id}`]: () => apiError("VALIDATION_FAILED", 400, { field: "token" }) });
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    await ue.click(await rowAction(ue, "Edit tokyo-panel"));
    const form = screen.getByRole("dialog", { name: "Edit panel" });
    // The page sees no other host here (say the server resolves it differently); the server has the last word.
    await ue.clear(within(form).getByLabelText("Panel address"));
    await ue.type(within(form).getByLabelText("Panel address"), "https://panel.example.test:2053/moved");
    await ue.click(within(form).getByRole("button", { name: "Save" }));
    expect(await within(form).findByText("The address is on another host. Enter that panel's token: the current token is only ever sent to the host it was entered for.")).toBeInTheDocument();
    expect(within(form).getByLabelText("Panel address")).toHaveValue("https://panel.example.test:2053/moved");
    expect(within(form).getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("says what is wrong when an edit is refused by the panel, and points at the token when it cannot be read", async () => {
    const answers = [apiError("PANEL_BAD_RESPONSE", 502), apiError("PANEL_TOKEN_UNREADABLE", 502)];
    const server = fakeServer({ ...routes, [`PATCH /panels/${tokyo.id}`]: () => answers.shift() ?? { body: tokyo } });
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    await ue.click(await rowAction(ue, "Edit tokyo-panel"));
    const form = screen.getByRole("dialog", { name: "Edit panel" });
    await ue.clear(within(form).getByLabelText("Panel address"));
    await ue.type(within(form).getByLabelText("Panel address"), "https://panel.example.test:2053/other");
    await ue.click(within(form).getByRole("button", { name: "Save" }));
    const BAD = "The panel's answer is not in the format of the 3x-ui API. Check that the address is that of a 3x-ui panel.";
    expect(await within(form).findByRole("alert")).toHaveTextContent(BAD);
    expect(within(form).getByLabelText("Panel address")).toHaveValue("https://panel.example.test:2053/other");
    // A bad answer is about the address: the token is not asked for.
    expect(within(form).getByRole("button", { name: "Save" })).toBeEnabled();
    await ue.click(within(form).getByRole("button", { name: "Save" }));
    const UNREADABLE = "The stored token can no longer be read by the platform. Enter the panel's token again.";
    // The form says so, and so does the token field; saving waits for a token.
    await waitFor(() => expect(within(form).getAllByRole("alert").map((e) => e.textContent)).toEqual([UNREADABLE, UNREADABLE]));
    expect(within(form).getByLabelText("New API token")).toHaveAccessibleDescription(expect.stringContaining(UNREADABLE));
    expect(within(form).getByRole("button", { name: "Save" })).toBeDisabled();
    await ue.type(within(form).getByLabelText("New API token"), "tok-AGAIN");
    expect(within(form).getByRole("button", { name: "Save" })).toBeEnabled();
    await ue.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(server.calls.filter((c) => c.key === `PATCH /panels/${tokyo.id}`).at(-1)!.body).toMatchObject({ token: "tok-AGAIN" });
  });

  it("says to enter the token again when the platform can no longer read it", async () => {
    fakeServer({ ...routes, [`POST /panels/${tokyo.id}/sync`]: () => ({ body: result({ ok: false, error: "PANEL_TOKEN_UNREADABLE", skipped: [] }) }) });
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    await ue.click(await rowAction(ue, "Sync now: tokyo-panel"));
    const dialog = await screen.findByRole("dialog", { name: "Synchronisation of tokyo-panel" });
    expect(within(dialog).getByRole("alert")).toHaveTextContent("The panel could not be read, and nothing was changed. The stored token can no longer be read by the platform. Enter the panel's token again.");
    expect(within(dialog).queryByText(/inbounds skipped/)).not.toBeInTheDocument();
  });

  it("synchronises now and shows what was found, or why it could not be read", async () => {
    const failed = { inbounds: 0, inbounds_skipped: 0, skipped: [], credentials_added: 0, credentials_updated: 0, allocations_released: 0 };
    const answers = [result(), result({ ok: false, error: "PANEL_REJECTED", ...failed }), result({ ok: false, error: "PANEL_BAD_RESPONSE", ...failed })];
    const server = fakeServer({ ...routes, [`POST /panels/${tokyo.id}/sync`]: () => ({ body: answers.shift() }) });
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    await ue.click(await rowAction(ue, "Sync now: tokyo-panel"));
    let dialog = await screen.findByRole("dialog", { name: "Synchronisation of tokyo-panel" });
    expect(within(dialog).getByRole("status")).toHaveTextContent("Inbounds that are nodes: 2 (skipped: 1). Credentials: 3 new, 1 changed, 0 no longer on the panel. Reclaimed allocations released: 2.");
    // Which were skipped is shown at once.
    expect(within(dialog).getByRole("listitem")).toHaveTextContent("socks-in (#7, socks): its protocol has no account per client");
    await ue.click(within(dialog).getByRole("button", { name: "Done" }));
    await ue.click(await rowAction(ue, "Sync now: tokyo-panel"));
    dialog = await screen.findByRole("dialog", { name: "Synchronisation of tokyo-panel" });
    expect(within(dialog).getByRole("alert")).toHaveTextContent("The panel could not be read, and nothing was changed. The panel refused the token, or the secret path of the address is wrong.");
    await ue.click(within(dialog).getByRole("button", { name: "Done" }));
    await ue.click(await rowAction(ue, "Sync now: tokyo-panel"));
    dialog = await screen.findByRole("dialog", { name: "Synchronisation of tokyo-panel" });
    expect(within(dialog).getByRole("alert")).toHaveTextContent("The panel could not be read, and nothing was changed. The panel's answer is not in the format of the 3x-ui API. Check that the address is that of a 3x-ui panel.");
    // The list is asked for again each time, so the state shown is current.
    expect(server.keys().filter((k) => k === "GET /panels").length).toBeGreaterThanOrEqual(3);
  });

  it("switches a panel off and on with its version, saying what switching off means", async () => {
    const server = fakeServer({ ...routes, [`PATCH /panels/${tokyo.id}`]: () => ({ body: tokyo }), [`PATCH /panels/${off.id}`]: () => ({ body: off }) });
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: admin });
    await screen.findByRole("table", { name: "3x-ui panels" });
    await ue.click(await rowAction(ue, "Disable tokyo-panel"));
    const dialog = screen.getByRole("dialog", { name: "Stop synchronising tokyo-panel?" });
    expect(dialog).toHaveTextContent("Reclaimed allocations on it then have to be released by an admin's statement.");
    expect(server.keys()).not.toContain(`PATCH /panels/${tokyo.id}`);
    await ue.click(within(dialog).getByRole("button", { name: "Disable" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    await ue.click(await rowAction(ue, "Enable old-panel"));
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
    await ue.click(await rowAction(ue, "Delete tokyo-panel"));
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
    const ue = userEvent.setup();
    renderPage(<PanelsPage />, { session: viewer });
    await screen.findByRole("table", { name: "3x-ui panels" });
    for (const name of ["Register panel", "Sync now: tokyo-panel", "Edit old-panel", "Edit tokyo-panel", "Disable tokyo-panel", "Delete tokyo-panel", "Enable old-panel"]) {
      expectUnusable(await rowAction(ue, name), READ_ONLY, name);
    }
  });
});
