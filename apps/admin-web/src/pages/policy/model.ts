import type { Schemas } from "../../api/client";
import type { MessageKey } from "../../i18n";

export type Policy = Schemas["Policy"];
export type PolicyInput = Schemas["PolicyInput"];
export type Rule = PolicyInput["rules"][number];
export type Check = PolicyInput["diagnostics"]["critical"][number];

export const MODES: Array<PolicyInput["mode"]> = ["rule", "global", "direct"];
export const DNS_MODES: Array<PolicyInput["dns"]["enhanced_mode"]> = ["fake-ip", "redir-host"];
export const RULE_TYPES: Array<Rule["type"]> = ["DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "IP-CIDR", "IP-CIDR6", "GEOIP"];
export const TARGETS: Array<Rule["target"]> = ["PROXY", "DIRECT", "REJECT"];
export const CHECKS: Check[] = ["egress", "dns", "ipv6", "direct", "webrtc"];

/** The limits of the contract. */
export const LIMITS = {
  nameservers: [1, 8],
  nameserverLength: 253,
  rules: 2000,
  ruleValueLength: 253,
  maxAttempts: [0, 100],
  backoffCount: [1, 10],
  backoffSeconds: [1, 600],
  ttlSeconds: [60, 86400],
  pollSeconds: [30, 3600],
  leaseHours: [1, 168],
} as const;

/** The policy as the form holds it: numbers and lists as the text the admin types. */
export type PolicyForm = {
  mode: PolicyInput["mode"];
  ipv6: boolean;
  dnsMode: PolicyInput["dns"]["enhanced_mode"];
  nameservers: string;
  rules: Rule[];
  maxAttempts: string;
  backoff: string;
  critical: Check[];
  ttlSeconds: string;
  pollSeconds: string;
  leaseHours: string;
};

export function formOf(policy: Policy): PolicyForm {
  return {
    mode: policy.mode,
    ipv6: policy.ipv6,
    dnsMode: policy.dns.enhanced_mode,
    nameservers: policy.dns.nameservers.join("\n"),
    rules: policy.rules.map((r) => ({ ...r })),
    maxAttempts: String(policy.reconnect.max_attempts),
    backoff: policy.reconnect.backoff_seconds.join(", "),
    critical: CHECKS.filter((c) => policy.diagnostics.critical.includes(c)),
    ttlSeconds: String(policy.diagnostics.ttl_seconds),
    pollSeconds: String(policy.sync.poll_seconds),
    leaseHours: String(policy.sync.offline_lease_hours),
  };
}

const lines = (text: string) => text.split("\n").map((l) => l.trim()).filter(Boolean);
const parts = (text: string) => text.split(",").map((p) => p.trim()).filter(Boolean);
const whole = (text: string) => (/^\d{1,6}$/.test(text.trim()) ? Number(text.trim()) : null);
const within = (text: string, [min, max]: readonly [number, number]) => {
  const n = whole(text);
  return n !== null && n >= min && n <= max;
};

export type Problem = { key: MessageKey; params?: Record<string, string | number> };
export type Problems = Partial<Record<"nameservers" | "rules" | "maxAttempts" | "backoff" | "ttlSeconds" | "pollSeconds" | "leaseHours", Problem>> & {
  /** The rules whose value is missing or too long, by position. */
  ruleValues: number[];
};

const range = (limits: readonly [number, number]): Problem => ({ key: "policy.problem.range", params: { min: limits[0], max: limits[1] } });

/** What keeps the form from being saved, by field. */
export function problemsOf(form: PolicyForm): Problems {
  const problems: Problems = { ruleValues: [] };
  const servers = lines(form.nameservers);
  if (servers.length < LIMITS.nameservers[0] || servers.length > LIMITS.nameservers[1]) problems.nameservers = { key: "policy.problem.nameservers", params: { min: LIMITS.nameservers[0], max: LIMITS.nameservers[1] } };
  else if (servers.some((s) => s.length > LIMITS.nameserverLength || /\s/.test(s))) problems.nameservers = { key: "policy.problem.nameserver" };
  if (form.rules.length > LIMITS.rules) problems.rules = { key: "policy.problem.rules", params: { max: LIMITS.rules } };
  form.rules.forEach((rule, i) => {
    if (rule.value.trim() === "" || rule.value.trim().length > LIMITS.ruleValueLength) problems.ruleValues.push(i);
  });
  if (!within(form.maxAttempts, LIMITS.maxAttempts)) problems.maxAttempts = range(LIMITS.maxAttempts);
  const backoff = parts(form.backoff);
  if (backoff.length < LIMITS.backoffCount[0] || backoff.length > LIMITS.backoffCount[1] || !backoff.every((b) => within(b, LIMITS.backoffSeconds))) {
    problems.backoff = { key: "policy.problem.backoff", params: { count: LIMITS.backoffCount[1], min: LIMITS.backoffSeconds[0], max: LIMITS.backoffSeconds[1] } };
  }
  if (!within(form.ttlSeconds, LIMITS.ttlSeconds)) problems.ttlSeconds = range(LIMITS.ttlSeconds);
  if (!within(form.pollSeconds, LIMITS.pollSeconds)) problems.pollSeconds = range(LIMITS.pollSeconds);
  if (!within(form.leaseHours, LIMITS.leaseHours)) problems.leaseHours = range(LIMITS.leaseHours);
  return problems;
}

export function hasProblems(problems: Problems): boolean {
  return problems.ruleValues.length > 0 || Object.keys(problems).length > 1;
}

/** The policy to store: the form's values under the version it was read at. Only for a form without problems. */
export function inputOf(form: PolicyForm, version: number): PolicyInput {
  return {
    version,
    mode: form.mode,
    ipv6: form.ipv6,
    dns: { enhanced_mode: form.dnsMode, nameservers: lines(form.nameservers) },
    rules: form.rules.map((r) => ({ type: r.type, value: r.value.trim(), target: r.target })),
    reconnect: { max_attempts: Number(form.maxAttempts), backoff_seconds: parts(form.backoff).map(Number) },
    diagnostics: { critical: CHECKS.filter((c) => form.critical.includes(c)), ttl_seconds: Number(form.ttlSeconds) },
    sync: { poll_seconds: Number(form.pollSeconds), offline_lease_hours: Number(form.leaseHours) },
  };
}
