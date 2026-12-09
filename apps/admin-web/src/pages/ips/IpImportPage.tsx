import { useQueryClient } from "@tanstack/react-query";
import { useId, useRef, useState } from "react";
import { api, type Schemas } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { useCan } from "../../auth/store";
import { ImportReport, type ReportRow } from "../../components/app/ImportReport";
import { PageHeader } from "../../components/app/PageHeader";
import { Button, Card, ForbiddenState, SelectField, TextAreaField } from "../../components/ui";
import { useT, type Translate } from "../../i18n";
import { Icon } from "../../layout/icons";
import { useNodes } from "../../lib/useNodes";
import { IMPORT_COLUMNS, parseIpImport, type ParsedRow } from "./importRows";

type Report = Schemas["ImportReport"];

const MAX_FILE_BYTES = 1024 * 1024;

/** The rows of a report in the order the admin entered them: those the server answered for, and those never sent. */
function reportRows(t: Translate, parsed: ParsedRow[], sent: ParsedRow[], report: Report): ReportRow[] {
  const answers = new Map(report.rows.map((r) => [sent[r.index]?.line, r]));
  return parsed.map((row) => {
    if (row.problem) return { line: row.line, summary: row.address, ok: false, error: t(row.problem.key, row.problem.params) };
    const answer = answers.get(row.line);
    if (!answer) return { line: row.line, summary: row.address, ok: false, error: t("import.notSent") };
    return { line: row.line, summary: answer.summary || row.address, ok: answer.ok, error: answer.error };
  });
}

/**
 * Imports many IP resources in three steps: enter the rows, read the
 * pre-check of each row, then confirm. Nothing is stored before the
 * confirmation, and only rows that passed the pre-check are sent then.
 */
