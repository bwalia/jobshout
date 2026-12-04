-- Migration 081: access to the built-in AI models.
--
-- Built-in (platform-key) models can need a JobShout subscription; each org
-- chooses, per provider account, to use that subscription or its own API key.
-- Every statement is idempotent: migrations replay on every boot.

-- Subscription plans, ordered by rank: a model that requires a plan is open to
-- every plan of that rank or higher. Names and order are data, not code.
CREATE TABLE IF NOT EXISTS plans (
    code        TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    rank        INT  NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    is_active   BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO plans (code, name, rank, description)
SELECT 'pro', 'JobShout Pro', 10, 'Claude Sonnet and Haiku, GPT, Gemini, Grok and the hosted image models'
WHERE NOT EXISTS (SELECT 1 FROM plans WHERE code = 'pro');
INSERT INTO plans (code, name, rank, description)
SELECT 'pro_plus', 'JobShout Pro Plus', 20, 'Everything in Pro, plus Claude Opus and Fable'
WHERE NOT EXISTS (SELECT 1 FROM plans WHERE code = 'pro_plus');

-- Access rules for built-in models. provider is the provider account
-- (claude, openai, gemini, grok, flux, ...); model is an exact id, a glob
-- (*opus*), or '*' for every model of the provider, so a model added through
-- configuration inherits its provider's rule. The most specific rule wins; a
-- model no rule covers is free.
CREATE TABLE IF NOT EXISTS model_access_rules (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    kind          TEXT NOT NULL CHECK (kind IN ('text', 'image')),
    provider      TEXT NOT NULL,
    model         TEXT NOT NULL DEFAULT '*',
    access_type   TEXT NOT NULL DEFAULT 'free' CHECK (access_type IN ('free', 'subscription')),
    required_plan TEXT REFERENCES plans(code) ON DELETE SET NULL,
    updated_by    UUID REFERENCES users(id) ON DELETE SET NULL,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (kind, provider, model)
);

INSERT INTO model_access_rules (kind, provider, model, access_type, required_plan)
SELECT v.kind, v.provider, v.model, v.access_type, v.required_plan
FROM (VALUES
    ('text',  'claude',     '*',       'subscription', 'pro'),
    ('text',  'claude',     '*opus*',  'subscription', 'pro_plus'),
    ('text',  'claude',     '*fable*', 'subscription', 'pro_plus'),
    ('text',  'openai',     '*',       'subscription', 'pro'),
    ('text',  'gemini',     '*',       'subscription', 'pro'),
    ('text',  'grok',       '*',       'subscription', 'pro'),
    ('text',  'ollama',     '*',       'free',         NULL),
    ('image', 'claude',     '*',       'subscription', 'pro'),
    ('image', 'claude-art', '*',       'subscription', 'pro'),
    ('image', 'openai',     '*',       'subscription', 'pro'),
    ('image', 'gemini',     '*',       'subscription', 'pro'),
    ('image', 'flux',       '*',       'subscription', 'pro'),
    ('image', 'midjourney', '*',       'subscription', 'pro'),
    ('image', 'mflux',      '*',       'free',         NULL)
) AS v(kind, provider, model, access_type, required_plan)
WHERE NOT EXISTS (
    SELECT 1 FROM model_access_rules r
    WHERE r.kind = v.kind AND r.provider = v.provider AND r.model = v.model
);

-- An org's JobShout subscription. Only a verified payment webhook (source
-- 'stripe') or a platform admin (source 'admin') writes it, never the client.
CREATE TABLE IF NOT EXISTS org_subscriptions (
    org_id                 UUID PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    plan_code              TEXT REFERENCES plans(code) ON DELETE SET NULL,
    status                 TEXT NOT NULL DEFAULT 'none'
                           CHECK (status IN ('none', 'active', 'trialing', 'past_due', 'canceled')),
    current_period_end     TIMESTAMPTZ,
    source                 TEXT NOT NULL DEFAULT 'admin' CHECK (source IN ('stripe', 'admin')),
    stripe_customer_id     TEXT,
    stripe_subscription_id TEXT,
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_org_subscriptions_stripe_sub ON org_subscriptions (stripe_subscription_id);

-- Per org and provider account: use the JobShout subscription or the org's
-- own key. No row means platform_subscription.
CREATE TABLE IF NOT EXISTS org_provider_access (
    org_id      UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    provider    TEXT NOT NULL,
    access_mode TEXT NOT NULL DEFAULT 'platform_subscription'
                CHECK (access_mode IN ('platform_subscription', 'own_key')),
    updated_by  UUID REFERENCES users(id) ON DELETE SET NULL,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (org_id, provider)
);

-- An org's own API key per provider account, sealed with SECRETS_ENCRYPTION_KEY
-- (secretbox). last4 is all the API ever returns of it. Switching
-- access_mode never deletes a key.
CREATE TABLE IF NOT EXISTS org_provider_keys (
    org_id          UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    provider        TEXT NOT NULL,
    api_key         TEXT NOT NULL,
    last4           TEXT NOT NULL DEFAULT '',
    key_status      TEXT NOT NULL DEFAULT 'unchecked'
                    CHECK (key_status IN ('unchecked', 'valid', 'invalid')),
    last_checked_at TIMESTAMPTZ,
    last_error      TEXT NOT NULL DEFAULT '',
    updated_by      UUID REFERENCES users(id) ON DELETE SET NULL,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (org_id, provider)
);

-- Stripe events already applied: a redelivered webhook is a no-op.
CREATE TABLE IF NOT EXISTS stripe_webhook_events (
    event_id    TEXT PRIMARY KEY,
    type        TEXT NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Whose key paid for a call: 'platform' (JobShout's) or 'customer' (the
-- org's). Only platform usage counts toward subscription limits.
ALTER TABLE usage_records    ADD COLUMN IF NOT EXISTS key_source TEXT;
ALTER TABLE generated_images ADD COLUMN IF NOT EXISTS key_source TEXT;
