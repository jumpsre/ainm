import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { Link, useParams } from "react-router-dom";
import { api, type Schemas } from "../../api/client";
import { useCan } from "../../auth/store";
import { OneTimeSecretDialog, ReasonDialog } from "../../components/app/dialogs";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { Button, Card, ConfirmDialog, EmptyState, Menu, Table, cn, type Column } from "../../components/ui";
import { Icon } from "../../layout/icons";
import { useLang, useT } from "../../i18n";
import { formatBytes, formatDate, formatDateTime, systemName } from "../../lib/format";
import { useAction, useWriteGuard } from "../../lib/useAction";
import { AllocationStatusBadge, DeviceStatusBadge, UserStatusBadge } from "./shared";
import { UserFormDialog } from "./UserForm";
import { useCrumb } from "../../layout/crumb";

type User = Schemas["User"];
type Device = Schemas["Device"];
type Allocation = Schemas["Allocation"];
type Tab = "overview" | "allocations" | "devices";

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1">
      <dt className="text-xs text-(--color-fg-muted)">{label}</dt>
      <dd className="m-0 text-sm break-all">{children}</dd>
    </div>
  );
}

function Allocations({ userId }: { userId: string }) {
  const t = useT();
  const lang = useLang();
  const query = useQuery({ queryKey: ["/users", userId, "allocations"], queryFn: ({ signal }) => api.get<Schemas["AllocationList"]>(`/users/${userId}/allocations`, { signal }) });
  const columns: Array<Column<Allocation>> = [
    { key: "ip", header: t("allocations.ip"), kind: "id", cell: (a) => a.ip_address },
    { key: "node", header: t("allocations.node"), cell: (a) => a.node_name, from: "md" },
    { key: "status", header: t("common.status"), kind: "status", cell: (a) => <AllocationStatusBadge status={a.status} /> },
    { key: "default", header: t("allocations.default"), cell: (a) => (a.is_default ? t("common.yes") : t("common.no")), from: "md" },
    { key: "expires", header: t("users.expires"), kind: "datetime", cell: (a) => formatDate(lang, a.expires_at), from: "md" },
  ];
  return (
    <QueryState query={query} isEmpty={(d) => d.items.length === 0} empty={<EmptyState title={t("users.allocations.empty")} />}>
      {(d) => <Table caption={t("users.tab.allocations")} columns={columns} rows={d.items} rowKey={(a) => a.id} />}
    </QueryState>
  );
}

function Devices({ userId }: { userId: string }) {
  const t = useT();
  const lang = useLang();
  const query = useQuery({ queryKey: ["/users", userId, "devices"], queryFn: ({ signal }) => api.get<Schemas["DeviceList"]>(`/users/${userId}/devices`, { signal }) });
  const columns: Array<Column<Device>> = [
    { key: "name", header: t("devices.name"), kind: "primary", cell: (d) => d.name },
    { key: "os", header: t("devices.os"), cell: (d) => `${systemName(d.os)} ${d.arch}`.trim(), from: "md" },
    { key: "version", header: t("devices.clientVersion"), cell: (d) => d.client_version, from: "md" },
    { key: "status", header: t("common.status"), kind: "status", cell: (d) => <DeviceStatusBadge status={d.status} online={d.online} /> },
    { key: "seen", header: t("devices.lastSeen"), kind: "datetime", cell: (d) => formatDateTime(lang, d.last_seen_at), from: "md" },
  ];
  return (
    <QueryState query={query} isEmpty={(d) => d.items.length === 0} empty={<EmptyState title={t("users.devices.empty")} />}>
      {(d) => <Table caption={t("users.tab.devices")} columns={columns} rows={d.items} rowKey={(x) => x.id} />}
    </QueryState>
  );
}

