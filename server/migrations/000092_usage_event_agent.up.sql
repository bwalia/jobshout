-- The agent a usage event belongs to, so an agent's page can find its runs
-- (and their AI calls) by id rather than by a name that can change.
--
-- IDEMPOTENCY IS MANDATORY: this file replays on every boot.
ALTER TABLE usage_events ADD COLUMN IF NOT EXISTS agent_id UUID;

CREATE INDEX IF NOT EXISTS idx_usage_events_agent_created
    ON usage_events(agent_id, created_at DESC) WHERE agent_id IS NOT NULL;

-- Older events: the agent the event's task was given to.
UPDATE usage_events e
SET agent_id = t.assigned_agent_id
FROM tasks t
WHERE e.agent_id IS NULL
  AND e.task_id = t.id
  AND t.assigned_agent_id IS NOT NULL
  AND e.action IN ('agent_run', 'video_generated', 'video_failed', 'video_cancelled', 'article_generated');
