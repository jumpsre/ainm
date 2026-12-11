import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Link, useParams } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Console } from "../App";
import { useAuthStore } from "../auth/store";
import { useLangStore } from "../i18n";
import type { PageEntry } from "../pages/registry";
import { renderWithApp } from "../test/render";
import { fakeServer, session } from "../test/server";
import { useThemeStore } from "../theme/theme";
import { locate, scrollToShow, visibleNav } from "./AppLayout";
import { useCrumb } from "./crumb";

/** A detail page that knows the name of what it shows only for device 8. */
function DeviceDetail() {
  const { id } = useParams();
  useCrumb(id === "8" ? "Ada's laptop" : undefined);
  return (
    <p>
      device detail <Link to="/devices/7">device 7</Link> <Link to="/devices/8">device 8</Link>
    </p>
  );
}

const pages: PageEntry[] = [
  { path: "/", group: "overview", label: "nav.dashboard", element: <p>home page</p> },
  { path: "/users", group: "users", label: "nav.group.users", permission: "user:read", element: <p>users page</p> },
  { path: "/audit", group: "system", label: "nav.group.system", permission: "audit:read", element: <p>audit page</p> },
  { path: "/devices", group: "users", label: "nav.devices", icon: "devices", permission: "device:read", element: <p>devices page</p> },
  { path: "/devices/import", label: "nav.devices", crumb: "ipImport.title", permission: "device:read", element: <p>import page</p> },
  { path: "/devices/:id", label: "nav.devices", permission: "device:read", element: <DeviceDetail /> },
  { path: "/account", label: "nav.account", element: <p>account page</p> },
];

function renderAt(path: string, permissions: string[]) {
  fakeServer({ "GET /auth/me": () => ({ body: session(permissions) }) });
  return renderWithApp(<Console pages={pages} />, path);
}

afterEach(() => {
  vi.restoreAllMocks();
});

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
    // The menu stays on the left; details open on the right (docs/plan/M3m-plan.md 2).
    expect(drawer).toHaveAttribute("data-side", "left");
    expect(drawer).toHaveClass("drawer-from-left");
    await user.click(within(drawer).getByRole("link", { name: "Users" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(await screen.findByText("users page")).toBeInTheDocument();
  });
});

