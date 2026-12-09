import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { api, type Schemas } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { useCan } from "../../auth/store";
import { PageHeader } from "../../components/app/PageHeader";
import { QueryState } from "../../components/app/QueryState";
import { Button, Card, TextField, useToastStore } from "../../components/ui";
import { useT, type MessageKey } from "../../i18n";
import { useWriteGuard } from "../../lib/useAction";

type Settings = Schemas["Settings"];
type NumberKey = "expiry_reminder_days" | "revoke_alert_minutes" | "user_ip_retention_days" | "sync_interval_seconds";

/** The limits of the contract: what the server accepts for each number. */
const RANGES: Record<NumberKey, [number, number]> = {
  expiry_reminder_days: [1, 90],
  revoke_alert_minutes: [1, 10080],
  user_ip_retention_days: [0, 365],
  sync_interval_seconds: [30, 3600],
};
const NUMBERS = Object.keys(RANGES) as NumberKey[];

/** The unit each number is in, shown after its box. */
const UNITS: Record<NumberKey, MessageKey> = {
  expiry_reminder_days: "common.unit.days",
  revoke_alert_minutes: "common.unit.minutes",
  user_ip_retention_days: "common.unit.days",
  sync_interval_seconds: "common.unit.seconds",
};

function Form({ settings }: { settings: Settings }) {
  const t = useT();
  const queryClient = useQueryClient();
  const showToast = useToastStore((s) => s.show);
  const guard = useWriteGuard(useCan("system:write"));
  const [name, setName] = useState(settings.site_name);
  const [numbers, setNumbers] = useState<Record<NumberKey, string>>(() => Object.fromEntries(NUMBERS.map((k) => [k, String(settings[k])])) as Record<NumberKey, string>);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const noChangesId = useId();

  const bad = (key: NumberKey) => {
    const [min, max] = RANGES[key];
    const text = numbers[key].trim();
    return !/^\d+$/.test(text) || Number(text) < min || Number(text) > max;
  };
  // Only what changed is sent.
  const changes: Schemas["SettingsUpdate"] = {};
  if (name.trim() !== settings.site_name) changes.site_name = name.trim();
  for (const key of NUMBERS) if (!bad(key) && Number(numbers[key]) !== settings[key]) changes[key] = Number(numbers[key]);
  const invalid = name.trim() === "" || NUMBERS.some(bad);
  const unchanged = Object.keys(changes).length === 0;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || invalid || unchanged || guard) return;
    setBusy(true);
    setError("");
    try {
      const saved = await api.patch<Settings>("/settings", changes);
      queryClient.setQueryData(["/settings"], saved);
      showToast(t("settings.saved"));
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className="max-w-2xl">
      <form className="flex flex-col gap-4" onSubmit={(e) => void submit(e)} noValidate>
        <TextField label={t("settings.site_name")} value={name} onChange={(e) => setName(e.target.value)} maxLength={100} readOnly={Boolean(guard)} error={name.trim() === "" ? t("settings.site_name.required") : undefined} />
        {NUMBERS.map((key) => (
          <TextField
            key={key}
            label={t(`settings.${key}` as MessageKey)}
            hint={t(`settings.${key}.hint` as MessageKey)}
            width="number"
            suffix={t(UNITS[key])}
            value={numbers[key]}
            onChange={(e) => setNumbers({ ...numbers, [key]: e.target.value })}
            inputMode="numeric"
            maxLength={5}
            readOnly={Boolean(guard)}
            error={bad(key) ? t("settings.range", { min: RANGES[key][0], max: RANGES[key][1] }) : undefined}
          />
        ))}
        {error ? (
          <p role="alert" className="m-0 text-sm text-(--color-danger)">
            {error}
          </p>
        ) : null}
        <div className="flex flex-wrap items-center gap-2">
          <Button type="submit" variant="primary" disabled={busy || invalid || unchanged} disabledReason={guard} aria-describedby={unchanged && !guard ? noChangesId : undefined}>
            {t("common.save")}
          </Button>
          {/* Why the button is greyed out, while nothing was changed. */}
          {unchanged && !guard ? (
            <span id={noChangesId} className="text-xs text-(--color-fg-muted)">
              {t("common.noChanges")}
            </span>
          ) : null}
        </div>
      </form>
    </Card>
  );
}

/** Settings of the whole console. */
export function SettingsPage() {
  const t = useT();
  const query = useQuery({ queryKey: ["/settings"], queryFn: ({ signal }) => api.get<Settings>("/settings", { signal }) });
  return (
    <div className="flex flex-col gap-4">
      <PageHeader title={t("nav.settings")} />
      {/* Remounted when the saved values change, so the form starts from them. */}
      <QueryState query={query}>{(settings) => <Form key={JSON.stringify(settings)} settings={settings} />}</QueryState>
    </div>
  );
}
