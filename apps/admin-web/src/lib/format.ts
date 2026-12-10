import type { Lang } from "../i18n";

const locales: Record<Lang, string> = { en: "en-US", zh: "zh-CN" };

/**
 * A date and time for the reader's language, or a dash when there is none.
 * Logs ask for `precise`, to the second: entries a few seconds apart must be
 * told apart and put in order.
 */
export function formatDateTime(lang: Lang, iso: string | null | undefined, precise = false): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "—";
  return new Intl.DateTimeFormat(locales[lang], { dateStyle: "medium", timeStyle: precise ? "medium" : "short" }).format(d);
}

/**
 * A moment in a log list, to the second, without the year when it is the
 * current one ("Dec 9, 11:52:40 AM"); an earlier year is written out.
 */
export function formatLogTime(lang: Lang, iso: string | null | undefined, now = new Date()): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "—";
  if (d.getFullYear() !== now.getFullYear()) return formatDateTime(lang, iso, true);
  return new Intl.DateTimeFormat(locales[lang], { month: "short", day: "numeric", hour: "numeric", minute: "2-digit", second: "2-digit" }).format(d);
}

const SYSTEMS: Record<string, string> = { darwin: "macOS", macos: "macOS", windows: "Windows", linux: "Linux" };

/** An operating system as people write it ("darwin" and "macos" are macOS); others as reported. */
export function systemName(os: string | null | undefined): string {
  if (!os) return "";
  return SYSTEMS[os.toLowerCase()] ?? os;
}

/**
 * A day, for fields the admin sets as a date (expiry). Shown in UTC, the
 * way the date input reads and writes them, so list, detail and form agree
 * wherever the admin is.
 */
export function formatDate(lang: Lang, iso: string | null | undefined): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "—";
  return new Intl.DateTimeFormat(locales[lang], { dateStyle: "medium", timeZone: "UTC" }).format(d);
}

const UNITS = ["B", "KB", "MB", "GB", "TB"];

/** A byte count with a binary unit, such as "1.5 GB". */
export function formatBytes(bytes: number | null | undefined): string {
  if (bytes === null || bytes === undefined) return "—";
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < UNITS.length - 1) {
    value /= 1024;
    unit++;
  }
  return `${unit === 0 ? value : value.toFixed(1)} ${UNITS[unit]}`;
}

/** The value of a date input ("2027-06-30") as the end of that day in UTC, or null when empty. */
export function dateInputToIso(value: string): string | null {
  return value ? `${value}T23:59:59Z` : null;
}

/** An ISO time as the value of a date input. */
export function isoToDateInput(iso: string | null | undefined): string {
  return iso ? iso.slice(0, 10) : "";
}

/**
 * The expiry to save for a date input. A date the admin did not touch is
 * sent back exactly as the server had it, not moved to the end of its day.
 */
export function expiryToSend(input: string, original?: string | null): string | null {
  return original !== undefined && input === isoToDateInput(original) ? original : dateInputToIso(input);
}

const GIB = 1024 ** 3;

/** The largest quota the form accepts: far beyond any real one, and exact as a number. */
export const MAX_QUOTA_GIB = 1_000_000;

/** A quota typed in GB as bytes. Null for anything but a plain decimal number in range. */
export function gibToBytes(value: string): number | null {
  const text = value.trim();
  if (!/^\d+(\.\d+)?$/.test(text)) return null;
  const n = Number(text);
  return n <= MAX_QUOTA_GIB ? Math.round(n * GIB) : null;
}

export function bytesToGib(bytes: number | null | undefined): string {
  return bytes === null || bytes === undefined ? "" : String(Math.round((bytes / GIB) * 100) / 100);
}
