import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { api, type Schemas } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { useCan } from "../../auth/store";
import { ReasonDialog } from "../../components/app/dialogs";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { CardList, ListCard } from "../../components/app/CardList";
import { FilterBar } from "../../components/app/FilterBar";
import { RowActions, type RowAction } from "../../components/app/RowActions";
import { Badge, Button, Callout, ConfirmDialog, Dialog, EmptyState, Pagination, Table, cn, useToastStore, type Column } from "../../components/ui";
import { useLang, useT, type MessageKey } from "../../i18n";
import { formatDate } from "../../lib/format";
import { useAction, useWriteGuard } from "../../lib/useAction";
import { useWide } from "../../lib/useMediaQuery";
import { useNodes } from "../../lib/useNodes";
import { syncSummary } from "../panels/PanelsPage";
import { useCursorList } from "../../lib/useCursorList";
import { useDebounced } from "../../lib/useDebounced";
import { AllocationStatusBadge } from "../users/shared";
import { AllocateWizard } from "./AllocateWizard";
import { ReplaceDialog } from "./ReplaceDialog";

type Allocation = Schemas["Allocation"];
const STATUSES: Array<Allocation["status"]> = ["active", "revoking", "revoked", "expired"];

/** Which user holds which IP, and reclaiming them. */
export function AllocationsPage() {
  const t = useT();
  const lang = useLang();
  const queryClient = useQueryClient();
  const showToast = useToastStore((s) => s.show);
  const guard = useWriteGuard(useCan("allocation:write"));
  const panelGuard = useWriteGuard(useCan("panel:write"));
  const { run, busy } = useAction();
  const nodesQuery = useNodes(useCan("node:read"));
  const nodes = nodesQuery.data ?? [];
  const canReadPanels = useCan("panel:read");
  const panelsQuery = useQuery({ queryKey: ["/panels"], queryFn: ({ signal }) => api.get<{ items: Schemas["Panel"][] }>("/panels", { signal }), enabled: canReadPanels });
  const panels = panelsQuery.data?.items ?? [];
  // Without the nodes and panels it is not known whether a credential's panel still synchronises.
  const panelsUnknown = nodesQuery.isError || panelsQuery.isError;
  const [syncing, setSyncing] = useState(false);
  const [q, setQ] = useState("");
  // The status filter lives in the address, so a link (from the console) can open the list filtered.
  const [params, setParams] = useSearchParams();
  const asked = params.get("status") ?? "";
  const status = (STATUSES as string[]).includes(asked) ? asked : "";
  const setStatus = (next: string) => setParams(next ? { status: next } : {}, { replace: true });
  const [allocating, setAllocating] = useState(false);
  const [revoking, setRevoking] = useState<Allocation | null>(null);
  /** An allocation that was just reclaimed: what is left to do is spelled out once. */
  const [reclaimed, setReclaimed] = useState<Allocation | null>(null);
  const [confirming, setConfirming] = useState<Allocation | null>(null);
  const [replacing, setReplacing] = useState<Allocation | null>(null);
  const [replaced, setReplaced] = useState<{ created: Allocation; old: Allocation } | null>(null);
  const search = useDebounced(q.trim());
  const list = useCursorList<Allocation>("/allocations", { q: search, status });
  const wide = useWide();
  const clear = () => {
    setQ("");
    setStatus("");
  };
  const filtered = Boolean(search || status);
  // Asked for on its own: the list below shows one page of one filter.
  const waitingQuery = useQuery({
    queryKey: ["/allocations", "waiting"],
    queryFn: ({ signal }) => api.get<Schemas["AllocationPage"]>("/allocations", { query: { status: "revoking", page_size: 100 }, signal }),
  });
  const waiting = waitingQuery.data?.items.length ?? 0;
  const waitingCount = waitingQuery.data?.next_cursor ? `${waiting}+` : String(waiting);

  // Which panel an allocation's credential comes from, when it was synchronised from one.
  const panelOf = (a: Allocation) => {
    const node = nodes.find((n) => n.id === a.node_id);
    return node?.panel_id ? panels.find((p) => p.id === node.panel_id) : undefined;
  };
  // A synchronised credential is confirmed by the synchronisation, unless its panel was switched off.
  const awaitsSync = (a: Allocation) => a.credential_source === "xui" && panelOf(a)?.enabled !== false;
  const syncNow = async (panelId: string) => {
    setSyncing(true);
    try {
      const result = await api.post<Schemas["SyncResult"]>(`/panels/${panelId}/sync`);
      showToast(syncSummary(t, result), result.ok ? "info" : "error");
    } catch (e) {
      showToast(errorMessage(t, e), "error");
    } finally {
      setSyncing(false);
      await queryClient.invalidateQueries();
    }
  };

  /** What is still to be done for an allocation waiting for its credential to be disabled upstream. */
  const waitingNote = (a: Allocation) => {
    if (a.credential_source === "xui" && panelsUnknown) return <span className="text-xs">{t("allocations.panelUnknown")}</span>;
    if (!awaitsSync(a)) return null;
    // The platform will see for itself when the client was disabled: no statement is asked for.
    return (
      <>
        <span className="text-xs">{t("allocations.awaitsSync", { credential: a.credential_label, panel: panelOf(a)?.name ?? a.node_name })}</span>
        <span className="text-xs text-(--color-fg-muted)">{t("allocations.awaitsSync.only")}</span>
      </>
    );
  };

  const actionsOf = (a: Allocation): RowAction[] => {
    const of = { address: a.ip_address };
    if (a.status === "revoking" && a.credential_source === "xui" && panelsUnknown) {
      return [{ label: t("common.retry"), name: t("allocations.retry.of", of), onSelect: () => void Promise.all([nodesQuery.refetch(), panelsQuery.refetch()]) }];
    }
    if (a.status === "revoking" && awaitsSync(a)) {
      const panel = panelOf(a);
      return panel ? [{ label: t("panels.syncNow"), name: t("panels.syncNow.of", { name: panel.name }), disabled: syncing, disabledReason: panelGuard, onSelect: () => void syncNow(panel.id) }] : [];
    }
    if (a.status === "revoking") {
      return [{ label: t("allocations.confirmUpstream"), name: t("allocations.confirmUpstream.of", of), disabledReason: guard, onSelect: () => setConfirming(a) }];
    }
    if (a.status !== "active") return [];
    return [
      { label: t("allocations.replace"), name: t("allocations.replace.of", of), disabledReason: guard, onSelect: () => setReplacing(a) },
      ...(a.is_default
        ? []
        : [{ label: t("allocations.setDefault"), name: t("allocations.setDefault.of", of), disabled: busy, disabledReason: guard, onSelect: () => void run(() => api.post(`/allocations/${a.id}/set-default`), t("allocations.setDefault.done", of)) }]),
      { label: t("allocations.revoke"), name: t("allocations.revoke.of", of), danger: true, disabledReason: guard, onSelect: () => setRevoking(a) },
    ];
  };

  // In a line of text (a card on a phone) a link is underlined, not told apart by its color alone.
  const userLink = (a: Allocation, inText = false) => (
    <Link to={`/users/${a.user_id}`} className={cn("text-(--color-primary)", inText && "underline")}>
      {a.username}
    </Link>
  );

  const columns: Array<Column<Allocation>> = [
    { key: "user", header: t("devices.user"), kind: "primary", cell: (a) => userLink(a), from: "md" },
    {
      key: "ip",
      header: t("allocations.ip"),
      kind: "id",
      cell: (a) => (
        <span className="flex flex-col gap-1">
          <span className="flex flex-wrap items-center gap-2">
            <span>{a.ip_address}</span>
            {a.is_default ? <Badge tone="primary">{t("allocations.default")}</Badge> : null}
          </span>
          {/* On a phone the user column is hidden: who holds the IP goes under it. */}
          <span className="font-sans text-xs md:hidden">{userLink(a)}</span>
        </span>
      ),
    },
    { key: "node", header: t("allocations.node"), cell: (a) => a.node_name, from: "md" },
    { key: "credential", header: t("allocations.credential"), cell: (a) => a.credential_label, from: "lg" },
    {
      key: "status",
      header: t("common.status"),
      kind: "status",
      cell: (a) =>
        a.status === "revoking" ? (
          <span className="flex max-w-xs flex-col gap-1 whitespace-normal">
            <span>
              <AllocationStatusBadge status={a.status} />
            </span>
            {waitingNote(a)}
          </span>
        ) : (
          <AllocationStatusBadge status={a.status} />
        ),
    },
    { key: "expires", header: t("ips.expires"), kind: "datetime", cell: (a) => formatDate(lang, a.expires_at), from: "lg" },
    {
      key: "actions",
      header: t("common.actions"),
      kind: "actions",
      cell: (a) => {
        const actions = actionsOf(a);
        return actions.length > 0 ? <RowActions subject={a.ip_address} actions={actions} /> : null;
      },
    },
  ];

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title={t("nav.allocations")}
        actions={
          <Button variant="primary" onClick={() => setAllocating(true)} disabledReason={guard}>
            {t("allocate.title")}
          </Button>
        }
      />
      <FilterBar
        search={{ label: t("common.search"), value: q, onChange: setQ, placeholder: t("allocations.search.placeholder") }}
        filters={[{ key: "status", label: t("common.status"), value: status, onChange: setStatus, options: [{ value: "", label: t("common.all") }, ...STATUSES.map((s) => ({ value: s, label: t(`allocations.status.${s}` as MessageKey) }))] }]}
        onClear={clear}
      />

      {waiting > 0 ? (
        <Callout
          tone="warning"
          title={t("allocations.waiting.title", { count: waitingCount })}
          action={status === "revoking" ? undefined : <Button onClick={() => setStatus("revoking")}>{t("allocations.waiting.show")}</Button>}
        >
          {t("allocations.waiting.body")}
        </Callout>
      ) : null}

      <QueryState
        query={list.query}
        isEmpty={(d) => d.items.length === 0}
        empty={
          <EmptyState
            title={filtered ? t("common.noMatches") : t("allocations.empty.title")}
            body={filtered ? undefined : t("allocations.empty.body")}
            action={
              filtered ? (
                <Button variant="primary" onClick={clear}>
                  {t("filter.clear")}
                </Button>
              ) : (
                <Button variant="primary" onClick={() => setAllocating(true)} disabledReason={guard}>
                  {t("allocate.title")}
                </Button>
              )
            }
          />
        }
      >
        {() => (
          <>
            {wide ? (
              <Table caption={t("nav.allocations")} columns={columns} rows={list.items} rowKey={(a) => a.id} />
            ) : (
              <CardList
                caption={t("nav.allocations")}
                rows={list.items}
                rowKey={(a) => a.id}
                render={(a) => {
                  const actions = actionsOf(a);
                  return (
                    <ListCard
                      title={
                        <span className="flex flex-wrap items-center gap-2">
                          <span className="font-mono">{a.ip_address}</span>
                          {a.is_default ? <Badge tone="primary">{t("allocations.default")}</Badge> : null}
                        </span>
                      }
                      badge={<AllocationStatusBadge status={a.status} />}
                      detail={
                        <>
                          {userLink(a, true)} · {a.node_name || "—"}
                        </>
                      }
                      meta={`${t("allocations.credential.at", { label: a.credential_label || "—" })} · ${t("allocations.expires.at", { date: formatDate(lang, a.expires_at) })}`}
                      note={a.status === "revoking" ? waitingNote(a) : undefined}
                      actions={actions.length > 0 ? <RowActions layout="card" subject={a.ip_address} actions={actions} /> : undefined}
                    />
                  );
                }}
              />
            )}
            <Pagination hasPrevious={list.hasPrevious} hasNext={list.hasNext} onPrevious={list.goPrevious} onNext={list.goNext} />
          </>
        )}
      </QueryState>

      <AllocateWizard
        open={allocating}
        onClose={() => setAllocating(false)}
        onAllocated={(a) => {
          setAllocating(false);
          showToast(t("allocate.done", { address: a.ip_address, username: a.username }));
        }}
      />
      <ReplaceDialog
        allocation={replacing}
        onClose={() => setReplacing(null)}
        onReplaced={(created, old) => {
          setReplacing(null);
          setReplaced({ created, old });
        }}
      />
      <Dialog
        open={replaced !== null}
        title={t("replace.done.title")}
        onClose={() => setReplaced(null)}
        footer={
          <Button variant="primary" onClick={() => setReplaced(null)}>
            {t("common.done")}
          </Button>
        }
      >
        <p className="m-0 text-sm">{t("replace.done.body", { username: replaced?.created.username ?? "", address: replaced?.created.ip_address ?? "", old: replaced?.old.ip_address ?? "" })}</p>
      </Dialog>

      <ReasonDialog
        open={revoking !== null}
        title={t("allocations.revoke.title", { address: revoking?.ip_address ?? "", username: revoking?.username ?? "" })}
        body={t("allocations.revoke.body")}
        confirmLabel={t("allocations.revoke")}
        onCancel={() => setRevoking(null)}
        onSubmit={async (reason) => {
          if (!revoking) return;
          let result: Allocation;
          try {
            result = await api.post<Allocation>(`/allocations/${revoking.id}/revoke`, { reason });
          } finally {
            await queryClient.invalidateQueries();
          }
          setRevoking(null);
          setReclaimed(result);
        }}
      />
      <Dialog
        open={reclaimed !== null}
        title={t("allocations.reclaimed.title")}
        onClose={() => setReclaimed(null)}
        footer={
          <Button variant="primary" onClick={() => setReclaimed(null)}>
            {t("common.done")}
          </Button>
        }
      >
        <p className="m-0 text-sm">{t("allocations.reclaimed.removed", { username: reclaimed?.username ?? "" })}</p>
        {reclaimed && awaitsSync(reclaimed) ? (
          <>
            <p className="m-0 text-sm font-semibold">{t("allocations.reclaimed.todo.synced", { credential: reclaimed.credential_label, panel: panelOf(reclaimed)?.name ?? reclaimed.node_name, address: reclaimed.ip_address })}</p>
            <p className="m-0 text-sm text-(--color-fg-muted)">{t("allocations.reclaimed.then.synced")}</p>
            <p className="m-0 text-sm text-(--color-fg-muted)">{t("allocations.awaitsSync.only")}</p>
          </>
        ) : (
          <>
            <p className="m-0 text-sm font-semibold">{t("allocations.reclaimed.todo", { credential: reclaimed?.credential_label ?? "", node: reclaimed?.node_name ?? "", address: reclaimed?.ip_address ?? "" })}</p>
            <p className="m-0 text-sm text-(--color-fg-muted)">{t("allocations.reclaimed.then")}</p>
          </>
        )}
      </Dialog>

      <ConfirmDialog
        open={confirming !== null}
        title={t("allocations.confirmUpstream.title", { credential: confirming?.credential_label ?? "", node: confirming?.node_name ?? "" })}
        body={t("allocations.confirmUpstream.body", { address: confirming?.ip_address ?? "" })}
        confirmLabel={t("allocations.confirmUpstream.confirm")}
        busy={busy}
        onCancel={() => setConfirming(null)}
        onConfirm={() => {
          if (!confirming) return;
          void run(() => api.post(`/allocations/${confirming.id}/confirm-upstream-disabled`), t("allocations.confirmUpstream.done", { address: confirming.ip_address })).then(() => setConfirming(null));
        }}
      />
    </div>
  );
}
