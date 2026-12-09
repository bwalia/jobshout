-- The interactive blocks in an article (OpsAPI forms: calculators, lead forms,
-- polls, quizzes …), and the blocks it was asked for that could not be built,
-- with why. Replaces the single calculator in `tool` (000093), which stays for
-- now so a pod still on the old version can read it during a rollout.
--
-- unchecked_figures: figures in the article that no verified finding and no
-- block's checked value supports, for a person to check before it goes live.
--
-- IDEMPOTENCY IS MANDATORY (migrate.go replays every *.up.sql on boot).
ALTER TABLE blog_articles ADD COLUMN IF NOT EXISTS blocks JSONB;
ALTER TABLE blog_articles ADD COLUMN IF NOT EXISTS unchecked_figures JSONB;

-- An article written with one calculator keeps it as its block "tool"; its
-- markdown still holds the [[opsapi-tool]] line, which render reads as that
-- block.
UPDATE blog_articles
   SET blocks = jsonb_build_array(tool || '{"key": "tool", "kind": "calculator", "status": "built"}'::jsonb)
 WHERE tool IS NOT NULL AND jsonb_typeof(tool) = 'object' AND blocks IS NULL;
