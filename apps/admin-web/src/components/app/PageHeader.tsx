import type { ReactNode } from "react";

/** The title of a page and its main actions. */
export function PageHeader({ title, actions, children }: { title: string; actions?: ReactNode; children?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center gap-3">
      <h1 className="m-0 text-lg font-bold">{title}</h1>
      {children}
      <div className="flex-1" />
      {actions}
    </div>
  );
}
