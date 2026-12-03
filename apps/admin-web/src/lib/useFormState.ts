import { useState } from "react";

/**
 * The fields of a form in a dialog. They are filled from `source` each time
 * the dialog opens; `base` is what they were filled from, which an edit is
 * saved against. `fill` loads other values, such as the latest from the
 * server after someone else saved first. When the dialog closes the fields
 * are emptied, so nothing typed into it (a token, say) stays in memory.
 */
export function useFormState<Source, Fields>(open: boolean, source: Source | undefined, toFields: (source: Source | undefined) => Fields) {
  const [form, setForm] = useState(() => toFields(source));
  const [base, setBase] = useState(source);
  const [wasOpen, setWasOpen] = useState(open);
  const fill = (from: Source | undefined) => {
    setForm(toFields(from));
    setBase(from);
  };
  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) fill(source);
    else fill(undefined);
  }
  const set = <Key extends keyof Fields>(key: Key, value: Fields[Key]) => setForm((current) => ({ ...current, [key]: value }));
  return { form, setForm, set, base, fill };
}
