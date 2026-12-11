import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { SECRET_VISIBLE_MS, useToastStore } from "../components/ui";
import { useLangStore } from "../i18n";
import { allocation, credential, ip, node, user } from "../test/data";
import { shownInColumnAndNarrow } from "../test/narrow";
import { renderPage } from "../test/render";
import { apiError, fakeServer, session } from "../test/server";
import { AllocationsPage } from "./allocations/AllocationsPage";
import { CredentialsPage } from "./credentials/CredentialsPage";
import { IpImportPage } from "./ips/IpImportPage";
import { IpsPage } from "./ips/IpsPage";
import { NodesPage } from "./nodes/NodesPage";
import { expectUnusable, rowAction } from "../test/actions";

const READ = ["ip:read", "node:read", "credential:read", "allocation:read", "user:read"];
const admin = session([...READ, "ip:write", "node:write", "credential:write", "credential:reveal", "allocation:write"], ["super_admin"]);
const readOnly = session(READ, ["auditor"]);
const READ_ONLY = "Your role can view this but not change it.";
const page = <T,>(items: T[]) => ({ body: { items, next_cursor: null } });
/** A list that honours the status filter, as the server does. */
const byStatus = <T extends { status: string }>(items: () => T[]) => (_body: unknown, { url }: { url: URL }) => page(items().filter((i) => !url.searchParams.get("status") || i.status === url.searchParams.get("status")));
const FORBIDDEN = "You don't have access to this page";
/** The notices on the page, not the list's own line for a screen reader (docs/plan/M3n-plan.md 2.2). */
const notices = () => screen.queryAllByRole("status").filter((e) => !e.classList.contains("sr-only"));
const notice = () => {
  const [only, ...more] = notices();
  expect(more).toHaveLength(0);
  return only!;
};

beforeEach(() => {
  useLangStore.setState({ choice: "en" });
  useToastStore.setState({ toasts: [] });
});
afterEach(() => {
  vi.useRealTimers();
});

/** Loading, failure with a retry, no access, and empty with the first thing to do. */
async function expectFourStates(element: React.ReactNode, path: string, route: string, emptyTitle: string, firstAction: string) {
  let mode: "error" | "ok" = "error";
  fakeServer({ "GET /nodes": () => page([]), [`GET ${route}`]: () => (mode === "error" ? apiError("SERVICE_UNAVAILABLE", 503) : page([])) });
  let view = renderPage(element, { session: admin, path });
  expect(screen.getByRole("status", { name: "Loading…" })).toBeInTheDocument();
  expect(await screen.findByRole("alert")).toHaveTextContent("The service is temporarily unavailable.");
  expect(screen.getByRole("alert")).toHaveTextContent("Request ID: req-123");
  mode = "ok";
  await userEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(await screen.findByRole("heading", { name: emptyTitle })).toBeInTheDocument();
  expect(screen.getAllByRole("button", { name: firstAction })).toHaveLength(2);
  view.unmount();

  fakeServer({ "GET /nodes": () => page([]), [`GET ${route}`]: () => apiError("PERMISSION_DENIED", 403) });
  view = renderPage(element, { session: admin, path });
  expect(await screen.findByRole("heading", { name: FORBIDDEN })).toBeInTheDocument();
  view.unmount();
}

