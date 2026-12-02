import type { ButtonHTMLAttributes } from "react";
import { cn } from "./cn";

type Variant = "primary" | "secondary" | "danger" | "ghost";

const variants: Record<Variant, string> = {
  primary: "bg-(--color-primary) text-(--on-primary) border-transparent font-semibold",
  secondary: "bg-(--color-surface) text-(--color-fg) border-(--color-border)",
  danger: "bg-(--color-danger) text-(--on-primary) border-transparent font-semibold",
  ghost: "bg-transparent text-(--color-fg) border-transparent",
};

type Props = ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: Variant;
  /** Why the button is disabled. Shown as its tooltip and read by screen readers. */
  disabledReason?: string;
};

export function Button({ variant = "secondary", className, disabledReason, disabled, type = "button", title, ...rest }: Props) {
  const off = disabled || Boolean(disabledReason);
  return (
    <button
      type={type}
      disabled={off}
      className={cn(
        "inline-flex min-h-11 items-center justify-center gap-2 rounded-lg border px-4 text-sm",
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
