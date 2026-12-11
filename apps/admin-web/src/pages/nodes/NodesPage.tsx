import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api } from "../../api/client";
import { useCan } from "../../auth/store";
import { FilterBar } from "../../components/app/FilterBar";
import { PageHeader } from "../../components/app/PageHeader";
import { ListState } from "../../components/app/ListState";
import { RowActions, SyncedNote } from "../../components/app/RowActions";
import { Badge, Button, ConfirmDialog, EmptyState, Table, type Column } from "../../components/ui";
import { useT, type MessageKey } from "../../i18n";
import { useAction, useWriteGuard } from "../../lib/useAction";
import { nodeTone, nodeUpstreamTone } from "../../lib/statusTones";
import { useCursorList } from "../../lib/useCursorList";
import { useListFilters, type FilterSpec } from "../../lib/useListFilters";
import { LinkImportDialog } from "./LinkImportDialog";
import { NodeFormDialog } from "./NodeForm";
import type { Node } from "./protocols";

/** Where a node comes from: by hand, or a 3x-ui panel and the inbound's state there. */
function Source({ node: n }: { node: Node }) {
  const t = useT();
  return (
    <span className="flex flex-col gap-1">
      <span>
        <Badge>{t(`credentials.source.${n.source}` as MessageKey)}</Badge>
      </span>
      {n.panel_name ? <span className="text-xs text-(--color-fg-muted)">{n.panel_name}</span> : null}
      {n.source === "xui" && (n.upstream_state === "disabled" || n.upstream_state === "missing") ? (
        <span>
          <Badge tone={nodeUpstreamTone(n.upstream_state)}>{t(n.upstream_state === "missing" ? "nodes.upstream.missing" : "nodes.upstream.disabled")}</Badge>
        </span>
      ) : null}
    </span>
  );
}

/** The filters, kept in the address (docs/plan/M3n-plan.md 2.1). */
const FILTERS = {
  q: { kind: "text" },
} satisfies Record<string, FilterSpec>;

