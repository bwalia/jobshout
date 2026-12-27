DELETE FROM receptionist_transfers WHERE user_id IS NOT NULL;
ALTER TABLE receptionist_transfers DROP COLUMN IF EXISTS user_id;
ALTER TABLE receptionist_businesses DROP COLUMN IF EXISTS link;
DROP TABLE IF EXISTS phone_calls;
