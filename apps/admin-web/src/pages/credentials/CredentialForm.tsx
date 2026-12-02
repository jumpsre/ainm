import { api, ApiError, type Schemas } from "../../api/client";
import { FormDialog } from "../../components/app/FormDialog";
import { SelectField, TextField } from "../../components/ui";
import { useT } from "../../i18n";
import { useFormState } from "../../lib/useFormState";
import { hasUsername, secretIsUuid } from "../nodes/protocols";

type Credential = Schemas["Credential"];
type Node = Schemas["Node"];

const UUID = /^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/;

/** The credential as the server has it now. The API has no single-credential read, so it is found in its node's list. */
async function latest(credential: Credential): Promise<Credential> {
  let cursor: string | null | undefined;
  for (let page = 0; page < 10; page++) {
    const res = await api.get<Schemas["CredentialPage"]>("/credentials", { query: { node_id: credential.node_id, page_size: 100, cursor } });
    const found = res.items.find((c) => c.id === credential.id);
    if (found) return found;
    cursor = res.next_cursor;
    if (!cursor) break;
  }
  throw new ApiError("NOT_FOUND", 404);
}

function fieldsOf(credential?: Credential) {
  return {
    nodeId: credential?.node_id ?? "",
    label: credential?.label ?? "",
    username: credential?.username ?? "",
    // Never filled from the server: the form only ever holds a secret the admin typed.
    secret: "",
    note: credential?.note ?? "",
  };
}

/**
 * Adds a credential by hand, or edits one when `credential` is given. The
 * platform only reads from the proxy servers: the credential must already
 * exist there, and what is entered here is what users will connect with.
 */
export function CredentialFormDialog({
  open,
  credential,
  nodes,
  nodesFailed,
  onSubmit,
  onClose,
}: {
  open: boolean;
  credential?: Credential;
  nodes: Node[];
  /** True when the list of nodes could not be loaded. */
  nodesFailed?: boolean;
  onSubmit: (body: Schemas["CredentialCreate"], version: number) => Promise<void>;
  onClose: () => void;
}) {
  const t = useT();
  const { form, set, base, fill } = useFormState(open, credential, fieldsOf);
  const text = (key: keyof typeof form) => (e: { target: { value: string } }) => set(key, e.target.value);
  const node = nodes.find((n) => n.id === form.nodeId);
  const withUsername = node ? hasUsername(node.protocol) : Boolean(credential?.username);
  const secretRequired = !credential;
  // A secret is saved exactly as typed. One made of spaces only is a slip, not a secret.
  const secretBlank = form.secret !== "" && form.secret.trim() === "";
  const secretBad = !secretBlank && form.secret !== "" && node !== undefined && secretIsUuid(node.protocol) && !UUID.test(form.secret);
  const invalid = form.nodeId === "" || (secretRequired && form.secret === "") || secretBlank || secretBad;

  return (
    <FormDialog
      open={open}
      title={t(credential ? "credentials.edit" : "credentials.add")}
      invalid={invalid}
      onClose={onClose}
      onLoadLatest={base ? async () => fill(await latest(base)) : undefined}
      onSubmit={() =>
        onSubmit(
          {
            node_id: form.nodeId,
            label: form.label.trim(),
            username: withUsername && form.username.trim() !== "" ? form.username.trim() : null,
            secret: form.secret,
            note: form.note,
          },
          base?.version ?? 0,
        )
      }
    >
      <p className="m-0 text-sm">{t("credentials.manual.body")}</p>
      {credential ? (
        <p className="m-0 text-sm">
          <span className="text-(--color-fg-muted)">{t("allocations.node")}</span> <span className="font-semibold">{credential.node_name}</span>
        </p>
      ) : (
        <SelectField label={t("allocations.node")} value={form.nodeId} onChange={text("nodeId")} error={nodesFailed ? t("nodes.listFailed") : nodes.length === 0 ? t("nodes.listEmpty") : undefined} required>
          <option value="">{t("common.choose")}</option>
          {nodes.map((n) => (
            <option key={n.id} value={n.id}>
              {n.name}
            </option>
          ))}
        </SelectField>
      )}
      <TextField label={t("credentials.label")} value={form.label} onChange={text("label")} hint={t("credentials.label.hint")} maxLength={100} />
      {withUsername ? <TextField label={t("login.username")} value={form.username} onChange={text("username")} autoComplete="off" maxLength={128} /> : null}
      <TextField
        label={t(credential ? "credentials.secret.new" : "credentials.secret")}
        type="password"
        value={form.secret}
        onChange={text("secret")}
        hint={credential ? t("credentials.secret.keep") : node && secretIsUuid(node.protocol) ? t("credentials.secret.uuid") : t("credentials.secret.hint")}
        error={secretBlank ? t("credentials.secret.blank") : secretBad ? t("credentials.secret.uuid.invalid") : undefined}
        autoComplete="new-password"
        maxLength={512}
        required={secretRequired}
      />
      <TextField label={t("users.note")} value={form.note} onChange={text("note")} maxLength={1000} />
    </FormDialog>
  );
}