describe("IP pool", () => {
  const us = node({ name: "us-west-01" });
  const free = ip({ address: "203.0.113.10", label: "US West 01", node_id: us.id, node_name: us.name });
  const held = ip({ address: "203.0.113.11", label: "", status: "allocated", allocated_to: { user_id: "u-1", username: "ada", allocation_id: "a-1" } });
  const routes = { "GET /ips": () => page([free, held]), "GET /nodes": () => page([us]) };
  const row = (address: string) => screen.getByText(address).closest("tr")!;

  it("has the four states", async () => {
    await expectFourStates(<IpsPage />, "/ips", "/ips", "No IP resources yet", "Add IP");
  });

  it("lists IPs with the name users see, their state, place, node and holder", async () => {
    fakeServer(routes);
    renderPage(<IpsPage />, { session: admin, path: "/ips" });
    await screen.findByRole("table", { name: "IP pool" });
    expect(within(row("203.0.113.10")).getByText("US West 01")).toBeInTheDocument();
    expect(within(row("203.0.113.10")).getByText("Available")).toBeInTheDocument();
    expect(within(row("203.0.113.10")).getByText("US · California · Los Angeles")).toBeInTheDocument();
    expect(within(row("203.0.113.10")).getByText("us-west-01")).toBeInTheDocument();
    expect(within(row("203.0.113.11")).getByText("Allocated")).toBeInTheDocument();
    expect(within(row("203.0.113.11")).getByRole("link", { name: "ada" })).toHaveAttribute("href", "/users/u-1");
    expect(screen.getByRole("link", { name: "Import many" })).toHaveAttribute("href", "/ips/import");
  });

  it("sends the filters: search, status, country and node", async () => {
    const asked: URLSearchParams[] = [];
    fakeServer({ ...routes, "GET /ips": (_b, { url }) => (asked.push(url.searchParams), page([free])) });
    const ue = userEvent.setup();
    renderPage(<IpsPage />, { session: admin, path: "/ips" });
    await screen.findByRole("table", { name: "IP pool" });
    await ue.selectOptions(screen.getByLabelText("Status"), "abnormal");
    await ue.type(screen.getByLabelText("Country"), "jp");
    await ue.selectOptions(screen.getByLabelText("Node"), us.id);
    await ue.type(screen.getByLabelText("Search"), "203");
    await waitFor(() => {
      const last = asked[asked.length - 1]!;
      expect(Object.fromEntries(last)).toEqual({ q: "203", status: "abnormal", country: "JP", node_id: us.id, page_size: "20" });
    });
  });

  it("adds an IP: the address is checked, the display name is named for what it is, and the request carries an idempotency key", async () => {
    const server = fakeServer({ ...routes, "POST /ips": (body) => ({ status: 201, body: ip(body as object) }) });
    const ue = userEvent.setup();
    renderPage(<IpsPage />, { session: admin, path: "/ips" });
    await screen.findByRole("table", { name: "IP pool" });
    await ue.click(screen.getByRole("button", { name: "Add IP" }));
    const dialog = screen.getByRole("dialog", { name: "Add IP" });
    const save = within(dialog).getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    await ue.type(within(dialog).getByLabelText("IP address"), "203.0.113");
    expect(within(dialog).getByText("That is not an IP address.")).toBeInTheDocument();
    expect(save).toBeDisabled();
    await ue.type(within(dialog).getByLabelText("IP address"), ".20");
    expect(within(dialog).getByText("What the user sees for this IP in the desktop client.")).toBeInTheDocument();
    await ue.type(within(dialog).getByLabelText("Client display name"), "Tokyo 02");
    await ue.selectOptions(within(dialog).getByLabelText("Node"), us.id);
    await ue.selectOptions(within(dialog).getByLabelText("Type"), "datacenter");
    await ue.type(within(dialog).getByLabelText("Country"), "jp");
    await ue.type(within(dialog).getByLabelText("ASN"), "64501");
    await ue.click(save);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const post = server.calls.find((c) => c.key === "POST /ips")!;
    expect(post.body).toEqual({ address: "203.0.113.20", label: "Tokyo 02", country: "JP", region: "", city: "", asn: 64501, isp: "", ip_type: "datacenter", node_id: us.id, expires_at: null, note: "" });
    expect(post.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f-]{36}$/);
  });

  it("edits against the version it loaded, and after a conflict only once the latest is in the form", async () => {
    let current = free;
    const server = fakeServer({
      ...routes,
      "GET /ips": () => page([current, held]),
      [`GET /ips/${free.id}`]: () => ({ body: current }),
      [`PATCH /ips/${free.id}`]: (body) => {
        const sent = body as { version: number; label: string };
        if (sent.version !== 3) {
          current = { ...free, version: 3, city: "San Jose" };
          return apiError("VERSION_CONFLICT", 409);
        }
        current = { ...current, version: 4, label: sent.label };
        return { body: current };
      },
    });
    const ue = userEvent.setup();
    renderPage(<IpsPage />, { session: admin, path: "/ips" });
    await screen.findByRole("table", { name: "IP pool" });
    await ue.click(await rowAction(ue, "Edit 203.0.113.10"));
    const dialog = screen.getByRole("dialog", { name: "Edit IP" });
    expect(within(dialog).queryByLabelText("IP address")).not.toBeInTheDocument();
    const label = within(dialog).getByLabelText("Client display name");
    await ue.clear(label);
    await ue.type(label, "LA 01");
    const save = within(dialog).getByRole("button", { name: "Save" });
    await ue.click(save);
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Someone else changed this while you were editing.");
    expect(save).toBeDisabled();
    await ue.click(within(dialog).getByRole("button", { name: "Load the latest" }));
    await waitFor(() => expect(within(dialog).getByLabelText("City")).toHaveValue("San Jose"));
    await ue.clear(label);
    await ue.type(label, "LA 01");
    await ue.click(save);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const patches = server.calls.filter((c) => c.key === `PATCH /ips/${free.id}`).map((c) => c.body);
    expect(patches).toHaveLength(2);
    expect(patches[0]).toMatchObject({ version: 2, label: "LA 01", city: "Los Angeles", expires_at: "2027-06-30T23:59:59Z" });
    expect(patches[1]).toMatchObject({ version: 3, label: "LA 01", city: "San Jose" });
  });

  it("changes the status with a note, and says why when the move is not allowed", async () => {
    let refuse = true;
    const server = fakeServer({ ...routes, [`POST /ips/${held.id}/status`]: () => (refuse ? apiError("INVALID_STATE_TRANSITION", 409) : { body: held }) });
    const ue = userEvent.setup();
    renderPage(<IpsPage />, { session: admin, path: "/ips" });
    await screen.findByRole("table", { name: "IP pool" });
    await ue.click(await rowAction(ue, "Change status of 203.0.113.11"));
    const dialog = screen.getByRole("dialog", { name: "Change the status of 203.0.113.11" });
    const options = within(within(dialog).getByLabelText("New status")).getAllByRole("option").map((o) => o.textContent);
    // The states the system sets are not offered.
    expect(options).toEqual(["Choose…", "Pending check", "Available", "Maintenance", "Abnormal", "Disabled"]);
    expect(within(dialog).getByRole("button", { name: "Save" })).toBeDisabled();
    await ue.selectOptions(within(dialog).getByLabelText("New status"), "available");
    await ue.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("That change isn't allowed from the current state.");
    refuse = false;
    await ue.selectOptions(within(dialog).getByLabelText("New status"), "maintenance");
    await ue.type(within(dialog).getByLabelText("Note"), "line check");
    await ue.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(server.calls.filter((c) => c.key === `POST /ips/${held.id}/status`).map((c) => c.body)).toEqual([{ status: "available", note: "" }, { status: "maintenance", note: "line check" }]);
  });

  it("deletes after a confirmation, and says why when the IP was used", async () => {
    const server = fakeServer({ ...routes, [`DELETE /ips/${free.id}`]: () => ({ status: 204 }), [`DELETE /ips/${held.id}`]: () => apiError("RESOURCE_IN_USE", 409) });
    const ue = userEvent.setup();
    renderPage(<IpsPage />, { session: admin, path: "/ips" });
    await screen.findByRole("table", { name: "IP pool" });
    await ue.click(await rowAction(ue, "Delete 203.0.113.11"));
    await ue.click(within(screen.getByRole("dialog", { name: "Delete 203.0.113.11?" })).getByRole("button", { name: "Delete" }));
    expect(await screen.findByText("This is still in use and can't be removed.")).toBeInTheDocument();
    await ue.click(await rowAction(ue, "Delete 203.0.113.10"));
    expect(server.keys()).not.toContain(`DELETE /ips/${free.id}`);
    await ue.click(within(screen.getByRole("dialog", { name: "Delete 203.0.113.10?" })).getByRole("button", { name: "Delete" }));
    expect(await screen.findByText("The IP was deleted.")).toBeInTheDocument();
  });

  it("shows who held an IP, and says so when nobody did", async () => {
    fakeServer({
      ...routes,
      [`GET /ips/${held.id}/history`]: () => ({ body: { items: [allocation({ username: "ada" }), allocation({ username: "bob", status: "revoked", revoked_at: "2026-11-25T00:00:00Z", revoke_reason: "left" })] } }),
      [`GET /ips/${free.id}/history`]: () => ({ body: { items: [] } }),
    });
    const ue = userEvent.setup();
    renderPage(<IpsPage />, { session: readOnly, path: "/ips" });
    await screen.findByRole("table", { name: "IP pool" });
    await ue.click(await rowAction(ue, "History of 203.0.113.11"));
    const drawer = screen.getByRole("dialog", { name: "Who held 203.0.113.11" });
    // The details of one record open on the right (docs/plan/M3m-plan.md 2).
    expect(drawer).toHaveAttribute("data-side", "right");
    expect(await within(drawer).findByText("bob")).toBeInTheDocument();
    expect(within(drawer).getByText("Reason: left")).toBeInTheDocument();
    expect(within(drawer).getByText("In effect")).toBeInTheDocument();
    await ue.click(within(drawer).getByRole("button", { name: "Close" }));
    await ue.click(await rowAction(ue, "History of 203.0.113.10"));
    expect(await screen.findByRole("heading", { name: "This IP was never allocated" })).toBeInTheDocument();
  });

  it("disables every change for a read-only role, with the reason", async () => {
    fakeServer(routes);
    const ue = userEvent.setup();
    renderPage(<IpsPage />, { session: readOnly, path: "/ips" });
    await screen.findByRole("table", { name: "IP pool" });
    for (const name of ["Add IP", "Import many", "Edit 203.0.113.10", "Change status of 203.0.113.10", "Delete 203.0.113.10"]) {
      expectUnusable(await rowAction(ue, name), READ_ONLY, name);
      await ue.keyboard("{Escape}");
    }
    expect(screen.queryByRole("link", { name: "Import many" })).not.toBeInTheDocument();
  });
});

