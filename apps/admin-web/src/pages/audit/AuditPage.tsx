import { useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { api, type Schemas } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { useCan } from "../../auth/store";
import { LogList, LogRow } from "../../components/app/CardList";
import { FilterBar, FilterTag, type Filter, type FilterOption } from "../../components/app/FilterBar";
import { PageHeader } from "../../components/app/PageHeader";
import { RowActions } from "../../components/app/RowActions";
import { QueryState } from "../../components/app/QueryState";
import { Badge, Button, Drawer, EmptyState, LogTime, Pagination, Table, TextField, useToastStore, type Column } from "../../components/ui";
import { Icon } from "../../layout/icons";
import { useLang, useT, type MessageKey, type Translate } from "../../i18n";
import { downloadText } from "../../lib/download";
import { formatDateTime } from "../../lib/format";
import { resultTone } from "../../lib/statusTones";
import { useCursorList } from "../../lib/useCursorList";
import { useDebounced } from "../../lib/useDebounced";
import { useWide } from "../../lib/useMediaQuery";
import { AUDIT_GROUPS, AUDIT_RESOURCES, actionName, resourceName } from "./auditActions";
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

/** The record a change was made to, by the name of its type, and for a UUID its first eight characters. */
export function resourceLabel(t: Translate, e: Pick<Entry, "resource_type" | "resource_id">): string {
  const id = e.resource_id && UUID.test(e.resource_id) ? e.resource_id.slice(0, 8) : e.resource_id;
  return [resourceName(t, e.resource_type), id].filter(Boolean).join(" · ");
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

/**
 * One audit record in full, with what the change replaced next to what it put
 * there. `onRequest` lists every record the same request left: one action can
 * change several records, such as a synchronisation.
 */
function Details({ entry, onClose, onRequest }: { entry: Entry | null; onClose: () => void; onRequest: (id: string) => void }) {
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
            <Line label={t("audit.action")} value={entry.action}>
              <span className="flex flex-col gap-1 font-sans">
                <span className="text-sm">{actionName(t, entry.action)}</span>
                <span className="font-mono text-xs text-(--color-fg-muted)">{entry.action}</span>
              </span>
            </Line>
            <Line label={t("audit.resource")} value={resourceName(t, entry.resource_type)} />
            <Line label={t("audit.resourceId")} value={entry.resource_id ?? ""} copy />
            <Line label={t("audit.sourceIp")} value={entry.source_ip} />
            <Line
              label={t("audit.requestId")}
              value={entry.request_id}
              copy
              action={
                entry.request_id ? (
                  <Button variant="secondary" onClick={() => onRequest(entry.request_id)}>
                    {t("audit.request.all")}
                  </Button>
                ) : null
              }
            />
          </dl>
          {rows.length > 0 ? <Table caption={t("audit.diff")} columns={columns} rows={rows} rowKey={(r) => r.field} /> : <p className="m-0 text-sm text-(--color-fg-muted)">{t("audit.noDiff")}</p>}
        </>
      ) : null}
    </Drawer>
  );
}

/** One fact of the entry. `children` shows it differently from its plain text, such as a time; `action` goes under it. */
function Line({ label, value, copy, action, children }: { label: string; value: string; copy?: boolean; action?: ReactNode; children?: ReactNode }) {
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
  // Named by what it copies: the details have more than one.
  const copyName = copied ? t("common.copied") : t("common.copy.of", { label });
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
      {action ? <dd className="m-0">{action}</dd> : null}
    </div>
  );
}

type Range = "" | "today" | "7d" | "30d" | "custom";

/** Where a preset time range starts, worked out once when it is picked so the query stays the same. */
export function rangeStart(range: Range, now = new Date()): string | undefined {
  if (range === "today") {
    const start = new Date(now);
    start.setHours(0, 0, 0, 0);
    return start.toISOString();
  }
  if (range === "7d" || range === "30d") return new Date(now.getTime() - (range === "7d" ? 7 : 30) * 24 * 3600 * 1000).toISOString();
  return undefined;
}

