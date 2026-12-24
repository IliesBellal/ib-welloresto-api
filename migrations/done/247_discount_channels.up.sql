-- Canaux de vente d'une promotion (docs/promotions-canaux.md).
--
--   discounts.discount_channels   canaux où la promotion s'applique, séparés par
--                                 des espaces : POS (caisse), KIOSK (borne),
--                                 SNO (ScanNOrder). NULL ou vide = tous les
--                                 canaux : toutes les promotions existantes
--                                 gardent leur comportement.
--
-- À appliquer AVANT l'API (le pricing lit la colonne). Rejouable.

ALTER TABLE discounts ADD COLUMN IF NOT EXISTS discount_channels varchar(40) NULL;
