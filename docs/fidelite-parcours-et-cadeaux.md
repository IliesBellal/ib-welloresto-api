# Fidélité : parcours de récompenses et cadeaux

> Statut : **conception, rien n'est codé** (2026-11-28). Document de référence pour les quatre dépôts : API, caisse Flutter, back-office, ScanNOrder.
> Objectif : remercier le client à chaque commande en lui annonçant sa prochaine récompense (« la prochaine fois, entrée offerte », puis « dessert offert », puis un statut « –10 % »), le reconnaître partout, et permettre à l'équipe de lui offrir un produit pour sa prochaine visite.

## 1. Ce que ça va donner

**En ligne (ScanNOrder, emporter ou livraison).** Le client saisit son numéro. ScanNOrder affiche « Bon retour Sarah ! Votre entrée offerte vous attend » avec un bouton **Choisir mon entrée**, qui ouvre la catégorie. La ligne offerte apparaît dans le panier. Après la commande, la page de suivi et le SMS de confirmation affichent « Merci ! À votre prochaine visite : **dessert offert** (jusqu'au 28/01) », avec la progression (étape 2 sur 4).

**À table après une réservation.** Le client scanne le QR de sa table : il est reconnu grâce à la réservation, sans rien saisir. Ses récompenses sont proposées comme en ligne.

**À table sans réservation (ScanNOrder).** Le téléphone, déjà obligatoire au paiement, suffit à le reconnaître.

**En caisse (Flutter).** Le serveur ouvre la commande d'une réservation : le client est déjà rattaché. Sinon, il le recherche comme aujourd'hui. Un bandeau client s'affiche dans le panier : « Sarah · 7 commandes · 🎁 Entrée offerte (expire le 12/12) · Statut –10 % ». Un appui sur **Utiliser** ajoute la ligne offerte. L'action **Offrir pour la prochaine fois** permet de choisir un produit, une validité et un motif (attente, geste commercial, anniversaire). Le client le retrouvera à sa prochaine commande, en caisse comme sur ScanNOrder.

**Sur le ticket.** Un bloc en bas du ticket rappelle « À votre prochaine visite : dessert offert, valable jusqu'au 28/01 ».

**Pour le restaurateur (back-office).** Un éditeur de parcours (étapes ordonnées, validité, comportement en fin de parcours), la fiche client avec son parcours, ses récompenses et les cadeaux reçus, et des statistiques : récompenses émises, utilisées et expirées, coût offert, taux de retour des clients du parcours.

**Borne : hors périmètre.** Elle n'identifie pas le client (`docs/KIOSK_VS_SCANNORDER_STRUCTS.md`). Elle pourra plus tard proposer une saisie facultative du téléphone.

## 2. Ce qui existe (vérifié dans le code le 2026-11-28)

| Fonction | État |
|---|---|
| Programmes « N commandes / N € dépensés / N produits ciblés » donnant une récompense, en boucle (`customer_loyalty_programs`) | ✅ Back-office, Clients › Fidélité |
| Gain à la clôture de la commande, protégé contre le double comptage (`customer_loyalty_progress_order`), Wello Resto uniquement (Uber Eats et Deliveroo exclus) | ✅ `CustomersRepository.UpdateLoyaltyFromOrder` |
| Récompenses à usage unique : produit offert, remise fixe, remise en % (`customer_rewards`) | ✅ appliquées par `applyRewards` (`orders/service.go`), récompense rendue si la commande est annulée |
| ScanNOrder emporter et livraison : client retrouvé par le téléphone saisi, récompenses ajoutées automatiquement si `automatically_add_customer_rewards` | ✅ `scannorder/repository.go` `GetCustomerByPhone`, ligne « Récompense fidélité » côté front |
| Fiche client au back-office : progression modifiable à la main, récompense marquable comme utilisée | ✅ `CustomerDetailsSheet.tsx` |

## 3. Problèmes constatés

| # | Constat | Conséquence |
|---|---|---|
| C1 | **La caisse n'applique jamais de récompense.** `/customers/search` et `/customers/frequent` ne renvoient pas `available_rewards` : la caisse envoie une liste vide (`order_payload_mapper.dart`) et n'affiche que le nombre de commandes. | Un client fidèle servi en caisse ne voit jamais sa récompense. |
| C2 | **ScanNOrder sur place ignore le client saisi.** Pour `IN`, l'API remplace le client par celui de la réservation en cours sur la table (`GetCustomerFromQR`), ou par aucun client. Le nom et le téléphone, pourtant obligatoires au paiement, sont perdus. | Une commande à table sans réservation n'a pas de client : pas de progression, pas de statistiques, pas de récompense. Le prix calculé en direct, qui retrouve le client par son téléphone, peut aussi afficher une récompense que la commande finale n'applique pas. |
| C3 | **La réservation n'est pas reliée à la commande.** `GetBooking` renvoie toujours `nil` (`booking_id` jamais renseigné), et la caisse n'a pas d'action « ouvrir la commande de cette réservation ». | Le client de la réservation n'est rattaché que via le QR de table ScanNOrder. |
| C4 | **Le modèle est trop limité pour le besoin.** Pas d'étapes ordonnées, pas d'avantage permanent, pas d'expiration (`customer_rewards` n'a pas de date de fin). Les produits offerts sont définis par programme, pas par récompense. | Impossible de faire « entrée → dessert → –10 % », ou d'offrir un produit précis à un client. |
| C5 | **Aucun message « la prochaine fois ».** Rien sur la page de suivi, dans le SMS de confirmation ni sur le ticket. Le hook `useLoyaltyPrograms` de ScanNOrder n'est utilisé nulle part. | Le client ne sait pas qu'il a quelque chose à gagner, alors que c'est le cœur de la rétention. |
| C6 | **Contrôles insuffisants sur les récompenses.** (a) `PATCH /customers/{id}/rewards/{reward_id}` ne vérifie pas que la récompense appartient au client et à l'établissement (TODO dans `customers/repository.go`). (b) Une récompense « produit offert » s'applique en silence au premier produit éligible du panier, et ne fait rien si aucun n'y est. | (a) À corriger avant d'ouvrir les cadeaux en caisse. (b) Le client ne choisit pas sa récompense. |

