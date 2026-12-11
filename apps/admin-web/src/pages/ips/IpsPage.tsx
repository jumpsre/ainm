import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { Link } from "react-router-dom";
import { api, type Schemas } from "../../api/client";
import { useCan } from "../../auth/store";
import { FormDialog } from "../../components/app/FormDialog";
import { PageHeader } from "../../components/app/PageHeader";
import { ListState } from "../../components/app/ListState";
import { QueryState } from "../../components/app/QueryState";
import { CardList, ListCard } from "../../components/app/CardList";
import { FilterBar } from "../../components/app/FilterBar";
import { RowActions, type RowAction } from "../../components/app/RowActions";
import { Button, ConfirmDialog, Drawer, EmptyState, SelectField, Table, TextField, type Column } from "../../components/ui";
import { useLang, useT, type MessageKey } from "../../i18n";
import { formatDate, formatDateTime } from "../../lib/format";
import { useAction, useWriteGuard } from "../../lib/useAction";
import { useCursorList } from "../../lib/useCursorList";
import { useListFilters, type FilterSpec } from "../../lib/useListFilters";
import { useIdempotent } from "../../lib/useIdempotencyKey";
import { useWide } from "../../lib/useMediaQuery";
import { useNodes } from "../../lib/useNodes";
import { AllocationStatusBadge } from "../users/shared";
import { IpFormDialog } from "./IpForm";
import { ADMIN_IP_STATUSES, IP_STATUSES, IpStatusBadge, ipPlace, type Ip } from "./shared";

type AdminStatus = (typeof ADMIN_IP_STATUSES)[number];

/** Moves an IP to another of the states an admin controls. */
function StatusDialog({ ip, onClose, onDone }: { ip: Ip | null; onClose: () => void; onDone: () => Promise<void> }) {
  const t = useT();
  const [status, setStatus] = useState<AdminStatus | "">("");
  const [note, setNote] = useState("");
  const [shown, setShown] = useState(ip);
  if (ip !== shown) {
    setShown(ip);
    setStatus("");
    setNote("");
  }
  return (
    <FormDialog
      open={ip !== null}
      title={t("ips.status.title", { address: ip?.address ?? "" })}
      invalid={status === ""}
      onClose={onClose}
      onSubmit={async () => {
        if (!ip) return;
        try {
          await api.post(`/ips/${ip.id}/status`, { status, note: note.trim() });
        } finally {
          await onDone();
        }
        onClose();
      }}
    >
      <p className="m-0 text-sm">{t("ips.status.body")}</p>
      <SelectField label={t("ips.status.new")} value={status} onChange={(e) => setStatus(e.target.value as AdminStatus | "")}>
        <option value="">{t("common.choose")}</option>
        {ADMIN_IP_STATUSES.filter((s) => s !== ip?.status).map((s) => (
          <option key={s} value={s}>
            {t(`ip.status.${s}` as MessageKey)}
          </option>
        ))}
      </SelectField>
      <TextField label={t("users.note")} value={note} onChange={(e) => setNote(e.target.value)} maxLength={500} />
    </FormDialog>
  );
}

/** Who held an IP, and when. */
function History({ ip, onClose }: { ip: Ip | null; onClose: () => void }) {
  const t = useT();
  const lang = useLang();
  const query = useQuery({
    queryKey: ["/ips", ip?.id, "history"],
    queryFn: ({ signal }) => api.get<Schemas["AllocationList"]>(`/ips/${ip!.id}/history`, { signal }),
    enabled: ip !== null,
  });
  return (
    <Drawer open={ip !== null} title={t("ips.history.title", { address: ip?.address ?? "" })} onClose={onClose}>
      {ip ? (
        <QueryState query={query} isEmpty={(d) => d.items.length === 0} empty={<EmptyState title={t("ips.history.empty")} />}>
          {(data) => (
            <ul className="m-0 flex list-none flex-col gap-3 p-0">
              {data.items.map((a) => (
                <li key={a.id} className="flex flex-col gap-1 border-b border-(--color-border) pb-3 text-sm">
                  <span className="flex flex-wrap items-center gap-2">
                    <span className="font-semibold">{a.username}</span>
                    <AllocationStatusBadge status={a.status} />
                  </span>
                  <span className="text-xs text-(--color-fg-muted)">{t("ips.history.from", { time: formatDateTime(lang, a.starts_at) })}</span>
                  {a.revoked_at ? <span className="text-xs text-(--color-fg-muted)">{t("ips.history.until", { time: formatDateTime(lang, a.revoked_at) })}</span> : null}
                  {a.revoke_reason ? <span className="text-xs">{t("ips.history.reason", { reason: a.revoke_reason })}</span> : null}
                </li>
              ))}
            </ul>
          )}
        </QueryState>
      ) : null}
    </Drawer>
  );
}

