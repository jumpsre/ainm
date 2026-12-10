import type { ReactNode } from "react";
import { Icon } from "../../layout/icons";

/*
 * Lists on a phone (docs/design/10-ui-ux.md 4.5): a card per record, or for
 * logs one compact row per entry. Below 768px a page renders these instead
 * of its table, never both.
 */

/** A list of cards, named like the table it stands in for. */
export function CardList<Row>({ caption, rows, rowKey, render }: { caption: string; rows: Row[]; rowKey: (row: Row) => string; render: (row: Row) => ReactNode }) {
  return (
    <ul aria-label={caption} className="m-0 flex list-none flex-col gap-3 p-0">
      {rows.map((row) => (
        <li key={rowKey(row)}>{render(row)}</li>
      ))}
    </ul>
  );
}

/**
 * One record on a phone: its name and state on the first line, up to two
 * lines of detail under it, then its actions at the bottom right, with
 * `aside` (such as who holds it) on their left.
 */
export function ListCard({ title, badge, detail, meta, note, aside, actions }: { title: ReactNode; badge?: ReactNode; detail?: ReactNode; meta?: ReactNode; note?: ReactNode; aside?: ReactNode; actions?: ReactNode }) {
  return (
    <article className="flex flex-col gap-2 rounded-md border border-(--color-border) bg-(--color-surface) p-4">
      <div className="flex items-start gap-2">
        <div className="min-w-0 flex-1 font-semibold wrap-anywhere">{title}</div>
        {badge ? <div className="shrink-0">{badge}</div> : null}
      </div>
      {detail ? <div className="text-sm wrap-anywhere text-(--color-fg-muted)">{detail}</div> : null}
      {meta ? <div className="text-xs wrap-anywhere text-(--color-fg-muted)">{meta}</div> : null}
      {note ? <div className="flex flex-col gap-1 rounded-sm bg-(--color-surface-2) p-2 text-xs">{note}</div> : null}
      {aside || actions ? (
        <div className="flex items-center justify-between gap-2 pt-1">
          <div className="min-w-0 text-sm wrap-anywhere text-(--color-fg-muted)">{aside}</div>
          {actions}
        </div>
      ) : null}
    </article>
  );
}

/** Log entries on a phone: compact rows in one box, without buttons. */
export function LogList<Row>({ caption, rows, rowKey, render }: { caption: string; rows: Row[]; rowKey: (row: Row) => string; render: (row: Row) => ReactNode }) {
  return (
    <ul aria-label={caption} className="m-0 flex list-none flex-col rounded-md border border-(--color-border) bg-(--color-surface) p-0">
      {rows.map((row) => (
        <li key={rowKey(row)} className="border-t border-(--color-border) first:border-t-0">
          {render(row)}
        </li>
      ))}
    </ul>
  );
}

/**
 * One log entry: what happened and its result, then up to two lines of
 * detail. With `onOpen` the whole row is one button that opens the entry,
 * and holds nothing else that can be clicked. Its name is what it shows,
 * after `opens` (such as "Details"), which only screen readers hear.
 */
export function LogRow({ title, badge, detail, meta, extra, onOpen, opens }: { title: ReactNode; badge?: ReactNode; detail?: ReactNode; meta?: ReactNode; extra?: ReactNode; onOpen?: () => void; opens?: string }) {
  const body = (
    <span className="flex min-w-0 flex-1 flex-col gap-1">
      <span className="flex items-start gap-2">
        <span className="min-w-0 flex-1 font-semibold wrap-anywhere">{title}</span>
        {badge}
      </span>
      {detail ? <span className="text-xs wrap-anywhere text-(--color-fg-muted)">{detail}</span> : null}
      {meta ? <span className="text-xs wrap-anywhere text-(--color-fg-muted)">{meta}</span> : null}
      {extra}
    </span>
  );
  if (!onOpen) return <div className="flex px-4 py-3">{body}</div>;
  return (
    <button type="button" onClick={onOpen} className="flex w-full cursor-pointer items-center gap-2 border-0 bg-transparent px-4 py-3 text-left text-sm text-(--color-fg)">
      {opens ? <span className="sr-only">{opens}: </span> : null}
      {body}
      <span className="flex shrink-0 text-(--color-fg-muted)">
        <Icon name="chevronRight" size={16} />
      </span>
    </button>
  );
}
