import { useState } from "react";
import { api, type Schemas } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { ImportReport, type ReportRow } from "../../components/app/ImportReport";
import { Button, Dialog, TextAreaField } from "../../components/ui";
import { useT } from "../../i18n";

type Report = Schemas["ImportReport"];
const MAX_LINKS = 500;
const MAX_LINK_LENGTH = 4096;

type Entry = { line: number; link: string };

/** The links of the text, one per non-empty line, with the line each is on. */
function entriesOf(text: string): Entry[] {
  return text
    .split("\n")
    .map((link, i) => ({ line: i + 1, link: link.trim() }))
    .filter((e) => e.link !== "");
}

/**
 * Imports nodes from share links in three steps: paste, read the pre-check
 * of each link, confirm. A link holds a secret, so the report shows only
 * the server's description of each one, never the link itself.
 */
export function LinkImportDialog({ open, onClose, onImported }: { open: boolean; onClose: () => void; onImported: () => Promise<unknown> }) {
  const t = useT();
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [checked, setChecked] = useState<{ entries: Entry[]; rows: ReportRow[] } | null>(null);
  const [done, setDone] = useState<{ rows: ReportRow[]; accepted: number } | null>(null);
  const [wasOpen, setWasOpen] = useState(open);
  if (open !== wasOpen) {
    setWasOpen(open);
    // The pasted links hold secrets: they do not outlive the dialog.
    setText("");
    setError("");
    setChecked(null);
    setDone(null);
  }

  const entries = entriesOf(text);
  const tooMany = entries.length > MAX_LINKS;
  const tooLong = entries.some((e) => e.link.length > MAX_LINK_LENGTH);

  const send = async (list: Entry[], dryRun: boolean): Promise<ReportRow[]> => {
    const report = await api.post<Report>("/nodes/import/links", { links: list.map((e) => e.link) }, { query: { dry_run: dryRun } });
    const answers = new Map(report.rows.map((r) => [r.index, r]));
    return list.map((e, i) => {
      const answer = answers.get(i);
      return answer ? { line: e.line, summary: answer.summary ?? "", ok: answer.ok, error: answer.error } : { line: e.line, summary: "", ok: false, error: t("import.notSent") };
    });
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
  const check = () => attempt(async () => setChecked({ entries, rows: await send(entries, true) }));
  const confirm = () =>
    attempt(async () => {
      if (!checked) return;
      const passed = new Set(checked.rows.filter((r) => r.ok).map((r) => r.line));
      const rows = await send(
        checked.entries.filter((e) => passed.has(e.line)),
        false,
      );
      const answers = new Map(rows.map((r) => [r.line, r]));
      setDone({ rows: checked.rows.map((r) => answers.get(r.line) ?? r), accepted: rows.filter((r) => r.ok).length });
      await onImported();
    });

  const alert = error ? (
    <p role="alert" className="m-0 text-sm text-(--color-danger)">
      {error}
    </p>
  ) : null;
  const passing = checked?.rows.filter((r) => r.ok).length ?? 0;

  return (
    <Dialog
      open={open}
      title={t("linkImport.title")}
      // Not while a request is under way: its report must not arrive at a closed dialog.
      onClose={busy ? () => undefined : onClose}
      footer={
        done ? (
          <Button variant="primary" onClick={onClose}>
            {t("common.done")}
          </Button>
        ) : checked ? (
          <>
            <Button disabled={busy} onClick={() => setChecked(null)}>
              {t("ipImport.edit")}
            </Button>
            <Button variant="primary" disabled={busy || passing === 0} onClick={() => void confirm()}>
              {t("linkImport.confirm", { count: passing })}
            </Button>
          </>
        ) : (
          <>
            <Button disabled={busy} onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" disabled={busy || entries.length === 0 || tooMany || tooLong} onClick={() => void check()}>
              {t("ipImport.check")}
            </Button>
          </>
        )
      }
    >
      {done ? (
        <>
          <p role="status" className="m-0 text-sm">
            {t("linkImport.done.summary", { accepted: done.accepted, rejected: done.rows.length - done.accepted })}
          </p>
          <ImportReport caption={t("linkImport.title")} rows={done.rows} okLabel={t("import.imported")} />
        </>
      ) : checked ? (
        <>
          <p role="status" className="m-0 text-sm">
            {t("ipImport.check.summary", { accepted: passing, rejected: checked.rows.length - passing })}
          </p>
          <p className="m-0 text-sm text-(--color-fg-muted)">{t("ipImport.check.nothingStored")}</p>
          <ImportReport caption={t("ipImport.check.title")} rows={checked.rows} okLabel={t("import.willImport")} />
        </>
      ) : (
        <>
          <p className="m-0 text-sm">{t("linkImport.body")}</p>
          <TextAreaField
            label={t("linkImport.links")}
            rows={6}
            value={text}
            onChange={(e) => setText(e.target.value)}
            spellCheck={false}
            autoComplete="off"
            error={tooMany ? t("linkImport.tooMany", { max: MAX_LINKS }) : tooLong ? t("linkImport.tooLong") : undefined}
          />
        </>
      )}
      {alert}
    </Dialog>
  );
}
