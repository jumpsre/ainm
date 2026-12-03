import { useQuery } from "@tanstack/react-query";
import { api, type Schemas } from "../../api/client";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { Badge, Card, type Tone } from "../../components/ui";
import { useLang, useT, type MessageKey, type Translate } from "../../i18n";
import { formatDate, formatDateTime } from "../../lib/format";

type Summary = Schemas["DashboardSummary"];

const ipTones: Record<string, Tone> = {
  allocated: "primary",
  available: "success",
  abnormal: "danger",
  pending_check: "neutral",
  maintenance: "neutral",
  disabled: "neutral",
  expired: "warning",
};

/** The name of an IP state. A state this version does not know is shown as it is. */
export function ipStatusLabel(t: Translate, status: string): string {
  return status in ipTones ? t(`ip.status.${status}` as MessageKey) : status;
}

function Stat({ label, value, detail }: { label: string; value: number; detail: string }) {
  return (
    <Card className="flex flex-col gap-2">
      <span className="text-sm text-(--color-fg-muted)">{label}</span>
      <span className="text-xl font-bold tabular-nums">{value}</span>
      <span className="text-sm text-(--color-fg-muted)">{detail}</span>
    </Card>
  );
}

function Body({ data }: { data: Summary }) {
  const t = useT();
  const lang = useLang();
  const statuses = Object.entries(data.ips.by_status).filter(([, n]) => n > 0);
  return (
    <>
      <p className="m-0 text-sm text-(--color-fg-muted)">{t("dashboard.asOf", { time: formatDateTime(lang, data.generated_at) })}</p>

      <section aria-label={t("dashboard.overview")} className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <Stat label={t("dashboard.users")} value={data.users.total} detail={t("dashboard.users.detail", { active: data.users.active, disabled: data.users.disabled })} />
        <Stat label={t("dashboard.devices.online")} value={data.devices.online} detail={t("dashboard.devices.detail", { total: data.devices.total })} />
        <Stat label={t("dashboard.ips")} value={data.ips.total} detail={t("dashboard.ips.detail", { active: data.allocations.active })} />
        <Stat label={t("dashboard.nodes")} value={data.nodes.total} detail={t("dashboard.nodes.detail", { enabled: data.nodes.enabled, disabled: data.nodes.disabled })} />
      </section>

      {data.panels.failing > 0 ? (
        <Card role="alert" className="flex flex-col gap-2 border-(--color-danger) bg-(--tint-danger)">
          <h2 className="m-0 text-md font-semibold">{t("dashboard.panelsFailing.title", { count: data.panels.failing, total: data.panels.total })}</h2>
          <p className="m-0 text-sm">{t("dashboard.panelsFailing.body")}</p>
        </Card>
      ) : null}
      {data.allocations.revoking_overdue > 0 ? (
        <Card role="alert" className="flex flex-col gap-2 border-(--color-danger) bg-(--tint-danger)">
          <h2 className="m-0 text-md font-semibold">{t("dashboard.overdue.title", { count: data.allocations.revoking_overdue })}</h2>
          <p className="m-0 text-sm">{t("dashboard.overdue.body")}</p>
        </Card>
      ) : null}
      {data.allocations.revoking > 0 ? (
        <Card role="status" className="flex flex-col gap-2 border-(--color-warning) bg-(--tint-warning)">
          <h2 className="m-0 text-md font-semibold">{t("dashboard.revoking.title", { count: data.allocations.revoking })}</h2>
          <p className="m-0 text-sm">{t("dashboard.revoking.body")}</p>
        </Card>
      ) : null}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Card className="flex flex-col gap-3">
          <h2 className="m-0 text-md font-semibold">{t("dashboard.ipStatus")}</h2>
          {statuses.length === 0 ? (
            <p className="m-0 text-sm text-(--color-fg-muted)">{t("dashboard.none")}</p>
          ) : (
            <ul className="m-0 flex list-none flex-col gap-2 p-0">
              {statuses.map(([status, count]) => (
                <li key={status} className="flex items-center gap-3 text-sm">
                  <Badge tone={ipTones[status] ?? "neutral"}>{ipStatusLabel(t, status)}</Badge>
                  <span className="ml-auto tabular-nums">{count}</span>
                </li>
              ))}
            </ul>
          )}
        </Card>

        <Card className="flex flex-col gap-3">
          <h2 className="m-0 text-md font-semibold">{t("dashboard.expiring")}</h2>
          {data.expiring.length === 0 ? (
            <p className="m-0 text-sm text-(--color-fg-muted)">{t("dashboard.none")}</p>
          ) : (
            <ul className="m-0 flex list-none flex-col gap-2 p-0">
              {data.expiring.map((item) => (
                <li key={`${item.kind}-${item.id}`} className="flex items-center gap-3 text-sm">
                  <Badge>{t(item.kind === "user" ? "dashboard.kind.user" : "dashboard.kind.ip")}</Badge>
                  <span className="min-w-0 flex-1 break-all">{item.label}</span>
                  <span className="text-(--color-fg-muted)">{formatDate(lang, item.expires_at)}</span>
                </li>
              ))}
            </ul>
          )}
        </Card>

        <Card className="flex flex-col gap-3 lg:col-span-2">
          <h2 className="m-0 text-md font-semibold">{t("dashboard.recentLogins")}</h2>
          {data.recent_logins.length === 0 ? (
            <p className="m-0 text-sm text-(--color-fg-muted)">{t("dashboard.none")}</p>
          ) : (
            <ul className="m-0 flex list-none flex-col gap-2 p-0">
              {data.recent_logins.map((log) => (
                <li key={log.id} className="flex flex-wrap items-center gap-3 text-sm">
                  <span className="min-w-0 flex-1 break-all">{log.login_name}</span>
                  <Badge>{t(log.subject_type === "admin" ? "login.subject.admin" : "login.subject.user")}</Badge>
                  <Badge tone={log.result === "success" ? "success" : "danger"}>{t(log.result === "success" ? "login.result.success" : "login.result.failure")}</Badge>
                  <span className="text-(--color-fg-muted)">{formatDateTime(lang, log.occurred_at)}</span>
                </li>
              ))}
            </ul>
          )}
        </Card>
      </div>
    </>
  );
}

/** The operations console: what exists, what needs attention, what happened lately. */
export function DashboardPage() {
  const t = useT();
  const query = useQuery({ queryKey: ["/dashboard/summary"], queryFn: ({ signal }) => api.get<Summary>("/dashboard/summary", { signal }) });
  return (
    <div className="flex flex-col gap-4">
      <PageHeader title={t("nav.dashboard")} />
      <QueryState query={query}>{(data) => <Body data={data} />}</QueryState>
    </div>
  );
}
