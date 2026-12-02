ALTER TABLE users ADD COLUMN disabled_at timestamptz, ADD COLUMN processed_expiry timestamptz;
UPDATE users SET disabled_at=updated_at WHERE status='disabled';
INSERT INTO policies(id,name,is_default,config)
SELECT '019aa000-0000-7000-8000-000000000001','default',true,'{
  "mode":"rule","ipv6":false,"dns":{"enhanced_mode":"fake-ip","nameservers":["1.1.1.1"]},
  "rules":[],"reconnect":{"max_attempts":5,"backoff_seconds":[1,2,5,10,30]},
  "diagnostics":{"critical":["egress","dns"],"ttl_seconds":300},
  "sync":{"poll_seconds":300,"offline_lease_hours":24}
}'::jsonb WHERE NOT EXISTS (SELECT FROM policies WHERE is_default);
