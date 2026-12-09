import { useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Link } from "react-router-dom";
import { cn } from "./cn";

export type MenuItem =
  /** One of a set: the menu shows which is chosen. */
  | { kind: "radio"; label: string; checked: boolean; onSelect: () => void }
  | { kind: "link"; label: string; to: string; icon?: ReactNode; onSelect?: () => void }
  | {
      kind: "action";
      label: string;
      onSelect: () => void;
      icon?: ReactNode;
      /** The item's accessible name, when the label alone does not say what it acts on. */
      name?: string;
      /** Hard to undo: shown in the danger color. */
      danger?: boolean;
      /** Why the item cannot be used. It stays in the menu, focusable but inert, with the reason in view. */
      disabledReason?: string;
      /** Inert for a moment, while something is under way. */
      disabled?: boolean;
    }
  | { kind: "separator" };

type MenuProps = {
  /** The button's contents. */
  trigger: ReactNode;
  /** The button's accessible name, when its contents do not say it. */
  label?: string;
  items: MenuItem[];
  /** Which edge of the button the menu lines up with, and on which side it opens. */
  align?: "start" | "end";
  placement?: "below" | "above";
  /** "table": 32px high from the md width up, 44px for touch below it. "icon": a 44px square for an icon alone. */
  size?: "default" | "table" | "icon";
  /** The menu as wide as the button. */
  matchWidth?: boolean;
  className?: string;
  buttonClassName?: string;
};

const GAP = 4;
/** The least room left between a menu and the edge of the screen. */
const EDGE = 8;
const UNPLACED: CSSProperties = { top: 0, left: 0, opacity: 0 };

/**
 * A button that opens a menu. The arrow keys, Home and End move through the
 * items, Enter or Space picks one; Escape, Tab or a pick closes it and
 * focus goes back to the button; a click outside closes it too.
 *
 * The menu is drawn on the page's top layer (a portal with fixed position),
 * so a scrolling box around the button, such as a table's, does not cut it
 * off; it opens on the other side when there is no room. Inside a dialog it
 * stays inside the dialog, where a modal dialog keeps assistive technology.
 */
