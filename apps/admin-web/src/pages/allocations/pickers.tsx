import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { api, type Schemas } from "../../api/client";
import { QueryState } from "../../components/app/QueryState";
import { EmptyState, Pagination, RadioGroup, TextField } from "../../components/ui";
import { useT } from "../../i18n";
import { useCursorList } from "../../lib/useCursorList";
import { useDebounced } from "../../lib/useDebounced";
import { ipPlace, type Ip } from "../ips/shared";

type User = Schemas["User"];
type Credential = Schemas["Credential"];

/**
 * Whether a credential can be given to a user: it works on the proxy
 * server as far as the platform knows. One that is disabled, expired, out
 * of traffic or gone there would be refused by the server anyway.
 */
export const allocatable = (credential: Credential) => credential.upstream_state === "ok" || credential.upstream_state === "unknown";

/** Finds a user by name and picks one. */
export function UserPicker({ value, onChange }: { value: User | null; onChange: (user: User) => void }) {
  const t = useT();
  const [q, setQ] = useState("");
  const list = useCursorList<User>("/users", { q: useDebounced(q.trim()), status: "active" }, 8);
  return (
    <div className="flex flex-col gap-3">
      <TextField label={t("allocate.user.search")} type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("users.search.placeholder")} maxLength={100} />
      <QueryState query={list.query} isEmpty={(d) => d.items.length === 0} empty={<EmptyState title={t("common.noMatches")} />}>
        {() => (
          <>
            {value && !list.items.some((u) => u.id === value.id) ? <p className="m-0 text-sm font-semibold">{t("allocate.selected", { name: value.username })}</p> : null}
            <RadioGroup
              legend={t("allocate.user.choose")}
              value={value?.id ?? ""}
              options={list.items.map((u) => ({ value: u.id, label: u.display_name ? `${u.username} · ${u.display_name}` : u.username }))}
              onChange={(id) => onChange(list.items.find((u) => u.id === id)!)}
            />
            <Pagination hasPrevious={list.hasPrevious} hasNext={list.hasNext} onPrevious={list.goPrevious} onNext={list.goNext} />
          </>
        )}
      </QueryState>
    </div>
  );
}

/**
 * Picks an available IP, then a free credential on that IP's node: an
 * allocation needs both.
 */
export function IpAndCredentialPicker({
  ip,
  credential,
  onChange,
}: {
  ip: Ip | null;
  credential: Credential | null;
  onChange: (ip: Ip | null, credential: Credential | null) => void;
}) {
  const t = useT();
  const [q, setQ] = useState("");
  const list = useCursorList<Ip>("/ips", { q: useDebounced(q.trim()), status: "available" }, 8);
  const credentials = useQuery({
    queryKey: ["/credentials", "free", ip?.node_id],
    queryFn: ({ signal }) => api.get<Schemas["CredentialPage"]>("/credentials", { query: { node_id: ip!.node_id, allocated: false, page_size: 100 }, signal }),
    enabled: Boolean(ip?.node_id),
  });
  return (
    <div className="flex flex-col gap-3">
      <TextField label={t("allocate.ip.search")} type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("ips.search.placeholder")} maxLength={100} />
      <QueryState query={list.query} isEmpty={(d) => d.items.length === 0} empty={<EmptyState title={t("allocate.ip.none")} />}>
        {() => (
          <>
            {ip && !list.items.some((i) => i.id === ip.id) ? <p className="m-0 text-sm font-semibold">{t("allocate.selected", { name: ip.address })}</p> : null}
            <RadioGroup
              legend={t("allocate.ip.choose")}
              value={ip?.id ?? ""}
              options={list.items.map((i) => ({
                value: i.id,
                label: (
                  <span className="flex flex-wrap items-center gap-2">
                    <span className="font-mono font-semibold">{i.address}</span>
                    <span className="text-xs text-(--color-fg-muted)">{[i.label, ipPlace(i), i.node_name ?? t("allocate.ip.noNode")].filter((x) => x && x !== "—").join(" · ")}</span>
                  </span>
                ),
              }))}
              onChange={(id) => onChange(list.items.find((i) => i.id === id)!, null)}
            />
            <Pagination hasPrevious={list.hasPrevious} hasNext={list.hasNext} onPrevious={list.goPrevious} onNext={list.goNext} />
          </>
        )}
      </QueryState>
      {ip && !ip.node_id ? (
        <p role="alert" className="m-0 text-sm text-(--color-danger)">
          {t("allocate.ip.linkFirst")}
        </p>
      ) : null}
      {ip?.node_id ? (
        <QueryState query={credentials} isEmpty={(d) => d.items.filter(allocatable).length === 0} empty={<EmptyState title={t("allocate.credential.none")} body={t("allocate.credential.none.body")} />}>
          {(data) => (
            <RadioGroup
              legend={t("allocate.credential.choose", { node: ip.node_name ?? "" })}
              value={credential?.id ?? ""}
              options={data.items.filter(allocatable).map((c) => ({ value: c.id, label: c.username ? `${c.label} · ${c.username}` : c.label || c.id }))}
              onChange={(id) => onChange(ip, data.items.find((c) => c.id === id)!)}
            />
          )}
        </QueryState>
      ) : null}
    </div>
  );
}