## 4. Le modèle proposé

- **Récompense** (existe, usage unique), enrichie de :
  - `expires_at` ;
  - `source` : `program`, `journey` ou `gift` ;
  - ses propres produits ou catégories offerts (« une entrée au choix ») ;
  - `offered_by_user_id` et `note` pour les cadeaux.

  Une récompense expirée n'est plus proposée ni appliquée.
- **Parcours** : nouveau type de programme avec une liste ordonnée d'étapes. Pour chaque étape : la récompense, le nombre de commandes pour l'atteindre (1 par défaut), la validité (60 jours par défaut) et un minimum de commande. En fin de parcours, on recommence, on s'arrête ou on passe à un statut. À la clôture d'une commande, l'étape suivante est délivrée.
- **Statut** (avantage permanent) : « –10 % sur chaque commande » ou « dessert offert à chaque commande », avec un plafond par commande. Il **n'est jamais consommé**. Il dure 90 jours et se renouvelle à chaque commande : on récompense la régularité, pas l'ancienneté.
- **Cadeau** : récompense `source = gift` créée par l'équipe (caisse ou back-office), avec produit(s), validité et motif. Elle est protégée par une permission dédiée (`pos.loyalty.gift`) et tracée dans l'audit.
- **Annonce** : dès la création de la commande, l'API calcule **ce que cette commande fera gagner** (prochaine étape, date de fin) pour l'afficher tout de suite. La récompense n'est délivrée qu'à la clôture, comme aujourd'hui : une commande annulée ne donne rien.

Règles de calcul : au plus **une récompense de parcours ou cadeau par commande**, plus le statut. Les récompenses s'appliquent après les promotions, comme aujourd'hui (étape 9 de `ComputePricing`). Elles restent des lignes ou remises déjà enregistrées dans la chaîne fiscale : rien de nouveau côté NF525.

## 5. Ce qu'il y a à faire

### API (`ib-welloresto-api`)
1. **Migration** : colonnes de `customer_rewards` (§4), tables des produits et catégories d'une récompense, des étapes de parcours et des statuts.
2. **Gain** : `UpdateLoyaltyFromOrder` délivre l'étape suivante (avec sa date de fin) et renouvelle le statut.
3. **Calcul du prix** : ignorer les récompenses expirées, appliquer le statut, gérer les récompenses par catégorie.
4. **Caisse (C1)** : `available_rewards`, statut et progression du parcours dans les réponses `/customers/search` et `/customers/frequent`.
5. **Sur place (C2, C3)** :
   - sans réservation en cours sur la table, retrouver le client par téléphone comme pour `TAKE_AWAY` ;
   - avec une réservation, garder son client et charger ses récompenses ;
   - implémenter `GetBooking` pour renseigner `booking_id`.
