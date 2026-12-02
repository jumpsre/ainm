import type { ReactNode } from "react";
import { errorMessage, requestIdOf } from "../../api/errors";
import { useT } from "../../i18n";
import { Button } from "./Button";

function Frame({ title, children, role }: { title: string; children?: ReactNode; role?: "alert" | "status" }) {
  return (
    <div role={role} className="flex flex-col items-center gap-3 px-4 py-12 text-center">
      <h2 className="m-0 text-md font-semibold">{title}</h2>
      {children}
    </div>
  );
}

/** Nothing to show yet, with the first thing to do about it. */
export function EmptyState({ title, body, action }: { title?: string; body?: string; action?: ReactNode }) {
  const t = useT();
  return (
    <Frame title={title ?? t("state.empty.title")}>
      {body ? <p className="m-0 max-w-md text-sm text-(--color-fg-muted)">{body}</p> : null}
      {action}
    </Frame>
  );
}

/** A request failed. Says what happened, offers a retry and shows the request ID for support. */
export function ErrorState({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  const t = useT();
  const id = requestIdOf(error);
  return (
    <Frame title={t("state.error.title")} role="alert">
      <p className="m-0 max-w-md text-sm text-(--color-fg-muted)">{errorMessage(t, error)}</p>
      {id ? <p className="m-0 font-mono text-xs text-(--color-fg-muted)">{t("common.requestId", { id })}</p> : null}
      {onRetry ? <Button onClick={onRetry}>{t("common.retry")}</Button> : null}
    </Frame>
  );
}

/** The admin may not see this page. */
export function ForbiddenState() {
  const t = useT();
  return (
    <Frame title={t("state.forbidden.title")}>
      <p className="m-0 max-w-md text-sm text-(--color-fg-muted)">{t("state.forbidden.body")}</p>
    </Frame>
  );
}

/** Placeholder rows while data loads. */
export function Skeleton({ rows = 4 }: { rows?: number }) {
  const t = useT();
  return (
    <div role="status" aria-label={t("common.loading")} className="flex flex-col gap-3 p-4">
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="h-5 animate-pulse rounded-sm bg-(--color-surface-2)" />
      ))}
    </div>
  );
}
