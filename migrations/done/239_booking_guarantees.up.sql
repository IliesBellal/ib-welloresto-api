-- Empreinte bancaire des réservations (docs/reservation-empreinte.md, lot D).
--
--   bookings_settings.guarantee_*  réglages de l'établissement (désactivé par
--                 défaut) : montant par personne, couverts minimum, délai
--                 d'annulation gratuite.
--   bookings.late_cancellation     annulation après le délai gratuit : frais
--                 prélevables comme une absence.
--   booking_guarantees             une empreinte (carte enregistrée chez
--                 Stripe, sur le compte de l'établissement) par réservation.
--   booking_guarantee_attempts     chaque tentative de prélèvement.
--   chk_orders_order_source        canal RESERVATION : commande de frais
--                 créée par un prélèvement réussi.
--   tva_categories -2              TVA des frais de non-présentation (10 %).
--   labels BOOKING                 libellé du moyen de paiement des frais
--                 (« Frais de réservation ») : sa propre ligne au Z.
--
-- Jamais de numéro de carte : seulement la marque et les 4 derniers chiffres.
--
-- ORDRE DE DÉPLOIEMENT : avant ou avec le code. Sans elle, l'API fonctionne
-- comme avant : empreinte considérée désactivée. Rejouable.

ALTER TABLE bookings_settings
    ADD COLUMN IF NOT EXISTS guarantee_enabled                 boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS guarantee_amount_per_person_cents integer NULL,
    ADD COLUMN IF NOT EXISTS guarantee_min_party_size          integer NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS guarantee_free_cancellation_hours integer NOT NULL DEFAULT 24;

ALTER TABLE bookings ADD COLUMN IF NOT EXISTS late_cancellation boolean NOT NULL DEFAULT false;

CREATE TABLE IF NOT EXISTS booking_guarantees (
    id                      bigserial    PRIMARY KEY,
    booking_id              integer      NOT NULL UNIQUE,
    merchant_id             varchar(64)  NOT NULL,
    status                  varchar(20)  NOT NULL,
    amount_per_person_cents integer      NOT NULL,
    party_size              integer      NOT NULL,
    free_cancellation_hours integer      NOT NULL,
    policy_text             text         NOT NULL,
    policy_accepted_at      timestamptz  NULL,
    stripe_account_id       varchar(64)  NULL,
    stripe_customer_id      varchar(64)  NULL,
    checkout_session_id     varchar(255) NULL,
    setup_intent_id         varchar(255) NULL,
    payment_method_id       varchar(255) NULL,
    card_brand              varchar(20)  NULL,
    card_last4              char(4)      NULL,
    charged_amount_cents    integer      NULL,
    refunded_amount_cents   integer      NOT NULL DEFAULT 0,
    fee_order_id            integer      NULL,
    charge_deadline         timestamptz  NOT NULL,
    released_at             timestamptz  NULL,
    released_reason         varchar(40)  NULL,
    created_at              timestamptz  NOT NULL DEFAULT now(),
    updated_at              timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT chk_booking_guarantees_status CHECK (status IN (
        'awaiting', 'active', 'unavailable', 'charge_pending', 'charged',
        'charge_failed', 'requires_action', 'released', 'expired', 'refunded', 'disputed'))
);
CREATE INDEX IF NOT EXISTS idx_booking_guarantees_merchant_status ON booking_guarantees (merchant_id, status);
CREATE INDEX IF NOT EXISTS idx_booking_guarantees_deadline ON booking_guarantees (charge_deadline)
    WHERE status IN ('active', 'charge_failed', 'requires_action');

CREATE TABLE IF NOT EXISTS booking_guarantee_attempts (
    id                  bigserial    PRIMARY KEY,
    guarantee_id        bigint       NOT NULL REFERENCES booking_guarantees(id),
    attempt_no          integer      NOT NULL,
    kind                varchar(20)  NOT NULL,
    amount_cents        integer      NOT NULL,
    fee_label           varchar(120) NOT NULL,
    payment_intent_id   varchar(255) NULL UNIQUE,
    checkout_session_id varchar(255) NULL,
    status              varchar(20)  NOT NULL,
    decline_code        varchar(60)  NULL,
    error_message       text         NULL,
    actor_user_id       varchar(64)  NULL,
    actor_source        varchar(20)  NOT NULL,
    fee_order_id        integer      NULL,
    created_at          timestamptz  NOT NULL DEFAULT now(),
    updated_at          timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT uq_bga_attempt UNIQUE (guarantee_id, attempt_no),
    CONSTRAINT chk_bga_kind   CHECK (kind IN ('off_session', 'payment_link')),
    CONSTRAINT chk_bga_status CHECK (status IN ('pending', 'succeeded', 'failed', 'requires_action', 'canceled')),
    CONSTRAINT chk_bga_source CHECK (actor_source IN ('pos', 'backoffice', 'system')),
    CONSTRAINT chk_bga_amount CHECK (amount_cents >= 50)
);
-- Jamais deux tentatives en cours pour la même empreinte.
CREATE UNIQUE INDEX IF NOT EXISTS uq_bga_one_pending ON booking_guarantee_attempts (guarantee_id) WHERE status = 'pending';

ALTER TABLE orders DROP CONSTRAINT IF EXISTS chk_orders_order_source;
ALTER TABLE orders ADD CONSTRAINT chk_orders_order_source
    CHECK (order_source IS NULL OR order_source IN ('WELLO_RESTO_POS', 'KIOSK', 'SCANNORDER', 'UBER_EATS', 'DELIVEROO', 'RESERVATION'));

-- Catégorie de TVA des frais de non-présentation : identifiant fixe -2 (comme
-- -1 pour la livraison), d'où OVERRIDING SYSTEM VALUE. Type NO_SHOW : aucun
-- libellé de type de commande, donc jamais proposée pour un produit. Le taux
-- se change en modifiant la ligne ; les commandes créées gardent leur taux.
-- Arrêt si -2 existe déjà pour autre chose : ne rien écraser.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM tva_categories WHERE tva_id = -2 AND delivery_type <> 'NO_SHOW') THEN
        RAISE EXCEPTION 'tva_categories : tva_id -2 déjà pris par une autre catégorie, migration arrêtée';
    END IF;