export function Menu({ trigger, label, items, align = "end", placement = "below", size = "default", matchWidth, className, buttonClassName }: MenuProps) {
  const [open, setOpen] = useState(false);
  // Where the menu is drawn: the dialog around the button, or the page.
  const [host, setHost] = useState<HTMLElement | null>(null);
  // Until it is placed: transparent rather than hidden, so focus can already move into it.
  const [style, setStyle] = useState<CSSProperties>(UNPLACED);
  const menuId = useId();
  const buttonId = useId();
  const reasonId = useId();
  const root = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);

  const entries = () => Array.from(menu.current?.querySelectorAll<HTMLElement>("[role^=menuitem]") ?? []);
  const close = (refocus: boolean) => {
    setOpen(false);
    if (refocus) button.current?.focus();
  };

  // Where the menu goes: next to the button, on the side with room.
  const place = () => {
    const b = button.current?.getBoundingClientRect();
    if (!b) return;
    const height = menu.current?.offsetHeight ?? 0;
    // The viewport without classic scrollbars, which fixed positions are measured in.
    const { clientWidth: width, clientHeight: tall } = document.documentElement;
    const below = b.bottom + GAP + height <= tall;
    const above = b.top - GAP - height >= 0;
    const down = placement === "below" ? below || !above : !above && below;
    // Lined up with the button, but never past the edge of the screen: a button near the left
    // edge of a phone would otherwise push a menu that ends at its right edge out of sight.
    const wide = menu.current?.offsetWidth ?? 0;
    const left = Math.max(EDGE, Math.min(align === "end" ? b.right - wide : b.left, width - wide - EDGE));
    setStyle({
      ...(down ? { top: b.bottom + GAP } : { bottom: tall - b.top + GAP }),
      ...(matchWidth ? { left: b.left, width: b.width } : { left }),
    });
  };

  // The latest place, without running the effect below again on every render.
  const placeLatest = useRef(place);
  useLayoutEffect(() => {
    placeLatest.current = place;
  });

  useLayoutEffect(() => {
    if (!open) {
      setStyle(UNPLACED);
      return;
    }
    const follow = () => placeLatest.current();
    follow();
    window.addEventListener("resize", follow);
    // Any scrolling box between the button and the page moves the button.
    window.addEventListener("scroll", follow, true);
    return () => {
      window.removeEventListener("resize", follow);
      window.removeEventListener("scroll", follow, true);
    };
  }, [open]);

  // Focus the chosen item when the menu opens, else the first.
  useEffect(() => {
    if (!open) return;
    const all = entries();
    (all.find((e) => e.getAttribute("aria-checked") === "true") ?? all[0])?.focus();
    const outside = (e: MouseEvent) => {
      const target = e.target as Node;
      if (!root.current?.contains(target) && !menu.current?.contains(target)) setOpen(false);
    };
    document.addEventListener("mousedown", outside);
    return () => document.removeEventListener("mousedown", outside);
  }, [open]);

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const all = entries();
    const at = all.indexOf(document.activeElement as HTMLElement);
    const move = (i: number) => {
      e.preventDefault();
      all[(i + all.length) % all.length]?.focus();
    };
    switch (e.key) {
      case "ArrowDown":
        return move(at + 1);
      case "ArrowUp":
        return move(at - 1);
      case "Home":
        return move(0);
      case "End":
        return move(all.length - 1);
      case "Escape":
        // A menu inside a dialog closes alone; the dialog stays.
        e.stopPropagation();
        e.preventDefault();
        return close(true);
      case "Tab":
        // Back to the button, so a focus trap around the menu (a drawer) sees no hidden item.
        e.stopPropagation();
        e.preventDefault();
        return close(true);
    }
  };

  // When every unusable item is unusable for the same reason (a read-only role), it is said once, at the top.
  const reasons = items.flatMap((i) => (i.kind === "action" && i.disabledReason ? [i.disabledReason] : []));
  const shared = reasons.length > 1 && reasons.every((r) => r === reasons[0]) ? reasons[0] : undefined;

  const itemClass = "flex min-h-11 w-full cursor-pointer items-center gap-2 rounded-md border-0 bg-transparent px-3 text-left text-base no-underline outline-none hover:bg-(--color-surface-2) focus:bg-(--color-surface-2)";

  const renderItem = (item: MenuItem, index: number) => {
    switch (item.kind) {
      case "separator":
        return <div key={`separator-${index}`} role="separator" className="my-1 h-px bg-(--color-border)" />;
      case "link":
        return (
          <Link
            key={item.label}
            role="menuitem"
            tabIndex={-1}
            to={item.to}
            className={cn(itemClass, "text-(--color-fg)")}
            onClick={() => {
              item.onSelect?.();
              close(true);
            }}
          >
            {item.icon}
            {item.label}
          </Link>
        );
      case "radio":
        return (
          <button
            key={item.label}
            type="button"
            role="menuitemradio"
            aria-checked={item.checked}
            tabIndex={-1}
            className={cn(itemClass, "text-(--color-fg)")}
            onClick={() => {
              item.onSelect();
              close(true);
            }}
          >
            <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className={item.checked ? "text-(--color-primary)" : "invisible"}>
              <path d="M5 12l5 5L20 7" />
            </svg>
            {item.label}
          </button>
        );
      case "action": {
        const off = Boolean(item.disabledReason) || Boolean(item.disabled);
        const ownReason = item.disabledReason && !shared ? `${reasonId}-${index}` : undefined;
        return (
          <button
            key={item.name ?? item.label}
            type="button"
            role="menuitem"
            tabIndex={-1}
            // Named by its name, or else its label, never with the reason under it: that is its description.
            aria-label={item.name ?? item.label}
            aria-disabled={off || undefined}
            aria-describedby={item.disabledReason ? (shared ? reasonId : ownReason) : undefined}
            className={cn(itemClass, "flex-wrap py-2", off ? "cursor-not-allowed text-(--color-fg-muted)" : item.danger ? "text-(--color-danger)" : "text-(--color-fg)")}
            onClick={() => {
              if (off) return;
              item.onSelect();
              close(true);
            }}
          >
            {item.icon}
            <span>{item.label}</span>
            {ownReason ? (
              <span id={ownReason} className="w-full text-xs text-(--color-fg-muted)">
                {item.disabledReason}
              </span>
            ) : null}
          </button>
        );
      }
    }
  };

  return (
    <div ref={root} className={cn("relative", className)}>
      <button
        ref={button}
        id={buttonId}
        type="button"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? menuId : undefined}
        aria-label={label}
        onClick={(e) => {
          setHost(e.currentTarget.closest<HTMLElement>('[role="dialog"]') ?? document.body);
          setOpen((o) => !o);
        }}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown" || e.key === "ArrowUp") {
            e.preventDefault();
            setHost(e.currentTarget.closest<HTMLElement>('[role="dialog"]') ?? document.body);
            setOpen(true);
          }
        }}
        className={cn(
          "flex cursor-pointer items-center gap-2 rounded-md border border-(--color-border) bg-(--color-surface) text-sm whitespace-nowrap text-(--color-fg) hover:bg-(--color-surface-2)",
          size === "table" ? "min-h-11 px-3 md:min-h-8" : size === "icon" ? "min-h-11 min-w-11 justify-center" : "min-h-11 px-3",
          buttonClassName,
        )}
      >
        {trigger}
      </button>
      {open && host
        ? createPortal(
            <div
              ref={menu}
              id={menuId}
              role="menu"
              aria-label={label}
              aria-labelledby={label ? undefined : buttonId}
              onKeyDown={onKeyDown}
              style={style}
              className="fixed z-50 flex max-w-xs min-w-44 flex-col gap-1 rounded-md border border-(--color-border) bg-(--color-surface) p-1"
            >
              {shared ? (
                <p id={reasonId} className="m-0 px-3 py-2 text-xs text-(--color-fg-muted)">
                  {shared}
                </p>
              ) : null}
              {items.map(renderItem)}
            </div>,
            host,
          )
        : null}
    </div>
  );
}
