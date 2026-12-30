-- Migration 105: GPU Price Agent run reports.
--
-- One row per price check: what every GPU cost here and in the market that
-- day, and what was proposed. Proposals and decisions themselves live in
-- OpsAPI, which owns the prices; this is the agent's report and history.
--
-- IDEMPOTENCY IS MANDATORY (migrate.go replays every *.up.sql on boot).

CREATE TABLE IF NOT EXISTS gpu_price_runs (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    -- schedule | person
    source        VARCHAR(20)  NOT NULL DEFAULT 'person',
    -- FALSE: looked only, nothing was sent for approval
    proposing     BOOLEAN      NOT NULL DEFAULT TRUE,
    status        VARCHAR(20)  NOT NULL DEFAULT 'running',
    report        JSONB,
    error_message TEXT         NOT NULL DEFAULT '',
    started_by    UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    finished_at   TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_gpu_price_runs_org ON gpu_price_runs (org_id, created_at DESC);
