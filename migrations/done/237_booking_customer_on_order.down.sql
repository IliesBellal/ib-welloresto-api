-- Retour arrière de 237_booking_customer_on_order. Les demandes d'avis faites
-- pour une réservation sans commande sont supprimées (order_id redevient
-- obligatoire).
ALTER TABLE review_requests DROP CONSTRAINT IF EXISTS chk_review_requests_subject;
DROP INDEX IF EXISTS uq_review_requests_booking;
DELETE FROM review_requests WHERE order_id IS NULL;
ALTER TABLE review_requests DROP COLUMN IF EXISTS booking_id;
ALTER TABLE review_requests ALTER COLUMN order_id SET NOT NULL;

DROP INDEX IF EXISTS idx_booking_waitlist_seated_location;
ALTER TABLE booking_waitlist
    DROP COLUMN IF EXISTS order_id,
    DROP COLUMN IF EXISTS seated_at,
    DROP COLUMN IF EXISTS location_id;
