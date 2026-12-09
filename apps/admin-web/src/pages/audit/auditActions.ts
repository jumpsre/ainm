import type { MessageKey, Translate } from "../../i18n";
import vocabulary from "./audit-vocabulary.json";

/*
 * What the audit log records, by name (docs/plan/M3i-plan.md 3.3). The list
 * is the one the plan froze from the API's code; it lives in a JSON file so
 * that the browser tests can check the log against the same list.
 */

export type AuditGroup = { group: string; actions: string[] };

export const AUDIT_GROUPS: AuditGroup[] = vocabulary.groups;
export const AUDIT_ACTIONS: string[] = AUDIT_GROUPS.flatMap((g) => g.actions);
export const AUDIT_RESOURCES: string[] = vocabulary.resources;

/** A request the API refused for want of a permission is recorded as "METHOD /path". */
const DENIED = /^[A-Z]+ \//;

/** The name of an action as a reader knows it. A code without a name is shown as it is. */
export function actionName(t: Translate, code: string): string {
  // Its key spells the dots of the code as dashes, as keys made at run time are matched by letters, digits and dashes.
  if (AUDIT_ACTIONS.includes(code)) return t(`audit.action.${code.replaceAll(".", "-")}` as MessageKey);
  if (DENIED.test(code)) return t("audit.denied");
  return code;
}

/** The name of the type of record an entry is about. */
export function resourceName(t: Translate, type: string | null | undefined): string {
  if (!type) return "";
  return AUDIT_RESOURCES.includes(type) ? t(`audit.resource.${type}` as MessageKey) : type;
}
