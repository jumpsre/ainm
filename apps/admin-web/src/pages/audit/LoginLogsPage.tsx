import { useState } from "react";
import type { Schemas } from "../../api/client";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { Badge, EmptyState, Pagination, SelectField, Table, type Column } from "../../components/ui";
import { useLang, useT } from "../../i18n";
import { formatDateTime } from "../../lib/format";
import { useCursorList } from "../../lib/useCursorList";

type Log = Schemas["LoginLog"];

/** Every attempt to sign in, by admins and by users. */
export function LoginLogsPage() {
  const t = useT();
  const lang = useLang();
  const [subject, setSubject] = useState("");
  const [result, setResult] = useState("");
  const list = useCursorList<Log>("/login-logs", { subject_type: subject, result });
  const filtered = Boolean(subject || result);

  const columns: Array<Column<Log>> = [
    { key: "time", header: t("audit.time"), cell: (l) => formatDateTime(lang, l.occurred_at) },
    { key: "subject", header: t("loginLogs.subject"), cell: (l) => t(`login.subject.${l.subject_type}`) },
    { key: "name", header: t("loginLogs.name"), cell: (l) => l.login_name },
    { key: "result", header: t("import.result"), cell: (l) => <Badge tone={l.result === "success" ? "success" : "danger"}>{t(`login.result.${l.result}`)}</Badge> },
    { key: "reason", header: t("loginLogs.reason"), cell: (l) => l.reason || "—", from: "md" },
    { key: "ip", header: t("audit.sourceIp"), cell: (l) => l.source_ip, from: "md" },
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
