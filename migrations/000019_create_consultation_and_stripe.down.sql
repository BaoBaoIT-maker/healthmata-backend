DROP TABLE IF EXISTS booking_transactions;
DROP TABLE IF EXISTS consultation_bookings;
DROP TABLE IF EXISTS doctors;

ALTER TABLE billing_subscriptions DROP CONSTRAINT IF EXISTS billing_subscriptions_channel_check;
ALTER TABLE billing_subscriptions
    ADD CONSTRAINT billing_subscriptions_channel_check
    CHECK (channel IN ('APPLE_APP_STORE', 'GOOGLE_PLAY', 'SANDBOX_SIMULATOR'));
