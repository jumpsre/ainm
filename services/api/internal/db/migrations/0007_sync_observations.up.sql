ALTER TABLE panels ADD COLUMN last_sync_skipped jsonb NOT NULL DEFAULT '[]';
ALTER TABLE nodes ADD COLUMN upstream_checked_at timestamptz;
UPDATE nodes n SET upstream_checked_at=p.last_sync_at FROM panels p WHERE n.panel_id=p.id;
UPDATE proxy_credentials c SET last_synced_at=p.last_sync_at FROM nodes n JOIN panels p ON p.id=n.panel_id
 WHERE c.node_id=n.id AND c.source='xui' AND p.last_sync_at IS NOT NULL;
