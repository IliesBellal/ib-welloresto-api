-- Blocage ponctuel des réservations en ligne
-- (docs/reservation-tables-v2.md §6).
--
--   booking_blocks   du starts_on au ends_on (dates locales, bornes
--                    comprises), toute la journée ou de time_from à time_to
--                    (heures locales, fin non comprise) :
--                      full    « Complet » : créneaux affichés complets
--                      closed  « Fermé » : créneaux retirés
--                      limit   pas plus de max_covers couverts présents en
--                              même temps
--                    Vaut en mode couverts et en mode tables. Le personnel
--                    n'est pas bloqué, les réservations existantes ne bougent
--                    pas. Jamais effacés : deleted_at / deleted_by.
--
-- Sans la migration, l'API marche comme avant (aucun blocage) et en créer un
-- répond 409 blocks_migration_pending. Ordre indifférent. Rejouable.

CREATE TABLE IF NOT EXISTS booking_blocks (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    merchant_id varchar(64) NOT NULL,
    starts_on   date NOT NULL,
    ends_on     date NOT NULL,
    time_from   time NULL,
    time_to     time NULL,
    kind        varchar(10) NOT NULL,
    max_covers  integer NULL,
    source      varchar(32) NOT NULL,
    created_by  varchar(64) NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    deleted_at  timestamptz NULL,
    deleted_by  varchar(64) NULL,
    CONSTRAINT booking_blocks_dates CHECK (ends_on >= starts_on),
    CONSTRAINT booking_blocks_times CHECK (
        (time_from IS NULL AND time_to IS NULL)
        OR (time_from IS NOT NULL AND time_to IS NOT NULL AND time_to > time_from)),
    CONSTRAINT booking_blocks_kind CHECK (kind IN ('full', 'closed', 'limit')),
    CONSTRAINT booking_blocks_max_covers CHECK ((kind = 'limit') = (max_covers IS NOT NULL) AND (max_covers IS NULL OR max_covers > 0))
);

CREATE INDEX IF NOT EXISTS idx_booking_blocks_merchant
    ON booking_blocks (merchant_id, ends_on) WHERE deleted_at IS NULL;
