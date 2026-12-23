-- Migration 101: AI Receptionist.
--
-- One receptionist agent per org answers the phone for any number of
-- businesses. Every row below a business carries org_id AND business_id, and
-- the composite foreign keys make it impossible for a row to name a business
-- of another org, or a turn or message to name a call of another business.
--
-- IDEMPOTENCY IS MANDATORY (migrate.go replays every *.up.sql on boot).

CREATE TABLE IF NOT EXISTS receptionist_businesses (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id            UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    name              VARCHAR(120) NOT NULL,
    enabled           BOOLEAN      NOT NULL DEFAULT FALSE,
    greeting          TEXT         NOT NULL DEFAULT '',
    timezone          VARCHAR(64)  NOT NULL DEFAULT 'Europe/London',
    hours             JSONB        NOT NULL DEFAULT '[]',
    special_days      JSONB        NOT NULL DEFAULT '[]',
    emergency_info    TEXT         NOT NULL DEFAULT '',
    voice             VARCHAR(40)  NOT NULL DEFAULT '',
    max_call_seconds  INT          NOT NULL DEFAULT 600,
    recording_enabled BOOLEAN      NOT NULL DEFAULT FALSE,
    transcript_days   INT          NOT NULL DEFAULT 30,
    call_days         INT          NOT NULL DEFAULT 90,
    -- The OpsAPI website whose CRM gets this business's leads. '' = no CRM.
    crm_website       VARCHAR(255) NOT NULL DEFAULT '',
    -- Who is told about calls: {"channels": [notification_configs ids], "on": [...], "details": bool}
    alerts            JSONB        NOT NULL DEFAULT '{}',
    created_by        UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    UNIQUE (org_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_receptionist_businesses_name
    ON receptionist_businesses (org_id, lower(name));

-- A dialled number picks the business, so it belongs to exactly one.
CREATE TABLE IF NOT EXISTS receptionist_numbers (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      UUID NOT NULL,
    business_id UUID NOT NULL,
    number      VARCHAR(20) NOT NULL UNIQUE,
    label       VARCHAR(80) NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    FOREIGN KEY (org_id, business_id) REFERENCES receptionist_businesses (org_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_receptionist_numbers_business
    ON receptionist_numbers (org_id, business_id);

-- What the receptionist may say: facts, FAQs and services. Only approved rows
-- are used; anything else is answered with "I don't have that information".
CREATE TABLE IF NOT EXISTS receptionist_entries (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      UUID NOT NULL,
    business_id UUID NOT NULL,
    kind        VARCHAR(10)  NOT NULL CHECK (kind IN ('fact', 'faq', 'service')),
    title       VARCHAR(160) NOT NULL DEFAULT '',
    body        TEXT         NOT NULL DEFAULT '',
    price_pence INT CHECK (price_pence >= 0),
    price_kind  VARCHAR(10)  NOT NULL DEFAULT '',
    plus_vat    BOOLEAN      NOT NULL DEFAULT FALSE,
    offered     BOOLEAN      NOT NULL DEFAULT TRUE,
    approved    BOOLEAN      NOT NULL DEFAULT FALSE,
    approved_by UUID REFERENCES users(id) ON DELETE SET NULL,
    approved_at TIMESTAMPTZ,
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    FOREIGN KEY (org_id, business_id) REFERENCES receptionist_businesses (org_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_receptionist_entries_business
    ON receptionist_entries (org_id, business_id, created_at);

-- Who a caller can be put through to.
CREATE TABLE IF NOT EXISTS receptionist_transfers (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      UUID NOT NULL,
    business_id UUID NOT NULL,
    label       VARCHAR(60) NOT NULL,
    number      VARCHAR(20) NOT NULL,
    always      BOOLEAN     NOT NULL DEFAULT FALSE,
    position    INT         NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    FOREIGN KEY (org_id, business_id) REFERENCES receptionist_businesses (org_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_receptionist_transfers_label
    ON receptionist_transfers (org_id, business_id, lower(label));

-- A caller who left their details. The same number ringing again is the same
-- lead, within one business only.
CREATE TABLE IF NOT EXISTS receptionist_leads (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      UUID NOT NULL,
    business_id UUID NOT NULL,
    name        VARCHAR(120) NOT NULL DEFAULT '',
    phone       VARCHAR(20)  NOT NULL DEFAULT '',
    email       VARCHAR(255) NOT NULL DEFAULT '',
    status      VARCHAR(10)  NOT NULL DEFAULT 'new' CHECK (status IN ('new', 'done')),
    -- Where it is in the CRM. crm_target says which CRM the id belongs to, so
    -- pointing the business at another one never reuses it.
    crm_target  VARCHAR(400) NOT NULL DEFAULT '',
    crm_lead_id VARCHAR(64)  NOT NULL DEFAULT '',
    first_at    TIMESTAMPTZ  NOT NULL,
    last_at     TIMESTAMPTZ  NOT NULL,
    UNIQUE (org_id, business_id, id),
    FOREIGN KEY (org_id, business_id) REFERENCES receptionist_businesses (org_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_receptionist_leads_phone
    ON receptionist_leads (org_id, business_id, phone) WHERE phone <> '';
CREATE INDEX IF NOT EXISTS idx_receptionist_leads_business
    ON receptionist_leads (org_id, business_id, last_at DESC);

CREATE TABLE IF NOT EXISTS receptionist_calls (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id           UUID NOT NULL,
    business_id      UUID NOT NULL,
    channel_id       VARCHAR(128) NOT NULL UNIQUE,
    caller           VARCHAR(20)  NOT NULL DEFAULT '',
    dialled          VARCHAR(20)  NOT NULL DEFAULT '',
    status           VARCHAR(20)  NOT NULL DEFAULT 'active',
    end_reason       VARCHAR(40)  NOT NULL DEFAULT '',
    state            JSONB        NOT NULL DEFAULT '{}',
    started_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    ended_at         TIMESTAMPTZ,
    duration_seconds INT          NOT NULL DEFAULT 0,
    -- Written once, shortly after the call ends (wrapped_at).
    wrapped_at       TIMESTAMPTZ,
    outcome          VARCHAR(20)  NOT NULL DEFAULT '',
    urgent           BOOLEAN      NOT NULL DEFAULT FALSE,
    transferred_to   VARCHAR(60)  NOT NULL DEFAULT '',
    summary          TEXT         NOT NULL DEFAULT '',
    -- The caller's own words, so they go when the transcript goes.
    questions        JSONB        NOT NULL DEFAULT '[]',
    lead_id          UUID,
    transcript_deleted_at TIMESTAMPTZ,
    UNIQUE (org_id, business_id, id),
    FOREIGN KEY (org_id, business_id) REFERENCES receptionist_businesses (org_id, id) ON DELETE CASCADE,
    -- Deferred: deleting a business removes its leads and calls in either order.
    FOREIGN KEY (org_id, business_id, lead_id) REFERENCES receptionist_leads (org_id, business_id, id)
        DEFERRABLE INITIALLY DEFERRED
);
CREATE INDEX IF NOT EXISTS idx_receptionist_calls_business
    ON receptionist_calls (org_id, business_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_receptionist_calls_lead
    ON receptionist_calls (lead_id) WHERE lead_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_receptionist_calls_unwrapped
    ON receptionist_calls (ended_at) WHERE wrapped_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_receptionist_calls_started
    ON receptionist_calls (started_at);

CREATE TABLE IF NOT EXISTS receptionist_turns (
    org_id      UUID NOT NULL,
    business_id UUID NOT NULL,
    call_id     UUID NOT NULL,
    turn        INT  NOT NULL,
    role        VARCHAR(10) NOT NULL,
    content     TEXT        NOT NULL DEFAULT '',
    interrupted BOOLEAN     NOT NULL DEFAULT FALSE,
    timings     JSONB       NOT NULL DEFAULT '{}',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (call_id, turn, role),
    FOREIGN KEY (org_id, business_id, call_id) REFERENCES receptionist_calls (org_id, business_id, id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS receptionist_messages (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id       UUID NOT NULL,
    business_id  UUID NOT NULL,
    call_id      UUID NOT NULL,
    seq          INT  NOT NULL DEFAULT 1,
    caller_name  VARCHAR(120) NOT NULL DEFAULT '',
    phone        VARCHAR(20)  NOT NULL DEFAULT '',
    body         TEXT         NOT NULL,
    confirmed    BOOLEAN      NOT NULL DEFAULT FALSE,
    created_at   TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    UNIQUE (call_id, seq),
    FOREIGN KEY (org_id, business_id, call_id) REFERENCES receptionist_calls (org_id, business_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_receptionist_messages_business
    ON receptionist_messages (org_id, business_id, created_at DESC);

-- What still has to be told to someone else about a call: the CRM (once) and
-- each notification channel (once each). The unique key is what stops a second
-- lead or a second alert for the same call.
CREATE TABLE IF NOT EXISTS receptionist_deliveries (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id       UUID NOT NULL,
    business_id  UUID NOT NULL,
    call_id      UUID NOT NULL,
    kind         VARCHAR(10)  NOT NULL CHECK (kind IN ('crm', 'alert')),
    channel_id   UUID         NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
    status       VARCHAR(10)  NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'done', 'failed')),
    attempts     INT          NOT NULL DEFAULT 0,
    next_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    leased_until TIMESTAMPTZ,
    last_error   TEXT         NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    done_at      TIMESTAMPTZ,
    UNIQUE (call_id, kind, channel_id),
    FOREIGN KEY (org_id, business_id, call_id) REFERENCES receptionist_calls (org_id, business_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_receptionist_deliveries_due
    ON receptionist_deliveries (next_at) WHERE status = 'pending';

-- Minutes of calls whose records have been deleted, so a month's usage does
-- not shrink. Holds no personal data.
CREATE TABLE IF NOT EXISTS receptionist_minutes (
    org_id      UUID NOT NULL,
    business_id UUID NOT NULL,
    month       DATE NOT NULL,
    calls       INT    NOT NULL DEFAULT 0,
    seconds     BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (org_id, business_id, month),
    FOREIGN KEY (org_id, business_id) REFERENCES receptionist_businesses (org_id, id) ON DELETE CASCADE
);

-- No agent is created here. The feature is switched on workspace by workspace
-- (RECEPTIONIST_ORGS), and the server adds the agent only to those.
