-- Retour arrière de 241_booking_guarantee_auto_charge.
UPDATE labels SET label = 'Frais de réservation'
WHERE label_value = 'BOOKING' AND label_type = 'mop';
DROP INDEX IF EXISTS idx_booking_guarantees_auto_charge_at;
ALTER TABLE booking_guarantees
    DROP COLUMN IF EXISTS auto_charge_at,
    DROP COLUMN IF EXISTS auto_charge;
ALTER TABLE bookings_settings DROP COLUMN IF EXISTS guarantee_auto_charge;
