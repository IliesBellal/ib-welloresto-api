-- Commande à table (docs/commande-a-table.md).
--
--   qrcodes.printed       QR de table imprimé : permanent, jamais supprimé à la
--                         clôture d'une note (révoqué par deleted = true).
--                         Faux pour tous les QR existants : les QR de table de
--                         l'ancienne caisse gardent leur comportement (2 h,
--                         supprimés à la clôture), les autres QR ne sont pas
--                         concernés.
--   qrcodes.order_id      note à laquelle est lié un QR affiché par la caisse ;
--                         il la suit (changement de table) et disparaît avec
--                         elle.
--   merchant_parameters.auto_accept_sno_table_printed_orders
--                         faux : la création d'une note par un QR imprimé
--                         arrive « à accepter » sur la caisse (réglage
--                         scan_order.auto_accept_table_printed).
--   merchant_parameters.sno_table_waiter_call_enabled / sno_table_bill_request_enabled
--                         boutons « Appeler un serveur » / « Demander l'addition »
--                         affichés sur le téléphone de la table (vrai par défaut ;
--                         réglages scan_order.waiter_call_enabled / bill_request_enabled).
--   table_calls           appels en cours (serveur, addition), une ligne par
--                         table et par type ; éteints par la caisse ou au bout
--                         de 30 min (filtre à la lecture).
--   table_payment_sessions
--                         parts de l'addition en cours de paiement (une ligne par
--                         session Stripe Checkout) : elles réservent leur montant,
--                         pour qu'on ne puisse jamais payer plus que le reste dû.
--                         Une part est « en cours » tant que sa session n'a pas
--                         expiré et n'a pas donné de paiement (stripe_payments).
--
-- À appliquer AVANT l'API. Rejouable.
ALTER TABLE qrcodes ADD COLUMN IF NOT EXISTS printed boolean NOT NULL DEFAULT false;
ALTER TABLE qrcodes ADD COLUMN IF NOT EXISTS order_id integer NULL;

CREATE INDEX IF NOT EXISTS idx_qrcodes_printed_location
    ON qrcodes (merchant_id, location_id) WHERE printed AND NOT deleted;
CREATE INDEX IF NOT EXISTS idx_qrcodes_order_id
    ON qrcodes (order_id) WHERE order_id IS NOT NULL;

ALTER TABLE merchant_parameters
    ADD COLUMN IF NOT EXISTS auto_accept_sno_table_printed_orders boolean NOT NULL DEFAULT true;

ALTER TABLE merchant_parameters
    ADD COLUMN IF NOT EXISTS sno_table_waiter_call_enabled boolean NOT NULL DEFAULT true;
ALTER TABLE merchant_parameters
    ADD COLUMN IF NOT EXISTS sno_table_bill_request_enabled boolean NOT NULL DEFAULT true;

CREATE TABLE IF NOT EXISTS table_calls (
    merchant_id  varchar(64) NOT NULL,
    location_id  integer     NOT NULL,
    call_type    varchar(10) NOT NULL,
    called_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_table_calls PRIMARY KEY (merchant_id, location_id, call_type),
    CONSTRAINT chk_table_calls_type CHECK (call_type IN ('waiter', 'bill'))
);

CREATE TABLE IF NOT EXISTS table_payment_sessions (
    token        varchar(32)  PRIMARY KEY,
    merchant_id  varchar(64)  NOT NULL,
    order_id     integer      NOT NULL,
    session_id   varchar(255) NULL,
    amount       integer      NOT NULL,
    expires_at   timestamptz  NOT NULL,
    created_at   timestamptz  NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_table_payment_sessions_order
    ON table_payment_sessions (order_id);
