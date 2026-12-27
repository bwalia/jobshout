-- Migration 105: browsers that ring for a call while JobShout is closed.
--
-- One row a browser: where its maker's push service takes a message for it,
-- and the keys that message is encrypted with. A browser belongs to whoever
-- turned ringing on there last.
--
-- IDEMPOTENCY IS MANDATORY (migrate.go replays every *.up.sql on boot).

CREATE TABLE IF NOT EXISTS phone_web_push (
    endpoint   TEXT PRIMARY KEY,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    p256dh     VARCHAR(120) NOT NULL,
    auth       VARCHAR(40)  NOT NULL,
    created_at TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_phone_web_push_user ON phone_web_push (user_id, created_at DESC);
