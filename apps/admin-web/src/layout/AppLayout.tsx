import { useState, type ReactNode } from "react";
import { NavLink } from "react-router-dom";
import { useAuthStore } from "../auth/store";
import { Button, Drawer, SelectField, cn, useToastStore } from "../components/ui";
import { useLangStore, useT, type LangChoice } from "../i18n";
import { groupLabels, groupOrder, type PageEntry } from "../pages/registry";
import { useThemeStore, type ThemeChoice } from "../theme/theme";

/** The pages the signed-in admin may open, grouped for the navigation. */
export function visibleNav(pages: PageEntry[], permissions: string[]) {
  return groupOrder
    .map((group) => ({
      group,
      items: pages.filter((p) => p.group === group && (!p.permission || permissions.includes(p.permission))),
    }))
    .filter((g) => g.items.length > 0);
}

function NavList({ pages, onNavigate }: { pages: PageEntry[]; onNavigate?: () => void }) {
  const t = useT();
  const permissions = useAuthStore((s) => s.session?.permissions ?? []);
  return (
    <nav aria-label={t("nav.label")} className="flex flex-col gap-4">
      {visibleNav(pages, permissions).map(({ group, items }) => (
        <div key={group} className="flex flex-col gap-0.5">
          <div className="px-2 pb-1 text-xs text-(--color-fg-muted)">{t(groupLabels[group])}</div>
          {items.map((item) => (
            <NavLink
              key={item.path}
              to={item.path}
              end={item.path === "/"}
              onClick={onNavigate}
              className={({ isActive }) =>
                cn(
                  "flex min-h-11 items-center rounded-lg px-3 text-sm no-underline",
                  isActive ? "bg-(--tint-primary) font-semibold text-(--color-primary)" : "text-(--color-fg)",
                )
              }
            >
              {t(item.label)}
            </NavLink>
          ))}
        </div>
      ))}
    </nav>
  );
}

function Preferences() {
  const t = useT();
  const theme = useThemeStore();
  const lang = useLangStore();
  return (
    <div className="flex flex-wrap items-end gap-3">
      <SelectField label={t("common.theme")} value={theme.choice} onChange={(e) => theme.setChoice(e.target.value as ThemeChoice)}>
        <option value="system">{t("theme.system")}</option>
        <option value="light">{t("theme.light")}</option>
        <option value="dark">{t("theme.dark")}</option>
      </SelectField>
      <SelectField label={t("common.language")} value={lang.choice} onChange={(e) => lang.setChoice(e.target.value as LangChoice)}>
        <option value="auto">{t("lang.auto")}</option>
        <option value="en">English</option>
        <option value="zh">简体中文</option>
      </SelectField>
    </div>
  );
}

/** The frame around every page: navigation at the side, or in a drawer on a phone. */
export function AppLayout({ pages, children }: { pages: PageEntry[]; children: ReactNode }) {
  const t = useT();
  const session = useAuthStore((s) => s.session);
  const signOut = useAuthStore((s) => s.signOut);
  const showToast = useToastStore((s) => s.show);
  const [drawer, setDrawer] = useState(false);
  const onSignOut = () => {
    signOut().catch(() => showToast(t("signOut.failed"), "error"));
  };
  const name = session ? session.admin.display_name || session.admin.username : "";

  return (
    <div className="flex min-h-screen flex-col md:flex-row">
      <aside className="hidden w-58 shrink-0 flex-col gap-4 border-r border-(--color-border) bg-(--color-surface) p-3 md:flex">
        <div className="px-2 py-1.5 text-sm font-bold">{t("app.name")}</div>
        <NavList pages={pages} />
      </aside>

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex flex-wrap items-center gap-3 border-b border-(--color-border) bg-(--color-surface) px-4 py-2">
          <Button className="md:hidden" onClick={() => setDrawer(true)} aria-haspopup="dialog">
            {t("common.menu")}
          </Button>
          <div className="flex-1" />
          <Preferences />
          <span className="text-sm" data-testid="current-admin">
            {name}
          </span>
          <Button onClick={onSignOut}>{t("common.signOut")}</Button>
        </header>
        <main className="min-w-0 flex-1 p-4 md:p-6">{children}</main>
      </div>

      <Drawer open={drawer} title={t("app.name")} onClose={() => setDrawer(false)}>
        <NavList pages={pages} onNavigate={() => setDrawer(false)} />
      </Drawer>
    </div>
  );
}
