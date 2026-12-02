import { useState, type FormEvent, type ReactNode } from "react";
import { ApiError } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { useT } from "../../i18n";
import { Cancelled } from "../../lib/cancelled";
import { Button, Dialog } from "../ui";

/**
 * A form in a dialog. A rejected save is explained in the form, which
 * stays open with what was typed.
 *
 * With `onLoadLatest`, a save the server refused because someone else
 * saved first cannot simply be repeated: saving stays off until the admin
 * loads the latest values into the form, so stale fields are never sent
 * with a fresh version.
 */
export function FormDialog({
  open,
  title,
  invalid,
  invalidReason,
  submitLabel,
  onSubmit,
  onLoadLatest,
  onClose,
  children,
}: {
  open: boolean;
  title: string;
  /** True while the fields cannot be saved as they are. */
  invalid?: boolean;
  /** What is still missing, when that is not said next to a field. */
  invalidReason?: string;
  submitLabel?: string;
  onSubmit: () => Promise<void>;
  onLoadLatest?: () => Promise<void>;
  onClose: () => void;
  children: ReactNode;
}) {
  const t = useT();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [conflict, setConflict] = useState(false);
  const [wasOpen, setWasOpen] = useState(open);
  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) {
      setError("");
      setConflict(false);
    }
  }

  const attempt = async (action: () => Promise<void>, after?: () => void) => {
    setBusy(true);
    setError("");
    try {
      await action();
      after?.();
    } catch (err) {
      // Backing out of a confirmation the save asked for leaves the form as it was.
      if (err instanceof Cancelled) return;
      setError(errorMessage(t, err));
      if (onLoadLatest && err instanceof ApiError && err.code === "VERSION_CONFLICT") setConflict(true);
    } finally {
      setBusy(false);
    }
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (busy || invalid || conflict) return;
    void attempt(onSubmit);
  };

  return (
    // Not while a save is under way: its answer must not arrive at a closed form.
    <Dialog open={open} title={title} onClose={busy ? () => undefined : onClose}>
      <form className="flex flex-col gap-4" onSubmit={submit} noValidate>
        {children}
        {error ? (
          <p role="alert" className="m-0 text-sm text-(--color-danger)">
            {error}
          </p>
        ) : null}
        {invalid && invalidReason ? <p className="m-0 text-sm text-(--color-fg-muted)">{invalidReason}</p> : null}
        <div className="flex flex-wrap justify-end gap-2">
          {conflict && onLoadLatest ? (
            <Button disabled={busy} onClick={() => void attempt(onLoadLatest, () => setConflict(false))}>
              {t("common.loadLatest")}
            </Button>
          ) : null}
          <Button disabled={busy} onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" variant="primary" disabled={busy || invalid || conflict} disabledReason={invalid ? invalidReason : undefined}>
            {submitLabel ?? t("common.save")}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
