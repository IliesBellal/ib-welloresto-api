-- Historique d'une réservation (GET /bookings/{booking_id}/history,
-- docs/reservation-tables-v2.md §2) : lecture par réservation, triée par date.
-- Facultative pour l'API (la lecture marche sans, plus lentement).
CREATE INDEX IF NOT EXISTS idx_booking_events_booking
    ON booking_events (merchant_id, booking_id, created_at)
    WHERE booking_id IS NOT NULL;
