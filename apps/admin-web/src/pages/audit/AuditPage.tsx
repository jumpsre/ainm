import { useState } from "react";
import { api, type Schemas } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { useCan } from "../../auth/store";
import { PageHeader } from "../../components/app/PageHeader";
import { RowActions } from "../../components/app/RowActions";
import { QueryState } from "../../components/app/QueryState";
import { Badge, Button, Drawer, EmptyState, Pagination, Table, TextField, useToastStore, type Column } from "../../components/ui";
import { useLang, useT } from "../../i18n";
import { downloadText } from "../../lib/download";
import { formatDateTime } from "../../lib/format";
import { useCursorList } from "../../lib/useCursorList";
import { useDebounced } from "../../lib/useDebounced";
import { diffRows } from "./diff";

type Entry = Schemas["AuditEntry"];

const UUID = /^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$/;

/** The value of a date-and-time input as an ISO time, or nothing when empty or not a time. */
function toIso(local: string): string | undefined {
  if (!local) return undefined;
  const time = new Date(local);
  return Number.isNaN(time.getTime()) ? undefined : time.toISOString();
}

function ResultBadge({ result }: { result: Entry["result"] }) {
  const t = useT();
  return <Badge tone={result === "success" ? "success" : "danger"}>{t(`login.result.${result}`)}</Badge>;
}

/** One audit record in full, with what the change replaced next to what it put there. */
function Details({ entry, onClose }: { entry: Entry | null; onClose: () => void }) {
  const t = useT();
  const lang = useLang();
  const rows = entry ? diffRows(entry.before, entry.after) : [];
  const columns: Array<Column<(typeof rows)[number]>> = [
    {
      key: "field",
      header: t("audit.field"),
      cell: (r) => (
        <span className="flex flex-wrap items-center gap-2">
          <span className="font-mono text-xs">{r.field}</span>
          {r.changed ? <Badge tone="warning">{t("audit.changed")}</Badge> : null}
        </span>
      ),
    },
    // Values are shown as plain text, whatever they contain.
    { key: "before", header: t("audit.before"), cell: (r) => <span className="font-mono text-xs break-all whitespace-pre-wrap">{r.before || "—"}</span> },
    { key: "after", header: t("audit.after"), cell: (r) => <span className="font-mono text-xs break-all whitespace-pre-wrap">{r.after || "—"}</span> },
  ];
  return (
    <Drawer open={entry !== null} title={t("audit.details")} onClose={onClose}>
      {entry ? (
        <>
          <dl className="m-0 flex flex-col gap-2 text-sm">
            <Line label={t("audit.time")} value={formatDateTime(lang, entry.occurred_at)} />
            <Line label={t("audit.actor")} value={entry.actor_name} />
            <Line label={t("audit.action")} value={entry.action} />
            <Line label={t("audit.resource")} value={[entry.resource_type, entry.resource_id].filter(Boolean).join(" ")} />
            <Line label={t("audit.sourceIp")} value={entry.source_ip} />
            <Line label={t("audit.requestId")} value={entry.request_id} />
          </dl>
          {rows.length > 0 ? <Table caption={t("audit.diff")} columns={columns} rows={rows} rowKey={(r) => r.field} /> : <p className="m-0 text-sm text-(--color-fg-muted)">{t("audit.noDiff")}</p>}
        </>
      ) : null}
    </Drawer>
  );
}

function Line({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex flex-col gap-1">
      <dt className="text-xs text-(--color-fg-muted)">{label}</dt>
      <dd className="m-0 font-mono text-xs break-all">{value || "—"}</dd>
    </div>
  );
}

