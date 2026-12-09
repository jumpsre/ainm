import type { ReactNode } from "react";
import { useT } from "../../i18n";
import { Button } from "./Button";
import { cn } from "./cn";

/**
 * What a column holds, which sets how it looks on every page
 * (docs/design/10-ui-ux.md 4.2.1):
 * - primary: the record's own name. Bold; breaks anywhere rather than widen the table.
 * - id: an address, a port or a short ID, in a monospaced face.
 * - count: a number, right-aligned.
 * - status, datetime: a badge or a time. One line from the md width up; on a phone they may wrap.
 * - actions: the row's buttons, on one line.
 */
export type ColumnKind = "primary" | "id" | "count" | "status" | "datetime" | "actions";

export type Column<Row> = {
  key: string;
  header: string;
  cell: (row: Row) => ReactNode;
  kind?: ColumnKind;
  /** Shown from this width up; narrower screens drop the column. */
  from?: "md" | "lg";
  /** Kept on one line at every width. */
  nowrap?: boolean;
};

const fromClass = { md: "hidden md:table-cell", lg: "hidden lg:table-cell" } as const;

const kindClass: Record<ColumnKind, string> = {
  primary: "font-semibold wrap-anywhere md:min-w-44",
  id: "font-mono wrap-anywhere",
  count: "text-right tabular-nums whitespace-nowrap",
  status: "md:whitespace-nowrap",
  datetime: "md:whitespace-nowrap",
  actions: "whitespace-nowrap",
};

/** Nothing to show reads as a dash, never as an empty cell. A row with no action has nothing there, not a dash. */
function filled(value: ReactNode, kind?: ColumnKind): ReactNode {
  return kind !== "actions" && (value === null || value === undefined || value === "") ? "—" : value;
}

/** A data table. On narrow screens it scrolls sideways inside its own box. */
export function Table<Row>({
  columns,
  rows,
  rowKey,
  caption,
  title,
}: {
  columns: Array<Column<Row>>;
  rows: Row[];
  rowKey: (row: Row) => string;
  /** The table's name for screen readers. */
  caption: string;
  /** A heading shown above the table, inside its box, when the table is a section of the page. */
  title?: string;
}) {
  const withActions = columns.some((c) => c.kind === "actions");
  return (
    // A box that may scroll sideways is reachable from the keyboard, to scroll it with the arrow keys.
    <div role="region" aria-label={caption} tabIndex={0} className="overflow-x-auto rounded-md border border-(--color-border) bg-(--color-surface)">
      {title ? <h2 className="m-0 border-b border-(--color-border) px-4 py-3 text-md font-semibold">{title}</h2> : null}
      <table className="w-full border-collapse text-sm">
        <caption className="sr-only">{caption}</caption>
        <thead>
          <tr className="bg-(--color-surface-2) text-left text-xs text-(--color-fg-muted)">
            {columns.map((c) => (
              <th key={c.key} scope="col" className={cn("px-2 py-3 font-semibold whitespace-nowrap md:px-4", c.kind === "count" && "text-right", c.from && fromClass[c.from])}>
                {c.header}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={rowKey(row)} className={cn("border-t border-(--color-border)", withActions && "md:h-14")}>
              {columns.map((c) => (
                <td key={c.key} className={cn("px-2 py-3 md:px-4", c.kind && kindClass[c.kind], c.nowrap && "whitespace-nowrap", c.from && fromClass[c.from])}>
                  {filled(c.cell(row), c.kind)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** Cursor paging: the API says whether there is more, not how many pages. */
export function Pagination({
  hasPrevious,
  hasNext,
  onPrevious,
  onNext,
}: {
  hasPrevious: boolean;
  hasNext: boolean;
  onPrevious: () => void;
  onNext: () => void;
}) {
  const t = useT();
  return (
    <nav aria-label={t("common.pagination")} className="flex justify-end gap-2">
      <Button onClick={onPrevious} disabled={!hasPrevious}>
        {t("common.previous")}
      </Button>
      <Button onClick={onNext} disabled={!hasNext}>
        {t("common.next")}
      </Button>
    </nav>
  );
}