END $$;
INSERT INTO tva_categories (tva_id, delivery_type, tva_title, tva_desc, tva_rate, show_in_report, enabled)
OVERRIDING SYSTEM VALUE
VALUES (-2, 'NO_SHOW', 'TVA Non-présentation 10%',
        'Frais de non-présentation et d''annulation tardive des réservations', 10, false, true)
ON CONFLICT (tva_id) DO NOTHING;

COMMENT ON COLUMN bookings_settings.guarantee_enabled IS 'Empreinte bancaire demandée à la réservation en ligne (activable seulement avec un compte Stripe actif)';
COMMENT ON COLUMN bookings_settings.guarantee_amount_per_person_cents IS 'Frais maximum par personne, en centimes (100 à 50 000)';
COMMENT ON COLUMN bookings_settings.guarantee_min_party_size IS 'Empreinte demandée à partir de ce nombre de couverts';
COMMENT ON COLUMN bookings_settings.guarantee_free_cancellation_hours IS 'Annulation gratuite jusqu''à ce nombre d''heures avant la réservation (0 à 168)';
COMMENT ON COLUMN bookings.late_cancellation IS 'Annulée après le délai gratuit : frais prélevables comme une absence';
COMMENT ON TABLE booking_guarantees IS 'Empreinte bancaire d''une réservation : carte enregistrée chez Stripe sur le compte de l''établissement. Voir docs/reservation-empreinte.md.';
COMMENT ON COLUMN booking_guarantees.status IS 'awaiting, active, unavailable, charge_pending, charged, charge_failed, requires_action, released, expired, refunded, disputed (docs/reservation-empreinte.md §3.3)';
COMMENT ON COLUMN booking_guarantees.policy_text IS 'Texte de la politique affiché au client et accepté par lui (figé)';
COMMENT ON COLUMN booking_guarantees.charge_deadline IS 'Prélèvement possible jusqu''à cette heure (début de la réservation + 7 jours), carte libérée ensuite';
COMMENT ON COLUMN booking_guarantees.fee_order_id IS 'Commande de frais créée par le prélèvement (orders.order_id)';
COMMENT ON TABLE booking_guarantee_attempts IS 'Tentatives de prélèvement d''une empreinte (hors session ou lien de paiement)';
COMMENT ON COLUMN booking_guarantee_attempts.fee_label IS 'Libellé du frais figé à la tentative (non-présentation ou annulation tardive)';
COMMENT ON COLUMN booking_guarantee_attempts.actor_source IS 'pos, backoffice ou system';

-- Libellé du moyen de paiement BOOKING (models.BookingFeeMOP) : les frais
-- prélevés ont leur propre ligne au Z et dans les rapports, comme KIOSK
-- (153_labels_kiosk_mop). labels n'a pas de contrainte d'unicité.
INSERT INTO labels (label_value, label_type, lang, label)
SELECT 'BOOKING', 'mop', 'FR', 'Frais de réservation'
WHERE NOT EXISTS (
    SELECT 1 FROM labels WHERE label_value = 'BOOKING' AND label_type = 'mop' AND lang = 'FR'
);
