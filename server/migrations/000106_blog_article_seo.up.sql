-- An article's search title and description, and the phrase it is written to be
-- found for. NULL for articles written before they were planned: their post uses
-- the title and the opening words, as before.
--
-- IDEMPOTENCY IS MANDATORY (migrate.go replays every *.up.sql on boot).
ALTER TABLE blog_articles ADD COLUMN IF NOT EXISTS seo JSONB;
