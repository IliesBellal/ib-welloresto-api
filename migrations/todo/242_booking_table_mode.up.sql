-- Disponibilité par table, combinaisons et placement automatique (lot E,
-- docs/reservation-tables.md §3.1).
--
--   table_combinations            tables qu'on peut rapprocher (2 ou 3),
--                                 calculées après chaque publication du plan
--                                 (source 'auto') ou créées par le
--                                 restaurateur (source 'manual')
--   booked_location.assigned_by   'staff' (défaut : toutes les attributions
--                                 existantes sont manuelles et ne seront
--                                 jamais déplacées) ou 'auto'
--   bookings_settings.table_mode  'covers' (défaut, comportement actuel) ou
--                                 'tables'
--   bookings.needs_placement      réservation confirmée sans table, « à
--                                 placer » par le personnel
--
-- Sans elle, l'API reste en mode 'covers' (aucune erreur), ne calcule aucune
-- combinaison et refuse seulement l'activation du mode 'tables'. Rejouable.
CREATE TABLE IF NOT EXISTS table_combinations (
    id                bigserial    PRIMARY KEY,
    merchant_id       varchar(64)  NOT NULL,
    floor_id          integer      NOT NULL,
    location_ids      integer[]    NOT NULL,
    seats             integer      NOT NULL,
    seats_overridden  boolean      NOT NULL DEFAULT false,
    source            varchar(10)  NOT NULL,
    enabled           boolean      NOT NULL DEFAULT true,
    created_at        timestamptz  NOT NULL DEFAULT now(),
    updated_at        timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT uq_table_combinations UNIQUE (merchant_id, location_ids),
    CONSTRAINT chk_table_combinations_source CHECK (source IN ('auto', 'manual')),
    CONSTRAINT chk_table_combinations_size CHECK (cardinality(location_ids) BETWEEN 2 AND 3),
    CONSTRAINT chk_table_combinations_seats CHECK (seats > 0)
);
CREATE INDEX IF NOT EXISTS idx_table_combinations_merchant
    ON table_combinations (merchant_id) WHERE enabled;

ALTER TABLE booked_location
    ADD COLUMN IF NOT EXISTS assigned_by varchar(10) NOT NULL DEFAULT 'staff';
ALTER TABLE bookings_settings
    ADD COLUMN IF NOT EXISTS table_mode varchar(10) NOT NULL DEFAULT 'covers';
ALTER TABLE bookings
    ADD COLUMN IF NOT EXISTS needs_placement boolean NOT NULL DEFAULT false;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_booked_location_assigned_by') THEN
        ALTER TABLE booked_location
            ADD CONSTRAINT chk_booked_location_assigned_by CHECK (assigned_by IN ('auto', 'staff'));
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_bookings_settings_table_mode') THEN
        ALTER TABLE bookings_settings
            ADD CONSTRAINT chk_bookings_settings_table_mode CHECK (table_mode IN ('covers', 'tables'));
    END IF;
END $$;

COMMENT ON TABLE table_combinations IS 'Tables rapprochables (2 ou 3) : auto = calculée après publication du plan, manual = créée par le restaurateur';
COMMENT ON COLUMN table_combinations.seats_overridden IS 'Places saisies par le restaurateur : jamais recalculées';
COMMENT ON COLUMN booked_location.assigned_by IS 'auto = placement automatique (peut être revu à une modification), staff = choisi par le personnel (jamais déplacé)';
COMMENT ON COLUMN bookings_settings.table_mode IS 'covers = disponibilité en couverts, tables = par table libre avec placement automatique';
COMMENT ON COLUMN bookings.needs_placement IS 'Réservation confirmée sans table en mode tables : à placer par le personnel';
