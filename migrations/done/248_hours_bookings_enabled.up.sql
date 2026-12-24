-- Réservations acceptées ou non sur une plage d'ouverture
-- (docs/reservation-tables-v2.md §1).
--
--   hours_of_operation.bookings_enabled   FALSE : la plage reste ouverte
--                                         (commande, ScanNOrder, Uber Eats)
--                                         mais n'accepte aucune réservation.
--                                         TRUE par défaut : toutes les plages
--                                         existantes gardent leur comportement.
--
-- L'API lit la colonne par to_jsonb (sans elle : réservations acceptées).
-- À appliquer AVANT l'API pour pouvoir enregistrer « Réservations : non ».
-- Rejouable.

ALTER TABLE hours_of_operation ADD COLUMN IF NOT EXISTS bookings_enabled boolean NOT NULL DEFAULT TRUE;
