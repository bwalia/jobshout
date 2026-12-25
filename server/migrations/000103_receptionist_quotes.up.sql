-- Migration 103: AI Receptionist quotes, and greeting known callers by name.
--
-- IDEMPOTENCY IS MANDATORY (migrate.go replays every *.up.sql on boot).

ALTER TABLE receptionist_businesses
    ADD COLUMN IF NOT EXISTS greet_by_name BOOLEAN NOT NULL DEFAULT TRUE;

-- A price worked out from the caller's answers. items is a list of
-- {"kind": "count"|"extra"|"discount", "label", "ask", "pence", "included", "most", "percent"}.
-- Only approved rows are used.
CREATE TABLE IF NOT EXISTS receptionist_quotes (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      UUID NOT NULL,
    business_id UUID NOT NULL,
    title       VARCHAR(80) NOT NULL,
    base_pence  INT         NOT NULL DEFAULT 0 CHECK (base_pence >= 0),
    plus_vat    BOOLEAN     NOT NULL DEFAULT FALSE,
    items       JSONB       NOT NULL DEFAULT '[]',
    approved    BOOLEAN     NOT NULL DEFAULT FALSE,
    approved_by UUID REFERENCES users(id) ON DELETE SET NULL,
    approved_at TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    FOREIGN KEY (org_id, business_id) REFERENCES receptionist_businesses (org_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_receptionist_quotes_title
    ON receptionist_quotes (org_id, business_id, lower(title));
