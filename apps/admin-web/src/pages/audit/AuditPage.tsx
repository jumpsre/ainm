import { useState, type ReactNode } from "react";
import { api, type Schemas } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { useCan } from "../../auth/store";
import { PageHeader } from "../../components/app/PageHeader";
import { RowActions } from "../../components/app/RowActions";
import { QueryState } from "../../components/app/QueryState";
import { Badge, Button, Drawer, EmptyState, LogTime, Pagination, Table, TextField, useToastStore, type Column } from "../../components/ui";
import { Icon } from "../../layout/icons";
import { useLang, useT, type Translate } from "../../i18n";
import { downloadText } from "../../lib/download";
import { formatDateTime } from "../../lib/format";
import { resultTone } from "../../lib/statusTones";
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

/**
 * Who did it. A system job is "System", and the panel synchronisation, the
 * one a reader meets most, is named as such; internal job names are not shown.
 */
export function actorName(t: Translate, e: Pick<Entry, "actor_type" | "actor_name">): string {
  if (e.actor_type === "system") return e.actor_name === "sync" ? t("audit.actor.sync") : t("audit.actorType.system");
  return e.actor_name || t(`audit.actorType.${e.actor_type}`);
}

/** The record a change was made to: its type and, for a UUID, its first eight characters. The details show it in full. */
export function resourceText(e: Pick<Entry, "resource_type" | "resource_id">): string {
  const id = e.resource_id && UUID.test(e.resource_id) ? e.resource_id.slice(0, 8) : e.resource_id;
  return [e.resource_type, id].filter(Boolean).join(" · ");
}

function ResultBadge({ result }: { result: Entry["result"] }) {
  const t = useT();
  return <Badge tone={resultTone(result)}>{t(`login.result.${result}`)}</Badge>;
}

/** One audit record in full, with what the change replaced next to what it put there. */
function Details({ entry, onClose }: { entry: Entry | null; onClose: () => void }) {
  const t = useT();
  const rows = entry ? diffRows(entry.before, entry.after) : [];
  const columns: Array<Column<(typeof rows)[number]>> = [
    {
      key: "field",
      header: t("audit.field"),
      cell: (r) => (
        <span className="flex flex-wrap items-center gap-2">
          <span className="font-mono text-xs wrap-anywhere">{r.field}</span>
          {r.changed ? <Badge tone="warning">{t("audit.changed")}</Badge> : null}
        </span>
      ),
    },
    // Values are shown as plain text, whatever they contain.
    { key: "before", header: t("audit.before"), cell: (r) => <span className="font-mono text-xs wrap-anywhere whitespace-pre-wrap">{r.before || "—"}</span> },
    { key: "after", header: t("audit.after"), cell: (r) => <span className="font-mono text-xs wrap-anywhere whitespace-pre-wrap">{r.after || "—"}</span> },
  ];
  return (
    <Drawer open={entry !== null} title={t("audit.details")} onClose={onClose}>
      {entry ? (
        <>
          <dl className="m-0 flex flex-col gap-2 text-sm">
            <Line label={t("audit.time")} value={entry.occurred_at}>
              <LogTime iso={entry.occurred_at} />
            </Line>
            <Line label={t("audit.actor")} value={actorName(t, entry)} />
            <Line label={t("audit.action")} value={entry.action} />
            <Line label={t("audit.resource")} value={entry.resource_type} />
            <Line label={t("audit.resourceId")} value={entry.resource_id ?? ""} copy />
            <Line label={t("audit.sourceIp")} value={entry.source_ip} />
            <Line label={t("audit.requestId")} value={entry.request_id} />
          </dl>
          {rows.length > 0 ? <Table caption={t("audit.diff")} columns={columns} rows={rows} rowKey={(r) => r.field} /> : <p className="m-0 text-sm text-(--color-fg-muted)">{t("audit.noDiff")}</p>}
        </>
      ) : null}
    </Drawer>
  );
}

/** One fact of the entry. `children` shows it differently from its plain text, such as a time. */
function Line({ label, value, copy, children }: { label: string; value: string; copy?: boolean; children?: ReactNode }) {
  const t = useT();
  const [copied, setCopied] = useState(false);
  const copyValue = async () => {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
    } catch {
      // No clipboard access: the text is on screen to be copied by hand.
    }
  };
  const copyName = copied ? t("common.copied") : t("common.copy");
  return (
    <div className="flex flex-col gap-1">
      <dt className="text-xs text-(--color-fg-muted)">{label}</dt>
      <dd className="m-0 flex items-center gap-2 font-mono text-xs wrap-anywhere">
        {children ?? (value || "—")}
        {copy && value ? (
          <Button variant="ghost" size="table" className="shrink-0" aria-label={copyName} title={copyName} onClick={() => void copyValue()}>
            <Icon name="copy" size={16} />
          </Button>
        ) : null}
      </dd>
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
    {
      key: "time",
      header: t("audit.time"),
      kind: "datetime",
      cell: (e) => (
        <span className="flex flex-col gap-1">
          <LogTime iso={e.occurred_at} />
          {/* On a phone the action column is hidden: it goes under the time. */}
          <span className="font-mono text-xs wrap-anywhere md:hidden">{e.action}</span>
        </span>
      ),
    },
    { key: "actor", header: t("audit.actor"), cell: (e) => <span className="wrap-anywhere">{actorName(t, e)}</span>, from: "md" },
    { key: "action", header: t("audit.action"), cell: (e) => <span className="font-mono text-xs wrap-anywhere">{e.action}</span>, from: "md" },
    { key: "resource", header: t("audit.resource"), kind: "id", cell: (e) => <span className="text-xs">{resourceText(e)}</span>, from: "md" },
    { key: "result", header: t("import.result"), kind: "status", cell: (e) => <ResultBadge result={e.result} /> },
    { key: "ip", header: t("audit.sourceIp"), cell: (e) => e.source_ip, from: "lg", nowrap: true },
    {
      key: "details",
      header: t("common.actions"),
      kind: "actions",
      // The subject names the row among others of the same action: by whom and when.
      cell: (e) => <RowActions subject={[e.action, actorName(t, e), formatDateTime(lang, e.occurred_at, true)].filter(Boolean).join(" · ")} actions={[{ label: t("audit.details"), name: t("audit.details.of", { action: e.action }), onSelect: () => setOpen(e) }]} />,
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
