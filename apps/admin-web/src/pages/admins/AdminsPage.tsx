import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, type Schemas } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { useAuthStore } from "../../auth/store";
import { OneTimeSecretDialog } from "../../components/app/dialogs";
import { FormDialog } from "../../components/app/FormDialog";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { RowActions } from "../../components/app/RowActions";
import { PermissionMatrix } from "./PermissionMatrix";
import { useReauth } from "../../components/app/Reauth";
import { Badge, Button, ConfirmDialog, EmptyState, Section, Switch, Table, TextField, useToastStore, type Column } from "../../components/ui";
import { useLang, useT, type MessageKey } from "../../i18n";
import { Cancelled } from "../../lib/cancelled";
import { formatDateTime } from "../../lib/format";
import { adminTone } from "../../lib/statusTones";

type Admin = Schemas["Admin"];
type RoleName = Schemas["RoleName"];
type Role = Schemas["Role"];

const ROLES: RoleName[] = ["super_admin", "user_admin", "network_admin", "ops_admin", "auditor"];
const USERNAME = /^[a-z0-9][a-z0-9._-]{2,31}$/;

/**
 * The roles to give an admin. `keep` is a role that cannot be taken away
 * here: an admin's own super admin role (docs/plan/M3i-plan.md 3.4).
 */
function RoleSwitches({ value, onChange, keep }: { value: RoleName[]; onChange: (roles: RoleName[]) => void; keep?: RoleName }) {
  const t = useT();
  return (
    <fieldset className="m-0 flex min-w-0 flex-col border-0 p-0">
      <legend className="p-0 pb-2 text-sm font-medium">{t("admins.roles")}</legend>
      {ROLES.map((role) => (
        <Switch key={role} label={t(`role.${role}`)} checked={value.includes(role)} disabled={role === keep} onChange={(on) => onChange(on ? ROLES.filter((r) => r === role || value.includes(r)) : value.filter((r) => r !== role))} />
      ))}
      {keep ? <p className="m-0 text-xs text-(--color-fg-muted)">{t("admins.self.roles")}</p> : null}
    </fieldset>
  );
}

/**
 * The admins of the console and what each built-in role may do. Every
 * change here needs a fresh confirmation of identity: when the server asks
 * for it, the dialog appears and the change is then made by itself.
 */
