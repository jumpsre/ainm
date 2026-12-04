-- Every user now owns configuration history, even before their first login.
ALTER TABLE config_versions DROP CONSTRAINT config_versions_user_id_fkey,
 ADD CONSTRAINT config_versions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users ON DELETE CASCADE;

CREATE TABLE client_events (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
 session_id uuid,
 event text NOT NULL,
 data jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT coalesce(nullif(current_setting('anm.event_time',true),'')::timestamptz,clock_timestamp())
);
CREATE INDEX client_events_user_cursor ON client_events(user_id,id);
CREATE INDEX client_events_retention ON client_events(created_at);
GRANT SELECT,INSERT,DELETE ON client_events TO anm_app;

ALTER TABLE devices ADD COLUMN config_ack jsonb, ADD COLUMN config_ack_at timestamptz;

CREATE FUNCTION notify_client_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM pg_notify('anm_client_events',NEW.user_id::text);
 RETURN NULL;
END $$;
CREATE TRIGGER client_event_notify AFTER INSERT ON client_events FOR EACH ROW EXECUTE FUNCTION notify_client_event();

CREATE FUNCTION config_version_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO client_events(user_id,event,data) VALUES(NEW.user_id,'config.changed',jsonb_build_object('version',NEW.version,'reason',NEW.reason));
 RETURN NULL;
END $$;
CREATE TRIGGER config_version_event AFTER INSERT ON config_versions FOR EACH ROW EXECUTE FUNCTION config_version_event();

CREATE FUNCTION initial_config_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 -- Serialize the user's first visible policy with policy.replace, which locks
 -- the default policy before collecting the users that need new versions.
 PERFORM id FROM policies WHERE is_default FOR SHARE;
 INSERT INTO config_versions(user_id,version,reason) VALUES(NEW.id,1,'user.create');
 RETURN NULL;
END $$;
CREATE TRIGGER initial_config_version AFTER INSERT ON users FOR EACH ROW EXECUTE FUNCTION initial_config_version();

SELECT id FROM users ORDER BY id FOR UPDATE;
INSERT INTO config_versions(user_id,version,reason)
 SELECT id,1,'user.migrate' FROM users WHERE NOT EXISTS(SELECT FROM config_versions WHERE user_id=users.id);
WITH changed AS (
 UPDATE policies SET config=jsonb_set(config,'{diagnostics,ttl_seconds}','600'),version=version+1,updated_at=now()
 WHERE is_default AND config#>'{diagnostics,ttl_seconds}'='300'::jsonb RETURNING id
)
INSERT INTO config_versions(user_id,version,reason)
 SELECT user_id,max(version)+1,'policy.migrate' FROM config_versions WHERE EXISTS(SELECT FROM changed) GROUP BY user_id;

-- Restoring an operator-overridden IP exposes the existing active allocations
-- again. The allocator already versions the ordinary available -> allocated path.
CREATE FUNCTION restore_allocated_ip_config() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE owner_id uuid;
BEGIN
 FOR owner_id IN SELECT id FROM users WHERE id IN
   (SELECT user_id FROM ip_allocations WHERE ip_id=NEW.id AND status='active')
   ORDER BY id FOR UPDATE
 LOOP
  INSERT INTO config_versions(user_id,version,reason)
   SELECT owner_id,max(version)+1,'ip.restore' FROM config_versions WHERE user_id=owner_id;
 END LOOP;
 RETURN NULL;
END $$;
CREATE TRIGGER restored_ip_config AFTER UPDATE OF status ON ip_resources FOR EACH ROW
 WHEN (NEW.status='allocated' AND OLD.status IN ('abnormal','disabled','maintenance','expired'))
 EXECUTE FUNCTION restore_allocated_ip_config();