function Detail({ user, onPassword }: { user: User; onPassword: (password: string) => void }) {
  const t = useT();
  const lang = useLang();
  const queryClient = useQueryClient();
  const guard = useWriteGuard(useCan("user:write"));
  const { run, busy } = useAction();
  const [tab, setTab] = useState<Tab>("overview");
  const [dialog, setDialog] = useState<"edit" | "disable" | "reset" | "logout" | null>(null);
  const path = `/users/${user.id}`;

  const tabs: Array<{ id: Tab; label: string }> = [
    { id: "overview", label: t("users.tab.overview") },
    { id: "allocations", label: t("users.tab.allocations") },
    { id: "devices", label: t("users.tab.devices") },
  ];

  return (
    <>
      <PageHeader
        title={user.username}
        back={{ to: "/users", label: t("users.back") }}
        actions={
          // Editing, and enabling a disabled user, are shown; the hard-to-undo actions are in "More" (docs/design/10-ui-ux.md 4.3).
          <>
            <Button onClick={() => setDialog("edit")} disabledReason={guard}>
              {t("common.edit")}
            </Button>
            {user.status === "disabled" ? (
              <Button variant="primary" disabled={busy} disabledReason={guard} onClick={() => void run(() => api.post(`${path}/enable`), t("users.enabled"))}>
                {t("users.enable")}
              </Button>
            ) : null}
            <Menu
              label={t("common.more.of", { subject: user.username })}
              trigger={
                <>
                  <Icon name="more" size={16} />
                  {t("common.more")}
                </>
              }
              items={[
                { kind: "action", label: t("users.resetPassword"), name: t("users.resetPassword"), danger: true, disabledReason: guard, onSelect: () => setDialog("reset") },
                { kind: "action", label: t("users.forceLogout"), name: t("users.forceLogout"), danger: true, disabledReason: guard, onSelect: () => setDialog("logout") },
                ...(user.status === "disabled"
                  ? []
                  : [{ kind: "action" as const, label: t("users.disable"), name: t("users.disable"), danger: true, disabledReason: guard, onSelect: () => setDialog("disable") }]),
              ]}
            />
          </>
        }
      >
        <UserStatusBadge user={user} />
      </PageHeader>

      <div
        role="tablist"
        aria-label={user.username}
        className="flex flex-wrap gap-2 border-b border-(--color-border)"
        onKeyDown={(e) => {
          const step = e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
          if (step === 0) return;
          e.preventDefault();
          const next = tabs[(tabs.findIndex((x) => x.id === tab) + step + tabs.length) % tabs.length]!;
          setTab(next.id);
          document.getElementById(`tab-${next.id}`)?.focus();
        }}
      >
        {tabs.map((x) => (
          <button
            key={x.id}
            id={`tab-${x.id}`}
            role="tab"
            type="button"
            aria-selected={tab === x.id}
            aria-controls="user-tabpanel"
            tabIndex={tab === x.id ? 0 : -1}
            onClick={() => setTab(x.id)}
            className={cn(
              "min-h-11 cursor-pointer border-0 border-b-2 bg-transparent px-3 text-sm",
              tab === x.id ? "border-(--color-primary) font-semibold text-(--color-primary)" : "border-transparent text-(--color-fg)",
            )}
          >
            {x.label}
          </button>
        ))}
      </div>

      <div id="user-tabpanel" role="tabpanel" aria-labelledby={`tab-${tab}`} className="flex flex-col gap-4">
      {tab === "overview" ? (
        <Card>
          <dl className="m-0 grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
            <Field label={t("users.displayName")}>{user.display_name || "—"}</Field>
            <Field label={t("users.email")}>{user.email ?? "—"}</Field>
            <Field label={t("users.expires")}>{formatDate(lang, user.expires_at)}</Field>
            <Field label={t("users.devices")}>{`${user.device_count} / ${user.device_limit}`}</Field>
            <Field label={t("users.ips")}>{user.allocation_count}</Field>
            <Field label={t("users.quota.short")}>{formatBytes(user.traffic_quota_bytes)}</Field>
            <Field label={t("users.created")}>{formatDateTime(lang, user.created_at)}</Field>
            <Field label={t("users.lastLogin")}>{formatDateTime(lang, user.last_login_at)}</Field>
            {user.disabled_reason ? <Field label={t("users.disabledReason")}>{user.disabled_reason}</Field> : null}
            <Field label={t("users.note")}>{user.note || "—"}</Field>
          </dl>
        </Card>
      ) : null}
      {tab === "allocations" ? <Allocations userId={user.id} /> : null}
      {tab === "devices" ? <Devices userId={user.id} /> : null}
      </div>

      <UserFormDialog
        open={dialog === "edit"}
        user={user}
        onClose={() => setDialog(null)}
        onSubmit={async (_username, fields, version) => {
          try {
            await api.patch(path, { version, ...fields });
          } finally {
            // Saved or refused, what is on screen may be old now.
            await queryClient.invalidateQueries();
          }
          setDialog(null);
        }}
      />
      <ReasonDialog
        open={dialog === "disable"}
        title={t("users.disable.title", { username: user.username })}
        body={t("users.disable.body")}
        confirmLabel={t("users.disable")}
        typeToConfirm={user.username}
        typeLabel={t("users.disable.type")}
        onCancel={() => setDialog(null)}
        onSubmit={async (reason) => {
          await api.post(`${path}/disable`, { reason });
          await queryClient.invalidateQueries();
          setDialog(null);
        }}
      />
      <ConfirmDialog
        open={dialog === "reset"}
        title={t("users.resetPassword.title", { username: user.username })}
        body={t("users.resetPassword.body")}
        confirmLabel={t("users.resetPassword")}
        danger
        busy={busy}
        onCancel={() => setDialog(null)}
        onConfirm={() =>
          void run(async () => {
            const res = await api.post<{ initial_password: string }>(`${path}/reset-password`);
            // The confirmation closes first, so focus is not handed to the
            // page behind the dialog that shows the password.
            setDialog(null);
            onPassword(res.initial_password);
          }).then(() => setDialog(null))
        }
      />
      <ConfirmDialog
        open={dialog === "logout"}
        title={t("users.forceLogout.title", { username: user.username })}
        body={t("users.forceLogout.body")}
        confirmLabel={t("users.forceLogout")}
        danger
        busy={busy}
        onCancel={() => setDialog(null)}
        onConfirm={() => void run(() => api.post(`${path}/force-logout`), t("users.forceLogout.done")).then(() => setDialog(null))}
      />
    </>
  );
}

/** One user: what they have, and what an admin can do about them. */
export function UserDetailPage() {
  const t = useT();
  const { id = "" } = useParams();
  const query = useQuery({ queryKey: ["/users", id], queryFn: ({ signal }) => api.get<User>(`/users/${id}`, { signal }) });
  // The breadcrumb ends with the user once they are known.
  useCrumb(query.data?.username);
  // Held here, above the data: a failed refresh of the page must not take
  // the one-time password away before the admin has seen it.
  const [password, setPassword] = useState<string | null>(null);
  return (
    <div className="flex flex-col gap-4">
      {/* Without the user the breadcrumb has nothing to lead back from: the way back is spelled out. */}
      {query.isError ? (
        <Link to="/users" className="text-sm text-(--color-primary)">
          {t("users.back")}
        </Link>
      ) : null}
      <QueryState query={query}>{(user) => <Detail user={user} onPassword={setPassword} />}</QueryState>
      <OneTimeSecretDialog secret={password} title={t("users.initialPassword.title")} body={t("users.initialPassword.body.generic")} onClose={() => setPassword(null)} />
    </div>
  );
}
