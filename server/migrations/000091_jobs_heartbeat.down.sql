DROP INDEX IF EXISTS idx_jobs_heartbeat;
ALTER TABLE jobs DROP COLUMN IF EXISTS heartbeat_at;
