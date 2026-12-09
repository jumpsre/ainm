import type { HTMLAttributes, ReactNode } from "react";
import { cn } from "./cn";

export function Card({ className, ...rest }: HTMLAttributes<HTMLDivElement>) {
  return (
    <div className={cn("rounded-md border border-(--color-border) bg-(--color-surface) p-4", className)} {...rest} />
  );
}

/**
 * A titled part of a page (docs/design/10-ui-ux.md 4.2.0): the card with its
 * title in a header row inside it, set off by a line.
 */
export function Section({ title, className, children }: { title: string; className?: string; children: ReactNode }) {
  return (
    <section className={cn("rounded-md border border-(--color-border) bg-(--color-surface)", className)}>
      <h2 className="m-0 border-b border-(--color-border) px-4 py-3 text-md font-semibold">{title}</h2>
      <div className="flex flex-col gap-4 p-4">{children}</div>
    </section>
  );
}