/** The proxy servers users connect through. */
export function NodesPage() {
  const t = useT();
  const queryClient = useQueryClient();
  const guard = useWriteGuard(useCan("node:write"));
  const { run, busy } = useAction();
  const f = useListFilters(FILTERS);
  const [adding, setAdding] = useState(false);
  const [importing, setImporting] = useState(false);
  const [editing, setEditing] = useState<Node | null>(null);
  const [pending, setPending] = useState<{ op: "enable" | "disable" | "delete"; node: Node } | null>(null);
  const search = f.applied.q;
  const list = useCursorList<Node>("/nodes", { q: search }, 20, { remember: true });
  const refresh = () => queryClient.invalidateQueries();

  const columns: Array<Column<Node>> = [
    {
      key: "name",
      header: t("nodes.name"),
      kind: "primary",
      cell: (n) => (
        <span className="flex flex-col gap-1">
          <span>{n.name}</span>
          {n.group_name ? <span className="text-xs font-normal text-(--color-fg-muted)">{n.group_name}</span> : null}
          {/* Where the source column is left out (narrow screens), it is shown here instead. */}
          <span className="md:hidden" data-narrow="source">
            <Source node={n} />
          </span>
        </span>
      ),
    },
    {
      key: "source",
      header: t("credentials.source"),
      cell: (n) => <Source node={n} />,
      from: "md",
    },
    { key: "protocol", header: t("nodes.protocol"), kind: "status", cell: (n) => <Badge>{t(`nodes.protocol.${n.protocol}` as MessageKey)}</Badge>, from: "md" },
    { key: "server", header: t("nodes.address"), kind: "id", cell: (n) => <span className="text-xs">{`${n.server_address}:${n.server_port}`}</span>, from: "md" },
    { key: "status", header: t("common.status"), kind: "status", cell: (n) => <Badge tone={nodeTone(n.status)}>{t(n.status === "enabled" ? "nodes.status.enabled" : "nodes.status.disabled")}</Badge> },
    { key: "credentials", header: t("nav.credentials"), kind: "count", cell: (n) => n.credential_count, from: "lg" },
    { key: "ips", header: t("nodes.ips"), kind: "count", cell: (n) => n.ip_count, from: "lg" },
    {
      key: "actions",
      header: t("common.actions"),
      kind: "actions",
      cell: (n) =>
        n.source === "xui" ? (
          <SyncedNote />
        ) : (
          <RowActions
            subject={n.name}
            actions={[
              { label: t("common.edit"), name: t("nodes.edit.of", { name: n.name }), disabledReason: guard, onSelect: () => setEditing(n) },
              n.status === "enabled"
                ? { label: t("devices.disable"), name: t("nodes.disable.of", { name: n.name }), danger: true, disabledReason: guard, onSelect: () => setPending({ op: "disable", node: n }) }
                : { label: t("devices.enable"), name: t("nodes.enable.of", { name: n.name }), disabledReason: guard, onSelect: () => setPending({ op: "enable", node: n }) },
              { label: t("common.delete"), name: t("nodes.delete.of", { name: n.name }), danger: true, disabledReason: guard, onSelect: () => setPending({ op: "delete", node: n }) },
            ]}
          />
        ),
    },
  ];

  const confirm = () => {
    if (!pending) return;
    const { op, node } = pending;
    const action = op === "delete" ? () => api.delete(`/nodes/${node.id}`) : () => api.patch(`/nodes/${node.id}`, { version: node.version, status: op === "enable" ? "enabled" : "disabled" });
    void run(action).then(() => setPending(null));
  };

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title={t("nav.nodes")}
        actions={
          <>
            <Button onClick={() => setImporting(true)} disabledReason={guard}>
              {t("linkImport.open")}
            </Button>
            <Button variant="primary" onClick={() => setAdding(true)} disabledReason={guard}>
              {t("nodes.add")}
            </Button>
          </>
        }
        description={
          <>
            <p className="m-0">{t("nodes.readOnlyUpstream")}</p>
            <p className="m-0">{t("nodes.syncedReadOnly")}</p>
          </>
        }
      />
      <FilterBar search={{ label: t("common.search"), value: f.values.q, onChange: (v) => f.set("q", v), bind: f.bind("q"), placeholder: t("nodes.search.placeholder") }} filters={[]} onClear={f.clear} />

      <ListState
        list={list}
        empty={
          <EmptyState
            title={search ? t("common.noMatches") : t("nodes.empty.title")}
            body={search ? undefined : t("nodes.empty.body")}
            action={
              search ? (
                <Button variant="primary" onClick={f.clear}>
                  {t("filter.clear")}
                </Button>
              ) : (
                <Button variant="primary" onClick={() => setAdding(true)} disabledReason={guard}>
                  {t("nodes.add")}
                </Button>
              )
            }
          />
        }
      >
        {() => (
          <>
            <Table caption={t("nav.nodes")} columns={columns} rows={list.items} rowKey={(n) => n.id} />
          </>
        )}
      </ListState>

      <NodeFormDialog
        open={adding}
        onClose={() => setAdding(false)}
        onSubmit={async (protocol, body) => {
          await api.post<Node>("/nodes", { protocol, ...body });
          setAdding(false);
          await refresh();
        }}
      />
      <NodeFormDialog
        open={editing !== null}
        node={editing ?? undefined}
        onClose={() => setEditing(null)}
        onSubmit={async (_protocol, body, version) => {
          if (!editing) return;
          try {
            await api.patch(`/nodes/${editing.id}`, { version, ...body });
          } finally {
            await refresh();
          }
          setEditing(null);
        }}
      />
      <LinkImportDialog open={importing} onClose={() => setImporting(false)} onImported={refresh} />
      <ConfirmDialog
        open={pending !== null}
        title={pending ? t(`nodes.${pending.op}.title` as MessageKey, { name: pending.node.name }) : ""}
        body={pending ? t(`nodes.${pending.op}.body` as MessageKey) : ""}
        confirmLabel={pending ? t(pending.op === "delete" ? "common.delete" : pending.op === "enable" ? "devices.enable" : "devices.disable") : ""}
        danger={pending?.op !== "enable"}
        typeToConfirm={pending?.op === "delete" ? pending.node.name : undefined}
        typeLabel={t("nodes.delete.type")}
        busy={busy}
        onCancel={() => setPending(null)}
        onConfirm={confirm}
      />
    </div>
  );
}
