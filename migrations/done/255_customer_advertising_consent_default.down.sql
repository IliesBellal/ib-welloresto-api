-- Anciennement 235 (numéro en double) : déjà appliquée sous ce numéro.
-- Retour au DEFAULT true. Les fiches des plateformes passées à false ne sont
-- pas restaurées (elles n'auraient jamais dû être contactables).
ALTER TABLE customer ALTER COLUMN advertising_consent SET DEFAULT true;
