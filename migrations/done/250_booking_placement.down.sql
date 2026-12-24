-- Retour arrière de 250_booking_placement (les fermetures sont perdues).
DROP TABLE IF EXISTS booking_closures;
ALTER TABLE locations DROP COLUMN IF EXISTS booking_min_covers;
ALTER TABLE locations DROP COLUMN IF EXISTS booking_priority;
ALTER TABLE floors DROP COLUMN IF EXISTS booking_priority;
ALTER TABLE bookings_settings DROP CONSTRAINT IF EXISTS bookings_settings_table_fill_mode_check;
ALTER TABLE bookings_settings DROP COLUMN IF EXISTS table_fill_mode;
