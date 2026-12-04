-- Monthly allowances per plan for built-in models on JobShout's key. Calls
-- count (not tokens), per calendar month (UTC), from usage_records (text) and
-- generated_images (images) where key_source = 'platform'. Own keys and
-- internal orgs have no limit. The most specific scope wins: a provider
-- before '*', then an exact model, the longest pattern, '*'.
CREATE TABLE IF NOT EXISTS plan_limits (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    plan_code     TEXT NOT NULL REFERENCES plans(code) ON DELETE CASCADE,
    kind          TEXT NOT NULL CHECK (kind IN ('text', 'image')),
    provider      TEXT NOT NULL DEFAULT '*',
    model         TEXT NOT NULL DEFAULT '*',
    monthly_limit INTEGER NOT NULL CHECK (monthly_limit >= 0),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (plan_code, kind, provider, model)
);

INSERT INTO plan_limits (plan_code, kind, provider, model, monthly_limit)
SELECT v.plan_code, v.kind, v.provider, v.model, v.monthly_limit
FROM (VALUES
    ('pro',      'text',  'claude', '*',       1000),
    ('pro',      'text',  'openai', '*',       1000),
    ('pro',      'text',  'gemini', '*',       1000),
    ('pro',      'text',  'grok',   '*',       1000),
    ('pro',      'image', '*',      '*',       100),
    ('pro_plus', 'text',  'claude', '*',       3000),
    ('pro_plus', 'text',  'claude', '*opus*',  300),
    ('pro_plus', 'text',  'claude', '*fable*', 300),
    ('pro_plus', 'text',  'openai', '*',       3000),
    ('pro_plus', 'text',  'gemini', '*',       3000),
    ('pro_plus', 'text',  'grok',   '*',       3000),
    ('pro_plus', 'image', '*',      '*',       300)
) AS v(plan_code, kind, provider, model, monthly_limit)
WHERE EXISTS (SELECT 1 FROM plans p WHERE p.code = v.plan_code)
  AND NOT EXISTS (
    SELECT 1 FROM plan_limits l
    WHERE l.plan_code = v.plan_code AND l.kind = v.kind AND l.provider = v.provider AND l.model = v.model);

CREATE INDEX IF NOT EXISTS idx_usage_records_org_key_source
    ON usage_records (org_id, key_source, created_at);
CREATE INDEX IF NOT EXISTS idx_generated_images_org_key_source
    ON generated_images (org_id, key_source, created_at);
