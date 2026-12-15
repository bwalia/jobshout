-- Which push service a device's token belongs to: APNs (iPhone, Mac) or FCM
-- (Android). Existing tokens all came from the iPhone app, so the default is
-- apns. Replays on boot: IF NOT EXISTS / the constraint guard make it a no-op.
ALTER TABLE devices
    ADD COLUMN IF NOT EXISTS push_provider VARCHAR(8) NOT NULL DEFAULT 'apns';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'devices_push_provider_check'
    ) THEN
        ALTER TABLE devices
            ADD CONSTRAINT devices_push_provider_check CHECK (push_provider IN ('apns', 'fcm'));
    END IF;
END $$;
