-- =============================================================================
-- Baromètre WelloResto : contrôle du classement dessert / boisson
-- =============================================================================
--
-- À lancer AVANT de publier B3 : une ligne par catégorie et par résultat du
-- classement, avec la quantité vendue et quelques exemples de produits. Repérer
-- les erreurs (« Moules au vin blanc » comptée boisson, « Crêpes salées »
-- comptée dessert, catégorie « Menus » où rien n'est détecté…) puis ajuster les
-- expressions du bloc `params`, à reporter dans 01 et 02.
--
-- Même bloc `params` et mêmes règles que 02-export-articles.sql (ce fichier en
-- est la copie, seul le SELECT final change). Usage interne uniquement : les
-- noms de catégories et de produits sont ceux des établissements.
-- =============================================================================

WITH params AS (
  SELECT
    timestamp '2026-09-01 00:00'          AS debut_local,
    timestamp '2026-12-01 00:00'          AS fin_local,
    'REMPLACER-PAR-UNE-CHAINE-ALEATOIRE'::text AS sel,
    ARRAY['2']::text[]                    AS marchands_exclus,
    5                                     AS seuil_type,
    '\m(boissons?|drinks?|softs?|sodas?|vins?|bi[eè]res?|cocktails?|mocktails?|ap[eé]ritifs?|alcools?|spiritueux|digestifs?|caf[eé]s?|th[eé]s?|jus|smoothies?|milk ?shakes?|eaux?|canettes?|bubble ?teas?|champagnes?|cidres?|frapp[eé]s?|lattes?|bevande|bibite)\M' AS re_boisson_cat,
    '\m(desserts?|douceurs?|gourmandises?|p[aâ]tisseries?|g[aâ]teaux?|glaces?|sorbets?|cr[eê]pes?|gaufres?|cookies?|donuts?|churros|dolce|dolci|sweets?)\M' AS re_dessert_cat,
    '\m(boissons?|sodas?|coca|cola|pepsi|fanta|sprite|orangina|oasis|iced? ?teas?|fuze ?teas?|lipton|schweppes|7 ?up|tropico|capri ?sun|red ?bull|perrier|evian|vittel|badoit|cristaline|volvic|pellegrino|eaux?|jus|nectars?|smoothies?|milk ?shakes?|limonades?|citronnades?|diabolos?|sirops?|caf[eé]s?|expresso|espresso|ristretto|cappuccino|latte|macchiato|th[eé]s?|infusions?|chocolat chaud|bi[eè]res?|heineken|leffe|kronenbourg|desperados|corona|1664|grimbergen|verre de vin|pichet|champagnes?|cidres?|cocktails?|mojitos?|spritz|ap[eé]ritifs?|pastis|ricard|whisky|vodka|rhum|ayran|lassi|kombucha|bubble ?teas?|canettes?|[0-9]+ ?cl)\M' AS re_boisson_nom,
    '\m(desserts?|tiramis[uù]|fondants?|brownies?|cookies?|muffins?|donuts?|gaufres?|glaces?|sorbets?|cr[eè]me br[uû]l[eé]e|pann?a ?cotta|affogato|tartuf+o|babas?|mille[ -]?feuilles?|givr[eé]e?s?|banana split|chaussons?|riz au lait|flans?|cheese ?cakes?|macarons?|churros|baklavas?|tartes?|tartelettes?|mousse au chocolat|salade de fruits|fromage blanc|yaourts?|sundaes?|profiteroles?|[eé]clairs?|crumbles?|cannolis?|mochis?|dame blanche|li[eé]geois|pancakes?|p[aâ]tisseries?|g[aâ]teaux?|caf[eé] gourmand|[iî]le flottante|kinder|nutella|twix|oreo|bueno)\M' AS re_dessert_nom,
    '\m(boissons?|drinks?|sodas?|softs?|canettes?|bi[eè]res?|caf[eé]s?|th[eé]s?)\M' AS re_boisson_groupe,
    '\m(desserts?|douceurs?|gourmandises?)\M' AS re_dessert_groupe,
    '^\s*(sans|pas de|aucun|aucune|no|without)\M' AS re_negation,
    '(\msal[eé]e?s?\M|flamb|flamm|quiche)' AS re_dessert_exclu
),
commandes AS (
  SELECT
    o.order_id,
    COALESCE(o.order_source, CASE
      WHEN o.brand = 'UBER_EATS' THEN 'UBER_EATS'
      WHEN o.brand = 'DELIVEROO' THEN 'DELIVEROO'
      WHEN o.created_by = 'KIOSK' OR o.kiosk_id IS NOT NULL THEN 'KIOSK'
      WHEN o.created_by IN ('SCANNORDER', '-1') THEN 'SCANNORDER'
      WHEN o.created_by ~ '^([0-9]+|user-.+)$' AND o.created_by <> '0' THEN 'WELLO_RESTO_POS'
    END) AS source
  FROM orders o
  JOIN merchant m ON m.id::text = o.merchant_id
  CROSS JOIN params p
  WHERE o.creation_date >= (p.debut_local AT TIME ZONE 'Europe/Paris')
    AND o.creation_date <  (p.fin_local   AT TIME ZONE 'Europe/Paris')
    AND o.state IN ('CLOSED', 'DONE')
    AND upper(o.brand_status) NOT IN ('DELETED', 'CANCELED', 'DENIED', 'DELIVERY_CANCELED', 'DELIVERY_FAILED')
    AND o.merchant_id <> ALL (p.marchands_exclus)
),
lignes AS (
  SELECT
    c.order_id,
    c.source,
    oi.order_item_id,
    oi.quantity,
    oi.price,
    oi.is_upsell,
    p.name AS produit,
    CASE WHEN p.category IN ('UBER_EATS', 'DELIVEROO') THEN NULL ELSE pc.categ_name END AS categorie
  FROM commandes c
  JOIN orderitems oi ON oi.order_id = c.order_id
  LEFT JOIN products p ON p.product_id = oi.product_id
  LEFT JOIN productcateg pc ON pc.merchant_categ_id = p.category AND pc.merchant_id = p.merchant_id
  WHERE oi.quantity > 0
),
options AS (
  SELECT
    oic.order_item_id,
    string_agg(
      CASE WHEN oic.quantity > 1 THEN oic.quantity::text || ' x ' ELSE '' END || cao.title,
      ' + ' ORDER BY oic.id) AS options,
    bool_or(cao.title !~* pr.re_negation AND (
      (COALESCE(ca.title, '') || ' ' || COALESCE(ca.name, '')) ~* pr.re_boisson_groupe
      OR (cao.title ~* pr.re_boisson_nom AND cao.title !~* pr.re_dessert_nom))) AS option_boisson,
    bool_or(cao.title !~* pr.re_negation AND cao.title !~* pr.re_dessert_exclu AND (
      (COALESCE(ca.title, '') || ' ' || COALESCE(ca.name, '')) ~* pr.re_dessert_groupe
      OR cao.title ~* pr.re_dessert_nom)) AS option_dessert
  FROM lignes l
  JOIN order_item_configuration oic ON oic.order_item_id = l.order_item_id
  JOIN configurable_attribute_options cao ON cao.id = oic.configuration_attribute_option_id
  LEFT JOIN configurable_attributes ca ON ca.id = cao.configurable_attribute_id
  CROSS JOIN params pr
  GROUP BY oic.order_item_id
),
lignes_classees AS (
  SELECT
    l.*,
    op.options,
    COALESCE(l.categorie ~* pr.re_boisson_cat, false)                                                        AS boisson_cat,
    COALESCE(l.produit ~* pr.re_boisson_nom AND l.produit !~* pr.re_dessert_nom AND l.produit !~* pr.re_negation, false) AS boisson_nom,
    COALESCE(op.option_boisson, false)                                                                        AS boisson_opt,
    COALESCE(l.categorie ~* pr.re_dessert_cat AND l.categorie !~* pr.re_dessert_exclu, false)                AS dessert_cat,
    COALESCE(l.produit ~* pr.re_dessert_nom AND l.produit !~* pr.re_dessert_exclu AND l.produit !~* pr.re_negation, false) AS dessert_nom,
    COALESCE(op.option_dessert, false)                                                                        AS dessert_opt
  FROM lignes l
  LEFT JOIN options op ON op.order_item_id = l.order_item_id
  CROSS JOIN params pr
)
SELECT
  COALESCE(lc.categorie, '(article marketplace hors carte)')        AS categorie,
  (lc.dessert_cat OR lc.dessert_nom OR lc.dessert_opt)::int          AS est_dessert,
  (lc.boisson_cat OR lc.boisson_nom OR lc.boisson_opt)::int          AS est_boisson,
  concat_ws(',',
    CASE WHEN lc.dessert_cat OR lc.boisson_cat THEN 'categorie' END,
    CASE WHEN lc.dessert_nom OR lc.boisson_nom THEN 'produit' END,
    CASE WHEN lc.dessert_opt OR lc.boisson_opt THEN 'option' END)    AS detecte_par,
  count(DISTINCT lc.produit)                                         AS nb_produits,
  SUM(lc.quantity)                                                   AS quantite_vendue,
  (array_agg(DISTINCT lc.produit))[1:8]                              AS exemples
FROM lignes_classees lc
GROUP BY 1, 2, 3, 4
ORDER BY quantite_vendue DESC;
