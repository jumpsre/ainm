import type { ButtonHTMLAttributes } from "react";
import { cn } from "./cn";

type Variant = "primary" | "secondary" | "danger" | "danger-quiet" | "ghost";

const variants: Record<Variant, string> = {
  primary: "bg-(--color-primary) text-(--on-primary) border-transparent font-semibold",
  secondary: "bg-(--color-surface) text-(--color-fg) border-(--color-border)",
  danger: "bg-(--color-danger) text-(--on-primary) border-transparent font-semibold",
  /** Hard to undo, among other actions: the danger color on an ordinary button. */
  "danger-quiet": "bg-(--color-surface) text-(--color-danger) border-(--color-border)",
  ghost: "bg-transparent text-(--color-fg) border-transparent",
};

type Props = ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: Variant;
  /** "table": 32px high from the md width up, 44px for touch below it. */
  size?: "default" | "table";
  /** Why the button is disabled. Shown as its tooltip and read by screen readers. */
  disabledReason?: string;
};

export function Button({ variant = "secondary", size = "default", className, disabledReason, disabled, type = "button", title, ...rest }: Props) {
  const off = disabled || Boolean(disabledReason);
  return (
    <button
      type={type}
      disabled={off}
      className={cn(
        "inline-flex min-h-11 items-center justify-center gap-2 rounded-md border text-sm",
        size === "table" ? "px-3 whitespace-nowrap md:min-h-8" : "px-4",
        "cursor-pointer disabled:cursor-not-allowed disabled:opacity-55",
        variants[variant],
        className,
      )}
      {...rest}
      // After the caller's own props: why it is disabled must not be overridden.
      title={disabledReason ?? title}
      {...(disabledReason ? { "aria-description": disabledReason } : {})}
    />
  );
}
