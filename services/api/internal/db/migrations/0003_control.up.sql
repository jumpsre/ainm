CREATE TABLE policies (
  id uuid PRIMARY KEY, name text NOT NULL, config jsonb NOT NULL,
  is_default boolean NOT NULL DEFAULT false, version bigint NOT NULL DEFAULT 1,
  updated_by uuid REFERENCES admins, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uq_policy_default ON policies (is_default) WHERE is_default;
CREATE TABLE config_versions (
  user_id uuid REFERENCES users, version bigint CHECK (version > 0), content_hash text, reason text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (user_id,version)
);
CREATE TABLE audit_logs (
  id uuid PRIMARY KEY, occurred_at timestamptz NOT NULL DEFAULT now(),
  actor_type text NOT NULL CHECK (actor_type IN ('admin','system')), actor_id uuid, actor_name text NOT NULL,
  action text NOT NULL, resource_type text NOT NULL, resource_id text, before jsonb, after jsonb,
  source_ip inet, request_id text NOT NULL, result text NOT NULL CHECK (result IN ('success','failure'))
);
CREATE INDEX audit_logs_order ON audit_logs (occurred_at DESC,id DESC);
CREATE TABLE settings (
  id boolean PRIMARY KEY DEFAULT true CHECK (id), site_name text NOT NULL DEFAULT 'AI Network Manager',
  expiry_reminder_days integer NOT NULL DEFAULT 7 CHECK (expiry_reminder_days BETWEEN 1 AND 90),
  revoke_alert_minutes integer NOT NULL DEFAULT 30 CHECK (revoke_alert_minutes BETWEEN 1 AND 10080),
  user_ip_retention_days integer NOT NULL DEFAULT 0 CHECK (user_ip_retention_days BETWEEN 0 AND 365),
  version bigint NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO settings DEFAULT VALUES;
CREATE TABLE idempotency_keys (
  admin_id uuid REFERENCES admins, key text, operation text NOT NULL, request_hash bytea NOT NULL,
  response_status integer, response_body jsonb, created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (admin_id,key)
);
GRANT SELECT, INSERT, UPDATE, DELETE ON policies, config_versions, settings, idempotency_keys TO anm_app;
REVOKE ALL ON audit_logs FROM PUBLIC, anm_app;
GRANT SELECT, INSERT ON audit_logs TO anm_app;
