import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { Link } from "react-router-dom";
import { api, type Schemas } from "../../api/client";
import { useCan } from "../../auth/store";
import { FilterBar } from "../../components/app/FilterBar";
import { PageHeader } from "../../components/app/PageHeader";
import { ListState } from "../../components/app/ListState";
import { RowActions, SyncedNote } from "../../components/app/RowActions";
import { useReauth } from "../../components/app/Reauth";
import { Badge, Button, ConfirmDialog, EmptyState, SECRET_VISIBLE_MS, SecretField, Table, type Column } from "../../components/ui";
import { useLang, useT, type MessageKey } from "../../i18n";
import { formatDateTime } from "../../lib/format";
import { Cancelled } from "../../lib/cancelled";
import { useAction, useWriteGuard } from "../../lib/useAction";
import { credentialUpstreamTone } from "../../lib/statusTones";
import { useCursorList } from "../../lib/useCursorList";
import { useListFilters, type FilterSpec } from "../../lib/useListFilters";
import { useNodes } from "../../lib/useNodes";
import { CredentialFormDialog } from "./CredentialForm";

type Credential = Schemas["Credential"];

/** A credential's state on the proxy server, with its expiry there and when it was last checked. */
function Upstream({ credential: c }: { credential: Credential }) {
  const t = useT();
  const lang = useLang();
  return (
    <span className="flex flex-col gap-1">
      <span>
        <Badge tone={credentialUpstreamTone(c.upstream_state, c.allocated_to !== null)}>{t(`credentials.upstream.${c.upstream_state}` as MessageKey)}</Badge>
      </span>
      {c.upstream_expires_at ? <span className="text-xs text-(--color-fg-muted) md:whitespace-nowrap">{t("credentials.upstream.expires", { time: formatDateTime(lang, c.upstream_expires_at) })}</span> : null}
      {c.upstream_checked_at ? <span className="text-xs text-(--color-fg-muted) md:whitespace-nowrap">{t("credentials.upstream.checked", { time: formatDateTime(lang, c.upstream_checked_at) })}</span> : null}
      {/* 3x-ui stops such a client by itself but leaves it enabled, and the platform releases only on a disabled or deleted client. */}
      {c.source === "xui" && (c.upstream_state === "expired" || c.upstream_state === "depleted") ? <span className="text-xs">{t("credentials.upstream.notReleased")}</span> : null}
    </span>
  );
}

/** The filters, kept in the address (docs/plan/M3n-plan.md 2.1). */
const FILTERS = {
  q: { kind: "text" },
  node: { kind: "id" },
  allocated: { kind: "choice", options: ["yes", "no"] },
} satisfies Record<string, FilterSpec>;

