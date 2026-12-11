// Lists with their filters in the address, and what they say while they load or fail (docs/plan/M3n-plan.md 2.1, 2.2).
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useEffect } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Schemas } from "../api/client";
import { BUSY_AFTER_MS, BUSY_AT_LEAST_MS } from "../components/app/ListState";
import { useToastStore } from "../components/ui";
import { useLangStore } from "../i18n";
import { SETTLE_MS } from "../lib/useListFilters";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { setCsrfToken } from "../api/client";
import { useAuthStore, type Session } from "../auth/store";
import { renderPage, renderWithApp } from "../test/render";
import { apiError, fakeServer, session } from "../test/server";
import { AuditPage } from "./audit/AuditPage";
import { LoginLogsPage } from "./audit/LoginLogsPage";

const REQUEST = "0193a000-0000-7000-8000-0000000000bb";
const ACTOR = "0193a000-0000-7000-8000-00000000000a";
const auditor = session(["audit:read"], ["auditor"]);

beforeEach(() => {
  useLangStore.setState({ choice: "en" });
  useToastStore.setState({ toasts: [] });
});
afterEach(() => {
  vi.unstubAllGlobals();
});

function entry(over: Partial<Schemas["AuditEntry"]> = {}): Schemas["AuditEntry"] {
  return { id: crypto.randomUUID(), occurred_at: "2026-12-02T02:00:00Z", actor_type: "admin", actor_id: ACTOR, actor_name: "nina", action: "user.disable", resource_type: "user", resource_id: "0193a000-0000-7000-8000-0000000000aa", result: "success", before: null, after: null, source_ip: "198.51.100.7", request_id: REQUEST, ...over } as Schemas["AuditEntry"];
}
function log(over: Partial<Schemas["LoginLog"]> = {}): Schemas["LoginLog"] {
  return { id: crypto.randomUUID(), occurred_at: "2026-12-02T02:00:00Z", subject_type: "admin", login_name: "nina", result: "success", reason: "", source_ip: "198.51.100.7", ...over } as Schemas["LoginLog"];
}

/** Every address the page had; and a way to leave the page and come back. */
const visits: string[] = [];
function Probe() {
  const location = useLocation();
  const navigate = useNavigate();
  useEffect(() => {
    visits.push(location.search);
  }, [location]);
  return (
    <>
      <button onClick={() => void navigate("/elsewhere")}>leave</button>
      <button onClick={() => void navigate(-1)}>back</button>
    </>
  );
}
const withProbe = (page: React.ReactNode) => (
  <>
    {page}
    <Probe />
  </>
);
/** A page at "/" and another one to leave for, both with the probe. */
function renderLeaving(page: React.ReactNode, route: string) {
  setCsrfToken(auditor.csrf_token);
  useAuthStore.setState({ status: "authenticated", session: auditor as Session, loadError: null });
  return renderWithApp(
    <Routes>
      <Route path="/" element={withProbe(page)} />
      <Route path="*" element={withProbe(<p>other page</p>)} />
    </Routes>,
    route,
  );
}
const wait = (ms: number) => act(() => new Promise((r) => setTimeout(r, ms)));

/** A response held until the test lets it go. */
function held<T>() {
  let release!: (value: T) => void;
  const promise = new Promise<T>((r) => (release = r));
  return { promise, release };
}

