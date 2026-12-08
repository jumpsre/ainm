import { useState, type ReactNode } from "react";
import { NavLink, matchPath, useLocation } from "react-router-dom";
import { useAuthStore } from "../auth/store";
import { Button, Drawer, Menu, cn, useToastStore } from "../components/ui";
import { effectiveLang, useLangStore, useT, type LangChoice, type MessageKey } from "../i18n";
import { groupLabels, groupOrder, type NavGroup, type PageEntry } from "../pages/registry";
import { useThemeStore, type ThemeChoice } from "../theme/theme";
import { Icon, type IconName } from "./icons";

/** The pages the signed-in admin may open, grouped for the navigation. */
export function visibleNav(pages: PageEntry[], permissions: string[]) {
  return groupOrder
    .map((group) => ({
      group,
      items: pages.filter((p) => p.group === group && (!p.permission || permissions.includes(p.permission))),
    }))
    .filter((g) => g.items.length > 0);
}

/**
 * Where a path sits: its page's label and group. A page outside the
 * navigation (a detail or import page) takes the group of the listed page
 * with the same label.
 */
export function locate(pages: PageEntry[], pathname: string): { group?: NavGroup; label: MessageKey } | null {
  const page = pages.find((p) => matchPath({ path: p.path, end: true }, pathname));
  if (!page) return null;
  const group = page.group ?? pages.find((p) => p.group && p.label === page.label)?.group;
  return { group, label: page.label };
}

function NavList({ pages, touch, onNavigate }: { pages: PageEntry[]; touch?: boolean; onNavigate?: () => void }) {
  const t = useT();
  const permissions = useAuthStore((s) => s.session?.permissions ?? []);
  return (
    <nav aria-label={t("nav.label")} className="flex flex-col gap-6">
      {visibleNav(pages, permissions).map(({ group, items }) => (
        <div key={group} className="flex flex-col gap-1">
          <div className="px-3 pb-2 text-xs font-semibold tracking-wider text-(--color-fg-muted)">{t(groupLabels[group])}</div>
          {items.map((item) => (
            <NavLink
              key={item.path}
              to={item.path}
              end={item.path === "/"}
              onClick={onNavigate}
              className={({ isActive }) =>
                cn(
                  "relative flex items-center gap-3 rounded-md px-3 text-base no-underline",
                  touch ? "min-h-11" : "min-h-10",
                  isActive
                    ? "bg-(--tint-primary) font-semibold text-(--on-tint-primary)"
                    : "text-(--color-fg) hover:bg-(--color-surface-2)",
                )
              }
            >
              {({ isActive }) => (
                <>
                  {isActive ? <span aria-hidden="true" data-testid="nav-indicator" className="absolute top-2 bottom-2 -left-3 w-0.75 rounded-r-sm bg-(--color-primary)" /> : null}
                  {item.icon ? <Icon name={item.icon} className={isActive ? "text-(--color-primary)" : "text-(--color-fg-muted)"} /> : null}
                  {t(item.label)}
                </>
              )}
            </NavLink>
          ))}
        </div>
      ))}
    </nav>
  );
}

function Brand() {
  const t = useT();
  return (
    <div className="flex items-center gap-3 border-b border-(--color-border) px-4 py-4">
      <span aria-hidden="true" className="flex size-8 items-center justify-center rounded-md bg-(--color-primary) text-(--on-primary)">
        <Icon name="globe" />
      </span>
      <div className="flex flex-col">
        <span className="text-base font-bold">{t("app.name")}</span>
        <span className="text-xs text-(--color-fg-muted)">{t("app.subtitle")}</span>
      </div>
    </div>
  );
}

/** The signed-in admin, with My account and Sign out behind it. */
function AccountMenu({ onNavigate }: { onNavigate?: () => void }) {
  const t = useT();
  const session = useAuthStore((s) => s.session);
  const signOut = useAuthStore((s) => s.signOut);
  const showToast = useToastStore((s) => s.show);
  if (!session) return null;
  const name = session.admin.display_name || session.admin.username;
  const roles = session.admin.roles.map((r) => t(`role.${r}` as MessageKey)).join(" · ");
  return (
    <Menu
      className="m-3"
      align="start"
      placement="above"
      trigger={
        <span className="flex w-full items-center gap-3 py-1 text-left">
          <span aria-hidden="true" className="flex size-8 shrink-0 items-center justify-center rounded-full bg-(--tint-primary) text-sm font-bold text-(--on-tint-primary)">
            {[...name][0]?.toUpperCase()}
          </span>
          <span className="flex min-w-0 flex-1 flex-col">
            <span className="truncate text-sm font-semibold" data-testid="current-admin">
              {name}
            </span>
            {roles ? <span className="truncate text-xs text-(--color-fg-muted)">{roles}</span> : null}
          </span>
          <Icon name="chevronsUpDown" size={16} className="shrink-0 text-(--color-fg-muted)" />
        </span>
      }
      items={[
        { kind: "link", label: t("nav.account"), to: "/account", icon: <Icon name="account" size={16} />, onSelect: onNavigate },
        {
          kind: "action",
          label: t("common.signOut"),
          icon: <Icon name="signOut" size={16} />,
          onSelect: () => {
            onNavigate?.();
            signOut().catch(() => showToast(t("signOut.failed"), "error"));
          },
        },
      ]}
    />
  );
}

