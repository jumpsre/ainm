import { useEffect, useState } from "react";
import { errorMessage } from "../../api/errors";
import { useT } from "../../i18n";
import { Cancelled } from "../../lib/cancelled";
import { Button } from "./Button";

export const SECRET_VISIBLE_MS = 30_000;

/**
 * A secret that is hidden until asked for. Asking calls onReveal, which
 * fetches it; the clear text goes away again after 30 seconds. Someone who
 * may not see the secret gets no button to ask.
 */
export function SecretField({ onReveal, canReveal }: { onReveal: () => Promise<string>; canReveal: boolean }) {
  const t = useT();
  const [secret, setSecret] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (secret === null) return;
    const timer = setTimeout(() => setSecret(null), SECRET_VISIBLE_MS);
    return () => clearTimeout(timer);
  }, [secret]);

  const reveal = async () => {
    setBusy(true);
    setError("");
    try {
      setSecret(await onReveal());
      setCopied(false);
    } catch (e) {
      // Backing out of the confirmation is not a failure.
      if (!(e instanceof Cancelled)) setError(errorMessage(t, e));
    } finally {
      setBusy(false);
    }
  };

  const copy = async () => {
    if (secret === null) return;
    try {
      await navigator.clipboard.writeText(secret);
      setCopied(true);
    } catch {
      // No clipboard access: the text is on screen to be copied by hand.
    }
  };

  return (
    <span className="inline-flex flex-wrap items-center gap-2">
      {secret === null ? (
        <span aria-label={t("secret.masked")} className="font-mono tracking-widest">
          ••••••••
        </span>
      ) : (
        <code className="rounded-sm bg-(--color-surface-2) px-2 py-1 font-mono text-xs break-all">{secret}</code>
      )}
      {secret === null && canReveal ? (
        <Button variant="ghost" onClick={() => void reveal()} disabled={busy} aria-description={t("secret.revealNotice")}>
          {t("secret.reveal")}
        </Button>
      ) : null}
      {secret !== null ? (
        <>
          <Button variant="ghost" onClick={() => void copy()}>
            {copied ? t("common.copied") : t("common.copy")}
          </Button>
          <Button variant="ghost" onClick={() => setSecret(null)}>
            {t("common.hide")}
          </Button>
        </>
      ) : null}
      {error ? (
        <span role="alert" className="text-xs text-(--color-danger)">
          {error}
        </span>
      ) : null}
    </span>
  );
}
