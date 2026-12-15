ALTER TABLE devices DROP CONSTRAINT IF EXISTS devices_push_provider_check;
ALTER TABLE devices DROP COLUMN IF EXISTS push_provider;
