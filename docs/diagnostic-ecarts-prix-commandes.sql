-- =====================================================================
-- DIAGNOSTIC — écarts orders.price ≠ lignes (order_price_mismatch)
-- Événements de diagnostic_events du 17/10 au 10/12/2026 (logs_test_order_0_ttc.txt).
-- LECTURE SEULE : aucune requête n'écrit. À lancer sur la PRODUCTION.
--
-- Hypothèses à confirmer (détail dans docs/DIAGNOSTIC_EVENTS.md, § Analyse
-- du 2026-12-15) :
--   H1 total à 0 : réponse de /orders/pricing avec produit indisponible
--      (TTC remis à 0), envoyée par une caisse antérieure au garde-fou.
--   H2 ligne dédoublée : deux lignes du même order_item_id dans un update,
--      la seconde écrase la première (écart positif).
--   H3 option payante prise plusieurs fois (quantité > 1) : comptée une fois
--      par le tarif, N fois par les lignes, le ticket et la TVA (écart négatif).
--   H4 option envoyée à 0 € (offerte par une promotion) : figée au prix du
--      catalogue par freezeOptionPrice (écart négatif).
--
-- Rétention de api_request_logs : 30 jours, purge chaque jour à 5 h (UTC).
-- Requêtes 3 et 4 : la commande 43963 (17/11) disparaît à la purge du 18/12.
-- =====================================================================

-- ---------------------------------------------------------------------
-- 1. Lignes enregistrées des 9 commandes (H3, H4 ; H1 via statut produit)
--    options : titre ×quantité à prix figé (prix catalogue actuel)
-- ---------------------------------------------------------------------
SELECT oi.order_id, oi.order_item_id, oi.product_id, p.name,
       p.status AS statut_produit_actuel,
       oi.quantity, oi.base_price, oi.price, oi.discount_id, oi.reward_id,
       COALESCE(ex.extras, 0) AS supplements,
       opt.options
FROM orderitems oi
LEFT JOIN products p ON p.product_id = oi.product_id
LEFT JOIN (SELECT order_item_id, SUM(price) AS extras FROM extra GROUP BY order_item_id) ex
       ON ex.order_item_id = oi.order_item_id
LEFT JOIN LATERAL (
    SELECT string_agg(COALESCE(cao.title, oic.configuration_attribute_option_id::text)
                      || ' ×' || oic.quantity
                      || ' à ' || COALESCE(oic.extra_price::text, 'NULL')
                      || ' (catalogue ' || COALESCE(cao.extra_price::text, '?') || ')', ' ; ') AS options
    FROM order_item_configuration oic
    LEFT JOIN configurable_attribute_options cao ON cao.id = oic.configuration_attribute_option_id
    WHERE oic.order_item_id = oi.order_item_id
) opt ON TRUE
WHERE oi.order_id IN (40141, 40771, 41140, 41948, 42912, 43094, 43963, 45696, 46849)
ORDER BY oi.order_id, oi.order_item_id;

