import { useState } from "react";
import { Link } from "react-router-dom";
import { api, type Schemas } from "../../api/client";
import { useCan } from "../../auth/store";
import { OneTimeSecretDialog } from "../../components/app/dialogs";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { Button, EmptyState, Pagination, SelectField, Table, TextField, type Column } from "../../components/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useLang, useT } from "../../i18n";
import { formatBytes, formatDate, formatDateTime } from "../../lib/format";
import { useWriteGuard } from "../../lib/useAction";
import { useCursorList } from "../../lib/useCursorList";
import { useDebounced } from "../../lib/useDebounced";
import { UserStatusBadge } from "./shared";
import { UserFormDialog } from "./UserForm";

type User = Schemas["User"];

/** Everyone who can sign in to the desktop client. */
export function UsersPage() {
  const t = useT();
  const lang = useLang();
  const queryClient = useQueryClient();
  const canWrite = useCan("user:write");
  const guard = useWriteGuard(canWrite);
  const [q, setQ] = useState("");
  const [status, setStatus] = useState("");
  // One key per time the form is opened: a retry after a lost response
  // returns the first result, with its initial password, instead of failing.
  const [createKey, setCreateKey] = useState<string | null>(null);
  const creating = createKey !== null;
  const setCreating = (open: boolean) => setCreateKey(open ? crypto.randomUUID() : null);
  const [created, setCreated] = useState<{ username: string; password: string } | null>(null);

  const list = useCursorList<User>("/users", { q: useDebounced(q.trim()), status });

  const columns: Array<Column<User>> = [
    {
      key: "username",
      header: t("users.username"),
      cell: (u) => (
        <Link to={`/users/${u.id}`} className="font-semibold text-(--color-primary)">
          {u.username}
        </Link>
      ),
    },
    { key: "name", header: t("users.displayName"), cell: (u) => u.display_name || "—", from: "md" },
    { key: "status", header: t("common.status"), cell: (u) => <UserStatusBadge user={u} /> },
    { key: "expires", header: t("users.expires"), cell: (u) => formatDate(lang, u.expires_at), from: "md" },
    { key: "devices", header: t("users.devices"), cell: (u) => `${u.device_count} / ${u.device_limit}`, numeric: true, from: "lg" },
    { key: "ips", header: t("users.ips"), cell: (u) => u.allocation_count, numeric: true },
    { key: "quota", header: t("users.quota.short"), cell: (u) => formatBytes(u.traffic_quota_bytes), numeric: true, from: "lg" },
    { key: "login", header: t("users.lastLogin"), cell: (u) => formatDateTime(lang, u.last_login_at), from: "lg" },
  ];

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title={t("nav.users")}
        actions={
          <Button variant="primary" onClick={() => setCreating(true)} disabledReason={guard}>
            {t("users.create")}
          </Button>
        }
      />
      <div className="flex flex-wrap items-end gap-3">
        <TextField label={t("common.search")} type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("users.search.placeholder")} maxLength={100} />
        <SelectField label={t("common.status")} value={status} onChange={(e) => setStatus(e.target.value)}>
          <option value="">{t("common.all")}</option>
          <option value="active">{t("users.status.active")}</option>
          <option value="disabled">{t("users.status.disabled")}</option>
        </SelectField>
      </div>

      <QueryState
        query={list.query}
        isEmpty={(d) => d.items.length === 0}
        empty={
          <EmptyState
            title={q || status ? t("common.noMatches") : t("users.empty.title")}
            body={q || status ? undefined : t("users.empty.body")}
            action={
              q || status ? undefined : (
                <Button variant="primary" onClick={() => setCreating(true)} disabledReason={guard}>
                  {t("users.create")}
                </Button>
              )
            }
          />
        }
      >
        {() => (
          <>
            <Table caption={t("nav.users")} columns={columns} rows={list.items} rowKey={(u) => u.id} />
            <Pagination hasPrevious={list.hasPrevious} hasNext={list.hasNext} onPrevious={list.goPrevious} onNext={list.goNext} />
          </>
        )}
      </QueryState>

      <UserFormDialog
        open={creating}
        onClose={() => setCreating(false)}
        onSubmit={async (username, fields) => {
          const res = await api.post<Schemas["UserWithInitialPassword"]>(
            "/users",
            { username, ...fields },
            { headers: { "Idempotency-Key": createKey ?? "" } },
          );
          setCreating(false);
          setCreated({ username: res.user.username, password: res.initial_password });
          await queryClient.invalidateQueries();
        }}
      />
      <OneTimeSecretDialog
        secret={created?.password ?? null}
        title={t("users.initialPassword.title")}
        body={t("users.initialPassword.body", { username: created?.username ?? "" })}
        onClose={() => setCreated(null)}
      />
    </div>
  );
}
