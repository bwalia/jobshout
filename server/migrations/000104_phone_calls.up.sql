-- Migration 104: calls to people of a workspace, browser to browser: from each
-- other, and from customers the AI Receptionist puts through.
--
-- Who, when and how it ended. Never the sound: that goes from one browser to
-- the other. Calls the AI Receptionist answers are in receptionist_calls.
--
-- IDEMPOTENCY IS MANDATORY (migrate.go replays every *.up.sql on boot).

CREATE TABLE IF NOT EXISTS phone_calls (
    id          UUID PRIMARY KEY,
    org_id      UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    -- NULL for a customer without an account, who gave guest_name.
    caller_id   UUID REFERENCES users(id) ON DELETE CASCADE,
    guest_name  VARCHAR(60) NOT NULL DEFAULT '',
    -- Whose link the customer used. It sets how long guest_name is kept: past
    -- its call_days, or once it is deleted, the name goes and the call stays.
    business_id UUID REFERENCES receptionist_businesses(id) ON DELETE SET NULL,
    callee_id   UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    status      VARCHAR(12) NOT NULL DEFAULT 'ringing'
                CHECK (status IN ('ringing', 'connected', 'ended', 'missed', 'rejected')),
    reason      VARCHAR(20) NOT NULL DEFAULT '',
    -- The caller was handed to the AI Receptionist when nobody answered.
    ai          BOOLEAN     NOT NULL DEFAULT FALSE,
    -- The AI Receptionist put the caller through to them.
    from_ai     BOOLEAN     NOT NULL DEFAULT FALSE,
    started_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    answered_at TIMESTAMPTZ,
    ended_at    TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_phone_calls_caller ON phone_calls (org_id, caller_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_phone_calls_callee ON phone_calls (org_id, callee_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_phone_calls_open ON phone_calls (started_at) WHERE ended_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_phone_calls_guest ON phone_calls (started_at) WHERE guest_name <> '';

-- A transfer can be to someone's JobShout phone instead of a number, which is
-- then ''. Someone who is deleted can no longer be put through to.
ALTER TABLE receptionist_transfers
    ADD COLUMN IF NOT EXISTS user_id UUID REFERENCES users(id) ON DELETE CASCADE;

-- The secret part of a business's customer link. NULL: it has none.
ALTER TABLE receptionist_businesses
    ADD COLUMN IF NOT EXISTS link VARCHAR(40);
CREATE UNIQUE INDEX IF NOT EXISTS idx_receptionist_businesses_link ON receptionist_businesses (link);
