DELETE FROM plan_limits WHERE kind = 'text' AND provider = 'bedrock';
DELETE FROM model_access_rules WHERE kind = 'text' AND provider = 'bedrock' AND model = '*' AND updated_by IS NULL;