/** The filters, kept in the address (docs/plan/M3n-plan.md 2.1). */
const FILTERS = {
  q: { kind: "text" },
  status: { kind: "choice", options: IP_STATUSES },
  // Two letters, applied once typing pauses, like any text (docs/plan/M3n-plan.md 1, P8).
  country: { kind: "text", valid: (v: string) => /^[A-Za-z]{2}$/.test(v) },
  node: { kind: "id" },
} satisfies Record<string, FilterSpec>;

/** The pool of egress IPs that can be allocated to users. */
export function IpsPage() {
  const t = useT();
  const lang = useLang();
  const wide = useWide();
  const queryClient = useQueryClient();
  const guard = useWriteGuard(useCan("ip:write"));
  const { run, busy } = useAction();
  const nodesQuery = useNodes(useCan("node:read"));
  const nodes = nodesQuery.data ?? [];
  const f = useListFilters(FILTERS);
  const { status, node: nodeId } = f.applied;
  const [adding, setAdding] = useState(false);
  const idempotent = useIdempotent(adding);
  const [editing, setEditing] = useState<Ip | null>(null);
  const [changing, setChanging] = useState<Ip | null>(null);
  const [removing, setRemoving] = useState<Ip | null>(null);
  const [history, setHistory] = useState<Ip | null>(null);
  const search = f.applied.q;
  const countryFilter = f.applied.country.toUpperCase();
  const list = useCursorList<Ip>("/ips", { q: search, status, country: countryFilter, node_id: nodeId }, 20, { remember: true });
  const filtered = Boolean(search || status || countryFilter || nodeId);
  const refresh = () => queryClient.invalidateQueries();

  const actionsOf = (ip: Ip): RowAction[] => [
    { label: t("common.edit"), name: t("ips.edit.of", { address: ip.address }), disabledReason: guard, onSelect: () => setEditing(ip) },
    { label: t("ips.status.change"), name: t("ips.status.of", { address: ip.address }), disabledReason: guard, onSelect: () => setChanging(ip) },
    { label: t("ips.history"), name: t("ips.history.of", { address: ip.address }), onSelect: () => setHistory(ip) },
    { label: t("common.delete"), name: t("ips.delete.of", { address: ip.address }), danger: true, disabledReason: guard, onSelect: () => setRemoving(ip) },
  ];
  const clear = f.clear;

  const columns: Array<Column<Ip>> = [
    {
      key: "address",
      header: t("ips.address"),
      kind: "primary",
      cell: (ip) => (
        <span className="flex flex-col gap-1">
          <span className="font-mono">{ip.address}</span>
          {ip.label ? <span className="text-xs font-normal text-(--color-fg-muted)">{ip.label}</span> : null}
        </span>
      ),
    },
    { key: "status", header: t("common.status"), kind: "status", cell: (ip) => <IpStatusBadge status={ip.status} /> },
    { key: "place", header: t("ips.place"), cell: ipPlace, from: "md" },
    { key: "type", header: t("ips.type"), cell: (ip) => t(`ips.type.${ip.ip_type}` as MessageKey), from: "lg", nowrap: true },
    { key: "node", header: t("ips.node"), cell: (ip) => ip.node_name, from: "md" },
    {
      key: "user",
      header: t("ips.allocatedTo"),
      from: "md",
      cell: (ip) =>
        ip.allocated_to ? (
          <Link to={`/users/${ip.allocated_to.user_id}`} className="wrap-anywhere text-(--color-primary)">
            {ip.allocated_to.username}
          </Link>
        ) : null,
    },
    { key: "expires", header: t("ips.expires"), kind: "datetime", cell: (ip) => formatDate(lang, ip.expires_at), from: "lg" },
    {
      key: "actions",
      header: t("common.actions"),
      kind: "actions",
      cell: (ip) => <RowActions subject={ip.address} actions={actionsOf(ip)} />,
    },
  ];

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title={t("nav.ips")}
        actions={
          <>
            {guard ? (
              <Button disabledReason={guard}>{t("ips.import")}</Button>
            ) : (
              <Link to="/ips/import" className="inline-flex min-h-11 items-center rounded-md border border-(--color-border) bg-(--color-surface) px-4 text-sm text-(--color-fg) no-underline">
                {t("ips.import")}
              </Link>
            )}
            <Button variant="primary" onClick={() => setAdding(true)} disabledReason={guard}>
              {t("ips.add")}
            </Button>
          </>
        }
      />
      <FilterBar
        search={{ label: t("common.search"), value: f.values.q, onChange: (v) => f.set("q", v), bind: f.bind("q"), placeholder: t("ips.search.placeholder") }}
        filters={[
          { key: "status", label: t("common.status"), value: status, onChange: (v) => f.set("status", v), options: [{ value: "", label: t("common.all") }, ...IP_STATUSES.map((s) => ({ value: s, label: t(`ip.status.${s}` as MessageKey) }))] },
          { key: "country", label: t("ips.country"), value: f.values.country, onChange: (v) => f.set("country", v), bind: f.bind("country"), width: "sm" as const, text: { placeholder: t("ips.country.placeholder"), maxLength: 2 } },
          ...(nodes.length > 0 ? [{ key: "node", label: t("ips.node"), value: nodeId, onChange: (v: string) => f.set("node", v), options: [{ value: "", label: t("common.all") }, ...nodes.map((n) => ({ value: n.id, label: n.name }))] }] : []),
        ]}
        onClear={clear}
      />

      <ListState
        list={list}
        empty={
          <EmptyState
            title={filtered ? t("common.noMatches") : t("ips.empty.title")}
            body={filtered ? undefined : t("ips.empty.body")}
            action={
              filtered ? (
                <Button variant="primary" onClick={clear}>
                  {t("filter.clear")}
                </Button>
              ) : (
                <Button variant="primary" onClick={() => setAdding(true)} disabledReason={guard}>
                  {t("ips.add")}
                </Button>
              )
            }
          />
        }
      >
        {() => (
          <>
            {wide ? (
              <Table caption={t("nav.ips")} columns={columns} rows={list.items} rowKey={(ip) => ip.id} />
            ) : (
              <CardList
                caption={t("nav.ips")}
                rows={list.items}
                rowKey={(ip) => ip.id}
                render={(ip) => (
                  <ListCard
                    title={<span className="font-mono">{ip.address}</span>}
                    badge={<IpStatusBadge status={ip.status} />}
                    detail={ip.label || "—"}
                    meta={`${ipPlace(ip)} · ${t("ips.node")} ${ip.node_name || "—"}`}
                    aside={
                      <>
                        {t("ips.allocatedTo")}{" "}
                        {ip.allocated_to ? (
                          <Link to={`/users/${ip.allocated_to.user_id}`} className="text-(--color-primary) underline">
                            {ip.allocated_to.username}
                          </Link>
                        ) : (
                          "—"
                        )}
                      </>
                    }
                    actions={<RowActions layout="card" subject={ip.address} actions={actionsOf(ip)} />}
                  />
                )}
              />
            )}
          </>
        )}
      </ListState>

      <IpFormDialog
        open={adding}
        nodes={nodes}
        nodesFailed={nodesQuery.isError}
        onClose={() => setAdding(false)}
        onSubmit={async (address, fields) => {
          const body = { address, ...fields };
          await idempotent(body, (key) => api.post<Ip>("/ips", body, { headers: { "Idempotency-Key": key } }));
          setAdding(false);
          await refresh();
        }}
      />
      <IpFormDialog
        open={editing !== null}
        ip={editing ?? undefined}
        nodes={nodes}
        nodesFailed={nodesQuery.isError}
        onClose={() => setEditing(null)}
        onSubmit={async (_address, fields, version) => {
          if (!editing) return;
          try {
            await api.patch(`/ips/${editing.id}`, { version, ...fields });
          } finally {
            await refresh();
          }
          setEditing(null);
        }}
      />
      <StatusDialog ip={changing} onClose={() => setChanging(null)} onDone={refresh} />
      <History ip={history} onClose={() => setHistory(null)} />
      <ConfirmDialog
        open={removing !== null}
        title={t("ips.delete.title", { address: removing?.address ?? "" })}
        body={t("ips.delete.body")}
        confirmLabel={t("common.delete")}
        danger
        busy={busy}
        onCancel={() => setRemoving(null)}
        onConfirm={() => {
          if (!removing) return;
          void run(() => api.delete(`/ips/${removing.id}`), t("ips.deleted")).then(() => setRemoving(null));
        }}
      />
    </div>
  );
}
