import { useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { api, ApiError, type Schemas } from "../../api/client";
import { useCan } from "../../auth/store";
import { OneTimeSecretDialog } from "../../components/app/dialogs";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { FilterBar } from "../../components/app/FilterBar";
import { Button, EmptyState, Pagination, Table, useToastStore, type Column } from "../../components/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useLang, useT } from "../../i18n";
import { formatBytes, formatDate, formatDateTime } from "../../lib/format";
import { useWriteGuard } from "../../lib/useAction";
import { useCursorList } from "../../lib/useCursorList";
import { useDebounced } from "../../lib/useDebounced";
import { useIdempotent } from "../../lib/useIdempotencyKey";
import { UserStatusBadge } from "./shared";
import { UserFormDialog } from "./UserForm";

type User = Schemas["User"];

/** Everyone who can sign in to the desktop client. */
export function UsersPage() {
  const t = useT();
  const lang = useLang();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const showToast = useToastStore((s) => s.show);
  const canWrite = useCan("user:write");
  const guard = useWriteGuard(canWrite);
  const [q, setQ] = useState("");
  const [status, setStatus] = useState("");
  const [creating, setCreating] = useState(false);
  const [created, setCreated] = useState<{ username: string; password: string } | null>(null);
  const idempotent = useIdempotent(creating);
  const search = useDebounced(q.trim());

  const list = useCursorList<User>("/users", { q: search, status });

  const columns: Array<Column<User>> = [
    {
      key: "username",
      header: t("users.username"),
      kind: "primary",
      cell: (u) => (
        <Link to={`/users/${u.id}`} className="text-(--color-primary)">
          {u.username}
        </Link>
      ),
    },
    { key: "name", header: t("users.displayName"), cell: (u) => u.display_name, from: "md" },
    { key: "status", header: t("common.status"), kind: "status", cell: (u) => <UserStatusBadge user={u} /> },
    { key: "expires", header: t("users.expires"), kind: "datetime", cell: (u) => formatDate(lang, u.expires_at), from: "md" },
    { key: "devices", header: t("users.devices"), kind: "count", cell: (u) => `${u.device_count} / ${u.device_limit}`, from: "lg" },
    { key: "ips", header: t("users.ips"), kind: "count", cell: (u) => u.allocation_count, from: "md" },
    { key: "quota", header: t("users.quota.short"), kind: "count", cell: (u) => formatBytes(u.traffic_quota_bytes), from: "lg" },
    { key: "login", header: t("users.lastLogin"), kind: "datetime", cell: (u) => formatDateTime(lang, u.last_login_at), from: "lg" },
  ];

  const clear = () => {
    setQ("");
    setStatus("");
  };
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
      <FilterBar
        search={{ label: t("common.search"), value: q, onChange: setQ, placeholder: t("users.search.placeholder") }}
        filters={[
          {
            key: "status",
            label: t("common.status"),
            value: status,
            onChange: setStatus,
            options: [
              { value: "", label: t("common.all") },
              { value: "active", label: t("users.status.active") },
              { value: "disabled", label: t("users.status.disabled") },
            ],
          },
        ]}
        onClear={clear}
      />

      <QueryState
        query={list.query}
        isEmpty={(d) => d.items.length === 0}
        empty={
          <EmptyState
            title={search || status ? t("common.noMatches") : t("users.empty.title")}
            body={search || status ? undefined : t("users.empty.body")}
            action={
              search || status ? (
                <Button variant="primary" onClick={clear}>
                  {t("filter.clear")}
                </Button>
              ) : (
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
          const body = { username, ...fields };
          let res: Schemas["UserWithInitialPassword"];
          try {
            res = await idempotent(body, (key) => api.post<Schemas["UserWithInitialPassword"]>("/users", body, { headers: { "Idempotency-Key": key } }));
          } catch (e) {
            // The server says this very request already created the user (the
            // first answer was lost on the way). It cannot show the password
            // again, so the admin is taken to the user to reset it.
            const existing = e instanceof ApiError && e.code === "ALREADY_EXISTS" ? e.details.user_id : undefined;
            if (typeof existing !== "string") throw e;
            setCreating(false);
            showToast(t("users.create.replayed"));
            await queryClient.invalidateQueries();
            navigate(`/users/${existing}`);
            return;
          }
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
