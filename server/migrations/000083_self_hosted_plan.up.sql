-- Migration 083: JobShout's self-hosted models need a subscription.
--
-- A new, cheaper plan (Basic) covers the self-hosted models only; Pro and Pro
-- Plus rank higher, so they include them. Orgs without a subscription keep a
-- small monthly free allowance of self-hosted calls (plan 'free', which is
-- never sold: inactive, so it is not offered at checkout). Every statement is
-- idempotent: migrations replay on every boot.

INSERT INTO plans (code, name, rank, description)
SELECT 'basic', 'JobShout Basic', 5, 'JobShout''s self-hosted text and image models'
WHERE NOT EXISTS (SELECT 1 FROM plans WHERE code = 'basic');

INSERT INTO plans (code, name, rank, description, is_active)
SELECT 'free', 'Free allowance', 0, 'Monthly self-hosted calls for orgs without a subscription', FALSE
WHERE NOT EXISTS (SELECT 1 FROM plans WHERE code = 'free');

-- Self-hosted text and images move from free to Basic. Only the seeded rule is
-- changed: a rule an admin has edited (updated_by set) is left alone.
UPDATE model_access_rules
SET access_type = 'subscription', required_plan = 'basic', updated_at = NOW()
WHERE ((kind = 'text' AND provider = 'ollama') OR (kind = 'image' AND provider = 'mflux'))
  AND model = '*' AND access_type = 'free' AND required_plan IS NULL AND updated_by IS NULL;

INSERT INTO model_access_rules (kind, provider, model, access_type, required_plan)
SELECT v.kind, v.provider, '*', 'subscription', 'basic'
FROM (VALUES ('text', 'ollama'), ('image', 'mflux')) AS v(kind, provider)
WHERE NOT EXISTS (
    SELECT 1 FROM model_access_rules r WHERE r.kind = v.kind AND r.provider = v.provider AND r.model = '*');

-- Monthly self-hosted allowances. 0 means unlimited (Pro Plus); the provider
-- rows are needed because a plan's image '*' row would otherwise cover mflux.
INSERT INTO plan_limits (plan_code, kind, provider, model, monthly_limit)
SELECT v.plan_code, v.kind, v.provider, '*', v.monthly_limit
FROM (VALUES
    ('free',     'text',  'ollama', 50),
    ('free',     'image', 'mflux',  10),
    ('basic',    'text',  'ollama', 2000),
    ('basic',    'image', 'mflux',  200),
    ('pro',      'text',  'ollama', 5000),
    ('pro',      'image', 'mflux',  500),
    ('pro_plus', 'text',  'ollama', 0),
    ('pro_plus', 'image', 'mflux',  0)
) AS v(plan_code, kind, provider, monthly_limit)
WHERE EXISTS (SELECT 1 FROM plans p WHERE p.code = v.plan_code)
  AND NOT EXISTS (
    SELECT 1 FROM plan_limits l
    WHERE l.plan_code = v.plan_code AND l.kind = v.kind AND l.provider = v.provider AND l.model = '*');
