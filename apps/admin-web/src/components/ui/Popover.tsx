import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent, type ReactNode, type RefObject } from "react";
import { createPortal } from "react-dom";

const GAP = 4;
/** The least room left between a panel and the edge of the screen. */
const EDGE = 8;
const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

/**
 * A panel that opens under the element it belongs to, such as "More filters"
 * or a custom time range (docs/plan/M3n-plan.md 2.3, 2.4). Focus moves in
 * when it opens and stays in; Escape and a click outside close it, and focus
 * goes back to `returnTo` (the anchor when not given). Drawn on the page's
 * top layer, it opens above its anchor when there is no room below.
 */
export function Popover({
  open,
  anchor,
  returnTo,
  label,
  onClose,
  children,
}: {
  open: boolean;
  anchor: RefObject<HTMLElement | null>;
  returnTo?: RefObject<HTMLElement | null>;
  label: string;
  onClose: () => void;
  children: ReactNode;
}) {
  const panel = useRef<HTMLDivElement>(null);
  const [style, setStyle] = useState<CSSProperties>({ top: 0, left: 0, opacity: 0 });
  // The latest onClose, without running the effects again when a parent re-renders.
  const close = useRef(onClose);
  useEffect(() => {
    close.current = onClose;
  });

  useLayoutEffect(() => {
    if (!open) return;
    const place = () => {
      // Without its anchor (gone from the page) there is nowhere to show it.
      if (!anchor.current) return close.current();
      const a = anchor.current.getBoundingClientRect();
      if (!panel.current) return;
      const { clientWidth: width, clientHeight: tall } = document.documentElement;
      const { offsetWidth: wide, offsetHeight: high } = panel.current;
      const down = a.bottom + GAP + high <= tall || a.top - GAP - high < 0;
      setStyle({ ...(down ? { top: a.bottom + GAP } : { bottom: tall - a.top + GAP }), left: Math.max(EDGE, Math.min(a.left, width - wide - EDGE)) });
    };
    place();
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, true);
    return () => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, true);
    };
  }, [open, anchor]);

  useEffect(() => {
    if (!open) return;
    const back = returnTo ?? anchor;
    const node = panel.current;
    node?.querySelector<HTMLElement>(FOCUSABLE)?.focus();
    const outside = (e: MouseEvent) => {
      const target = e.target as Node;
      if (!node?.contains(target) && !anchor.current?.contains(target)) close.current();
    };
    document.addEventListener("mousedown", outside);
    return () => {
      document.removeEventListener("mousedown", outside);
      // Focus goes back where it came from, unless it has moved on elsewhere.
      const at = document.activeElement;
      if (!at || at === document.body || node?.contains(at)) {
        const to = back.current;
        (to?.matches(FOCUSABLE) ? to : to?.querySelector<HTMLElement>(FOCUSABLE))?.focus();
      }
    };
  }, [open, anchor, returnTo]);

  if (!open) return null;

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === "Escape") {
      e.stopPropagation();
      close.current();
      return;
    }
    if (e.key !== "Tab" || !panel.current) return;
    const items = Array.from(panel.current.querySelectorAll<HTMLElement>(FOCUSABLE));
    const first = items[0];
    const last = items[items.length - 1];
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault();
      last?.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first?.focus();
    }
  };

  return createPortal(
    <div
      ref={panel}
      role="dialog"
      aria-label={label}
      onKeyDown={onKeyDown}
      style={style}
      className="fixed z-50 flex max-w-full flex-col gap-3 rounded-md border border-(--color-border) bg-(--color-surface) p-4 text-(--color-fg)"
    >
      {children}
    </div>,
    document.body,
  );
}
