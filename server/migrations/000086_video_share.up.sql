-- Migration 086: public share links and thumbnails for Video Producer videos.
--
-- share_id is a random slug made the first time the owner clicks Share; the
-- public watch page is /v/<share_id>. is_public turns the link off and on
-- again without changing it. thumbnail_url is a frame of the video, used for
-- link previews (og:image) and the share dialog.
--
-- IDEMPOTENCY IS MANDATORY (migrate.go replays every *.up.sql on boot).

ALTER TABLE video_runs ADD COLUMN IF NOT EXISTS share_id      TEXT;
ALTER TABLE video_runs ADD COLUMN IF NOT EXISTS is_public     BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE video_runs ADD COLUMN IF NOT EXISTS share_views   INTEGER NOT NULL DEFAULT 0;
ALTER TABLE video_runs ADD COLUMN IF NOT EXISTS shared_at     TIMESTAMPTZ;
ALTER TABLE video_runs ADD COLUMN IF NOT EXISTS thumbnail_url TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS idx_video_runs_share_id
    ON video_runs (share_id) WHERE share_id IS NOT NULL;
