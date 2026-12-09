-- The calculator built into an article (writer_interactive): the draft OpsAPI
-- form's uuid, public id, title and embed_html. NULL when it has none.
--
-- IDEMPOTENCY IS MANDATORY (migrate.go replays every *.up.sql on boot).
ALTER TABLE blog_articles ADD COLUMN IF NOT EXISTS tool JSONB;
