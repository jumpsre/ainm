-- anm_app is a cluster-wide privilege group. Provision the service login as
-- a member of this group and keep the migration owner's credentials separate.
DO $$ BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'anm_app') THEN
    CREATE ROLE anm_app NOLOGIN;
  END IF;
END $$;
GRANT USAGE ON SCHEMA public TO anm_app;

CREATE TABLE roles (
  id uuid PRIMARY KEY,
  name text NOT NULL UNIQUE,
  role_permissions text[] NOT NULL
);
INSERT INTO roles VALUES
 ('019aa000-0000-7000-8000-000000000001','super_admin', ARRAY[
    'dashboard:read', 'user:read', 'user:write', 'device:read',
    'device:write', 'ip:read', 'ip:write', 'node:read',
    'node:write', 'credential:read', 'credential:write', 'credential:reveal',
    'allocation:read', 'allocation:write', 'policy:read', 'policy:write',
    'audit:read', 'audit:export', 'admin:manage', 'system:read',
    'system:write'
  ]),
 ('019aa000-0000-7000-8000-000000000002','user_admin', ARRAY[
    'dashboard:read', 'user:read', 'user:write', 'device:read',
    'device:write', 'ip:read', 'node:read', 'credential:read',
    'allocation:read', 'allocation:write', 'policy:read'
  ]),
 ('019aa000-0000-7000-8000-000000000003','network_admin', ARRAY[
    'dashboard:read', 'user:read', 'device:read', 'ip:read',
    'ip:write', 'node:read', 'node:write', 'credential:read',
    'credential:write', 'credential:reveal', 'allocation:read', 'allocation:write',
    'policy:read', 'policy:write'
  ]),
 ('019aa000-0000-7000-8000-000000000004','ops_admin', ARRAY[
    'dashboard:read', 'user:read', 'device:read', 'ip:read',
    'node:read', 'credential:read', 'allocation:read', 'policy:read',
    'audit:read', 'system:read'
  ]),
 ('019aa000-0000-7000-8000-000000000005','auditor', ARRAY[
    'dashboard:read', 'user:read', 'device:read', 'ip:read',
    'node:read', 'credential:read', 'allocation:read', 'policy:read',
    'audit:read', 'audit:export', 'system:read'
  ]);

CREATE TABLE admins (
  id uuid PRIMARY KEY, username text NOT NULL, display_name text NOT NULL DEFAULT '',
  password_hash text NOT NULL, must_change_password boolean NOT NULL DEFAULT true,
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','disabled')),
  totp_secret_enc bytea, totp_enabled_at timestamptz, totp_last_step bigint,
  last_login_at timestamptz, version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uq_admin_username ON admins (lower(username));

CREATE TABLE admin_roles (
  admin_id uuid REFERENCES admins ON DELETE CASCADE,
  role_id uuid REFERENCES roles,
  PRIMARY KEY (admin_id, role_id)
);

CREATE TABLE admin_sessions (
  id uuid PRIMARY KEY, admin_id uuid NOT NULL REFERENCES admins ON DELETE CASCADE,
  session_hash bytea NOT NULL UNIQUE, csrf_hash bytea,
  stage text NOT NULL CHECK (stage IN ('password_change','totp_setup','totp','authenticated')),
  source_ip inet, user_agent text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(), last_seen_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL, reauthenticated_at timestamptz, revoked_at timestamptz
);
CREATE TABLE admin_recovery_codes (
  id uuid PRIMARY KEY, admin_id uuid NOT NULL REFERENCES admins ON DELETE CASCADE,
  code_hash text NOT NULL, used_at timestamptz
);
CREATE TABLE login_logs (
  id uuid PRIMARY KEY, occurred_at timestamptz NOT NULL DEFAULT now(),
  subject_type text NOT NULL CHECK (subject_type IN ('admin','user')), subject_id uuid,
  login_name text NOT NULL, result text NOT NULL CHECK (result IN ('success','failure')),
  reason text NOT NULL DEFAULT '', source_ip inet, user_agent text NOT NULL DEFAULT ''
);
CREATE TABLE users (
  id uuid PRIMARY KEY, username text NOT NULL, email text, display_name text NOT NULL DEFAULT '',
  password_hash text NOT NULL, must_change_password boolean NOT NULL DEFAULT true,
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','disabled')),
  disabled_reason text, expires_at timestamptz, device_limit integer NOT NULL DEFAULT 3 CHECK (device_limit BETWEEN 1 AND 100),
  traffic_quota_bytes bigint CHECK (traffic_quota_bytes >= 0), note text NOT NULL DEFAULT '', last_login_at timestamptz,
  version bigint NOT NULL DEFAULT 1, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uq_user_username ON users (lower(username));
CREATE UNIQUE INDEX uq_user_email ON users (lower(email));
CREATE TABLE devices (
  id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users, install_id text NOT NULL, public_key bytea NOT NULL,
  name text NOT NULL, os text NOT NULL, arch text NOT NULL, client_version text NOT NULL,
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','disabled','unbound')),
  last_seen_at timestamptz, last_ip inet, version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, install_id), UNIQUE (id, user_id)
);
CREATE TABLE user_sessions (
  id uuid PRIMARY KEY, user_id uuid NOT NULL, device_id uuid NOT NULL,
  refresh_token_hash bytea NOT NULL UNIQUE, family_id uuid NOT NULL, generation bigint NOT NULL CHECK (generation >= 0),
  created_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz NOT NULL, revoked_at timestamptz, revoke_reason text,
  FOREIGN KEY (device_id,user_id) REFERENCES devices (id,user_id)
);
GRANT SELECT ON roles TO anm_app;
GRANT SELECT, INSERT ON login_logs TO anm_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON admins, admin_roles, admin_sessions, admin_recovery_codes, users, devices, user_sessions TO anm_app;
