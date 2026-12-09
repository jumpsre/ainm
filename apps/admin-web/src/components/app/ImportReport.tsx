import { useT } from "../../i18n";
import { Badge, Table, type Column } from "../ui";

export type ReportRow = {
  /** One-based line of what the admin entered. */
  line: number;
  /** What the row is. Never a secret. */
  summary: string;
  ok: boolean;
  error?: string;
};

/** What an import did, or would do, with each row. */
export function ImportReport({ caption, rows, okLabel }: { caption: string; rows: ReportRow[]; okLabel: string }) {
  const t = useT();
  const columns: Array<Column<ReportRow>> = [
    { key: "line", header: t("import.line"), kind: "count", cell: (r) => r.line },
    { key: "summary", header: t("import.row"), kind: "id", cell: (r) => (r.summary ? <span className="text-xs">{r.summary}</span> : null), from: "md" },
    {
      key: "result",
      header: t("import.result"),
      cell: (r) =>
        r.ok ? (
          <Badge tone="success">{okLabel}</Badge>
        ) : (
          <span className="flex flex-wrap items-center gap-2">
            <Badge tone="danger">{t("import.rejected")}</Badge>
            <span className="wrap-anywhere">{r.error}</span>
          </span>
        ),
    },
  ];
  return <Table caption={caption} columns={columns} rows={rows} rowKey={(r) => String(r.line)} />;
}
