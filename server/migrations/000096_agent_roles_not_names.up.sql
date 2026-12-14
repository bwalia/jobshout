-- Builtin agents whose role repeated their name: the Agents page hides a role
-- equal to the name, so these (the HR & Careers agents among them) had no
-- subtitle. Give them the job title their seed now uses. Only a role still
-- equal to the name is changed, so an edited role is kept; replays are no-ops.
UPDATE agents a SET role = v.role, updated_at = NOW()
FROM (VALUES
  ('Career Agent', 'Job Search Coach'),
  ('Freelancer Assistant', 'Freelance Business Manager'),
  ('Hiring Assistant', 'Recruiter'),
  ('Interview Prep', 'Interview Coach'),
  ('Marketing Email Writer', 'Email Copywriter'),
  ('Marketing Manager', 'Campaign Planner'),
  ('Project Breakdown', 'Project Planner'),
  ('Proposal Generator', 'Proposal Writer'),
  ('Skill Gap Analysis', 'Skills Analyst'),
  ('Talent Matchmaker', 'Talent Scout'),
  ('Team Builder', 'Team Designer'),
  ('Video Producer', 'Video Creator')
) AS v(name, role)
WHERE a.name = v.name AND lower(a.role) = lower(v.name) AND a.metadata ? 'builtin';
