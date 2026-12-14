-- Reads done with POST were recorded as actions: the model picker's access
-- check (every page that shows one) as Settings "check_created", and the
-- agent cost estimate and import preview as Agents actions. They made
-- Settings the top feature on Usage. The routes are quiet now; drop what
-- was recorded. Replay-safe: the second run finds nothing.
UPDATE usage_records r SET usage_event_id = NULL
  FROM usage_events e
 WHERE r.usage_event_id = e.id
   AND ((e.feature = 'Settings' AND e.action = 'check_created')
     OR (e.feature = 'Agents' AND e.action IN ('agent_estimate', 'agent_import_previewed')));

UPDATE jobs j SET usage_event_id = NULL
  FROM usage_events e
 WHERE j.usage_event_id = e.id
   AND ((e.feature = 'Settings' AND e.action = 'check_created')
     OR (e.feature = 'Agents' AND e.action IN ('agent_estimate', 'agent_import_previewed')));

DELETE FROM usage_events
 WHERE (feature = 'Settings' AND action = 'check_created')
    OR (feature = 'Agents' AND action IN ('agent_estimate', 'agent_import_previewed'));
