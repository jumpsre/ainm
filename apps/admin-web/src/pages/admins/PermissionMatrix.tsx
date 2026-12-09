import type { Schemas } from "../../api/client";
import { useT, type MessageKey } from "../../i18n";
import { CardList, ListCard } from "../../components/app/CardList";
import { Icon } from "../../layout/icons";
import { useWide } from "../../lib/useMediaQuery";

type Role = Schemas["Role"];

/** The permissions by area, in the order the matrix shows them (docs/plan/M3i-plan.md 3.4). */
export const PERMISSION_GROUPS: Array<{ group: string; permissions: string[] }> = [
  { group: "overview", permissions: ["dashboard:read"] },
  { group: "people", permissions: ["user:read", "user:write", "device:read", "device:write"] },
  { group: "resources", permissions: ["ip:read", "ip:write", "node:read", "node:write", "credential:read", "credential:write", "credential:reveal", "panel:read", "panel:write"] },
  { group: "allocation", permissions: ["allocation:read", "allocation:write", "policy:read", "policy:write"] },
  { group: "system", permissions: ["audit:read", "audit:export", "system:read", "system:write", "admin:manage"] },
];
const KNOWN = PERMISSION_GROUPS.flatMap((g) => g.permissions);

/**
 * What each role may do, as a grid: a permission per row, a role per
 * column, a tick where the role has it. Read-only; roles are given to an
 * admin in "Edit roles".
 */
export function PermissionMatrix({ roles, order }: { roles: Role[]; order: string[] }) {
  const t = useT();
  const wide = useWide();
  const columns = [...roles].sort((a, b) => order.indexOf(a.name) - order.indexOf(b.name));
  const others = [...new Set(roles.flatMap((r) => r.permissions))].filter((p) => !KNOWN.includes(p)).sort();
  const groups = others.length > 0 ? [...PERMISSION_GROUPS, { group: "other", permissions: others }] : PERMISSION_GROUPS;
  // A key spells the colon of a permission as a dash ("user:read" is permission.user-read).
  const name = (p: string) => (KNOWN.includes(p) ? t(`permission.${p.replace(":", "-")}` as MessageKey) : p);
  if (!wide) {
    // Six columns do not fit a phone: a card per role, with what it may do by area.
    return (
      <CardList
        caption={t("admins.matrix")}
        rows={columns}
        rowKey={(r) => r.name}
        render={(r) => (
          <ListCard
            title={t(`role.${r.name}` as MessageKey)}
            note={groups
              .map((g) => ({ g, held: g.permissions.filter((p) => r.permissions.includes(p)) }))
              .filter(({ held }) => held.length > 0)
              .map(({ g, held }) => (
                <span key={g.group}>{t("admins.matrix.line", { group: t(`permission.group.${g.group}` as MessageKey), list: held.map(name).join(t("common.listSeparator")) })}</span>
              ))}
          />
        )}
      />
    );
  }
  return (
    <div role="region" aria-label={t("admins.matrix")} tabIndex={0} className="overflow-x-auto rounded-md border border-(--color-border)">
      <table className="w-full border-collapse text-sm">
        <caption className="sr-only">{t("admins.matrix")}</caption>
        <thead>
          <tr className="bg-(--color-surface-2) text-xs text-(--color-fg-muted)">
            <th scope="col" className="px-4 py-3 text-left font-semibold whitespace-nowrap">
              {t("admins.matrix.permission")}
            </th>
            {columns.map((r) => (
              <th key={r.name} scope="col" className="px-2 py-3 text-center font-semibold whitespace-nowrap">
                {t(`role.${r.name}` as MessageKey)}
              </th>
            ))}
          </tr>
        </thead>
        {groups.map((g) => (
          <tbody key={g.group}>
            <tr className="border-t border-(--color-border) bg-(--color-bg)">
              <th scope="rowgroup" colSpan={columns.length + 1} className="px-4 py-2 text-left text-xs font-semibold text-(--color-fg-muted)">
                {t(`permission.group.${g.group}` as MessageKey)}
              </th>
            </tr>
            {g.permissions.map((p) => (
              <tr key={p} className="border-t border-(--color-border)">
                <th scope="row" className="px-4 py-2 text-left font-normal">
                  <span className="flex flex-wrap items-baseline gap-2">
                    <span>{name(p)}</span>
                    <span className="font-mono text-xs text-(--color-fg-muted)">{p}</span>
                  </span>
                </th>
                {columns.map((r) => (
                  <td key={r.name} className="px-2 py-2 text-center">
                    {r.permissions.includes(p) ? (
                      <span className="inline-flex text-(--color-success)">
                        <Icon name="check" size={16} />
                        <span className="sr-only">{t("admins.matrix.has")}</span>
                      </span>
                    ) : (
                      <span className="text-(--color-fg-muted)">
                        <span aria-hidden="true">—</span>
                        <span className="sr-only">{t("admins.matrix.hasNot")}</span>
                      </span>
                    )}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        ))}
      </table>
    </div>
  );
}
