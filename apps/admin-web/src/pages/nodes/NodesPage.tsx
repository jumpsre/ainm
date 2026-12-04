import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api } from "../../api/client";
import { useCan } from "../../auth/store";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { Badge, Button, ConfirmDialog, EmptyState, Pagination, Table, TextField, type Column } from "../../components/ui";
import { useT, type MessageKey } from "../../i18n";
import { useAction, useWriteGuard } from "../../lib/useAction";
import { useCursorList } from "../../lib/useCursorList";
import { useDebounced } from "../../lib/useDebounced";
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
          <Badge tone={n.upstream_state === "missing" ? "danger" : "warning"}>{t(n.upstream_state === "missing" ? "nodes.upstream.missing" : "nodes.upstream.disabled")}</Badge>
        </span>
      ) : null}
    </span>
  );
}

/** The proxy servers users connect through. */
export function NodesPage() {
  const t = useT();
  const queryClient = useQueryClient();
  const guard = useWriteGuard(useCan("node:write"));
  const { run, busy } = useAction();
  const [q, setQ] = useState("");
  const [adding, setAdding] = useState(false);
  const [importing, setImporting] = useState(false);
  const [editing, setEditing] = useState<Node | null>(null);
  const [pending, setPending] = useState<{ op: "enable" | "disable" | "delete"; node: Node } | null>(null);
  const search = useDebounced(q.trim());
  const list = useCursorList<Node>("/nodes", { q: search });
  const refresh = () => queryClient.invalidateQueries();

  // A node that comes from a panel changes when the panel does, not here.
  const synced = (n: Node) => (n.source === "xui" ? t("nodes.synced") : undefined);

  const columns: Array<Column<Node>> = [
    {
      key: "name",
      header: t("nodes.name"),
      cell: (n) => (
        <span className="flex flex-col gap-1">
          <span className="font-semibold">{n.name}</span>
          {n.group_name ? <span className="text-xs text-(--color-fg-muted)">{n.group_name}</span> : null}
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
    { key: "protocol", header: t("nodes.protocol"), cell: (n) => <Badge>{t(`nodes.protocol.${n.protocol}` as MessageKey)}</Badge> },
    { key: "server", header: t("nodes.address"), cell: (n) => <span className="font-mono text-xs break-all">{`${n.server_address}:${n.server_port}`}</span>, from: "md" },
    { key: "status", header: t("common.status"), cell: (n) => (n.status === "enabled" ? <Badge tone="success">{t("nodes.status.enabled")}</Badge> : <Badge>{t("nodes.status.disabled")}</Badge>) },
    { key: "credentials", header: t("nav.credentials"), cell: (n) => n.credential_count, numeric: true, from: "lg" },
    { key: "ips", header: t("nodes.ips"), cell: (n) => n.ip_count, numeric: true, from: "lg" },
    {
      key: "actions",
      header: t("common.actions"),
      cell: (n) => (
        <div className="flex flex-wrap gap-2">
          <Button onClick={() => setEditing(n)} disabledReason={guard ?? synced(n)} aria-label={t("nodes.edit.of", { name: n.name })}>
            {t("common.edit")}
          </Button>
          <Button onClick={() => setPending({ op: n.status === "enabled" ? "disable" : "enable", node: n })} disabledReason={guard ?? synced(n)} aria-label={t(n.status === "enabled" ? "nodes.disable.of" : "nodes.enable.of", { name: n.name })}>
            {t(n.status === "enabled" ? "devices.disable" : "devices.enable")}
          </Button>
          <Button onClick={() => setPending({ op: "delete", node: n })} disabledReason={guard ?? synced(n)} aria-label={t("nodes.delete.of", { name: n.name })}>
            {t("common.delete")}
          </Button>
        </div>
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
      />
      <p className="m-0 text-sm text-(--color-fg-muted)">{t("nodes.readOnlyUpstream")}</p>
      <div className="flex flex-wrap items-end gap-3">
        <TextField label={t("common.search")} type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("nodes.search.placeholder")} maxLength={100} />
      </div>

      <QueryState
        query={list.query}
        isEmpty={(d) => d.items.length === 0}
        empty={
          <EmptyState
            title={search ? t("common.noMatches") : t("nodes.empty.title")}
            body={search ? undefined : t("nodes.empty.body")}
            action={
              search ? undefined : (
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
            <Pagination hasPrevious={list.hasPrevious} hasNext={list.hasNext} onPrevious={list.goPrevious} onNext={list.goNext} />
          </>
        )}
      </QueryState>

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
