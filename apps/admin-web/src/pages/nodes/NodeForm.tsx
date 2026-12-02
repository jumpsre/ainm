import type { ReactNode } from "react";
import { api, type Schemas } from "../../api/client";
import { FormDialog } from "../../components/app/FormDialog";
import { SelectField, Switch, TextField } from "../../components/ui";
import { useT, type MessageKey } from "../../i18n";
import { expiryToSend } from "../../lib/format";
import { useFormState } from "../../lib/useFormState";
import { PROTOCOLS, ciphersOf, fieldsOfNode, networksOf, securitiesOf, transportOf, validateNode, visibleFields, withProtocol, type Node, type NodeFields, type Protocol, type TransportField } from "./protocols";

export type NodeBody = Omit<Schemas["NodeCreate"], "protocol">;

const FINGERPRINTS = ["chrome", "firefox", "safari", "edge", "ios", "android", "random"];
const FLOWS = ["xtls-rprx-vision"];

/**
 * Adds a node, or edits one when `node` is given. Only the settings that
 * apply to the chosen protocol are shown, and only those are saved. The
 * protocol of an existing node cannot be changed: its credentials are of
 * that protocol.
 */
export function NodeFormDialog({
  open,
  node,
  onSubmit,
  onClose,
}: {
  open: boolean;
  node?: Node;
  /** Saves. `version` is the one the form was filled from. */
  onSubmit: (protocol: Protocol, body: NodeBody, version: number) => Promise<void>;
  onClose: () => void;
}) {
  const t = useT();
  const { form, setForm, set, base, fill } = useFormState(open, node, fieldsOfNode);
  const text = (key: keyof NodeFields) => (e: { target: { value: string } }) => set(key, e.target.value as never);
  const errors = validateNode(form);
  // A field that was never filled in is not shouted at; the Save button is simply off.
  const shownError = (key: keyof NodeFields) => (errors[key] && (form[key] !== "" || key === "network") ? t(errors[key]) : undefined);
  const shown = visibleFields(form);
  // What keeps the form from being saved and is not already said next to its field: said next to the Save button.
  const shownBesideField: Array<keyof NodeFields> = ["network", "wsPath", "realityShortId", "serverAddress", "serverPort"];
  const firstError = (Object.keys(errors) as Array<keyof NodeFields>).filter((key) => !(shownBesideField.includes(key) && shownError(key))).map((key) => errors[key])[0];

  const controls: Record<TransportField, () => ReactNode> = {
    cipher: () => (
      <SelectField key="cipher" label={t(form.protocol === "vmess" ? "nodes.cipher.vmess" : "nodes.cipher")} value={form.cipher} onChange={text("cipher")}>
        {form.protocol === "shadowsocks" ? <option value="">{t("common.choose")}</option> : null}
        {ciphersOf(form.protocol)
          // A method this list does not know, from an imported node, is kept and shown.
          .concat(ciphersOf(form.protocol).includes(form.cipher) || form.cipher === "" ? [] : [form.cipher])
          .map((c) => (
          <option key={c} value={c}>
            {c}
          </option>
        ))}
      </SelectField>
    ),
    network: () => (
      <SelectField key="network" label={t("nodes.network")} value={form.network} onChange={text("network")} error={shownError("network")}>
        {networksOf(form.protocol).map((n) => (
          <option key={n} value={n}>
            {t(`nodes.network.${n}` as MessageKey)}
          </option>
        ))}
      </SelectField>
    ),
    wsPath: () => <TextField key="wsPath" label={t("nodes.wsPath")} value={form.wsPath} onChange={text("wsPath")} error={shownError("wsPath")} maxLength={512} />,
    wsHost: () => <TextField key="wsHost" label={t("nodes.wsHost")} value={form.wsHost} onChange={text("wsHost")} maxLength={253} />,
    grpcServiceName: () => <TextField key="grpc" label={t("nodes.grpcServiceName")} value={form.grpcServiceName} onChange={text("grpcServiceName")} maxLength={128} />,
    security: () => (
      <SelectField key="security" label={t("nodes.security")} value={form.security} onChange={text("security")}>
        {securitiesOf(form.protocol).map((s) => (
          <option key={s} value={s}>
            {t(`nodes.security.${s}` as MessageKey)}
          </option>
        ))}
      </SelectField>
    ),
    sni: () => <TextField key="sni" label={t("nodes.sni")} value={form.sni} onChange={text("sni")} hint={t("nodes.sni.hint")} maxLength={253} />,
    realityPublicKey: () => <TextField key="pbk" label={t("nodes.realityPublicKey")} value={form.realityPublicKey} onChange={text("realityPublicKey")} hint={t("nodes.realityPublicKey.hint")} maxLength={128} />,
    realityShortId: () => <TextField key="sid" label={t("nodes.realityShortId")} value={form.realityShortId} onChange={text("realityShortId")} error={shownError("realityShortId")} maxLength={16} />,
    fingerprint: () => (
      <SelectField key="fp" label={t("nodes.fingerprint")} value={form.fingerprint} onChange={text("fingerprint")}>
        <option value="">{t("nodes.default")}</option>
        {FINGERPRINTS.concat(FINGERPRINTS.includes(form.fingerprint) || form.fingerprint === "" ? [] : [form.fingerprint]).map((f) => (
          <option key={f} value={f}>
            {f}
          </option>
        ))}
      </SelectField>
    ),
    alpn: () => <TextField key="alpn" label={t("nodes.alpn")} value={form.alpn} onChange={text("alpn")} hint={t("nodes.alpn.hint")} maxLength={100} />,
    allowInsecure: () => <Switch key="insecure" label={t("nodes.allowInsecure")} checked={form.allowInsecure} onChange={(v) => set("allowInsecure", v)} />,
    flow: () => (
      <SelectField key="flow" label={t("nodes.flow")} value={form.flow} onChange={text("flow")}>
        <option value="">{t("nodes.flow.none")}</option>
        {FLOWS.concat(FLOWS.includes(form.flow) || form.flow === "" ? [] : [form.flow]).map((f) => (
          <option key={f} value={f}>
            {f}
          </option>
        ))}
      </SelectField>
    ),
  };

  return (
    <FormDialog
      open={open}
      title={t(node ? "nodes.edit" : "nodes.add")}
      invalid={Object.keys(errors).length > 0}
      invalidReason={firstError ? t(firstError) : undefined}
      onClose={onClose}
      onLoadLatest={base ? async () => fill(await api.get<Node>(`/nodes/${base.id}`)) : undefined}
      onSubmit={() =>
        onSubmit(
          form.protocol,
          {
            name: form.name.trim(),
            group_name: form.groupName.trim(),
            server_address: form.serverAddress.trim(),
            server_port: Number(form.serverPort),
            transport: transportOf(form),
            expires_at: expiryToSend(form.expires, base?.expires_at),
            note: form.note,
          },
          base?.version ?? 0,
        )
      }
    >
      <TextField label={t("nodes.name")} value={form.name} onChange={text("name")} maxLength={100} required />
      <TextField label={t("nodes.group")} value={form.groupName} onChange={text("groupName")} maxLength={100} />
      {node ? (
        <p className="m-0 text-sm">
          <span className="text-(--color-fg-muted)">{t("nodes.protocol")}</span> <span className="font-semibold">{t(`nodes.protocol.${form.protocol}` as MessageKey)}</span>
        </p>
      ) : (
        <SelectField label={t("nodes.protocol")} value={form.protocol} onChange={(e) => setForm(withProtocol(form, e.target.value as Protocol))}>
          {PROTOCOLS.map((p) => (
            <option key={p} value={p}>
              {t(`nodes.protocol.${p}` as MessageKey)}
            </option>
          ))}
        </SelectField>
      )}
      <TextField label={t("nodes.address")} value={form.serverAddress} onChange={text("serverAddress")} hint={t("nodes.address.hint")} error={shownError("serverAddress")} maxLength={253} autoComplete="off" required />
      <TextField label={t("nodes.port")} value={form.serverPort} onChange={text("serverPort")} inputMode="numeric" error={shownError("serverPort")} maxLength={5} required />
      <p className="m-0 rounded-sm bg-(--color-surface-2) px-3 py-2 text-sm">
        <span className="font-semibold">{t("nodes.egress")}</span> {node ? t("nodes.egress.count", { count: node.ip_count }) : t("nodes.egress.later")}
      </p>
      {shown.map((field) => controls[field]())}
      <TextField label={t("ips.expires")} type="date" value={form.expires} onChange={text("expires")} hint={t("users.expires.hint")} />
      <TextField label={t("users.note")} value={form.note} onChange={text("note")} maxLength={1000} />
    </FormDialog>
  );
}