/** Who changed what, and when. Records cannot be edited or deleted from here. */
export function AuditPage() {
  const t = useT();
  const lang = useLang();
  const canExport = useCan("audit:export");
  const showToast = useToastStore((s) => s.show);
  const [action, setAction] = useState("");
  const [resourceType, setResourceType] = useState("");
  const [resourceId, setResourceId] = useState("");
  const [actorId, setActorId] = useState("");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [open, setOpen] = useState<Entry | null>(null);
  const [exporting, setExporting] = useState(false);

  const id = (value: string) => (UUID.test(value.trim()) ? value.trim() : undefined);
  const filters = {
    action: useDebounced(action.trim()) || undefined,
    resource_type: useDebounced(resourceType.trim()) || undefined,
    resource_id: id(resourceId),
    actor_id: id(actorId),
    from: toIso(from),
    to: toIso(to),
  };
  const list = useCursorList<Entry>("/audit-logs", filters);
  const filtered = Object.values(filters).some(Boolean);
  // The export takes the time range and the action; it has no other filters.
  // It uses what the fields hold at the click, not the value the list is still waiting to settle on.
  const exportFilters = { from: filters.from, to: filters.to, action: action.trim() || undefined };
  const exportIgnores = Boolean(filters.resource_type || filters.resource_id || filters.actor_id);

  const exportCsv = async () => {
    setExporting(true);
    try {
      const csv = await api.get<string>("/audit-logs/export", { query: exportFilters, headers: { Accept: "text/csv" } });
      downloadText(`audit-${new Date().toISOString().slice(0, 10)}.csv`, csv, "text/csv");
    } catch (e) {
      showToast(errorMessage(t, e), "error");
    } finally {
      setExporting(false);
    }
  };

  const columns: Array<Column<Entry>> = [
    { key: "time", header: t("audit.time"), cell: (e) => formatDateTime(lang, e.occurred_at), nowrap: true },
    { key: "actor", header: t("audit.actor"), cell: (e) => e.actor_name || t(`audit.actorType.${e.actor_type}`) },
    { key: "action", header: t("audit.action"), cell: (e) => <span className="font-mono text-xs">{e.action}</span> },
    { key: "resource", header: t("audit.resource"), cell: (e) => <span className="font-mono text-xs break-all">{[e.resource_type, e.resource_id].filter(Boolean).join(" ")}</span>, from: "md" },
    { key: "result", header: t("import.result"), cell: (e) => <ResultBadge result={e.result} />, nowrap: true },
    { key: "ip", header: t("audit.sourceIp"), cell: (e) => e.source_ip, from: "lg", nowrap: true },
    {
      key: "details",
      header: t("common.actions"),
      nowrap: true,
      // The subject names the row among others of the same action: by whom and when.
      cell: (e) => <RowActions subject={[e.action, e.actor_name, formatDateTime(lang, e.occurred_at)].filter(Boolean).join(" · ")} actions={[{ label: t("audit.details"), name: t("audit.details.of", { action: e.action }), onSelect: () => setOpen(e) }]} />,
    },
  ];
  const badId = (value: string) => (value.trim() !== "" && !UUID.test(value.trim()) ? t("audit.id.invalid") : undefined);

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title={t("nav.audit")}
        actions={
          <Button onClick={() => void exportCsv()} disabled={exporting} disabledReason={canExport ? undefined : t("audit.export.denied")}>
            {t("audit.export")}
          </Button>
        }
      />
      <div className="flex flex-wrap items-end gap-3">
        <TextField label={t("audit.from")} type="datetime-local" value={from} onChange={(e) => setFrom(e.target.value)} />
        <TextField label={t("audit.to")} type="datetime-local" value={to} onChange={(e) => setTo(e.target.value)} />
        <TextField label={t("audit.action")} value={action} onChange={(e) => setAction(e.target.value)} placeholder={t("audit.action.placeholder")} maxLength={64} />
        <TextField label={t("audit.resourceType")} value={resourceType} onChange={(e) => setResourceType(e.target.value)} maxLength={64} />
        <TextField label={t("audit.resourceId")} value={resourceId} onChange={(e) => setResourceId(e.target.value)} error={badId(resourceId)} maxLength={36} />
        <TextField label={t("audit.actorId")} value={actorId} onChange={(e) => setActorId(e.target.value)} error={badId(actorId)} maxLength={36} />
      </div>
      <p className="m-0 text-xs text-(--color-fg-muted)">{exportIgnores ? t("audit.export.partial") : t("audit.export.scope")}</p>

      <QueryState query={list.query} isEmpty={(d) => d.items.length === 0} empty={<EmptyState title={filtered ? t("common.noMatches") : t("audit.empty")} />}>
        {() => (
          <>
            <Table caption={t("nav.audit")} columns={columns} rows={list.items} rowKey={(e) => e.id} />
            <Pagination hasPrevious={list.hasPrevious} hasNext={list.hasNext} onPrevious={list.goPrevious} onNext={list.goNext} />
          </>
        )}
      </QueryState>
      <Details entry={open} onClose={() => setOpen(null)} />
    </div>
  );
}
