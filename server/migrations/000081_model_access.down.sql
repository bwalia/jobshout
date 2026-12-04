ALTER TABLE generated_images DROP COLUMN IF EXISTS key_source;
ALTER TABLE usage_records    DROP COLUMN IF EXISTS key_source;
DROP TABLE IF EXISTS stripe_webhook_events;
DROP TABLE IF EXISTS org_provider_keys;
DROP TABLE IF EXISTS org_provider_access;
DROP TABLE IF EXISTS org_subscriptions;
DROP TABLE IF EXISTS model_access_rules;
DROP TABLE IF EXISTS plans;
