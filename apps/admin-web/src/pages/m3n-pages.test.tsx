// Every list page keeps its filters in the address, and asks once for what is typed (docs/plan/M3n-plan.md 2.1, task M3n-FE3).
import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useEffect, type ReactNode } from "react";
import { Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { beforeEach, describe, expect, it } from "vitest";
import { setCsrfToken } from "../api/client";
import { useAuthStore, type Session } from "../auth/store";
import { useToastStore } from "../components/ui";
import { useLangStore } from "../i18n";
import { SETTLE_MS } from "../lib/useListFilters";
import { renderWithApp } from "../test/render";
import { fakeServer, session } from "../test/server";
import { AllocationsPage } from "./allocations/AllocationsPage";
import { CredentialsPage } from "./credentials/CredentialsPage";
import { DevicesPage } from "./devices/DevicesPage";
import { IpsPage } from "./ips/IpsPage";
import { NodesPage } from "./nodes/NodesPage";
import { UsersPage } from "./users/UsersPage";

beforeEach(() => {
  useLangStore.setState({ choice: "en" });
  useToastStore.setState({ toasts: [] });
});

/** Every address the page had; and a way to leave it and come back. */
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

type Case = {
  name: string;
  page: ReactNode;
  path: string;
  api: string;
  permissions: string[];
  /** A drop-down filter to set: its label, the value picked, and how it reads in the address and the request. */
  pick?: { label: string; value: string; address: string; request: Record<string, string> };
};

const cases: Case[] = [
  { name: "users", page: <UsersPage />, path: "/users", api: "/users", permissions: ["user:read"], pick: { label: "Status", value: "disabled", address: "status=disabled", request: { status: "disabled" } } },
  { name: "devices", page: <DevicesPage />, path: "/devices", api: "/devices", permissions: ["device:read"], pick: { label: "Status", value: "unbound", address: "status=unbound", request: { status: "unbound" } } },
  { name: "IP pool", page: <IpsPage />, path: "/ips", api: "/ips", permissions: ["ip:read"], pick: { label: "Status", value: "maintenance", address: "status=maintenance", request: { status: "maintenance" } } },
  { name: "IP allocations", page: <AllocationsPage />, path: "/allocations", api: "/allocations", permissions: ["allocation:read"], pick: { label: "Status", value: "revoking", address: "status=revoking", request: { status: "revoking" } } },
  { name: "nodes", page: <NodesPage />, path: "/nodes", api: "/nodes", permissions: ["node:read"] },
  { name: "credentials", page: <CredentialsPage />, path: "/credentials", api: "/credentials", permissions: ["credential:read"], pick: { label: "Allocated", value: "yes", address: "allocated=yes", request: { allocated: "true" } } },
];

function renderAt(c: Case) {
  const s = session(c.permissions, ["super_admin"]);
  setCsrfToken(s.csrf_token);
  useAuthStore.setState({ status: "authenticated", session: s as Session, loadError: null });
  visits.length = 0;
  return renderWithApp(
    <Routes>
      <Route
        path={c.path}
        element={
          <>
            {c.page}
            <Probe />
          </>
        }
      />
      <Route
        path="*"
        element={
          <>
            <p>other page</p>
            <Probe />
          </>
        }
      />
    </Routes>,
    c.path,
  );
}

describe.each(cases)("the $name list", (c) => {
  it("asks once for what is typed, keeps it and the filters in the address, and has them again after leaving and coming back", async () => {
    const asked: Record<string, string>[] = [];
    // The list's own requests, a page of 20; not another count the page asks for (allocations waiting for upstream).
    fakeServer({ [`GET ${c.api}`]: (_b, { url }) => (url.searchParams.get("page_size") === "20" && asked.push(Object.fromEntries(url.searchParams)), { body: { items: [], next_cursor: null } }) });
    const ue = userEvent.setup();
    renderAt(c);
    await waitFor(() => expect(asked.length).toBeGreaterThan(0));
    const count = asked.length;
    await ue.type(screen.getByRole("searchbox", { name: "Search" }), "ada lovelace");
    await act(() => new Promise((r) => setTimeout(r, SETTLE_MS + 100)));
    // One request for the whole of it, none on the way.
    expect(asked.slice(count)).toEqual([expect.objectContaining({ q: "ada lovelace" })]);
    if (c.pick) {
      await ue.selectOptions(screen.getByLabelText(c.pick.label, { selector: "select" }), c.pick.value);
      await waitFor(() => expect(asked[asked.length - 1]).toMatchObject({ q: "ada lovelace", ...c.pick!.request }));
    }
    const address = `?q=ada+lovelace${c.pick ? `&${c.pick.address}` : ""}`;
    await waitFor(() => expect(visits[visits.length - 1]).toBe(address));

    await ue.click(screen.getByRole("button", { name: "leave" }));
    await screen.findByText("other page");
    const before = asked.length;
    await ue.click(screen.getByRole("button", { name: "back" }));
    await waitFor(() => expect(screen.getByRole("searchbox", { name: "Search" })).toHaveValue("ada lovelace"));
    expect(visits[visits.length - 1]).toBe(address);
    if (c.pick) expect(screen.getByLabelText(c.pick.label, { selector: "select" })).toHaveValue(c.pick.value);
    // Asked for again as it was, if at all (a cached answer may do).
    for (const q of asked.slice(before)) expect(q).toMatchObject({ q: "ada lovelace", ...(c.pick?.request ?? {}) });
  });
});
