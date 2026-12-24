-- Facturation des SMS des établissements sur leur facture d'abonnement Stripe
-- (docs/sms-facturation.md).
--
-- Une ligne par établissement et par mois facturé : la ligne Stripe créée
-- (ii_…, en attente jusqu'à la prochaine facture de l'abonnement), le montant
-- et les segments facturés, figés au moment de la facturation. La clé
-- primaire interdit de facturer deux fois le même mois.
--
-- Dépend de 252 (merchant_sms_monthly.segment_count). Sans cette table, la
-- tâche RunSMSBilling ne facture rien et le signale. À appliquer avant l'API.
-- Rejouable.

CREATE TABLE IF NOT EXISTS merchant_sms_invoice_items (
    merchant_id            varchar(64)  NOT NULL,
    month                  date         NOT NULL,
    amount_cents           int4         NOT NULL,
    segment_count          int4         NOT NULL,
    stripe_customer_id     varchar(255) NOT NULL,
    stripe_subscription_id varchar(150) NOT NULL,
    stripe_invoice_item_id varchar(255) NOT NULL,
    created_at             timestamptz  NOT NULL DEFAULT now(),
    PRIMARY KEY (merchant_id, month)
);
