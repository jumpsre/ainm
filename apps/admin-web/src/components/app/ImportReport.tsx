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
    { key: "line", header: t("import.line"), cell: (r) => r.line, numeric: true },
    { key: "summary", header: t("import.row"), cell: (r) => <span className="font-mono text-xs break-all">{r.summary || "—"}</span> },
    {
      key: "result",
      header: t("import.result"),
      cell: (r) =>
        r.ok ? (
          <Badge tone="success">{okLabel}</Badge>
        ) : (
          <span className="flex flex-wrap items-center gap-2">
            <Badge tone="danger">{t("import.rejected")}</Badge>
            <span>{r.error}</span>
          </span>
        ),
    },
  ];
  return <Table caption={caption} columns={columns} rows={rows} rowKey={(r) => String(r.line)} />;
}
