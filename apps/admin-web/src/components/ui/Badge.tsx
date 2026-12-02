import type { ReactNode } from "react";
import { cn } from "./cn";

export type Tone = "neutral" | "primary" | "success" | "warning" | "danger";

const tones: Record<Tone, string> = {
  neutral: "bg-(--color-surface-2) text-(--color-fg)",
  primary: "bg-(--tint-primary) text-(--color-primary)",
  success: "bg-(--tint-success) text-(--color-success)",
  warning: "bg-(--tint-warning) text-(--color-warning)",
  danger: "bg-(--tint-danger) text-(--color-danger)",
};

/** A status label. The text carries the meaning; the color only supports it. */
export function Badge({ tone = "neutral", children }: { tone?: Tone; children: ReactNode }) {
  return (
    <span className={cn("inline-block rounded-sm px-2 py-0.5 text-xs font-semibold whitespace-nowrap", tones[tone])}>
      {children}
    </span>
  );
}
