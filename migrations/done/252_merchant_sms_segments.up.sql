-- Comptage des SMS des établissements au segment (docs/sms-comptage-segments.md).
--
--   merchant_sms_monthly.segment_count   nombre de SMS facturés par Brevo
--                                        (smsCount : un message long compte
--                                        pour plusieurs segments).
--   merchant_sms_monthly.sms_count       reste le nombre de messages.
--   merchant_sms_monthly.total_cost      devient segments × prix unitaire.
--
-- Mois passés : comptés au message, un message = un segment (seule valeur
-- connue), ce qui garde total_cost cohérent avec segment_count.
--
-- À appliquer AVANT l'API de préférence ; sans la colonne, l'API compte
-- quand même (messages + coût au segment, sans segment_count).
-- Rejouable.

ALTER TABLE merchant_sms_monthly ADD COLUMN IF NOT EXISTS segment_count int4 NOT NULL DEFAULT 0;

UPDATE merchant_sms_monthly SET segment_count = sms_count WHERE segment_count = 0 AND sms_count > 0;
