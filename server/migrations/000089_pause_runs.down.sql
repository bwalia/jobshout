UPDATE course_runs SET status = 'cancelled' WHERE status = 'paused';
ALTER TABLE course_runs DROP CONSTRAINT IF EXISTS course_runs_status_check;
ALTER TABLE course_runs ADD CONSTRAINT course_runs_status_check
    CHECK (status IN ('queued', 'running', 'resuming', 'completed', 'failed', 'cancelled'));
ALTER TABLE course_runs DROP COLUMN IF EXISTS pauses;

UPDATE seo_runs SET status = 'cancelled' WHERE status = 'paused';
ALTER TABLE seo_runs DROP CONSTRAINT IF EXISTS seo_runs_status_check;
ALTER TABLE seo_runs ADD CONSTRAINT seo_runs_status_check
    CHECK (status IN ('queued', 'running', 'completed', 'failed', 'cancelled'));

UPDATE linux_patch_runs SET status = 'cancelled' WHERE status = 'paused';
ALTER TABLE linux_patch_runs DROP CONSTRAINT IF EXISTS linux_patch_runs_status_check;
ALTER TABLE linux_patch_runs ADD CONSTRAINT linux_patch_runs_status_check
    CHECK (status IN ('queued', 'running', 'completed', 'failed', 'cancelled'));

ALTER TABLE linux_patch_runs DROP COLUMN IF EXISTS pause_requested;

UPDATE blog_runs SET status = 'cancelled' WHERE status IN ('paused', 'pausing');
