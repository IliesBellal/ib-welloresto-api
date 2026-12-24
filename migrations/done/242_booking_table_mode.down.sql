-- Retour arrière de 242_booking_table_mode.
ALTER TABLE bookings DROP COLUMN IF EXISTS needs_placement;
ALTER TABLE bookings_settings DROP CONSTRAINT IF EXISTS chk_bookings_settings_table_mode;
ALTER TABLE bookings_settings DROP COLUMN IF EXISTS table_mode;
ALTER TABLE booked_location DROP CONSTRAINT IF EXISTS chk_booked_location_assigned_by;
ALTER TABLE booked_location DROP COLUMN IF EXISTS assigned_by;
DROP TABLE IF EXISTS table_combinations;
