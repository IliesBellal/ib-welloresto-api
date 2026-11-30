# Baromètre WelloResto : exports de données

Requêtes d'export pour le baromètre (B1 canaux et panier moyen, B2 heures de
commande, B3 dessert et boisson), demandé le 2026-11-30. À lancer sur la base
de production en lecture seule ; aucune donnée n'est écrite.

| Fichier | Contenu |
|---|---|
| [01-export-commandes.sql](01-export-commandes.sql) | Une ligne par commande : id au hasard, type d'établissement, date, heure, jour, canal, mode, montant, frais de livraison, nb d'articles, dessert, boisson |
| [02-export-articles.sql](02-export-articles.sql) | Une ligne par article, reliée à la commande par `id_commande` |
| [03-controle-classement.sql](03-controle-classement.sql) | Contrôle du classement dessert / boisson, par catégorie |

Le format attendu devait être décrit dans `marketing/blog/barometre.md` (dépôt
vitrine). Ce fichier n'existait pas au 2026-11-30 : les colonnes suivent la
demande, à aligner sur ce document quand il sera écrit.

## Préalable juridique (point 1 de la demande)

État au 2026-11-30 :

- La clause existe en brouillon : article 12.3 des CGV
  (`wello-resto-vitrine/docs/legal/sources/cgv.md`). Elle autorise l'usage des
  données anonymisées et agrégées pour des statistiques et des analyses
  sectorielles, à condition que ni le client, ni ses établissements, ni une
  personne ne soient identifiables.
- Les CGV ne sont pas en vigueur : la page `/cgv` du site est un brouillon
  vide (noindex). L'inscription coche « J'accepte les conditions générales
  d'utilisation », sans lien vers un texte, et la base ne garde qu'un booléen
  (`users.terms_of_use_accepted`), sans version ni date.
- L'accord de sous-traitance (DPA, rang supérieur aux CGV) ne prévoit pas
  l'anonymisation à des fins statistiques dans ses finalités (annexe 1).

À faire avant publication : mettre les CGV en ligne et les faire accepter (avec
version et date), ajouter cette finalité à l'annexe 1 du DPA, et informer les
clients déjà inscrits (préavis d'un mois prévu par l'article 20 des CGV).

## Décisions

- **Périmètre** : celui du CA des analyses (`internal/modules/analytics/scope.go`).
- **Canal** : `orders.order_source`. « comptoir » couvre toute la caisse
  (comptoir et service à table). « site » = ScanNOrder, y compris le QR code à
  table (mode `sur_place`).
- **Identifiant** : `md5(sel + order_id)` tronqué. Le sel, choisi au moment de
  l'export, est le même dans 01 et 02, puis effacé.
- **Type d'établissement** : les six types du parcours d'inscription
  (`merchant.preset_code`, migration 125), les mêmes que ceux du formulaire de
  démo, modifiables dans Paramètres > Établissement depuis le 2026-11-30.
  Priorité à la saisie à la main (`types_manuels`), puis `preset_code` (vide
  tant qu'un établissement créé avant le parcours d'inscription ne l'a pas
  renseigné), puis
  les types de cuisine ScanNOrder quand ils disent le format. Les types de
  cuisine ne sont pas à renseigner pour le baromètre : ils produisent le titre,
  la description et la cuisine publiés sur la page ScanNOrder de
  l'établissement. Un type porté par moins de 5 établissements devient
  « autre ».
- **Pas d'identifiant d'établissement** dans l'export, comme demandé. Un gros
  établissement peut donc peser lourd dans un panier moyen sans qu'on le voie.
- **Dessert / boisson** : classement par mots dans les noms de catégorie, de
  produit et d'option, vérifié sur les cartes de staging le 2026-11-30. À
  contrôler avec 03 sur la production avant de publier B3.
