import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { api } from "../api/client";

type Page<Item> = { items: Item[]; next_cursor: string | null };
type Filters = Record<string, string | number | boolean | undefined | null>;

/**
 * A cursor-paged list of the API. Remembers the cursors already visited so
 * "previous" works, and starts over when the filters change.
 */
export function useCursorList<Item>(path: string, filters: Filters = {}, pageSize = 20) {
  const filterKey = JSON.stringify(filters);
  const [trail, setTrail] = useState<{ key: string; cursors: string[] }>({ key: filterKey, cursors: [] });
  // Filters changed: the cursors belong to another list, and are forgotten
  // so that coming back to these filters starts from the first page too.
  if (trail.key !== filterKey) setTrail({ key: filterKey, cursors: [] });
  const cursors = trail.key === filterKey ? trail.cursors : [];
  const cursor = cursors[cursors.length - 1];

  const query = useQuery({
    queryKey: [path, filterKey, pageSize, cursor ?? ""],
    queryFn: ({ signal }) => api.get<Page<Item>>(path, { query: { ...filters, page_size: pageSize, cursor }, signal }),
    placeholderData: keepPreviousData,
  });

  // While the next page loads, the page on screen is the previous one and
  // so is its cursor: going on from it would visit the same page twice.
  const next = query.isPlaceholderData ? null : (query.data?.next_cursor ?? null);
  return {
    query,
    items: query.data?.items ?? [],
    hasPrevious: cursors.length > 0 && !query.isPlaceholderData,
    hasNext: next !== null,
    goNext: () => {
      if (next !== null) setTrail({ key: filterKey, cursors: [...cursors, next] });
    },
    goPrevious: () => setTrail({ key: filterKey, cursors: cursors.slice(0, -1) }),
  };
}