describe("importing many IPs", () => {
  const text = ["203.0.113.30,Tokyo 01,JP", "203.0.113.31,,,,,not-a-number", "203.0.113.32", "203.0.113.10"].join("\n");

  function importServer() {
    const posts: Array<{ dryRun: string | null; items: Array<{ address: string }> }> = [];
    fakeServer({
      "GET /nodes": () => page([]),
      "POST /ips/import": (body, { url }) => {
        const items = (body as { items: Array<{ address: string }> }).items;
        const dryRun = url.searchParams.get("dry_run");
        posts.push({ dryRun, items });
        const rows = items.map((item, index) => (item.address === "203.0.113.10" ? { index, ok: false, summary: item.address, error: "already in the pool" } : { index, ok: true, summary: item.address, ...(dryRun === "true" ? {} : { id: `new-${index}` }) }));
        const accepted = rows.filter((r) => r.ok).length;
        return { body: { dry_run: dryRun === "true", total: rows.length, accepted, rejected: rows.length - accepted, rows } };
      },
    });
    return posts;
  }

  it("shows the pre-check of every row first, and imports only after the confirmation, only the rows that passed", async () => {
    const posts = importServer();
    const ue = userEvent.setup();
    renderPage(<IpImportPage />, { session: admin, path: "/ips/import" });
    expect(screen.getByRole("button", { name: "Check" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText("Paste the rows"), { target: { value: text } });
    expect(screen.getByText("Rows read: 4")).toBeInTheDocument();
    await ue.click(screen.getByRole("button", { name: "Check" }));

    const report = await screen.findByRole("table", { name: "Pre-check report" });
    // Step two: a dry run was made of the rows that could be read, and nothing else.
    expect(posts).toEqual([{ dryRun: "true", items: [{ address: "203.0.113.30", label: "Tokyo 01", country: "JP" }, { address: "203.0.113.32" }, { address: "203.0.113.10" }] }]);
    expect(screen.getByRole("status")).toHaveTextContent("Rows that can be imported: 2; rows that cannot: 2");
    expect(screen.getByText("Nothing has been stored yet. Only the rows that passed are imported when you confirm.")).toBeInTheDocument();
    const line = (n: number) => within(report).getAllByRole("row")[n]!;
    expect(line(1)).toHaveTextContent("1203.0.113.30Will be imported");
    expect(line(2)).toHaveTextContent("2203.0.113.31RejectedEnter a whole number.");
    expect(line(3)).toHaveTextContent("3203.0.113.32Will be imported");
    expect(line(4)).toHaveTextContent("4203.0.113.10Rejectedalready in the pool");

    // Step three.
    await ue.click(screen.getByRole("button", { name: "Import the rows (2)" }));
    const done = await screen.findByRole("table", { name: "Import finished" });
    expect(posts).toHaveLength(2);
    expect(posts[1]).toEqual({ dryRun: "false", items: [{ address: "203.0.113.30", label: "Tokyo 01", country: "JP" }, { address: "203.0.113.32" }] });
    expect(screen.getByRole("status")).toHaveTextContent("Rows imported: 2; not imported: 2");
    expect(within(done).getAllByText("Imported")).toHaveLength(2);
    expect(within(done).getByText("already in the pool")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Back to the IP pool" })).toHaveAttribute("href", "/ips");
  });

  it("lets the admin go back to edit after the pre-check, without importing anything", async () => {
    const posts = importServer();
    const ue = userEvent.setup();
    renderPage(<IpImportPage />, { session: admin, path: "/ips/import" });
    fireEvent.change(screen.getByLabelText("Paste the rows"), { target: { value: "203.0.113.10" } });
    await ue.click(screen.getByRole("button", { name: "Check" }));
    await screen.findByRole("table", { name: "Pre-check report" });
    // Nothing passed, so there is nothing to confirm.
    expect(screen.getByRole("button", { name: "Import the rows (0)" })).toBeDisabled();
    await ue.click(screen.getByRole("button", { name: "Back to edit" }));
    expect(screen.getByLabelText("Paste the rows")).toHaveValue("203.0.113.10");
    expect(posts.every((p) => p.dryRun === "true")).toBe(true);
  });

  it("reads an uploaded file into the same box, and refuses a column it does not know", async () => {
    importServer();
    const ue = userEvent.setup();
    renderPage(<IpImportPage />, { session: admin, path: "/ips/import" });
    await ue.upload(screen.getByLabelText("Or upload a CSV file"), new File(["address,city\n203.0.113.40,Osaka\n"], "ips.csv", { type: "text/csv" }));
    await waitFor(() => expect(screen.getByLabelText("Paste the rows")).toHaveValue("address,city\n203.0.113.40,Osaka\n"));
    expect(screen.getByText("Rows read: 1")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Paste the rows"), { target: { value: "address,secret\n203.0.113.40,x" } });
    expect(screen.getByRole("alert")).toHaveTextContent("Unknown column: secret");
    expect(screen.getByRole("button", { name: "Check" })).toBeDisabled();
  });

  it("says why when the pre-check cannot be made, and is closed to a role that cannot write", async () => {
    fakeServer({ "GET /nodes": () => page([]), "POST /ips/import": () => apiError("VALIDATION_FAILED", 400) });
    const ue = userEvent.setup();
    const view = renderPage(<IpImportPage />, { session: admin, path: "/ips/import" });
    fireEvent.change(screen.getByLabelText("Paste the rows"), { target: { value: "203.0.113.10" } });
    await ue.click(screen.getByRole("button", { name: "Check" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Some of the values are not valid.");
    view.unmount();
    renderPage(<IpImportPage />, { session: readOnly, path: "/ips/import" });
    expect(screen.getByRole("heading", { name: FORBIDDEN })).toBeInTheDocument();
  });
});

describe("nodes", () => {
  const vless = node({ name: "us-west-01" });
  const off = node({ name: "jp-01", protocol: "trojan", status: "disabled", transport: { network: "tcp", security: "tls" }, group_name: "" });
  const routes = { "GET /nodes": () => page([vless, off]) };

  it("has the four states", async () => {
    await expectFourStates(<NodesPage />, "/nodes", "/nodes", "No nodes yet", "Add node");
  });

  it("lists nodes with protocol, server, state and what hangs on them", async () => {
    fakeServer(routes);
    renderPage(<NodesPage />, { session: admin, path: "/nodes" });
    const table = await screen.findByRole("table", { name: "Nodes" });
    const row = within(table).getByText("us-west-01").closest("tr")!;
    expect(row).toHaveTextContent("VLESS");
    expect(row).toHaveTextContent("edge.example.test:443");
    expect(row).toHaveTextContent("Enabled");
    expect(within(table).getByText("jp-01").closest("tr")).toHaveTextContent("Disabled");
    expect(screen.getByText("Nodes describe proxy servers that already exist. Saving one here changes nothing on the server itself.")).toBeInTheDocument();
  });

  it("shows only the settings of the chosen protocol, for each of the six", async () => {
    fakeServer(routes);
    const ue = userEvent.setup();
    renderPage(<NodesPage />, { session: admin, path: "/nodes" });
    await screen.findByRole("table", { name: "Nodes" });
    await ue.click(screen.getByRole("button", { name: "Add node" }));
    const dialog = screen.getByRole("dialog", { name: "Add node" });
    const all = ["Encryption method", "VMess encryption", "Transport", "Transport security", "Server name (SNI)", "ALPN", "WebSocket path", "WebSocket host", "gRPC service name", "Flow control", "REALITY public key", "REALITY short ID", "TLS fingerprint", "Skip certificate verification (not recommended)"];
    const expectFields = (shown: string[]) => {
      for (const label of all) {
        if (shown.includes(label)) expect(within(dialog).getByLabelText(label), label).toBeInTheDocument();
        else expect(within(dialog).queryByLabelText(label), label).not.toBeInTheDocument();
      }
    };
    const choose = (protocol: string) => ue.selectOptions(within(dialog).getByLabelText("Protocol"), protocol);
    const tls = ["Server name (SNI)", "TLS fingerprint", "ALPN", "Skip certificate verification (not recommended)"];

    // VLESS is first: TLS by default, and each choice brings its own settings.
    expectFields(["Transport", "Transport security", ...tls, "Flow control"]);
    await ue.selectOptions(within(dialog).getByLabelText("Transport security"), "reality");
    expectFields(["Transport", "Transport security", "Server name (SNI)", "REALITY public key", "REALITY short ID", "TLS fingerprint", "Flow control"]);
    await ue.selectOptions(within(dialog).getByLabelText("Transport"), "grpc");
    expectFields(["Transport", "gRPC service name", "Transport security", "Server name (SNI)", "REALITY public key", "REALITY short ID", "TLS fingerprint"]);

    await choose("vmess");
    // REALITY is not a VMess option: the form falls back to TLS.
    expect(within(dialog).getByLabelText("Transport security")).toHaveValue("tls");
    expect(within(within(dialog).getByLabelText("Transport security")).getAllByRole("option").map((o) => o.textContent)).toEqual(["None", "TLS"]);
    expectFields(["VMess encryption", "Transport", "gRPC service name", "Transport security", ...tls]);
    await ue.selectOptions(within(dialog).getByLabelText("Transport"), "ws");
    expectFields(["VMess encryption", "Transport", "WebSocket path", "WebSocket host", "Transport security", ...tls]);

    await choose("trojan");
    expect(within(within(dialog).getByLabelText("Transport security")).getAllByRole("option").map((o) => o.textContent)).toEqual(["TLS", "REALITY"]);
    expectFields(["Transport", "WebSocket path", "WebSocket host", "Transport security", ...tls]);

    await choose("shadowsocks");
    expectFields(["Encryption method"]);
    await choose("socks5");
    expectFields([]);
    await choose("http");
    // Coming from a protocol without transport security, none is chosen.
    expectFields(["Transport security"]);
    await ue.selectOptions(within(dialog).getByLabelText("Transport security"), "tls");
    expectFields(["Transport security", "Server name (SNI)", "Skip certificate verification (not recommended)"]);
  });

  it("checks what the protocol needs before saving, and saves only the settings that apply", async () => {
    const server = fakeServer({ ...routes, "POST /nodes": (body) => ({ status: 201, body: node(body as object) }) });
    const ue = userEvent.setup();
    renderPage(<NodesPage />, { session: admin, path: "/nodes" });
    await screen.findByRole("table", { name: "Nodes" });
    await ue.click(screen.getByRole("button", { name: "Add node" }));
    const dialog = screen.getByRole("dialog", { name: "Add node" });
    const save = within(dialog).getByRole("button", { name: "Save" });
    const field = (label: string) => within(dialog).getByLabelText(label);
    expect(within(dialog).getByText("The host name or IP the client connects to. It is not the egress IP.")).toBeInTheDocument();
    expect(within(dialog).getByText(/What sites see is the egress IP/)).toBeInTheDocument();

    await ue.type(field("Name"), "sg-01");
    await ue.type(field("Server address"), "https://sg.example.test");
    expect(within(dialog).getByText("Enter a host name or an IP address, without a scheme, port or path.")).toBeInTheDocument();
    await ue.clear(field("Server address"));
    await ue.type(field("Server address"), "sg.example.test");
    await ue.clear(field("Port"));
    await ue.type(field("Port"), "70000");
    expect(within(dialog).getByText("Enter a port from 1 to 65535.")).toBeInTheDocument();
    expect(save).toBeDisabled();
    await ue.clear(field("Port"));
    await ue.type(field("Port"), "8443");
    expect(save).toBeEnabled();

    // REALITY: not without its public key and server name.
    await ue.type(field("Server name (SNI)"), "www.example.test");
    await ue.selectOptions(field("Transport security"), "reality");
    expect(save).toBeDisabled();
    // Why it cannot be saved is said, not left to be guessed.
    expect(within(dialog).getByText("REALITY needs the public key.")).toBeInTheDocument();
    expect(save).toHaveAccessibleDescription("REALITY needs the public key.");
    await ue.type(field("REALITY public key"), "pk-123");
    await ue.type(field("REALITY short ID"), "abc");
    expect(within(dialog).getByText("Up to 16 hexadecimal digits, in pairs.")).toBeInTheDocument();
    await ue.type(field("REALITY short ID"), "d");
    expect(save).toBeEnabled();
    await ue.selectOptions(field("Transport"), "ws");
    expect(within(dialog).getByText("REALITY does not work over WebSocket.")).toBeInTheDocument();
    expect(save).toBeDisabled();

    // Shadowsocks: not without an encryption method; what was typed for REALITY is not sent.
    await ue.selectOptions(field("Protocol"), "shadowsocks");
    expect(save).toBeDisabled();
    expect(within(dialog).getByText("Choose an encryption method.")).toBeInTheDocument();
    await ue.selectOptions(field("Encryption method"), "aes-256-gcm");
    await ue.click(save);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(server.calls.find((c) => c.key === "POST /nodes")!.body).toEqual({ protocol: "shadowsocks", name: "sg-01", group_name: "", server_address: "sg.example.test", server_port: 8443, transport: { cipher: "aes-256-gcm" }, expires_at: null, note: "" });
  });

  it("edits a node without offering another protocol, against the version it loaded", async () => {
    const server = fakeServer({ ...routes, [`PATCH /nodes/${vless.id}`]: () => ({ body: vless }) });
    const ue = userEvent.setup();
    renderPage(<NodesPage />, { session: admin, path: "/nodes" });
    await screen.findByRole("table", { name: "Nodes" });
    await ue.click(await rowAction(ue, "Edit us-west-01"));
    const dialog = screen.getByRole("dialog", { name: "Edit node" });
    expect(within(dialog).queryByLabelText("Protocol")).not.toBeInTheDocument();
    expect(within(dialog).getByLabelText("REALITY public key")).toHaveValue("pubkey123");
    expect(within(dialog).getByText("IP resources linked to this node: 3. They are managed in the IP pool.")).toBeInTheDocument();
    await ue.clear(within(dialog).getByLabelText("Port"));
    await ue.type(within(dialog).getByLabelText("Port"), "8443");
    await ue.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const body = server.calls.find((c) => c.key === `PATCH /nodes/${vless.id}`)!.body as Record<string, unknown>;
    expect(body).toMatchObject({ version: 7, server_port: 8443, transport: { network: "tcp", security: "reality", sni: "www.example.test", reality_public_key: "pubkey123", reality_short_id: "ab12" } });
    expect(body).not.toHaveProperty("protocol");
  });

  it("enables and disables with the node's version, and deletes only with the name typed", async () => {
    const server = fakeServer({ ...routes, [`PATCH /nodes/${off.id}`]: () => ({ body: off }), [`DELETE /nodes/${vless.id}`]: () => apiError("RESOURCE_IN_USE", 409) });
    const ue = userEvent.setup();
    renderPage(<NodesPage />, { session: admin, path: "/nodes" });
    await screen.findByRole("table", { name: "Nodes" });
    await ue.click(await rowAction(ue, "Enable jp-01"));
    await ue.click(within(screen.getByRole("dialog", { name: "Enable jp-01?" })).getByRole("button", { name: "Enable" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(server.calls.find((c) => c.key === `PATCH /nodes/${off.id}`)!.body).toEqual({ version: 7, status: "enabled" });

    await ue.click(await rowAction(ue, "Delete us-west-01"));
    const dialog = screen.getByRole("dialog", { name: "Delete us-west-01?" });
    const confirm = within(dialog).getByRole("button", { name: "Delete" });
    expect(confirm).toBeDisabled();
    await ue.type(within(dialog).getByLabelText("Type the node's name to confirm"), "us-west-01");
    await ue.click(confirm);
    expect(await screen.findByText("This is still in use and can't be removed.")).toBeInTheDocument();
  });

  it("imports links only after their pre-check was shown and confirmed, and never shows a link back", async () => {
    const posts: Array<{ dryRun: string | null; links: string[] }> = [];
    fakeServer({
      ...routes,
      "POST /nodes/import/links": (body, { url }) => {
        const links = (body as { links: string[] }).links;
        posts.push({ dryRun: url.searchParams.get("dry_run"), links });
        const rows = links.map((link, index) => (link.startsWith("vless://") ? { index, ok: true, summary: "VLESS edge.example.test:443" } : { index, ok: false, summary: "", error: "unsupported link" }));
        return { body: { dry_run: true, total: rows.length, accepted: 1, rejected: rows.length - 1, rows } };
      },
    });
    const good = "vless://11111111-2222-3333-4444-555555555555@edge.example.test:443?security=reality#n1";
    const ue = userEvent.setup();
    renderPage(<NodesPage />, { session: admin, path: "/nodes" });
    await screen.findByRole("table", { name: "Nodes" });
    await ue.click(screen.getByRole("button", { name: "Import links" }));
    const dialog = screen.getByRole("dialog", { name: "Import nodes from links" });
    fireEvent.change(within(dialog).getByLabelText("Links"), { target: { value: `${good}\n\nwireguard://nope\n` } });
    await ue.click(within(dialog).getByRole("button", { name: "Check" }));

    const report = await within(dialog).findByRole("table", { name: "Pre-check report" });
    expect(posts).toEqual([{ dryRun: "true", links: [good, "wireguard://nope"] }]);
    expect(within(report).getAllByRole("row")[1]).toHaveTextContent("1VLESS edge.example.test:443Will be imported");
    expect(within(report).getAllByRole("row")[2]).toHaveTextContent("3—Rejectedunsupported link");
    expect(dialog).not.toHaveTextContent("11111111-2222-3333-4444-555555555555");
    expect(within(dialog).getByText("Nothing has been stored yet. Only the rows that passed are imported when you confirm.")).toBeInTheDocument();

    await ue.click(within(dialog).getByRole("button", { name: "Import the links (1)" }));
    expect(await within(dialog).findByText("Links imported: 1; not imported: 1")).toBeInTheDocument();
    expect(posts[1]).toEqual({ dryRun: "false", links: [good] });
    await ue.click(within(dialog).getByRole("button", { name: "Done" }));
  });

  it("disables every change for a read-only role", async () => {
    fakeServer(routes);
    const ue = userEvent.setup();
    renderPage(<NodesPage />, { session: readOnly, path: "/nodes" });
    await screen.findByRole("table", { name: "Nodes" });
    for (const name of ["Add node", "Import links", "Edit us-west-01", "Disable us-west-01", "Delete us-west-01"]) {
      expectUnusable(await rowAction(ue, name), READ_ONLY, name);
      await ue.keyboard("{Escape}");
    }
  });
});

describe("credentials", () => {
  const vless = node({ name: "us-west-01", protocol: "vless" });
  const socks = node({ name: "socks-01", protocol: "socks5", transport: {} });
  const one = credential({ label: "ada-1", node_id: vless.id, node_name: vless.name, allocated_to: { user_id: "u-1", username: "ada", allocation_id: "a-1" } });
  const two = credential({ label: "pool-2", node_id: socks.id, node_name: socks.name, username: "proxyuser" });
  const routes = { "GET /credentials": () => page([one, two]), "GET /nodes": () => page([vless, socks]) };
  const row = (label: string) => screen.getByText(label).closest("tr")!;

  it("has the four states", async () => {
    await expectFourStates(<CredentialsPage />, "/credentials", "/credentials", "No credentials yet", "Add credential");
  });

  it("lists credentials with the secret hidden", async () => {
    fakeServer(routes);
    renderPage(<CredentialsPage />, { session: admin, path: "/credentials" });
    await screen.findByRole("table", { name: "Credentials" });
    expect(within(row("ada-1")).getByLabelText("Hidden")).toBeInTheDocument();
    shownInColumnAndNarrow(row("ada-1"), "Not known");
    expect(within(row("ada-1")).getByRole("link", { name: "ada" })).toHaveAttribute("href", "/users/u-1");
    expect(within(row("pool-2")).getByText("proxyuser")).toBeInTheDocument();
  });

  it("shows a secret only after saying it is recorded and after a fresh confirmation of identity, then hides it again on its own", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let fresh = false;
    const server = fakeServer({
      ...routes,
      [`POST /credentials/${one.id}/reveal-secret`]: () => (fresh ? { body: { secret: "11111111-2222-3333-4444-555555555555" } } : apiError("REAUTH_REQUIRED", 403)),
      "POST /auth/reauth": (body) => {
        if ((body as { totp_code?: string }).totp_code !== "123456") return apiError("TOTP_INVALID", 401);
        fresh = true;
        return { status: 204 };
      },
    });
    const ue = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    renderPage(<CredentialsPage />, { session: admin, path: "/credentials" });
    await screen.findByRole("table", { name: "Credentials" });
    await ue.click(within(row("ada-1")).getByRole("button", { name: "Show secret" }));

    // First: what showing it means. Nothing was asked of the server yet.
    const notice = screen.getByRole("dialog", { name: "Show the secret of ada-1?" });
    expect(notice).toHaveTextContent("Showing a secret is recorded in the audit log under your name.");
    expect(notice).toHaveTextContent("The secret hides again after 30 s.");
    expect(server.keys()).not.toContain(`POST /credentials/${one.id}/reveal-secret`);
    await ue.click(within(notice).getByRole("button", { name: "Show secret" }));

    // Then: the server wants a fresh confirmation. A wrong code does not get through.
    const reauth = await screen.findByRole("dialog", { name: "Confirm it's you" });
    const verify = within(reauth).getByRole("button", { name: "Verify" });
    expect(verify).toBeDisabled();
    await ue.type(within(reauth).getByLabelText("6-digit code"), "000000");
    await ue.click(verify);
    expect(await within(reauth).findByRole("alert")).toHaveTextContent("That code is wrong or was already used.");
    expect(screen.queryByText("11111111-2222-3333-4444-555555555555")).not.toBeInTheDocument();
    await ue.clear(within(reauth).getByLabelText("6-digit code"));
    await ue.type(within(reauth).getByLabelText("6-digit code"), "123456");
    await ue.click(verify);

    // The request is made again by itself, and the secret is on screen.
    expect(await within(row("ada-1")).findByText("11111111-2222-3333-4444-555555555555")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(server.calls.filter((c) => c.key === "POST /auth/reauth").map((c) => c.body)).toEqual([{ totp_code: "000000" }, { totp_code: "123456" }]);
    expect(server.keys().filter((k) => k === `POST /credentials/${one.id}/reveal-secret`)).toHaveLength(2);

    // Just before the limit it is still there; at the limit it is gone.
    act(() => void vi.advanceTimersByTime(SECRET_VISIBLE_MS - 1000));
    expect(within(row("ada-1")).getByText("11111111-2222-3333-4444-555555555555")).toBeInTheDocument();
    act(() => void vi.advanceTimersByTime(1000));
    expect(screen.queryByText("11111111-2222-3333-4444-555555555555")).not.toBeInTheDocument();
    expect(within(row("ada-1")).getByLabelText("Hidden")).toBeInTheDocument();
  });

  it("confirms identity with the password instead, when the admin prefers", async () => {
    let fresh = false;
    const server = fakeServer({
      ...routes,
      [`POST /credentials/${two.id}/reveal-secret`]: () => (fresh ? { body: { secret: "s3cret-pass" } } : apiError("REAUTH_REQUIRED", 403)),
      "POST /auth/reauth": () => ((fresh = true), { status: 204 }),
    });
    const ue = userEvent.setup();
    renderPage(<CredentialsPage />, { session: admin, path: "/credentials" });
    await screen.findByRole("table", { name: "Credentials" });
    await ue.click(within(row("pool-2")).getByRole("button", { name: "Show secret" }));
    await ue.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Show secret" }));
    const reauth = await screen.findByRole("dialog", { name: "Confirm it's you" });
    await ue.click(within(reauth).getByRole("button", { name: "Use your password instead" }));
    await ue.type(within(reauth).getByLabelText("Password"), "correct horse");
    await ue.click(within(reauth).getByRole("button", { name: "Verify" }));
    expect(await within(row("pool-2")).findByText("s3cret-pass")).toBeInTheDocument();
    expect(server.calls.find((c) => c.key === "POST /auth/reauth")!.body).toEqual({ password: "correct horse" });
  });

  it("shows nothing and reports no error when the admin backs out, at either question", async () => {
    const server = fakeServer({ ...routes, [`POST /credentials/${one.id}/reveal-secret`]: () => apiError("REAUTH_REQUIRED", 403) });
    const ue = userEvent.setup();
    renderPage(<CredentialsPage />, { session: admin, path: "/credentials" });
    await screen.findByRole("table", { name: "Credentials" });
    await ue.click(within(row("ada-1")).getByRole("button", { name: "Show secret" }));
    await ue.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Cancel" }));
    expect(server.keys()).not.toContain(`POST /credentials/${one.id}/reveal-secret`);

    await ue.click(within(row("ada-1")).getByRole("button", { name: "Show secret" }));
    await ue.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Show secret" }));
    const reauth = await screen.findByRole("dialog", { name: "Confirm it's you" });
    await ue.click(within(reauth).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(within(row("ada-1")).getByRole("button", { name: "Show secret" })).toBeEnabled());
    expect(within(row("ada-1")).getByLabelText("Hidden")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("offers no way to see a secret to a role without that permission, and disables the changes", async () => {
    fakeServer(routes);
    renderPage(<CredentialsPage />, { session: readOnly, path: "/credentials" });
    await screen.findByRole("table", { name: "Credentials" });
    expect(screen.queryByRole("button", { name: "Show secret" })).not.toBeInTheDocument();
    for (const name of ["Add credential", "Edit ada-1", "Delete ada-1"]) {
      expect(screen.getByRole("button", { name }), name).toBeDisabled();
      expect(screen.getByRole("button", { name }), name).toHaveAccessibleDescription(READ_ONLY);
    }
  });

  it("adds a credential by hand: a UUID for VLESS, a username and password for SOCKS5", async () => {
    const server = fakeServer({ ...routes, "POST /credentials": (body) => ({ status: 201, body: credential(body as object) }) });
    const ue = userEvent.setup();
    renderPage(<CredentialsPage />, { session: admin, path: "/credentials" });
    await screen.findByRole("table", { name: "Credentials" });
    await ue.click(screen.getByRole("button", { name: "Add credential" }));
    const dialog = screen.getByRole("dialog", { name: "Add credential" });
    const save = within(dialog).getByRole("button", { name: "Save" });
    expect(within(dialog).getByText("Enter an account that already exists on the proxy server. The platform does not create or change accounts there.")).toBeInTheDocument();
    expect(save).toBeDisabled();

    await ue.selectOptions(within(dialog).getByLabelText("Node"), vless.id);
    expect(within(dialog).queryByLabelText("Username")).not.toBeInTheDocument();
    const secret = within(dialog).getByLabelText("Secret");
    expect(secret).toHaveAttribute("type", "password");
    await ue.type(secret, "not-a-uuid");
    expect(within(dialog).getByText("This protocol uses a UUID as its secret.")).toBeInTheDocument();
    expect(save).toBeDisabled();

    await ue.selectOptions(within(dialog).getByLabelText("Node"), socks.id);
    expect(within(dialog).queryByText("This protocol uses a UUID as its secret.")).not.toBeInTheDocument();
    await ue.type(within(dialog).getByLabelText("Username"), "proxy3");
    await ue.type(within(dialog).getByLabelText("Label"), "pool-3");
    await ue.click(save);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(server.calls.find((c) => c.key === "POST /credentials")!.body).toEqual({ node_id: socks.id, label: "pool-3", username: "proxy3", secret: "not-a-uuid", note: "" });
  });

  it("keeps the secret when an edit leaves it empty, and replaces it when one is typed", async () => {
    const server = fakeServer({ ...routes, [`PATCH /credentials/${two.id}`]: () => ({ body: two }) });
    const ue = userEvent.setup();
    renderPage(<CredentialsPage />, { session: admin, path: "/credentials" });
    await screen.findByRole("table", { name: "Credentials" });
    const edit = async (typeSecret?: string) => {
      await ue.click(await rowAction(ue, "Edit pool-2"));
      const dialog = screen.getByRole("dialog", { name: "Edit credential" });
      expect(within(dialog).getByLabelText("New secret")).toHaveValue("");
      if (typeSecret) await ue.type(within(dialog).getByLabelText("New secret"), typeSecret);
      await ue.type(within(dialog).getByLabelText("Note"), "x");
      await ue.click(within(dialog).getByRole("button", { name: "Save" }));
      await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    };
    await edit();
    await edit("new-pass");
    const bodies = server.calls.filter((c) => c.key === `PATCH /credentials/${two.id}`).map((c) => c.body);
    expect(bodies[0]).toEqual({ version: 1, label: "pool-2", username: "proxyuser", note: "x" });
    expect(bodies[1]).toEqual({ version: 1, label: "pool-2", username: "proxyuser", note: "x", secret: "new-pass" });
  });

  it("deletes after a confirmation that says the account stays on the server", async () => {
    const server = fakeServer({ ...routes, [`DELETE /credentials/${two.id}`]: () => ({ status: 204 }) });
    const ue = userEvent.setup();
    renderPage(<CredentialsPage />, { session: admin, path: "/credentials" });
    await screen.findByRole("table", { name: "Credentials" });
    await ue.click(await rowAction(ue, "Delete pool-2"));
    const dialog = screen.getByRole("dialog", { name: "Delete pool-2?" });
    expect(dialog).toHaveTextContent("Deleting it here does not remove the account from the proxy server.");
    expect(server.keys()).not.toContain(`DELETE /credentials/${two.id}`);
    await ue.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(server.keys()).toContain(`DELETE /credentials/${two.id}`));
  });
});

describe("IP allocations", () => {
  const ada = user({ username: "ada", display_name: "Ada Lovelace" });
  const n1 = node({ name: "us-west-01" });
  const ipA = ip({ address: "203.0.113.10", node_id: n1.id, node_name: n1.name });
  const ipB = ip({ address: "203.0.113.11", label: "US West 02", node_id: n1.id, node_name: n1.name });
  const loose = ip({ address: "203.0.113.12", label: "Loose" });
  const credA = credential({ label: "acct-a", node_id: n1.id, node_name: n1.name });
  const credB = credential({ label: "acct-b", node_id: n1.id, node_name: n1.name });
  const active = allocation({ username: "ada", user_id: ada.id, ip_address: "203.0.113.50", credential_label: "acct-x", node_name: "us-west-01", is_default: false });
  const waiting = allocation({ username: "bob", ip_address: "203.0.113.51", status: "revoking", credential_label: "acct-y", node_name: "jp-01", is_default: false });
  const lists = {
    "GET /allocations": byStatus(() => [active, waiting]),
    "GET /users": () => page([ada]),
    "GET /ips": () => page([ipA, ipB, loose]),
    "GET /credentials": () => page([credA, credB]),
  };
  const row = (address: string) => screen.getByText(address).closest("tr")!;

  it("has the four states", async () => {
    await expectFourStates(<AllocationsPage />, "/allocations", "/allocations", "No allocations yet", "Allocate an IP");
  });

  it("lists allocations, and spells out what waiting for upstream means when some are", async () => {
    fakeServer(lists);
    const view = renderPage(<AllocationsPage />, { session: admin, path: "/allocations" });
    await screen.findByRole("table", { name: "IP allocations" });
    expect(within(row("203.0.113.50")).getByText("In effect")).toBeInTheDocument();
    expect(within(row("203.0.113.51")).getByText("Waiting for upstream")).toBeInTheDocument();
    const callout = notice();
    expect(callout).toHaveTextContent("Reclaimed allocations waiting for the credential to be disabled upstream: 1");
    expect(callout).toHaveTextContent("the credential was removed from the user's configuration, but it still works on the proxy server. Disable it there, then confirm here. Only then is the IP released.");
    // Each state has the actions that apply to it: the first in the row, the rest under More, reclaiming last.
    // The phone's Actions menu is a button with only an icon: it is told by its name.
    const shown = (address: string) => within(row(address)).getAllByRole("button").map((b) => b.textContent || b.getAttribute("aria-label"));
    expect(shown("203.0.113.50")).toEqual(["Replace", "More", "Actions: 203.0.113.50"]);
    await userEvent.click(within(row("203.0.113.50")).getByRole("button", { name: "More actions: 203.0.113.50" }));
    expect(screen.getAllByRole("menuitem").map((b) => b.textContent)).toEqual(["Set as default", "Reclaim"]);
    await userEvent.keyboard("{Escape}");
    expect(shown("203.0.113.51")).toEqual(["Confirm disabled", "Actions: 203.0.113.51"]);
    view.unmount();

    fakeServer({ ...lists, "GET /allocations": byStatus(() => [active]) });
    renderPage(<AllocationsPage />, { session: admin, path: "/allocations" });
    await screen.findByRole("table", { name: "IP allocations" });
    expect(notices()).toHaveLength(0);
  });

  it("allocates through the wizard; when the IP was just taken it says so and asks to choose again", async () => {
    let taken = true;
    let ips = [ipA, ipB, loose];
    const server = fakeServer({
      ...lists,
      "GET /ips": () => page(ips),
      "POST /allocations": (body) => {
        if (taken) {
          taken = false;
          // Someone else got there first: the IP is no longer free.
          ips = [ipB, loose];
          return apiError("IP_ALREADY_ALLOCATED", 409);
        }
        return { status: 201, body: allocation({ username: "ada", ip_address: "203.0.113.11", ...(body as object) }) };
      },
    });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: admin, path: "/allocations" });
    await screen.findByRole("table", { name: "IP allocations" });
    await ue.click(screen.getByRole("button", { name: "Allocate an IP" }));
    const dialog = screen.getByRole("dialog", { name: "Allocate an IP" });
    const next = () => within(dialog).getByRole("button", { name: "Continue" });

    // 1: the user.
    expect(dialog).toHaveTextContent("Step 1 of 4: User");
    expect(next()).toBeDisabled();
    await ue.click(await within(dialog).findByRole("radio", { name: "ada · Ada Lovelace" }));
    await ue.click(next());

    // 2: the IP, then a free credential on its node.
    expect(dialog).toHaveTextContent("Step 2 of 4: IP");
    expect(next()).toBeDisabled();
    await ue.click(await within(dialog).findByRole("radio", { name: /203\.0\.113\.12/ }));
    expect(within(dialog).getByRole("alert")).toHaveTextContent("This IP is not linked to a node. Link it in the IP pool first.");
    expect(next()).toBeDisabled();
    await ue.click(within(dialog).getByRole("radio", { name: /203\.0\.113\.10/ }));
    expect(next()).toBeDisabled();
    await ue.click(await within(dialog).findByRole("radio", { name: "acct-a" }));
    await ue.click(next());

    // 3: options.
    expect(dialog).toHaveTextContent("Step 3 of 4: Options");
    await ue.type(within(dialog).getByLabelText("Allocation expires"), "2027-03-31");
    await ue.click(within(dialog).getByRole("switch", { name: "Make this the user's default IP" }));
    await ue.click(next());

    // 4: confirm.
    expect(dialog).toHaveTextContent("Step 4 of 4: Confirm");
    expect(dialog).toHaveTextContent("203.0.113.10");
    expect(dialog).toHaveTextContent("acct-a · us-west-01");
    expect(server.keys()).not.toContain("POST /allocations");
    await ue.click(within(dialog).getByRole("button", { name: "Allocate" }));

    // Taken meanwhile: said in so many words, back at the choice, nothing selected, and the list is fresh.
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("That IP was just taken. Choose another.");
    expect(dialog).toHaveTextContent("Step 2 of 4: IP");
    await waitFor(() => expect(within(dialog).queryByRole("radio", { name: /203\.0\.113\.10/ })).not.toBeInTheDocument());
    expect(within(dialog).getByRole("radio", { name: /203\.0\.113\.11/ })).not.toBeChecked();
    expect(next()).toBeDisabled();

    await ue.click(within(dialog).getByRole("radio", { name: /203\.0\.113\.11/ }));
    await ue.click(await within(dialog).findByRole("radio", { name: "acct-b" }));
    await ue.click(next());
    // The options the admin set are still there.
    expect(within(dialog).getByLabelText("Allocation expires")).toHaveValue("2027-03-31");
    await ue.click(next());
    await ue.click(within(dialog).getByRole("button", { name: "Allocate" }));
    expect(await screen.findByText("203.0.113.11 is allocated to ada.")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();

    const posts = server.calls.filter((c) => c.key === "POST /allocations");
    expect(posts.map((c) => c.body)).toEqual([
      { user_id: ada.id, ip_id: ipA.id, credential_id: credA.id, expires_at: "2027-03-31T23:59:59Z", is_default: true },
      { user_id: ada.id, ip_id: ipB.id, credential_id: credB.id, expires_at: "2027-03-31T23:59:59Z", is_default: true },
    ]);
    // A different choice is a different request.
    expect(posts[0]!.headers.get("Idempotency-Key")).not.toBe(posts[1]!.headers.get("Idempotency-Key"));
  });

  it("asks only for free credentials of the chosen IP's node, and only for available IPs", async () => {
    const asked: Record<string, string>[] = [];
    fakeServer({
      ...lists,
      "GET /ips": (_b, { url }) => (asked.push({ path: "ips", ...Object.fromEntries(url.searchParams) }), page([ipA])),
      "GET /credentials": (_b, { url }) => (asked.push({ path: "credentials", ...Object.fromEntries(url.searchParams) }), page([credA])),
    });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: admin, path: "/allocations" });
    await screen.findByRole("table", { name: "IP allocations" });
    await ue.click(screen.getByRole("button", { name: "Allocate an IP" }));
    const dialog = screen.getByRole("dialog");
    await ue.click(await within(dialog).findByRole("radio", { name: "ada · Ada Lovelace" }));
    await ue.click(within(dialog).getByRole("button", { name: "Continue" }));
    await ue.click(await within(dialog).findByRole("radio", { name: /203\.0\.113\.10/ }));
    await within(dialog).findByRole("radio", { name: "acct-a" });
    expect(asked).toContainEqual({ path: "ips", status: "available", page_size: "8" });
    expect(asked).toContainEqual({ path: "credentials", node_id: n1.id, allocated: "false", page_size: "100" });
  });

  it("lets the system pick by filter, and says so when nothing matches", async () => {
    let none = true;
    const server = fakeServer({
      ...lists,
      "POST /allocations/auto": () => (none ? ((none = false), apiError("IP_NOT_AVAILABLE", 409)) : { status: 201, body: allocation({ username: "ada", ip_address: "198.51.100.9" }) }),
    });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: admin, path: "/allocations" });
    await screen.findByRole("table", { name: "IP allocations" });
    await ue.click(screen.getByRole("button", { name: "Allocate an IP" }));
    const dialog = screen.getByRole("dialog");
    const next = () => within(dialog).getByRole("button", { name: "Continue" });
    await ue.click(await within(dialog).findByRole("radio", { name: "ada · Ada Lovelace" }));
    await ue.click(next());
    await ue.click(within(dialog).getByRole("radio", { name: "Let the system pick one that matches" }));
    await ue.type(within(dialog).getByLabelText("Country"), "j");
    expect(next()).toBeDisabled();
    await ue.type(within(dialog).getByLabelText("Country"), "p");
    await ue.selectOptions(within(dialog).getByLabelText("Type"), "residential");
    await ue.click(next());
    await ue.click(next());
    expect(dialog).toHaveTextContent("Picked by the system: JP · Residential");
    await ue.click(within(dialog).getByRole("button", { name: "Allocate" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("No IP is available for that request.");
    expect(dialog).toHaveTextContent("Step 2 of 4: IP");
    await ue.clear(within(dialog).getByLabelText("Country"));
    await ue.click(next());
    await ue.click(next());
    await ue.click(within(dialog).getByRole("button", { name: "Allocate" }));
    expect(await screen.findByText("198.51.100.9 is allocated to ada.")).toBeInTheDocument();
    expect(server.calls.filter((c) => c.key === "POST /allocations/auto").map((c) => c.body)).toEqual([
      { user_id: ada.id, country: "JP", ip_type: "residential", expires_at: null, is_default: false },
      { user_id: ada.id, ip_type: "residential", expires_at: null, is_default: false },
    ]);
  });

  it("counts every allocation that waits for upstream, whatever the list is filtered to, and leads to them", async () => {
    const asked: string[] = [];
    fakeServer({ ...lists, "GET /allocations": (body, request) => (asked.push(request.url.searchParams.get("status") ?? ""), byStatus(() => [active, waiting])(body, request)) });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: admin, path: "/allocations" });
    await screen.findByRole("table", { name: "IP allocations" });
    await ue.selectOptions(screen.getByLabelText("Status"), "active");
    await waitFor(() => expect(screen.queryByText("203.0.113.51")).not.toBeInTheDocument());
    // The waiting one is filtered out of the list, and still counted.
    expect(notice()).toHaveTextContent("Reclaimed allocations waiting for the credential to be disabled upstream: 1");
    await ue.click(screen.getByRole("button", { name: "Show them" }));
    expect(await screen.findByText("203.0.113.51")).toBeInTheDocument();
    expect(screen.getByLabelText("Status")).toHaveValue("revoking");
    expect(screen.queryByRole("button", { name: "Show them" })).not.toBeInTheDocument();
    expect(asked).toContain("revoking");
  });

  it("allocating the same way twice is two requests, each with its own idempotency key", async () => {
    let n = 0;
    const server = fakeServer({ ...lists, "POST /allocations/auto": () => ({ status: 201, body: allocation({ username: "ada", ip_address: `198.51.100.${++n}` }) }) });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: admin, path: "/allocations" });
    await screen.findByRole("table", { name: "IP allocations" });
    for (const address of ["198.51.100.1", "198.51.100.2"]) {
      await ue.click(screen.getByRole("button", { name: "Allocate an IP" }));
      const dialog = screen.getByRole("dialog");
      await ue.click(await within(dialog).findByRole("radio", { name: "ada · Ada Lovelace" }));
      await ue.click(within(dialog).getByRole("button", { name: "Continue" }));
      await ue.click(within(dialog).getByRole("radio", { name: "Let the system pick one that matches" }));
      await ue.click(within(dialog).getByRole("button", { name: "Continue" }));
      await ue.click(within(dialog).getByRole("button", { name: "Continue" }));
      await ue.click(within(dialog).getByRole("button", { name: "Allocate" }));
      expect(await screen.findByText(`${address} is allocated to ada.`)).toBeInTheDocument();
    }
    const posts = server.calls.filter((c) => c.key === "POST /allocations/auto");
    expect(posts).toHaveLength(2);
    expect(posts[0]!.body).toEqual(posts[1]!.body);
    expect(posts[0]!.headers.get("Idempotency-Key")).not.toBe(posts[1]!.headers.get("Idempotency-Key"));
  });

  it("reclaims only with a reason, then says plainly what is left to do", async () => {
    let current = [active, waiting];
    const server = fakeServer({
      ...lists,
      "GET /allocations": byStatus(() => current),
      [`POST /allocations/${active.id}/revoke`]: () => {
        const revoked = { ...active, status: "revoking" as const, revoke_reason: "left the team" };
        current = [revoked, waiting];
        return { body: revoked };
      },
    });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: admin, path: "/allocations" });
    await screen.findByRole("table", { name: "IP allocations" });
    await ue.click(await rowAction(ue, "Reclaim 203.0.113.50"));
    const dialog = screen.getByRole("dialog", { name: "Reclaim 203.0.113.50 from ada?" });
    expect(dialog).toHaveTextContent("It keeps working on the proxy server until someone disables it there, so the IP stays held until that is confirmed.");
    const confirm = within(dialog).getByRole("button", { name: "Reclaim" });
    expect(confirm).toBeDisabled();
    await ue.type(within(dialog).getByLabelText("Reason (kept in the audit log)"), "left the team");
    await ue.click(confirm);

    const after = await screen.findByRole("dialog", { name: "Reclaimed. One step is left" });
    expect(server.calls.find((c) => c.key === `POST /allocations/${active.id}/revoke`)!.body).toEqual({ reason: "left the team" });
    expect(after).toHaveTextContent("The credential was removed from the configuration of ada.");
    expect(after).toHaveTextContent("Now disable credential acct-x on node us-west-01 on the proxy server. Until you confirm that here, 203.0.113.50 stays held and cannot be allocated again.");
    await ue.click(within(after).getByRole("button", { name: "Done" }));

    // The list says the same: the state, its meaning, and the one action left.
    expect(within(row("203.0.113.50")).getByText("Waiting for upstream")).toBeInTheDocument();
    expect(within(row("203.0.113.50")).getByRole("button", { name: "Confirm disabled: 203.0.113.50" })).toBeInTheDocument();
    expect(notice()).toHaveTextContent("Reclaimed allocations waiting for the credential to be disabled upstream: 2");
    expect(notice()).toHaveTextContent("Only then is the IP released.");
  });

  it("keeps the reclaim dialog open and says why when it fails", async () => {
    fakeServer({ ...lists, [`POST /allocations/${active.id}/revoke`]: () => apiError("INVALID_STATE_TRANSITION", 409) });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: admin, path: "/allocations" });
    await screen.findByRole("table", { name: "IP allocations" });
    await ue.click(await rowAction(ue, "Reclaim 203.0.113.50"));
    const dialog = screen.getByRole("dialog");
    await ue.type(within(dialog).getByLabelText("Reason (kept in the audit log)"), "x");
    await ue.click(within(dialog).getByRole("button", { name: "Reclaim" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("That change isn't allowed from the current state.");
  });

  it("releases the IP only after the admin states the credential is disabled upstream", async () => {
    const server = fakeServer({ ...lists, [`POST /allocations/${waiting.id}/confirm-upstream-disabled`]: () => ({ body: { ...waiting, status: "revoked" } }) });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: admin, path: "/allocations" });
    await screen.findByRole("table", { name: "IP allocations" });
    await ue.click(screen.getByRole("button", { name: "Confirm disabled: 203.0.113.51" }));
    const dialog = screen.getByRole("dialog", { name: "Is credential acct-y disabled on node jp-01?" });
    expect(dialog).toHaveTextContent("Confirm only after you disabled it on the proxy server. 203.0.113.51 becomes available again, and your confirmation is recorded in the audit log under your name.");
    expect(server.keys()).not.toContain(`POST /allocations/${waiting.id}/confirm-upstream-disabled`);
    await ue.click(within(dialog).getByRole("button", { name: "Yes, it is disabled" }));
    expect(await screen.findByText("203.0.113.51 is available again.")).toBeInTheDocument();
    expect(server.keys()).toContain(`POST /allocations/${waiting.id}/confirm-upstream-disabled`);
  });

  it("makes an allocation the default", async () => {
    const server = fakeServer({ ...lists, [`POST /allocations/${active.id}/set-default`]: () => ({ body: { ...active, is_default: true } }) });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: admin, path: "/allocations" });
    await screen.findByRole("table", { name: "IP allocations" });
    await ue.click(await rowAction(ue, "Set as default: 203.0.113.50"));
    expect(await screen.findByText("203.0.113.50 is the default now.")).toBeInTheDocument();
    expect(server.keys()).toContain(`POST /allocations/${active.id}/set-default`);
  });

  it("replaces an IP, says the old one still has to be reclaimed, and asks again when the new one was just taken", async () => {
    let taken = true;
    const server = fakeServer({
      ...lists,
      [`POST /allocations/${active.id}/replace`]: () => (taken ? ((taken = false), apiError("IP_ALREADY_ALLOCATED", 409)) : { status: 201, body: allocation({ username: "ada", ip_address: "203.0.113.11", is_default: true }) }),
    });
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: admin, path: "/allocations" });
    await screen.findByRole("table", { name: "IP allocations" });
    await ue.click(await rowAction(ue, "Replace 203.0.113.50"));
    const dialog = screen.getByRole("dialog", { name: "Replace 203.0.113.50 for ada" });
    const submit = within(dialog).getByRole("button", { name: "Replace" });
    expect(submit).toBeDisabled();
    await ue.click(await within(dialog).findByRole("radio", { name: /203\.0\.113\.10/ }));
    await ue.click(await within(dialog).findByRole("radio", { name: "acct-a" }));
    await ue.click(submit);
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("That IP was just taken. Choose another.");
    expect(submit).toBeDisabled();
    await ue.click(within(dialog).getByRole("radio", { name: /203\.0\.113\.11/ }));
    await ue.click(await within(dialog).findByRole("radio", { name: "acct-b" }));
    await ue.click(submit);
    const done = await screen.findByRole("dialog", { name: "The new IP is in place" });
    expect(done).toHaveTextContent("ada now has 203.0.113.11 as the default. 203.0.113.50 is still allocated: reclaim it when the user has switched over.");
    expect(server.calls.filter((c) => c.key === `POST /allocations/${active.id}/replace`).map((c) => c.body)).toEqual([
      { ip_id: ipA.id, credential_id: credA.id, expires_at: null },
      { ip_id: ipB.id, credential_id: credB.id, expires_at: null },
    ]);
  });

  it("disables every change for a read-only role", async () => {
    fakeServer(lists);
    const ue = userEvent.setup();
    renderPage(<AllocationsPage />, { session: readOnly, path: "/allocations" });
    const table = await screen.findByRole("table", { name: "IP allocations" });
    // The menus of a row open for anyone; what is in them is what cannot be used.
    const menus = within(table).getAllByRole("button").filter((b) => b.getAttribute("aria-haspopup") === "menu");
    for (const button of [screen.getByRole("button", { name: "Allocate an IP" }), ...within(table).getAllByRole("button").filter((b) => !menus.includes(b))]) {
      expectUnusable(button, READ_ONLY);
    }
    for (const more of menus.filter((b) => b.getAttribute("aria-label")?.startsWith("More actions: "))) {
      await ue.click(more);
      for (const item of screen.getAllByRole("menuitem")) expectUnusable(item, READ_ONLY, item.getAttribute("aria-label") ?? "");
      await ue.keyboard("{Escape}");
    }
  });
});
