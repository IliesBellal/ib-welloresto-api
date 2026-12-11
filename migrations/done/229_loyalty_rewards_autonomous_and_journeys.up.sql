-- Fidélité, lots 2 et 3 (docs/fidelite-parcours-et-cadeaux.md §10).
--
-- 1. Récompense autonome de son programme (C4) : elle porte sa propre
--    configuration, figée à sa création ; une récompense créée à la main
--    depuis la fiche client n'a pas de programme.
--      merchant_id         établissement (repris du programme pour l'existant).
--                          Le code lit COALESCE(cr.merchant_id, programme) :
--                          une récompense émise par l'ancien code pendant le
--                          déploiement reste trouvée.
--      source              program (programme ou parcours) ou manual.
--      created_by_user_id  auteur d'une récompense manuelle.
--      note                motif facultatif.
--      revoked_at/by       suppression (logique) d'une récompense non utilisée.
--      min_order_value     minimum de commande de la récompense (centimes) ;
--                          NULL = celui du programme.
--      max_discount_value  plafond de réduction ; NULL = celui du programme.
--      journey_step        étape du parcours qui l'a émise (1 = première).
--    customer_reward_products : produits offerts par la récompense ; sans
--    ligne, ceux du programme (récompenses existantes).
--
-- 2. Parcours (programme de type 'journey') : étapes ordonnées, chacune avec
--    sa récompense, son nombre de commandes, sa validité et son minimum.
--      customer_loyalty_programs.journey_end  loop (on recommence) ou stop.
--
-- ORDRE DE DÉPLOIEMENT : migration AVANT le code. Rejouable.

ALTER TABLE customer_rewards ADD COLUMN IF NOT EXISTS merchant_id varchar(64);
ALTER TABLE customer_rewards ADD COLUMN IF NOT EXISTS source varchar(20) NOT NULL DEFAULT 'program';
ALTER TABLE customer_rewards ADD COLUMN IF NOT EXISTS created_by_user_id varchar(64);
ALTER TABLE customer_rewards ADD COLUMN IF NOT EXISTS note varchar(255);
ALTER TABLE customer_rewards ADD COLUMN IF NOT EXISTS revoked_at timestamptz;
ALTER TABLE customer_rewards ADD COLUMN IF NOT EXISTS revoked_by varchar(64);
ALTER TABLE customer_rewards ADD COLUMN IF NOT EXISTS min_order_value integer;
ALTER TABLE customer_rewards ADD COLUMN IF NOT EXISTS max_discount_value integer;
ALTER TABLE customer_rewards ADD COLUMN IF NOT EXISTS journey_step integer;
ALTER TABLE customer_rewards ALTER COLUMN loyalty_program_id DROP NOT NULL;

UPDATE customer_rewards cr
SET merchant_id = clp.merchant_id
FROM customer_loyalty_programs clp
WHERE clp.id = cr.loyalty_program_id
  AND cr.merchant_id IS NULL;

CREATE INDEX IF NOT EXISTS idx_customer_rewards_customer_merchant ON customer_rewards (customer_id, merchant_id);

CREATE TABLE IF NOT EXISTS customer_reward_products (
    reward_id integer NOT NULL,
    product_id varchar(50) NOT NULL,
    PRIMARY KEY (reward_id, product_id)
);

ALTER TABLE customer_loyalty_programs ADD COLUMN IF NOT EXISTS journey_end varchar(10) NOT NULL DEFAULT 'loop';

CREATE TABLE IF NOT EXISTS customer_loyalty_program_steps (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    loyalty_program_id varchar(64) NOT NULL,
    position integer NOT NULL,
    label varchar(80) NOT NULL DEFAULT '',
    orders_required integer NOT NULL DEFAULT 1,
    reward_type varchar(30) NOT NULL,
    reward_value integer NOT NULL DEFAULT 0,
    min_order_value integer NOT NULL DEFAULT 0,
    max_discount_value integer,
    validity_days integer NOT NULL DEFAULT 90,
    CONSTRAINT uq_loyalty_program_step_position UNIQUE (loyalty_program_id, position)
);

CREATE TABLE IF NOT EXISTS customer_loyalty_program_step_products (
    step_id bigint NOT NULL,
    product_id varchar(50) NOT NULL,
    PRIMARY KEY (step_id, product_id)
);