describe("the frame", () => {
  it("shows the hierarchy: brand, group headings, icons and the current page", async () => {
    renderAt("/devices", ["user:read", "device:read"]);
    const nav = (await screen.findAllByRole("navigation", { name: "Main navigation" }))[0]!;
    expect(screen.getByText("Admin console")).toBeInTheDocument();
    expect(within(nav).getByText("Overview")).toBeInTheDocument();
    const current = within(nav).getByRole("link", { name: "Devices" });
    expect(current).toHaveAttribute("aria-current", "page");
    expect(current.querySelector("svg")).not.toBeNull();
    expect(within(current).getByTestId("nav-indicator")).toBeInTheDocument();
    expect(within(nav).getAllByTestId("nav-indicator")).toHaveLength(1);
    expect(within(nav).getByRole("link", { name: "Operations console" })).not.toHaveAttribute("aria-current");
    // My account is in the account menu, not in the navigation.
    expect(within(nav).queryByRole("link", { name: "My account" })).not.toBeInTheDocument();
  });

  it("says where the admin is in the breadcrumb, a detail page under its list's group", async () => {
    expect(locate(pages, "/devices/7")).toEqual({ group: "users", label: "nav.devices" });
    expect(locate(pages, "/account")).toEqual({ group: undefined, label: "nav.account" });
    expect(locate(pages, "/nowhere")).toBeNull();
    renderAt("/devices/7", ["device:read"]);
    const crumbs = await screen.findByRole("navigation", { name: "Where you are" });
    expect(within(crumbs).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["Users", "Devices"]);
    expect(within(crumbs).getByText("Devices")).toHaveAttribute("aria-current", "page");
  });

  it("ends the breadcrumb with what a detail page shows, once it is known, under a link to its list", async () => {
    const user = userEvent.setup();
    renderAt("/devices/8", ["device:read"]);
    const crumbs = await screen.findByRole("navigation", { name: "Where you are" });
    expect(await within(crumbs).findByText("Ada's laptop")).toHaveAttribute("aria-current", "page");
    expect(within(crumbs).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["Users", "Devices", "Ada's laptop"]);
    expect(within(crumbs).getByRole("link", { name: "Devices" })).toHaveAttribute("href", "/devices");
    // On a phone only the last step: the group and the list are hidden below the md width.
    const [group, list] = within(crumbs).getAllByRole("listitem");
    expect(group).toHaveClass("hidden", "md:flex");
    expect(list).toHaveClass("hidden", "md:flex");
    // Another device whose name is not known: the breadcrumb ends at the list, without the name of the one before.
    await user.click(screen.getByRole("link", { name: "device 7" }));
    await screen.findByText("device detail", { exact: false });
    expect(within(crumbs).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["Users", "Devices"]);
    expect(within(crumbs).getByText("Devices")).toHaveAttribute("aria-current", "page");
    expect(crumbs).not.toHaveTextContent("Ada's laptop");
  });

  it("ends the breadcrumb of a page below a list with its own name", async () => {
    renderAt("/devices/import", ["device:read"]);
    const crumbs = await screen.findByRole("navigation", { name: "Where you are" });
    expect(within(crumbs).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["Users", "Devices", "Import IP resources"]);
    expect(within(crumbs).getByText("Import IP resources")).toHaveAttribute("aria-current", "page");
  });

  it("keeps the current page in view in a list taller than the screen, moving only the list", async () => {
    // Where the list would put each item: the current one far below what shows.
    expect(scrollToShow({ scrollTop: 0, clientHeight: 300 }, { offsetTop: 500, offsetHeight: 40 })).toBe(240);
    expect(scrollToShow({ scrollTop: 400, clientHeight: 300 }, { offsetTop: 100, offsetHeight: 40 })).toBe(100);
    expect(scrollToShow({ scrollTop: 50, clientHeight: 300 }, { offsetTop: 100, offsetHeight: 40 })).toBe(50);
    // With room around it.
    expect(scrollToShow({ scrollTop: 0, clientHeight: 300 }, { offsetTop: 500, offsetHeight: 40 }, 16)).toBe(256);
    expect(scrollToShow({ scrollTop: 400, clientHeight: 300 }, { offsetTop: 10, offsetHeight: 40 }, 16)).toBe(0);
    // And the sidebar does it when a page opens.
    const top = vi.spyOn(HTMLElement.prototype, "offsetTop", "get").mockImplementation(function (this: HTMLElement) {
      return this.getAttribute("aria-current") === "page" ? 500 : 0;
    });
    const height = vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(40);
    const client = vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(300);
    const scrolled = vi.spyOn(HTMLElement.prototype, "scrollTop", "set");
    const user = userEvent.setup();
    renderAt("/devices", ["device:read"]);
    const nav = (await screen.findAllByRole("navigation", { name: "Main navigation" }))[0]!;
    expect(scrolled).toHaveBeenCalledWith(256);
    // And again when another page opens.
    scrolled.mockClear();
    await user.click(within(nav).getByRole("link", { name: "Operations console" }));
    await screen.findByText("home page");
    expect(scrolled).toHaveBeenCalledWith(256);
    for (const spy of [top, height, client, scrolled]) spy.mockRestore();
  });

  it("opens My account from the account menu, which shows the admin's name and roles", async () => {
    const user = userEvent.setup();
    renderAt("/", []);
    const account = (await screen.findByTestId("current-admin")).closest("button")!;
    expect(account).toHaveAttribute("aria-haspopup", "menu");
    expect(account).toHaveAttribute("aria-expanded", "false");
    expect(account).toHaveTextContent("Test Admin");
    expect(account).toHaveTextContent("Read-only auditor");
    await user.click(account);
    expect(account).toHaveAttribute("aria-expanded", "true");
    const menu = screen.getByRole("menu");
    expect(within(menu).getByRole("menuitem", { name: "Sign out" })).toBeInTheDocument();
    // The menu is named by its button.
    expect(menu).toHaveAccessibleName(/Test Admin/);
    await user.click(within(menu).getByRole("menuitem", { name: "My account" }));
    expect(await screen.findByText("account page")).toBeInTheDocument();
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(account).toHaveFocus();
    // Tab closes the menu and leaves focus on its button.
    await user.click(account);
    await user.tab();
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(account).toHaveFocus();
  });

  it("works a menu from the keyboard and gives focus back to its button", async () => {
    const user = userEvent.setup();
    renderAt("/", []);
    const button = await screen.findByRole("button", { name: "Theme: System" });
    button.focus();
    await user.keyboard("{Enter}");
    // The chosen item has focus first.
    expect(screen.getByRole("menuitemradio", { name: "System" })).toHaveFocus();
    expect(screen.getByRole("menuitemradio", { name: "System" })).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitemradio", { name: "Light" })).toHaveFocus();
    await user.keyboard("{ArrowUp}{ArrowUp}");
    expect(screen.getByRole("menuitemradio", { name: "Dark" })).toHaveFocus();
    await user.keyboard("{Home}");
    expect(screen.getByRole("menuitemradio", { name: "System" })).toHaveFocus();
    await user.keyboard("{End}{Enter}");
    expect(document.documentElement).toHaveAttribute("data-theme", "dark");
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    const dark = screen.getByRole("button", { name: "Theme: Dark" });
    expect(dark).toHaveFocus();
    // Escape closes without choosing; a click outside closes too.
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menu")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(dark).toHaveFocus();
    await user.click(dark);
    expect(screen.getByRole("menu")).toBeInTheDocument();
    await user.click(screen.getByText("home page"));
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(document.documentElement).toHaveAttribute("data-theme", "dark");
  });

  it("closes only the menu, not the drawer, on Escape", async () => {
    const user = userEvent.setup();
    renderAt("/", []);
    await user.click(await screen.findByRole("button", { name: "Menu" }));
    const drawer = screen.getByRole("dialog", { name: "AI Network Manager" });
    await user.click(within(drawer).getByTestId("current-admin").closest("button")!);
    expect(within(drawer).getByRole("menu")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(within(drawer).queryByRole("menu")).not.toBeInTheDocument();
    expect(screen.getByRole("dialog", { name: "AI Network Manager" })).toBeInTheDocument();
  });
});

describe("preferences", () => {
  it("switches the language of the whole console", async () => {
    const user = userEvent.setup();
    renderAt("/", []);
    await user.click(await screen.findByRole("button", { name: "Language: English" }));
    await user.click(screen.getByRole("menuitemradio", { name: "简体中文" }));
    expect(screen.getAllByRole("navigation", { name: "主导航" }).length).toBeGreaterThan(0);
    expect(document.documentElement.lang).toBe("zh-CN");
    expect(localStorage.getItem("anm.lang")).toBe("zh");
    await user.click(screen.getByTestId("current-admin").closest("button")!);
    expect(screen.getByRole("menuitem", { name: "退出登录" })).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "语言: 简体中文" }));
    expect(screen.getByRole("menuitemradio", { name: "简体中文" })).toHaveAttribute("aria-checked", "true");
    await user.click(screen.getByRole("menuitemradio", { name: "English" }));
    expect(screen.getByRole("button", { name: "Language: English" })).toBeInTheDocument();
    await user.click(screen.getByTestId("current-admin").closest("button")!);
    expect(screen.getByRole("menuitem", { name: "Sign out" })).toBeInTheDocument();
  });

  it("applies the chosen theme to the document and remembers it", async () => {
    const user = userEvent.setup();
    renderAt("/", []);
    const choose = async (from: string, to: string) => {
      await user.click(screen.getByRole("button", { name: `Theme: ${from}` }));
      await user.click(screen.getByRole("menuitemradio", { name: to }));
    };
    await screen.findByRole("button", { name: "Theme: System" });
    expect(document.documentElement).not.toHaveAttribute("data-theme");
    await choose("System", "Dark");
    expect(document.documentElement).toHaveAttribute("data-theme", "dark");
    expect(localStorage.getItem("anm.theme")).toBe("dark");
    await choose("Dark", "Light");
    expect(document.documentElement).toHaveAttribute("data-theme", "light");
    await choose("Light", "System");
    expect(document.documentElement).not.toHaveAttribute("data-theme");
    expect(localStorage.getItem("anm.theme")).toBeNull();
  });
});
