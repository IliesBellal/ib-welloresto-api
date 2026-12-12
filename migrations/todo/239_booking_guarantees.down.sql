-- Retour arrière de 239_booking_guarantees. Échoue s'il existe des commandes
-- RESERVATION (contrainte de canal) : voulu, on ne les efface pas.
ALTER TABLE orders DROP CONSTRAINT IF EXISTS chk_orders_order_source;
ALTER TABLE orders ADD CONSTRAINT chk_orders_order_source
    CHECK (order_source IS NULL OR order_source IN ('WELLO_RESTO_POS', 'KIOSK', 'SCANNORDER', 'UBER_EATS', 'DELIVEROO'));
DELETE FROM tva_categories WHERE tva_id = -2 AND delivery_type = 'NO_SHOW';
DELETE FROM labels WHERE label_value = 'BOOKING' AND label_type = 'mop';
DROP TABLE IF EXISTS booking_guarantee_attempts;
DROP TABLE IF EXISTS booking_guarantees;
ALTER TABLE bookings DROP COLUMN IF EXISTS late_cancellation;
ALTER TABLE bookings_settings
    DROP COLUMN IF EXISTS guarantee_free_cancellation_hours,
    DROP COLUMN IF EXISTS guarantee_min_party_size,
    DROP COLUMN IF EXISTS guarantee_amount_per_person_cents,
    DROP COLUMN IF EXISTS guarantee_enabled;
