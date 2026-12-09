import { useState } from "react";
import { Link } from "react-router-dom";
import { api, type Schemas } from "../../api/client";
import { useCan } from "../../auth/store";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { RowActions } from "../../components/app/RowActions";
import { ConfirmDialog, EmptyState, Pagination, SelectField, Table, TextField, type Column } from "../../components/ui";
import { useLang, useT, type MessageKey } from "../../i18n";
import { formatDateTime } from "../../lib/format";
import { useAction, useWriteGuard } from "../../lib/useAction";
import { useCursorList } from "../../lib/useCursorList";
import { useDebounced } from "../../lib/useDebounced";
import { DeviceStatusBadge } from "../users/shared";

type Device = Schemas["Device"];
type Op = "disable" | "enable" | "unbind";

/** Every device a user signed in from. */
export function DevicesPage() {
  const t = useT();
  const lang = useLang();
  const guard = useWriteGuard(useCan("device:write"));
  const { run, busy } = useAction();
  const [q, setQ] = useState("");
  const [status, setStatus] = useState("");
  const [pending, setPending] = useState<{ op: Op; device: Device } | null>(null);
  const search = useDebounced(q.trim());
  const list = useCursorList<Device>("/devices", { q: search, status });

  const userLink = (d: Device) => (
    <Link to={`/users/${d.user_id}`} className="wrap-anywhere text-(--color-primary)">
      {d.username}
    </Link>
  );

  const columns: Array<Column<Device>> = [
    {
      key: "name",
      header: t("devices.name"),
      kind: "primary",
      cell: (d) => (
        <span className="flex flex-col gap-1">
          <span>{d.name || "—"}</span>
          {/* On a phone the user column is hidden: whose device it is goes under its name. */}
          <span className="text-xs font-normal md:hidden">{userLink(d)}</span>
        </span>
      ),
    },
    { key: "user", header: t("devices.user"), cell: userLink, from: "md" },
    { key: "os", header: t("devices.os"), cell: (d) => `${d.os} ${d.arch}`.trim(), from: "md" },
    { key: "version", header: t("devices.clientVersion"), cell: (d) => d.client_version, from: "lg", nowrap: true },
    { key: "status", header: t("common.status"), kind: "status", cell: (d) => <DeviceStatusBadge status={d.status} online={d.online} /> },
    { key: "seen", header: t("devices.lastSeen"), kind: "datetime", cell: (d) => formatDateTime(lang, d.last_seen_at), from: "lg" },
    {
      key: "actions",
      header: t("common.actions"),
      kind: "actions",
      cell: (d) =>
        d.status === "unbound" ? null : (
          <RowActions
            // Devices of different users may share a name.
            subject={`${d.name || "—"} · ${d.username}`}
            actions={[
              d.status === "disabled"
                ? { label: t("devices.enable"), name: t("devices.enable.of", { name: d.name || d.username }), disabledReason: guard, onSelect: () => setPending({ op: "enable", device: d }) }
                : { label: t("devices.disable"), name: t("devices.disable.of", { name: d.name || d.username }), danger: true, disabledReason: guard, onSelect: () => setPending({ op: "disable", device: d }) },
              { label: t("devices.unbind"), name: t("devices.unbind.of", { name: d.name || d.username }), danger: true, disabledReason: guard, onSelect: () => setPending({ op: "unbind", device: d }) },
            ]}
          />
        ),
    },
  ];

  const name = pending ? pending.device.name || pending.device.username : "";
  return (
    <div className="flex flex-col gap-4">
      <PageHeader title={t("nav.devices")} />
      <div className="flex flex-wrap items-end gap-3">
        <TextField label={t("common.search")} type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("devices.search.placeholder")} maxLength={100} />
        <SelectField label={t("common.status")} value={status} onChange={(e) => setStatus(e.target.value)}>
          <option value="">{t("common.all")}</option>
          <option value="active">{t("devices.status.active")}</option>
          <option value="disabled">{t("devices.status.disabled")}</option>
          <option value="unbound">{t("devices.status.unbound")}</option>
        </SelectField>
      </div>
      <QueryState
        query={list.query}
        isEmpty={(d) => d.items.length === 0}
        empty={<EmptyState title={search || status ? t("common.noMatches") : t("devices.empty.title")} body={search || status ? undefined : t("devices.empty.body")} />}
      >
        {() => (
          <>
            <Table caption={t("nav.devices")} columns={columns} rows={list.items} rowKey={(d) => d.id} />
            <Pagination hasPrevious={list.hasPrevious} hasNext={list.hasNext} onPrevious={list.goPrevious} onNext={list.goNext} />
          </>
        )}
      </QueryState>
      <ConfirmDialog
        open={pending !== null}
        title={pending ? t(`devices.${pending.op}.title` as MessageKey, { name }) : ""}
        body={pending ? t(`devices.${pending.op}.body` as MessageKey) : ""}
        confirmLabel={pending ? t(`devices.${pending.op}` as MessageKey) : ""}
        danger={pending?.op !== "enable"}
        busy={busy}
        onCancel={() => setPending(null)}
        onConfirm={() => {
          if (!pending) return;
          void run(() => api.post(`/devices/${pending.device.id}/${pending.op}`)).then(() => setPending(null));
        }}
      />
    </div>
  );
}
