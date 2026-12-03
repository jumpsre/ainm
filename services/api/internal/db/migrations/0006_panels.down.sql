UPDATE roles SET role_permissions=array_remove(array_remove(role_permissions,'panel:read'),'panel:write');
ALTER TABLE settings DROP COLUMN sync_interval_seconds;
ALTER TABLE proxy_credentials DROP COLUMN upstream_email;
ALTER TABLE nodes DROP COLUMN retired,DROP COLUMN upstream_state,DROP COLUMN inbound_id,DROP COLUMN panel_id;
DROP TABLE panels;
