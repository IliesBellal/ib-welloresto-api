-- Empreinte bancaire (lot D, suite du 2026-12-13, docs/reservation-empreinte.md §19) :
-- prélèvement automatique des frais et nouveau libellé du moyen BOOKING.
--
--   bookings_settings.guarantee_auto_charge  réglage de l'établissement,
--                                            désactivé par défaut
--   booking_guarantees.auto_charge           figé à la réservation : le texte
--                                            accepté par le client l'annonce
--   booking_guarantees.auto_charge_at        prélèvement automatique prévu
--                                            (absence notée par le personnel,
--                                            annulation tardive par le client) ;
--                                            NULL sinon
--
-- À appliquer après 239. Sans elle, l'API lit le réglage et les colonnes
-- comme « désactivé » (aucune erreur) et refuse seulement l'activation.
-- Rejouable.
ALTER TABLE bookings_settings
    ADD COLUMN IF NOT EXISTS guarantee_auto_charge boolean NOT NULL DEFAULT false;

ALTER TABLE booking_guarantees
    ADD COLUMN IF NOT EXISTS auto_charge boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS auto_charge_at timestamptz;

CREATE INDEX IF NOT EXISTS idx_booking_guarantees_auto_charge_at
    ON booking_guarantees (auto_charge_at)
    WHERE auto_charge_at IS NOT NULL AND status = 'active';

COMMENT ON COLUMN bookings_settings.guarantee_auto_charge IS 'Frais d''absence et d''annulation tardive (par le client) prélevés automatiquement 5 jours après la réservation';
COMMENT ON COLUMN booking_guarantees.auto_charge IS 'Prélèvement automatique annoncé au client à la réservation (réglage de l''établissement à ce moment-là)';
COMMENT ON COLUMN booking_guarantees.auto_charge_at IS 'Prélèvement automatique prévu à cette heure (NULL : aucun) ; annulé en libérant la carte';

-- Le moyen BOOKING couvre les frais d'absence et d'annulation tardive
-- (décision d'Ilies du 2026-12-13) ; le code ne change pas (données fiscales).
UPDATE labels SET label = 'Frais d''absence et d''annulation'
WHERE label_value = 'BOOKING' AND label_type = 'mop';
