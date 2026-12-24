-- Anciennement 235 (numéro en double) : déjà appliquée sous ce numéro.
-- Consentement marketing (customer.advertising_consent) : une fiche n'est
-- jamais contactable par défaut (docs/campagnes-marketing.md § 2).
--
--   1. DEFAULT false : une fiche insérée sans valeur (hors
--      UpdateOrCreateCustomer, qui écrit déjà false) ne devient plus
--      contactable sans consentement réel.
--   2. Clients Uber Eats / Deliveroo : jamais contactables (coordonnées
--      relais, démarchage interdit par les plateformes).
--
-- Les consentements effacés par l'ancien code (toute commande en caisse ou
-- borne, toute réservation, remettait la fiche à false) ne sont pas
-- récupérables : aucun historique n'existait. Ils reviendront au prochain
-- opt-in explicite du client.
--
-- ORDRE DE DÉPLOIEMENT : indifférent (le code ne dépend pas du DEFAULT).
-- Rejouable.
ALTER TABLE customer ALTER COLUMN advertising_consent SET DEFAULT false;

UPDATE customer
SET advertising_consent = false
WHERE advertising_consent = true
  AND upper(customer_brand) IN ('UBER_EATS', 'DELIVEROO');
