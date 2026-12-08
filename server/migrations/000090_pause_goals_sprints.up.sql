-- Pause and Stop for goals and sprint (multi-agent) jobs in the Tasks menu.
-- Replays on every boot: each check is widened only when it lacks the new
-- statuses (the 062/085 pattern), so a replay never narrows it again.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'agent_goals'::regclass
               AND conname = 'agent_goals_status_check' AND pg_get_constraintdef(oid) NOT LIKE '%stopped%') THEN
        ALTER TABLE agent_goals DROP CONSTRAINT agent_goals_status_check;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'agent_goals'::regclass
                   AND conname = 'agent_goals_status_check') THEN
        ALTER TABLE agent_goals ADD CONSTRAINT agent_goals_status_check
            CHECK (status IN ('pending','planning','executing','reflecting','paused','stopped','completed','failed'));
    END IF;
    IF EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'multi_agent_jobs'::regclass
               AND conname = 'multi_agent_jobs_status_check' AND pg_get_constraintdef(oid) NOT LIKE '%stopped%') THEN
        ALTER TABLE multi_agent_jobs DROP CONSTRAINT multi_agent_jobs_status_check;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'multi_agent_jobs'::regclass
                   AND conname = 'multi_agent_jobs_status_check') THEN
        ALTER TABLE multi_agent_jobs ADD CONSTRAINT multi_agent_jobs_status_check
            CHECK (status IN ('pending','planning','executing','reviewing','paused','stopped','completed','failed'));
    END IF;
END $$;
