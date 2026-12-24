-- cash_registers_items.mop : varchar(10) -> varchar(20), comme payments.mop.
--
-- Bug existant (compte client, migration 220) : à la fermeture d'une caisse,
-- les mouvements de compte client passés dessus entrent dans le Z sous les
-- codes ACCOUNT_IN_<moyen> / ACCOUNT_OUT_<moyen> (13 à 20 caractères,
-- customeraccount.RegisterLines). Leur insertion dans cash_registers_items
-- échoue (« value too long ») et la caisse ne peut plus être fermée. Constaté
-- sur staging le 2026-12-12 : le registre 1179 porte deux versements CB.
--
-- Agrandir une colonne varchar ne réécrit pas la table (changement de
-- métadonnées seulement). Indépendante du plan réservation : peut partir en
-- production seule. Rejouable.
ALTER TABLE cash_registers_items ALTER COLUMN mop TYPE varchar(20);

COMMENT ON COLUMN cash_registers_items.mop IS 'Code du moyen de paiement de la ligne du Z (payments.mop, ou ACCOUNT_IN_/ACCOUNT_OUT_<moyen> pour les mouvements de compte client). Même longueur que payments.mop.';
