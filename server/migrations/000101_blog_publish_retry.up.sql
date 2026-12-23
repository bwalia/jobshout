-- An automatic publish that failed is tried again a few times. next_publish_at
-- is when (NULL: no try is due); while one is running it is the time another
-- replica may take over, should this one die. publish_retries counts the tries.
--
-- Replays on every boot: IF NOT EXISTS makes it a no-op.
ALTER TABLE blog_runs ADD COLUMN IF NOT EXISTS next_publish_at TIMESTAMPTZ;
ALTER TABLE blog_runs ADD COLUMN IF NOT EXISTS publish_retries INTEGER NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_blog_runs_next_publish
    ON blog_runs (next_publish_at) WHERE next_publish_at IS NOT NULL;
