import type { ReactNode } from "react";
import { cn } from "./cn";

export type Tone = "neutral" | "primary" | "success" | "warning" | "danger";

const tones: Record<Tone, string> = {
  neutral: "bg-(--color-surface-2) text-(--color-fg)",
  primary: "bg-(--tint-primary) text-(--on-tint-primary)",
  success: "bg-(--tint-success) text-(--on-tint-success)",
  warning: "bg-(--tint-warning) text-(--on-tint-warning)",
  danger: "bg-(--tint-danger) text-(--on-tint-danger)",
};

/**
 * A status label. The text carries the meaning; the color only supports it.
 * On a phone it may wrap, between words only: a Chinese label never breaks into single characters.
 */
export function Badge({ tone = "neutral", children }: { tone?: Tone; children: ReactNode }) {
  return (
    <span className={cn("inline-block rounded-sm px-2 py-1 text-xs font-semibold break-keep md:whitespace-nowrap", tones[tone])}>
      {children}
    </span>
  );
}
