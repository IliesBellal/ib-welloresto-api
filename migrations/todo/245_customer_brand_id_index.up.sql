-- Retrouver le client d'une plateforme (Uber Eats) qui recommande
-- (docs/ubereats-clients.md).
--
-- customer.customer_brand_id existait mais n'était jamais écrit : chaque commande
-- Uber Eats créait une nouvelle fiche client. Désormais l'identifiant du convive
-- (eater.id) y est écrit, et CustomersRepository.FindCustomerIDByBrandID retrouve
-- la fiche à chaque commande — cet index sert cette recherche.
--
-- Index partiel : seules les fiches de plateforme portent un customer_brand_id, il
-- reste donc minuscule. Volontairement NON unique : la fusion des fiches déjà en
-- double (cmd/merge_duplicate_customers --by=brand-id) doit pouvoir se faire après,
-- et une commande payée ne doit jamais échouer sur un doublon.
--
-- Sans cette migration, tout fonctionne (la recherche lit simplement la table) ;
-- elle n'est qu'un gain de vitesse. Rejouable.
CREATE INDEX IF NOT EXISTS idx_customer_brand_lookup
    ON customer (merchant_id, customer_brand, customer_brand_id)
    WHERE customer_brand_id IS NOT NULL;