-- ---------------------------------------------------------------------
-- 2. Historique audité des 9 commandes : total et lignes avant / après
--    (ORDER_UPDATE pour H1/H2, PAYMENT_ADDED pour l'état au paiement).
--    Ligne = order_item_id:product_id ×quantité @prix
-- ---------------------------------------------------------------------
SELECT a.resource_id AS commande, a.created_at, a.action, a.user_id,
       (a.old_values->>'TTC')::int AS ttc_avant,
       (a.new_values->>'TTC')::int AS ttc_apres,
       (SELECT string_agg(COALESCE(pr->>'order_item_id', '?') || ':' || (pr->>'product_id')
                          || ' ×' || COALESCE(pr->>'quantity', '?') || ' @' || COALESCE(pr->>'price', '?'), ' ; ')
          FROM jsonb_array_elements(CASE WHEN jsonb_typeof(a.old_values->'products') = 'array'
                                         THEN a.old_values->'products' ELSE '[]'::jsonb END) pr) AS lignes_avant,
       (SELECT string_agg(COALESCE(pr->>'order_item_id', '?') || ':' || (pr->>'product_id')
                          || ' ×' || COALESCE(pr->>'quantity', '?') || ' @' || COALESCE(pr->>'price', '?'), ' ; ')
          FROM jsonb_array_elements(CASE WHEN jsonb_typeof(a.new_values->'products') = 'array'
                                         THEN a.new_values->'products' ELSE '[]'::jsonb END) pr) AS lignes_apres
FROM audit_logs a
WHERE a.resource_type IN ('orders', 'payments')
  AND a.resource_id IN ('40141', '40771', '41140', '41948', '42912', '43094', '43963', '45696', '46849')
ORDER BY a.resource_id, a.created_at;

-- ---------------------------------------------------------------------
-- 3. Requêtes caisse encore conservées autour de 43963, 45696 et 46849 :
--    total envoyé et lignes envoyées (order_item_id:produit ×qté @prix,
--    options id×qté@prix). Les réponses de /orders/create donnent l'order_id.
-- ---------------------------------------------------------------------
SELECT l.created_at, l.merchant_id, l.user_id, l.method, l.url, l.status_code,
       l.payload->'order'->>'TTC' AS ttc_envoye,
       (SELECT string_agg(
                   COALESCE(NULLIF(pr->>'order_item_id', ''), 'new') || ':' || (pr->>'product_id')
                   || ' ×' || (pr->>'quantity') || ' @' || (pr->>'price')
                   || COALESCE(' remisé ' || (pr->>'discounted_price'), '')
                   || COALESCE(' opts[' || (
                        SELECT string_agg((o->>'id') || '×' || COALESCE(o->>'quantity', '0')
                                          || '@' || COALESCE(o->>'extra_price', '0'), ',')
                        FROM jsonb_array_elements(CASE WHEN jsonb_typeof(pr->'configuration'->'attributes') = 'array'
                                                       THEN pr->'configuration'->'attributes' ELSE '[]'::jsonb END) att,
                             jsonb_array_elements(CASE WHEN jsonb_typeof(att->'options') = 'array'
                                                       THEN att->'options' ELSE '[]'::jsonb END) o
                      ) || ']', ''), ' ; ')
          FROM jsonb_array_elements(CASE WHEN jsonb_typeof(l.payload->'order'->'products') = 'array'
                                         THEN l.payload->'order'->'products' ELSE '[]'::jsonb END) pr) AS lignes_envoyees,
       left(l.response_payload::text, 300) AS reponse
FROM api_request_logs l
WHERE l.url ~ '/orders/(create|[0-9]+/update|[0-9]+/payments)'
  AND (   (l.merchant_id = '231' AND l.created_at BETWEEN '2026-11-17 15:30+00' AND '2026-11-17 17:45+00')
       OR (l.merchant_id = '244' AND l.created_at BETWEEN '2026-12-02 09:30+00' AND '2026-12-02 11:50+00')
       OR (l.merchant_id = '2'   AND l.created_at BETWEEN '2026-12-10 12:00+00' AND '2026-12-10 14:55+00'))
ORDER BY l.created_at;

-- ---------------------------------------------------------------------
-- 4. H2 sur les 30 derniers jours, tous établissements : updates dont deux
--    lignes portent le même order_item_id (aucune ne devrait).
-- ---------------------------------------------------------------------
SELECT l.created_at, l.merchant_id, l.user_id, l.url, d.order_item_id, d.nb_lignes,
       l.payload->'order'->>'TTC' AS ttc_envoye
FROM api_request_logs l
CROSS JOIN LATERAL (
    SELECT pr->>'order_item_id' AS order_item_id, count(*) AS nb_lignes
    FROM jsonb_array_elements(CASE WHEN jsonb_typeof(l.payload->'order'->'products') = 'array'
                                   THEN l.payload->'order'->'products' ELSE '[]'::jsonb END) pr
    WHERE COALESCE(pr->>'order_item_id', '') <> ''
    GROUP BY 1
    HAVING count(*) > 1
) d
WHERE l.url ~ '/orders/[0-9]+/update'
ORDER BY l.created_at DESC;

-- ---------------------------------------------------------------------
-- 5. H1 sur les 30 derniers jours : réponses de /orders/pricing avec des
--    produits indisponibles (le TTC de ces réponses vaut 0).
-- ---------------------------------------------------------------------
SELECT l.merchant_id, date_trunc('day', l.created_at) AS jour, count(*) AS reponses_ttc_0
FROM api_request_logs l
WHERE l.url LIKE '%/orders/pricing%'
  AND l.response_payload::text LIKE '%"unavailable_products": [{%'
GROUP BY 1, 2
ORDER BY 2 DESC, 1;

-- ---------------------------------------------------------------------
-- 6. H3 sur toutes les commandes depuis le 01/09 (pas seulement celles du
--    journal) : options payantes enregistrées avec une quantité > 1.
--    ecart_estime = part que le tarif n'a pas facturée (centimes).
-- ---------------------------------------------------------------------
SELECT o.merchant_id,
       count(DISTINCT o.order_id) AS commandes,
       SUM((oic.quantity - 1) * COALESCE(oic.extra_price, cao.extra_price, 0) * oi.quantity) AS ecart_estime
FROM order_item_configuration oic
JOIN orderitems oi ON oi.order_item_id = oic.order_item_id
JOIN orders o ON o.order_id = oi.order_id
LEFT JOIN configurable_attribute_options cao ON cao.id = oic.configuration_attribute_option_id
WHERE oic.quantity > 1
  AND COALESCE(oic.extra_price, cao.extra_price, 0) <> 0
  AND COALESCE(o.brand, '') NOT IN ('UBER_EATS', 'DELIVEROO')
  AND o.creation_date >= '2026-09-01'
GROUP BY o.merchant_id
ORDER BY ecart_estime DESC;

-- ---------------------------------------------------------------------
-- 7. (ajoutée le 2026-12-15, après les résultats) Création de 43963 :
--    absente de la fenêtre de la requête 3. Toute la journée du 17/11
--    (heure de Paris), toutes routes (borne : /kiosk/orders, ScanNOrder :
--    /sno/...), sans filtre d'établissement (une borne peut laisser
--    merchant_id vide). À lancer AVANT la purge du 2026-12-18 à 5 h UTC.
-- ---------------------------------------------------------------------
SELECT l.created_at, l.merchant_id, l.user_id, l.method, l.url, l.status_code,
       l.payload->'order'->>'TTC' AS ttc_envoye,
       left(l.payload::text, 2000) AS corps,
       left(l.response_payload::text, 300) AS reponse
