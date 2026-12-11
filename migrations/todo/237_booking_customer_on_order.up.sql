-- Client de la réservation sur la commande et demande d'avis Google
-- (docs/reservation-client-commande.md, lot B).
--
--   booking_waitlist.location_id  table où le client de la liste d'attente a
--                 été installé (facultatif, choisi par la caisse).
--   booking_waitlist.seated_at    heure d'installation.
--   booking_waitlist.order_id     commande à laquelle son client a été donné
--                 (une seule fois).
--   review_requests.booking_id    demande d'avis envoyée pour une réservation
--                 servie sans commande liée ; order_id devient facultatif, l'un
--                 des deux est toujours renseigné.
--
-- ORDRE DE DÉPLOIEMENT : avant ou avec le code. Sans elle, l'API fonctionne :
-- la liste d'attente ignore la table choisie, les réservations sans commande
-- ne reçoivent pas de demande d'avis (avertissement dans les logs). Rejouable.
ALTER TABLE booking_waitlist
    ADD COLUMN IF NOT EXISTS location_id integer     NULL,
    ADD COLUMN IF NOT EXISTS seated_at   timestamptz NULL,
    ADD COLUMN IF NOT EXISTS order_id    integer     NULL;

CREATE INDEX IF NOT EXISTS idx_booking_waitlist_seated_location
    ON booking_waitlist (merchant_id, location_id, seated_at)
    WHERE status = 'seated' AND order_id IS NULL;

ALTER TABLE review_requests ALTER COLUMN order_id DROP NOT NULL;
ALTER TABLE review_requests ADD COLUMN IF NOT EXISTS booking_id integer NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_review_requests_booking
    ON review_requests (booking_id) WHERE booking_id IS NOT NULL;
ALTER TABLE review_requests DROP CONSTRAINT IF EXISTS chk_review_requests_subject;
ALTER TABLE review_requests ADD CONSTRAINT chk_review_requests_subject
    CHECK (order_id IS NOT NULL OR booking_id IS NOT NULL);

COMMENT ON COLUMN booking_waitlist.location_id IS 'Table où le client a été installé (facultatif)';
COMMENT ON COLUMN booking_waitlist.seated_at IS 'Heure d''installation';
COMMENT ON COLUMN booking_waitlist.order_id IS 'Commande à laquelle le client a été donné (une seule fois)';
COMMENT ON COLUMN review_requests.booking_id IS 'Réservation servie sans commande liée (order_id vide)';