describe("a list while it loads", () => {
  it("is busy at once, shows the bar only after a moment and then for a while, keeps its page buttons, and says what it found", async () => {
    const pending: Array<ReturnType<typeof held<{ body: unknown }>>> = [];
    fakeServer({
      "GET /login-logs": (_b, { url }) => {
        if (!url.searchParams.get("result")) return { body: { items: [log(), log()], next_cursor: "c2" } };
        const h = held<{ body: unknown }>();
        pending.push(h);
        return h.promise;
      },
    });
    const ue = userEvent.setup();
    renderPage(withProbe(<LoginLogsPage />), { session: auditor });
    const table = await screen.findByRole("table", { name: "Sign-in log" });
    // The first page is not news.
    expect(screen.getByRole("status")).toHaveTextContent("");
    const region = table.closest("[aria-busy], .relative")!;

    await ue.selectOptions(screen.getByLabelText("Result"), "failure");
    expect(region).toHaveAttribute("aria-busy", "true");
    expect(screen.queryByTestId("list-progress")).not.toBeInTheDocument();
    // The page buttons look as they did, and do nothing meanwhile.
    expect(screen.getByRole("button", { name: "Next" })).toBeEnabled();
    await wait(BUSY_AFTER_MS + 30);
    expect(screen.getByTestId("list-progress")).toBeInTheDocument();
    expect(screen.getByRole("table", { name: "Sign-in log" })).toBeInTheDocument();

    await act(async () => pending[0]!.release({ body: { items: [log({ result: "failure" })], next_cursor: null } }));
    await waitFor(() => expect(region).not.toHaveAttribute("aria-busy"));
    // The bar stays a moment, so it does not just flicker.
    expect(screen.getByTestId("list-progress")).toBeInTheDocument();
    await wait(BUSY_AT_LEAST_MS);
    expect(screen.queryByTestId("list-progress")).not.toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("Updated, showing 1");
    expect(visits[visits.length - 1]).toBe("?result=failure");
  });

  it("shows no bar for an answer within the moment", async () => {
    fakeServer({ "GET /login-logs": async () => (await new Promise((r) => setTimeout(r, 40)), { body: { items: [log()], next_cursor: null } }) });
    const ue = userEvent.setup();
    renderPage(<LoginLogsPage />, { session: auditor });
    await screen.findByRole("table", { name: "Sign-in log" });
    let seen = false;
    const watch = setInterval(() => (seen ||= screen.queryByTestId("list-progress") !== null), 5);
    await ue.selectOptions(screen.getByLabelText("Result"), "failure");
    await wait(BUSY_AFTER_MS + BUSY_AT_LEAST_MS);
    clearInterval(watch);
    expect(seen).toBe(false);
  });

  it("says nothing for another page, and keeps the list under a notice when the next one fails", async () => {
    let fail = false;
    fakeServer({
      "GET /login-logs": (_b, { url }) => {
        if (fail) return apiError("INTERNAL", 500);
        return { body: { items: [log({ login_name: url.searchParams.get("cursor") ? "page-two" : "page-one" })], next_cursor: url.searchParams.get("cursor") ? null : "c2" } };
      },
    });
    const ue = userEvent.setup();
    renderPage(<LoginLogsPage />, { session: auditor });
    await screen.findByText("page-one");
    await ue.click(screen.getByRole("button", { name: "Next" }));
    await screen.findByText("page-two");
    expect(screen.getByRole("status")).toHaveTextContent("");

    fail = true;
    await ue.selectOptions(screen.getByLabelText("Result"), "failure");
    const notice = await screen.findByRole("alert");
    expect(notice).toHaveTextContent("The list could not be updated");
    expect(notice).toHaveTextContent("req-123");
    // The list on screen stays; nothing is said about it.
    expect(screen.getByText("page-two")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("");
    fail = false;
    await ue.click(within(notice).getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument());
  });
});

describe("filters in the address", () => {
  it("opens the sign-in log filtered by its address, and keeps the page of the list when coming back", async () => {
    const asked: Record<string, string>[] = [];
    fakeServer({
      "GET /login-logs": (_b, { url }) => {
        asked.push(Object.fromEntries(url.searchParams));
        return { body: { items: [log({ login_name: url.searchParams.get("cursor") ? "page-two" : "page-one" })], next_cursor: url.searchParams.get("cursor") ? null : "c2" } };
      },
    });
    const ue = userEvent.setup();
    renderLeaving(<LoginLogsPage />, "/?result=failure&subject=nobody");
    await screen.findByText("page-one");
    // What a filter cannot take is dropped.
    expect(asked[0]).toEqual({ result: "failure", page_size: "20" });
    expect(screen.getByLabelText("Result")).toHaveValue("failure");
    await ue.click(screen.getByRole("button", { name: "Next" }));
    await screen.findByText("page-two");
    await ue.click(screen.getByRole("button", { name: "leave" }));
    await screen.findByText("other page");
    await ue.click(screen.getByRole("button", { name: "back" }));
    expect(await screen.findByText("page-two")).toBeInTheDocument();
    expect(screen.getByLabelText("Result")).toHaveValue("failure");
    expect(asked[asked.length - 1]).toEqual({ result: "failure", cursor: "c2", page_size: "20" });
  });

  it("starts from the first page after a reload, though the browser kept the history entry's cursors", async () => {
    const asked: Record<string, string>[] = [];
    fakeServer({ "GET /login-logs": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), { body: { items: [log()], next_cursor: null } }) });
    setCsrfToken(auditor.csrf_token);
    useAuthStore.setState({ status: "authenticated", session: auditor as Session, loadError: null });
    // As a reload finds it: the entry's state, written by the console's previous load.
    const entry = { pathname: "/", search: "?result=failure", state: { cursors: { key: JSON.stringify({ subject_type: "", result: "failure" }), cursors: ["c2"], load: "an-earlier-load" } } };
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter initialEntries={[entry]}>
          <LoginLogsPage />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    await screen.findByRole("table", { name: "Sign-in log" });
    expect(asked).toEqual([{ result: "failure", page_size: "20" }]);
  });

  it("keeps the audit log's filters after leaving the page and coming back", async () => {
    const asked: Record<string, string>[] = [];
    fakeServer({ "GET /audit-logs": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), { body: { items: [entry()], next_cursor: null } }) });
    const ue = userEvent.setup();
    renderLeaving(<AuditPage />, "/");
    await screen.findByRole("table", { name: "Audit log" });
    await ue.selectOptions(screen.getByLabelText("Result"), "failure");
    await waitFor(() => expect(visits[visits.length - 1]).toBe("?result=failure"));
    await ue.click(screen.getByRole("button", { name: "leave" }));
    await screen.findByText("other page");
    await ue.click(screen.getByRole("button", { name: "back" }));
    await screen.findByRole("table", { name: "Audit log" });
    expect(screen.getByLabelText("Result")).toHaveValue("failure");
    expect(asked[asked.length - 1]).toMatchObject({ result: "failure" });
  });

  it("asks once for an ID typed, never without it while it is being changed, and shows the request's entries in one change of the address", async () => {
    const asked: Record<string, string>[] = [];
    fakeServer({ "GET /audit-logs": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), { body: { items: [entry()], next_cursor: null } }) });
    const ue = userEvent.setup();
    renderPage(withProbe(<AuditPage />), { session: auditor, route: "/?result=failure" });
    await screen.findByRole("table", { name: "Audit log" });
    const box = screen.getByRole("searchbox", { name: "Object or request ID" });
    await ue.type(box, REQUEST);
    await wait(SETTLE_MS + 50);
    expect(asked.filter((q) => q.object_or_request_id === REQUEST)).toHaveLength(1);
    const count = asked.length;
    // One character less is not an ID: the last one stays in force.
    await ue.type(box, "{Backspace}");
    await wait(SETTLE_MS + 50);
    expect(asked.length).toBe(count);
    expect(screen.getByText("An ID looks like 0193a000-0000-7000-8000-000000000001.")).toBeInTheDocument();

    await ue.click(screen.getByRole("button", { name: "Details of Disable a user" }));
    const before = visits.length;
    await ue.click(within(screen.getByRole("dialog", { name: "Details" })).getByRole("button", { name: "Show every entry of this request" }));
    await waitFor(() => expect(visits[visits.length - 1]).toBe(`?id=${REQUEST}`));
    expect(visits.length).toBe(before + 1);
    expect(box).toHaveValue(REQUEST);
  });

  it("works out where a preset time range starts once, and names an admin without the list of admins by the start of the ID", async () => {
    const asked: Record<string, string>[] = [];
    fakeServer({ "GET /audit-logs": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), { body: { items: [entry()], next_cursor: null } }) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: auditor, route: `/?range=7d&actor=${ACTOR}` });
    await screen.findByRole("table", { name: "Audit log" });
    expect(asked[0]).toMatchObject({ actor_id: ACTOR });
    expect(screen.getByRole("button", { name: `Stop filtering by ${ACTOR.slice(0, 8)}` })).toBeInTheDocument();
    const from = asked[0]!.from;
    await ue.selectOptions(screen.getByLabelText("Result"), "failure");
    await ue.selectOptions(screen.getByLabelText("Result"), "success");
    await waitFor(() => expect(asked[asked.length - 1]).toMatchObject({ result: "success" }));
    expect(new Set(asked.map((q) => q.from))).toEqual(new Set([from]));
  });
});
