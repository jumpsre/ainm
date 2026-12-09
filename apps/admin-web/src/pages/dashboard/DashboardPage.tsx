import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { api, type Schemas } from "../../api/client";
import { useCan } from "../../auth/store";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { Badge, Callout, Card, Section } from "../../components/ui";
import { useLang, useT, type MessageKey, type Translate } from "../../i18n";
import { formatDate, formatDateTime } from "../../lib/format";
import { ipTones, resultTone } from "../../lib/statusTones";

type Summary = Schemas["DashboardSummary"];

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

/** The list where an alert's records are, filtered to them. */
const REVOKING = "/allocations?status=revoking";

function AlertLink({ to, children }: { to: string; children: string }) {
  return (
    <Link to={to} className="inline-flex min-h-11 items-center rounded-md border border-(--color-border) bg-(--color-surface) px-4 text-sm text-(--color-fg)">
      {children}
    </Link>
  );
}

function Body({ data }: { data: Summary }) {
  const t = useT();
  const lang = useLang();
  const canAllocations = useCan("allocation:read");
  const canPanels = useCan("panel:read");
  const statuses = Object.entries(data.ips.by_status).filter(([, n]) => n > 0);
  return (
    <>
      <section aria-label={t("dashboard.overview")} className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <Stat label={t("dashboard.users")} value={data.users.total} detail={t("dashboard.users.detail", { active: data.users.active, disabled: data.users.disabled })} />
        <Stat label={t("dashboard.devices.online")} value={data.devices.online} detail={t("dashboard.devices.detail", { total: data.devices.total })} />
        <Stat label={t("dashboard.ips")} value={data.ips.total} detail={t("dashboard.ips.detail", { active: data.allocations.active })} />
        <Stat label={t("dashboard.nodes")} value={data.nodes.total} detail={t("dashboard.nodes.detail", { enabled: data.nodes.enabled, disabled: data.nodes.disabled })} />
      </section>

      {data.panels.failing > 0 ? (
        <Callout
          tone="danger"
          title={t("dashboard.panelsFailing.title", { count: data.panels.failing, total: data.panels.total })}
          action={canPanels ? <AlertLink to="/panels">{t("dashboard.alert.showPanels")}</AlertLink> : undefined}
        >
          {t("dashboard.panelsFailing.body")}
        </Callout>
      ) : null}
      {data.allocations.revoking_overdue > 0 ? (
        <Callout
          tone="danger"
          title={t("dashboard.overdue.title", { count: data.allocations.revoking_overdue })}
          action={canAllocations ? <AlertLink to={REVOKING}>{t("dashboard.alert.showAllocations")}</AlertLink> : undefined}
        >
          {t("dashboard.overdue.body")}
        </Callout>
      ) : null}
      {/* The same words as on the allocations page: one thing, one way of saying it. */}
      {data.allocations.revoking > 0 ? (
        <Callout
          tone="warning"
          title={t("allocations.waiting.title", { count: data.allocations.revoking })}
          action={canAllocations ? <AlertLink to={REVOKING}>{t("dashboard.alert.showAllocations")}</AlertLink> : undefined}
        >
          {t("allocations.waiting.body")}
        </Callout>
      ) : null}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Section title={t("dashboard.ipStatus")}>
          {statuses.length === 0 ? (
            <p className="m-0 text-sm text-(--color-fg-muted)">{t("dashboard.none")}</p>
          ) : (
            <ul className="m-0 flex list-none flex-col gap-2 p-0">
              {statuses.map(([status, count]) => (
                <li key={status} className="flex items-center gap-3 text-sm">
                  <Badge tone={ipTones[status as keyof typeof ipTones] ?? "neutral"}>{ipStatusLabel(t, status)}</Badge>
                  <span className="ml-auto tabular-nums">{count}</span>
                </li>
              ))}
            </ul>
          )}
        </Section>

        <Section title={t("dashboard.expiring")}>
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
        </Section>

        <Section title={t("dashboard.recentLogins")} className="lg:col-span-2">
          {data.recent_logins.length === 0 ? (
            <p className="m-0 text-sm text-(--color-fg-muted)">{t("dashboard.none")}</p>
          ) : (
            <ul className="m-0 flex list-none flex-col gap-2 p-0">
              {data.recent_logins.map((log) => (
                <li key={log.id} className="flex flex-wrap items-center gap-3 text-sm">
                  <span className="min-w-0 flex-1 break-all">{log.login_name}</span>
                  <Badge>{t(log.subject_type === "admin" ? "login.subject.admin" : "login.subject.user")}</Badge>
                  <Badge tone={resultTone(log.result)}>{t(log.result === "success" ? "login.result.success" : "login.result.failure")}</Badge>
                  <span className="text-(--color-fg-muted)">{formatDateTime(lang, log.occurred_at)}</span>
                </li>
              ))}
            </ul>
          )}
        </Section>
      </div>
    </>
  );
}

/** The operations console: what exists, what needs attention, what happened lately. */
export function DashboardPage() {
  const t = useT();
  const lang = useLang();
  const query = useQuery({ queryKey: ["/dashboard/summary"], queryFn: ({ signal }) => api.get<Summary>("/dashboard/summary", { signal }) });
  return (
    <div className="flex flex-col gap-4">
      <PageHeader title={t("nav.dashboard")} meta={query.data ? t("dashboard.asOf", { time: formatDateTime(lang, query.data.generated_at) }) : undefined} />
      <QueryState query={query}>{(data) => <Body data={data} />}</QueryState>
    </div>
  );
}
