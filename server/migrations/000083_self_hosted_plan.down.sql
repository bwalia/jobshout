DELETE FROM plan_limits WHERE (provider = 'ollama' AND kind = 'text') OR (provider = 'mflux' AND kind = 'image');
UPDATE model_access_rules SET access_type = 'free', required_plan = NULL
WHERE ((kind = 'text' AND provider = 'ollama') OR (kind = 'image' AND provider = 'mflux')) AND model = '*' AND required_plan = 'basic';
DELETE FROM plans WHERE code IN ('free', 'basic')
  AND NOT EXISTS (SELECT 1 FROM org_subscriptions s WHERE s.plan_code = plans.code);