/** Who changed what, and when. Records cannot be edited or deleted from here. */
export function AuditPage() {
  const t = useT();
  const lang = useLang();
  const wide = useWide();
  const canExport = useCan("audit:export");
  const canSeeAdmins = useCan("admin:manage");
  const showToast = useToastStore((s) => s.show);
  const [range, setRange] = useState<Range>("");
  const [since, setSince] = useState<string | undefined>(undefined);
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [action, setAction] = useState("");
  const [resourceType, setResourceType] = useState("");
  const [result, setResult] = useState("");
  const [actor, setActor] = useState<{ id: string; name: string } | null>(null);
  const [searchId, setSearchId] = useState("");
  const [open, setOpen] = useState<Entry | null>(null);
  const [exporting, setExporting] = useState(false);
  const admins = useQuery({ queryKey: ["/admins"], queryFn: ({ signal }) => api.get<{ items: Schemas["Admin"][] }>("/admins", { signal }), enabled: canSeeAdmins });

  const pickRange = (next: string) => {
    const r = next as Range;
    setRange(r);
    setSince(rangeStart(r));
  };
  const searchedId = useDebounced(searchId.trim());
  const filters = {
    action: action || undefined,
    resource_type: resourceType || undefined,
    // An object's ID or a request's: whoever holds one need not know which (docs/plan/M3l-plan.md 2.2).
    object_or_request_id: UUID.test(searchedId) ? searchedId : undefined,
    actor_id: actor?.id,
    result: result || undefined,
    from: range === "custom" ? toIso(from) : since,
    to: range === "custom" ? toIso(to) : undefined,
  };
  const list = useCursorList<Entry>("/audit-logs", filters);
  const filtered = Object.values(filters).some(Boolean);
  const clearAll = () => {
    pickRange("");
    setFrom("");
    setTo("");
    setAction("");
    setResourceType("");
    setResult("");
    setActor(null);
    setSearchId("");
  };
  /** Every record of one request, whatever the other filters were. */
  const showRequest = (id: string) => {
    clearAll();
    setSearchId(id);
    setOpen(null);
  };
  // The export takes the time range and the action; it has no other filters.
  const exportFilters = { from: filters.from, to: filters.to, action: filters.action };
  const exportIgnores = Boolean(filters.resource_type || filters.object_or_request_id || filters.actor_id || filters.result);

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

  /** An admin's name filters the list by that admin; a system job is not one to pick. */
  const actorCell = (e: Entry) =>
    e.actor_type === "admin" && e.actor_id ? (
      <button type="button" className="cursor-pointer border-0 bg-transparent p-0 text-left text-sm wrap-anywhere text-(--color-primary)" aria-label={t("audit.actor.filter", { name: actorName(t, e) })} onClick={() => setActor({ id: e.actor_id!, name: actorName(t, e) })}>
        {actorName(t, e)}
      </button>
    ) : (
      <span className="wrap-anywhere">{actorName(t, e)}</span>
    );
  const actionCell = (e: Entry) => (
    <span className="flex flex-col gap-1">
      <span className="font-semibold">{actionName(t, e.action)}</span>
      <span className="font-mono text-xs wrap-anywhere text-(--color-fg-muted)">{e.action}</span>
    </span>
  );

  const columns: Array<Column<Entry>> = [
    { key: "time", header: t("audit.time"), kind: "datetime", cell: (e) => <LogTime iso={e.occurred_at} brief /> },
    { key: "action", header: t("audit.action"), cell: actionCell },
    { key: "resource", header: t("audit.resource"), kind: "id", cell: (e) => <span className="font-sans text-xs">{resourceLabel(t, e)}</span>, from: "md" },
    { key: "actor", header: t("audit.actor"), cell: actorCell, from: "md" },
    { key: "result", header: t("import.result"), kind: "status", cell: (e) => <ResultBadge result={e.result} /> },
    { key: "ip", header: t("audit.sourceIp"), cell: (e) => e.source_ip, from: "lg", nowrap: true },
    {
      key: "details",
      header: t("common.actions"),
      kind: "actions",
      // The subject names the row among others of the same action: by whom and when.
      cell: (e) => <RowActions subject={[actionName(t, e.action), actorName(t, e), formatDateTime(lang, e.occurred_at, true)].filter(Boolean).join(" · ")} actions={[{ label: t("audit.details"), name: t("audit.details.of", { action: actionName(t, e.action) }), onSelect: () => setOpen(e) }]} />,
    },
  ];

  const actionOptions: FilterOption[] = [{ value: "", label: t("common.all") }, ...AUDIT_GROUPS.flatMap((g) => g.actions.map((a) => ({ value: a, label: actionName(t, a), group: t(`audit.group.${g.group}` as MessageKey) })))];
  const listed = (admins.data?.items ?? []).map((a) => ({ value: a.id, label: a.username }));
  // An actor picked from the table who is not in the list (removed since) is still shown as the filter in force.
  const actorOptions: FilterOption[] = [{ value: "", label: t("common.all") }, ...listed, ...(actor && !listed.some((o) => o.value === actor.id) ? [{ value: actor.id, label: actor.name }] : [])];
  const filterList: Filter[] = [
    {
      key: "range",
      label: t("audit.range"),
      value: range,
      onChange: pickRange,
      options: (["", "today", "7d", "30d", "custom"] as Range[]).map((r) => ({ value: r, label: t(`audit.range.${r || "all"}` as MessageKey) })),
      display: "chips",
    },
    { key: "action", label: t("audit.action"), value: action, onChange: setAction, options: actionOptions },
    { key: "type", label: t("audit.resourceType"), value: resourceType, onChange: setResourceType, options: [{ value: "", label: t("common.all") }, ...AUDIT_RESOURCES.map((r) => ({ value: r, label: resourceName(t, r) }))] },
    // Before the result on a wide screen, as drawn; last in the phone's panel, whose design has no "Who" (docs/plan/M3k-plan.md 2.3).
    ...(canSeeAdmins && wide
      ? [{ key: "actor", label: t("audit.actor"), value: actor?.id ?? "", onChange: (id: string) => setActor(id ? { id, name: actorOptions.find((o) => o.value === id)?.label ?? id } : null), options: actorOptions }]
      : []),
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
      display: "segments",
    },
    ...(canSeeAdmins && !wide
      ? [{ key: "actor", label: t("audit.actor"), value: actor?.id ?? "", onChange: (id: string) => setActor(id ? { id, name: actorOptions.find((o) => o.value === id)?.label ?? id } : null), options: actorOptions }]
      : []),
  ];
  // Without the admin list the actor picked from the table is shown as a tag (docs/plan/M3i-plan.md 3.3).
  const actorTag = actor && !canSeeAdmins ? <FilterTag label={t("audit.actor.tag", { name: actor.name })} removeLabel={t("audit.actor.remove", { name: actor.name })} onRemove={() => setActor(null)} /> : null;
  const idError = (value: string) => (value.trim() !== "" && !UUID.test(value.trim()) ? t("audit.id.invalid") : undefined);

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
      <FilterBar
        search={{ label: t("audit.search"), value: searchId, onChange: setSearchId, placeholder: t("audit.search"), error: idError(searchId), validate: idError, tagValue: (v) => (UUID.test(v) ? v.slice(0, 8) : v), maxLength: 36 }}
        filters={filterList}
        onClear={clearAll}
        tags={actorTag}
        tagCount={actorTag ? 1 : 0}
        pinned="range"
      />
      {range === "custom" ? (
        <div className="flex flex-wrap items-end gap-3">
          <TextField label={t("audit.from")} type="datetime-local" value={from} onChange={(e) => setFrom(e.target.value)} />
          <TextField label={t("audit.to")} type="datetime-local" value={to} onChange={(e) => setTo(e.target.value)} />
        </div>
      ) : null}
      <p className="m-0 text-xs text-(--color-fg-muted)">{exportIgnores ? t("audit.export.partial") : t("audit.export.scope")}</p>

      <QueryState
        query={list.query}
        isEmpty={(d) => d.items.length === 0}
        empty={
          <EmptyState
            title={filtered ? t("common.noMatches") : t("audit.empty")}
            action={
              filtered ? (
                <Button variant="primary" onClick={clearAll}>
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
              <Table caption={t("nav.audit")} columns={columns} rows={list.items} rowKey={(e) => e.id} />
            ) : (
              <LogList
                caption={t("nav.audit")}
                rows={list.items}
                rowKey={(e) => e.id}
                render={(e) => (
                  <LogRow
                    title={actionName(t, e.action)}
                    badge={<ResultBadge result={e.result} />}
                    detail={resourceLabel(t, e) || "—"}
                    meta={
                      <>
                        {actorName(t, e)} · <LogTime iso={e.occurred_at} brief />
                      </>
                    }
                    opens={t("audit.details")}
                    onOpen={() => setOpen(e)}
                  />
                )}
              />
            )}
            <Pagination hasPrevious={list.hasPrevious} hasNext={list.hasNext} onPrevious={list.goPrevious} onNext={list.goNext} />
          </>
        )}
      </QueryState>
      <Details entry={open} onClose={() => setOpen(null)} onRequest={showRequest} />
    </div>
  );
}
