-- Back to 000009's sources. NOT VALID keeps existing 'ios'/'android' rows;
-- only new rows are checked.
ALTER TABLE chat_sessions DROP CONSTRAINT IF EXISTS chat_sessions_source_check;
ALTER TABLE chat_sessions ADD CONSTRAINT chat_sessions_source_check
    CHECK (source IN ('web', 'telegram', 'api')) NOT VALID;
ALTER TABLE chat_messages DROP CONSTRAINT IF EXISTS chat_messages_source_check;
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_source_check
    CHECK (source IN ('web', 'telegram', 'api')) NOT VALID;
