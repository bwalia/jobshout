-- Migration 085: pause, resume and stop a task run from the Tasks page.
--
-- A task's live state is its latest task_runs row, so the controls act there,
-- not on the board column (tasks.status stays backlog/todo/in_progress/...).
--
--   paused   the agent loop saved a checkpoint (resume_state) at an iteration
--            boundary and returned; Resume continues from that checkpoint.
--   stopped  a person stopped the run. Terminal: never retried, never
--            overwritten by the goroutine that was running it.
--
-- control_requested is the flag the running loop polls between iterations
-- ('pause' or 'stop'). It is in the database rather than in memory so a request
-- served by one API replica reaches a run executing on another.
--
-- IDEMPOTENT: database/migrate.go replays every *.up.sql on every boot.

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'task_runs'::regclass AND conname = 'task_runs_status_check'
          AND pg_get_constraintdef(oid) NOT LIKE '%stopped%'
    ) THEN
        ALTER TABLE task_runs DROP CONSTRAINT task_runs_status_check;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'task_runs'::regclass AND conname = 'task_runs_status_check'
    ) THEN
        ALTER TABLE task_runs ADD CONSTRAINT task_runs_status_check
            CHECK (status IN ('queued','running','awaiting_approval','paused','stopped','completed','failed'));
    END IF;
END $$;

ALTER TABLE task_runs ADD COLUMN IF NOT EXISTS control_requested VARCHAR(10);
ALTER TABLE task_runs ADD COLUMN IF NOT EXISTS resume_state JSONB;
ALTER TABLE task_runs ADD COLUMN IF NOT EXISTS paused_at TIMESTAMPTZ;
ALTER TABLE task_runs ADD COLUMN IF NOT EXISTS stopped_at TIMESTAMPTZ;
ALTER TABLE task_runs ADD COLUMN IF NOT EXISTS stopped_by UUID;

CREATE INDEX IF NOT EXISTS idx_task_runs_task_created ON task_runs(task_id, created_at DESC);
