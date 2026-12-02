import { api, type Schemas } from "../../api/client";
import { FormDialog } from "../../components/app/FormDialog";
import { SelectField, TextField } from "../../components/ui";
import { useT, type MessageKey } from "../../i18n";
import { expiryToSend, isoToDateInput } from "../../lib/format";
import { useFormState } from "../../lib/useFormState";
import { IP_TYPES, looksLikeIp, type Ip, type IpType } from "./shared";

type Node = Schemas["Node"];
export type IpFields = Omit<Schemas["IpCreate"], "address">;

function fieldsOf(ip?: Ip) {
  return {
    address: ip?.address ?? "",
    label: ip?.label ?? "",
    country: ip?.country ?? "",
    region: ip?.region ?? "",
    city: ip?.city ?? "",
    asn: ip?.asn === null || ip?.asn === undefined ? "" : String(ip.asn),
    isp: ip?.isp ?? "",
    ipType: (ip?.ip_type ?? "other") as IpType,
    nodeId: ip?.node_id ?? "",
    expires: isoToDateInput(ip?.expires_at),
    note: ip?.note ?? "",
  };
}

/**
 * Adds an IP resource, or edits one when `ip` is given. The address is
 * what identifies the resource, so the edit form does not offer it.
 */
export function IpFormDialog({
  open,
  ip,
  nodes,
  nodesFailed,
  onSubmit,
  onClose,
}: {
  open: boolean;
  ip?: Ip;
  /** The nodes the IP can be the egress of. */
  nodes: Node[];
  /** True when the list of nodes could not be loaded. */
  nodesFailed?: boolean;
  /** Saves. `version` is the one the form was filled from. */
  onSubmit: (address: string, fields: IpFields, version: number) => Promise<void>;
  onClose: () => void;
}) {
  const t = useT();
  const { form, set, base, fill } = useFormState(open, ip, fieldsOf);
  const text = (key: keyof typeof form) => (e: { target: { value: string } }) => set(key, e.target.value as never);

  const address = form.address.trim();
  const addressBad = !ip && address !== "" && !looksLikeIp(address);
  const countryBad = form.country !== "" && !/^[A-Za-z]{2}$/.test(form.country);
  const asnBad = form.asn.trim() !== "" && !(/^\d{1,10}$/.test(form.asn.trim()) && Number(form.asn) <= 4294967295);
  const invalid = (!ip && !looksLikeIp(address)) || countryBad || asnBad;

  return (
    <FormDialog
      open={open}
      title={t(ip ? "ips.edit" : "ips.add")}
      invalid={invalid}
      onClose={onClose}
      onLoadLatest={base ? async () => fill(await api.get<Ip>(`/ips/${base.id}`)) : undefined}
      onSubmit={() =>
        onSubmit(
          address,
          {
            label: form.label.trim(),
            country: form.country.toUpperCase(),
            region: form.region.trim(),
            city: form.city.trim(),
            asn: form.asn.trim() === "" ? null : Number(form.asn),
            isp: form.isp.trim(),
            ip_type: form.ipType,
            node_id: form.nodeId === "" ? null : form.nodeId,
            expires_at: expiryToSend(form.expires, base?.expires_at),
            note: form.note,
          },
          base?.version ?? 0,
        )
      }
    >
      {ip ? null : (
        <TextField label={t("ips.address")} value={form.address} onChange={text("address")} hint={t("ips.address.hint")} error={addressBad ? t("ips.address.invalid") : undefined} autoComplete="off" maxLength={64} required />
      )}
      <TextField label={t("ips.label")} value={form.label} onChange={text("label")} hint={t("ips.label.hint")} maxLength={100} />
      <SelectField label={t("ips.node")} value={form.nodeId} onChange={text("nodeId")} hint={t("ips.node.hint")} error={nodesFailed ? t("nodes.listFailed") : undefined}>
        <option value="">{t("ips.node.none")}</option>
        {/* The node the IP has stays choosable when the list does not hold it. */}
        {base?.node_id && !nodes.some((n) => n.id === base.node_id) ? <option value={base.node_id}>{base.node_name ?? base.node_id}</option> : null}
        {nodes.map((n) => (
          <option key={n.id} value={n.id}>
            {n.name}
          </option>
        ))}
      </SelectField>
      <SelectField label={t("ips.type")} value={form.ipType} onChange={text("ipType")}>
        {IP_TYPES.map((type) => (
          <option key={type} value={type}>
            {t(`ips.type.${type}` as MessageKey)}
          </option>
        ))}
      </SelectField>
      <TextField label={t("ips.country")} value={form.country} onChange={text("country")} hint={t("ips.country.hint")} error={countryBad ? t("ips.country.invalid") : undefined} maxLength={2} />
      <TextField label={t("ips.region")} value={form.region} onChange={text("region")} maxLength={100} />
      <TextField label={t("ips.city")} value={form.city} onChange={text("city")} maxLength={100} />
      <TextField label={t("ips.asn")} value={form.asn} onChange={text("asn")} inputMode="numeric" error={asnBad ? t("ips.asn.invalid") : undefined} maxLength={10} />
      <TextField label={t("ips.isp")} value={form.isp} onChange={text("isp")} maxLength={200} />
      <TextField label={t("ips.expires")} type="date" value={form.expires} onChange={text("expires")} hint={t("users.expires.hint")} />
      <TextField label={t("users.note")} value={form.note} onChange={text("note")} maxLength={1000} />
    </FormDialog>
  );
}
