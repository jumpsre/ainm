import { useId } from "react";
import { Button, Menu, type MenuItem } from "../ui";
import { useT } from "../../i18n";
import { Icon } from "../../layout/icons";

export type RowAction = {
  /** What the button shows. */
  label: string;
  /** The accessible name: the label and what it acts on. It contains the label. */
  name: string;
  /** Hard to undo: deleting, reclaiming, unbinding, disabling, signing out. */
  danger?: boolean;
  /** Why it cannot be used. */
  disabledReason?: string;
  /** Inert for a moment, while something is under way. */
  disabled?: boolean;
  onSelect: () => void;
};

/** Hard-to-undo actions go last, after a line. */
function menuItems(actions: RowAction[]): MenuItem[] {
  const item = (a: RowAction): MenuItem => ({ kind: "action", label: a.label, name: a.name, danger: a.danger, disabledReason: a.disabledReason, disabled: a.disabled, onSelect: a.onSelect });
  const safe = actions.filter((a) => !a.danger).map(item);
  const danger = actions.filter((a) => a.danger).map(item);
  return safe.length > 0 && danger.length > 0 ? [...safe, { kind: "separator" }, ...danger] : [...safe, ...danger];
}

/**
 * The actions of one table row (docs/design/10-ui-ux.md 4.2.1). From the md
 * width up: up to two side by side; with more, the first one and a "More"
 * menu. Below it, on a phone, all of them in one "Actions" menu behind a
 * 44px icon button.
 */
export function RowActions({ actions, subject, layout = "row" }: { actions: RowAction[]; subject: string; layout?: "row" | "card" }) {
  const t = useT();
  const inline = actions.length <= 2 ? actions : actions.slice(0, 1);
  const rest = actions.length <= 2 ? [] : actions.slice(1);
  if (layout === "card") {
    // On a phone's card (docs/design/10-ui-ux.md 4.5): the same as a wide row, at 44px for touch, at every width.
    return (
      <div className="flex flex-wrap items-center justify-end gap-2">
        {inline.map((a) => (
          <Button key={a.name} variant={a.danger ? "danger-quiet" : "secondary"} disabled={a.disabled} disabledReason={a.disabledReason} aria-label={a.name} onClick={a.onSelect}>
            {a.label}
          </Button>
        ))}
        {rest.length > 0 ? (
          <Menu
            label={t("common.more.of", { subject })}
            trigger={
              <>
                <Icon name="more" size={16} />
                {t("common.more")}
              </>
            }
            items={menuItems(rest)}
          />
        ) : null}
      </div>
    );
  }
  return (
    <div className="flex items-center gap-2">
      {/* From the md width up. A wrapper hides them: a button's own display would win over "hidden". */}
      <div className="hidden items-center gap-2 md:flex">
        {inline.map((a) => (
          <Button key={a.name} size="table" variant={a.danger ? "danger-quiet" : "secondary"} disabled={a.disabled} disabledReason={a.disabledReason} aria-label={a.name} onClick={a.onSelect}>
            {a.label}
          </Button>
        ))}
        {rest.length > 0 ? (
          <Menu
            size="table"
            label={t("common.more.of", { subject })}
            trigger={
              <>
                <Icon name="more" size={16} />
                {t("common.more")}
              </>
            }
            items={menuItems(rest)}
          />
        ) : null}
      </div>
      {/* On a phone the button is only the icon, to leave the row's width to its content. Its name says what it is. */}
      <Menu className="md:hidden" size="icon" label={t("common.actions.of", { subject })} trigger={<Icon name="more" />} items={menuItems(actions)} />
    </div>
  );
}

/**
 * In place of the actions of a record that comes from a 3x-ui panel: it is
 * changed there, not here. The row says "Read-only"; why, and where to change
 * it, is its description and tooltip, and the page says it once above.
 */
export function SyncedNote() {
  const t = useT();
  const id = useId();
  return (
    <span className="inline-flex items-center gap-1 text-xs text-(--color-fg-muted)" title={t("common.syncedNote")}>
      <Icon name="lock" size={14} />
      <span aria-describedby={id}>{t("common.readOnly")}</span>
      <span id={id} className="sr-only">
        {t("common.syncedNote")}
      </span>
    </span>
  );
}
