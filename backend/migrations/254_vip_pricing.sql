-- VIP status is granted by an administrator after a user's request.
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS vip_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS vip_requested_at TIMESTAMPTZ;

-- Absolute chat-token multiplier for VIP users. Zero means the group has no VIP price.
ALTER TABLE groups
    ADD COLUMN IF NOT EXISTS vip_rate_multiplier DECIMAL(10,4) NOT NULL DEFAULT 0;

COMMENT ON COLUMN groups.vip_rate_multiplier IS
    'Absolute multiplier for VIP chat-token billing. Images, subscriptions and surcharges do not use it.';