export function IpImportPage() {
  const t = useT();
  const queryClient = useQueryClient();
  const canWrite = useCan("ip:write");
  const nodes = useNodes(useCan("node:read")).data ?? [];
  const fileId = useId();
  const fileInput = useRef<HTMLInputElement>(null);
  const [fileName, setFileName] = useState("");
  const [text, setText] = useState("");
  const [nodeId, setNodeId] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  /** The pre-check, with the rows it was made for. */
  const [checked, setChecked] = useState<{ parsed: ParsedRow[]; rows: ReportRow[] } | null>(null);
  const [done, setDone] = useState<{ rows: ReportRow[]; accepted: number } | null>(null);

  if (!canWrite) return <ForbiddenState />;

  const parsed = parseIpImport(text);
  const readable = parsed.rows.filter((r) => r.item);
  const withNode = (rows: ParsedRow[]) => rows.map((r) => (nodeId ? { ...r.item!, node_id: nodeId } : r.item!));

  const send = async (rows: ParsedRow[], dryRun: boolean): Promise<Report> => {
    if (rows.length === 0) return { dry_run: dryRun, total: 0, accepted: 0, rejected: 0, rows: [] };
    return api.post<Report>("/ips/import", { items: withNode(rows) }, { query: { dry_run: dryRun } });
  };
  const attempt = async (action: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await action();
    } catch (e) {
      setError(errorMessage(t, e));
    } finally {
      setBusy(false);
    }
  };

  const check = () =>
    attempt(async () => {
      const report = await send(readable, true);
      setChecked({ parsed: parsed.rows, rows: reportRows(t, parsed.rows, readable, report) });
    });
  const confirm = () =>
    attempt(async () => {
      if (!checked) return;
      const passed = new Set(checked.rows.filter((r) => r.ok).map((r) => r.line));
      const toSend = checked.parsed.filter((r) => passed.has(r.line));
      const report = await send(toSend, false);
      // Rows the pre-check turned down keep its reason; the others get the import's answer.
      const answers = new Map(reportRows(t, toSend, toSend, report).map((r) => [r.line, r]));
      setDone({ rows: checked.rows.map((r) => answers.get(r.line) ?? r), accepted: report.accepted });
      await queryClient.invalidateQueries();
    });
  /** Forgets the chosen file. What it put in the box stays there, to be edited or cleared by hand. */
  const clearFile = () => {
    setFileName("");
    if (fileInput.current) fileInput.current.value = "";
  };
  const upload = async (file: File | undefined) => {
    if (!file) return;
    if (file.size > MAX_FILE_BYTES) {
      setError(t("ipImport.problem.fileSize"));
      // The name of an earlier file would say that one is chosen.
      clearFile();
      return;
    }
    setError("");
    setFileName(file.name);
    setText(await file.text());
    // Ready for the next choice, the same file again included: its name stays shown from here.
    if (fileInput.current) fileInput.current.value = "";
  };

  const back = { to: "/ips", label: t("ipImport.back") };
  const alert = error ? (
    <p role="alert" className="m-0 text-sm text-(--color-danger)">
      {error}
    </p>
  ) : null;

  if (done) {
    return (
      <div className="flex flex-col gap-4">
        <PageHeader title={t("ipImport.done.title")} back={back} />
        <p role="status" className="m-0 text-sm">
          {t("ipImport.done.summary", { accepted: done.accepted, rejected: done.rows.length - done.accepted })}
        </p>
        <ImportReport caption={t("ipImport.done.title")} rows={done.rows} okLabel={t("import.imported")} />
      </div>
    );
  }

  if (checked) {
    const passing = checked.rows.filter((r) => r.ok).length;
    return (
      <div className="flex flex-col gap-4">
        <PageHeader title={t("ipImport.check.title")} back={back} />
        <p role="status" className="m-0 text-sm">
          {t("ipImport.check.summary", { accepted: passing, rejected: checked.rows.length - passing })}
        </p>
        <p className="m-0 text-sm text-(--color-fg-muted)">{t("ipImport.check.nothingStored")}</p>
        <ImportReport caption={t("ipImport.check.title")} rows={checked.rows} okLabel={t("import.willImport")} />
        {alert}
        <div className="flex flex-wrap justify-end gap-2">
          <Button disabled={busy} onClick={() => setChecked(null)}>
            {t("ipImport.edit")}
          </Button>
          <Button variant="primary" disabled={busy || passing === 0} onClick={() => void confirm()}>
            {t("ipImport.confirm", { count: passing })}
          </Button>
        </div>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      <PageHeader title={t("ipImport.title")} back={back} />
      <Card className="flex max-w-2xl flex-col gap-4">
        <p className="m-0 text-sm">{t("ipImport.format")}</p>
        <code className="rounded-sm bg-(--color-surface-2) px-3 py-2 font-mono text-xs break-all">{IMPORT_COLUMNS.join(",")}</code>
        <TextAreaField label={t("ipImport.paste")} rows={8} value={text} onChange={(e) => setText(e.target.value)} spellCheck={false} />
        <div className="flex flex-col gap-2">
          <label htmlFor={fileId} className="text-sm font-medium">
            {t("ipImport.upload")}
          </label>
          {/* The browser's own file control speaks the browser's language: it is hidden, and this button opens it. */}
          <input ref={fileInput} id={fileId} type="file" tabIndex={-1} accept=".csv,.txt,text/csv,text/plain" className="sr-only" onChange={(e) => void upload(e.target.files?.[0])} />
          <span className="flex flex-wrap items-center gap-2">
            <Button onClick={() => fileInput.current?.click()}>
              <Icon name="file" size={16} />
              {t("ipImport.file.choose")}
            </Button>
            {fileName ? (
              <>
                <span className="text-sm wrap-anywhere">{fileName}</span>
                <Button variant="ghost" onClick={clearFile} aria-label={t("ipImport.file.clear.of", { name: fileName })}>
                  {t("ipImport.file.clear")}
                </Button>
              </>
            ) : null}
          </span>
        </div>
        {nodes.length > 0 ? (
          <SelectField label={t("ipImport.node")} value={nodeId} onChange={(e) => setNodeId(e.target.value)} hint={t("ipImport.node.hint")}>
            <option value="">{t("ips.node.none")}</option>
            {nodes.map((n) => (
              <option key={n.id} value={n.id}>
                {n.name}
              </option>
            ))}
          </SelectField>
        ) : null}
        {parsed.problem ? (
          <p role="alert" className="m-0 text-sm text-(--color-danger)">
            {t(parsed.problem.key, parsed.problem.params)}
          </p>
        ) : (
          <p className="m-0 text-sm text-(--color-fg-muted)">{t("ipImport.rows", { count: parsed.rows.length })}</p>
        )}
        {alert}
        <div>
          <Button variant="primary" disabled={busy || parsed.rows.length === 0} onClick={() => void check()}>
            {t("ipImport.check")}
          </Button>
        </div>
      </Card>
    </div>
  );
}