/** The accounts on the proxy servers that can be given to users. */
export function CredentialsPage() {
  const t = useT();
  const queryClient = useQueryClient();
  const guard = useWriteGuard(useCan("credential:write"));
  const canReveal = useCan("credential:reveal");
  const { run, busy } = useAction();
  const { withReauth, dialog: reauthDialog } = useReauth();
  const nodesQuery = useNodes(useCan("node:read"));
  const nodes = nodesQuery.data ?? [];
  const f = useListFilters(FILTERS);
  const { node: nodeId, allocated } = f.applied;
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<Credential | null>(null);
  const [removing, setRemoving] = useState<Credential | null>(null);
  /** A secret the admin asked to see, waiting for them to accept that this is recorded. */
  const [revealing, setRevealing] = useState<{ credential: Credential; resolve: (secret: string) => void; reject: (reason: unknown) => void } | null>(null);
  const search = f.applied.q;
  const list = useCursorList<Credential>("/credentials", { q: search, node_id: nodeId, allocated: allocated === "" ? undefined : allocated === "yes" }, 20, { remember: true });
  const filtered = Boolean(search || nodeId || allocated);
  const refresh = () => queryClient.invalidateQueries();
  const clear = f.clear;

  const columns: Array<Column<Credential>> = [
    {
      key: "label",
      header: t("credentials.label"),
      kind: "primary",
      cell: (c) => (
        <span className="flex flex-col gap-1">
          <span>{c.label || "—"}</span>
          {c.username ? <span className="font-mono text-xs font-normal text-(--color-fg-muted)">{c.username}</span> : null}
          {/* Where the source and state columns are left out (narrow screens), they are shown here instead. */}
          <span className="lg:hidden" data-narrow="source">
            <Badge>{t(`credentials.source.${c.source}` as MessageKey)}</Badge>
          </span>
          <span className="font-normal md:hidden" data-narrow="upstream">
            <Upstream credential={c} />
          </span>
        </span>
      ),
    },
    { key: "node", header: t("allocations.node"), cell: (c) => c.node_name, from: "md" },
    {
      key: "secret",
      header: t("credentials.secret"),
      from: "md",
      // Asking to see a secret first says that it is recorded; the server then asks for a fresh confirmation of identity.
      cell: (c) => <SecretField canReveal={canReveal} onReveal={() => new Promise<string>((resolve, reject) => setRevealing({ credential: c, resolve, reject }))} />,
    },
    { key: "source", header: t("credentials.source"), kind: "status", cell: (c) => <Badge>{t(`credentials.source.${c.source}` as MessageKey)}</Badge>, from: "lg" },
    {
      key: "upstream",
      header: t("credentials.upstream"),
      cell: (c) => <Upstream credential={c} />,
      from: "md",
    },
    {
      key: "user",
      header: t("ips.allocatedTo"),
      from: "md",
      cell: (c) =>
        c.allocated_to ? (
          <Link to={`/users/${c.allocated_to.user_id}`} className="wrap-anywhere text-(--color-primary)">
            {c.allocated_to.username}
          </Link>
        ) : null,
    },
    {
      key: "actions",
      header: t("common.actions"),
      kind: "actions",
      cell: (c) =>
        c.source === "manual" ? (
          <RowActions
            subject={c.label}
            actions={[
              { label: t("common.edit"), name: t("credentials.edit.of", { label: c.label }), disabledReason: guard, onSelect: () => setEditing(c) },
              { label: t("common.delete"), name: t("credentials.delete.of", { label: c.label }), danger: true, disabledReason: guard, onSelect: () => setRemoving(c) },
            ]}
          />
        ) : (
          <SyncedNote />
        ),
    },
  ];

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title={t("nav.credentials")}
        description={t("credentials.syncedReadOnly")}
        actions={
          <Button variant="primary" onClick={() => setAdding(true)} disabledReason={guard}>
            {t("credentials.add")}
          </Button>
        }
      />
      <FilterBar
        search={{ label: t("common.search"), value: f.values.q, onChange: (v) => f.set("q", v), bind: f.bind("q"), placeholder: t("credentials.search.placeholder") }}
        filters={[
          ...(nodes.length > 0 ? [{ key: "node", label: t("allocations.node"), value: nodeId, onChange: (v: string) => f.set("node", v), options: [{ value: "", label: t("common.all") }, ...nodes.map((n) => ({ value: n.id, label: n.name }))] }] : []),
          {
            key: "allocated",
            label: t("credentials.allocated"),
            value: allocated,
            onChange: (v) => f.set("allocated", v),
            options: [
              { value: "", label: t("common.all") },
              { value: "yes", label: t("common.yes") },
              { value: "no", label: t("common.no") },
            ],
          },
        ]}
        onClear={clear}
      />

      <ListState
        list={list}
        empty={
          <EmptyState
            title={filtered ? t("common.noMatches") : t("credentials.empty.title")}
            body={filtered ? undefined : t("credentials.empty.body")}
            action={
              filtered ? (
                <Button variant="primary" onClick={clear}>
                  {t("filter.clear")}
                </Button>
              ) : (
                <Button variant="primary" onClick={() => setAdding(true)} disabledReason={guard}>
                  {t("credentials.add")}
                </Button>
              )
            }
          />
        }
      >
        {() => (
          <>
            <Table caption={t("nav.credentials")} columns={columns} rows={list.items} rowKey={(c) => c.id} />
          </>
        )}
      </ListState>

      <CredentialFormDialog
        open={adding}
        nodes={nodes}
        nodesFailed={nodesQuery.isError}
        onClose={() => setAdding(false)}
        onSubmit={async (body) => {
          await api.post<Credential>("/credentials", body);
          setAdding(false);
          await refresh();
        }}
      />
      <CredentialFormDialog
        open={editing !== null}
        credential={editing ?? undefined}
        nodes={nodes}
        nodesFailed={nodesQuery.isError}
        onClose={() => setEditing(null)}
        onSubmit={async (body, version) => {
          if (!editing) return;
          const { label, username, secret, note } = body;
          try {
            // The secret is replaced only when a new one was typed.
            await api.patch(`/credentials/${editing.id}`, { version, label, username, note, ...(secret === "" ? {} : { secret }) });
          } finally {
            await refresh();
          }
          setEditing(null);
        }}
      />
      <ConfirmDialog
        open={revealing !== null}
        title={t("credentials.reveal.title", { label: revealing?.credential.label ?? "" })}
        body={t("credentials.reveal.body", { seconds: SECRET_VISIBLE_MS / 1000 })}
        confirmLabel={t("secret.reveal")}
        onCancel={() => {
          revealing?.reject(new Cancelled());
          setRevealing(null);
        }}
        onConfirm={() => {
          if (!revealing) return;
          const { credential, resolve, reject } = revealing;
          setRevealing(null);
          withReauth(() => api.post<{ secret: string }>(`/credentials/${credential.id}/reveal-secret`)).then((res) => resolve(res.secret), reject);
        }}
      />
      {reauthDialog}
      <ConfirmDialog
        open={removing !== null}
        title={t("credentials.delete.title", { label: removing?.label ?? "" })}
        body={t("credentials.delete.body")}
        confirmLabel={t("common.delete")}
        danger
        busy={busy}
        onCancel={() => setRemoving(null)}
        onConfirm={() => {
          if (!removing) return;
          void run(() => api.delete(`/credentials/${removing.id}`)).then(() => setRemoving(null));
        }}
      />
    </div>
  );
}
