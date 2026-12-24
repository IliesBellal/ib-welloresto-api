-- Lignes de frais d'une commande (docs/lignes-de-frais.md, lot C1).
--
-- Une ligne par frais, avec son libellé, son montant TTC et son taux de TVA
-- figé. Types : delivery (frais de livraison, remplis par le lot C2) et
-- no_show (frais de non-présentation, créés par le serveur au lot D).
-- Aucune ligne n'est créée par cette migration : tant que le lot C2 n'est
-- pas en place, la livraison reste dans orders.delivery_fees et les lecteurs
-- n'ajoutent que les lignes d'un autre type.
--
-- ORDRE DE DÉPLOIEMENT : avant le code C1. Sans elle, l'API fonctionne comme
-- avant (lignes de frais ignorées, une alerte order_fees_table_missing).
-- Rejouable.
CREATE TABLE IF NOT EXISTS order_fees (
    id           bigserial    PRIMARY KEY,
    order_id     integer      NOT NULL REFERENCES orders(order_id) ON DELETE CASCADE,
    merchant_id  varchar(64)  NOT NULL,
    fee_type     varchar(30)  NOT NULL,
    label        varchar(120) NOT NULL,
    amount       bigint       NOT NULL,
    tva_id       integer      NULL,
    tva_rate     real         NULL,
    source       varchar(20)  NOT NULL DEFAULT 'app',
    created_at   timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT chk_order_fees_type   CHECK (fee_type IN ('delivery', 'no_show')),
    CONSTRAINT chk_order_fees_amount CHECK (amount > 0),
    CONSTRAINT chk_order_fees_source CHECK (source IN ('app', 'backfill'))
);
CREATE INDEX IF NOT EXISTS idx_order_fees_order ON order_fees (order_id);
CREATE INDEX IF NOT EXISTS idx_order_fees_merchant_type ON order_fees (merchant_id, fee_type);

COMMENT ON TABLE order_fees IS 'Lignes de frais d''une commande (livraison, non-présentation). Voir docs/lignes-de-frais.md.';
COMMENT ON COLUMN order_fees.amount IS 'Montant TTC en centimes, strictement positif.';
COMMENT ON COLUMN order_fees.tva_id IS 'Catégorie de TVA (tva_categories.tva_id) : -1 livraison, -2 non-présentation.';
COMMENT ON COLUMN order_fees.tva_rate IS 'Taux de TVA (%) figé : à la clôture pour delivery (comme orders.delivery_fees_tva_rate), à la création pour no_show. NULL = lire la catégorie tva_id.';
COMMENT ON COLUMN order_fees.source IS 'app = écrite par le code ; backfill = rétro-remplie depuis orders.delivery_fees (lot C2).';
