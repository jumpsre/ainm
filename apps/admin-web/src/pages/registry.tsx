import type { ReactNode } from "react";
import type { MessageKey } from "../i18n";
import { DashboardPage } from "./dashboard/DashboardPage";
import { DevicesPage } from "./devices/DevicesPage";
import { UserDetailPage } from "./users/UserDetailPage";
import { UsersPage } from "./users/UsersPage";

export type NavGroup = "overview" | "users" | "resources" | "system";

export type PageEntry = {
  /** Route path, relative to the console root. */
  path: string;
  /** Where the page sits in the navigation. Pages without a group are reached from other pages. */
  group?: NavGroup;
  label: MessageKey;
  /** The contract permission needed to open the page. None means any signed-in admin. */
  permission?: string;
  element: ReactNode;
};

/**
 * Every page of the console. The navigation and the router are both built
 * from this list, so an entry that is not here is neither linked nor routed.
 * Later tasks add their pages here.
 */
export const pages: PageEntry[] = [
  { path: "/", group: "overview", label: "nav.dashboard", permission: "dashboard:read", element: <DashboardPage /> },
  { path: "/users", group: "users", label: "nav.users", permission: "user:read", element: <UsersPage /> },
  { path: "/users/:id", label: "nav.users", permission: "user:read", element: <UserDetailPage /> },
  { path: "/devices", group: "users", label: "nav.devices", permission: "device:read", element: <DevicesPage /> },
];

export const groupOrder: NavGroup[] = ["overview", "users", "resources", "system"];

export const groupLabels: Record<NavGroup, MessageKey> = {
  overview: "nav.group.overview",
  users: "nav.group.users",
  resources: "nav.group.resources",
  system: "nav.group.system",
};
