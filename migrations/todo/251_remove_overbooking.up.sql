-- Fin de la surréservation (docs/reservation-tables-v2.md §3.5).
--
-- Le pourcentage de surréservation est replié dans la capacité de chaque
-- plage d'ouverture, arrondi vers le bas : 40 places + 10 % → 44. Le nombre
-- de réservations acceptées en ligne ne change donc pas. Puis le pourcentage
-- passe à 0 : l'API l'ignore à l'écriture et le renvoie à 0.
--
-- Pourcentage lu sur la première ligne bookings_settings de l'établissement
-- (celle que lit l'API). Rejouable : une fois à 0, rien ne bouge.
-- À appliquer AVANT l'API (l'API ne compte plus la surréservation).

BEGIN;

UPDATE hours_of_operation h
SET booking_capacity = (h.booking_capacity * (100 + s.pct)) / 100
FROM (
    SELECT DISTINCT ON (merchant_id) merchant_id, COALESCE(overbooking_percent, 0) AS pct
    FROM bookings_settings
    ORDER BY merchant_id, id
) s
WHERE s.merchant_id = h.merchant_id
  AND s.pct > 0
  AND h.booking_capacity > 0;

UPDATE bookings_settings SET overbooking_percent = 0
WHERE COALESCE(overbooking_percent, 0) <> 0;

COMMIT;
