-- Retire les parcours et la configuration propre des récompenses. À ne passer
-- qu'après être revenu à un code qui ne les lit pas. Les récompenses sans
-- programme (créées à la main) empêchent de remettre NOT NULL : elles sont
-- supprimées si elles n'ont pas été utilisées.
DROP TABLE IF EXISTS customer_loyalty_program_step_products;
DROP TABLE IF EXISTS customer_loyalty_program_steps;
ALTER TABLE customer_loyalty_programs DROP COLUMN IF EXISTS journey_end;
DROP TABLE IF EXISTS customer_reward_products;
DROP INDEX IF EXISTS idx_customer_rewards_customer_merchant;
DELETE FROM customer_rewards WHERE loyalty_program_id IS NULL AND is_used = FALSE;
ALTER TABLE customer_rewards DROP COLUMN IF EXISTS journey_step;
ALTER TABLE customer_rewards DROP COLUMN IF EXISTS max_discount_value;
ALTER TABLE customer_rewards DROP COLUMN IF EXISTS min_order_value;
ALTER TABLE customer_rewards DROP COLUMN IF EXISTS revoked_by;
ALTER TABLE customer_rewards DROP COLUMN IF EXISTS revoked_at;
ALTER TABLE customer_rewards DROP COLUMN IF EXISTS note;
ALTER TABLE customer_rewards DROP COLUMN IF EXISTS created_by_user_id;
ALTER TABLE customer_rewards DROP COLUMN IF EXISTS source;
ALTER TABLE customer_rewards DROP COLUMN IF EXISTS merchant_id;