export function AdminsPage() {
  const t = useT();
  const lang = useLang();
  const queryClient = useQueryClient();
  const showToast = useToastStore((s) => s.show);
  const me = useAuthStore((s) => s.session?.admin.id);
  const { withReauth, dialog: reauthDialog } = useReauth();
  const admins = useQuery({ queryKey: ["/admins"], queryFn: ({ signal }) => api.get<{ items: Admin[] }>("/admins", { signal }) });
  const roles = useQuery({ queryKey: ["/roles"], queryFn: ({ signal }) => api.get<{ items: Role[] }>("/roles", { signal }) });

  const [creating, setCreating] = useState(false);
  const [username, setUsername] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [newRoles, setNewRoles] = useState<RoleName[]>([]);
  const [editing, setEditing] = useState<Admin | null>(null);
  const [editRoles, setEditRoles] = useState<RoleName[]>([]);
  const [pending, setPending] = useState<{ op: "disable" | "enable" | "reset"; admin: Admin } | null>(null);
  const [busy, setBusy] = useState(false);
  const [secret, setSecret] = useState<{ username: string; password: string } | null>(null);
  const refresh = () => queryClient.invalidateQueries();

  const openCreate = () => {
    setUsername("");
    setDisplayName("");
    setNewRoles([]);
    setCreating(true);
  };
  const confirm = async () => {
    if (!pending) return;
    const { op, admin } = pending;
    setBusy(true);
    try {
      if (op === "reset") {
        const res = await withReauth(() => api.post<{ initial_password: string }>(`/admins/${admin.id}/reset-credentials`));
        setPending(null);
        setSecret({ username: admin.username, password: res.initial_password });
      } else {
        await withReauth(() => api.post<Admin>(`/admins/${admin.id}/${op}`));
        setPending(null);
        showToast(t(op === "disable" ? "admins.disabled" : "admins.enabled", { username: admin.username }));
      }
    } catch (e) {
      // Backing out of the confirmation of identity leaves the question open.
      if (!(e instanceof Cancelled)) showToast(errorMessage(t, e), "error");
    } finally {
      setBusy(false);
      await refresh();
    }
  };

  const columns: Array<Column<Admin>> = [
    {
      key: "username",
      header: t("login.username"),
      kind: "primary",
      cell: (a) => (
        <span className="flex flex-col gap-1">
          <span className="flex flex-wrap items-center gap-2">
            <span>{a.username}</span>
            {a.id === me ? <Badge tone="primary">{t("admins.you")}</Badge> : null}
          </span>
          {a.display_name ? <span className="text-xs font-normal text-(--color-fg-muted)">{a.display_name}</span> : null}
        </span>
      ),
    },
    {
      key: "roles",
      header: t("admins.roles"),
      from: "md",
      cell: (a) => (
        <span className="flex flex-wrap gap-2">
          {a.roles.map((r) => (
            <Badge key={r}>{t(`role.${r}`)}</Badge>
          ))}
        </span>
      ),
    },
    { key: "status", header: t("common.status"), kind: "status", cell: (a) => <Badge tone={adminTone(a.status)}>{t(a.status === "active" ? "users.status.active" : "users.status.disabled")}</Badge> },
    { key: "totp", header: t("admins.totp"), cell: (a) => t(a.totp_enabled ? "admins.totp.on" : "admins.totp.off"), from: "md", nowrap: true },
    { key: "login", header: t("users.lastLogin"), kind: "datetime", cell: (a) => formatDateTime(lang, a.last_login_at), from: "lg" },
    {
      key: "actions",
      header: t("common.actions"),
      kind: "actions",
      cell: (a) => (
        <RowActions
          subject={a.username}
          actions={[
            {
              label: t("admins.roles.change"),
              name: t("admins.roles.of", { username: a.username }),
              onSelect: () => {
                setEditRoles(a.roles);
                setEditing(a);
              },
            },
            // An admin cannot disable or reset itself; the server refuses it too (SELF_PROTECTED).
            a.status === "active"
              ? { label: t("devices.disable"), name: t("admins.disable.of", { username: a.username }), danger: true, disabledReason: a.id === me ? t("admins.self") : undefined, onSelect: () => setPending({ op: "disable", admin: a }) }
              : { label: t("devices.enable"), name: t("admins.enable.of", { username: a.username }), onSelect: () => setPending({ op: "enable", admin: a }) },
            { label: t("admins.reset"), name: t("admins.reset.of", { username: a.username }), danger: true, disabledReason: a.id === me ? t("admins.self") : undefined, onSelect: () => setPending({ op: "reset", admin: a }) },
          ]}
        />
      ),
    },
  ];

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title={t("nav.admins")}
        actions={
          <Button variant="primary" onClick={openCreate}>
            {t("admins.create")}
          </Button>
        }
        description={t("admins.reauthNotice")}
      />
      <QueryState query={admins} isEmpty={(d) => d.items.length === 0} empty={<EmptyState />}>
        {(data) => <Table caption={t("nav.admins")} columns={columns} rows={data.items} rowKey={(a) => a.id} />}
      </QueryState>

      <Section title={t("admins.rolesReference")}>
        <QueryState query={roles} isEmpty={(d) => d.items.length === 0} empty={<EmptyState />}>
          {(data) => <PermissionMatrix roles={data.items} order={ROLES} />}
        </QueryState>
      </Section>

      <FormDialog
        open={creating}
        title={t("admins.create")}
        invalid={!USERNAME.test(username) || newRoles.length === 0}
        invalidReason={USERNAME.test(username) && newRoles.length === 0 ? t("admins.roles.required") : undefined}
        onClose={() => setCreating(false)}
        onSubmit={async () => {
          const body = { username, display_name: displayName.trim(), roles: newRoles };
          const res = await withReauth(() => api.post<{ admin: Admin; initial_password: string }>("/admins", body));
          setCreating(false);
          setSecret({ username: res.admin.username, password: res.initial_password });
          await refresh();
        }}
      >
        <TextField label={t("login.username")} value={username} onChange={(e) => setUsername(e.target.value)} hint={t("users.username.hint")} error={username !== "" && !USERNAME.test(username) ? t("users.username.invalid") : undefined} autoComplete="off" required />
        <TextField label={t("users.displayName")} value={displayName} onChange={(e) => setDisplayName(e.target.value)} maxLength={100} />
        <RoleSwitches value={newRoles} onChange={setNewRoles} />
      </FormDialog>

      <FormDialog
        open={editing !== null}
        title={t("admins.roles.title", { username: editing?.username ?? "" })}
        invalid={editRoles.length === 0}
        invalidReason={t("admins.roles.required")}
        onClose={() => setEditing(null)}
        onSubmit={async () => {
          if (!editing) return;
          try {
            await withReauth(() => api.put<Admin>(`/admins/${editing.id}/roles`, { roles: editRoles }));
          } finally {
            await refresh();
          }
          setEditing(null);
        }}
      >
        <RoleSwitches value={editRoles} onChange={setEditRoles} keep={editing && editing.id === me && editing.roles.includes("super_admin") ? "super_admin" : undefined} />
      </FormDialog>

      <ConfirmDialog
        open={pending !== null}
        title={pending ? t(`admins.${pending.op}.title` as MessageKey, { username: pending.admin.username }) : ""}
        body={pending ? t(`admins.${pending.op}.body` as MessageKey) : ""}
        confirmLabel={pending ? t(pending.op === "reset" ? "admins.reset" : pending.op === "disable" ? "devices.disable" : "devices.enable") : ""}
        danger={pending?.op !== "enable"}
        busy={busy}
        onCancel={() => setPending(null)}
        onConfirm={() => void confirm()}
      />
      {reauthDialog}
      <OneTimeSecretDialog secret={secret?.password ?? null} title={t("users.initialPassword.title")} body={t("admins.initialPassword.body", { username: secret?.username ?? "" })} onClose={() => setSecret(null)} />
    </div>
  );
}
