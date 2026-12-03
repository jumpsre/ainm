CREATE TABLE panels (
 id uuid PRIMARY KEY, name text NOT NULL, base_url text NOT NULL, token_enc bytea NOT NULL,
 server_address text NOT NULL, enabled boolean NOT NULL DEFAULT true, note text NOT NULL DEFAULT '',
 xui_version text NOT NULL, last_sync_at timestamptz, last_attempt_at timestamptz,
 last_sync_ok boolean, last_sync_error text, version bigint NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now()
);
GRANT SELECT, INSERT, UPDATE, DELETE ON panels TO anm_app;
ALTER TABLE nodes ADD COLUMN panel_id uuid REFERENCES panels, ADD COLUMN inbound_id bigint,
 ADD COLUMN upstream_state text NOT NULL DEFAULT 'unknown' CHECK(upstream_state IN ('unknown','ok','disabled','missing')),
 ADD COLUMN retired boolean NOT NULL DEFAULT false, ADD UNIQUE(panel_id,inbound_id);
ALTER TABLE proxy_credentials ADD COLUMN upstream_email text, ADD UNIQUE(node_id,upstream_email);
ALTER TABLE settings ADD COLUMN sync_interval_seconds integer NOT NULL DEFAULT 60 CHECK(sync_interval_seconds BETWEEN 30 AND 3600);
UPDATE roles SET role_permissions=array_append(role_permissions,'panel:read');
UPDATE roles SET role_permissions=array_append(role_permissions,'panel:write') WHERE name IN ('super_admin','network_admin');
