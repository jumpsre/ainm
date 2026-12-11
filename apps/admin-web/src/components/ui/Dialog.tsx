import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { useT } from "../../i18n";
import { Button } from "./Button";
import { TextField } from "./Field";
import { cn } from "./cn";

type DialogProps = {
  open: boolean;
  title: string;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
  /**
   * "left" or "right": a drawer that slides in from that side; on the left
   * the phone's menu, on the right the details of one record. "bottom": a
   * panel along the bottom of a phone's screen, such as its filters.
   * Otherwise the dialog sits in the middle.
   */
  side?: "left" | "right" | "bottom";
  /**
   * For a drawer: the content fills the height below the title, without
   * padding, and decides itself what scrolls. Otherwise the content scrolls.
   */
  fill?: boolean;
  /** For a drawer: shown before the title, such as a logo. */
  leading?: ReactNode;
  /** For a drawer: a line under the title. */
  subtitle?: string;
  /**
   * False for a dialog that must be answered with one of its own buttons:
   * Escape, the veil and the close button then do nothing.
   */
  dismissible?: boolean;
};

const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

/**
 * A modal dialog. Focus moves in when it opens, stays in while it is open
 * and goes back to where it was when it closes. Escape, the close button
 * and a click on the veil close it. The page behind does not scroll.
 */
export function Dialog({ open, title, onClose, children, footer, side, fill, leading, subtitle, dismissible = true }: DialogProps) {
  const t = useT();
  const titleId = useId();
  const panel = useRef<HTMLDivElement>(null);
  // The latest onClose, without making the focus effect run again when a
  // parent re-renders with a new function.
  const close = useRef(onClose);
  useEffect(() => {
    close.current = onClose;
  });

  useEffect(() => {
    if (!open) return;
    const previous = document.activeElement as HTMLElement | null;
    const overflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    panel.current?.focus();
    return () => {
      document.body.style.overflow = overflow;
      previous?.focus?.();
    };
  }, [open]);

  if (!open) return null;
  const drawer = side === "left" || side === "right";

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === "Escape") {
      e.stopPropagation();
      if (dismissible) close.current();
      return;
    }
    if (e.key !== "Tab" || !panel.current) return;
    const items = Array.from(panel.current.querySelectorAll<HTMLElement>(FOCUSABLE));
    if (items.length === 0) {
      e.preventDefault();
      return;
    }
    const first = items[0]!;
    const last = items[items.length - 1]!;
    const active = document.activeElement;
    if (e.shiftKey && (active === first || active === panel.current)) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && active === last) {
      e.preventDefault();
      first.focus();
    }
  };

  return (
    <div
      data-testid="dialog-veil"
      className={cn("fixed inset-0 z-50 flex bg-(--scrim)", side === "left" ? "justify-start" : side === "right" ? "justify-end" : side === "bottom" ? "items-end" : "items-center justify-center p-4")}
      onMouseDown={(e) => {
        if (dismissible && e.target === e.currentTarget) close.current();
      }}
    >
      <div
        ref={panel}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        data-side={side ?? "center"}
        tabIndex={-1}
        onKeyDown={onKeyDown}
        className={cn(
          "flex max-h-full flex-col bg-(--color-surface) text-(--color-fg) outline-none",
          side === "left"
            ? "drawer-from-left h-full w-72 max-w-full"
            : side === "right"
              ? "drawer-from-right h-full w-120 max-w-full border-l border-(--color-border)"
              : side === "bottom"
              ? "w-full gap-4 overflow-y-auto rounded-t-lg border-t border-(--color-border) p-4"
              : "w-full max-w-lg gap-4 overflow-y-auto rounded-lg border border-(--color-border) p-6",
        )}
      >
        {drawer ? (
          <>
            <div className="flex items-center gap-3 border-b border-(--color-border) px-4 py-3">
              {leading}
              <div className="flex min-w-0 flex-1 flex-col">
                <h2 id={titleId} className="m-0 text-base font-bold">
                  {title}
                </h2>
                {subtitle ? <span className="text-xs text-(--color-fg-muted)">{subtitle}</span> : null}
              </div>
              {dismissible ? <CloseButton label={t("common.close")} onClick={() => close.current()} /> : null}
            </div>
            <div className={cn("flex min-h-0 flex-1 flex-col", !fill && "gap-4 overflow-y-auto p-6")}>{children}</div>
          </>
        ) : (
          <>
            <div className="flex items-start gap-3">
              <h2 id={titleId} className="m-0 flex-1 text-md font-semibold">
                {title}
              </h2>
              {dismissible ? <CloseButton label={t("common.close")} onClick={() => close.current()} className="-my-2 -mr-2" /> : null}
            </div>
            <div className="flex flex-col gap-4">{children}</div>
            {footer ? <div className={cn("flex flex-wrap gap-2", side === "bottom" ? "*:flex-1" : "justify-end")}>{footer}</div> : null}
          </>
        )}
      </div>
    </div>
  );
}

function CloseButton({ label, onClick, className }: { label: string; onClick: () => void; className?: string }) {
  return (
    <Button variant="ghost" className={className} aria-label={label} onClick={onClick}>
      <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
        <path d="M6 6l12 12M18 6L6 18" />
      </svg>
    </Button>
  );
}

/** A drawer: on the right by default, for the details of one record; on the left for the phone's menu (docs/design/10-ui-ux.md 4.2.4). */
export function Drawer({ side = "right", ...props }: Omit<DialogProps, "side" | "footer"> & { side?: "left" | "right" }) {
  return <Dialog {...props} side={side} />;
}

type ConfirmProps = {
  open: boolean;
  title: string;
  body: string;
  confirmLabel: string;
  danger?: boolean;
  /** When set, the person must type this text before confirming. */
  typeToConfirm?: string;
  typeLabel?: string;
  busy?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
};

/** Asks before something that is hard to undo. */
export function ConfirmDialog({
  open,
  title,
  body,
  confirmLabel,
  danger,
  typeToConfirm,
  typeLabel,
  busy,
  onConfirm,
  onCancel,
}: ConfirmProps) {
  const t = useT();
  const [typed, setTyped] = useState("");
  const [wasOpen, setWasOpen] = useState(open);
  // What was typed for one confirmation must not carry over to the next.
  if (open !== wasOpen) {
    setWasOpen(open);
    if (!open) setTyped("");
  }
  const blocked = Boolean(typeToConfirm) && typed !== typeToConfirm;
  return (
    <Dialog
      open={open}
      title={title}
      // Not while the action is under way: its outcome must not arrive at a closed dialog.
      onClose={busy ? () => undefined : onCancel}
      footer={
        <>
          <Button disabled={busy} onClick={onCancel}>
            {t("common.cancel")}
          </Button>
          <Button variant={danger ? "danger" : "primary"} disabled={blocked || busy} onClick={onConfirm}>
            {confirmLabel}
          </Button>
        </>
      }
    >
      <p className="m-0 text-sm">{body}</p>
      {typeToConfirm ? (
        <TextField label={typeLabel ?? typeToConfirm} value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" />
      ) : null}
    </Dialog>
  );
}
