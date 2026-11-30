-- Fidélité, lot 4 (docs/fidelite-parcours-et-cadeaux.md §11) : messages aux
-- clients et réglages par établissement.
--
-- merchant_loyalty_settings : une ligne par établissement, absente = tout
-- coupé.
--   announcement_enabled   message « une récompense vous attend » quand une
--                          récompense est émise (programme, parcours ou
--                          cadeau de l'équipe).
--   reminder_enabled       rappel avant la date de fin d'une récompense.
--   reminder_days_before   nombre de jours avant la fin (1 à 30).
--   sms_enabled            envoyer ces messages par SMS (coût à la charge de
--                          l'établissement), sinon par e-mail. Faux par défaut.
--
-- loyalty_messages : une ligne par message considéré, envoyé ou non (statut,
-- canal, plafond de fréquence, jeton du lien « ne plus recevoir »).
--   kind    announcement ou reminder.
--   status  pending (envoi en cours, jamais renvoyé), sent, failed,
--           skipped_no_consent (client non consentant, D10),
--           skipped_no_contact (ni mobile ni e-mail utilisable).
--
-- customer_rewards.announced_at / reminded_at : la récompense a été traitée
-- (message envoyé ou écarté) ; jamais deux fois le même message.
--
-- ORDRE DE DÉPLOIEMENT : migration AVANT le code. Rejouable.

CREATE TABLE IF NOT EXISTS merchant_loyalty_settings (
    merchant_id varchar(64) PRIMARY KEY,
    announcement_enabled boolean NOT NULL DEFAULT false,
    reminder_enabled boolean NOT NULL DEFAULT false,
    reminder_days_before integer NOT NULL DEFAULT 7,
    sms_enabled boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chk_loyalty_reminder_days CHECK (reminder_days_before BETWEEN 1 AND 30)
);

COMMENT ON TABLE merchant_loyalty_settings IS 'Messages de fidélité d''un établissement (docs/fidelite-parcours-et-cadeaux.md §11). Absente = coupé.';

CREATE TABLE IF NOT EXISTS loyalty_messages (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    merchant_id varchar(64) NOT NULL,
    customer_id varchar(30) NOT NULL,
    kind varchar(20) NOT NULL,
    channel varchar(10),
    status varchar(30) NOT NULL,
    reward_ids text NOT NULL DEFAULT '',
    token varchar(64) NOT NULL,
    provider_message_id varchar(255),
    created_at timestamptz NOT NULL DEFAULT now(),
    sent_at timestamptz,
    CONSTRAINT uq_loyalty_messages_token UNIQUE (token),
    CONSTRAINT chk_loyalty_messages_kind CHECK (kind IN ('announcement', 'reminder')),
    CONSTRAINT chk_loyalty_messages_channel CHECK (channel IS NULL OR channel IN ('sms', 'email')),
    CONSTRAINT chk_loyalty_messages_status CHECK (status IN ('pending', 'sent', 'failed', 'skipped_no_consent', 'skipped_no_contact'))
);
CREATE INDEX IF NOT EXISTS idx_loyalty_messages_customer ON loyalty_messages (merchant_id, customer_id, created_at);

COMMENT ON TABLE loyalty_messages IS 'Messages de fidélité (annonce, rappel), une ligne par message considéré.';

ALTER TABLE customer_rewards ADD COLUMN IF NOT EXISTS announced_at timestamptz;
ALTER TABLE customer_rewards ADD COLUMN IF NOT EXISTS reminded_at timestamptz;
CREATE INDEX IF NOT EXISTS idx_customer_rewards_expires_at ON customer_rewards (expires_at) WHERE is_used = FALSE AND revoked_at IS NULL;
