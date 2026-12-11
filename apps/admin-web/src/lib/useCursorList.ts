import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { api } from "../api/client";

type Page<Item> = { items: Item[]; next_cursor: string | null };
type Filters = Record<string, string | number | boolean | undefined | null>;
type Trail = { key: string; cursors: string[]; load?: string };

/**
 * This load of the console. The browser keeps a history entry's state across
 * a reload; cursors kept by another load are not used, so a reload starts
 * from the first page (docs/plan/M3n-plan.md 2.1).
 */
const LOAD = Math.random().toString(36).slice(2);
/** A page that arrived, with what it was asked for. */
type Shown<Item> = { data: Page<Item>; filterKey: string; cursors: string[] };

/**
 * A cursor-paged list of the API. Remembers the cursors already visited so
 * "previous" works, and starts over when the filters change.
 *
 * With `remember` (a list page) the cursors are kept in the history entry,
 * so that "back" from a detail page comes back to the same page of the list;
 * a reload starts from the first (docs/plan/M3n-plan.md 2.1). A picker in a
 * dialog keeps them to itself.
 *
 * While another page or filter loads, the page on screen stays, and so do
 * the previous and next buttons, which do nothing until it arrives. When it
 * fails, the page on screen stays too, and `stale` says it is not the one
 * asked for (2.2).
 */
export function useCursorList<Item>(path: string, filters: Filters = {}, pageSize = 20, options: { remember?: boolean } = {}) {
  const filterKey = JSON.stringify(filters);
  const location = useLocation();
  const navigate = useNavigate();
  const [own, setOwn] = useState<Trail>({ key: filterKey, cursors: [] });
  // Filters changed: the cursors belong to another list, and are forgotten
  // so that coming back to these filters starts from the first page too.
  if (!options.remember && own.key !== filterKey) setOwn({ key: filterKey, cursors: [] });
  const kept = (location.state as { cursors?: Trail } | null)?.cursors;
  const trail = options.remember ? (kept?.load === LOAD ? kept : undefined) : own;
  const cursors = trail?.key === filterKey ? trail.cursors : [];
  const setCursors = (next: string[]) => {
    if (!options.remember) return setOwn({ key: filterKey, cursors: next });
    const state = (location.state as Record<string, unknown> | null) ?? {};
    void navigate({ pathname: location.pathname, search: location.search, hash: location.hash }, { replace: true, state: { ...state, cursors: { key: filterKey, cursors: next, load: LOAD } } });
  };
  const cursor = cursors[cursors.length - 1];

  const query = useQuery({
    queryKey: [path, filterKey, pageSize, cursor ?? ""],
    queryFn: ({ signal }) => api.get<Page<Item>>(path, { query: { ...filters, page_size: pageSize, cursor }, signal }),
    placeholderData: keepPreviousData,
  });

  // The last page that arrived, kept on screen while another loads or when it fails.
  const [shown, setShown] = useState<Shown<Item> | null>(null);
  if (query.data && !query.isPlaceholderData && query.data !== shown?.data) setShown({ data: query.data, filterKey, cursors });
  const asked = JSON.stringify([filterKey, cursors]);
  const current = shown !== null && JSON.stringify([shown.filterKey, shown.cursors]) === asked;
  // Something else was asked for and has not arrived (yet, or at all).
  const busy = !current && query.isFetching;
  const stale = !current && query.isError;
  const next = current ? (shown.data.next_cursor ?? null) : null;

  return {
    query,
    items: shown?.data.items ?? [],
    /** A page has arrived, so there is something to show. */
    ready: shown !== null,
    busy,
    stale,
    filterKey,
    /** The filters of the page on screen, to tell when they changed. */
    shownFilterKey: shown?.filterKey,
    hasPrevious: shown !== null && shown.cursors.length > 0,
    hasNext: shown?.data.next_cursor != null,
    goNext: () => {
      if (next !== null) setCursors([...cursors, next]);
    },
    goPrevious: () => {
      if (current && cursors.length > 0) setCursors(cursors.slice(0, -1));
    },
  };
}

export type CursorList<Item> = ReturnType<typeof useCursorList<Item>>;
