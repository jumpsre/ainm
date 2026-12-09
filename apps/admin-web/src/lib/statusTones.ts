import type { Schemas } from "../api/client";
import type { Tone } from "../components/ui";

/**
 * The color of every state the console shows, in one place
 * (docs/design/10-ui-ux.md 2.4.1): healthy or free is success, in use is
 * primary, needs attention is warning, broken or failed is danger, and
 * switched off by an admin or over is neutral. Pages take their tones from
 * here and keep no map of their own.
 */

export function userTone(user: { status: Schemas["User"]["status"]; expired: boolean }): Tone {
  if (user.status === "disabled") return "neutral";
  return user.expired ? "warning" : "success";
}

export function adminTone(status: string): Tone {
  return status === "active" ? "success" : "neutral";
}

export function deviceTone(status: Schemas["DeviceStatus"], online: boolean): Tone {
  return status === "active" && online ? "success" : "neutral";
}

export const ipTones: Record<Schemas["IpStatus"], Tone> = {
  pending_check: "neutral",
  available: "success",
  allocated: "primary",
  maintenance: "neutral",
  abnormal: "danger",
  disabled: "neutral",
  expired: "warning",
};

export const allocationTones: Record<Schemas["AllocationStatus"], Tone> = {
  active: "success",
  revoking: "warning",
  revoked: "neutral",
  expired: "neutral",
};

export function nodeTone(status: string): Tone {
  return status === "enabled" ? "success" : "neutral";
}

/** A 3x-ui inbound that is gone is broken; one disabled on the panel needs a look. */
export function nodeUpstreamTone(state: "missing" | "disabled"): Tone {
  return state === "missing" ? "danger" : "warning";
}

/**
 * A credential's state on the proxy server. Disabled there is what reclaiming
 * leads to, so it needs attention only while someone still has the credential.
 */
export function credentialUpstreamTone(state: Schemas["Credential"]["upstream_state"], allocated: boolean): Tone {
  switch (state) {
    case "ok":
      return "success";
    case "missing":
      return "danger";
    case "disabled":
      return allocated ? "warning" : "neutral";
    case "expired":
    case "depleted":
      return "warning";
    default:
      return "neutral";
  }
}

export type PanelSync = "ok" | "failing" | "never";

export const panelSyncTones: Record<PanelSync, Tone> = { ok: "success", failing: "danger", never: "neutral" };

export function panelTone(enabled: boolean): Tone {
  return enabled ? "success" : "neutral";
}

/** A sign-in or an audited request. */
export function resultTone(result: string): Tone {
  return result === "success" ? "success" : "danger";
}
