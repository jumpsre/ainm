-- Retain the identity and label referenced by historical allocations.
ALTER TABLE proxy_credentials ADD COLUMN deleted_at timestamptz;
