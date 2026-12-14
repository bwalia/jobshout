-- A workflow with no steps can't run (the server now refuses), so it isn't
-- active. 000050 seeded "Vault SSH then Linux Patch" as active for every org,
-- but its steps join on builtin agents that are created at boot, after the
-- migration, so many orgs got an active workflow with 0 steps.
--
-- Replays on every boot: only ever moves 0-step active workflows to draft.
UPDATE workflows w
SET status = 'draft', updated_at = NOW()
WHERE w.status = 'active'
  AND NOT EXISTS (SELECT 1 FROM workflow_steps s WHERE s.workflow_id = w.id);
