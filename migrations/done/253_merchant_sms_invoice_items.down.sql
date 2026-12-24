-- Les lignes déjà créées chez Stripe restent : les supprimer à la main
-- (Dashboard › Facturation › Éléments de facture) si elles sont encore en attente.
DROP TABLE IF EXISTS merchant_sms_invoice_items;
