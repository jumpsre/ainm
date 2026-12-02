import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, ApiError, type Schemas } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { Button, Dialog, RadioGroup, SelectField, Switch, TextField } from "../../components/ui";
import { useLang, useT, type MessageKey } from "../../i18n";
import { dateInputToIso, formatDate } from "../../lib/format";
import { useIdempotent } from "../../lib/useIdempotencyKey";
import { IP_TYPES, type Ip } from "../ips/shared";
import { IpAndCredentialPicker, UserPicker } from "./pickers";

type Allocation = Schemas["Allocation"];
type User = Schemas["User"];
type Credential = Schemas["Credential"];
type Mode = "manual" | "auto";

/** The server's ways of saying that what was chosen is no longer free. */
export function isTaken(error: unknown): boolean {
  return error instanceof ApiError && (error.code === "IP_ALREADY_ALLOCATED" || error.code === "IP_NOT_AVAILABLE" || error.code === "CREDENTIAL_NOT_AVAILABLE");
}

const STEPS: MessageKey[] = ["allocate.step.user", "allocate.step.ip", "allocate.step.options", "allocate.step.confirm"];

const initial = {
  step: 0,
  user: null as User | null,
  mode: "manual" as Mode,
  ip: null as Ip | null,
  credential: null as Credential | null,
  country: "",
  city: "",
  ipType: "",
  expires: "",
  isDefault: false,
};

/**
 * Gives a user an IP in four steps: the user, the IP (picked by hand with a
 * credential, or chosen by the server from a filter), the options, and a
 * confirmation. When someone else takes the IP first, the wizard says so
 * and goes back to the choice with fresh lists.
 */
