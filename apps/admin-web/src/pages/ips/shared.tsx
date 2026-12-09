import type { Schemas } from "../../api/client";
import { Badge } from "../../components/ui";
import { useT, type MessageKey } from "../../i18n";
import { ipTones } from "../../lib/statusTones";

export type Ip = Schemas["Ip"];
export type IpStatus = Schemas["IpStatus"];
export type IpType = Schemas["IpType"];

export const IP_STATUSES: IpStatus[] = ["pending_check", "available", "allocated", "maintenance", "abnormal", "disabled", "expired"];
/** The states an admin can put an IP in. The others follow from allocation and expiry. */
export const ADMIN_IP_STATUSES = ["pending_check", "available", "maintenance", "abnormal", "disabled"] as const;
export const IP_TYPES: IpType[] = ["residential", "datacenter", "mobile", "other"];

export function IpStatusBadge({ status }: { status: IpStatus }) {
  const t = useT();
  return <Badge tone={ipTones[status]}>{t(`ip.status.${status}` as MessageKey)}</Badge>;
}

/** Where an IP is, as far as the admin wrote it down. */
export function ipPlace(ip: Pick<Ip, "country" | "region" | "city">): string {
  return [ip.country, ip.region, ip.city].filter(Boolean).join(" · ") || "—";
}

const IPV4 = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}$/;

/** Whether the text looks like an IPv4 or IPv6 address. The server has the last word. */
export function looksLikeIp(text: string): boolean {
  if (IPV4.test(text)) return true;
  return text.includes(":") && /^[0-9A-Fa-f:.]{2,45}$/.test(text) && text.split("::").length <= 2;
}
