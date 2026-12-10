import { useState } from "react";
import type { Schemas } from "../../api/client";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { LogList, LogRow } from "../../components/app/CardList";
import { FilterBar } from "../../components/app/FilterBar";
import { Badge, Button, EmptyState, LogTime, Pagination, Table, type Column } from "../../components/ui";
import { catalogs, useT, type MessageKey, type Translate } from "../../i18n";
import { resultTone } from "../../lib/statusTones";
import { useCursorList } from "../../lib/useCursorList";
import { useWide } from "../../lib/useMediaQuery";

type Log = Schemas["LoginLog"];

/** Why a sign-in failed, in words; a code the console does not know yet is shown as it is. */
function reasonText(t: Translate, reason: string) {
  if (!reason) return "—";
  const key = `loginLogs.reason.${reason}`;
  return key in catalogs.en ? t(key as MessageKey) : reason;
}

/** Every attempt to sign in, by admins and by users. */
export function LoginLogsPage() {
  const t = useT();
  const [subject, setSubject] = useState("");
  const [result, setResult] = useState("");
  const list = useCursorList<Log>("/login-logs", { subject_type: subject, result });
  const filtered = Boolean(subject || result);
  const wide = useWide();
  const clear = () => {
    setSubject("");
    setResult("");
  };

  const columns: Array<Column<Log>> = [
    { key: "time", header: t("audit.time"), kind: "datetime", cell: (l) => <LogTime iso={l.occurred_at} brief /> },
    { key: "subject", header: t("loginLogs.subject"), cell: (l) => t(`login.subject.${l.subject_type}`), from: "md", nowrap: true },
    { key: "name", header: t("loginLogs.name"), cell: (l) => (l.login_name ? <span className="wrap-anywhere">{l.login_name}</span> : null) },
    { key: "result", header: t("import.result"), kind: "status", cell: (l) => <Badge tone={resultTone(l.result)}>{t(`login.result.${l.result}`)}</Badge> },
    { key: "reason", header: t("loginLogs.reason"), cell: (l) => reasonText(t, l.reason), from: "md" },
    { key: "ip", header: t("audit.sourceIp"), cell: (l) => l.source_ip, from: "md", nowrap: true },
  ];

  return (
    <div className="flex flex-col gap-4">
      <PageHeader title={t("nav.loginLogs")} />
      <FilterBar
        filters={[
          {
            key: "subject",
            label: t("loginLogs.subject"),
            value: subject,
            onChange: setSubject,
            options: [
              { value: "", label: t("common.all") },
              { value: "admin", label: t("login.subject.admin") },
              { value: "user", label: t("login.subject.user") },
            ],
          },
          {
            key: "result",
            label: t("import.result"),
            value: result,
            onChange: setResult,
            options: [
              { value: "", label: t("common.all") },
              { value: "success", label: t("login.result.success") },
              { value: "failure", label: t("login.result.failure") },
            ],
          },
        ]}
        onClear={clear}
      />
      <QueryState
        query={list.query}
        isEmpty={(d) => d.items.length === 0}
        empty={
          <EmptyState
            title={filtered ? t("common.noMatches") : t("loginLogs.empty")}
            action={
              filtered ? (
                <Button variant="primary" onClick={clear}>
                  {t("filter.clear")}
                </Button>
              ) : undefined
            }
          />
        }
      >
        {() => (
          <>
            {wide ? (
              <Table caption={t("nav.loginLogs")} columns={columns} rows={list.items} rowKey={(l) => l.id} />
            ) : (
              <LogList
                caption={t("nav.loginLogs")}
                rows={list.items}
                rowKey={(l) => l.id}
                render={(l) => (
                  <LogRow
                    title={l.login_name || "—"}
                    badge={<Badge tone={resultTone(l.result)}>{t(`login.result.${l.result}`)}</Badge>}
                    detail={
                      <>
                        <LogTime iso={l.occurred_at} brief /> · {t(`login.subject.${l.subject_type}`)} · {l.source_ip || "—"}
                      </>
                    }
                    extra={l.reason ? <span className="text-xs text-(--color-danger)">{reasonText(t, l.reason)}</span> : null}
                  />
                )}
              />
            )}
            <Pagination hasPrevious={list.hasPrevious} hasNext={list.hasNext} onPrevious={list.goPrevious} onNext={list.goNext} />
          </>
        )}
      </QueryState>
    </div>
  );
}
