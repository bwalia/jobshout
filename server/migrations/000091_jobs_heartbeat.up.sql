-- Heartbeat of work running inside a server process (jobs.Live). A running
-- task whose heartbeat stops was left behind by a server that went away and
-- is failed by the reconciler. NULL: the work has no heartbeat (it reports
-- or recovers by itself). Replays on every boot.
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS heartbeat_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_jobs_heartbeat ON jobs (heartbeat_at)
    WHERE heartbeat_at IS NOT NULL AND status IN ('pending', 'running') AND deleted_at IS NULL;

