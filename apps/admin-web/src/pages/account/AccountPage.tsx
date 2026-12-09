import { useQuery } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { api, type Schemas } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { RowActions } from "../../components/app/RowActions";
import { Badge, Button, ConfirmDialog, EmptyState, LogTime, Section, Table, TextField, useToastStore, type Column } from "../../components/ui";
import { useLang, useT } from "../../i18n";
import { formatDateTime } from "../../lib/format";
import { useAction } from "../../lib/useAction";

type Session = Schemas["AdminSession"];
const MIN_PASSWORD = 10;

function ChangePassword() {
  const t = useT();
  const showToast = useToastStore((s) => s.show);
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [repeat, setRepeat] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const tooShort = next !== "" && next.length < MIN_PASSWORD;
  const mismatch = repeat !== "" && repeat !== next;
  const invalid = current === "" || next.length < MIN_PASSWORD || repeat !== next;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || invalid) return;
    setBusy(true);
    setError("");
    try {
      await api.post<void>("/auth/password", { current_password: current, new_password: next });
      // The passwords do not stay in the page once they were used.
      setCurrent("");
      setNext("");
      setRepeat("");
      showToast(t("account.password.changed"));
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Section title={t("account.password.title")} className="max-w-2xl">
      <form className="flex flex-col gap-4" onSubmit={(e) => void submit(e)} noValidate>
        <p className="m-0 text-sm text-(--color-fg-muted)">{t("account.password.body")}</p>
        <TextField label={t("account.password.current")} type="password" value={current} onChange={(e) => setCurrent(e.target.value)} autoComplete="current-password" maxLength={256} />
        <TextField label={t("login.newPassword")} type="password" value={next} onChange={(e) => setNext(e.target.value)} hint={t("login.newPassword.hint")} error={tooShort ? t("login.passwordTooShort") : undefined} autoComplete="new-password" maxLength={256} />
        <TextField label={t("login.confirmPassword")} type="password" value={repeat} onChange={(e) => setRepeat(e.target.value)} error={mismatch ? t("login.passwordMismatch") : undefined} autoComplete="new-password" maxLength={256} />
        {error ? (
          <p role="alert" className="m-0 text-sm text-(--color-danger)">
            {error}
          </p>
        ) : null}
        <div>
          <Button type="submit" variant="primary" disabled={busy || invalid}>
            {t("account.password.submit")}
          </Button>
        </div>
      </form>
    </Section>
  );
}

function Sessions() {
  const t = useT();
  const lang = useLang();
  const { run, busy } = useAction();
  const [ending, setEnding] = useState<Session | null>(null);
  const query = useQuery({ queryKey: ["/auth/sessions"], queryFn: ({ signal }) => api.get<{ items: Session[] }>("/auth/sessions", { signal }) });

  const columns: Array<Column<Session>> = [
    {
      key: "where",
      header: t("account.sessions.where"),
      cell: (s) => (
        <span className="flex flex-col gap-1">
          <span className="flex flex-wrap items-center gap-2">
            <span className="font-mono wrap-anywhere">{s.source_ip || "—"}</span>
            {s.current ? <Badge tone="primary">{t("account.sessions.current")}</Badge> : null}
          </span>
          <span className="text-xs wrap-anywhere text-(--color-fg-muted)">{s.user_agent || "—"}</span>
          {/* On a phone the last-seen column is hidden: it goes here. */}
          <span className="text-xs text-(--color-fg-muted) md:hidden">
            {t("devices.lastSeen")}: <LogTime iso={s.last_seen_at} />
          </span>
        </span>
      ),
    },
    { key: "started", header: t("account.sessions.started"), kind: "datetime", cell: (s) => <LogTime iso={s.created_at} />, from: "md" },
    { key: "seen", header: t("devices.lastSeen"), kind: "datetime", cell: (s) => <LogTime iso={s.last_seen_at} />, from: "md" },
    {
      key: "actions",
      header: t("common.actions"),
      kind: "actions",
      // The session in use is ended by signing out, not from this list.
      // Two sessions may come from one address: when each began tells them apart.
      cell: (s) => (s.current ? null : <RowActions subject={`${s.source_ip} · ${formatDateTime(lang, s.created_at)}`} actions={[{ label: t("account.sessions.end"), name: t("account.sessions.end.of", { ip: s.source_ip }), danger: true, onSelect: () => setEnding(s) }]} />),
    },
  ];
  return (
    <>
      <QueryState query={query} isEmpty={(d) => d.items.length === 0} empty={<EmptyState />}>
        {(data) => <Table title={t("account.sessions.title")} caption={t("account.sessions.title")} columns={columns} rows={data.items} rowKey={(s) => s.id} />}
      </QueryState>
      <ConfirmDialog
        open={ending !== null}
        title={t("account.sessions.end.title", { ip: ending?.source_ip ?? "" })}
        body={t("account.sessions.end.body")}
        confirmLabel={t("account.sessions.end")}
        danger
        busy={busy}
        onCancel={() => setEnding(null)}
        onConfirm={() => {
          if (!ending) return;
          void run(() => api.delete(`/auth/sessions/${ending.id}`), t("account.sessions.ended")).then(() => setEnding(null));
        }}
      />
    </>
  );
}

/** The signed-in admin's own password and sessions. */
export function AccountPage() {
  const t = useT();
  return (
    <div className="flex flex-col gap-4">
      <PageHeader title={t("nav.account")} />
      <ChangePassword />
      <Sessions />
    </div>
  );
}
