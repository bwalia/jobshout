-- Jobs: one row for every piece of work a user starts anywhere in JobShout
-- (an agent run, a video, a workflow, an image, an upload...). The Tasks menu
-- lists these. Board tasks (Kanban) stay as they are; an agent launch links
-- its job to its board task.
--
-- Replays on every boot: IF NOT EXISTS only.

CREATE TABLE IF NOT EXISTS jobs (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id            UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id           UUID REFERENCES users(id) ON DELETE SET NULL,
    title             VARCHAR(500) NOT NULL,
    -- source is the feature it came from ("Video Producer", "Workflows");
    -- type what kind of work it is (agent_run, video_generation, import...).
    source            VARCHAR(120) NOT NULL DEFAULT '',
    type              VARCHAR(60)  NOT NULL DEFAULT '',
    status            VARCHAR(20)  NOT NULL DEFAULT 'pending',
    progress          SMALLINT,
    progress_message  TEXT,
    can_pause         BOOLEAN NOT NULL DEFAULT FALSE,
    can_stop          BOOLEAN NOT NULL DEFAULT TRUE,
    -- control_requested is a pause/stop the worker has not acted on yet; the
    -- worker polls it between units of work.
    control_requested VARCHAR(10),
    checkpoint        JSONB,
    input             JSONB,
    result            JSONB,
    error_message     TEXT,
    usage_event_id    UUID,
    -- What does the work: run_kind names the driver (an agent builtin,
    -- "task_run", "workflow"...), run_id that driver's own run row.
    run_kind          VARCHAR(60),
    run_id            UUID,
    board_task_id     UUID REFERENCES tasks(id) ON DELETE SET NULL,
    agent_id          UUID REFERENCES agents(id) ON DELETE SET NULL,
    retry_of          UUID REFERENCES jobs(id) ON DELETE SET NULL,
    started_at        TIMESTAMPTZ,
    paused_at         TIMESTAMPTZ,
    stopped_at        TIMESTAMPTZ,
    stopped_by        UUID REFERENCES users(id) ON DELETE SET NULL,
    completed_at      TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at        TIMESTAMPTZ,
    CONSTRAINT jobs_status_check CHECK (status IN ('pending','running','paused','stopped','completed','failed')),
    CONSTRAINT jobs_progress_check CHECK (progress IS NULL OR (progress BETWEEN 0 AND 100))
);

CREATE INDEX IF NOT EXISTS idx_jobs_user_status  ON jobs(user_id, status) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_jobs_user_created ON jobs(user_id, created_at DESC) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_jobs_org_created  ON jobs(org_id, created_at DESC) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_jobs_active       ON jobs(updated_at) WHERE status IN ('pending','running','paused') AND deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_jobs_board_task   ON jobs(board_task_id) WHERE board_task_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_jobs_run          ON jobs(run_id) WHERE run_id IS NOT NULL;

-- The job's history: progress messages, status changes and who pressed
-- which button. Shown in the job's details panel.
CREATE TABLE IF NOT EXISTS job_events (
    id         BIGSERIAL PRIMARY KEY,
    job_id     UUID NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    kind       VARCHAR(20) NOT NULL,          -- status | progress | control
    status     VARCHAR(20),
    progress   SMALLINT,
    message    TEXT,
    actor_id   UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_job_events_job ON job_events(job_id, id);
