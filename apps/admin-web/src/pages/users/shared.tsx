import type { Schemas } from "../../api/client";
import { Badge } from "../../components/ui";
import { useT } from "../../i18n";

type User = Schemas["User"];

/** A user's state as people think of it: disabled wins, then expired, else active. */
export function UserStatusBadge({ user }: { user: Pick<User, "status" | "expired"> }) {
  const t = useT();
  if (user.status === "disabled") return <Badge tone="danger">{t("users.status.disabled")}</Badge>;
  if (user.expired) return <Badge tone="warning">{t("users.status.expired")}</Badge>;
  return <Badge tone="success">{t("users.status.active")}</Badge>;
}

export function DeviceStatusBadge({ status, online }: { status: Schemas["DeviceStatus"]; online: boolean }) {
  const t = useT();
  if (status === "disabled") return <Badge tone="danger">{t("devices.status.disabled")}</Badge>;
  if (status === "unbound") return <Badge>{t("devices.status.unbound")}</Badge>;
  return online ? <Badge tone="success">{t("devices.status.online")}</Badge> : <Badge>{t("devices.status.offline")}</Badge>;
}

export function AllocationStatusBadge({ status }: { status: Schemas["AllocationStatus"] }) {
  const t = useT();
  const tone = status === "active" ? "success" : status === "revoking" ? "warning" : "neutral";
  return <Badge tone={tone}>{t(`allocations.status.${status}`)}</Badge>;
}
