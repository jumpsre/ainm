import { useEffect, useRef, useState, type ReactNode } from "react";
import { ApiError } from "../../api/client";
import { errorMessage, requestIdOf } from "../../api/errors";
import { useT } from "../../i18n";
import type { CursorList } from "../../lib/useCursorList";
import { Button, Callout, EmptyState, ErrorState, ForbiddenState, Pagination, Skeleton, cn } from "../ui";

/** How long a load may take before it shows, and how long it then shows at least (docs/plan/M3n-plan.md 2.2). */
export const BUSY_AFTER_MS = 150;
export const BUSY_AT_LEAST_MS = 300;

/** True once `on` has lasted `after` ms; then stays true for at least `atLeast` ms, so it never just flickers. */
function useLingering(on: boolean, after: number, atLeast: number) {
  const [shown, setShown] = useState(false);
  const since = useRef(0);
  useEffect(() => {
    if (on && !shown) {
      const timer = setTimeout(() => {
        since.current = Date.now();
        setShown(true);
      }, after);
      return () => clearTimeout(timer);
    }
    if (!on && shown) {
      const timer = setTimeout(() => setShown(false), Math.max(0, atLeast - (Date.now() - since.current)));
      return () => clearTimeout(timer);
    }
  }, [on, shown, after, atLeast]);
  return shown;
}

/**
 * A cursor-paged list in its states (docs/plan/M3n-plan.md 2.2): placeholder
 * rows at first, the error page when the first load fails, then the list and
 * its pagination. While other filters or another page load, the list says it
 * is busy at once, and after a moment shows a bar above it and dims its rows.
 * When they fail, the list on screen stays under a notice with a retry.
 * After the filters changed, a reader hears how many there are now.
 */
export function ListState<Item>({ list, empty, children }: { list: CursorList<Item>; empty: ReactNode; children: (items: Item[]) => ReactNode }) {
  const t = useT();
  const bar = useLingering(list.busy, BUSY_AFTER_MS, BUSY_AT_LEAST_MS);
  // Said only for a change of filters, not for the first page, another page, or a refresh.
  const [said, setSaid] = useState<{ key: string | undefined; text: string }>({ key: list.shownFilterKey, text: "" });
  if (list.shownFilterKey !== said.key && !list.busy && !list.stale) {
    const count = list.hasNext ? t("list.count.more", { count: list.items.length }) : String(list.items.length);
    setSaid({ key: list.shownFilterKey, text: said.key === undefined ? "" : t("list.updated", { count }) });
  }
  const { query } = list;

  let body: ReactNode;
  if (!list.ready) {
    if (query.isError) body = query.error instanceof ApiError && query.error.code === "PERMISSION_DENIED" ? <ForbiddenState /> : <ErrorState error={query.error} onRetry={() => void query.refetch()} />;
    else body = <Skeleton />;
  } else {
    const id = list.stale ? requestIdOf(query.error) : undefined;
    body = (
      <>
        {list.stale ? (
          <Callout tone="danger" title={t("list.refreshFailed")} action={<Button onClick={() => void query.refetch()}>{t("common.retry")}</Button>}>
            <p className="m-0">{errorMessage(t, query.error)}</p>
            {id ? <p className="m-0 font-mono text-xs">{t("common.requestId", { id })}</p> : null}
          </Callout>
        ) : null}
        <div className={cn("flex flex-col gap-4 transition-opacity", bar && "opacity-70")}>
          {list.items.length === 0 ? (empty ?? <EmptyState />) : children(list.items)}
        </div>
        {list.items.length === 0 ? null : <Pagination hasPrevious={list.hasPrevious} hasNext={list.hasNext} onPrevious={list.goPrevious} onNext={list.goNext} />}
      </>
    );
  }
  return (
    <div className="relative flex flex-col gap-4" aria-busy={list.busy || undefined}>
      {bar ? (
        <div data-testid="list-progress" aria-hidden="true" className="absolute inset-x-0 -top-2 h-0.5 overflow-hidden rounded-full bg-(--tint-primary)">
          <div className="list-progress h-full w-1/3 bg-(--color-primary)" />
        </div>
      ) : null}
      {body}
      <p role="status" className="sr-only">
        {said.text}
      </p>
    </div>
  );
}
