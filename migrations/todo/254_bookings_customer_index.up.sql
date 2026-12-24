-- Nombre de réservations d'un client (« 3 résas » sur la fiche d'une commande
-- ou d'une réservation) : bookingcore.CustomerBookingCounts compte les lignes de
-- bookings par customer_id. customer.customer_nb_bookings n'étant écrit par aucun
-- code, il valait toujours 0 ; le compteur est désormais calculé à la lecture.
--
-- bookings n'avait aucun index sur customer_id (seul (merchant_id,
-- booking_number) est indexé) : sans lui, chaque comptage parcourt toute la
-- table. Sans cette migration, tout fonctionne ; elle n'est qu'un gain de
-- vitesse. Rejouable.
CREATE INDEX IF NOT EXISTS idx_bookings_customer
    ON bookings (customer_id);
