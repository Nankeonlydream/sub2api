-- NULL preserves legacy records and providers that do not track this signal.
ALTER TABLE usage_logs ADD COLUMN IF NOT EXISTS cache_read_known BOOLEAN;
