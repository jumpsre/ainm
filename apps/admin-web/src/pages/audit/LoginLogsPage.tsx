import { useState } from "react";
import type { Schemas } from "../../api/client";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { Badge, EmptyState, LogTime, Pagination, SelectField, Table, type Column } from "../../components/ui";
import { catalogs, useT, type MessageKey, type Translate } from "../../i18n";
import { resultTone } from "../../lib/statusTones";
import { useCursorList } from "../../lib/useCursorList";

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

  const columns: Array<Column<Log>> = [
    { key: "time", header: t("audit.time"), kind: "datetime", cell: (l) => <LogTime iso={l.occurred_at} /> },
    { key: "subject", header: t("loginLogs.subject"), cell: (l) => t(`login.subject.${l.subject_type}`), from: "md", nowrap: true },
    { key: "name", header: t("loginLogs.name"), cell: (l) => (l.login_name ? <span className="wrap-anywhere">{l.login_name}</span> : null) },
    { key: "result", header: t("import.result"), kind: "status", cell: (l) => <Badge tone={resultTone(l.result)}>{t(`login.result.${l.result}`)}</Badge> },
    { key: "reason", header: t("loginLogs.reason"), cell: (l) => reasonText(t, l.reason), from: "md" },
    { key: "ip", header: t("audit.sourceIp"), cell: (l) => l.source_ip, from: "md", nowrap: true },
  ];

  return (
    <div className="flex flex-col gap-4">
      <PageHeader title={t("nav.loginLogs")} />
      <div className="flex flex-wrap items-end gap-3">
        <SelectField label={t("loginLogs.subject")} value={subject} onChange={(e) => setSubject(e.target.value)}>
          <option value="">{t("common.all")}</option>
          <option value="admin">{t("login.subject.admin")}</option>
          <option value="user">{t("login.subject.user")}</option>
        </SelectField>
        <SelectField label={t("import.result")} value={result} onChange={(e) => setResult(e.target.value)}>
          <option value="">{t("common.all")}</option>
          <option value="success">{t("login.result.success")}</option>
          <option value="failure">{t("login.result.failure")}</option>
        </SelectField>
      </div>
      <QueryState query={list.query} isEmpty={(d) => d.items.length === 0} empty={<EmptyState title={filtered ? t("common.noMatches") : t("loginLogs.empty")} />}>
        {() => (
          <>
            <Table caption={t("nav.loginLogs")} columns={columns} rows={list.items} rowKey={(l) => l.id} />
            <Pagination hasPrevious={list.hasPrevious} hasNext={list.hasNext} onPrevious={list.goPrevious} onNext={list.goNext} />
          </>
        )}
      </QueryState>
    </div>
  );
}
