import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, ApiError, type Schemas } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { useCan } from "../../auth/store";
import { FormDialog } from "../../components/app/FormDialog";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { RowActions } from "../../components/app/RowActions";
import { useReauth } from "../../components/app/Reauth";
import { Badge, Button, Callout, ConfirmDialog, Dialog, EmptyState, Table, TextField, useToastStore, type Column } from "../../components/ui";
import { useLang, useT, type MessageKey, type Translate } from "../../i18n";
import { Cancelled } from "../../lib/cancelled";
import { formatDateTime } from "../../lib/format";
import { panelSyncTones, panelTone } from "../../lib/statusTones";
import { useWriteGuard } from "../../lib/useAction";
import { useFormState } from "../../lib/useFormState";

type Panel = Schemas["Panel"];
type SyncResult = Schemas["SyncResult"];
type SkippedInbound = Schemas["SkippedInbound"];

const SKIP_REASONS: Record<SkippedInbound["reason"], MessageKey> = {
  protocol_not_per_client: "panels.skipped.reason.protocol_not_per_client",
  transport_unsupported: "panels.skipped.reason.transport_unsupported",
  clients_inconsistent: "panels.skipped.reason.clients_inconsistent",
  clients_malformed: "panels.skipped.reason.clients_malformed",
};

const HOST = /^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$/;

/** Whether an address is one the server accepts for a panel: HTTPS, or HTTP to this same machine. */
export function panelUrlProblem(text: string): MessageKey | null {
  let url: URL;
  try {
    url = new URL(text.trim());
  } catch {
    return "panels.url.invalid";
  }
  if (url.protocol === "https:") return null;
  const loopback = ["127.0.0.1", "localhost", "[::1]"].includes(url.hostname);
  return url.protocol === "http:" && loopback ? null : "panels.url.https";
}

/**
 * Whether a new address is on another host than the old one: another scheme,
 * host or port. The server then wants the token anew, as the stored one is
 * only ever sent to the host it was entered for.
 */
export function hostChanged(before: string, after: string): boolean {
  try {
    return new URL(before.trim()).origin !== new URL(after.trim()).origin;
  } catch {
    return false;
  }
}

/** The inbounds a synchronisation left out, and why. */
function SkippedList({ items, open = false }: { items: SkippedInbound[]; open?: boolean }) {
  const t = useT();
  if (items.length === 0) return null;
  return (
    <details className="text-xs" open={open}>
      <summary className="cursor-pointer">{t("panels.skipped", { count: items.length })}</summary>
      <ul className="m-0 mt-1 flex list-none flex-col gap-1 p-0">
        {items.map((i) => (
          <li key={i.inbound_id} className="wrap-anywhere">{t("panels.skipped.item", { remark: i.remark || "—", id: i.inbound_id, protocol: i.protocol, reason: t(SKIP_REASONS[i.reason]) })}</li>
        ))}
      </ul>
    </details>
  );
}

/**
 * What a panel's last synchronisation says: a badge and when. Whether the
 * panel is switched on is its own column; a switched-off panel is not being
 * read, so only how old its data is matters.
 */
function SyncState({ panel }: { panel: Panel }) {
  const t = useT();
  const lang = useLang();
  // How old the data is, which matters most when it is not being refreshed.
  const asOf = panel.last_sync_at ? t("panels.sync.asOf", { time: formatDateTime(lang, panel.last_sync_at) }) : t("panels.sync.neverOk");
  const time = "text-xs text-(--color-fg-muted) md:whitespace-nowrap";
  if (!panel.enabled) return <span className={time}>{asOf}</span>;
  if (panel.last_sync_ok === null) return <Badge tone={panelSyncTones.never}>{t("panels.sync.never")}</Badge>;
  if (!panel.last_sync_ok) {
    return (
      <span className="flex flex-col items-start gap-1">
        <Badge tone={panelSyncTones.failing}>{t("panels.sync.failing")}</Badge>
        <span className="text-xs">{panel.last_sync_error ? t(`error.${panel.last_sync_error}` as MessageKey) : null}</span>
        <span className={time}>{asOf}</span>
      </span>
    );
  }
  return (
    <span className="flex flex-col items-start gap-1">
      <Badge tone={panelSyncTones.ok}>{t("panels.sync.ok")}</Badge>
      <span className={time}>{formatDateTime(lang, panel.last_sync_at)}</span>
    </span>
  );
}

