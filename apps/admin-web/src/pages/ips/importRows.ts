import type { Schemas } from "../../api/client";
import type { MessageKey } from "../../i18n";
import { parseCsv } from "../../lib/csv";
import { IP_TYPES } from "./shared";

type IpCreate = Schemas["IpCreate"];

/** The columns of an import, in the order they are read when there is no header line. */
export const IMPORT_COLUMNS = ["address", "label", "country", "region", "city", "asn", "isp", "ip_type", "note"] as const;
type ColumnName = (typeof IMPORT_COLUMNS)[number];

export const MAX_IMPORT_ROWS = 1000;

export type ParsedRow = {
  /** One-based line of the text. */
  line: number;
  address: string;
  /** What to send, when the row could be read. */
  item?: IpCreate;
  /** Why the row could not be read. */
  problem?: { key: MessageKey; params?: Record<string, string> };
};

export type ParsedImport = {
  rows: ParsedRow[];
  /** A problem with the text as a whole, such as a column that is not known. */
  problem?: { key: MessageKey; params?: Record<string, string> };
};

function isColumn(name: string): name is ColumnName {
  return (IMPORT_COLUMNS as readonly string[]).includes(name);
}

/**
 * Reads pasted or uploaded text as IP resources, one per line. A first line
 * that starts with "address" names the columns, in any order; without one
 * the columns are in the order of IMPORT_COLUMNS. Only the form of each row
 * is checked here: whether an address is valid or already there is for the
 * server's pre-check to say.
 */
export function parseIpImport(text: string): ParsedImport {
  const lines = parseCsv(text);
  if (lines.length === 0) return { rows: [] };

  let columns: readonly string[] = IMPORT_COLUMNS;
  let data = lines;
  if (lines[0]!.cells[0]!.toLowerCase() === "address") {
    columns = lines[0]!.cells.map((c) => c.toLowerCase());
    const unknown = columns.find((c) => !isColumn(c));
    if (unknown !== undefined) return { rows: [], problem: { key: "ipImport.problem.column", params: { name: unknown || "—" } } };
    data = lines.slice(1);
  }
  if (data.length > MAX_IMPORT_ROWS) return { rows: [], problem: { key: "ipImport.problem.tooMany", params: { max: String(MAX_IMPORT_ROWS) } } };

  const rows = data.map(({ line, cells }): ParsedRow => {
    const value = (name: ColumnName) => cells[columns.indexOf(name)] ?? "";
    const address = value("address");
    const fail = (key: MessageKey): ParsedRow => ({ line, address, problem: { key } });
    if (cells.length > columns.length) return fail("ipImport.problem.cells");
    if (address === "") return fail("ipImport.problem.address");
    const asn = value("asn");
    if (asn !== "" && !(/^\d{1,10}$/.test(asn) && Number(asn) <= 4294967295)) return fail("ips.asn.invalid");
    const type = value("ip_type").toLowerCase();
    if (type !== "" && !(IP_TYPES as string[]).includes(type)) return fail("ipImport.problem.type");
    const country = value("country");
    if (country !== "" && !/^[A-Za-z]{2}$/.test(country)) return fail("ips.country.invalid");

    const item: IpCreate = { address };
    if (value("label")) item.label = value("label");
    if (country) item.country = country.toUpperCase();
    if (value("region")) item.region = value("region");
    if (value("city")) item.city = value("city");
    if (asn) item.asn = Number(asn);
    if (value("isp")) item.isp = value("isp");
    if (type) item.ip_type = type as IpCreate["ip_type"];
    if (value("note")) item.note = value("note");
    return { line, address, item };
  });
  return { rows };
}
