import type { ReactNode } from "react";
import { Icon, type IconName } from "../../layout/icons";
import { cn } from "./cn";

type CalloutTone = "info" | "warning" | "danger";

const look: Record<CalloutTone, { box: string; icon: string; name: IconName }> = {
  info: { box: "bg-(--tint-primary) border-(--color-border)", icon: "text-(--on-tint-primary)", name: "info" },
  warning: { box: "bg-(--tint-warning) border-(--color-warning)", icon: "text-(--on-tint-warning)", name: "warning" },
  danger: { box: "bg-(--tint-danger) border-(--color-danger)", icon: "text-(--on-tint-danger)", name: "error" },
};

/**
 * A notice above a page's content (docs/design/10-ui-ux.md 2.6): an icon
 * that tells the kind apart besides the color, a title, a body and, for
 * something to deal with, a way to get to it. A danger notice is announced
 * at once; the others politely.
 */
export function Callout({
  tone,
  title,
  children,
  action,
}: {
  tone: CalloutTone;
  title: string;
  children?: ReactNode;
  action?: ReactNode;
}) {
  const { box, icon, name } = look[tone];
  return (
    <div role={tone === "danger" ? "alert" : "status"} className={cn("flex items-start gap-3 rounded-md border p-4", box)}>
      {/* The icon has the tinted text color on its own element, never next to the tint itself. */}
      <span className={cn("flex shrink-0 pt-1", icon)} data-icon={name}>
        <Icon name={name} size={18} />
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-2 text-(--color-fg)">
        <h2 className="m-0 text-md font-semibold">{title}</h2>
        {children ? <div className="text-sm">{children}</div> : null}
        {action ? <div>{action}</div> : null}
      </div>
    </div>
  );
}
