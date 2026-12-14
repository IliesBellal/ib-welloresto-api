-- Mesure d'audience du parcours de réservation et du widget (lot F,
-- docs/reservation-widget.md §7, docs/mesure-audience.md « Réservation ») :
-- onglet Réservation de la page Analyse du back-office.
--
-- Mesure ANONYME, mêmes règles que sno_events (migration 194) : ni IP, ni
-- cookie, ni identifiant persistant ; visit_id tiré au hasard à chaque
-- chargement de page par le widget (jamais stocké sur le site du restaurant)
-- ou par onglet sur le site de réservation ; host = nom de domaine seul de
-- la page qui porte le widget ; conservation 25 mois
-- (CleanupOldAudienceEvents).
--
-- 1. rsv_events : événements d'audience (widget et parcours).
-- 2. rsv_booking_attributions : d'où vient une réservation en ligne (canal,
--    source, site), écrite avec la réservation. Pas de visit_id : une
--    réservation est nominative, l'y rattacher relierait la visite anonyme à
--    une personne.
--
-- Sans elle, la mesure est ignorée sans erreur et la réservation se fait
-- normalement. Rejouable.
CREATE TABLE IF NOT EXISTS rsv_events (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    merchant_id  varchar(64)  NOT NULL,
    event_type   varchar(32)  NOT NULL,
    channel      varchar(10)  NOT NULL,
    visit_id     uuid         NULL,
    source       varchar(32)  NULL,
    host         varchar(255) NULL,
    detail       varchar(32)  NULL,
    created_at   timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT chk_rsv_events_channel CHECK (channel IN ('web', 'widget')),
    CONSTRAINT chk_rsv_events_type CHECK (event_type IN (
        'widget_load', 'widget_open', 'form_view', 'slots_view', 'slot_selected',
        'details_view', 'guarantee_view'))
);
CREATE INDEX IF NOT EXISTS idx_rsv_events_merchant ON rsv_events (merchant_id, created_at);
CREATE INDEX IF NOT EXISTS idx_rsv_events_created ON rsv_events (created_at);

CREATE TABLE IF NOT EXISTS rsv_booking_attributions (
    booking_id   integer      PRIMARY KEY,
    merchant_id  varchar(64)  NOT NULL,
    channel      varchar(10)  NOT NULL,
    source       varchar(32)  NULL,
    host         varchar(255) NULL,
    created_at   timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT chk_rsv_attr_channel CHECK (channel IN ('web', 'widget'))
);
CREATE INDEX IF NOT EXISTS idx_rsv_attr_merchant ON rsv_booking_attributions (merchant_id, created_at);
CREATE INDEX IF NOT EXISTS idx_rsv_attr_created ON rsv_booking_attributions (created_at);

COMMENT ON TABLE rsv_events IS 'Mesure d''audience anonyme du parcours de réservation et du widget (docs/reservation-widget.md §7). Purge à 25 mois.';
COMMENT ON TABLE rsv_booking_attributions IS 'Origine d''une réservation en ligne : canal (web, widget), source, site (domaine seul). Purge à 25 mois.';
