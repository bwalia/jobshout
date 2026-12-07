-- Migration 084: Claude on AWS Bedrock as a provider of its own ("bedrock").
--
-- Bedrock models run on JobShout's AWS account only (there is no own-key
-- option), so they need a subscription: Pro, like Claude on Anthropic's API,
-- with the same monthly allowance per provider. Idempotent: migrations replay
-- on every boot.

INSERT INTO model_access_rules (kind, provider, model, access_type, required_plan)
SELECT 'text', 'bedrock', '*', 'subscription', 'pro'
WHERE EXISTS (SELECT 1 FROM plans WHERE code = 'pro')
  AND NOT EXISTS (
    SELECT 1 FROM model_access_rules r WHERE r.kind = 'text' AND r.provider = 'bedrock' AND r.model = '*');

INSERT INTO plan_limits (plan_code, kind, provider, model, monthly_limit)
SELECT v.plan_code, 'text', 'bedrock', '*', v.monthly_limit
FROM (VALUES ('pro', 1000), ('pro_plus', 3000)) AS v(plan_code, monthly_limit)
WHERE EXISTS (SELECT 1 FROM plans p WHERE p.code = v.plan_code)
  AND NOT EXISTS (
    SELECT 1 FROM plan_limits l
    WHERE l.plan_code = v.plan_code AND l.kind = 'text' AND l.provider = 'bedrock' AND l.model = '*');
