-- Usage tracking: one row per thing a user did (usage_events), the cost of
-- every AI model call (usage_records, read through the ai_model_usage view)
-- and a dated price list (pricing_configs).
--
-- usage_records already holds one row per AI call (internal/llmbench); this
-- adds what costing needs. Cost is computed when the call is recorded and
-- stored on the row, so a later price change never rewrites history.
--
-- IDEMPOTENCY IS MANDATORY: this file replays on every boot.

-- ─── usage_events ───────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS usage_events (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id         UUID,
    user_id        UUID,
    feature        VARCHAR(60)  NOT NULL,
    action         VARCHAR(80)  NOT NULL,
    agent_name     VARCHAR(200) NOT NULL DEFAULT '',
    resource_type  VARCHAR(40)  NOT NULL DEFAULT '',
    resource_id    VARCHAR(100) NOT NULL DEFAULT '',
    resource_name  VARCHAR(300) NOT NULL DEFAULT '',
    -- The board task the action belongs to. AI calls made for that task are
    -- linked to the newest event for it when they carry no event of their own.
    task_id        UUID,
    quantity       NUMERIC(14,4),
    unit           VARCHAR(30)  NOT NULL DEFAULT '',
    -- The app has no credits today; kept so a credit scheme can be added
    -- without a schema change.
    credits_used   NUMERIC(14,4),
    status         VARCHAR(20)  NOT NULL DEFAULT 'success',
    error          TEXT         NOT NULL DEFAULT '',
    duration_ms    INTEGER,
    source         VARCHAR(20)  NOT NULL DEFAULT '',
    metadata       JSONB        NOT NULL DEFAULT '{}',
    -- Set on rows made from older data so a replay never duplicates them.
    backfill_key   VARCHAR(120),
    created_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_usage_events_user_created ON usage_events(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_usage_events_user_feature ON usage_events(user_id, feature);
CREATE INDEX IF NOT EXISTS idx_usage_events_org_created  ON usage_events(org_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_usage_events_task         ON usage_events(task_id, created_at DESC) WHERE task_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_usage_events_backfill ON usage_events(backfill_key) WHERE backfill_key IS NOT NULL;

-- ─── usage_records: per-call cost ───────────────────────────────────────────
ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS usage_event_id   UUID;
ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS model_type       VARCHAR(20)  NOT NULL DEFAULT 'text';
ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS tokens_cached    INTEGER;
ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS tokens_cache_write INTEGER;
ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS units            NUMERIC(14,4);
ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS unit_type        VARCHAR(30)  NOT NULL DEFAULT '';
ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS cost_gbp         NUMERIC(12,8);
ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS fx_usd_gbp       NUMERIC(10,6);
-- calculated | provider | self_hosted | missing | estimated (repriced history)
ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS cost_source      VARCHAR(20);
ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS pricing_id       UUID;
ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS feature          VARCHAR(60)  NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_usage_records_event ON usage_records(usage_event_id) WHERE usage_event_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_usage_records_user_created ON usage_records(user_id, created_at) WHERE user_id IS NOT NULL;

-- One AI model call, in the shape the usage dashboard reads.
CREATE OR REPLACE VIEW ai_model_usage AS
SELECT id, org_id, user_id, usage_event_id, agent_id, task_id, run_kind, feature,
       provider, model, model_type,
       tokens_in AS input_tokens, tokens_out AS output_tokens, tokens_cached AS cached_tokens,
       units, unit_type, cost_usd, cost_gbp, cost_source, pricing_id,
       status, latency_ms, key_source, created_at
FROM usage_records
WHERE status <> '';

-- ─── pricing_configs: everything a price needs ──────────────────────────────
ALTER TABLE pricing_configs ADD COLUMN IF NOT EXISTS model_type                   VARCHAR(20)   NOT NULL DEFAULT 'text';
ALTER TABLE pricing_configs ADD COLUMN IF NOT EXISTS cached_input_price_per_m_token NUMERIC(12,6);
ALTER TABLE pricing_configs ADD COLUMN IF NOT EXISTS cache_write_price_per_m_token  NUMERIC(12,6);
ALTER TABLE pricing_configs ADD COLUMN IF NOT EXISTS unit_price                   NUMERIC(12,6) NOT NULL DEFAULT 0;
ALTER TABLE pricing_configs ADD COLUMN IF NOT EXISTS unit_type                    VARCHAR(30)   NOT NULL DEFAULT '';
ALTER TABLE pricing_configs ADD COLUMN IF NOT EXISTS currency                     VARCHAR(3)    NOT NULL DEFAULT 'USD';
ALTER TABLE pricing_configs ADD COLUMN IF NOT EXISTS self_hosted                  BOOLEAN       NOT NULL DEFAULT false;
ALTER TABLE pricing_configs ADD COLUMN IF NOT EXISTS source_url                   TEXT          NOT NULL DEFAULT '';

-- ─── Backfill: history from before usage tracking began ─────────────────────
-- Only rows older than the first live event are taken (or all of them before
-- there is one), so nothing tracked live is counted twice. backfill_key makes
-- a replay a no-op. Cost is not invented: an event's cost is that of the AI
-- calls linked to it, and calls recorded before costing existed are priced
-- later at the then-current list price and marked 'estimated'.
CREATE TEMP TABLE IF NOT EXISTS usage_backfill_cutoff AS
    SELECT COALESCE((SELECT MIN(created_at) FROM usage_events WHERE backfill_key IS NULL), NOW()) AS at;

INSERT INTO usage_events (org_id, user_id, feature, action, resource_type, resource_id, resource_name,
    task_id, status, source, metadata, backfill_key, created_at, updated_at)
SELECT p.org_id, t.created_by, 'Tasks', 'task_created', 'task', t.id::text, LEFT(t.title, 300),
       t.id, 'success', 'backfill', '{"backfilled":true}', 'task:' || t.id, t.created_at, t.created_at
FROM tasks t JOIN projects p ON p.id = t.project_id
WHERE t.created_at < (SELECT at FROM usage_backfill_cutoff)
ON CONFLICT DO NOTHING;

INSERT INTO usage_events (org_id, user_id, feature, action, agent_name, resource_type, resource_id, resource_name,
    task_id, quantity, unit, status, error, duration_ms, source, metadata, backfill_key, created_at, updated_at)
SELECT tr.org_id, tr.requested_by,
       CASE WHEN COALESCE(a.metadata->>'builtin', '') <> '' THEN a.name ELSE 'Agents' END,
       'agent_run', COALESCE(a.name, ''), 'task', tr.task_id::text, LEFT(COALESCE(t.title, ''), 300),
       tr.task_id, 1, 'run',
       CASE tr.status WHEN 'completed' THEN 'success' WHEN 'failed' THEN 'failed'
                      WHEN 'stopped' THEN 'cancelled' ELSE 'running' END,
       COALESCE(tr.error_message, ''),
       (EXTRACT(EPOCH FROM (tr.completed_at - tr.started_at)) * 1000)::int,
       'backfill', jsonb_build_object('backfilled', true, 'task_run_id', tr.id),
       'task_run:' || tr.id, tr.created_at, tr.updated_at
FROM task_runs tr
LEFT JOIN agents a ON a.id = tr.agent_id
LEFT JOIN tasks t ON t.id = tr.task_id
WHERE tr.created_at < (SELECT at FROM usage_backfill_cutoff)
ON CONFLICT DO NOTHING;

INSERT INTO usage_events (org_id, user_id, feature, action, agent_name, resource_type, resource_id, resource_name,
    task_id, quantity, unit, status, error, duration_ms, source, metadata, backfill_key, created_at, updated_at)
SELECT v.org_id, v.requested_by, 'Video Producer',
       CASE v.status WHEN 'done' THEN 'video_generated' WHEN 'failed' THEN 'video_failed'
                     WHEN 'cancelled' THEN 'video_cancelled' ELSE 'agent_run' END,
       'Video Producer', 'video', v.id::text, LEFT(COALESCE(NULLIF(v.title, ''), v.topic, ''), 300),
       v.task_id, NULLIF(v.duration_seconds, 0), 'seconds',
       CASE v.status WHEN 'done' THEN 'success' WHEN 'failed' THEN 'failed'
                     WHEN 'cancelled' THEN 'cancelled' ELSE 'running' END,
       COALESCE(v.error_message, ''),
       (EXTRACT(EPOCH FROM (v.finished_at - v.started_at)) * 1000)::int,
       'backfill', jsonb_build_object('backfilled', true, 'motion_model', v.motion_model),
       'video:' || v.id, COALESCE(v.finished_at, v.created_at), v.updated_at
FROM video_runs v
WHERE v.created_at < (SELECT at FROM usage_backfill_cutoff)
ON CONFLICT DO NOTHING;

INSERT INTO usage_events (org_id, user_id, feature, action, agent_name, resource_type, resource_id, resource_name,
    status, error, duration_ms, source, metadata, backfill_key, created_at, updated_at)
SELECT b.org_id, b.triggered_by, 'Article Writer', 'article_generated', 'Article Writer', 'article', b.id::text,
       LEFT(COALESCE(CASE WHEN jsonb_typeof(b.topics) = 'array' THEN b.topics->>0 END, ''), 300),
       CASE b.status WHEN 'completed' THEN 'success' WHEN 'failed' THEN 'failed'
                     WHEN 'cancelled' THEN 'cancelled' ELSE 'running' END,
       COALESCE(b.error_message, ''),
       (EXTRACT(EPOCH FROM (b.completed_at - b.started_at)) * 1000)::int,
       'backfill', '{"backfilled":true}', 'blog_run:' || b.id, b.created_at, b.created_at
FROM blog_runs b
WHERE b.created_at < (SELECT at FROM usage_backfill_cutoff)
ON CONFLICT DO NOTHING;

-- Images a person or an agent asked for (covers belong to their article).
INSERT INTO usage_events (org_id, user_id, feature, action, resource_type, resource_id, resource_name,
    quantity, unit, status, duration_ms, source, metadata, backfill_key, created_at, updated_at)
SELECT g.org_id, g.created_by, 'Images', 'image_generated', 'image', g.id::text, LEFT(g.prompt, 120),
       1, 'image', 'success', g.duration_ms, 'backfill',
       jsonb_build_object('backfilled', true, 'provider', g.provider, 'model', g.model),
       'image:' || g.id, g.created_at, g.created_at
FROM generated_images g
WHERE g.blog_run_id IS NULL AND g.source IN ('manual', 'agent_tool')
  AND g.created_at < (SELECT at FROM usage_backfill_cutoff)
ON CONFLICT DO NOTHING;

-- Tie older AI calls to the backfilled run they were made for.
UPDATE usage_records r
SET usage_event_id = e.id,
    user_id = COALESCE(r.user_id, e.user_id),
    feature = CASE WHEN r.feature = '' THEN e.feature ELSE r.feature END
FROM usage_events e
WHERE r.usage_event_id IS NULL AND r.task_run_id IS NOT NULL
  AND e.backfill_key = 'task_run:' || r.task_run_id;

DROP TABLE IF EXISTS usage_backfill_cutoff;
