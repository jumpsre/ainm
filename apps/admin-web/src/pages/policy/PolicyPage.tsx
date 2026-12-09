import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
import { api, ApiError } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { useCan } from "../../auth/store";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { Button, ConfirmDialog, Section, SelectField, Switch, TextAreaField, TextField, useToastStore } from "../../components/ui";
import { useLang, useT, type MessageKey } from "../../i18n";
import { formatDateTime } from "../../lib/format";
import { useWriteGuard } from "../../lib/useAction";
import { CHECKS, DNS_MODES, LIMITS, MODES, RULE_TYPES, TARGETS, formOf, hasProblems, inputOf, problemsOf, type Policy, type PolicyForm, type Problem, type Rule } from "./model";

/**
 * The default network policy: how the desktop clients route traffic,
 * resolve names, reconnect, judge their diagnostics and keep in sync. It
 * holds choices and numbers only. Nothing here can carry a command, a
 * script, a path to run or an address to download from.
 */
function Form({ policy, onStored }: { policy: Policy; onStored: (stored: Policy) => void }) {
  const t = useT();
  const lang = useLang();
  const queryClient = useQueryClient();
  const showToast = useToastStore((s) => s.show);
  const guard = useWriteGuard(useCan("policy:write"));
  const readOnly = Boolean(guard);
  const [form, setForm] = useState<PolicyForm>(() => formOf(policy));
  // What the form was filled from: the version a save is made against.
  const [base, setBase] = useState(policy);
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [conflict, setConflict] = useState(false);
  const noChangesId = useId();

  const set = <Key extends keyof PolicyForm>(key: Key, value: PolicyForm[Key]) => setForm((f) => ({ ...f, [key]: value }));
  const text = (key: "nameservers" | "maxAttempts" | "backoff" | "ttlSeconds" | "pollSeconds" | "leaseHours") => (e: { target: { value: string } }) => set(key, e.target.value);
  const setRule = (index: number, change: Partial<Rule>) => set("rules", form.rules.map((r, i) => (i === index ? { ...r, ...change } : r)));
  const moveRule = (index: number, by: -1 | 1) => {
    const rules = [...form.rules];
    const [rule] = rules.splice(index, 1);
    rules.splice(index + by, 0, rule!);
    set("rules", rules);
  };

  const problems = problemsOf(form);
  const said = (problem: Problem | undefined) => (problem ? t(problem.key, problem.params) : undefined);
  const unchanged = JSON.stringify(inputOf(form, base.version)) === JSON.stringify(inputOf(formOf(base), base.version));
  const blocked = hasProblems(problems);

  const save = async () => {
    setBusy(true);
    setError("");
    try {
      const stored = await api.put<Policy>("/policies/default", inputOf(form, base.version));
      setConfirming(false);
      showToast(t("policy.saved"));
      onStored(stored);
    } catch (e) {
      setConfirming(false);
      setError(errorMessage(t, e));
      if (e instanceof ApiError && e.code === "VERSION_CONFLICT") setConflict(true);
    } finally {
      setBusy(false);
    }
  };
  const loadLatest = async () => {
    setBusy(true);
    try {
      const latest = await api.get<Policy>("/policies/default");
      setForm(formOf(latest));
      setBase(latest);
      setError("");
      setConflict(false);
      queryClient.setQueryData(["/policies/default"], latest);
    } catch (e) {
      setError(errorMessage(t, e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <form
      className="flex max-w-2xl flex-col gap-4"
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        if (!readOnly && !blocked && !unchanged && !conflict && !busy) setConfirming(true);
      }}
    >
      <p className="m-0 text-sm text-(--color-fg-muted)">{t("policy.updated", { name: base.updated_by, time: formatDateTime(lang, base.updated_at), version: base.version })}</p>

      <Section title={t("policy.routing")}>
        <SelectField label={t("policy.mode")} value={form.mode} disabled={readOnly} onChange={(e) => set("mode", e.target.value as PolicyForm["mode"])} hint={t(`policy.mode.${form.mode}.hint` as MessageKey)}>
          {MODES.map((m) => (
            <option key={m} value={m}>
              {t(`policy.mode.${m}` as MessageKey)}
            </option>
          ))}
        </SelectField>
        <Switch label={t("policy.ipv6")} checked={form.ipv6} disabled={readOnly} onChange={(v) => set("ipv6", v)} />
      </Section>

      <Section title={t("policy.dns")}>
        <SelectField label={t("policy.dns.mode")} value={form.dnsMode} disabled={readOnly} onChange={(e) => set("dnsMode", e.target.value as PolicyForm["dnsMode"])}>
          {DNS_MODES.map((m) => (
            <option key={m} value={m}>
              {m}
            </option>
          ))}
        </SelectField>
        <TextAreaField label={t("policy.dns.servers")} rows={4} value={form.nameservers} readOnly={readOnly} onChange={text("nameservers")} hint={t("policy.dns.servers.hint", { max: LIMITS.nameservers[1] })} error={said(problems.nameservers)} spellCheck={false} />
      </Section>

      <Section title={t("policy.rules")}>
        <p className="m-0 text-sm text-(--color-fg-muted)">{t("policy.rules.body")}</p>
        {form.rules.length === 0 ? <p className="m-0 text-sm">{t("policy.rules.none")}</p> : null}
        <ol className="m-0 flex list-none flex-col gap-3 p-0">
          {form.rules.map((rule, i) => {
            const n = i + 1;
            return (
              <li key={i}>
                <fieldset className="m-0 flex min-w-0 flex-wrap items-end gap-3 rounded-sm border border-(--color-border) p-3">
                  <legend className="px-1 text-xs text-(--color-fg-muted)">{t("policy.rule", { n })}</legend>
                  <SelectField label={t("policy.rule.type")} value={rule.type} disabled={readOnly} onChange={(e) => setRule(i, { type: e.target.value as Rule["type"] })}>
                    {RULE_TYPES.map((type) => (
                      <option key={type} value={type}>
                        {t(`policy.rule.type.${type}` as MessageKey)}
                      </option>
                    ))}
                  </SelectField>
                  <TextField label={t("policy.rule.value")} value={rule.value} readOnly={readOnly} onChange={(e) => setRule(i, { value: e.target.value })} error={problems.ruleValues.includes(i) ? t("policy.problem.ruleValue") : undefined} maxLength={LIMITS.ruleValueLength} autoComplete="off" spellCheck={false} />
                  <SelectField label={t("policy.rule.target")} value={rule.target} disabled={readOnly} onChange={(e) => setRule(i, { target: e.target.value as Rule["target"] })}>
                    {TARGETS.map((target) => (
                      <option key={target} value={target}>
                        {t(`policy.rule.target.${target}` as MessageKey)}
                      </option>
                    ))}
                  </SelectField>
                  <div className="flex flex-wrap gap-2">
                    <Button onClick={() => moveRule(i, -1)} disabled={i === 0} disabledReason={guard} aria-label={t("policy.rule.up.of", { n })}>
                      {t("policy.rule.up")}
                    </Button>
                    <Button onClick={() => moveRule(i, 1)} disabled={i === form.rules.length - 1} disabledReason={guard} aria-label={t("policy.rule.down.of", { n })}>
                      {t("policy.rule.down")}
                    </Button>
                    <Button onClick={() => set("rules", form.rules.filter((_, j) => j !== i))} disabledReason={guard} aria-label={t("policy.rule.remove.of", { n })}>
                      {t("policy.rule.remove")}
                    </Button>
                  </div>
                </fieldset>
              </li>
            );
          })}
        </ol>
        {problems.rules ? (
          <p role="alert" className="m-0 text-sm text-(--color-danger)">
            {said(problems.rules)}
          </p>
        ) : null}
        <div>
          <Button onClick={() => set("rules", [...form.rules, { type: "DOMAIN-SUFFIX", value: "", target: "PROXY" }])} disabled={form.rules.length >= LIMITS.rules} disabledReason={guard}>
            {t("policy.rule.add")}
          </Button>
        </div>
      </Section>

      <Section title={t("policy.reconnect")}>
        <TextField label={t("policy.reconnect.attempts")} width="number" value={form.maxAttempts} readOnly={readOnly} onChange={text("maxAttempts")} inputMode="numeric" hint={t("policy.reconnect.attempts.hint")} error={said(problems.maxAttempts)} maxLength={6} />
        <TextField label={t("policy.reconnect.backoff")} suffix={t("common.unit.seconds")} value={form.backoff} readOnly={readOnly} onChange={text("backoff")} hint={t("policy.reconnect.backoff.hint")} error={said(problems.backoff)} maxLength={80} />
      </Section>

      <Section title={t("policy.diagnostics")}>
        <fieldset className="m-0 flex min-w-0 flex-col border-0 p-0">
          <legend className="p-0 pb-2 text-sm font-medium">{t("policy.diagnostics.critical")}</legend>
          {CHECKS.map((check) => (
            <Switch key={check} label={t(`policy.check.${check}` as MessageKey)} checked={form.critical.includes(check)} disabled={readOnly} onChange={(on) => set("critical", on ? [...form.critical, check] : form.critical.filter((c) => c !== check))} />
          ))}
        </fieldset>
        <TextField label={t("policy.diagnostics.ttl")} width="number" suffix={t("common.unit.seconds")} value={form.ttlSeconds} readOnly={readOnly} onChange={text("ttlSeconds")} inputMode="numeric" hint={t("policy.diagnostics.ttl.hint")} error={said(problems.ttlSeconds)} maxLength={6} />
      </Section>

      <Section title={t("policy.sync")}>
        <TextField label={t("policy.sync.poll")} width="number" suffix={t("common.unit.seconds")} value={form.pollSeconds} readOnly={readOnly} onChange={text("pollSeconds")} inputMode="numeric" error={said(problems.pollSeconds)} maxLength={6} />
        <TextField label={t("policy.sync.lease")} width="number" suffix={t("common.unit.hours")} value={form.leaseHours} readOnly={readOnly} onChange={text("leaseHours")} inputMode="numeric" hint={t("policy.sync.lease.hint")} error={said(problems.leaseHours)} maxLength={6} />
      </Section>

      {error ? (
        <p role="alert" className="m-0 text-sm text-(--color-danger)">
          {error}
        </p>
      ) : null}
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" variant="primary" disabled={busy || blocked || unchanged || conflict} disabledReason={guard} aria-describedby={unchanged && !guard ? noChangesId : undefined}>
          {t("common.save")}
        </Button>
        {conflict ? (
          <Button disabled={busy} onClick={() => void loadLatest()}>
            {t("common.loadLatest")}
          </Button>
        ) : null}
        {/* Why the button is greyed out, while nothing was changed. */}
        {unchanged && !guard ? (
          <span id={noChangesId} className="text-xs text-(--color-fg-muted)">
            {t("common.noChanges")}
          </span>
        ) : null}
      </div>

      <ConfirmDialog
        open={confirming}
        title={t("policy.confirm.title")}
        body={t("policy.confirm.body")}
        confirmLabel={t("policy.confirm.save")}
        busy={busy}
        onCancel={() => setConfirming(false)}
        onConfirm={() => void save()}
      />
    </form>
  );
}

/** The default network policy every user's client follows. */
export function PolicyPage() {
  const t = useT();
  const queryClient = useQueryClient();
  const query = useQuery({ queryKey: ["/policies/default"], queryFn: ({ signal }) => api.get<Policy>("/policies/default", { signal }) });
  // A stored policy starts the form over from what the server now has.
  const [stored, setStored] = useState(0);
  return (
    <div className="flex flex-col gap-4">
      <PageHeader title={t("nav.policy")} description={t("policy.intro")} />
      <QueryState query={query}>
        {(policy) => (
          <Form
            key={stored}
            policy={policy}
            onStored={(next) => {
              queryClient.setQueryData(["/policies/default"], next);
              setStored((n) => n + 1);
            }}
          />
        )}
      </QueryState>
    </div>
  );
}
