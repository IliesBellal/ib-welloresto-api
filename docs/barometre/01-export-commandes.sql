-- =============================================================================
-- Baromètre WelloResto : export B1 (canaux, panier) et B2 (heures)
-- Une ligne par commande, sans nom d'établissement.
-- =============================================================================
--
-- Avant d'exécuter (bloc `params` ci-dessous) :
--   1. `sel` : remplacer par une chaîne aléatoire (ex. 32 caractères). Mettre la
--      MÊME valeur dans 02-export-articles.sql, pour que `id_commande` soit le
--      même dans les deux fichiers. Effacer le sel une fois les deux exports
--      faits : sans lui, un identifiant ne permet plus de retrouver la commande.
--   2. `debut_local` / `fin_local` : période en heure de Paris, fin EXCLUE.
--      Par défaut septembre, octobre et novembre 2026 : à lancer le 1er décembre
--      ou après (lancé avant, novembre est incomplet).
--   3. `marchands_exclus` : établissements de test ou de démonstration.
--   4. `types_manuels` : type d'établissement saisi à la main, prioritaire sur
--      le type ScanNOrder (voir « Type d'établissement » plus bas).
--
-- Périmètre : celui du CA des analyses (internal/modules/analytics/scope.go) :
-- commandes CLOSED/DONE, hors annulées, refusées et livraisons échouées.
--
-- Canal (orders.order_source, internal/modules/order_life_cycle/source.go) :
--   comptoir  = caisse WelloResto (comptoir ET service à table)
--   borne     = borne de commande
--   site      = ScanNOrder. Avec mode = sur_place, c'est le QR code à table ;
--               avec emporter/livraison, la commande en ligne.
--   uber_eats, deliveroo
--
-- Montant : orders.price en euros TTC, frais de livraison COMPRIS (vérifié :
-- price = somme des lignes + delivery_fees). Pour le panier moyen hors
-- livraison : montant_ttc - frais_livraison_ttc.
--
-- Heure : orders.creation_date, dans le fuseau de l'établissement, arrondie à
-- la minute. Pour une commande sur place à la caisse, c'est l'ouverture du
-- ticket. Pour une commande programmée (programmee = 1), c'est l'heure à
-- laquelle le client a commandé, pas l'heure de retrait ou de livraison.
--
-- Type d'établissement : les six types du parcours d'inscription et du
-- formulaire de démo (traditionnel, bar_brasserie, pizzeria,
-- fast_food_burger, snack_emporter, boulangerie_salon_de_the). Sources, dans
-- l'ordre :
--   1. `types_manuels` (saisie à la main) ;
--   2. merchant.preset_code, choisi à l'inscription et modifiable dans
--      Paramètres > Établissement (NULL tant qu'un établissement créé avant
--      le parcours d'inscription ne l'a pas renseigné) ;
--   3. les types de cuisine ScanNOrder (scannorder_settings.seo_cuisine_type),
--      seulement quand ils disent le format (« pizza », « burger », « bar ») :
--      « japonais » ou « libanais » ne dit pas si c'est à table ou à emporter ;
--   4. sinon non_renseigne.
-- Un type porté par moins de `seuil_type` établissements devient « autre »,
-- pour qu'aucun établissement ne soit reconnaissable par son type.
--
-- Dessert / boisson : aucun champ ne les marque. Le classement se fait sur le
-- nom de la catégorie, le nom du produit et les options choisies (boisson
-- d'un menu). Un nom de dessert l'emporte sur un mot de boisson dans le même
-- nom (« Baba au rhum », « Tiramisu café » : dessert seulement). Les
-- expressions sont dans `params` ; 03-controle-classement.sql liste ce qui a
-- été classé pour vérifier avant publication.
--
-- Colonnes : id_commande, type_etablissement, date, heure, jour_semaine
-- (1 = lundi), canal, mode, programmee, montant_ttc, frais_livraison_ttc,
-- nb_articles, avec_dessert, avec_boisson. Booléens en 0/1.
-- =============================================================================

WITH params AS (
  SELECT
    timestamp '2026-09-01 00:00'          AS debut_local,
    timestamp '2026-12-01 00:00'          AS fin_local,
    'REMPLACER-PAR-UNE-CHAINE-ALEATOIRE'::text AS sel,
    ARRAY['2']::text[]                    AS marchands_exclus,
    5                                     AS seuil_type,
    -- Catégorie (productcateg.categ_name)
    '\m(boissons?|drinks?|softs?|sodas?|vins?|bi[eè]res?|cocktails?|mocktails?|ap[eé]ritifs?|alcools?|spiritueux|digestifs?|caf[eé]s?|th[eé]s?|jus|smoothies?|milk ?shakes?|eaux?|canettes?|bubble ?teas?|champagnes?|cidres?|frapp[eé]s?|lattes?|bevande|bibite)\M' AS re_boisson_cat,
    '\m(desserts?|douceurs?|gourmandises?|p[aâ]tisseries?|g[aâ]teaux?|glaces?|sorbets?|cr[eê]pes?|gaufres?|cookies?|donuts?|churros|dolce|dolci|sweets?)\M' AS re_dessert_cat,
    -- Nom du produit ou de l'option
    '\m(boissons?|sodas?|coca|cola|pepsi|fanta|sprite|orangina|oasis|iced? ?teas?|fuze ?teas?|lipton|schweppes|7 ?up|tropico|capri ?sun|red ?bull|perrier|evian|vittel|badoit|cristaline|volvic|pellegrino|eaux?|jus|nectars?|smoothies?|milk ?shakes?|limonades?|citronnades?|diabolos?|sirops?|caf[eé]s?|expresso|espresso|ristretto|cappuccino|latte|macchiato|th[eé]s?|infusions?|chocolat chaud|bi[eè]res?|heineken|leffe|kronenbourg|desperados|corona|1664|grimbergen|verre de vin|pichet|champagnes?|cidres?|cocktails?|mojitos?|spritz|ap[eé]ritifs?|pastis|ricard|whisky|vodka|rhum|ayran|lassi|kombucha|bubble ?teas?|canettes?|[0-9]+ ?cl)\M' AS re_boisson_nom,
    '\m(desserts?|tiramis[uù]|fondants?|brownies?|cookies?|muffins?|donuts?|gaufres?|glaces?|sorbets?|cr[eè]me br[uû]l[eé]e|pann?a ?cotta|affogato|tartuf+o|babas?|mille[ -]?feuilles?|givr[eé]e?s?|banana split|chaussons?|riz au lait|flans?|cheese ?cakes?|macarons?|churros|baklavas?|tartes?|tartelettes?|mousse au chocolat|salade de fruits|fromage blanc|yaourts?|sundaes?|profiteroles?|[eé]clairs?|crumbles?|cannolis?|mochis?|dame blanche|li[eé]geois|pancakes?|p[aâ]tisseries?|g[aâ]teaux?|caf[eé] gourmand|[iî]le flottante|kinder|nutella|twix|oreo|bueno)\M' AS re_dessert_nom,
    -- Groupe d'options (configurable_attributes.title / name)
    '\m(boissons?|drinks?|sodas?|softs?|canettes?|bi[eè]res?|caf[eé]s?|th[eé]s?)\M' AS re_boisson_groupe,
    '\m(desserts?|douceurs?|gourmandises?)\M' AS re_dessert_groupe,
    -- Exclusions : « Sans boisson », « Pas de dessert »… ; crêpe salée, tarte flambée
    '^\s*(sans|pas de|aucun|aucune|no|without)\M' AS re_negation,
    '(\msal[eé]e?s?\M|flamb|flamm|quiche)' AS re_dessert_exclu
),
-- Type saisi à la main, prioritaire. Exemple : ('212', 'pizzeria').
-- Mêmes codes que merchant.preset_code : traditional, brasserie, pizzeria,
-- fast_food, snack, bakery.
types_manuels (merchant_id, type_etablissement) AS (
  VALUES (NULL::text, NULL::text)
),
commandes AS (
  SELECT
    o.order_id,
    o.merchant_id,
    o.price,
    o.delivery_fees,
    o.order_type,
    o.scheduled,
    o.creation_date AT TIME ZONE COALESCE(NULLIF(m.timezone, ''), 'Europe/Paris') AS date_locale,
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
marchands AS (
  SELECT
    c.merchant_id,
    CASE t.code
      WHEN 'traditional' THEN 'traditionnel'
      WHEN 'brasserie'   THEN 'bar_brasserie'
      WHEN 'pizzeria'    THEN 'pizzeria'
      WHEN 'fast_food'   THEN 'fast_food_burger'
      WHEN 'snack'       THEN 'snack_emporter'
      WHEN 'bakery'      THEN 'boulangerie_salon_de_the'
      ELSE CASE WHEN t.code IS NULL THEN 'non_renseigne' ELSE 'autre' END
    END AS type_brut
  FROM (SELECT DISTINCT merchant_id FROM commandes) c
  JOIN merchant mr ON mr.id::text = c.merchant_id
  LEFT JOIN types_manuels tm ON tm.merchant_id = c.merchant_id
  LEFT JOIN LATERAL (
    SELECT lower(trim(COALESCE(ss.seo_cuisine_type, ''))) AS cuisines
    FROM scannorder_settings ss
    WHERE ss.merchant_id = c.merchant_id
    LIMIT 1
  ) s ON true
  CROSS JOIN LATERAL (
    SELECT COALESCE(
      tm.type_etablissement,
      NULLIF(trim(mr.preset_code), ''),
      CASE
        WHEN COALESCE(s.cuisines, '') = '' THEN NULL
        WHEN s.cuisines ~ 'pizz' THEN 'pizzeria'
        WHEN s.cuisines ~ '(burger|kebab|tacos|poulet|fried|chicken|fast|hot ?dog)' THEN 'fast_food'
        WHEN s.cuisines ~ '(sandwich|bagel|snack|pok[eé]|salade|bowl)' THEN 'snack'
        WHEN s.cuisines ~ '(boulang|p[aâ]tisser|dessert|glac|caf[eé]|coffee|bubble|brunch|salon de th)' THEN 'bakery'
        WHEN s.cuisines ~ '(\mbar\M|brasserie|bistrot)' THEN 'brasserie'
        WHEN s.cuisines ~ '(fran[cç]ais|tradition|gastronom|cr[eê]per|grill|steak|viande|fruits_de_mer|poisson)' THEN 'traditional'
      END) AS code
  ) t
),
marchands_types AS (
  SELECT
    mc.merchant_id,
    CASE WHEN count(*) OVER (PARTITION BY mc.type_brut) >= p.seuil_type
         THEN mc.type_brut ELSE 'autre' END AS type_etablissement
  FROM marchands mc
  CROSS JOIN params p
),
lignes AS (
  SELECT
    oi.order_id,
    oi.order_item_id,
    oi.quantity,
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
    l.order_id,
    l.quantity,
    (   COALESCE(l.categorie ~* pr.re_boisson_cat, false)
     OR COALESCE(l.produit ~* pr.re_boisson_nom AND l.produit !~* pr.re_dessert_nom AND l.produit !~* pr.re_negation, false)
     OR COALESCE(op.option_boisson, false)) AS est_boisson,
    (   COALESCE(l.categorie ~* pr.re_dessert_cat AND l.categorie !~* pr.re_dessert_exclu, false)
     OR COALESCE(l.produit ~* pr.re_dessert_nom AND l.produit !~* pr.re_dessert_exclu AND l.produit !~* pr.re_negation, false)
     OR COALESCE(op.option_dessert, false)) AS est_dessert
  FROM lignes l
  LEFT JOIN options op ON op.order_item_id = l.order_item_id
  CROSS JOIN params pr
),
par_commande AS (
  SELECT
    order_id,
    SUM(quantity)    AS nb_articles,
    bool_or(est_dessert) AS avec_dessert,
    bool_or(est_boisson) AS avec_boisson
  FROM lignes_classees
  GROUP BY order_id
)
SELECT
  left(md5(p.sel || ':' || c.order_id::text), 12)        AS id_commande,
  mt.type_etablissement,
  to_char(c.date_locale, 'YYYY-MM-DD')                   AS date,
  to_char(c.date_locale, 'HH24:MI')                      AS heure,
  EXTRACT(ISODOW FROM c.date_locale)::int                AS jour_semaine,
  CASE c.source
    WHEN 'WELLO_RESTO_POS' THEN 'comptoir'
    WHEN 'KIOSK'           THEN 'borne'
    WHEN 'SCANNORDER'      THEN 'site'
    WHEN 'UBER_EATS'       THEN 'uber_eats'
    WHEN 'DELIVEROO'       THEN 'deliveroo'
    ELSE 'inconnu'
  END                                                    AS canal,
  CASE c.order_type
    WHEN 'IN'        THEN 'sur_place'
    WHEN 'TAKE_AWAY' THEN 'emporter'
    WHEN 'DELIVERY'  THEN 'livraison'
    ELSE 'inconnu'
  END                                                    AS mode,
  c.scheduled::int                                       AS programmee,
  round(c.price / 100.0, 2)                              AS montant_ttc,
  round(c.delivery_fees / 100.0, 2)                      AS frais_livraison_ttc,
  COALESCE(pc.nb_articles, 0)                            AS nb_articles,
  COALESCE(pc.avec_dessert, false)::int                  AS avec_dessert,
  COALESCE(pc.avec_boisson, false)::int                  AS avec_boisson
FROM commandes c
JOIN marchands_types mt ON mt.merchant_id = c.merchant_id
LEFT JOIN par_commande pc ON pc.order_id = c.order_id
CROSS JOIN params p
ORDER BY c.date_locale, id_commande;