export function AllocateWizard({ open, onClose, onAllocated }: { open: boolean; onClose: () => void; onAllocated: (allocation: Allocation) => void }) {
  const t = useT();
  const lang = useLang();
  const queryClient = useQueryClient();
  const [opened, setOpened] = useState(0);
  const idempotent = useIdempotent(opened);
  const [state, setState] = useState(initial);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [wasOpen, setWasOpen] = useState(open);
  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) {
      setOpened((n) => n + 1);
      setState(initial);
      setError("");
    }
  }
  const patch = (changes: Partial<typeof initial>) => setState((s) => ({ ...s, ...changes }));
  const { step, user, mode, ip, credential } = state;

  const countryBad = state.country !== "" && !/^[A-Za-z]{2}$/.test(state.country);
  const stepReady = [user !== null, mode === "manual" ? ip !== null && credential !== null : !countryBad, true, true][step];

  const submit = async () => {
    if (!user) return;
    setBusy(true);
    setError("");
    const options = { expires_at: dateInputToIso(state.expires), is_default: state.isDefault };
    try {
      let allocation: Allocation;
      if (mode === "manual") {
        const body = { user_id: user.id, ip_id: ip!.id, credential_id: credential!.id, ...options };
        allocation = await idempotent(body, (key) => api.post<Allocation>("/allocations", body, { headers: { "Idempotency-Key": key } }));
      } else {
        const body = {
          user_id: user.id,
          ...(state.country ? { country: state.country.toUpperCase() } : {}),
          ...(state.city.trim() ? { city: state.city.trim() } : {}),
          ...(state.ipType ? { ip_type: state.ipType } : {}),
          ...options,
        };
        allocation = await idempotent(body, (key) => api.post<Allocation>("/allocations/auto", body, { headers: { "Idempotency-Key": key } }));
      }
      await queryClient.invalidateQueries();
      onAllocated(allocation);
    } catch (e) {
      setError(errorMessage(t, e));
      if (isTaken(e)) {
        // What was chosen is gone: back to the choice, with lists that show what is free now.
        patch({ step: 1, ip: null, credential: null });
        await queryClient.invalidateQueries();
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={open}
      title={t("allocate.title")}
      // Not while the request is under way: its answer must not arrive at a closed dialog.
      onClose={busy ? () => undefined : onClose}
      footer={
        <>
          {step > 0 ? (
            <Button
              disabled={busy}
              onClick={() => {
                setError("");
                patch({ step: step - 1 });
              }}
            >
              {t("common.back")}
            </Button>
          ) : null}
          <Button disabled={busy} onClick={onClose}>
            {t("common.cancel")}
          </Button>
          {step < STEPS.length - 1 ? (
            <Button
              variant="primary"
              disabled={!stepReady}
              onClick={() => {
                setError("");
                patch({ step: step + 1 });
              }}
            >
              {t("common.continue")}
            </Button>
          ) : (
            <Button variant="primary" disabled={busy} onClick={() => void submit()}>
              {t("allocate.submit")}
            </Button>
          )}
        </>
      }
    >
      <p className="m-0 text-sm text-(--color-fg-muted)">{t("allocate.progress", { step: step + 1, total: STEPS.length, name: t(STEPS[step]!) })}</p>
      {error ? (
        <p role="alert" className="m-0 text-sm text-(--color-danger)">
          {error}
        </p>
      ) : null}

      {step === 0 ? <UserPicker value={user} onChange={(u) => patch({ user: u })} /> : null}

      {step === 1 ? (
        <>
          <RadioGroup<Mode>
            legend={t("allocate.mode")}
            value={mode}
            options={[
              { value: "manual", label: t("allocate.mode.manual") },
              { value: "auto", label: t("allocate.mode.auto") },
            ]}
            onChange={(m) => patch({ mode: m })}
          />
          {mode === "manual" ? (
            <IpAndCredentialPicker ip={ip} credential={credential} onChange={(i, c) => patch({ ip: i, credential: c })} />
          ) : (
            <>
              <p className="m-0 text-sm">{t("allocate.auto.body")}</p>
              <TextField label={t("ips.country")} value={state.country} onChange={(e) => patch({ country: e.target.value })} hint={t("ips.country.hint")} error={countryBad ? t("ips.country.invalid") : undefined} maxLength={2} />
              <TextField label={t("ips.city")} value={state.city} onChange={(e) => patch({ city: e.target.value })} maxLength={100} />
              <SelectField label={t("ips.type")} value={state.ipType} onChange={(e) => patch({ ipType: e.target.value })}>
                <option value="">{t("allocate.auto.anyType")}</option>
                {IP_TYPES.map((type) => (
                  <option key={type} value={type}>
                    {t(`ips.type.${type}` as MessageKey)}
                  </option>
                ))}
              </SelectField>
            </>
          )}
        </>
      ) : null}

      {step === 2 ? (
        <>
          <TextField label={t("allocate.expires")} type="date" value={state.expires} onChange={(e) => patch({ expires: e.target.value })} hint={t("users.expires.hint")} />
          <Switch label={t("allocate.default")} checked={state.isDefault} onChange={(v) => patch({ isDefault: v })} />
          <p className="m-0 text-xs text-(--color-fg-muted)">{t("allocate.default.hint")}</p>
        </>
      ) : null}

      {step === 3 ? (
        <dl className="m-0 grid grid-cols-1 gap-3 text-sm sm:grid-cols-2">
          <Summary label={t("devices.user")} value={user?.username ?? ""} />
          <Summary label={t("allocations.ip")} value={mode === "manual" ? (ip?.address ?? "") : t("allocate.summary.auto", { filter: [state.country.toUpperCase(), state.city.trim(), state.ipType ? t(`ips.type.${state.ipType}` as MessageKey) : ""].filter(Boolean).join(" · ") || t("allocate.summary.any") })} />
          {mode === "manual" ? <Summary label={t("allocations.credential")} value={`${credential?.label ?? ""} · ${ip?.node_name ?? ""}`} /> : null}
          <Summary label={t("allocate.expires")} value={state.expires ? formatDate(lang, dateInputToIso(state.expires)) : t("allocate.summary.noExpiry")} />
          <Summary label={t("allocations.default")} value={t(state.isDefault ? "common.yes" : "common.no")} />
        </dl>
      ) : null}
    </Dialog>
  );
}

function Summary({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex flex-col gap-1">
      <dt className="text-xs text-(--color-fg-muted)">{label}</dt>
      <dd className="m-0 font-semibold break-all">{value}</dd>
    </div>
  );
}
