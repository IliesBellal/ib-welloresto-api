-- Rétablit la colonne avec sa valeur par défaut d'origine (true pour tous les
-- établissements). Le code actuel ne la lit pas.
ALTER TABLE merchant_parameters ADD COLUMN IF NOT EXISTS automatically_add_customer_rewards boolean NOT NULL DEFAULT true;
