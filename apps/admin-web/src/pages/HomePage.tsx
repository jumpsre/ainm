import { useAuthStore } from "../auth/store";
import { Badge, Card } from "../components/ui";
import { useT, type MessageKey } from "../i18n";

/** The landing page: who is signed in and what they may do. */
export function HomePage() {
  const t = useT();
  const session = useAuthStore((s) => s.session);
  if (!session) return null;
  const { admin, permissions } = session;
  return (
    <div className="flex flex-col gap-4">
      <h1 className="m-0 text-lg font-bold">{t("home.title", { name: admin.display_name || admin.username })}</h1>
      <Card className="flex flex-col gap-3">
        <h2 className="m-0 text-sm font-semibold">{t("home.roles")}</h2>
        <div className="flex flex-wrap gap-2">
          {admin.roles.map((role) => (
            <Badge key={role} tone="primary">
              {t(`role.${role}` as MessageKey)}
            </Badge>
          ))}
        </div>
      </Card>
      <Card className="flex flex-col gap-3">
        <h2 className="m-0 text-sm font-semibold">{t("home.permissions")}</h2>
        <ul className="m-0 flex list-none flex-wrap gap-2 p-0">
          {permissions.map((p) => (
            <li key={p}>
              <code className="rounded-sm bg-(--color-surface-2) px-2 py-1 font-mono text-xs">{p}</code>
            </li>
          ))}
        </ul>
      </Card>
    </div>
  );
}
