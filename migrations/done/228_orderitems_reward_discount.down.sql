-- Retire la part de réduction de fidélité des lignes. À ne passer qu'après
-- être revenu à un code qui n'écrit pas la colonne.
ALTER TABLE orderitems DROP COLUMN IF EXISTS reward_discount;