function PanelStatus({ panel }: { panel: Panel }) {
  const t = useT();
  return <Badge tone={panelTone(panel.enabled)}>{t(panel.enabled ? "panels.status.enabled" : "panels.status.disabled")}</Badge>;
}

/** What a full-access token means, said once for all the panels that have one. */
function FullAccessNotice({ panels }: { panels: Panel[] }) {
  const t = useT();
  const count = panels.filter((p) => p.token_full_access).length;
  if (count === 0) return null;
  return (
    <Callout tone="warning" title={t("panels.fullAccess.count", { count })}>
      {t("panels.fullAccess.body")}
    </Callout>
  );
}

function fieldsOf(panel?: Panel) {
  return {
    name: panel?.name ?? "",
    baseUrl: panel?.base_url ?? "",
    // Never filled from the server: it does not return a token.
    token: "",
    serverAddress: panel?.server_address ?? "",
    note: panel?.note ?? "",
  };
}

/** Registers a panel, or edits one when `panel` is given. */
function PanelFormDialog({
  open,
  panel,
  tokenWanted = null,
  onSubmit,
  onClose,
}: {
  open: boolean;
  panel?: Panel;
  /** Why the server wants a new token: the address moved to another host, or the stored token cannot be read. */
  tokenWanted?: MessageKey | null;
  onSubmit: (fields: ReturnType<typeof fieldsOf>, version: number) => Promise<void>;
  onClose: () => void;
}) {
  const t = useT();
  const { form, set, base, fill } = useFormState(open, panel, fieldsOf);
  const text = (key: keyof typeof form) => (e: { target: { value: string } }) => set(key, e.target.value);
  const urlProblem = form.baseUrl.trim() === "" ? null : panelUrlProblem(form.baseUrl);
  const addressBad = form.serverAddress.trim() !== "" && !HOST.test(form.serverAddress.trim()) && !/^[0-9A-Fa-f:.]+$/.test(form.serverAddress.trim());
  const otherHost = base !== undefined && urlProblem === null && hostChanged(base.base_url, form.baseUrl);
  const tokenMissing = form.token === "" && (!panel || otherHost || tokenWanted !== null);
  const invalid = form.name.trim() === "" || form.baseUrl.trim() === "" || urlProblem !== null || form.serverAddress.trim() === "" || addressBad || tokenMissing;
  return (
    <FormDialog
      open={open}
      title={t(panel ? "panels.edit" : "panels.add")}
      invalid={invalid}
      onClose={onClose}
      onLoadLatest={base ? async () => fill(await api.get<Panel>(`/panels/${base.id}`)) : undefined}
      onSubmit={() => onSubmit(form, base?.version ?? 0)}
    >
      <p className="m-0 text-sm">{t("panels.form.body")}</p>
      <TextField label={t("nodes.name")} value={form.name} onChange={text("name")} maxLength={100} required />
      <TextField label={t("panels.url")} value={form.baseUrl} onChange={text("baseUrl")} hint={t("panels.url.hint")} error={urlProblem ? t(urlProblem) : undefined} maxLength={512} autoComplete="off" spellCheck={false} required />
      <TextField
        label={t(panel ? "panels.token.new" : "panels.token")}
        type="password"
        value={form.token}
        onChange={text("token")}
        hint={`${t(panel ? "panels.token.keep" : "panels.token.hint")} ${t("panels.token.versions")}`}
        error={panel && tokenMissing ? t(otherHost ? "panels.token.hostChanged" : (tokenWanted ?? "panels.token.hostChanged")) : undefined}
        autoComplete="new-password"
        maxLength={512}
        required={!panel || otherHost}
      />
      <TextField label={t("panels.serverAddress")} value={form.serverAddress} onChange={text("serverAddress")} hint={t("panels.serverAddress.hint")} error={addressBad ? t("nodes.address.invalid") : undefined} maxLength={253} autoComplete="off" required />
      <TextField label={t("users.note")} value={form.note} onChange={text("note")} maxLength={1000} />
    </FormDialog>
  );
}

/** What a synchronisation found, in words. */
export function syncSummary(t: Translate, result: SyncResult): string {
  if (!result.ok) return t("panels.result.failed", { reason: result.error ? t(`error.${result.error}` as MessageKey) : t("error.INTERNAL") });
  return t("panels.result.ok", {
    inbounds: result.inbounds,
    skipped: result.inbounds_skipped,
    added: result.credentials_added,
    updated: result.credentials_updated,
    missing: result.credentials_missing,
    released: result.allocations_released,
  });
}

