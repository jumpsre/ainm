import { useState } from "react";
import { Link } from "react-router-dom";
import { api, type Schemas } from "../../api/client";
import { useCan } from "../../auth/store";
import { PageHeader } from "../../components/app/PageHeader";
import { ListState } from "../../components/app/ListState";
import { CardList, ListCard } from "../../components/app/CardList";
import { FilterBar } from "../../components/app/FilterBar";
import { RowActions, type RowAction } from "../../components/app/RowActions";
import { Button, ConfirmDialog, EmptyState, Table, cn, type Column } from "../../components/ui";
import { useLang, useT, type MessageKey } from "../../i18n";
import { formatDateTime, systemName } from "../../lib/format";
import { useAction, useWriteGuard } from "../../lib/useAction";
import { useCursorList } from "../../lib/useCursorList";
import { useListFilters, type FilterSpec } from "../../lib/useListFilters";
import { useWide } from "../../lib/useMediaQuery";
import { DeviceStatusBadge } from "../users/shared";

type Device = Schemas["Device"];
type Op = "disable" | "enable" | "unbind";

/** The filters, kept in the address (docs/plan/M3n-plan.md 2.1). */
const FILTERS = {
  q: { kind: "text" },
  status: { kind: "choice", options: ["active", "disabled", "unbound"] },
} satisfies Record<string, FilterSpec>;

/** Every device a user signed in from. */
export function DevicesPage() {
  const t = useT();
  const lang = useLang();
  const wide = useWide();
  const guard = useWriteGuard(useCan("device:write"));
  const { run, busy } = useAction();
  const f = useListFilters(FILTERS);
  const status = f.applied.status;
  const [pending, setPending] = useState<{ op: Op; device: Device } | null>(null);
  const search = f.applied.q;
  const list = useCursorList<Device>("/devices", { q: search, status }, 20, { remember: true });

  // In a line of text (a card on a phone) a link is underlined, not told apart by its color alone.
  const userLink = (d: Device, inText = false) => (
    <Link to={`/users/${d.user_id}`} className={cn("wrap-anywhere text-(--color-primary)", inText && "underline")}>
      {d.username}
    </Link>
  );

  // Devices of different users may share a name.
  const subjectOf = (d: Device) => `${d.name || "—"} · ${d.username}`;
  const actionsOf = (d: Device): RowAction[] => [
    d.status === "disabled"
      ? { label: t("devices.enable"), name: t("devices.enable.of", { name: d.name || d.username }), disabledReason: guard, onSelect: () => setPending({ op: "enable", device: d }) }
      : { label: t("devices.disable"), name: t("devices.disable.of", { name: d.name || d.username }), danger: true, disabledReason: guard, onSelect: () => setPending({ op: "disable", device: d }) },
    { label: t("devices.unbind"), name: t("devices.unbind.of", { name: d.name || d.username }), danger: true, disabledReason: guard, onSelect: () => setPending({ op: "unbind", device: d }) },
  ];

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
    { key: "user", header: t("devices.user"), cell: (d) => userLink(d), from: "md" },
    { key: "os", header: t("devices.os"), cell: (d) => `${systemName(d.os)} ${d.arch}`.trim(), from: "md" },
    { key: "version", header: t("devices.clientVersion"), cell: (d) => d.client_version, from: "lg", nowrap: true },
    { key: "status", header: t("common.status"), kind: "status", cell: (d) => <DeviceStatusBadge status={d.status} online={d.online} /> },
    { key: "seen", header: t("devices.lastSeen"), kind: "datetime", cell: (d) => formatDateTime(lang, d.last_seen_at), from: "lg" },
    {
      key: "actions",
      header: t("common.actions"),
      kind: "actions",
      cell: (d) =>
        d.status === "unbound" ? null : <RowActions subject={subjectOf(d)} actions={actionsOf(d)} />,
    },
  ];

  const clear = f.clear;
  const name = pending ? pending.device.name || pending.device.username : "";
  return (
    <div className="flex flex-col gap-4">
      <PageHeader title={t("nav.devices")} />
      <FilterBar
        search={{ label: t("common.search"), value: f.values.q, onChange: (v) => f.set("q", v), bind: f.bind("q"), placeholder: t("devices.search.placeholder") }}
        filters={[
          {
            key: "status",
            label: t("common.status"),
            value: status,
            onChange: (v) => f.set("status", v),
            options: [
              { value: "", label: t("common.all") },
              { value: "active", label: t("devices.status.active") },
              { value: "disabled", label: t("devices.status.disabled") },
              { value: "unbound", label: t("devices.status.unbound") },
            ],
          },
        ]}
        onClear={clear}
      />
      <ListState
        list={list}
        empty={
          <EmptyState
            title={search || status ? t("common.noMatches") : t("devices.empty.title")}
            body={search || status ? undefined : t("devices.empty.body")}
            action={
              search || status ? (
                <Button variant="primary" onClick={clear}>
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
              <Table caption={t("nav.devices")} columns={columns} rows={list.items} rowKey={(d) => d.id} />
            ) : (
              <CardList
                caption={t("nav.devices")}
                rows={list.items}
                rowKey={(d) => d.id}
                render={(d) => (
                  <ListCard
                    title={d.name || "—"}
                    badge={<DeviceStatusBadge status={d.status} online={d.online} />}
                    detail={
                      <>
                        {t("devices.user")} {userLink(d, true)}
                      </>
                    }
                    meta={[`${systemName(d.os)} ${d.arch}`.trim() || "—", t("devices.client.at", { version: d.client_version || "—" }), t("devices.lastSeen.at", { time: formatDateTime(lang, d.last_seen_at) })].join(" · ")}
                    actions={d.status === "unbound" ? undefined : <RowActions layout="card" subject={subjectOf(d)} actions={actionsOf(d)} />}
                  />
                )}
              />
            )}
          </>
        )}
      </ListState>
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
