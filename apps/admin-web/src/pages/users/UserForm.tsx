import { useState, type FormEvent } from "react";
import { ApiError, type Schemas } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { Button, Dialog, TextField } from "../../components/ui";
import { useT } from "../../i18n";
import { bytesToGib, dateInputToIso, gibToBytes, isoToDateInput } from "../../lib/format";

type User = Schemas["User"];
export type UserFields = Omit<Schemas["UserCreate"], "username">;

const USERNAME = /^[a-z0-9][a-z0-9._-]{2,31}$/;

function fieldsOf(user?: User) {
  return {
    username: user?.username ?? "",
    email: user?.email ?? "",
    displayName: user?.display_name ?? "",
    expires: isoToDateInput(user?.expires_at),
    deviceLimit: String(user?.device_limit ?? 3),
    quota: bytesToGib(user?.traffic_quota_bytes),
    note: user?.note ?? "",
  };
}

/**
 * Creates a user, or edits one when `user` is given. The username cannot
 * be changed afterwards, so the edit form does not offer it.
 *
 * An edit is made against the version the form was filled from. If someone
 * else saved in the meantime the server refuses it, and saving again keeps
 * being refused until the admin loads the latest values into the form:
 * stale fields are never sent with a fresh version.
 */
export function UserFormDialog({
  open,
  user,
  onSubmit,
  onClose,
}: {
  open: boolean;
  /** The user being edited, kept up to date by the caller. */
  user?: User;
  /** Saves. `version` is the one the form was filled from. A rejection is shown in the form, which stays open. */
  onSubmit: (username: string, fields: UserFields, version: number) => Promise<void>;
  onClose: () => void;
}) {
  const t = useT();
  const [form, setForm] = useState(() => fieldsOf(user));
  // What the form was filled from: the version to save against, and the
  // expiry as the server has it.
  const [base, setBase] = useState(user);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [conflict, setConflict] = useState(false);
  const [wasOpen, setWasOpen] = useState(open);

  const fill = (from?: User) => {
    setForm(fieldsOf(from));
    setBase(from);
    setError("");
    setConflict(false);
  };
  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) fill(user);
  }
  const set = (key: keyof ReturnType<typeof fieldsOf>) => (e: { target: { value: string } }) => setForm({ ...form, [key]: e.target.value });

  const usernameBad = !user && form.username !== "" && !USERNAME.test(form.username);
  const limit = Number(form.deviceLimit);
  const limitBad = !Number.isInteger(limit) || limit < 1 || limit > 100;
  const quotaBad = form.quota.trim() !== "" && gibToBytes(form.quota) === null;
  const invalid = (!user && !USERNAME.test(form.username)) || limitBad || quotaBad;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      // An expiry the admin did not touch is sent back exactly as it was,
      // not moved to the end of its day.
      const expiryUnchanged = base !== undefined && form.expires === isoToDateInput(base.expires_at);
      await onSubmit(
        form.username,
        {
          email: form.email.trim() === "" ? null : form.email.trim(),
          display_name: form.displayName.trim(),
          expires_at: expiryUnchanged ? (base.expires_at ?? null) : dateInputToIso(form.expires),
          device_limit: limit,
          // Likewise a quota the admin did not touch: the form shows it
          // in GB to two decimals, and must not save that approximation.
          traffic_quota_bytes:
            base !== undefined && form.quota === bytesToGib(base.traffic_quota_bytes) ? (base.traffic_quota_bytes ?? null) : form.quota.trim() === "" ? null : gibToBytes(form.quota),
          note: form.note,
        },
        base?.version ?? 0,
      );
    } catch (err) {
      setError(errorMessage(t, err));
      setConflict(err instanceof ApiError && err.code === "VERSION_CONFLICT");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} title={t(user ? "users.edit" : "users.create")} onClose={onClose}>
      <form className="flex flex-col gap-4" onSubmit={(e) => void submit(e)}>
        {user ? null : (
          <TextField label={t("users.username")} value={form.username} onChange={set("username")} hint={t("users.username.hint")} error={usernameBad ? t("users.username.invalid") : undefined} autoComplete="off" required />
        )}
        <TextField label={t("users.displayName")} value={form.displayName} onChange={set("displayName")} maxLength={100} />
        <TextField label={t("users.email")} type="email" value={form.email} onChange={set("email")} maxLength={254} />
        <TextField label={t("users.expires")} type="date" value={form.expires} onChange={set("expires")} hint={t("users.expires.hint")} />
        <TextField label={t("users.deviceLimit")} type="number" min={1} max={100} value={form.deviceLimit} onChange={set("deviceLimit")} error={limitBad ? t("users.deviceLimit.invalid") : undefined} required />
        <TextField label={t("users.quota")} inputMode="decimal" value={form.quota} onChange={set("quota")} hint={t("users.quota.hint")} error={quotaBad ? t("users.quota.invalid") : undefined} />
        <TextField label={t("users.note")} value={form.note} onChange={set("note")} maxLength={1000} />
        {error ? (
          <p role="alert" className="m-0 text-sm text-(--color-danger)">
            {error}
          </p>
        ) : null}
        <div className="flex flex-wrap justify-end gap-2">
          {conflict ? (
            <Button onClick={() => fill(user)}>{t("users.loadLatest")}</Button>
          ) : null}
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button type="submit" variant="primary" disabled={busy || invalid || conflict}>
            {t("common.save")}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
