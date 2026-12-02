CREATE TABLE nodes (
  id uuid PRIMARY KEY, name text NOT NULL, group_name text NOT NULL DEFAULT '',
  kind text NOT NULL DEFAULT 'imported' CHECK (kind IN ('imported','xui')),
  assurance text NOT NULL DEFAULT 'low' CHECK (assurance IN ('managed','low')),
  protocol text NOT NULL CHECK (protocol IN ('vless','vmess','trojan','shadowsocks','socks5','http')),
  server_address text NOT NULL, server_port integer NOT NULL CHECK (server_port BETWEEN 1 AND 65535),
  entry_ip inet, transport jsonb NOT NULL DEFAULT '{}', secret_enc bytea,
  status text NOT NULL DEFAULT 'enabled' CHECK (status IN ('enabled','disabled')), expires_at timestamptz,
  last_probe_at timestamptz, last_probe_status text, last_latency_ms integer, last_egress_ip inet,
  note text NOT NULL DEFAULT '', version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE ip_resources (
  id uuid PRIMARY KEY, address inet NOT NULL UNIQUE,
  ip_version integer GENERATED ALWAYS AS (family(address)) STORED,
  CHECK (masklen(address) = CASE family(address) WHEN 4 THEN 32 ELSE 128 END),
  CHECK (NOT (address <<= '::ffff:0:0/96'::inet)),
  label text NOT NULL DEFAULT '', country text NOT NULL DEFAULT '', region text NOT NULL DEFAULT '', city text NOT NULL DEFAULT '',
  asn bigint, isp text NOT NULL DEFAULT '', ip_type text NOT NULL DEFAULT 'other' CHECK (ip_type IN ('residential','datacenter','mobile','other')),
  node_id uuid REFERENCES nodes, bind_address inet, measured_egress_ip inet, last_checked_at timestamptz,
  status text NOT NULL DEFAULT 'pending_check' CHECK (status IN ('pending_check','available','allocated','maintenance','abnormal','disabled','expired')),
  allocation_mode text NOT NULL DEFAULT 'exclusive' CHECK (allocation_mode IN ('exclusive','shared')),
  purchased_at timestamptz, expires_at timestamptz, cost_amount numeric, cost_currency text, note text NOT NULL DEFAULT '',
  version bigint NOT NULL DEFAULT 1, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (id, allocation_mode)
);
CREATE TABLE proxy_credentials (
  id uuid PRIMARY KEY, node_id uuid NOT NULL REFERENCES nodes, label text NOT NULL, username text, secret_enc bytea NOT NULL,
  source text NOT NULL DEFAULT 'manual' CHECK (source IN ('manual','xui')),
  upstream_enabled boolean, upstream_expires_at timestamptz, upstream_quota_bytes bigint, last_synced_at timestamptz,
  upstream_state text NOT NULL DEFAULT 'unknown' CHECK (upstream_state IN ('ok','disabled','expired','depleted','missing','unknown')),
  purpose text NOT NULL DEFAULT 'user' CHECK (purpose IN ('user','probe')), note text NOT NULL DEFAULT '',
  version bigint NOT NULL DEFAULT 1, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (id,node_id)
);
CREATE TABLE ip_allocations (
  id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users, ip_id uuid NOT NULL, node_id uuid NOT NULL REFERENCES nodes,
  mode text NOT NULL DEFAULT 'exclusive', status text NOT NULL CHECK (status IN ('pending','active','revoking','revoked','expired','failed')),
  is_default boolean NOT NULL DEFAULT false, starts_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz,
  credential_id uuid NOT NULL, replaces_allocation_id uuid REFERENCES ip_allocations,
  allocated_by uuid NOT NULL REFERENCES admins, revoked_by uuid REFERENCES admins, revoked_at timestamptz, revoke_reason text,
  upstream_disabled_seen_at timestamptz, upstream_disabled_attested_by uuid REFERENCES admins, upstream_disabled_attested_at timestamptz,
  version bigint NOT NULL DEFAULT 1, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (ip_id,mode) REFERENCES ip_resources (id,allocation_mode),
  FOREIGN KEY (credential_id,node_id) REFERENCES proxy_credentials (id,node_id)
);
CREATE UNIQUE INDEX uq_alloc_exclusive ON ip_allocations (ip_id) WHERE mode='exclusive' AND status IN ('pending','active','revoking');
CREATE UNIQUE INDEX uq_alloc_default ON ip_allocations (user_id) WHERE is_default AND status='active';
CREATE UNIQUE INDEX uq_alloc_user_ip ON ip_allocations (user_id,ip_id) WHERE status IN ('pending','active','revoking');
CREATE UNIQUE INDEX uq_alloc_credential ON ip_allocations (credential_id) WHERE mode='exclusive' AND status IN ('pending','active','revoking');
GRANT SELECT, INSERT, UPDATE, DELETE ON nodes, ip_resources, proxy_credentials, ip_allocations TO anm_app;
