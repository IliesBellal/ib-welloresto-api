-- Retire la date de fin des récompenses. À ne passer qu'après être revenu à
-- un code qui ne lit pas la colonne.
ALTER TABLE customer_rewards DROP COLUMN IF EXISTS expires_at;
