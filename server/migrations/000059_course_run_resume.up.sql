-- Migration 059: resumable Course Generator runs.
-- IDEMPOTENCY IS MANDATORY (migrate.go replays every *.up.sql on boot).

-- The notes every later stage is written from. Saved when research finishes so
-- a resumed run does not research again (and plan a different course).
ALTER TABLE course_runs ADD COLUMN IF NOT EXISTS research_notes TEXT;

-- What is done beyond the saved outline and chapters: the cover, and the
-- chapter in flight with a flag per finished stage.
ALTER TABLE course_runs ADD COLUMN IF NOT EXISTS progress JSONB;

-- Each resume is a new attempt. An attempt guards every write with its own
-- number, so a goroutine left over from an earlier attempt (on this pod or
-- another replica) cannot write onto the run's current one.
ALTER TABLE course_runs ADD COLUMN IF NOT EXISTS attempt INTEGER NOT NULL DEFAULT 1;

-- 'resuming': the server that was generating went away; a server will pick the
-- run up from its saved state.
-- Guarded, like 062: a later migration widens this list (089 adds 'paused'),
-- and replaying an unguarded DROP/ADD here would put the narrower check back
-- and fail on boot once a row used a newer status.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'course_runs'::regclass AND conname = 'course_runs_status_check'
          AND pg_get_constraintdef(oid) NOT LIKE '%resuming%'
    ) THEN
        ALTER TABLE course_runs DROP CONSTRAINT course_runs_status_check;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'course_runs'::regclass AND conname = 'course_runs_status_check'
    ) THEN
        ALTER TABLE course_runs ADD CONSTRAINT course_runs_status_check
            CHECK (status IN ('queued', 'running', 'resuming', 'completed', 'failed', 'cancelled'));
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_course_runs_resuming ON course_runs(status) WHERE status = 'resuming';