/**
 * The 3x-ui panels the platform synchronises with. The platform only reads
 * from a panel; accounts are created, changed and disabled by the people
 * who run it, in 3x-ui itself.
 */
export function PanelsPage() {
  const t = useT();
  const queryClient = useQueryClient();
  const showToast = useToastStore((s) => s.show);
  const guard = useWriteGuard(useCan("panel:write"));
  const { withReauth, dialog: reauthDialog } = useReauth();
  const query = useQuery({ queryKey: ["/panels"], queryFn: ({ signal }) => api.get<{ items: Panel[] }>("/panels", { signal }) });
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<Panel | null>(null);
  const [tokenWanted, setTokenWanted] = useState<MessageKey | null>(null);
  const [pending, setPending] = useState<{ op: "enable" | "disable" | "delete"; panel: Panel } | null>(null);
  const [busy, setBusy] = useState(false);
  const [syncing, setSyncing] = useState<string | null>(null);
  const [result, setResult] = useState<{ panel: Panel; result: SyncResult } | null>(null);
  const refresh = () => queryClient.invalidateQueries();

  const sync = async (panel: Panel) => {
    setSyncing(panel.id);
    try {
      setResult({ panel, result: await api.post<SyncResult>(`/panels/${panel.id}/sync`) });
    } catch (e) {
      showToast(errorMessage(t, e), "error");
    } finally {
      setSyncing(null);
      await refresh();
    }
  };
  const confirm = async () => {
    if (!pending) return;
    const { op, panel } = pending;
    setBusy(true);
    try {
      if (op === "delete") await withReauth(() => api.delete(`/panels/${panel.id}`));
      else await api.patch(`/panels/${panel.id}`, { version: panel.version, enabled: op === "enable" });
      setPending(null);
    } catch (e) {
      if (!(e instanceof Cancelled)) showToast(errorMessage(t, e), "error");
    } finally {
      setBusy(false);
      await refresh();
    }
  };

  const columns: Array<Column<Panel>> = [
    {
      key: "name",
      header: t("nodes.name"),
      kind: "primary",
      cell: (p) => (
        <span className="flex flex-col items-start gap-1">
          <span>{p.name}</span>
          <span className="font-mono text-xs font-normal text-(--color-fg-muted)">{p.server_address}</span>
          {/* What it means is said once, above the table. */}
          {p.token_full_access ? <Badge tone="warning">{t("panels.fullAccess")}</Badge> : null}
          {/* On a phone the status column is hidden: a switched-off panel says so here. */}
          {p.enabled ? null : (
            <span className="md:hidden">
              <PanelStatus panel={p} />
            </span>
          )}
        </span>
      ),
    },
    { key: "status", header: t("common.status"), kind: "status", cell: (p) => <PanelStatus panel={p} />, from: "md" },
    {
      key: "sync",
      header: t("panels.sync"),
      cell: (p) => (
        <span className="flex flex-col items-start gap-1">
          <SyncState panel={p} />
          <SkippedList items={p.last_sync_skipped} />
        </span>
      ),
    },
    { key: "version", header: t("panels.version"), cell: (p) => p.xui_version, from: "lg", nowrap: true },
    { key: "nodes", header: t("nav.nodes"), kind: "count", cell: (p) => p.node_count, from: "md" },
    { key: "credentials", header: t("nav.credentials"), kind: "count", cell: (p) => p.credential_count, from: "md" },
    {
      key: "actions",
      header: t("common.actions"),
      kind: "actions",
      cell: (p) => (
        <RowActions
          subject={p.name}
          actions={[
            // A switched-off panel is not read: there is nothing to synchronise now. Editing comes first instead.
            ...(p.enabled
              ? [
                  {
                    label: t("panels.syncNow"),
                    name: t("panels.syncNow.of", { name: p.name }),
                    disabled: syncing === p.id,
                    // Only a synchronisation started on this page is known here; a scheduled one is not.
                    disabledReason: guard ?? (syncing !== null && syncing !== p.id ? t("panels.syncNow.busy") : undefined),
                    onSelect: () => void sync(p),
                  },
                ]
              : []),
            {
              label: t("common.edit"),
              name: t("nodes.edit.of", { name: p.name }),
              disabledReason: guard,
              onSelect: () => {
                setTokenWanted(null);
                setEditing(p);
              },
            },
            p.enabled
              ? { label: t("devices.disable"), name: t("nodes.disable.of", { name: p.name }), danger: true, disabledReason: guard, onSelect: () => setPending({ op: "disable", panel: p }) }
              : { label: t("devices.enable"), name: t("nodes.enable.of", { name: p.name }), disabledReason: guard, onSelect: () => setPending({ op: "enable", panel: p }) },
            { label: t("common.delete"), name: t("nodes.delete.of", { name: p.name }), danger: true, disabledReason: guard, onSelect: () => setPending({ op: "delete", panel: p }) },
          ]}
        />
      ),
    },
  ];

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title={t("nav.panels")}
        actions={
          <Button variant="primary" onClick={() => setAdding(true)} disabledReason={guard}>
            {t("panels.add")}
          </Button>
        }
        description={t("panels.readOnly")}
      />
      <FullAccessNotice panels={query.data?.items ?? []} />
      <QueryState
        query={query}
        isEmpty={(d) => d.items.length === 0}
        empty={
          <EmptyState
            title={t("panels.empty.title")}
            body={t("panels.empty.body")}
            action={
              <Button variant="primary" onClick={() => setAdding(true)} disabledReason={guard}>
                {t("panels.add")}
              </Button>
            }
          />
        }
      >
        {(data) => <Table caption={t("nav.panels")} columns={columns} rows={data.items} rowKey={(p) => p.id} />}
      </QueryState>

      <PanelFormDialog
        open={adding}
        onClose={() => setAdding(false)}
        onSubmit={async (f) => {
          await withReauth(() => api.post<Panel>("/panels", { name: f.name.trim(), base_url: f.baseUrl.trim(), token: f.token, server_address: f.serverAddress.trim(), note: f.note }));
          setAdding(false);
          showToast(t("panels.added"));
          await refresh();
        }}
      />
      <PanelFormDialog
        open={editing !== null}
        panel={editing ?? undefined}
        tokenWanted={tokenWanted}
        onClose={() => setEditing(null)}
        onSubmit={async (f, version) => {
          if (!editing) return;
          // The address and the token are sent only when they were changed: giving them makes the server check the panel again.
          const body = {
            version,
            name: f.name.trim(),
            server_address: f.serverAddress.trim(),
            note: f.note,
            ...(f.baseUrl.trim() === editing.base_url ? {} : { base_url: f.baseUrl.trim() }),
            ...(f.token === "" ? {} : { token: f.token }),
          };
          try {
            await withReauth(() => api.patch<Panel>(`/panels/${editing.id}`, body));
          } catch (e) {
            if (e instanceof ApiError && e.code === "VALIDATION_FAILED" && e.details.field === "token") setTokenWanted("panels.token.hostChanged");
            if (e instanceof ApiError && e.code === "PANEL_TOKEN_UNREADABLE") setTokenWanted("error.PANEL_TOKEN_UNREADABLE");
            throw e;
          } finally {
            await refresh();
          }
          setEditing(null);
        }}
      />
      <ConfirmDialog
        open={pending !== null}
        title={pending ? t(`panels.${pending.op}.title` as MessageKey, { name: pending.panel.name }) : ""}
        body={pending ? t(`panels.${pending.op}.body` as MessageKey) : ""}
        confirmLabel={pending ? t(pending.op === "delete" ? "common.delete" : pending.op === "enable" ? "devices.enable" : "devices.disable") : ""}
        danger={pending?.op !== "enable"}
        typeToConfirm={pending?.op === "delete" ? pending.panel.name : undefined}
        typeLabel={t("panels.delete.type")}
        busy={busy}
        onCancel={() => setPending(null)}
        onConfirm={() => void confirm()}
      />
      {reauthDialog}
      <Dialog
        open={result !== null}
        title={t("panels.result.title", { name: result?.panel.name ?? "" })}
        onClose={() => setResult(null)}
        footer={
          <Button variant="primary" onClick={() => setResult(null)}>
            {t("common.done")}
          </Button>
        }
      >
        <p role={result && !result.result.ok ? "alert" : "status"} className="m-0 text-sm">
          {result ? syncSummary(t, result.result) : ""}
        </p>
        {result?.result.ok ? <SkippedList items={result.result.skipped} open /> : null}
      </Dialog>
    </div>
  );
}
