-- Per-organisation settings (JSON), starting with hide_admin_agents: hide the
-- Admin / Infra specialists from the Agents page.
ALTER TABLE organizations ADD COLUMN IF NOT EXISTS settings JSONB NOT NULL DEFAULT '{}'::jsonb;

-- The infra specialists declare their category (their seeds now do too), so
-- they group under Admin / Infra instead of mixing with everyday agents.
UPDATE agents
SET metadata = metadata || '{"category": "Admin / Infra"}'::jsonb, updated_at = NOW()
WHERE metadata->>'builtin' IN ('linux_patch', 'secrets_rotation', 'ab_testing', 'waf_lab')
  AND NOT (metadata ? 'category');

-- User-facing descriptions named internal hosts. 000045 / 000049 only insert,
-- so this runs after them on every boot and only touches the old text.
UPDATE agents
SET description = 'Manages weighted and canary traffic splits for A/B tests: change the weights, promote or roll back a variant, and watch live assignment.', updated_at = NOW()
WHERE metadata->>'builtin' = 'ab_testing' AND description LIKE '%fictionally.org%';

UPDATE agents
SET description = 'Rotates secrets in HashiCorp Vault or WSLVault without downtime: KV v2 dual-version windows, transit key rotation and database lease cutover plans. Can also update Kubernetes Secrets, ExternalSecrets and GitHub Actions secrets, then restart the services that use them.', updated_at = NOW()
WHERE metadata->>'builtin' = 'secrets_rotation' AND description LIKE '%vault.workstation.co.uk%';
