DROP INDEX IF EXISTS idx_blog_runs_next_publish;
ALTER TABLE blog_runs DROP COLUMN IF EXISTS publish_retries;
ALTER TABLE blog_runs DROP COLUMN IF EXISTS next_publish_at;
