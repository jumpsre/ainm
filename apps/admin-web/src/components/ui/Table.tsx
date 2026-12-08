import type { ReactNode } from "react";
import { useT } from "../../i18n";
import { Button } from "./Button";
import { cn } from "./cn";

export type Column<Row> = {
  key: string;
  header: string;
  cell: (row: Row) => ReactNode;
  /** Shown from this width up; narrower screens drop the column. */
  from?: "md" | "lg";
  numeric?: boolean;
  /** Kept on one line: statuses, types, dates, numbers and actions. Names and long text wrap. */
  nowrap?: boolean;
};

const fromClass = { md: "hidden md:table-cell", lg: "hidden lg:table-cell" } as const;

/** A data table. On narrow screens it scrolls sideways inside its own box. */
export function Table<Row>({
  columns,
  rows,
  rowKey,
  caption,
}: {
  columns: Array<Column<Row>>;
  rows: Row[];
  rowKey: (row: Row) => string;
  caption: string;
}) {
  return (
    // A box that may scroll sideways is reachable from the keyboard, to scroll it with the arrow keys.
    <div role="region" aria-label={caption} tabIndex={0} className="overflow-x-auto rounded-md border border-(--color-border) bg-(--color-surface)">
      <table className="w-full border-collapse text-sm">
        <caption className="sr-only">{caption}</caption>
        <thead>
          <tr className="bg-(--color-surface-2) text-left text-xs text-(--color-fg-muted)">
            {columns.map((c) => (
              <th key={c.key} scope="col" className={cn("px-4 py-3 font-semibold whitespace-nowrap", c.from && fromClass[c.from])}>
                {c.header}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={rowKey(row)} className="border-t border-(--color-border)">
              {columns.map((c) => (
                <td key={c.key} className={cn("px-4 py-3", c.numeric && "tabular-nums", c.nowrap && "whitespace-nowrap", c.from && fromClass[c.from])}>
                  {c.cell(row)}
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
