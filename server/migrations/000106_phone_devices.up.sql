-- Migration 106: phones that ring for a call while the JobShout app is closed.
--
-- One row an app install that can ring. An iPhone rings through a token of its
-- own (PushKit), next to the one for notifications in devices.push_token. An
-- Android phone uses that one for both, so voip_token is NULL. Signing out
-- deletes the device, and this with it.
--
-- IDEMPOTENCY IS MANDATORY (migrate.go replays every *.up.sql on boot).

CREATE TABLE IF NOT EXISTS phone_devices (
    device_id  UUID PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
    voip_token VARCHAR(512) UNIQUE,
    sandbox    BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
