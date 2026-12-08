DROP INDEX IF EXISTS idx_video_runs_share_id;
ALTER TABLE video_runs DROP COLUMN IF EXISTS thumbnail_url;
ALTER TABLE video_runs DROP COLUMN IF EXISTS shared_at;
ALTER TABLE video_runs DROP COLUMN IF EXISTS share_views;
ALTER TABLE video_runs DROP COLUMN IF EXISTS is_public;
ALTER TABLE video_runs DROP COLUMN IF EXISTS share_id;
