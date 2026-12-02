import { useState } from "react";
import { errorMessage } from "../../api/errors";
import { useT } from "../../i18n";
import { Button, Dialog, TextField } from "../ui";

/**
 * Shows a one-time secret, such as an initial password. It is in memory
 * only while the dialog is open: closing it forgets it for good, which is
 * why it closes only from its own "I have saved it" button.
 */
export function OneTimeSecretDialog({ secret, title, body, onClose }: { secret: string | null; title: string; body: string; onClose: () => void }) {
  const t = useT();
  const [copied, setCopied] = useState(false);
  const close = () => {
    setCopied(false);
    onClose();
  };
  const copy = async () => {
    if (!secret) return;
    try {
      await navigator.clipboard.writeText(secret);
      setCopied(true);
    } catch {
      // No clipboard access: the text is on screen to be copied by hand.
    }
  };
  return (
    <Dialog
      open={secret !== null}
      title={title}
      onClose={close}
      // Closing forgets the secret for good, so only the button below closes it.
      dismissible={false}
      footer={
        <>
          <Button onClick={() => void copy()}>{copied ? t("common.copied") : t("common.copy")}</Button>
          <Button variant="primary" onClick={close}>
            {t("oneTime.done")}
          </Button>
        </>
      }
    >
      <p className="m-0 text-sm">{body}</p>
      <code data-testid="one-time-secret" className="rounded-sm bg-(--color-surface-2) px-3 py-2 font-mono text-md break-all">
        {secret}
      </code>
      <p className="m-0 text-xs text-(--color-fg-muted)">{t("oneTime.notice")}</p>
    </Dialog>
  );
}

/** Asks for the reason of an action that the audit log will keep, and optionally for a name to be typed. */
export function ReasonDialog({
  open,
  title,
  body,
  confirmLabel,
  typeToConfirm,
  typeLabel,
  onSubmit,
  onCancel,
}: {
  open: boolean;
  title: string;
  body: string;
  confirmLabel: string;
  typeToConfirm?: string;
  typeLabel?: string;
  /** Performs the action. A rejection is shown in the dialog, which stays open. */
  onSubmit: (reason: string) => Promise<void>;
  onCancel: () => void;
}) {
  const t = useT();
  const [reason, setReason] = useState("");
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [wasOpen, setWasOpen] = useState(open);
  if (open !== wasOpen) {
    setWasOpen(open);
    if (!open) {
      setReason("");
      setTyped("");
      setError("");
    }
  }
  const blocked = reason.trim() === "" || (Boolean(typeToConfirm) && typed !== typeToConfirm);
  const submit = async () => {
    setBusy(true);
    setError("");
    try {
      await onSubmit(reason.trim());
    } catch (e) {
      setError(errorMessage(t, e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={open}
      title={title}
      onClose={onCancel}
      footer={
        <>
          <Button onClick={onCancel}>{t("common.cancel")}</Button>
          <Button variant="danger" disabled={blocked || busy} onClick={() => void submit()}>
            {confirmLabel}
          </Button>
        </>
      }
    >
      <p className="m-0 text-sm">{body}</p>
      <TextField label={t("reason.label")} value={reason} onChange={(e) => setReason(e.target.value)} maxLength={500} autoComplete="off" />
      {typeToConfirm ? <TextField label={typeLabel ?? typeToConfirm} value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" /> : null}
      {error ? (
        <p role="alert" className="m-0 text-sm text-(--color-danger)">
          {error}
        </p>
      ) : null}
    </Dialog>
  );
}
