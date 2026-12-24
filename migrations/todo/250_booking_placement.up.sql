-- Placement des réservations en mode « tables »
-- (docs/reservation-tables-v2.md §3).
--
--   bookings_settings.table_fill_mode   'best_fit' (remplir au mieux, défaut),
--                                       'avoid_joining' (éviter de rapprocher
--                                       des tables) ou 'priority' (ordre de
--                                       priorité). S'applique aux nouveaux
--                                       placements seulement.
--   floors.booking_priority             ordre des salles (mode « priorité »).
--   locations.booking_priority          ordre des tables dans leur salle.
--   locations.booking_min_covers        couverts minimum (NULL = aucun) :
--                                       en ligne et placement automatique ;
--                                       le personnel peut passer outre.
--   booking_closures                    fermetures à la réservation d'une
--                                       salle OU d'une table, dates locales,
--                                       bornes comprises (ends_on NULL = sans
--                                       limite ; yearly = chaque année, mois
--                                       et jour seulement). Jamais effacées :
--                                       deleted_at / deleted_by.
--
-- L'API lit ces colonnes par to_jsonb et ignore la table absente : sans la
-- migration, comportement d'avant (remplir au mieux, aucune fermeture).
-- À appliquer AVANT l'API pour enregistrer un autre type de remplissage,
-- l'ordre de priorité ou une fermeture. Rejouable.

ALTER TABLE bookings_settings ADD COLUMN IF NOT EXISTS table_fill_mode varchar(20) NOT NULL DEFAULT 'best_fit';

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'bookings_settings_table_fill_mode_check') THEN
        ALTER TABLE bookings_settings ADD CONSTRAINT bookings_settings_table_fill_mode_check
            CHECK (table_fill_mode IN ('best_fit', 'avoid_joining', 'priority'));
    END IF;
END $$;

ALTER TABLE floors ADD COLUMN IF NOT EXISTS booking_priority integer NULL;
ALTER TABLE locations ADD COLUMN IF NOT EXISTS booking_priority integer NULL;
ALTER TABLE locations ADD COLUMN IF NOT EXISTS booking_min_covers integer NULL;

CREATE TABLE IF NOT EXISTS booking_closures (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    merchant_id varchar(64) NOT NULL,
    floor_id    integer NULL,
    location_id integer NULL,
    starts_on   date NOT NULL,
    ends_on     date NULL,
    yearly      boolean NOT NULL DEFAULT FALSE,
    label       varchar(100) NULL,
    source      varchar(32) NOT NULL,
    created_by  varchar(64) NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    deleted_at  timestamptz NULL,
    deleted_by  varchar(64) NULL,
    CONSTRAINT booking_closures_one_target CHECK ((floor_id IS NULL) <> (location_id IS NULL)),
    CONSTRAINT booking_closures_dates CHECK (ends_on IS NULL OR ends_on >= starts_on)
);

CREATE INDEX IF NOT EXISTS idx_booking_closures_merchant
    ON booking_closures (merchant_id) WHERE deleted_at IS NULL;
