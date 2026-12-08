DROP INDEX IF EXISTS idx_task_runs_task_created;

ALTER TABLE task_runs DROP COLUMN IF EXISTS stopped_by;
ALTER TABLE task_runs DROP COLUMN IF EXISTS stopped_at;
ALTER TABLE task_runs DROP COLUMN IF EXISTS paused_at;
ALTER TABLE task_runs DROP COLUMN IF EXISTS resume_state;
ALTER TABLE task_runs DROP COLUMN IF EXISTS control_requested;

UPDATE task_runs SET status = 'failed' WHERE status IN ('paused', 'stopped');
ALTER TABLE task_runs DROP CONSTRAINT IF EXISTS task_runs_status_check;
ALTER TABLE task_runs ADD CONSTRAINT task_runs_status_check
    CHECK (status IN ('queued','running','awaiting_approval','completed','failed'));
