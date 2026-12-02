import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, type Schemas } from "../../api/client";
import { errorMessage } from "../../api/errors";
import { Button, Dialog, TextField } from "../../components/ui";
import { useT } from "../../i18n";
import { dateInputToIso } from "../../lib/format";
import { useIdempotent } from "../../lib/useIdempotencyKey";
import type { Ip } from "../ips/shared";
import { isTaken } from "./AllocateWizard";
import { IpAndCredentialPicker } from "./pickers";

type Allocation = Schemas["Allocation"];
type Credential = Schemas["Credential"];

/**
 * Gives a user another IP in place of one they have. The new allocation
 * becomes the default; the old one keeps working until it is reclaimed.
 */
export function ReplaceDialog({ allocation, onClose, onReplaced }: { allocation: Allocation | null; onClose: () => void; onReplaced: (created: Allocation, old: Allocation) => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const idempotent = useIdempotent(allocation?.id);
  const [ip, setIp] = useState<Ip | null>(null);
  const [credential, setCredential] = useState<Credential | null>(null);
  const [expires, setExpires] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [shown, setShown] = useState(allocation);
  if (allocation !== shown) {
    setShown(allocation);
    setIp(null);
    setCredential(null);
    setExpires("");
    setError("");
  }

  const submit = async () => {
    if (!allocation || !ip || !credential) return;
    setBusy(true);
    setError("");
    try {
      const body = { ip_id: ip.id, credential_id: credential.id, expires_at: dateInputToIso(expires) };
      const created = await idempotent(body, (key) => api.post<Allocation>(`/allocations/${allocation.id}/replace`, body, { headers: { "Idempotency-Key": key } }));
      await queryClient.invalidateQueries();
      onReplaced(created, allocation);
    } catch (e) {
      setError(errorMessage(t, e));
      if (isTaken(e)) {
        setIp(null);
        setCredential(null);
        await queryClient.invalidateQueries();
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={allocation !== null}
      title={t("replace.title", { address: allocation?.ip_address ?? "", username: allocation?.username ?? "" })}
      onClose={busy ? () => undefined : onClose}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" disabled={busy || !ip || !credential} onClick={() => void submit()}>
            {t("allocations.replace")}
          </Button>
        </>
      }
    >
      <p className="m-0 text-sm">{t("replace.body")}</p>
      {error ? (
        <p role="alert" className="m-0 text-sm text-(--color-danger)">
          {error}
        </p>
      ) : null}
      {allocation ? (
        <IpAndCredentialPicker
          ip={ip}
          credential={credential}
          onChange={(i, c) => {
            setIp(i);
            setCredential(c);
          }}
        />
      ) : null}
      <TextField label={t("allocate.expires")} type="date" value={expires} onChange={(e) => setExpires(e.target.value)} hint={t("users.expires.hint")} />
    </Dialog>
  );
}
