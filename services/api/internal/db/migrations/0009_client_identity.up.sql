CREATE TABLE client_signing_keys (
    purpose text PRIMARY KEY CHECK (purpose IN ('access', 'config')),
    kid uuid NOT NULL UNIQUE,
    seed_enc bytea NOT NULL
);
CREATE TABLE refresh_challenges (
    challenge_hash bytea PRIMARY KEY,
    device_id uuid NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE INDEX refresh_challenges_expiry ON refresh_challenges(expires_at);
CREATE TABLE rotated_refresh_tokens (
    token_hash bytea PRIMARY KEY,
    session_id uuid NOT NULL REFERENCES user_sessions ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);
CREATE INDEX rotated_refresh_expiry ON rotated_refresh_tokens(expires_at);
GRANT SELECT, INSERT ON client_signing_keys TO anm_app;
GRANT SELECT, INSERT, DELETE ON refresh_challenges, rotated_refresh_tokens TO anm_app;
CREATE INDEX user_sessions_family ON user_sessions(family_id);
CREATE INDEX user_sessions_device ON user_sessions(device_id);
CREATE INDEX user_sessions_user ON user_sessions(user_id);