6. **Annonce (C5)** : champ `next_reward` (libellé, date de fin, étape et nombre d'étapes) dans la réponse de création et de suivi de commande, et dans les données du ticket. Ajouter une ligne au SMS de confirmation, en vérifiant qu'il reste dans le même nombre de segments, sinon le coût double.
7. **Cadeau** : `POST /customers/{id}/rewards` (permission `pos.loyalty.gift`, plafond par utilisateur et par jour à définir) et révocation.
8. **Sécurité (C6a)** : contrôler client et établissement sur la mise à jour d'une récompense.
9. **Rappel avant expiration** (tâche, par exemple 5 jours avant) : seulement pour les clients consentants (`advertising_consent`), sous le plafond de fréquence des campagnes (`campagnes-marketing.md` P6). **Ne jamais le mêler à la demande d'avis Google** : Google interdit toute contrepartie (`scannorder-seo.md`).

### Caisse (`wello_resto_flutter`)
1. **Bandeau client** dans le panier : nombre de commandes, récompenses avec leur date de fin, statut, bouton **Utiliser**, et choix du produit pour une récompense par catégorie.
2. **Ouvrir la commande d'une réservation** depuis la fiche réservation (client et table pré-remplis).
3. **Offrir pour la prochaine fois**, depuis la commande ou la fiche client : produit(s), validité, motif.
4. **Ticket** : bloc « À votre prochaine visite » dans les lignes de pied du ticket client (`footerLines`), rendu en image comme le reste du ticket.

### ScanNOrder (`wello-resto-scannorder`)
1. **Reconnaissance** après la saisie du téléphone : prénom et carte des récompenses avec **Choisir mon entrée**, à la place de l'ajout silencieux.
2. **Page de suivi** : « Merci ! À votre prochaine visite… » avec la progression du parcours.
3. **Menu** : afficher le parcours aux nouveaux clients (« Dès votre 1re commande : entrée offerte la fois suivante »). C'est un argument pour commander en direct plutôt que sur Uber Eats ou Deliveroo.

### Back-office (`wello-back-office`)
1. **Éditeur de parcours** : étapes ordonnées, validité, minimum de commande, fin de parcours, statut.
2. **Fiche client** : position dans le parcours, récompenses avec leur date de fin, historique des cadeaux (qui, quand, pourquoi), révocation.
3. **Statistiques** : récompenses émises, utilisées et expirées, coût offert, taux de retour à 30 et 60 jours des clients du parcours par rapport aux autres.
4. **Rôles** : nouvelle permission `pos.loyalty.gift`.

## 6. Plan

| Lot | Contenu | Pourquoi dans cet ordre |
|---|---|---|
| 1. Fondations | C1 (caisse), C2 et C3 (sur place et réservation), C6 (sécurité), expiration des récompenses | Corrige l'existant. Sans client identifié partout, rien d'autre ne fonctionne. |
| 2. Cadeau | Offrir un produit depuis la caisse et le back-office, bandeau client en caisse, ticket | Rapide et utile tout de suite, même sans parcours. |
| 3. Parcours | Étapes, annonce « la prochaine fois » (suivi, SMS, ticket), reconnaissance ScanNOrder, éditeur back-office | Le cœur de l'idée. |
| 4. Statuts et suivi | Avantages permanents, rappels avant expiration, statistiques | Les statuts coûtent cher en marge : à lancer une fois les statistiques disponibles pour les mesurer. |

## 7. Questions ouvertes

| # | Question | Proposition |
|---|---|---|
| Q1 | Validité par défaut d'une récompense ? | 60 jours, modifiable par étape. |
| Q2 | Un statut se cumule-t-il avec les promotions ? | Non par défaut, case « cumulable » comme pour les promotions (`is_cumulative`). |
| Q3 | Qui peut offrir, et dans quelle limite ? | Permission dédiée, et un plafond par utilisateur et par jour fixé par l'établissement. |
| Q4 | Numéro d'un tiers saisi sur ScanNOrder (risque accepté, `comptes-client.md` §4.3) : les récompenses prennent de la valeur. | N'afficher que le prénom. Plus tard, vérification du téléphone avec les comptes client. À trancher. |
| Q5 | Rappel avant expiration : message de service ou prospection ? | Par prudence, seulement aux clients consentants. Validation juridique avec les campagnes (Q7 de `campagnes-marketing.md`). |
