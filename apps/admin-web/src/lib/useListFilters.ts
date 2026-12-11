import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type CompositionEvent } from "react";
import { useLocation, useSearchParams } from "react-router-dom";

export const UUID = /^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$/;

/** How long typing must pause before what was typed applies (docs/plan/M3n-plan.md 2.1). */
export const SETTLE_MS = 300;

/**
 * One filter of a list, as the address holds it:
 * - "choice": one of a fixed set of values, applied when picked;
 * - "id": the ID of something listed by the API (a node, an admin), applied when picked;
 * - "text": typed, applied once typing pauses and only when `valid` (if given) accepts it;
 * - "time": an ISO time with its zone, applied when set.
 * `count: false` leaves it out of the number of filters in force, such as the ends of a custom time range.
 */
export type FilterSpec = { count?: boolean } & (
  | { kind: "choice"; options: readonly string[] }
  | { kind: "id" }
  | { kind: "text"; valid?: (value: string) => boolean }
  | { kind: "time" }
);

/** The history state of an entry these filters wrote, told apart from another visit to the page. */
const ours = (state: unknown) => ({ ...((state as Record<string, unknown> | null) ?? {}), filters: true });

/** The value of a filter as it may apply, or "" when the address holds something it cannot take. */
function accept(spec: FilterSpec, raw: string): string {
  switch (spec.kind) {
    case "choice":
      return spec.options.includes(raw) ? raw : "";
    case "id":
      return UUID.test(raw) ? raw : "";
    case "text": {
      const value = raw.trim();
      return value && (spec.valid?.(value) ?? true) ? value : "";
    }
    case "time":
      return /^\d{4}-\d{2}-\d{2}T/.test(raw) && !Number.isNaN(Date.parse(raw)) ? raw : "";
  }
}

/**
 * The filters of a list page, kept in the address (docs/plan/M3n-plan.md 2.1):
 * a reload, a link and "back" from a detail page keep them. Every write
 * replaces the current history entry. The filters come first, in the order
 * declared, then any other parameter of the page; with none set the address
 * has no "?". What the address holds that a filter cannot take is dropped,
 * except text, which stays in the address and goes back into its box with
 * its error, but does not apply.
 *
 * Text applies once typing pauses, not while an input method composes it;
 * a value that is not valid leaves the last one in force, and says it is
 * wrong only once typing pauses or the box is left.
 */
