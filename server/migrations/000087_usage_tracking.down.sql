DROP VIEW IF EXISTS ai_model_usage;
DROP TABLE IF EXISTS usage_events;

ALTER TABLE usage_records DROP COLUMN IF EXISTS usage_event_id;
ALTER TABLE usage_records DROP COLUMN IF EXISTS model_type;
ALTER TABLE usage_records DROP COLUMN IF EXISTS tokens_cached;
ALTER TABLE usage_records DROP COLUMN IF EXISTS tokens_cache_write;
ALTER TABLE usage_records DROP COLUMN IF EXISTS units;
ALTER TABLE usage_records DROP COLUMN IF EXISTS unit_type;
ALTER TABLE usage_records DROP COLUMN IF EXISTS cost_gbp;
ALTER TABLE usage_records DROP COLUMN IF EXISTS fx_usd_gbp;
ALTER TABLE usage_records DROP COLUMN IF EXISTS cost_source;
ALTER TABLE usage_records DROP COLUMN IF EXISTS pricing_id;
ALTER TABLE usage_records DROP COLUMN IF EXISTS feature;

ALTER TABLE pricing_configs DROP COLUMN IF EXISTS model_type;
ALTER TABLE pricing_configs DROP COLUMN IF EXISTS cached_input_price_per_m_token;
ALTER TABLE pricing_configs DROP COLUMN IF EXISTS cache_write_price_per_m_token;
ALTER TABLE pricing_configs DROP COLUMN IF EXISTS unit_price;
ALTER TABLE pricing_configs DROP COLUMN IF EXISTS unit_type;
ALTER TABLE pricing_configs DROP COLUMN IF EXISTS currency;
ALTER TABLE pricing_configs DROP COLUMN IF EXISTS self_hosted;
ALTER TABLE pricing_configs DROP COLUMN IF EXISTS source_url;
