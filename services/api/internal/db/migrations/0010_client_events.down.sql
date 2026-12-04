DROP TRIGGER restored_ip_config ON ip_resources;
DROP FUNCTION restore_allocated_ip_config();
DROP TRIGGER initial_config_version ON users;
DROP FUNCTION initial_config_version();
DROP TRIGGER config_version_event ON config_versions;
DROP FUNCTION config_version_event();
DROP TABLE client_events;
DROP FUNCTION notify_client_event();
ALTER TABLE devices DROP COLUMN config_ack, DROP COLUMN config_ack_at;
ALTER TABLE config_versions DROP CONSTRAINT config_versions_user_id_fkey,
 ADD CONSTRAINT config_versions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users;
