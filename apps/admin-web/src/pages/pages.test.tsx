import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useToastStore } from "../components/ui";
import { useLangStore } from "../i18n";
import { allocation, device, summary, user } from "../test/data";
import { renderPage } from "../test/render";
import { apiError, fakeServer, session } from "../test/server";
import { DashboardPage } from "./dashboard/DashboardPage";
import { DevicesPage } from "./devices/DevicesPage";
import { UserDetailPage } from "./users/UserDetailPage";
import { UsersPage } from "./users/UsersPage";
import { expectUnusable, rowAction } from "../test/actions";

const admin = session(["dashboard:read", "user:read", "user:write", "device:read", "device:write", "allocation:read"], ["super_admin"]);
const readOnly = session(["dashboard:read", "user:read", "device:read", "allocation:read"], ["auditor"]);
const READ_ONLY = "Your role can view this but not change it.";

beforeEach(() => {
  useLangStore.setState({ choice: "en" });
  useToastStore.setState({ toasts: [] });
});

describe("operations console", () => {
  it("shows a skeleton, then the counts, the lists and when they were taken", async () => {
    fakeServer({ "GET /dashboard/summary": () => ({ body: summary() }) });
    renderPage(<DashboardPage />, { session: admin });
    expect(screen.getByRole("status", { name: "Loading…" })).toBeInTheDocument();

    const overview = await screen.findByRole("region", { name: "Overview" });
    expect(within(overview).getByText("12")).toBeInTheDocument();
    expect(within(overview).getByText("10 active · 2 disabled")).toBeInTheDocument();
    expect(within(overview).getByText("7")).toBeInTheDocument();
    expect(within(overview).getByText("16")).toBeInTheDocument();
    expect(within(overview).getByText("3 enabled · 1 disabled")).toBeInTheDocument();
    expect(screen.getByText(/^As of /)).toBeInTheDocument();

    // States with no IPs are left out; the others are named.
    expect(screen.getByText("Allocated")).toBeInTheDocument();
    expect(screen.getByText("Abnormal")).toBeInTheDocument();
    expect(screen.queryByText("Disabled")).not.toBeInTheDocument();
    expect(screen.getByText("bob")).toBeInTheDocument();
    expect(screen.getByText("carol")).toBeInTheDocument();
    expect(screen.getByText("Failed")).toBeInTheDocument();
  });

  it("calls out reclaimed allocations that wait for the upstream, and only when there are some", async () => {
    fakeServer({ "GET /dashboard/summary": () => ({ body: summary({ allocations: { active: 9, revoking: 3, revoking_overdue: 0 } }) }) });
    const { unmount } = renderPage(<DashboardPage />, { session: admin });
    expect(await screen.findByRole("heading", { name: "Reclaimed allocations waiting for the credential to be disabled upstream: 3" })).toBeInTheDocument();
    unmount();

    fakeServer({ "GET /dashboard/summary": () => ({ body: summary() }) });
    renderPage(<DashboardPage />, { session: admin });
    await screen.findByRole("region", { name: "Overview" });
    expect(screen.queryByText(/waiting for the credential to be disabled upstream/)).not.toBeInTheDocument();
  });

  it("says so when the lists are empty", async () => {
    fakeServer({ "GET /dashboard/summary": () => ({ body: summary({ expiring: [], recent_logins: [], ips: { total: 0, by_status: {} } }) }) });
    renderPage(<DashboardPage />, { session: admin });
    await screen.findByRole("region", { name: "Overview" });
    expect(screen.getAllByText("Nothing to show.")).toHaveLength(3);
  });

  it("shows the failure with a retry that works, and the no-access page for a 403", async () => {
    let fail = true;
    fakeServer({ "GET /dashboard/summary": () => (fail ? apiError("SERVICE_UNAVAILABLE", 503) : { body: summary() }) });
    const { unmount } = renderPage(<DashboardPage />, { session: admin });
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("The service is temporarily unavailable.");
    expect(alert).toHaveTextContent("Request ID: req-123");
    fail = false;
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("region", { name: "Overview" })).toBeInTheDocument();
    unmount();

    fakeServer({ "GET /dashboard/summary": () => apiError("PERMISSION_DENIED", 403) });
    renderPage(<DashboardPage />, { session: admin });
    expect(await screen.findByRole("heading", { name: "You don't have access to this page" })).toBeInTheDocument();
  });
});

