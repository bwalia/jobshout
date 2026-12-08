UPDATE agent_goals SET status = 'failed' WHERE status IN ('paused', 'stopped');
ALTER TABLE agent_goals DROP CONSTRAINT IF EXISTS agent_goals_status_check;
ALTER TABLE agent_goals ADD CONSTRAINT agent_goals_status_check
    CHECK (status IN ('pending','planning','executing','reflecting','completed','failed'));

UPDATE multi_agent_jobs SET status = 'failed' WHERE status IN ('paused', 'stopped');
ALTER TABLE multi_agent_jobs DROP CONSTRAINT IF EXISTS multi_agent_jobs_status_check;
ALTER TABLE multi_agent_jobs ADD CONSTRAINT multi_agent_jobs_status_check
    CHECK (status IN ('pending','planning','executing','reviewing','completed','failed'));
