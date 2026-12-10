import { useState, type FormEvent, type ReactNode } from "react";
import { api, ApiError, type Schemas } from "../api/client";
import { errorMessage } from "../api/errors";
import { Button, Card, TextField } from "../components/ui";
import { useT } from "../i18n";
import { useAuthStore, type Session } from "./store";

type Step = "password" | "password_change" | "totp_setup" | "totp" | "recovery" | "recovery_codes";
type Next = Schemas["LoginStep"]["next"];

const MIN_PASSWORD = 10;

function Shell({ title, body, children }: { title: string; body?: string; children: ReactNode }) {
  const t = useT();
  return (
    <div className="flex min-h-screen items-center justify-center p-4">
      <Card className="flex w-full max-w-sm flex-col gap-4 p-6">
        <div className="text-sm font-bold text-(--color-fg-muted)">{t("app.name")}</div>
        <h1 className="m-0 text-lg font-bold">{title}</h1>
        {body ? <p className="m-0 text-sm text-(--color-fg-muted)">{body}</p> : null}
        {children}
      </Card>
    </div>
  );
}

/**
 * Signing in is several steps, and the server says which comes next:
 * password, then a new password if the old one was set by an admin, then
 * binding an authenticator the first time or a code from it afterwards.
 */
export function LoginPage() {
  const t = useT();
  const setSession = useAuthStore((s) => s.setSession);

  const [step, setStep] = useState<Step>("password");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [repeat, setRepeat] = useState("");
  const [code, setCode] = useState("");
  const [setup, setSetup] = useState<{ secret: string; otpauth_url: string } | null>(null);
  const [recovery, setRecovery] = useState<{ codes: string[]; session: Session } | null>(null);

  const startOver = (message = "") => {
    setStep("password");
    setPassword("");
    setNewPassword("");
    setRepeat("");
    setCode("");
    setSetup(null);
    setRecovery(null);
    setError(message);
  };

  /** Runs one request of the flow, showing its failure in the form. */
  const run = async (action: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await action();
    } catch (e) {
      // After the password step, "not signed in" means the ten minutes for
      // the remaining steps ran out: start again from the password.
      if (step !== "password" && e instanceof ApiError && e.code === "UNAUTHENTICATED") {
        startOver(t("login.expired"));
      } else {
        setError(errorMessage(t, e));
      }
    } finally {
      setBusy(false);
    }
  };

  const loadSetup = async () => {
    setSetup(await api.post<{ secret: string; otpauth_url: string }>("/auth/totp/setup"));
  };

  const go = async (next: Next) => {
    setCode("");
    // The step is entered first: if fetching the setup key fails, the error
    // shows there with a retry, and the password is not asked for again.
    setStep(next);
    if (next === "totp_setup") await loadSetup();
  };

  const submit = (action: () => Promise<void>) => (e: FormEvent) => {
    e.preventDefault();
    void run(action);
  };

  const alert = error ? (
    <p role="alert" className="m-0 text-sm text-(--color-danger)">
      {error}
    </p>
  ) : null;

  const back = (
    <Button variant="ghost" onClick={() => startOver()}>
      {t("login.startOver")}
    </Button>
  );

  if (step === "password") {
    return (
      <Shell title={t("login.title")}>
        <form
          className="flex flex-col gap-4"
          onSubmit={submit(async () => {
            const res = await api.post<Schemas["LoginStep"]>("/auth/login", { username, password });
            setPassword("");
            await go(res.next);
          })}
        >
          <TextField label={t("login.username")} value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" required />
          <TextField label={t("login.password")} type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" required />
          {alert}
          <Button type="submit" variant="primary" disabled={busy}>
            {t("login.submit")}
          </Button>
          {/* Users of the desktop client have no account here (docs/design/10-ui-ux.md 4.3). */}
          <p className="m-0 text-sm text-(--color-fg-muted)">{t("login.adminOnly")}</p>
        </form>
      </Shell>
    );
  }

  if (step === "password_change") {
    const tooShort = newPassword.length > 0 && newPassword.length < MIN_PASSWORD;
    const mismatch = repeat.length > 0 && repeat !== newPassword;
    return (
      <Shell title={t("login.changePassword.title")} body={t("login.changePassword.body")}>
        <form
          className="flex flex-col gap-4"
          onSubmit={submit(async () => {
            const res = await api.post<Schemas["LoginStep"]>("/auth/password/initial", { new_password: newPassword });
            setNewPassword("");
            setRepeat("");
            await go(res.next);
          })}
        >
          <TextField
            label={t("login.newPassword")}
            type="password"
            value={newPassword}
            onChange={(e) => setNewPassword(e.target.value)}
            autoComplete="new-password"
            hint={t("login.newPassword.hint")}
            error={tooShort ? t("login.passwordTooShort") : undefined}
            required
          />
          <TextField
            label={t("login.confirmPassword")}
            type="password"
            value={repeat}
            onChange={(e) => setRepeat(e.target.value)}
            autoComplete="new-password"
            error={mismatch ? t("login.passwordMismatch") : undefined}
            required
          />
          {alert}
          <Button type="submit" variant="primary" disabled={busy || newPassword.length < MIN_PASSWORD || repeat !== newPassword}>
            {t("login.submit")}
          </Button>
          {back}
        </form>
      </Shell>
    );
  }

  if (step === "totp_setup") {
    return (
      <Shell title={t("login.totpSetup.title")} body={t("login.totpSetup.body")}>
        {setup ? (
          <div className="flex flex-col gap-2">
            <span className="text-sm font-medium">{t("login.totpSetup.secret")}</span>
            <code data-testid="totp-secret" className="rounded-sm bg-(--color-surface-2) px-3 py-2 font-mono text-sm break-all">
              {setup.secret}
            </code>
            {setup.otpauth_url.startsWith("otpauth://") ? (
              <a href={setup.otpauth_url} className="text-sm text-(--color-primary)">
                {t("login.totpSetup.open")}
              </a>
            ) : null}
          </div>
        ) : (
          <Button onClick={() => void run(loadSetup)} disabled={busy}>
            {t("login.totpSetup.retry")}
          </Button>
        )}
        <form
          className="flex flex-col gap-4"
          onSubmit={submit(async () => {
            const res = await api.post<{ recovery_codes: string[]; session: Session }>("/auth/totp/confirm", { code });
            setRecovery({ codes: res.recovery_codes, session: res.session });
            setSetup(null);
            setStep("recovery_codes");
          })}
        >
          <CodeField label={t("login.totp.code")} value={code} onChange={setCode} />
          {alert}
          <Button type="submit" variant="primary" disabled={busy || !setup || code.length !== 6}>
            {t("login.verify")}
          </Button>
          {back}
        </form>
      </Shell>
    );
  }

  if (step === "recovery_codes" && recovery) {
    return (
      <Shell title={t("login.recoveryCodes.title")} body={t("login.recoveryCodes.body")}>
        <ul className="m-0 grid list-none grid-cols-2 gap-2 p-0">
          {recovery.codes.map((c) => (
            <li key={c}>
              <code className="block rounded-sm bg-(--color-surface-2) px-2 py-2 text-center font-mono text-sm">{c}</code>
            </li>
          ))}
        </ul>
        <Button onClick={() => void navigator.clipboard?.writeText(recovery.codes.join("\n")).catch(() => {})}>
          {t("login.recoveryCodes.copy")}
        </Button>
        <Button variant="primary" onClick={() => setSession(recovery.session)}>
          {t("login.recoveryCodes.done")}
        </Button>
      </Shell>
    );
  }

  if (step === "recovery") {
    return (
      <Shell title={t("login.recovery.title")} body={t("login.recovery.body")}>
        <form
          className="flex flex-col gap-4"
          onSubmit={submit(async () => setSession(await api.post<Session>("/auth/recovery", { code })))}
        >
          <TextField label={t("login.recovery.code")} value={code} onChange={(e) => setCode(e.target.value.trim())} autoComplete="off" required />
          {alert}
          <Button type="submit" variant="primary" disabled={busy || code.length < 8}>
            {t("login.verify")}
          </Button>
          <Button variant="ghost" onClick={() => { setCode(""); setError(""); setStep("totp"); }}>
            {t("login.recovery.useTotp")}
          </Button>
          {back}
        </form>
      </Shell>
    );
  }

  return (
    <Shell title={t("login.totp.title")} body={t("login.totp.body")}>
      <form className="flex flex-col gap-4" onSubmit={submit(async () => setSession(await api.post<Session>("/auth/totp", { code })))}>
        <CodeField label={t("login.totp.code")} value={code} onChange={setCode} />
        {alert}
        <Button type="submit" variant="primary" disabled={busy || code.length !== 6}>
          {t("login.verify")}
        </Button>
        <Button variant="ghost" onClick={() => { setCode(""); setError(""); setStep("recovery"); }}>
          {t("login.totp.useRecovery")}
        </Button>
        {back}
      </form>
    </Shell>
  );
}

function CodeField({ label, value, onChange }: { label: string; value: string; onChange: (v: string) => void }) {
  return (
    <TextField
      label={label}
      value={value}
      onChange={(e) => onChange(e.target.value.replace(/\D/g, "").slice(0, 6))}
      inputMode="numeric"
      autoComplete="one-time-code"
      required
    />
  );
}