describe("users", () => {
  const rows = [user({ username: "ada" }), user({ username: "bob", status: "disabled", display_name: "" }), user({ username: "carol", expired: true })];

  it("lists users with their state, and links each to its page", async () => {
    fakeServer({ "GET /users": () => ({ body: { items: rows, next_cursor: null } }) });
    renderPage(<UsersPage />, { session: admin, path: "/users" });
    const table = await screen.findByRole("table", { name: "Users" });
    expect(within(table).getAllByRole("row")).toHaveLength(4);
    expect(within(table).getByRole("link", { name: "ada" })).toHaveAttribute("href", `/users/${rows[0]!.id}`);
    expect(within(table).getByText("Active")).toBeInTheDocument();
    expect(within(table).getByText("Disabled")).toBeInTheDocument();
    expect(within(table).getByText("Expired")).toBeInTheDocument();
    expect(within(table).getAllByText("10.0 GB")).toHaveLength(3);
    expect(screen.getByRole("button", { name: "Previous" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Next" })).toBeDisabled();
  });

  it("sends the search and the state filter, and pages with the server's cursor", async () => {
    const server = fakeServer({
      "GET /users": (_b, { url }) => {
        const cursor = url.searchParams.get("cursor");
        return { body: cursor === "c2" ? { items: [user({ username: "page-two" })], next_cursor: null } : { items: [user({ username: "page-one" })], next_cursor: "c2" } };
      },
    });
    const ue = userEvent.setup();
    renderPage(<UsersPage />, { session: admin, path: "/users" });
    await screen.findByRole("link", { name: "page-one" });

    await ue.click(screen.getByRole("button", { name: "Next" }));
    expect(await screen.findByRole("link", { name: "page-two" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Next" })).toBeDisabled();
    await ue.click(screen.getByRole("button", { name: "Previous" }));
    expect(await screen.findByRole("link", { name: "page-one" })).toBeInTheDocument();

    await ue.selectOptions(screen.getByLabelText("Status"), "disabled");
    await ue.type(screen.getByLabelText("Search"), "ad");
    await waitFor(() => {
      const last = new URL(String((fetch as unknown as ReturnType<typeof vi.fn>).mock.lastCall![0]), "http://x");
      expect(last.searchParams.get("q")).toBe("ad");
      expect(last.searchParams.get("status")).toBe("disabled");
      // A changed filter starts from the first page again.
      expect(last.searchParams.get("cursor")).toBeNull();
    });
    expect(server.keys().every((k) => k === "GET /users")).toBe(true);
  });

  it("offers the first action when there are no users, and says nothing matches when a filter finds none", async () => {
    fakeServer({ "GET /users": () => ({ body: { items: [], next_cursor: null } }) });
    const ue = userEvent.setup();
    renderPage(<UsersPage />, { session: admin, path: "/users" });
    expect(await screen.findByRole("heading", { name: "No users yet" })).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Create user" })).toHaveLength(2);
    await ue.type(screen.getByLabelText("Search"), "zz");
    expect(await screen.findByRole("heading", { name: "Nothing matches" })).toBeInTheDocument();
  });

  it("creates a user and shows the initial password once", async () => {
    const created = user({ username: "dave" });
    const server = fakeServer({
      "GET /users": () => ({ body: { items: [], next_cursor: null } }),
      "POST /users": () => ({ status: 201, body: { user: created, initial_password: "Init-Pass-9482" } }),
    });
    const writeText = vi.fn(async () => {});
    const ue = userEvent.setup();
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    renderPage(<UsersPage />, { session: admin, path: "/users" });
    await screen.findByRole("heading", { name: "No users yet" });
    await ue.click(screen.getAllByRole("button", { name: "Create user" })[0]!);

    const dialog = screen.getByRole("dialog", { name: "Create user" });
    const save = within(dialog).getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    await ue.type(within(dialog).getByLabelText("Username"), "Dave!");
    expect(within(dialog).getByText("That username is not valid.")).toBeInTheDocument();
    expect(save).toBeDisabled();
    await ue.clear(within(dialog).getByLabelText("Username"));
    await ue.type(within(dialog).getByLabelText("Username"), "dave");
    await ue.type(within(dialog).getByLabelText("Display name"), "Dave");
    await ue.type(within(dialog).getByLabelText("Expires"), "2027-01-31");
    await ue.clear(within(dialog).getByLabelText("Device limit"));
    await ue.type(within(dialog).getByLabelText("Device limit"), "5");
    await ue.type(within(dialog).getByLabelText("Traffic quota (GB)"), "1.5");
    await ue.click(save);

    const secret = await screen.findByTestId("one-time-secret");
    expect(secret).toHaveTextContent("Init-Pass-9482");
    expect(screen.getByText("Give this password to dave. They must change it when they first sign in.")).toBeInTheDocument();
    const post = server.calls.find((c) => c.key === "POST /users")!;
    expect(post.body).toEqual({ username: "dave", email: null, display_name: "Dave", expires_at: "2027-01-31T23:59:59Z", device_limit: 5, traffic_quota_bytes: 1610612736, note: "" });
    expect(post.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f-]{36}$/);
    expect(post.headers.get("X-CSRF-Token")).toBe("csrf-abc");

    // The password can be copied, and the dialog closes only from its own button.
    await ue.click(screen.getByRole("button", { name: "Copy" }));
    expect(writeText).toHaveBeenCalledWith("Init-Pass-9482");
    expect(screen.getByRole("button", { name: "Copied" })).toBeInTheDocument();
    await ue.keyboard("{Escape}");
    fireEvent.mouseDown(screen.getByTestId("dialog-veil"));
    expect(screen.getByTestId("one-time-secret")).toHaveTextContent("Init-Pass-9482");
    expect(screen.queryByRole("button", { name: "Close" })).not.toBeInTheDocument();

    await ue.click(screen.getByRole("button", { name: "I have saved it" }));
    expect(screen.queryByText("Init-Pass-9482")).not.toBeInTheDocument();
    expect(screen.queryByTestId("one-time-secret")).not.toBeInTheDocument();
  });

  it("retries with the same idempotency key, and uses a new one for the next user", async () => {
    let attempt = 0;
    const server = fakeServer({
      "GET /users": () => ({ body: { items: [], next_cursor: null } }),
      "POST /users": () => {
        // The first response is lost on the way back.
        if (++attempt === 1) throw new TypeError("network down");
        return { status: 201, body: { user: user({ username: "dave" }), initial_password: "Init-Pass-9482" } };
      },
    });
    const ue = userEvent.setup();
    renderPage(<UsersPage />, { session: admin, path: "/users" });
    await screen.findByRole("heading", { name: "No users yet" });
    const openForm = async () => ue.click(screen.getAllByRole("button", { name: "Create user" })[0]!);
    await openForm();
    let dialog = screen.getByRole("dialog", { name: "Create user" });
    await ue.type(within(dialog).getByLabelText("Username"), "dave");
    await ue.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Can't reach the server. Check your connection.");
    await ue.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(await screen.findByTestId("one-time-secret")).toHaveTextContent("Init-Pass-9482");
    await ue.click(screen.getByRole("button", { name: "I have saved it" }));

    await openForm();
    dialog = screen.getByRole("dialog", { name: "Create user" });
    await ue.type(within(dialog).getByLabelText("Username"), "erin");
    await ue.click(within(dialog).getByRole("button", { name: "Save" }));
    await screen.findByTestId("one-time-secret");
    const keys = server.calls.filter((c) => c.key === "POST /users").map((c) => c.headers.get("Idempotency-Key"));
    expect(keys).toHaveLength(3);
    expect(keys[0]).toBe(keys[1]);
    expect(keys[2]).not.toBe(keys[0]);
  });

  it("when the server says this request already created the user, takes the admin to that user to reset the password", async () => {
    const existing = user({ username: "dave" });
    fakeServer({
      "GET /users": () => ({ body: { items: [], next_cursor: null } }),
      "POST /users": () => ({ status: 409, body: { error: { code: "ALREADY_EXISTS", message: "replay", request_id: "req-1", details: { user_id: existing.id } } } }),
    });
    const ue = userEvent.setup();
    renderPage(<UsersPage />, { session: admin, path: "/users" });
    await screen.findByRole("heading", { name: "No users yet" });
    await ue.click(screen.getAllByRole("button", { name: "Create user" })[0]!);
    const dialog = screen.getByRole("dialog", { name: "Create user" });
    await ue.type(within(dialog).getByLabelText("Username"), "dave");
    await ue.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(await screen.findByText("This user was already created by your earlier attempt. The initial password cannot be shown again: reset the password to get a new one.")).toBeInTheDocument();
    // The route of that user is opened (another page in this test), and no password is shown.
    expect(await screen.findByText("other page")).toBeInTheDocument();
    expect(screen.queryByTestId("one-time-secret")).not.toBeInTheDocument();
  });

  it("uses a new idempotency key once the admin has changed what is sent", async () => {
    let attempt = 0;
    const server = fakeServer({
      "GET /users": () => ({ body: { items: [], next_cursor: null } }),
      "POST /users": () => (++attempt === 1 ? apiError("ALREADY_EXISTS", 409) : { status: 201, body: { user: user({ username: "dave2" }), initial_password: "Init-Pass-9482" } }),
    });
    const ue = userEvent.setup();
    renderPage(<UsersPage />, { session: admin, path: "/users" });
    await screen.findByRole("heading", { name: "No users yet" });
    await ue.click(screen.getAllByRole("button", { name: "Create user" })[0]!);
    const dialog = screen.getByRole("dialog", { name: "Create user" });
    await ue.type(within(dialog).getByLabelText("Username"), "dave");
    await ue.click(within(dialog).getByRole("button", { name: "Save" }));
    await within(dialog).findByRole("alert");
    await ue.type(within(dialog).getByLabelText("Username"), "2");
    await ue.click(within(dialog).getByRole("button", { name: "Save" }));
    await screen.findByTestId("one-time-secret");
    const keys = server.calls.filter((c) => c.key === "POST /users").map((c) => c.headers.get("Idempotency-Key"));
    expect(keys).toHaveLength(2);
    expect(keys[1]).not.toBe(keys[0]);
  });

  it("keeps the form open and says why when creating fails", async () => {
    fakeServer({
      "GET /users": () => ({ body: { items: [], next_cursor: null } }),
      "POST /users": () => apiError("ALREADY_EXISTS", 409),
    });
    const ue = userEvent.setup();
    renderPage(<UsersPage />, { session: admin, path: "/users" });
    await screen.findByRole("heading", { name: "No users yet" });
    await ue.click(screen.getAllByRole("button", { name: "Create user" })[0]!);
    const dialog = screen.getByRole("dialog", { name: "Create user" });
    await ue.type(within(dialog).getByLabelText("Username"), "dave");
    await ue.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("An item with these details already exists.");
    expect(within(dialog).getByLabelText("Username")).toHaveValue("dave");
  });

  it("disables creating for a read-only role, with the reason", async () => {
    fakeServer({ "GET /users": () => ({ body: { items: rows, next_cursor: null } }) });
    renderPage(<UsersPage />, { session: readOnly, path: "/users" });
    await screen.findByRole("table", { name: "Users" });
    const create = screen.getByRole("button", { name: "Create user" });
    expect(create).toBeDisabled();
    expect(create).toHaveAccessibleDescription(READ_ONLY);
  });

  it("shows a skeleton while loading, the error state on failure and the no-access page for a 403", async () => {
    fakeServer({ "GET /users": () => apiError("INTERNAL", 500) });
    const { unmount } = renderPage(<UsersPage />, { session: admin, path: "/users" });
    expect(screen.getByRole("status", { name: "Loading…" })).toBeInTheDocument();
    expect(await screen.findByRole("alert")).toHaveTextContent("The server ran into a problem.");
    unmount();
    fakeServer({ "GET /users": () => apiError("PERMISSION_DENIED", 403) });
    renderPage(<UsersPage />, { session: admin, path: "/users" });
    expect(await screen.findByRole("heading", { name: "You don't have access to this page" })).toBeInTheDocument();
  });
});

describe("user detail", () => {
  const ada = user({ username: "ada", note: "VIP" });
  const base = {
    [`GET /users/${ada.id}`]: () => ({ body: ada }),
    [`GET /users/${ada.id}/allocations`]: () => ({ body: { items: [allocation(), allocation({ ip_address: "203.0.113.31", status: "revoking", is_default: false })] } }),
    [`GET /users/${ada.id}/devices`]: () => ({ body: { items: [device()] } }),
  };
  const open = (s = admin) => renderPage(<UserDetailPage />, { session: s, path: "/users/:id", route: `/users/${ada.id}` });

  it("shows the user's details and loads allocations and devices from their tabs", async () => {
    fakeServer(base);
    const ue = userEvent.setup();
    open();
    expect(await screen.findByRole("heading", { name: "ada" })).toBeInTheDocument();
    expect(screen.getByText("Ada Lovelace")).toBeInTheDocument();
    expect(screen.getByText("ada@example.test")).toBeInTheDocument();
    expect(screen.getByText("1 / 3")).toBeInTheDocument();
    expect(screen.getByText("VIP")).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Overview" })).toHaveAttribute("aria-selected", "true");

    await ue.click(screen.getByRole("tab", { name: "IP allocations" }));
    const allocations = await screen.findByRole("table", { name: "IP allocations" });
    expect(within(allocations).getByText("203.0.113.10")).toBeInTheDocument();
    expect(within(allocations).getByText("In effect")).toBeInTheDocument();
    expect(within(allocations).getByText("Waiting for upstream")).toBeInTheDocument();

    await ue.click(screen.getByRole("tab", { name: "Devices" }));
    const devices = await screen.findByRole("table", { name: "Devices" });
    expect(within(devices).getByText("Ada's laptop")).toBeInTheDocument();
    expect(within(devices).getByText("Online")).toBeInTheDocument();
  });

  it("disables a user only with a reason and the username typed, and sends the reason", async () => {
    const server = fakeServer({ ...base, [`POST /users/${ada.id}/disable`]: () => ({ body: { ...ada, status: "disabled" } }) });
    const ue = userEvent.setup();
    open();
    await screen.findByRole("heading", { name: "ada" });
    // Hard to undo: in the More menu (docs/design/10-ui-ux.md 4.3).
    await ue.click(await rowAction(ue, "Disable user"));
    const dialog = screen.getByRole("dialog", { name: "Disable ada?" });
    const confirm = within(dialog).getByRole("button", { name: "Disable user" });
    expect(confirm).toBeDisabled();
    await ue.type(within(dialog).getByLabelText("Reason (kept in the audit log)"), "left the team");
    expect(confirm).toBeDisabled();
    await ue.type(within(dialog).getByLabelText("Type the username to confirm"), "ada");
    expect(confirm).toBeEnabled();
    await ue.click(confirm);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(server.calls.find((c) => c.key === `POST /users/${ada.id}/disable`)?.body).toEqual({ reason: "left the team" });
  });

  it("offers Enable for a disabled user and shows why it was disabled", async () => {
    const off = { ...ada, status: "disabled" as const, disabled_reason: "left the team" };
    const server = fakeServer({ ...base, [`GET /users/${ada.id}`]: () => ({ body: off }), [`POST /users/${ada.id}/enable`]: () => ({ body: ada }) });
    const ue = userEvent.setup();
    open();
    expect(await screen.findByText("left the team")).toBeInTheDocument();
    // The header has Edit and Enable; More holds the rest, and no Disable for a user who already is.
    const header = screen.getByRole("heading", { name: "ada" }).parentElement!;
    expect(within(header).getAllByRole("button").map((b) => b.getAttribute("aria-label") ?? b.textContent)).toEqual(["Edit", "Enable", "More actions: ada"]);
    await ue.click(within(header).getByRole("button", { name: "More actions: ada" }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Reset password", "Sign out everywhere"]);
    await ue.keyboard("{Escape}");
    await ue.click(screen.getByRole("button", { name: "Enable" }));
    expect(await screen.findByText("The user is enabled.")).toBeInTheDocument();
    expect(server.keys()).toContain(`POST /users/${ada.id}/enable`);
  });

  it("resets the password after a confirmation and shows the new one once", async () => {
    fakeServer({ ...base, [`POST /users/${ada.id}/reset-password`]: () => ({ body: { initial_password: "New-Pass-1177" } }) });
    const ue = userEvent.setup();
    open();
    await screen.findByRole("heading", { name: "ada" });
    await ue.click(await rowAction(ue, "Reset password"));
    const dialog = screen.getByRole("dialog", { name: "Reset the password of ada?" });
    expect(screen.queryByText("New-Pass-1177")).not.toBeInTheDocument();
    await ue.click(within(dialog).getByRole("button", { name: "Reset password" }));
    expect(await screen.findByTestId("one-time-secret")).toHaveTextContent("New-Pass-1177");
    await ue.click(screen.getByRole("button", { name: "I have saved it" }));
    expect(screen.queryByText("New-Pass-1177")).not.toBeInTheDocument();
  });

  it("signs the user out everywhere after a confirmation", async () => {
    const server = fakeServer({ ...base, [`POST /users/${ada.id}/force-logout`]: () => ({ status: 204 }) });
    const ue = userEvent.setup();
    open();
    await screen.findByRole("heading", { name: "ada" });
    await ue.click(await rowAction(ue, "Sign out everywhere"));
    expect(server.keys()).not.toContain(`POST /users/${ada.id}/force-logout`);
    await ue.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Sign out everywhere" }));
    expect(await screen.findByText("The user's sessions were ended.")).toBeInTheDocument();
  });

  it("saves against the version the form was filled from, and after a conflict only once the latest is loaded", async () => {
    let current = ada;
    let conflicts = 0;
    const server = fakeServer({
      ...base,
      [`GET /users/${ada.id}`]: () => ({ body: current }),
      [`PATCH /users/${ada.id}`]: (body) => {
        const sent = body as { version: number; display_name: string };
        if (sent.version !== current.version || conflicts === 0) {
          conflicts++;
          // Someone else saved first: another field changed too.
          current = { ...ada, version: 5, display_name: "Changed by someone else", device_limit: 9 };
          return apiError("VERSION_CONFLICT", 409);
        }
        current = { ...current, version: 6, display_name: sent.display_name };
        return { body: current };
      },
    });
    const ue = userEvent.setup();
    open();
    await ue.click(await screen.findByRole("button", { name: "Edit" }));
    const dialog = screen.getByRole("dialog", { name: "Edit user" });
    expect(within(dialog).queryByLabelText("Username")).not.toBeInTheDocument();
    const name = within(dialog).getByLabelText("Display name");
    expect(name).toHaveValue("Ada Lovelace");
    await ue.clear(name);
    await ue.type(name, "Ada L.");
    const save = within(dialog).getByRole("button", { name: "Save" });
    await ue.click(save);

    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Someone else changed this while you were editing. Load the latest before saving again.");
    const patches = () => server.calls.filter((c) => c.key === `PATCH /users/${ada.id}`);
    expect(patches()).toHaveLength(1);
    expect(patches()[0]!.body).toMatchObject({ version: 4, display_name: "Ada L.", device_limit: 3 });
    // Behind the dialog the page already shows what the server has now...
    expect(await screen.findByText("Changed by someone else")).toBeInTheDocument();
    // ...but the stale form cannot be sent with the new version: saving is off
    // until the latest values are loaded into it.
    expect(name).toHaveValue("Ada L.");
    expect(save).toBeDisabled();

    await ue.click(within(dialog).getByRole("button", { name: "Load the latest" }));
    expect(name).toHaveValue("Changed by someone else");
    expect(within(dialog).getByLabelText("Device limit")).toHaveValue(9);
    expect(within(dialog).queryByRole("alert")).not.toBeInTheDocument();
    await ue.clear(name);
    await ue.type(name, "Ada L.");
    await ue.click(save);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(patches()).toHaveLength(2);
    // The other admin's change to the device limit survives.
    expect(patches()[1]!.body).toMatchObject({ version: 5, display_name: "Ada L.", device_limit: 9 });
  });

  it("sends an expiry the admin did not touch back exactly as it was", async () => {
    const odd = { ...ada, expires_at: "2027-06-30T08:15:00Z" };
    const server = fakeServer({ ...base, [`GET /users/${ada.id}`]: () => ({ body: odd }), [`PATCH /users/${ada.id}`]: () => ({ body: odd }) });
    const ue = userEvent.setup();
    open();
    await ue.click(await screen.findByRole("button", { name: "Edit" }));
    const dialog = screen.getByRole("dialog", { name: "Edit user" });
    await ue.type(within(dialog).getByLabelText("Note"), "!");
    await ue.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(server.calls.find((c) => c.key === `PATCH /users/${ada.id}`)!.body).toMatchObject({ expires_at: "2027-06-30T08:15:00Z", note: "VIP!" });
  });

  it("sends a quota the admin did not touch back to the byte", async () => {
    const odd = { ...ada, traffic_quota_bytes: 1431297720 };
    const server = fakeServer({ ...base, [`GET /users/${ada.id}`]: () => ({ body: odd }), [`PATCH /users/${ada.id}`]: () => ({ body: odd }) });
    const ue = userEvent.setup();
    open();
    await ue.click(await screen.findByRole("button", { name: "Edit" }));
    const dialog = screen.getByRole("dialog", { name: "Edit user" });
    expect(within(dialog).getByLabelText("Traffic quota (GB)")).toHaveValue("1.33");
    await ue.type(within(dialog).getByLabelText("Note"), "!");
    await ue.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(server.calls.find((c) => c.key === `PATCH /users/${ada.id}`)!.body).toMatchObject({ traffic_quota_bytes: 1431297720 });
  });

  it("keeps the new password on screen when the page cannot be refreshed after the reset", async () => {
    let down = false;
    fakeServer({
      ...base,
      [`GET /users/${ada.id}`]: () => (down ? apiError("SERVICE_UNAVAILABLE", 503) : { body: ada }),
      [`POST /users/${ada.id}/reset-password`]: () => {
        down = true;
        return { body: { initial_password: "New-Pass-1177" } };
      },
    });
    const ue = userEvent.setup();
    open();
    await screen.findByRole("heading", { name: "ada" });
    await ue.click(await rowAction(ue, "Reset password"));
    await ue.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Reset password" }));
    expect(await screen.findByTestId("one-time-secret")).toHaveTextContent("New-Pass-1177");
    // The page behind fails to reload; the password is still there, in the only dialog.
    expect(await screen.findByText("The service is temporarily unavailable.")).toBeInTheDocument();
    expect(screen.getByTestId("one-time-secret")).toHaveTextContent("New-Pass-1177");
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
  });

  it("moves between tabs with the arrow keys, and each tab labels its panel", async () => {
    fakeServer(base);
    const ue = userEvent.setup();
    open();
    const overview = await screen.findByRole("tab", { name: "Overview" });
    expect(screen.getByRole("tabpanel", { name: "Overview" })).toBeInTheDocument();
    overview.focus();
    await ue.keyboard("{ArrowRight}");
    expect(screen.getByRole("tab", { name: "IP allocations" })).toHaveFocus();
    expect(screen.getByRole("tab", { name: "IP allocations" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tabpanel", { name: "IP allocations" })).toBeInTheDocument();
    await ue.keyboard("{ArrowLeft}{ArrowLeft}");
    expect(screen.getByRole("tab", { name: "Devices" })).toHaveFocus();
  });

  it("shows a skeleton while loading, and the no-access page for a 403, also inside a tab", async () => {
    fakeServer({ ...base, [`GET /users/${ada.id}/devices`]: () => apiError("PERMISSION_DENIED", 403) });
    const ue = userEvent.setup();
    const { unmount } = open();
    expect(screen.getByRole("status", { name: "Loading…" })).toBeInTheDocument();
    await ue.click(await screen.findByRole("tab", { name: "Devices" }));
    expect(await screen.findByRole("heading", { name: "You don't have access to this page" })).toBeInTheDocument();
    // The rest of the page is still there.
    expect(screen.getByRole("heading", { name: "ada" })).toBeInTheDocument();
    unmount();

    fakeServer({ [`GET /users/${ada.id}`]: () => apiError("PERMISSION_DENIED", 403) });
    open();
    expect(await screen.findByRole("heading", { name: "You don't have access to this page" })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "ada" })).not.toBeInTheDocument();
  });

  it("disables every change for a read-only role", async () => {
    fakeServer(base);
    const ue = userEvent.setup();
    open(readOnly);
    await screen.findByRole("heading", { name: "ada" });
    // Edit is in the header, the others in its More menu: each says why it cannot be used.
    for (const name of ["Edit", "Reset password", "Sign out everywhere", "Disable user"]) expectUnusable(await rowAction(ue, name), READ_ONLY, name);
  });

  it("shows Edit in the header and puts the hard-to-undo actions in More, marked as such", async () => {
    fakeServer(base);
    const ue = userEvent.setup();
    open();
    await screen.findByRole("heading", { name: "ada" });
    // The way back is the breadcrumb, and on a phone an arrow by the title: no line of text above it.
    const back = screen.getByRole("link", { name: "Back to users" });
    expect(back).toHaveClass("md:hidden");
    expect(back).toHaveTextContent("");
    const header = screen.getByRole("heading", { name: "ada" }).parentElement!;
    expect(within(header).getAllByRole("button").map((b) => b.getAttribute("aria-label") ?? b.textContent)).toEqual(["Edit", "More actions: ada"]);
    await ue.click(within(header).getByRole("button", { name: "More actions: ada" }));
    const items = screen.getAllByRole("menuitem");
    expect(items.map((i) => i.textContent)).toEqual(["Reset password", "Sign out everywhere", "Disable user"]);
    for (const item of items) expect(item, item.textContent!).toHaveClass("text-(--color-danger)");
    // A solid danger button is kept for the confirmation dialog.
    expect(document.querySelector("button.bg-\\(--color-danger\\)")).toBeNull();
  });

  it("shows the error state for a user that does not exist", async () => {
    fakeServer({ [`GET /users/${ada.id}`]: () => apiError("NOT_FOUND", 404) });
    open();
    expect(await screen.findByRole("alert")).toHaveTextContent("That item no longer exists.");
    expect(screen.getByRole("link", { name: "Back to users" })).toHaveAttribute("href", "/users");
  });

  it("says so when the user has no allocations or devices", async () => {
    fakeServer({ ...base, [`GET /users/${ada.id}/allocations`]: () => ({ body: { items: [] } }), [`GET /users/${ada.id}/devices`]: () => ({ body: { items: [] } }) });
    const ue = userEvent.setup();
    open();
    await ue.click(await screen.findByRole("tab", { name: "IP allocations" }));
    expect(await screen.findByRole("heading", { name: "No IP is allocated to this user" })).toBeInTheDocument();
    await ue.click(screen.getByRole("tab", { name: "Devices" }));
    expect(await screen.findByRole("heading", { name: "This user has not signed in from any device" })).toBeInTheDocument();
  });
});

describe("devices", () => {
  const laptop = device({ name: "Ada's laptop" });
  const blocked = device({ name: "Old phone", status: "disabled", online: false });
  const gone = device({ name: "Sold tablet", status: "unbound", online: false });
  const list = { "GET /devices": () => ({ body: { items: [laptop, blocked, gone], next_cursor: null } }) };

  it("lists devices with their state and the actions that apply to each", async () => {
    fakeServer(list);
    renderPage(<DevicesPage />, { session: admin, path: "/devices" });
    const table = await screen.findByRole("table", { name: "Devices" });
    const row = (name: string) => within(table).getByText(name).closest("tr")!;
    expect(within(row("Ada's laptop")).getByText("Online")).toBeInTheDocument();
    expect(within(row("Ada's laptop")).getByRole("button", { name: "Disable Ada's laptop" })).toBeInTheDocument();
    expect(within(row("Old phone")).getByRole("button", { name: "Enable Old phone" })).toBeInTheDocument();
    expect(within(row("Old phone")).getByRole("button", { name: "Unbind Old phone" })).toBeInTheDocument();
    expect(within(row("Sold tablet")).getByText("Unbound")).toBeInTheDocument();
    expect(within(row("Sold tablet")).queryByRole("button")).not.toBeInTheDocument();
    // The user's link is in its column and, for a phone, under the device's name.
    for (const link of within(row("Ada's laptop")).getAllByRole("link", { name: "ada" })) expect(link).toHaveAttribute("href", `/users/${laptop.user_id}`);
  });

  it("names the actions of same-named devices of different users apart", async () => {
    fakeServer({ "GET /devices": () => ({ body: { items: [device({ name: "Phone", username: "ada" }), device({ name: "Phone", username: "bob" })], next_cursor: null } }) });
    renderPage(<DevicesPage />, { session: admin, path: "/devices" });
    const table = await screen.findByRole("table", { name: "Devices" });
    const names = within(table).getAllByRole("button").filter((b) => b.getAttribute("aria-haspopup") === "menu").map((b) => b.getAttribute("aria-label"));
    expect(names).toEqual(["Actions: Phone · ada", "Actions: Phone · bob"]);
  });

  it("acts only after a confirmation", async () => {
    const server = fakeServer({ ...list, [`POST /devices/${laptop.id}/unbind`]: () => ({ body: { ...laptop, status: "unbound" } }) });
    const ue = userEvent.setup();
    renderPage(<DevicesPage />, { session: admin, path: "/devices" });
    const table = await screen.findByRole("table", { name: "Devices" });
    await ue.click(within(within(table).getByText("Ada's laptop").closest("tr")!).getByRole("button", { name: "Unbind Ada's laptop" }));
    const dialog = screen.getByRole("dialog", { name: "Unbind Ada's laptop?" });
    expect(server.keys()).not.toContain(`POST /devices/${laptop.id}/unbind`);
    await ue.click(within(dialog).getByRole("button", { name: "Unbind" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(server.keys()).toContain(`POST /devices/${laptop.id}/unbind`);
  });

  it("says why when an action fails", async () => {
    fakeServer({ ...list, [`POST /devices/${laptop.id}/disable`]: () => apiError("NOT_FOUND", 404) });
    const ue = userEvent.setup();
    renderPage(<DevicesPage />, { session: admin, path: "/devices" });
    const table = await screen.findByRole("table", { name: "Devices" });
    await ue.click(within(within(table).getByText("Ada's laptop").closest("tr")!).getByRole("button", { name: "Disable Ada's laptop" }));
    await ue.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Disable" }));
    expect(await screen.findByText("That item no longer exists.")).toBeInTheDocument();
  });

  it("shows a skeleton while loading, the error state on failure and the no-access page for a 403", async () => {
    fakeServer({ "GET /devices": () => apiError("SERVICE_UNAVAILABLE", 503) });
    const { unmount } = renderPage(<DevicesPage />, { session: admin, path: "/devices" });
    expect(screen.getByRole("status", { name: "Loading…" })).toBeInTheDocument();
    expect(await screen.findByRole("alert")).toHaveTextContent("The service is temporarily unavailable.");
    unmount();
    fakeServer({ "GET /devices": () => apiError("PERMISSION_DENIED", 403) });
    renderPage(<DevicesPage />, { session: admin, path: "/devices" });
    expect(await screen.findByRole("heading", { name: "You don't have access to this page" })).toBeInTheDocument();
  });

  it("disables the actions for a read-only role, and shows the empty state", async () => {
    fakeServer(list);
    const { unmount } = renderPage(<DevicesPage />, { session: readOnly, path: "/devices" });
    const table = await screen.findByRole("table", { name: "Devices" });
    // Every action shown in a row; the phone's Actions menu holds the same ones.
    const menus = within(table).getAllByRole("button").filter((b) => b.getAttribute("aria-haspopup") === "menu");
    expect(menus.length).toBeGreaterThan(0);
    for (const button of within(table).getAllByRole("button").filter((b) => !menus.includes(b))) expectUnusable(button, READ_ONLY);
    unmount();
    fakeServer({ "GET /devices": () => ({ body: { items: [], next_cursor: null } }) });
    renderPage(<DevicesPage />, { session: admin, path: "/devices" });
    expect(await screen.findByRole("heading", { name: "No devices yet" })).toBeInTheDocument();
  });
});
