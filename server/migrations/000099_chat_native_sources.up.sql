-- Chat from the native apps. The iPhone app starts sessions and sends turns
-- with source 'ios', and the Android app with 'android', but chat_sessions and
-- chat_messages only allowed 'web', 'telegram' and 'api' (000009). Every
-- native POST /chat/sessions failed the CHECK and returned 500.
--
-- Guarded so a replay on boot changes nothing once 'android' is allowed.

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'chat_sessions'::regclass
          AND conname  = 'chat_sessions_source_check'
          AND pg_get_constraintdef(oid) LIKE '%android%'
    ) THEN
        ALTER TABLE chat_sessions DROP CONSTRAINT IF EXISTS chat_sessions_source_check;
        ALTER TABLE chat_sessions ADD CONSTRAINT chat_sessions_source_check
            CHECK (source IN ('web', 'telegram', 'api', 'ios', 'android'));
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'chat_messages'::regclass
          AND conname  = 'chat_messages_source_check'
          AND pg_get_constraintdef(oid) LIKE '%android%'
    ) THEN
        ALTER TABLE chat_messages DROP CONSTRAINT IF EXISTS chat_messages_source_check;
        ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_source_check
            CHECK (source IN ('web', 'telegram', 'api', 'ios', 'android'));
    END IF;
END $$;