function Sidebar({ pages, touch, onNavigate }: { pages: PageEntry[]; touch?: boolean; onNavigate?: () => void }) {
  return (
    // Only the list scrolls: the account menu stays at the foot, in view.
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="min-h-0 flex-1 overflow-y-auto px-3 py-4">
        <NavList pages={pages} touch={touch} onNavigate={onNavigate} />
      </div>
      <AccountMenu onNavigate={onNavigate} />
    </div>
  );
}

const themeIcons: Record<ThemeChoice, IconName> = { system: "monitor", light: "sun", dark: "moon" };
const langNames = { en: "English", zh: "简体中文" } as const;

function Preferences() {
  const t = useT();
  const theme = useThemeStore();
  const lang = useLangStore();
  const current = langNames[effectiveLang(lang.choice)];
  return (
    <div className="flex items-center gap-2">
      <Menu
        label={`${t("common.theme")}: ${t(`theme.${theme.choice}`)}`}
        trigger={<Icon name={themeIcons[theme.choice]} />}
        items={(["system", "light", "dark"] as const).map((c) => ({ kind: "radio", label: t(`theme.${c}`), checked: theme.choice === c, onSelect: () => theme.setChoice(c) }))}
      />
      <Menu
        label={`${t("common.language")}: ${current}`}
        trigger={
          <>
            <Icon name="language" size={16} />
            <span>{current}</span>
          </>
        }
        items={(["auto", "en", "zh"] as const satisfies LangChoice[]).map((c) => ({
          kind: "radio",
          label: c === "auto" ? t("lang.auto") : langNames[c],
          checked: lang.choice === c,
          onSelect: () => lang.setChoice(c),
        }))}
      />
    </div>
  );
}

function Breadcrumb({ pages }: { pages: PageEntry[] }) {
  const t = useT();
  const here = locate(pages, useLocation().pathname);
  if (!here) return <div className="flex-1" />;
  return (
    <nav aria-label={t("nav.breadcrumb")} className="min-w-0 flex-1">
      <ol className="m-0 flex list-none items-center gap-2 p-0 text-base">
        {here.group ? (
          <li className="flex items-center gap-2 text-(--color-fg-muted)">
            {t(groupLabels[here.group])}
            <Icon name="chevronRight" size={14} />
          </li>
        ) : null}
        <li aria-current="page" className="truncate font-semibold">
          {t(here.label)}
        </li>
      </ol>
    </nav>
  );
}

/** The frame around every page: navigation at the side, or in a drawer on a phone. */
export function AppLayout({ pages, children }: { pages: PageEntry[]; children: ReactNode }) {
  const t = useT();
  const [drawer, setDrawer] = useState(false);

  return (
    <div className="flex min-h-screen flex-col md:flex-row">
      <aside className="sticky top-0 hidden h-screen w-62 shrink-0 flex-col border-r border-(--color-border) bg-(--color-surface) md:flex">
        <Brand />
        <Sidebar pages={pages} />
      </aside>

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex min-h-14 flex-wrap items-center gap-3 border-b border-(--color-border) bg-(--color-surface) px-4 md:px-6">
          <Button className="md:hidden" onClick={() => setDrawer(true)} aria-haspopup="dialog">
            {t("common.menu")}
          </Button>
          <Breadcrumb pages={pages} />
          <Preferences />
        </header>
        <main className="min-w-0 flex-1 p-4 md:p-6">{children}</main>
      </div>

      <Drawer open={drawer} title={t("app.name")} onClose={() => setDrawer(false)}>
        <Sidebar pages={pages} touch onNavigate={() => setDrawer(false)} />
      </Drawer>
    </div>
  );
}