export function useListFilters<K extends string>(specs: Record<K, FilterSpec>) {
  const [params, setParams] = useSearchParams();
  const location = useLocation();
  const keys = Object.keys(specs) as K[];
  const address = params.toString();

  const read = useCallback(
    (from: URLSearchParams) => Object.fromEntries(keys.map((k) => [k, accept(specs[k], from.get(k) ?? "")])) as Record<K, string>,
    // The specs are declared once per page; their keys are what matters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [keys.join("|")],
  );
  const applied = useMemo(() => read(new URLSearchParams(address)), [read, address]);
  /** What the address keeps: what each filter takes, and text as it is, even when not valid, so it is not dropped silently. */
  const kept = useCallback(
    (from: URLSearchParams) => Object.fromEntries(keys.map((k) => [k, specs[k].kind === "text" ? (from.get(k) ?? "").trim() : accept(specs[k], from.get(k) ?? "")])) as Record<K, string>,
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [keys.join("|")],
  );

  /** The address for these values: the filters in order, then the page's other parameters. */
  const compose = useCallback(
    (values: Record<K, string>, from: URLSearchParams) => {
      const next = new URLSearchParams();
      for (const k of keys) if (values[k]) next.set(k, values[k]);
      from.forEach((value, name) => {
        if (!(keys as string[]).includes(name)) next.append(name, value);
      });
      return next;
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [keys.join("|")],
  );

  // The address as last written, so that writes in one go build on each other.
  const latest = useRef(params);
  useLayoutEffect(() => {
    latest.current = new URLSearchParams(address);
  }, [address]);
  const state = useRef(location.state);
  useLayoutEffect(() => {
    state.current = location.state;
  }, [location.state]);

  const write = useCallback(
    (changes: Partial<Record<K, string>>) => {
      const base = latest.current;
      const next = compose({ ...kept(base), ...changes }, base);
      if (next.toString() === base.toString()) return;
      latest.current = next;
      setParams(next, { replace: true, state: ours(state.current) });
    },
    [compose, kept, setParams],
  );

  // An address with something a filter cannot take, or out of order, is put right once.
  useEffect(() => {
    const from = new URLSearchParams(address);
    const right = compose(kept(from), from);
    if (right.toString() !== address) {
      latest.current = right;
      setParams(right, { replace: true, state: ours(state.current) });
    }
  }, [address, compose, kept, setParams]);

  const textKeys = keys.filter((k) => specs[k].kind === "text");
  // What is in each text box: what the address held when the page opened, even if not valid.
  const [typed, setTyped] = useState<Record<string, string>>(() => Object.fromEntries(textKeys.map((k) => [k, params.get(k) ?? ""])));
  // Text boxes whose content has settled (typing paused or the box was left): only these show an error.
  const [settled, setSettled] = useState<Record<string, boolean>>(() => Object.fromEntries(textKeys.map((k) => [k, true])));
  // The address changed from elsewhere (cleared, the menu opened the page afresh): the boxes follow it.
  const [seen, setSeen] = useState(applied);
  if (seen !== applied) {
    setSeen(applied);
    const follow = textKeys.filter((k) => applied[k] !== seen[k] && (typed[k] ?? "").trim() !== applied[k]);
    if (follow.length > 0) setTyped({ ...typed, ...Object.fromEntries(follow.map((k) => [k, applied[k]])) });
  }
  // Another visit to the page (the menu, a link, even to the same address; not a write of these filters
  // or a page of the list): the boxes hold what its address does, text that never applied included
  // (docs/plan/M3n-plan.md 2.1).
  const [visit, setVisit] = useState(location.key);
  if (visit !== location.key) {
    setVisit(location.key);
    const kept = location.state as { filters?: boolean; cursors?: unknown } | null;
    if (!kept?.filters && !kept?.cursors) {
      setTyped(Object.fromEntries(textKeys.map((k) => [k, params.get(k) ?? ""])));
      setSettled(Object.fromEntries(textKeys.map((k) => [k, true])));
    }
  }

  const timers = useRef<Record<string, ReturnType<typeof setTimeout>>>({});
  const composing = useRef<Record<string, boolean>>({});
  useEffect(() => {
    const all = timers.current;
    return () => Object.values(all).forEach(clearTimeout);
  }, []);

  /** Typing in `key` stopped with `value`: it applies if it is valid, and its error may show. */
  const settle = useCallback(
    (key: K, value: string) => {
      clearTimeout(timers.current[key]);
      setSettled((s) => ({ ...s, [key]: true }));
      const v = value.trim();
      const spec = specs[key];
      if (!v || (spec.kind === "text" && (spec.valid?.(v) ?? true))) write({ [key]: v } as Partial<Record<K, string>>);
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [write],
  );

  const schedule = (key: K, value: string) => {
    clearTimeout(timers.current[key]);
    timers.current[key] = setTimeout(() => settle(key, value), SETTLE_MS);
  };

  /** Sets one filter: at once, or for text once typing pauses. */
  const set = (key: K, value: string) => {
    if (specs[key].kind !== "text") return write({ [key]: value } as Partial<Record<K, string>>);
    setTyped((t) => ({ ...t, [key]: value }));
    setSettled((s) => ({ ...s, [key]: false }));
    if (!composing.current[key]) schedule(key, value);
  };

  /**
   * Sets several filters in one write, text included, at once; the others keep their values.
   * Text that is not valid goes into its box, with its error, and leaves the last valid value in force.
   */
  const setMany = (changes: Partial<Record<K, string>>) => {
    const text = textKeys.filter((k) => k in changes);
    for (const k of text) clearTimeout(timers.current[k]);
    if (text.length > 0) {
      setTyped((t) => ({ ...t, ...Object.fromEntries(text.map((k) => [k, changes[k] ?? ""])) }));
      setSettled((s) => ({ ...s, ...Object.fromEntries(text.map((k) => [k, true])) }));
    }
    const valid = Object.fromEntries(
      Object.entries(changes).flatMap(([k, v]) => {
        const value = String(v ?? "");
        if (specs[k as K].kind !== "text") return [[k, value]];
        const ok = accept(specs[k as K], value);
        return ok || !value.trim() ? [[k, ok]] : [];
      }),
    ) as Partial<Record<K, string>>;
    write(valid);
  };

  const clear = () => setMany(Object.fromEntries(keys.map((k) => [k, ""])) as Record<K, string>);

  /** Ties a text box to its filter: leaving it settles it; an input method's composing does not start the pause. */
  const bind = (key: K) => ({
    onBlur: (e: { currentTarget: { value: string } }) => {
      if (!settled[key]) settle(key, e.currentTarget.value);
    },
    onCompositionStart: () => {
      composing.current[key] = true;
      clearTimeout(timers.current[key]);
    },
    onCompositionEnd: (e: CompositionEvent<HTMLInputElement>) => {
      composing.current[key] = false;
      schedule(key, e.currentTarget.value);
    },
  });

  /** Whether a text box holds something its filter cannot take, once typing has paused. */
  const invalid = (key: K) => {
    const spec = specs[key];
    const v = (typed[key] ?? "").trim();
    return spec.kind === "text" && Boolean(settled[key]) && v !== "" && !(spec.valid?.(v) ?? true);
  };

  const values = { ...applied, ...typed } as Record<K, string>;
  const activeCount = keys.filter((k) => applied[k] && specs[k].count !== false).length;
  return { applied, values, set, setMany, clear, bind, invalid, activeCount, any: activeCount > 0 || textKeys.some((k) => (typed[k] ?? "").trim() !== "") };
}

export type ListFilters<K extends string> = ReturnType<typeof useListFilters<K>>;
