import type { Schemas } from "../../api/client";
import { Badge } from "../../components/ui";
import { useT } from "../../i18n";
import { allocationTones, deviceTone, userTone } from "../../lib/statusTones";

type User = Schemas["User"];

/** A user's state as people think of it: disabled wins, then expired, else active. */
export function UserStatusBadge({ user }: { user: Pick<User, "status" | "expired"> }) {
  const t = useT();
  const tone = userTone(user);
  if (user.status === "disabled") return <Badge tone={tone}>{t("users.status.disabled")}</Badge>;
  if (user.expired) return <Badge tone={tone}>{t("users.status.expired")}</Badge>;
  return <Badge tone={tone}>{t("users.status.active")}</Badge>;
}

export function DeviceStatusBadge({ status, online }: { status: Schemas["DeviceStatus"]; online: boolean }) {
  const t = useT();
  const tone = deviceTone(status, online);
  if (status === "disabled") return <Badge tone={tone}>{t("devices.status.disabled")}</Badge>;
  if (status === "unbound") return <Badge tone={tone}>{t("devices.status.unbound")}</Badge>;
  return <Badge tone={tone}>{t(online ? "devices.status.online" : "devices.status.offline")}</Badge>;
}

export function AllocationStatusBadge({ status }: { status: Schemas["AllocationStatus"] }) {
  const t = useT();
  return <Badge tone={allocationTones[status]}>{t(`allocations.status.${status}`)}</Badge>;
}
