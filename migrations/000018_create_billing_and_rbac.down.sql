DROP TABLE IF EXISTS billing_transactions;
DROP TABLE IF EXISTS billing_subscriptions;
DROP TABLE IF EXISTS billing_offers;

ALTER TABLE users DROP COLUMN IF EXISTS system_role;
