-- Pause for long runs (Tasks menu): a paused run keeps what it has done and
-- continues from there on resume. Replays on every boot: the status checks
-- are widened only when they lack 'paused' (the 062/085 pattern), so a replay
-- never puts a narrower check back over paused rows.

-- Course Generator: pauses at its last saved stage. Pauses are counted apart
-- from restarts so pausing never uses up a run's restart allowance.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'course_runs'::regclass AND conname = 'course_runs_status_check'
          AND pg_get_constraintdef(oid) NOT LIKE '%paused%'
    ) THEN
        ALTER TABLE course_runs DROP CONSTRAINT course_runs_status_check;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'course_runs'::regclass AND conname = 'course_runs_status_check'
    ) THEN
        ALTER TABLE course_runs ADD CONSTRAINT course_runs_status_check
            CHECK (status IN ('queued', 'running', 'resuming', 'paused', 'completed', 'failed', 'cancelled'));
    END IF;
END $$;
ALTER TABLE course_runs ADD COLUMN IF NOT EXISTS pauses INTEGER NOT NULL DEFAULT 0;

-- SEO Analyst: pauses between pages.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'seo_runs'::regclass AND conname = 'seo_runs_status_check'
          AND pg_get_constraintdef(oid) NOT LIKE '%paused%'
    ) THEN
        ALTER TABLE seo_runs DROP CONSTRAINT seo_runs_status_check;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'seo_runs'::regclass AND conname = 'seo_runs_status_check'
    ) THEN
        ALTER TABLE seo_runs ADD CONSTRAINT seo_runs_status_check
            CHECK (status IN ('queued', 'running', 'paused', 'completed', 'failed', 'cancelled'));
    END IF;
END $$;

-- Linux Patch: pauses between servers, never during one.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'linux_patch_runs'::regclass AND conname = 'linux_patch_runs_status_check'
          AND pg_get_constraintdef(oid) NOT LIKE '%paused%'
    ) THEN
        ALTER TABLE linux_patch_runs DROP CONSTRAINT linux_patch_runs_status_check;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'linux_patch_runs'::regclass AND conname = 'linux_patch_runs_status_check'
    ) THEN
        ALTER TABLE linux_patch_runs ADD CONSTRAINT linux_patch_runs_status_check
            CHECK (status IN ('queued', 'running', 'paused', 'completed', 'failed', 'cancelled'));
    END IF;
END $$;

-- A pause asked on another replica: the host loop re-reads it between servers.
ALTER TABLE linux_patch_runs ADD COLUMN IF NOT EXISTS pause_requested BOOLEAN NOT NULL DEFAULT FALSE;

-- Article Writer: blog_runs.status has no CHECK; 'pausing' and 'paused' need
-- no change.
