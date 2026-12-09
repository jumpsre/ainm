import { useEffect, useState } from "react";
import { errorMessage } from "../../api/errors";
import { useT } from "../../i18n";
import { Cancelled } from "../../lib/cancelled";
import { Icon } from "../../layout/icons";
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

  // One line: the mask or the clear text, then icon buttons named for what they do. Only the clear text may wrap.
  return (
    <span className="inline-flex max-w-full flex-col gap-1">
      <span className="inline-flex max-w-full items-center gap-1">
        {secret === null ? (
          <span aria-label={t("secret.masked")} className="font-mono tracking-widest whitespace-nowrap">
            ••••••••
          </span>
        ) : (
          <code className="min-w-0 rounded-sm bg-(--color-surface-2) px-2 py-1 font-mono text-xs break-all">{secret}</code>
        )}
        {secret === null && canReveal ? (
          <Button variant="ghost" size="table" className="shrink-0" onClick={() => void reveal()} disabled={busy} aria-label={t("secret.reveal")} aria-description={t("secret.revealNotice")} title={t("secret.reveal")}>
            <Icon name="eye" size={16} />
          </Button>
        ) : null}
        {secret !== null ? (
          <>
            <Button variant="ghost" size="table" className="shrink-0" onClick={() => void copy()} aria-label={copied ? t("common.copied") : t("common.copy")} title={copied ? t("common.copied") : t("common.copy")}>
              <Icon name="copy" size={16} />
            </Button>
            <Button variant="ghost" size="table" className="shrink-0" onClick={() => setSecret(null)} aria-label={t("common.hide")} title={t("common.hide")}>
              <Icon name="eyeOff" size={16} />
            </Button>
          </>
        ) : null}
      </span>
      {error ? (
        <span role="alert" className="text-xs text-(--color-danger)">
          {error}
        </span>
      ) : null}
    </span>
  );
}
