export type CsvRow = {
  /** One-based line the row starts on. */
  line: number;
  cells: string[];
};

/**
 * Splits comma-separated text into rows of cells. A cell may be quoted to
 * hold commas, line breaks or doubled quotes. Empty lines are left out.
 */
export function parseCsv(text: string): CsvRow[] {
  const rows: CsvRow[] = [];
  let cells: string[] = [];
  let cell = "";
  let quoted = false;
  let wasQuoted = false;
  let line = 1;
  let rowLine = 1;
  const endRow = () => {
    cells.push(wasQuoted ? cell : cell.trim());
    if (cells.some((c) => c !== "")) rows.push({ line: rowLine, cells });
    cells = [];
    cell = "";
    wasQuoted = false;
  };
  // A file saved by a spreadsheet may start with a byte-order mark.
  const source = text.charCodeAt(0) === 0xfeff ? text.slice(1) : text;
  for (let i = 0; i < source.length; i++) {
    const ch = source[i]!;
    if (quoted) {
      if (ch === '"' && source[i + 1] === '"') {
        cell += '"';
        i++;
      } else if (ch === '"') {
        quoted = false;
      } else {
        if (ch === "\n") line++;
        cell += ch;
      }
    } else if (ch === '"' && cell.trim() === "") {
      quoted = true;
      wasQuoted = true;
      cell = "";
    } else if (ch === ",") {
      cells.push(wasQuoted ? cell : cell.trim());
      cell = "";
      wasQuoted = false;
    } else if (ch === "\n") {
      endRow();
      line++;
      rowLine = line;
    } else if (ch !== "\r") {
      cell += ch;
    }
  }
  endRow();
  return rows;
}
