-- Retire les messages de fidélité. À ne passer qu'après être revenu à un code
-- qui ne les lit pas.
DROP INDEX IF EXISTS idx_customer_rewards_expires_at;
ALTER TABLE customer_rewards DROP COLUMN IF EXISTS reminded_at;
ALTER TABLE customer_rewards DROP COLUMN IF EXISTS announced_at;
DROP TABLE IF EXISTS loyalty_messages;
DROP TABLE IF EXISTS merchant_loyalty_settings;
