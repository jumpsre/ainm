import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it } from "vitest";
import { Console } from "../App";
import { useAuthStore } from "../auth/store";
import { useLangStore } from "../i18n";
import type { PageEntry } from "../pages/registry";
import { fakeServer, session } from "../test/server";
import { useThemeStore } from "../theme/theme";
import { visibleNav } from "./AppLayout";

const pages: PageEntry[] = [
  { path: "/", group: "overview", label: "nav.home", element: <p>home page</p> },
  { path: "/users", group: "users", label: "nav.group.users", permission: "user:read", element: <p>users page</p> },
  { path: "/audit", group: "system", label: "nav.group.system", permission: "audit:read", element: <p>audit page</p> },
];

function renderAt(path: string, permissions: string[]) {
  fakeServer({ "GET /auth/me": () => ({ body: session(permissions) }) });
  return render(
    <MemoryRouter initialEntries={[path]}>
      <Console pages={pages} />
    </MemoryRouter>,
  );
}

beforeEach(() => {
  useAuthStore.setState({ status: "loading", session: null });
  useLangStore.setState({ choice: "en" });
  useThemeStore.setState({ choice: "system" });
});

describe("navigation", () => {
  it("lists only the pages the admin may read", () => {
    const groups = visibleNav(pages, ["user:read"]);
    expect(groups.map((g) => g.group)).toEqual(["overview", "users"]);
    expect(visibleNav(pages, []).map((g) => g.group)).toEqual(["overview"]);
    expect(visibleNav(pages, ["user:read", "audit:read"]).flatMap((g) => g.items.map((i) => i.path))).toEqual(["/", "/users", "/audit"]);
  });

  it("shows no link to a page the admin may not read", async () => {
    renderAt("/", ["user:read"]);
    const nav = (await screen.findAllByRole("navigation", { name: "Main navigation" }))[0]!;
    expect(within(nav).getByRole("link", { name: "Users" })).toBeInTheDocument();
    expect(within(nav).queryByRole("link", { name: "System" })).not.toBeInTheDocument();
  });

  it("says so when a page is opened directly without the permission", async () => {
    renderAt("/audit", ["user:read"]);
    expect(await screen.findByRole("heading", { name: "You don't have access to this page" })).toBeInTheDocument();
    expect(screen.queryByText("audit page")).not.toBeInTheDocument();
  });

  it("opens a page the admin may read, and a not-found page for an unknown path", async () => {
    const { unmount } = renderAt("/users", ["user:read"]);
    expect(await screen.findByText("users page")).toBeInTheDocument();
    unmount();
    useAuthStore.setState({ status: "loading", session: null });
    renderAt("/nowhere", []);
    expect(await screen.findByRole("heading", { name: "Page not found" })).toBeInTheDocument();
  });

  it("opens the navigation in a drawer from the menu button", async () => {
    const user = userEvent.setup();
    renderAt("/", ["user:read"]);
    await user.click(await screen.findByRole("button", { name: "Menu" }));
    const drawer = screen.getByRole("dialog", { name: "AI Network Manager" });
    await user.click(within(drawer).getByRole("link", { name: "Users" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(await screen.findByText("users page")).toBeInTheDocument();
  });
});

describe("preferences", () => {
  it("switches the language of the whole console", async () => {
    const user = userEvent.setup();
    renderAt("/", []);
    await user.selectOptions(await screen.findByLabelText("Language"), "zh");
    expect(screen.getByRole("button", { name: "退出登录" })).toBeInTheDocument();
    expect(document.documentElement.lang).toBe("zh-CN");
    expect(localStorage.getItem("anm.lang")).toBe("zh");
    await user.selectOptions(screen.getByLabelText("语言"), "en");
    expect(screen.getByRole("button", { name: "Sign out" })).toBeInTheDocument();
  });

  it("applies the chosen theme to the document and remembers it", async () => {
    const user = userEvent.setup();
    renderAt("/", []);
    const select = await screen.findByLabelText("Theme");
    expect(document.documentElement).not.toHaveAttribute("data-theme");
    await user.selectOptions(select, "dark");
    expect(document.documentElement).toHaveAttribute("data-theme", "dark");
    expect(localStorage.getItem("anm.theme")).toBe("dark");
    await user.selectOptions(select, "light");
    expect(document.documentElement).toHaveAttribute("data-theme", "light");
    await user.selectOptions(select, "system");
    expect(document.documentElement).not.toHaveAttribute("data-theme");
    expect(localStorage.getItem("anm.theme")).toBeNull();
  });
});
