import type { ReactNode } from "react";
import type { MessageKey } from "../i18n";
import type { IconName } from "../layout/icons";
import { AccountPage } from "./account/AccountPage";
import { AdminsPage } from "./admins/AdminsPage";
import { AllocationsPage } from "./allocations/AllocationsPage";
import { AuditPage } from "./audit/AuditPage";
import { LoginLogsPage } from "./audit/LoginLogsPage";
import { CredentialsPage } from "./credentials/CredentialsPage";
import { DashboardPage } from "./dashboard/DashboardPage";
import { DevicesPage } from "./devices/DevicesPage";
import { IpImportPage } from "./ips/IpImportPage";
import { IpsPage } from "./ips/IpsPage";
import { NodesPage } from "./nodes/NodesPage";
import { PanelsPage } from "./panels/PanelsPage";
import { PolicyPage } from "./policy/PolicyPage";
import { SettingsPage } from "./settings/SettingsPage";
import { UserDetailPage } from "./users/UserDetailPage";
import { UsersPage } from "./users/UsersPage";

export type NavGroup = "overview" | "users" | "resources" | "policy" | "system";

export type PageEntry = {
  /** Route path, relative to the console root. */
  path: string;
  /** Where the page sits in the navigation. Pages without a group are reached from other pages. */
  group?: NavGroup;
  label: MessageKey;
  /** The navigation's icon for the page. */
  icon?: IconName;
  /** A page below a list: the breadcrumb's last step, after the list. */
  crumb?: MessageKey;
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
  { path: "/", group: "overview", label: "nav.dashboard", icon: "dashboard", permission: "dashboard:read", element: <DashboardPage /> },
  { path: "/users", group: "users", label: "nav.users", icon: "users", permission: "user:read", element: <UsersPage /> },
  { path: "/users/:id", label: "nav.users", permission: "user:read", element: <UserDetailPage /> },
  { path: "/devices", group: "users", label: "nav.devices", icon: "devices", permission: "device:read", element: <DevicesPage /> },
  { path: "/ips", group: "resources", label: "nav.ips", icon: "globe", permission: "ip:read", element: <IpsPage /> },
  { path: "/ips/import", label: "nav.ips", crumb: "ipImport.title", permission: "ip:write", element: <IpImportPage /> },
  { path: "/allocations", group: "resources", label: "nav.allocations", icon: "allocations", permission: "allocation:read", element: <AllocationsPage /> },
  { path: "/nodes", group: "resources", label: "nav.nodes", icon: "nodes", permission: "node:read", element: <NodesPage /> },
  { path: "/panels", group: "resources", label: "nav.panels", icon: "panels", permission: "panel:read", element: <PanelsPage /> },
  { path: "/credentials", group: "resources", label: "nav.credentials", icon: "credentials", permission: "credential:read", element: <CredentialsPage /> },
  { path: "/policy", group: "policy", label: "nav.policy", icon: "policy", permission: "policy:read", element: <PolicyPage /> },
  { path: "/audit", group: "system", label: "nav.audit", icon: "audit", permission: "audit:read", element: <AuditPage /> },
  { path: "/login-logs", group: "system", label: "nav.loginLogs", icon: "signIns", permission: "audit:read", element: <LoginLogsPage /> },
  { path: "/admins", group: "system", label: "nav.admins", icon: "admins", permission: "admin:manage", element: <AdminsPage /> },
  { path: "/settings", group: "system", label: "nav.settings", icon: "settings", permission: "system:read", element: <SettingsPage /> },
  // Reached from the account menu (10-ui-ux 4.1.1), not from the navigation.
  { path: "/account", label: "nav.account", element: <AccountPage /> },
];

export const groupOrder: NavGroup[] = ["overview", "users", "resources", "policy", "system"];

export const groupLabels: Record<NavGroup, MessageKey> = {
  overview: "nav.group.overview",
  users: "nav.group.users",
  resources: "nav.group.resources",
  policy: "nav.group.policy",
  system: "nav.group.system",
};
