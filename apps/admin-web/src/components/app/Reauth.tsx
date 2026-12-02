import { useState, type FormEvent } from "react";
import { api, ApiError } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { useAuthStore } from "../../auth/store";
import { useT } from "../../i18n";
import { Cancelled } from "../../lib/cancelled";
import { Button, Dialog, TextField } from "../ui";

type Method = "totp" | "password";

/** Asks the signed-in admin to prove it is still them, with a code or the password. */
function ReauthDialog({ open, onDone, onCancel }: { open: boolean; onDone: () => void; onCancel: () => void }) {
  const t = useT();
  const hasTotp = useAuthStore((s) => s.session?.admin.totp_enabled ?? false);
  const [method, setMethod] = useState<Method>(hasTotp ? "totp" : "password");
  const [value, setValue] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [wasOpen, setWasOpen] = useState(open);
  if (open !== wasOpen) {
    setWasOpen(open);
    setValue("");
    setError("");
    if (open) setMethod(hasTotp ? "totp" : "password");
  }
  const invalid = method === "totp" ? !/^\d{6}$/.test(value) : value === "";

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || invalid) return;
    setBusy(true);
    setError("");
    try {
      await api.post<void>("/auth/reauth", method === "totp" ? { totp_code: value } : { password: value });
      onDone();
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setBusy(false);
    }
  };
  const switchTo = (next: Method) => {
    setMethod(next);
    setValue("");
    setError("");
  };

  return (
    <Dialog open={open} title={t("reauth.title")} onClose={onCancel}>
      <form className="flex flex-col gap-4" onSubmit={(e) => void submit(e)} noValidate>
        <p className="m-0 text-sm">{t("reauth.body")}</p>
        {method === "totp" ? (
          <TextField label={t("login.totp.code")} value={value} onChange={(e) => setValue(e.target.value)} inputMode="numeric" autoComplete="one-time-code" maxLength={6} />
        ) : (
          <TextField label={t("login.password")} type="password" value={value} onChange={(e) => setValue(e.target.value)} autoComplete="current-password" maxLength={256} />
        )}
        {error ? (
          <p role="alert" className="m-0 text-sm text-(--color-danger)">
            {error}
          </p>
        ) : null}
        <div className="flex flex-wrap justify-end gap-2">
          {hasTotp ? (
            <Button variant="ghost" onClick={() => switchTo(method === "totp" ? "password" : "totp")}>
              {t(method === "totp" ? "reauth.usePassword" : "reauth.useTotp")}
            </Button>
          ) : null}
          <Button onClick={onCancel}>{t("common.cancel")}</Button>
          <Button type="submit" variant="primary" disabled={busy || invalid}>
            {t("login.verify")}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}

/**
 * For operations the server guards with a fresh confirmation of identity.
 * `withReauth` runs the operation; when the server answers that it needs
 * the confirmation, the dialog asks for it and the operation runs again.
 * Backing out rejects with `Cancelled`. Render `dialog` once in the page.
 */
export function useReauth() {
  const [waiting, setWaiting] = useState<{ resolve: () => void; reject: (reason: unknown) => void } | null>(null);

  const withReauth = async <T,>(operation: () => Promise<T>): Promise<T> => {
    try {
      return await operation();
    } catch (err) {
      if (!(err instanceof ApiError && err.code === "REAUTH_REQUIRED")) throw err;
    }
    await new Promise<void>((resolve, reject) => setWaiting({ resolve, reject }));
    return operation();
  };

  const dialog = (
    <ReauthDialog
      open={waiting !== null}
      onDone={() => {
        waiting?.resolve();
        setWaiting(null);
      }}
      onCancel={() => {
        waiting?.reject(new Cancelled());
        setWaiting(null);
      }}
    />
  );
  return { withReauth, dialog };
}
