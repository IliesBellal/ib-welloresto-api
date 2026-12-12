-- Retour arrière de 240 : échoue si une ligne dépasse 10 caractères (voulu :
-- on ne tronque pas un Z figé).
ALTER TABLE cash_registers_items ALTER COLUMN mop TYPE varchar(10);
COMMENT ON COLUMN cash_registers_items.mop IS NULL;
