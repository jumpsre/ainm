import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { cn } from "./cn";

export type MenuItem =
  /** One of a set: the menu shows which is chosen. */
  | { kind: "radio"; label: string; checked: boolean; onSelect: () => void }
  | { kind: "link"; label: string; to: string; icon?: ReactNode; onSelect?: () => void }
  | { kind: "action"; label: string; onSelect: () => void; icon?: ReactNode };

type MenuProps = {
  /** The button's contents. */
  trigger: ReactNode;
  /** The button's accessible name, when its contents do not say it. */
  label?: string;
  items: MenuItem[];
  /** Which edge of the button the menu lines up with, and on which side it opens. */
  align?: "start" | "end";
  placement?: "below" | "above";
  className?: string;
};

/**
 * A button that opens a menu. The arrow keys, Home and End move through the
 * items, Enter or Space picks one; Escape, Tab or a pick closes it and
 * focus goes back to the button; a click outside closes it too.
 */
export function Menu({ trigger, label, items, align = "end", placement = "below", className }: MenuProps) {
  const [open, setOpen] = useState(false);
  const menuId = useId();
  const buttonId = useId();
  const root = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);

  const entries = () => Array.from(menu.current?.querySelectorAll<HTMLElement>("[role^=menuitem]") ?? []);
  const close = (refocus: boolean) => {
    setOpen(false);
    if (refocus) button.current?.focus();
  };

  // Focus the chosen item when the menu opens, else the first.
  useEffect(() => {
    if (!open) return;
    const all = entries();
    (all.find((e) => e.getAttribute("aria-checked") === "true") ?? all[0])?.focus();
    const outside = (e: MouseEvent) => {
      if (!root.current?.contains(e.target as Node)) setOpen(false);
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
        e.preventDefault();
        return close(true);
    }
  };

  const itemClass = "flex min-h-11 w-full cursor-pointer items-center gap-2 rounded-md border-0 bg-transparent px-3 text-left text-base text-(--color-fg) no-underline outline-none hover:bg-(--color-surface-2) focus:bg-(--color-surface-2)";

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
        onClick={() => setOpen((o) => !o)}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown" || e.key === "ArrowUp") {
            e.preventDefault();
            setOpen(true);
          }
        }}
        className="flex min-h-11 w-full cursor-pointer items-center gap-2 rounded-md border border-(--color-border) bg-(--color-surface) px-3 text-sm text-(--color-fg) hover:bg-(--color-surface-2)"
      >
        {trigger}
      </button>
      {open ? (
        <div
          ref={menu}
          id={menuId}
          role="menu"
          aria-label={label}
          aria-labelledby={label ? undefined : buttonId}
          onKeyDown={onKeyDown}
          className={cn(
            "absolute z-40 flex min-w-44 flex-col gap-1 rounded-md border border-(--color-border) bg-(--color-surface) p-1",
            align === "end" ? "right-0" : "left-0",
            placement === "below" ? "top-full mt-1" : "bottom-full mb-1",
          )}
        >
          {items.map((item) =>
            item.kind === "link" ? (
              <Link
                key={item.label}
                role="menuitem"
                tabIndex={-1}
                to={item.to}
                className={itemClass}
                onClick={() => {
                  item.onSelect?.();
                  close(true);
                }}
              >
                {item.icon}
                {item.label}
              </Link>
            ) : (
              <button
                key={item.label}
                type="button"
                role={item.kind === "radio" ? "menuitemradio" : "menuitem"}
                aria-checked={item.kind === "radio" ? item.checked : undefined}
                tabIndex={-1}
                className={itemClass}
                onClick={() => {
                  item.onSelect();
                  close(true);
                }}
              >
                {item.kind === "radio" ? (
                  <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className={item.checked ? "text-(--color-primary)" : "invisible"}>
                    <path d="M5 12l5 5L20 7" />
                  </svg>
                ) : (
                  item.icon
                )}
                {item.label}
              </button>
            ),
          )}
        </div>
      ) : null}
    </div>
  );
}
