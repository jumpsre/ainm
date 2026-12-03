package allocation

const Projection = `SELECT a.id,a.user_id,u.username,a.ip_id,host(i.address) AS ip_address,
 a.node_id,n.name AS node_name,a.credential_id,c.label AS credential_label,c.source AS credential_source,
 a.mode,a.status,a.is_default,a.starts_at,a.expires_at,actor.username AS allocated_by,a.revoked_at,a.revoke_reason,
 CASE WHEN a.upstream_disabled_seen_at IS NOT NULL THEN 'sync' ELSE witness.username END AS upstream_disabled_confirmed_by,
 coalesce(a.upstream_disabled_seen_at,a.upstream_disabled_attested_at) AS upstream_disabled_confirmed_at
 FROM ip_allocations a JOIN users u ON u.id=a.user_id JOIN ip_resources i ON i.id=a.ip_id
 JOIN nodes n ON n.id=a.node_id JOIN proxy_credentials c ON c.id=a.credential_id
 JOIN admins actor ON actor.id=a.allocated_by LEFT JOIN admins witness ON witness.id=a.upstream_disabled_attested_by`