FROM api_request_logs l
WHERE l.created_at >= '2026-11-16 23:00+00' AND l.created_at < '2026-11-17 23:00+00'
  AND l.method IN ('POST', 'PUT', 'PATCH')
  AND (l.url LIKE '%43963%' OR l.response_payload::text LIKE '%"43963"%')
ORDER BY l.created_at;

-- ---------------------------------------------------------------------
-- 8. (ajoutée le 2026-12-15) Exposition à H4 : promotions actives qui
--    offrent (0 €) une option payante au catalogue. Sans résultat, H4 ne
--    peut pas se produire aujourd'hui.
-- ---------------------------------------------------------------------
SELECT d.merchant_id, d.discount_id_new, d.discount_name, dpo.product_id, p.name AS produit,
       cao.title AS option, cao.extra_price AS prix_catalogue, dpo.new_price AS prix_promotion
FROM discounts_products_options dpo
JOIN discounts d ON d.discount_id_new = dpo.discount_id_new
LEFT JOIN configurable_attribute_options cao ON cao.id::text = dpo.option_id
LEFT JOIN products p ON p.product_id::text = dpo.product_id
WHERE d.available = TRUE AND d.enabled = TRUE
  AND dpo.new_price = 0
  AND COALESCE(cao.extra_price, 0) > 0
ORDER BY d.merchant_id, d.discount_id_new
;
