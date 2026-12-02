export type DiffRow = {
  field: string;
  before: string;
  after: string;
  changed: boolean;
};

/**
 * A value of an audit record as text. It is only ever shown as text: what
 * an attacker managed to put into a name or a note is displayed, never
 * interpreted.
 */
export function valueText(value: unknown): string {
  if (value === undefined) return "";
  return typeof value === "string" ? value : JSON.stringify(value);
}

/** The fields of the state before and after a change, side by side, in a stable order. */
export function diffRows(before: Record<string, unknown> | null | undefined, after: Record<string, unknown> | null | undefined): DiffRow[] {
  const fields = [...new Set([...Object.keys(before ?? {}), ...Object.keys(after ?? {})])].sort();
  return fields.map((field) => {
    const b = valueText(before?.[field]);
    const a = valueText(after?.[field]);
    const present = (side: Record<string, unknown> | null | undefined) => side !== null && side !== undefined && field in side;
    return { field, before: b, after: a, changed: b !== a || present(before) !== present(after) };
  });
}
