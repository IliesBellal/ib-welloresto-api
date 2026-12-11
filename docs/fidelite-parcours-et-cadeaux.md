# Fidélité : parcours de récompenses et gestion depuis la fiche client

> Statut : **lot 1 codé dans l'API, réductions réparties comprises (C7), non déployé** (2026-11-30, §8 et §9). Le reste est en conception (2026-11-28, mis à jour le 2026-11-29). Document de référence pour les quatre dépôts : API, caisse Flutter, back-office, ScanNOrder.
> Objectif : remercier le client à chaque commande en lui annonçant sa prochaine récompense (« la prochaine fois, entrée offerte », puis « dessert offert », puis un statut « –10 % »), le reconnaître partout, appliquer ses récompenses sans effort, et permettre à l'équipe de gérer sa fidélité depuis sa fiche.
> Périmètre ScanNOrder : **sur place et à emporter**. La livraison viendra plus tard.

## Décisions (Ilies)

| # | Décision | Date |
|---|---|---|
| D1 | ScanNOrder : sur place et à emporter seulement pour l'instant. | 2026-11-28 |
| D2 | Les récompenses se gèrent depuis la fiche client de la caisse (à côté du bouton Compte) et du back-office : consulter, créer (tous les types existants), supprimer, avancer la fidélité. | 2026-11-28 |
| D3 | `automatically_add_customer_rewards` est supprimé : la caisse et ScanNOrder appliquent toujours les récompenses. | 2026-11-28 |
| D4 | Produit offert : on offre **l'unité éligible la moins chère**. La règle doit pouvoir changer plus tard. | 2026-11-29 |
| D5 | Les récompenses accumulées en caisse **s'appliquent automatiquement dès la sortie**, sans date de fin ajoutée et sans communication préalable. | 2026-11-29 |
| D6 | Validité par défaut d'une récompense émise après la sortie : **90 jours**, modifiable par étape de parcours et à la création manuelle. | 2026-11-29 |
| D7 | Une réduction (montant ou %) **s'ajoute aux promotions**, comme aujourd'hui : elle est calculée sur les prix déjà remisés. Le cumul des statuts permanents sera tranché au lot 4. | 2026-11-29 |
| D8 | **Tout le personnel** qui a accès à la fiche client peut créer, supprimer une récompense ou avancer la fidélité : pas de permission dédiée, pas de plafond. L'audit enregistre qui a fait quoi. | 2026-11-29 |
| D9 | ScanNOrder : **aucun changement** sur la reconnaissance par le téléphone saisi, sans vérification (risque accepté, `comptes-client.md` §4.3). | 2026-11-29 |
| D10 | Rappel avant expiration : **seulement aux clients consentants** (`advertising_consent`), sous le plafond de fréquence des campagnes. | 2026-11-29 |
| D11 | Réductions consommées sur ScanNOrder sans avoir été déduites (C7) : **pas de rattrapage**, on corrige pour l'avenir. | 2026-11-29 |
| D12 | Réduction en montant ou en % : **posée dans le prix des lignes, au prorata de leur montant**, sans privilégier un taux de TVA (§9). Compatible Stripe dans tous les types de commande. Question d'Ilies (« prioriser les lignes à TVA haute ? ») : non, voir §9.1. | 2026-11-30 |

## 1. Ce que ça va donner

**ScanNOrder à emporter.** Le client saisit son numéro. ScanNOrder affiche « Bon retour Sarah ! » avec ses récompenses :
- une réduction s'applique toute seule au total ;
- un produit offert propose **Choisir mon entrée**, qui ouvre la catégorie.

Après la commande, la page de suivi et le SMS de confirmation affichent « Merci ! À votre prochaine visite : **dessert offert** (jusqu'au 28/01) », avec la progression (étape 2 sur 4).

**ScanNOrder sur place.** Après une réservation, le QR de la table suffit à reconnaître le client. Sans réservation, le téléphone, déjà obligatoire au paiement, le reconnaît. Le reste se passe comme à emporter.

**En caisse.** Le client est rattaché à la commande : soit à l'ouverture de la commande d'une réservation, soit par la recherche habituelle. Ses récompenses s'appliquent alors comme sur ScanNOrder. Dans sa fiche, à côté du bouton **Compte**, un bouton **Fidélité** ouvre :
- **ce que le client a** : sa progression dans chaque programme ou parcours, ses récompenses disponibles avec leur date de fin, et l'historique (utilisées, expirées, supprimées, créées à la main, avec qui et pourquoi) ;
- **ce qu'on peut faire** :
  - **créer une récompense** des trois types existants (produit offert, réduction en montant, réduction en %), avec une validité (90 jours par défaut) et un motif facultatif (attente, geste commercial, anniversaire…) ;
  - **supprimer** une récompense non utilisée ;
  - **avancer la fidélité** d'un client (ou la corriger) dans un programme.

**Sur le ticket.** Un bloc en bas du ticket rappelle « À votre prochaine visite : dessert offert, valable jusqu'au 28/01 ».

**Au back-office.**
- La même gestion, dans l'onglet Fidélité de la fiche client, qui sait déjà ajuster une progression.
- Un éditeur de parcours.
- Des statistiques : récompenses émises, utilisées et expirées, coût offert, taux de retour.

**Borne : hors périmètre.** Elle n'identifie pas le client.

## 2. Ce qui existe (vérifié dans le code le 2026-11-28)

| Fonction | État |
|---|---|
| Programmes « N commandes / N € dépensés / N produits ciblés » donnant une récompense, en boucle (`customer_loyalty_programs`) | ✅ Back-office, Clients › Fidélité |
| Gain à la clôture de la commande, protégé contre le double comptage, Wello Resto uniquement (Uber Eats et Deliveroo exclus) | ✅ `CustomersRepository.UpdateLoyaltyFromOrder` |
| Récompenses à usage unique : produit offert, réduction en montant, réduction en % (`customer_rewards`), appliquées par `applyRewards` (`orders/service.go`) et rendues si la commande est annulée | ✅ (voir C7 et C8) |
| ScanNOrder à emporter : client retrouvé par le téléphone saisi, récompenses chargées par le serveur si `automatically_add_customer_rewards` | ✅ `scannorder/repository.go` `GetCustomerByPhone` |
| Avancer la fidélité : `PATCH /customers/{id}/loyalty/{programme}` crée les récompenses des paliers franchis et interdit de redescendre sous le dernier palier atteint | ✅ utilisé par le back-office (`CustomerDetailsSheet.tsx`) |
| Décisions déjà prises pour la caisse (`ids-entiers-users-discounts-chantier.md` §9.5) : toutes les récompenses ; aucune récompense pour un nouveau client. La décision « `automatically_add_customer_rewards` vaut aussi pour la caisse » est **remplacée** : le champ est supprimé (§4) | ✅ décidé le 2026-10-21, pas codé |

## 3. Problèmes constatés

| # | Constat | Conséquence |
|---|---|---|
| C1 | **La caisse n'applique jamais de récompense.** `/customers/search` et `/customers/frequent` ne renvoient pas `available_rewards`. La caisse envoie une liste vide et n'envoie jamais `used_rewards` (§9.5 du document cité). | Aucune récompense en caisse. Si on se contentait de les afficher, la caisse ne les consommerait jamais : elles pourraient servir à l'infini. |
| C2 | **ScanNOrder sur place ignore le client saisi.** Pour `IN`, l'API remplace le client par celui de la réservation en cours sur la table (`GetCustomerFromQR`), ou par aucun client. | Une commande à table sans réservation n'a pas de client : pas de progression, pas de statistiques, pas de récompense. |
| C3 | **Le client de la réservation n'est pas rattaché à la commande en caisse.** Une commande créée en caisse sur la table d'une réservation confirmée passe bien la réservation à « installée » et la relie à la commande (`bookings.order_id`, `BookingsService.AutoSeatForOrder`), mais n'y rattache pas son client. `orders` n'a pas de colonne `booking_id` (`GetBooking` de ScanNOrder renvoie `nil`), et une commande ScanNOrder sur place ne porte pas la table (`Locations` en commentaire) : elle n'est donc pas reliée à la réservation. Corrigé le 2026-11-30 après relecture du code (la première version disait « non reliée »). | En caisse, le client de la réservation reste à rattacher à la main. Sur ScanNOrder, il l'est par le QR de table au calcul du prix. |
| C4 | **Le modèle ne permet ni parcours ni récompense à la main.** Une récompense doit appartenir à un programme : `loyalty_program_id` est obligatoire, et le calcul du prix lit le minimum, le plafond et les produits offerts **dans le programme**. Il n'y a pas d'étapes ordonnées, pas d'avantage permanent, pas de date de fin. | Impossible de créer une récompense depuis la fiche client sans programme. Modifier un programme modifie aussi les récompenses déjà émises. |
| C5 | **Aucun message « la prochaine fois »** (page de suivi, SMS, ticket). Le hook `useLoyaltyPrograms` de ScanNOrder n'est utilisé nulle part. | Le client ne sait pas qu'il a quelque chose à gagner. |
| C6 | **Constat erroné, corrigé le 2026-11-30** : `PATCH /customers/{id}/rewards/{reward_id}` vérifie déjà que la récompense appartient au client, fiche active de l'établissement ; seul le commentaire TODO était périmé. Vrai défaut trouvé à la place : remettre une récompense « non utilisée » la laissait rattachée à sa commande (`used_on_order_id`). | Corrigé (§8). |
| C7 | **Corrigé le 2026-11-30 (§9).** **Les réductions en montant ou en % n'étaient pas de vraies remises.** `applyRewards` les ajoute comme un **paiement `REWARD`**, sans toucher aux lignes ni au total TTC. ScanNOrder vide ensuite les paiements (`order.Payments = []`) mais consomme la récompense (`UsedRewards`). Lecture du code, déjà signalée au §12 de `promotions-moteur-chantier.md`, non reproduite par un test. | Sur ScanNOrder, le client perd sa récompense et paie le plein tarif. Partout, la TVA est calculée sur le prix avant réduction. |
| C8 | **« Produit offert » n'est pas gratuit.** La ligne est facturée `reward_value` centimes, et une valeur de 0 est ignorée (`applyRewards`). Le back-office masque ce champ pour un produit offert et envoie la valeur restée dans le formulaire (10 par défaut). | Un produit « offert » est facturé quelques centimes, ou n'est pas appliqué du tout. |

## 4. Les règles proposées

### Application automatique au calcul du prix

**Oui, partout** (caisse, ScanNOrder sur place et à emporter), et c'est toujours le **serveur** qui décide :
1. **Chargement par le serveur.** Il charge lui-même les récompenses du client de la commande et ne fait jamais confiance à une liste envoyée par la caisse ou par le front. Il les consomme à la création et à la modification de la commande, et les rend si une ligne offerte est retirée.
2. **Réduction en montant ou en %.** Elle s'applique automatiquement, mais comme une **vraie remise répartie sur les lignes** (au prorata), et non plus comme un paiement (C7). Le total, la TVA, Stripe, le terminal et le ticket restent ainsi cohérents. C'est la piste du §12 de `promotions-moteur-chantier.md`, et elle touche la chaîne fiscale (`TVA_FIGEE_LIGNES_COMMANDE.md`) : il faut des tests dédiés. Elle s'ajoute aux promotions, calculée sur les prix déjà remisés (D7).
3. **Produit offert** : il s'applique automatiquement dès qu'un produit éligible est dans le panier. Sinon, il est proposé. Les règles sont détaillées plus bas.
4. **Une récompense par commande par défaut** (`max_rewards_per_order` existant), plus le statut s'il y en a un. La première appliquée est celle qui **expire le plus tôt**.
5. **Garder pour plus tard.** Le client (ScanNOrder) ou le serveur (caisse) peut retirer une récompense appliquée pour la garder. Il faut alors l'exclure explicitement de la commande.
6. **Aucun réglage** : `automatically_add_customer_rewards` est supprimé (décision d'Ilies, 2026-11-28). La caisse et ScanNOrder appliquent toujours les récompenses.

### Suppression de `automatically_add_customer_rewards`

- **Où il est utilisé.** Seulement dans l'API :
  - lu par ScanNOrder (`scannorder/repository.go`, `GetCustomerByPhone`) ;
  - lu et modifié par les réglages de la caisse (`pos/repository.go`, champ de `models/request_objects.go`).

  Aucune interface (caisse, back-office, ScanNOrder) ne l'affiche ni ne l'envoie. Il vaut `true` par défaut.
- **Étapes.**
  1. Code : charger toujours les récompenses, retirer le champ des réglages de la caisse.
  2. Déploiement.
  3. Migration `DROP COLUMN IF EXISTS` dans `migrations/todo`, une fois le code en production.
- **Récompenses accumulées (D5).** Les clients ont accumulé en caisse des récompenses qu'ils n'ont jamais pu utiliser (C1). Elles gardent `expires_at` vide (pas de date de fin) et s'appliquent automatiquement dès la sortie. La validité par défaut (90 jours, D6) ne vaut que pour les récompenses émises ensuite.

### Produit offert

| Sujet | Aujourd'hui (vérifié) | Proposé |
|---|---|---|
| Prix de la ligne | `reward_value` centimes ; une valeur à 0 est ignorée (C8) | **0 €**. `reward_value` ne sert plus pour ce type ; les programmes et récompenses existants passent à 0 |
| Quantité | Le calcul découpe déjà chaque ligne en unités (`buildSelectedProducts`) : **une seule unité** est offerte | Inchangé |
| Quelle unité | La première du panier, sans promotion | **La moins chère des unités éligibles** (D4), comme les promotions.<br>Le résultat ne dépend pas de l'ordre du panier : à prix égal, on départage par un ordre fixe (identifiant du produit).<br>La règle est isolée dans une seule fonction qui prend une stratégie en paramètre : `cheapest` aujourd'hui, `most_expensive` possible. On pourra plus tard en faire un réglage par programme, par récompense ou par établissement sans toucher au reste du calcul |
| Unité déjà en promotion | Récompense ignorée, sans prévenir | La moins chère des unités sans promotion. S'il n'y en a pas, la moins chère des unités en promotion : la récompense remplace alors la promotion sur cette unité |
| Suppléments et options payantes | Restent facturés, y compris dans Stripe Checkout | Inchangé, avec la mention « suppléments payants » |
| Produit absent du panier | Rien ne se passe | **Jamais ajouté d'office** : il peut y avoir plusieurs produits au choix, des options obligatoires, une disponibilité à vérifier, et un plat non demandé partirait en cuisine. Une **suggestion** est affichée en caisse et sur ScanNOrder, limitée aux produits disponibles maintenant pour ce type de commande. Un appui l'ajoute, le serveur l'offre |
| Minimum de commande | Calculé en comptant le produit offert : une commande faite du seul produit offert passe à 0 € | Calculé **sans** le produit offert. Un total à 0 € à emporter ne peut sans doute pas passer par Stripe Checkout (montant minimum, à vérifier) |
| Consommation à la création | ScanNOrder : calculée par le serveur au calcul du prix, puis consommée (`consumeUsedRewards`). Si la récompense est déjà utilisée, **toute la commande échoue**. Caisse : `used_rewards` est vide, donc `reward_id` est retiré de la ligne (`resolveLineDiscounts`), qui garde le prix envoyé : produit offert sans trace, récompense jamais consommée | **Le serveur consomme les récompenses portées par les lignes**, dans la transaction de la commande, après contrôle : client de la commande, non utilisée, non expirée, produit éligible. Si la récompense vient d'être utilisée ailleurs (deux commandes en même temps), la réponse porte un statut explicite (`reward_unavailable`) : la caisse ou ScanNOrder recalcule et affiche le nouveau total, au lieu d'une erreur générique |
| Modification de la commande | `UpdateOrder` ne consomme ni ne rend rien | Une ligne offerte ajoutée consomme sa récompense, une ligne retirée la rend |
| Affichage | ScanNOrder affiche « Récompense fidélité ». Aucun libellé dans la caisse ni sur le ticket | Libellé « Offert (fidélité) » sur la ligne en caisse et sur le ticket |

### Le modèle

- **Une récompense porte sa propre configuration**, figée à sa création : type, valeur, produits ou catégories offerts, minimum de commande, plafond, types de commande, `expires_at`, `source` (`program`, `journey` ou `manual`), `created_by_user_id` et `note`.
  - Le programme ne sert plus qu'à l'émettre. Une récompense créée à la main n'en a pas besoin (C4).
  - Modifier un programme ne change plus les récompenses déjà données.
- **Parcours** : nouveau type de programme avec des étapes ordonnées. Chaque étape a sa récompense, son nombre de commandes (1 par défaut), sa validité (90 jours par défaut, D6) et son minimum de commande. En fin de parcours : on recommence, on s'arrête ou on passe à un statut.
- **Statut** (avantage permanent) : par exemple –10 % ou dessert offert à chaque commande, avec un plafond par commande. Il n'est jamais consommé, dure 90 jours et se renouvelle à chaque commande.
- **Annonce** : dès la création de la commande, l'API calcule ce qu'elle fera gagner, pour l'afficher tout de suite. La récompense n'est délivrée qu'à la clôture : une commande annulée ne donne rien.

### Gestion depuis la fiche client (caisse et back-office)

- **Consulter, créer, supprimer ou avancer** : tout utilisateur qui a accès à la fiche, sans permission dédiée ni plafond (D8).
- **Trace dans l'audit** (le module `customers` utilise déjà `audit.AuditService`) : qui, quand, quoi. Motif facultatif. Le tout est visible dans l'historique de la fiche : c'est le seul garde-fou, il doit être fiable.
- **Supprimer** :
  - seulement une récompense **non utilisée** ;
  - suppression logique (`revoked_at`, `revoked_by`), jamais physique ;
  - une récompense utilisée reste liée à sa commande, et donc à la chaîne fiscale.
- **Avancer** : on réutilise l'endpoint existant, avec sa règle de palier, qui crée les récompenses atteintes.
- **Fiche sans téléphone ni e-mail** : aucune récompense, car elle ne pourrait jamais être retrouvée.

## 5. Ce qu'il y a à faire

### API (`ib-welloresto-api`)
1. **Migration** : la configuration propre de `customer_rewards` (§4) et ses produits ou catégories, `loyalty_program_id` rendu facultatif, reprise des récompenses existantes depuis leur programme. Plus les tables des étapes de parcours et des statuts.
2. **Calcul du prix** :
   - chargement des récompenses par le serveur sur tous les canaux ;
   - suppression de `automatically_add_customer_rewards` (§4) ;
   - réductions réparties sur les lignes (C7) ;
   - produit offert selon le tableau du §4 (0 €, unité la moins chère par une stratégie paramétrable, priorité sur les promotions, minimum sans le produit offert) ;
   - liste des produits offerts disponibles, renvoyée dans la réponse pour la suggestion ;
   - prise en compte de l'expiration, de la priorité et de l'option « garder pour plus tard ».
3. **Consommation et restitution** décidées par le serveur, à la création et à la modification, à partir des lignes et non plus de `used_rewards` (C1).
   - **Reprise des données** : `reward_value` à 0 pour les produits offerts. Les récompenses existantes restent sans date de fin (D5).
4. **Sur place (C2)** :
   - sans réservation, retrouver le client par téléphone comme à emporter ;
   - avec une réservation, garder son client et charger ses récompenses.
   (`booking_id` abandonné : `orders` n'a pas cette colonne, voir C3.)
5. **Gestion manuelle** :
   - `POST /customers/{id}/rewards` et `DELETE /customers/{id}/rewards/{reward_id}` ;
   - pas de permission dédiée (D8) ;
   - correction de C6 ;
   - audit.
6. **Fiche client pour la caisse** : résumé fidélité (récompenses disponibles, statut, progression) dans `/customers/search` et `/customers/frequent`. Le détail reste dans le `GET /customers/{id}/loyalty` existant, complété de l'historique.
7. **Gain** : `UpdateLoyaltyFromOrder` délivre l'étape suivante du parcours (avec sa date de fin) et renouvelle le statut.
8. **Annonce (C5)** : champ `next_reward` dans les réponses de création et de suivi de commande et dans les données du ticket. Une ligne de plus dans le SMS de confirmation, à condition de rester dans le même nombre de segments.
9. **Rappel avant expiration** : seulement aux clients consentants (`advertising_consent`, D10), sous le plafond de fréquence des campagnes. **Jamais mêlé à la demande d'avis Google**, qui interdit toute contrepartie (`scannorder-seo.md`).

### Caisse (`wello_resto_flutter`)
1. **Bouton Fidélité** à côté de **Compte** dans l'en-tête de la fiche client (`customer_form_view.dart`), pour un client enregistré seulement. Il ouvre un dialogue sur le modèle de `CustomerAccountDialog` : progression, récompenses, historique, et les actions de création, suppression et avancement, ouvertes à tout le personnel (D8).
2. **Dans le panier**, quand un client est rattaché :
   - un bandeau avec ses récompenses et son statut ;
   - **Ajouter** pour un produit offert, qui ouvre la liste des produits éligibles disponibles renvoyée par le serveur ;
   - **Garder pour plus tard** pour retirer une récompense ;
   - le libellé « Offert (fidélité) » sur la ligne offerte ;
   - le reste est calculé par le serveur.
   - Une ligne offerte ne fusionne jamais avec une ligne payante : c'est déjà le cas (`cart_merge_mixin.dart`).
3. **Ouvrir la commande d'une réservation** depuis la fiche réservation, avec le client et la table pré-remplis.
4. **Ticket** : bloc « À votre prochaine visite » dans les lignes de pied du ticket client (`footerLines`).

### ScanNOrder (`wello-resto-scannorder`), sur place et à emporter
1. **Reconnaissance** après la saisie du téléphone (sans vérification, D9), ou par le QR de table pendant une réservation : prénom, récompenses, **Choisir** pour un produit offert, **Garder pour plus tard**.
2. **Page de suivi** : « Merci ! À votre prochaine visite… » avec la progression du parcours.
3. **Menu** : afficher le parcours aux nouveaux clients. C'est un argument pour commander en direct plutôt que sur Uber Eats ou Deliveroo.

### Back-office (`wello-back-office`)
1. **Fiche client, onglet Fidélité** : mêmes actions que la caisse (créer avec les trois types, supprimer, avancer), récompenses avec leur date de fin, historique.
2. **Formulaire de programme** : ne plus envoyer de valeur cachée pour un produit offert (C8). Ajouter l'éditeur de parcours.
3. **Statistiques** : émises, utilisées, expirées, coût offert, taux de retour à 30 et 60 jours.

## 6. Plan

| Lot | Contenu | Pourquoi dans cet ordre |
|---|---|---|
| 1. Fondations | Récompense autonome (modèle et migration), application par le serveur sans réglage (suppression de `automatically_add_customer_rewards`), produit offert selon le §4, réductions réparties (C7), consommation par le serveur (C1), client sur place et réservation (C2, C3), C6, expiration, reprise des données | Corrige l'existant. Le produit offert peut être livré avant les réductions : il ne touche que des lignes. Les réductions sont la partie la plus lourde, à tester avec la chaîne fiscale. |
| 2. Fiche client | Bouton Fidélité en caisse, onglet back-office complété, création, suppression et avancement, audit, bandeau panier, ticket | Utilisable tout de suite, même sans parcours. |
| 3. Parcours | Étapes, annonce « la prochaine fois » (suivi, SMS, ticket), reconnaissance ScanNOrder, éditeur back-office | Le cœur de l'idée. |
| 4. Statuts et suivi | Avantages permanents, rappels avant expiration, statistiques | Les statuts coûtent cher en marge : à lancer quand on peut les mesurer. |

## 7. Questions ouvertes

Aucune à ce jour : Q1 à Q6 sont tranchées (D6 à D11). Restent deux points à traiter en cours de route :
- le cumul des statuts permanents avec les promotions, au lot 4 (D7) ;
- la validation juridique du rappel avant expiration, avec celle des campagnes (Q7 de `campagnes-marketing.md`).

## 8. Lot 1 dans l'API (2026-11-30, non déployé)

Branche `ccr-d65ab2b1-mldfzk`. Aucune modification de la caisse, du back-office ni de ScanNOrder : ils profitent des changements sans mise à jour.

### Ce qui change

| Sujet | Avant | Maintenant |
|---|---|---|
| Chargement des récompenses (D3) | Liste envoyée par le client (`available_rewards`), remplie par ScanNOrder seulement si `automatically_add_customer_rewards`, jamais par la caisse | Le calcul du prix (`OrdersRepository.GetRewards`) lit lui-même les récompenses du client de la commande : non utilisées, non expirées, d'un programme de l'établissement. La liste du client est ignorée. Rien pour Uber Eats et Deliveroo |
| `automatically_add_customer_rewards` | Lu par ScanNOrder et les réglages de la caisse | Retiré du code. Colonne supprimée par la migration 227 |
| Produit offert, prix (C8) | Ligne à `reward_value` centimes, ignorée à 0 | **0 €** (`reward_value` ignoré pour ce type) |
| Produit offert, unité (D4) | La première du panier sans promotion | La moins chère des unités éligibles, d'abord sans promotion, sinon elle remplace la promotion. À prix égal : identifiant du produit puis position. Stratégie isolée (`models.FreeProductUnitStrategy`, `pickFreeProductUnit`) : `most_expensive` est prête pour un futur réglage |
| Minimum de commande | Calculé avec le produit offert | Calculé sans l'unité offerte |
| Ordre des récompenses | Aléatoire (parcours d'une map) | Déjà sur la commande modifiée, puis celle qui expire le plus tôt, puis la plus ancienne, puis l'identifiant (`sortRewardsByPriority`) |
| Types de commande | Recherche de sous-chaîne | Mot entier (`models.RewardAllowsOrderType`) |
| Réductions en montant et en % (C7) | Paiement `REWARD` supprimé par ScanNOrder : client au plein tarif, récompense consommée | **Posées dans le prix des lignes**, au prorata (§9). Plus de paiement `REWARD` |
| Consommation (C1) | D'après `used_rewards` envoyé par le client (vide en caisse) | D'après les lignes : `resolveLineDiscounts` contrôle chaque `reward_id` (client de la commande, programme de l'établissement ; produit offert : produit du programme, une seule ligne ; réduction : plusieurs lignes, promotion gardée) puis `consumeLineRewards` consomme une fois. Récompense utilisée ailleurs ou expirée entre-temps : `409 reward_unavailable` en caisse, statut `reward_unavailable` sur ScanNOrder (avant : `error_003`), détecté avant toute écriture |
| Modification de commande | Rien consommé ni rendu | Une récompense ajoutée est consommée ; une récompense que plus aucune ligne ne porte est rendue (pour une réduction, seulement si des lignes la portaient avant : une ancienne réduction payée en `REWARD` n'est jamais rendue) |
| Réponse du calcul de prix | — | `customer_rewards` : récompenses du client qui peuvent s'appliquer, `applied`, produits offerts et date de fin (pour la suggestion « Ajouter » / « Choisir ») |
| ScanNOrder sur place (C2) | Client saisi remplacé par celui de la réservation, ou par aucun | `resolveOrderCustomer`, au calcul en direct et à la création : réservation en cours sur la table, sinon téléphone saisi. Les clients bloqués restent non contrôlés sur place (`docs/CUSTOMER_BLOCKING.md`) |
| Date de fin (D5, D6) | Aucune | `customer_rewards.expires_at` : 90 jours à l'émission (programme ou avancement manuel), vide pour les récompenses existantes. Exposée par `GET /customers/{id}/loyalty` |
| Récompense remise « non utilisée » au back-office | Restait rattachée à sa commande | Détachée (`used_on_order_id` vidé) |

Conséquence voulue (D5) : dès la sortie, les récompenses accumulées (produits offerts et réductions) s'appliquent en caisse et sur ScanNOrder. La caisse les affiche déjà comme une ligne remisée, sans libellé « Offert (fidélité) » tant qu'elle n'est pas mise à jour.

### Ordre de déploiement

1. Migrations `226_customer_rewards_expires_at` (le code lit la colonne) et `228_orderitems_reward_discount` (le code écrit la colonne).
2. Code.
3. Migration `227_drop_automatically_add_customer_rewards` (l'ancien code lit la colonne).

### Tests

- Unitaires : `orders/rewards_test.go` (prix 0, unité la moins chère et indépendance à l'ordre, promotion, minimum, types de commande, plafond, résumé, priorité, regroupement des lignes) et `orders/rewards_order_level_test.go` (§9).
- Intégration Postgres :
  - `TestPricingLoadsCustomerRewardsServerSide_Postgres` (chargement serveur, liste ignorée, expirée, utilisée, autre établissement, Uber Eats, priorité) ;
  - `TestResolveLineDiscounts_Postgres` (contrôle des lignes) ;
  - `TestRewardConsumption_Postgres` (création, double usage, annulation, modification) ;
  - `TestResolveOrderCustomer_DineIn_Postgres` ;
  - `TestGetRewards_OwnershipEnforced_Postgres` et `TestRewardKeptWhenEditingOrder_Postgres` (mis à jour) ;
  - assertions ajoutées à `TestCustomersRepository_Postgres` (90 jours, détachement) ;
  - `TestOrderLevelRewardOnLines_Postgres` (§9).
- Lancés sur une base locale montée depuis `staging_schema_dump.sql` et les migrations. Les échecs restants (tables `roles` et forfaits absents de cette base, TVA figée d'une commande de plateforme, deux ventilations de ticket du module `receipt`) sont identiques avant et après le lot : vérifiés aussi sur le code d'origine.

### Reste du lot 1

- ~~Rattacher le client de la réservation à la commande créée en caisse (C3).~~ Fait au lot 2 (§10.6).

## 9. Réductions réparties sur les lignes (C7, 2026-11-30, non déployé)

### 9.1 Règle : au prorata, aucun taux privilégié (D12)

Une réduction de fidélité en montant ou en % porte sur toute l'addition. Elle est retirée du prix des unités **au prorata de ce que coûte chaque unité** (prix après promotion, suppléments et options), donc au prorata de chaque taux de TVA.

**Pourquoi pas les lignes à TVA haute d'abord.** Mettre la réduction d'abord sur le vin à 20 % plutôt que sur la pizza à 10 % baisserait la TVA due sans que rien dans la vente ne le justifie :
- en TVA, chaque bien est imposé sur son prix, à son taux ;
- une somme globale se ventile entre les taux par une méthode réaliste et justifiable ;
- le prorata est cette méthode pour une remise sur toute l'addition.

C'est déjà la règle du dépôt pour les remises de caisse (`models.IsDiscountMOP`, CGI art. 267, `fiscal.BuildTaxDetails`, `docs/EXPORT_COMPTABLE_MODES_CLOTURE.md`). Les promotions des plateformes (`internal/webhook/marketplacepromo`, `docs/marketplace-promotions-tva.md`) la suivent aussi. Je n'ai pas trouvé le paragraphe exact du BOFiP sur une remise globale à plusieurs taux : à faire confirmer par l'expert-comptable.

**Calcul** (`orders/rewards.go`, `allocateOrderReward`) :
- montant : la valeur pour une réduction en montant ; pour un pourcentage, le pourcentage de ce que le client paie encore après ses produits offerts. Il est plafonné par `max_discount_value` ;
- répartition au plus grand reste (`helpers.AllocateLargestRemainder`) : exacte au centime ;
- la part d'une unité ne dépasse jamais son prix après promotion : suppléments et options payantes ne sont jamais réduits, et aucun prix ne devient négatif. Ce qu'une unité plafonnée ne peut pas absorber (formule à 0 € avec options, par exemple) va aux autres, au même prorata ;
- une seule réduction par commande, appliquée après les produits offerts. Le minimum de commande se calcule sur ce que le client paie encore ;
- deux unités d'un même produit qui reçoivent une part différente (centime impair) restent sur deux lignes (`generateProductKey`).

### 9.2 Compatibilité Stripe, dans tous les types de commande

La réduction est dans le prix des lignes, donc tout ce qui lit les lignes ou le TTC est cohérent sans changement : TVA de chaque taux, ticket, clôtures fiscales, export comptable, Stripe Checkout (lignes = prix après réduction + options), terminal de paiement (TTC).
- Sur place, à emporter, livraison : même calcul. Les frais de livraison ne sont jamais réduits.
- Plus de paiement `REWARD` : rien à supprimer dans ScanNOrder, rien à encaisser en caisse.
- ScanNOrder (payé par Stripe) : la commande garde au moins 0,50 € (`onlinePaymentMinimum`, montant minimal de paiement Stripe en euros, à revérifier dans la documentation Stripe). Cela vaut pour la réduction et pour un produit offert qui laisserait moins. Une commande à 0 € passerait par le parcours « sans paiement » de Stripe, que le webhook de ScanNOrder ne gère pas. En caisse, une réduction peut couvrir toute la commande.
- Une ligne à 0 € (produit offert, unité entièrement couverte) est admise par Stripe Checkout (prix à 0, documentation « no-cost orders »). À vérifier une fois sur staging avec une vraie session.
- Test : `TestApplyRewards_OrderRewardExactToTheCentAndStripeMatchesTTC` refait les lignes de Stripe Checkout et vérifie qu'elles valent le TTC.

### 9.3 Lignes, consommation, statistiques

- **Lignes.** Chaque ligne qui reçoit une part porte `reward_id` et `reward_discount`, la part en centimes (migration 228). La promotion d'une ligne reste dans `discount_id` : une ligne peut porter une promotion et une réduction de fidélité, jamais un produit offert et une promotion. Pendant la transition (`models.RewardLineInDiscountID`), une ligne sans promotion répète la réduction dans `discount_id` pour les caisses qui ne lisent pas `reward_id`.
- **Consommation.** Une seule fois, quel que soit le nombre de lignes. Une réduction déjà portée par les lignes d'une commande modifiée y est réappliquée, répartie de nouveau sur les lignes du moment. Rendue quand plus aucune ligne ne la porte.
- **Statistiques des promotions.** `discount_redemptions` compte la promotion sans la part fidélité (prix de catalogue − prix − `reward_discount`).

### 9.4 Côté caisse (Flutter) — fait sur `staging` (§10.7)

- **Renvoyer `reward_discount`** reçu du calcul de prix à la création et à la modification. Sans lui, `reward_discount` vaut 0 : TVA, total et consommation restent justes, mais la part fidélité d'une ligne en promotion compte dans la promotion (statistiques seulement).
- **Fusion des lignes du panier.** Vérifier que deux lignes du même produit et de la même récompense, à des prix différents, ne fusionnent pas (`cart_merge_mixin.dart` compare `rewardId`, pas le prix).
- **Libellé** « Réduction fidélité » sur les lignes concernées.
- **Ancienne version de caisse** (sans `reward_id`) : la réduction n'est rattachée que par les lignes sans promotion (`discount_id` répété). Si toutes les lignes étaient en promotion, elle ne serait pas consommée.

## 10. Lots 2 et 3 : fiche client, parcours, annonce (2026-11-30, non déployé)

API sur `staging` (en attente des migrations), back-office, caisse et ScanNOrder poussés sur leur branche `staging`.

### 10.1 Récompense autonome (migration 229)

Une récompense ne dépend plus de son programme (C4) :
- elle porte sa propre configuration, **figée à l'émission** : type, valeur, minimum (`min_order_value`), plafond (`max_discount_value`), date de fin et produits offerts (`customer_reward_products`). Modifier ou supprimer un programme ne change pas les récompenses déjà émises ;
- l'établissement est sur la récompense (`merchant_id`). Le code lit partout `COALESCE(cr.merchant_id, programme)` : une récompense émise par l'ancien code pendant le déploiement reste trouvée ;
- `source` : `program` (programme ou parcours) ou `manual` (offerte depuis la fiche client, sans programme), avec `created_by_user_id` et `note` (motif) ;
- suppression logique : `revoked_at` / `revoked_by`. Une récompense supprimée n'est plus proposée mais reste dans l'historique ;
- `journey_step` : étape du parcours qui l'a émise.

Code : `customers/loyalty_rewards.go` (`issueReward`, `issueProgramRewards`), lecture au calcul du prix dans `orders/repository.go` (`rewardSelectSQL`, `GetRewards`).

### 10.2 Depuis la fiche client (D2, D8)

| Route | Effet |
|---|---|
| `GET /customers/{id}/loyalty` | Progression par programme (parcours : étape visée, son libellé, commandes restantes) et **toutes** les récompenses avec `status` (`available`, `used`, `expired`, `revoked`), origine, motif, produits, dates |
| `POST /customers/{id}/rewards` | Offre une récompense : `free_product` (`product_ids`), `fixed_discount` (centimes), `percent_discount` ; `validity_days` (90 par défaut, 0 = sans date de fin), `min_order_value`, `max_discount_value`, `order_types`, `note`. `422 customer_not_reachable` pour une fiche sans téléphone ni e-mail (le client ne pourrait pas être reconnu sur ScanNOrder) |
| `DELETE /customers/{id}/rewards/{reward_id}` | Supprime une récompense non utilisée ; `409 reward_not_revocable` sinon |
| `PATCH /customers/{id}/loyalty/{program_id}` | Inchangé (avancer la fidélité) ; émet maintenant les récompenses du parcours franchies et les trace dans l'audit |

Ouvertes à tout le personnel (D8), sans permission dédiée ; chaque création, suppression et avancement est écrit dans `audit_logs`.

### 10.3 Garder pour plus tard

`customer.excluded_reward_ids` dans la requête de calcul du prix et de création : ces récompenses ne sont ni appliquées ni consommées par la commande. La caisse et ScanNOrder les envoient quand le client clique « Garder pour plus tard ».

### 10.4 Parcours de récompenses

Programme de type `journey` : des étapes ordonnées (`customer_loyalty_program_steps`), chacune avec un libellé (« Entrée offerte »), un nombre de commandes **depuis l'étape précédente**, sa récompense (les trois types), sa validité, son minimum, son plafond et ses produits.
- `journey_end` : `loop` (le parcours recommence après la dernière étape) ou `stop`.
- La progression compte les commandes (`current_value`, +1 par commande close, comme `orders_count`). Chaque palier franchi émet la récompense de son étape (`models.JourneyStepsReached`), à la clôture ou à l'avancement manuel ; un avancement de plusieurs commandes d'un coup émet toutes les étapes franchies.
- Au plus 10 étapes (`journeyMaxSteps`, contrôlé par `validateJourneyPayload` ; même limite dans le back-office).

Exemple « merci, la prochaine fois entrée offerte, puis dessert, puis −10 % » : trois étapes à 1 commande chacune, en boucle.

### 10.5 Annonce « la prochaine fois »

`next_rewards` dans la réponse du calcul du prix, pour un client reconnu, hors plateformes : pour chaque programme qui compte cette commande, ce qu'elle fera gagner **une fois close** (`earned`, `label`, `validity_days`), ou ce qu'il restera ensuite (`remaining`, en commandes ou en centimes). Même incrément que la clôture (`computeNextRewards`) ; les programmes au nombre de produits ne sont pas annoncés.
- ScanNOrder : mémorisée au paiement, affichée sur la page de suivi (masquée si la commande est annulée).
- Caisse : imprimée en pied de facture pour la commande ouverte, d'après son dernier calcul de prix.
- Pas encore d'annonce par SMS ni e-mail (lot 4, consentement D10).

### 10.6 Client de la réservation en caisse (C3)

Quand une commande est créée en caisse sur la table d'une réservation en cours (crochet d'installation automatique), le client de la réservation y est rattaché si elle n'en a pas (`bookings.AttachBookingCustomerToOrder`) : la commande compte pour sa fidélité et ses récompenses s'appliquent.

Élargi par le lot B réservation (2026-12-11, `docs/reservation-client-commande.md`) : le crochet (`AttachOrderToBooking`) prend aussi une réservation déjà installée à la main (`seated` sans commande), joue quand la commande change de table, et donne à défaut le client d'une entrée de liste d'attente installée sur la table. `GET /locations` renvoie `current_booking` (avec le client) : la caisse pose ce client dès l'ouverture de la commande, ses récompenses sont donc calculées dès le premier article.

### 10.7 Ce que voient les équipes et les clients

**Créer un cycle** : back-office, **Clients › Fidélité** (`/customers/loyalty-programs`), « Nouveau programme », type **Parcours de récompenses**, onglet **Étapes**. L'onglet Promotions de « Promotions et disponibilités » ne gère que les promotions : il affiche un encart qui renvoie vers la fidélité.

| Où | Quoi |
|---|---|
| Back-office, fiche client | Progression (parcours : étape et commandes restantes), récompenses avec statut, « Offrir une récompense », suppression avec confirmation |
| Caisse, fiche client | Bouton « Fidélité » à côté de « Compte » : même contenu, plus « +1 » pour avancer un programme |
| Caisse, panier | Bandeau des récompenses du client : « Appliquée », « Ajouter » (produit offert absent du panier), « Garder » / « Utiliser » ; lignes « Offert (fidélité) », « Réduction fidélité », « Promo + fidélité » ; `reward_discount` renvoyé à l'API, lignes de parts différentes jamais fusionnées |
| ScanNOrder, paiement (sur place, à emporter) | Carte « Vos récompenses » : appliquée, « Choisir » un produit offert, « Garder pour plus tard » ; statut `reward_unavailable` à la création → message et nouveau calcul du prix |
| ScanNOrder, suivi | « À votre prochaine visite : dessert offert » |

### 10.8 Ordre de déploiement (toutes les applications)

1. Migrations `226`, `228` et `229` (le nouveau code lit et écrit leurs colonnes).
2. API.
3. Back-office, caisse et ScanNOrder, dans n'importe quel ordre : l'API sert aussi les anciennes versions (`models.RewardLineInDiscountID`).
4. Migration `227` (suppression de `automatically_add_customer_rewards`), une fois l'ancienne API arrêtée partout.

Après mise à jour de toutes les caisses : `RewardLineInDiscountID = false`.

### 10.9 Tests

- API, unitaires : `TestJourneyStepsReached`, `TestJourneyNextStep`, `TestComputeNextRewards`, et ceux des §8 et §9.
- API, intégration Postgres : `TestManualRewardsAndJourneys_Postgres` (création, motif, suppression, historique, parcours en boucle et arrêté, avancement manuel), `TestAttachBookingCustomerToOrder_Postgres`, cas `excluded_reward_ids` et récompense manuelle ajoutés à `TestPricingLoadsCustomerRewardsServerSide_Postgres`.
- Back-office : `journeySteps.test.ts`. Caisse : `cart_merge_reward_test.dart` (parts), `customer_loyalty_dto_test.dart` (libellés, payload, pricing, progression). ScanNOrder : `loyalty.test.ts`, `normalize.pricing.test.ts` (part fidélité séparée de la promotion).

### 10.10 Reste à faire

- ~~Lot 4 : rappels avant expiration aux clients consentants (D10), statistiques des programmes.~~ Fait (§11). Avantages permanents (statuts) : non commencés.
- ~~Annonce « la prochaine fois » par SMS ou e-mail.~~ Fait (§11), à l'émission de la récompense.
- Vérifier sur staging une vraie session Stripe Checkout avec une ligne à 0 € (§9.2).
- `RewardLineInDiscountID = false` après mise à jour des caisses.

## 11. Lot 4 : messages aux clients et statistiques (2026-11-30, non déployé)

Sans les avantages permanents (statuts), laissés de côté.

### 11.1 Messages de fidélité (module `loyaltymessages`, migration 231)

Deux messages, envoyés par la tâche `RunLoyaltyMessages` (toutes les 15 minutes) :

| Message | Quand | Texte (SMS) |
|---|---|---|
| **Annonce** | Une récompense vient d'être émise (programme, parcours ou cadeau de l'équipe), depuis moins de 48 h | « Bistro Martin : merci ! A votre prochaine visite : Dessert offert (jusqu'au 28/01). » |
| **Rappel** | Une récompense non utilisée finit dans `reminder_days_before` jours (7 par défaut, 1 à 30), émise depuis plus de 48 h | « Bistro Martin : votre récompense arrive à sa fin : Dessert offert (jusqu'au 28/01). A bientot ! » |

L'e-mail (`loyalty_message.html`) reprend le même contenu aux couleurs de l'établissement, avec le lien « Ne plus recevoir ces messages ».

**Réglages par établissement** (`merchant_loyalty_settings`, back-office : Clients › Fidélité › Messages). **Tout est coupé par défaut** :
- `announcement_enabled`, `reminder_enabled`, `reminder_days_before` ;
- `sms_enabled` : **le paramètre d'envoi par SMS** demandé. Il n'existait pas pour la fidélité : seul `merchant_marketing_settings.sms_enabled` existe, réglage général des SMS de l'établissement, **vrai par défaut**. Un SMS de fidélité exige les deux : le réglage de la fidélité, coupé par défaut parce que l'établissement paie chaque SMS, et les SMS de l'établissement. Sans l'un des deux, ou sans mobile valide (pas de fixe), le message part par e-mail.
- `GET /customers/loyalty-settings` (tous), `PUT` et `POST /customers/loyalty-settings/test` (e-mail de test à l'utilisateur connecté) avec la permission `customers.manage`.

**Règles d'envoi** :
- **Clients consentants seulement** (`advertising_consent`, D10), y compris pour l'annonce : elle invite à revenir, c'est de la prospection. Jamais une fiche Uber Eats ou Deliveroo, jamais une fiche dont l'e-mail est celui d'un membre de l'équipe (comme pour les demandes d'avis). Établissement suspendu ou résilié : rien.
- **Un message par client** et par passage, qui regroupe ses récompenses dues. Un lot plein garde le dernier client pour le passage suivant, pour ne pas lui envoyer deux messages.
- **Plage d'envoi** : du lundi au samedi, de 9 h à 20 h, heure de l'établissement (règle des opérateurs pour le SMS commercial ; jours fériés non gérés). Hors plage, la récompense attend.
- **Plafond** : pas de rappel si un message de fidélité est parti chez ce client depuis moins de 7 jours (forme proposée de P6 dans `campagnes-marketing.md`). Le rappel attend alors, tant que la récompense n'est pas finie. L'annonce n'a pas de plafond : elle suit une commande du client.
- **Jamais deux fois** : la ligne `loyalty_messages` et le marquage `announced_at` / `reminded_at` sont écrits dans une transaction, avant l'envoi. Un envoi en échec n'est pas retenté. Un client non consentant ou sans contact est marqué (`skipped_*`) et n'est plus relu.
- **SMS** : **sans lien** (décision d'Ilies, 2026-11-30), texte en GSM-7 (accents hors alphabet GSM remplacés, emojis retirés), donc un seul segment de 160 caractères dans le cas courant. Envoyé par `merchantsms.SendTransactional` (type `transactional`, expéditeur de l'établissement, compté dans `merchant_sms_monthly`). Les SMS ne demandent pas l'adresse ScanNOrder : sans `SCANNORDER_BASE_URL`, les messages partent par SMS seulement.
- **Lien « Stop » des e-mails** (`/stop/{jeton}` sur ScanNOrder, page `LoyaltyOptOutPage`) : jeton aléatoire de 16 octets. Il retire `advertising_consent` de la fiche du client **chez cet établissement seulement** ; « Annuler » le rend. Routes publiques `GET/POST /scannorder/loyalty-messages/{token}[/opt-out|/opt-in]`, 30 requêtes par minute et par visiteur.
- **Désinscription d'un client qui ne reçoit que des SMS** : pas de moyen dans le message. Le restaurant décoche son accord sur sa fiche (caisse ou back-office), ou le client le refuse à sa prochaine commande en ligne. Le SMS commercial demande en principe un moyen gratuit de s'opposer dans chaque message (mention STOP) : à valider juridiquement (Q7 de `campagnes-marketing.md`).

**Pourquoi pas le mot-clé STOP** : avec le type `marketing`, Brevo ajoute la mention STOP et met le numéro sur liste noire **pour tout le compte**, partagé par tous les établissements. Un STOP chez un restaurant couperait ses SMS chez tous les autres, et peut-être les SMS de service (§6.1 de `campagnes-marketing.md`). À revoir avec le sous-compte Brevo marketing (P11) et la validation juridique (Q7).

### 11.2 Statistiques (`GET /customers/loyalty-stats?from=&to=`)

Période de 1 à 366 jours (dates incluses, heure de Paris), 90 derniers jours par défaut. Back-office : Clients › Fidélité › Statistiques (30 jours, 90 jours, 12 mois).
- **Émises, utilisées, expirées, supprimées** sur la période ; **disponibles** aujourd'hui ; **taux d'utilisation** = utilisées / émises.
- **Coût offert** : lignes des commandes closes de la période qui portent une récompense. Produit offert : son prix de base (`base_price`) ; réduction : sa part (`reward_discount`). Une commande annulée ne compte pas. Les lignes enregistrées avant la migration 228 ou par une caisse qui ne renvoie pas `reward_discount` comptent pour leur écart de prix complet.
- **Retour à 30 et 60 jours** : parmi les récompenses émises sur la période depuis au moins 30 (60) jours, la part dont le client a passé une nouvelle commande close dans ce délai.
- **Messages** : annonces et rappels envoyés, par canal, écartés (non consentants, sans contact), en échec.
- **Par programme**, les cadeaux de l'équipe à part (« Offertes par l'équipe »), un programme supprimé gardant ses chiffres (« Programme supprimé »).

### 11.3 Ordre de déploiement

1. Migration `231_loyalty_messages` (en plus de 226, 228, 229, 230 si elles ne sont pas passées). Sans elle, seuls la tâche (erreur journalisée à chaque passage) et les réglages échouent ; commandes et statistiques fonctionnent.
2. API, puis ScanNOrder (page `/stop`) avant d'activer un établissement : un lien « Stop » doit fonctionner dès le premier message.
3. Back-office. Activer établissement par établissement.

### 11.4 Tests

- Unitaires : `loyaltymessages/service_test.go` (plage d'envoi, libellés, SMS en GSM-7 sans lien et en un segment, SMS sans adresse ScanNOrder, mobile ou fixe, regroupement, choix du canal, consentement, plateformes, e-mail de l'équipe, plafond, dimanche, échec non retenté, réglages, désinscription et annulation), `customers/loyalty_stats_test.go` (période, ordre des programmes), `mailer` (gabarit rendu).
- Intégration Postgres : `TestLoyaltyMessages_Postgres` (sélection des annonces et des rappels, produits offerts, libellé d'étape, passage complet, plafond puis rappel, marquage, lien « Stop »), `TestLoyaltyStats_Postgres` (compteurs, coût offert hors commande annulée, retour à 30 et 60 jours, programmes, messages).
- Back-office : `loyaltyService.test.ts`. ScanNOrder : `LoyaltyOptOutPage.test.tsx`, `server/app.test.mjs` (`/stop` en noindex, robots.txt).

### 11.5 `RewardLineInDiscountID` : retiré (2026-11-30)

**Ce qu'il faisait.** Interrupteur de transition (`internal/models/reward_compat.go`). Tant qu'il valait `true`, l'API recopiait l'identifiant de récompense dans `discount_id` d'une ligne de récompense sans promotion, dans ses réponses seulement (calcul du prix : `markFreeProductUnit`, `markOrderRewardShare` ; lecture des commandes : `lineDiscountID`), jamais en base. Il servait aux caisses antérieures au champ `rewardId` (build 141, version 1.7.6+141, commit `a0f128e` du 26/10/2026), qui s'appuyaient sur `discount_id` pour ne pas fusionner la ligne offerte avec une ligne payée du même produit et pour la renvoyer telle quelle en réenregistrant une commande.

**Retrait.** Décidé par Ilies le 2026-11-30 : toutes les caisses en service ont le build 141 ou plus. Constante supprimée avec ses branches : une ligne de récompense ne porte plus que `reward_id` (et `reward_discount` pour une réduction), `discount_id` ne désigne plus qu'une promotion, dans le calcul du prix comme à la lecture des commandes. Le cas 3 de `resolveLineDiscounts` (identifiant de récompense reçu dans `discount_id`) reste comme filet pour une très ancienne caisse.

**Si une caisse de build inférieur à 141 réapparaît**, elle peut fusionner la ligne offerte avec une ligne payée du même produit, et, en réenregistrant une commande, renvoyer la ligne à 0 € sans identifiant : la récompense serait rendue alors que le produit a été offert. À repérer avec :

```sql
SELECT merchant_id, app_version, version_code, MAX(last_used) AS dernier_usage
FROM users_devices
WHERE last_used > now() - INTERVAL '30 days'
  AND version_code IS NOT NULL AND version_code < 141
GROUP BY 1, 2, 3
ORDER BY dernier_usage DESC;
```

La caisse (`displayDiscountName`) et ScanNOrder (`normalizePricingResponse`) lisent `reward_id` : leur traitement de l'identifiant répété dans `discount_id` est devenu sans objet, sans effet de bord.

## 12. Fidélité sur la carte ScanNOrder (2026-12-09, non déployé)

Demande d'Ilies : montrer le programme sur la carte du restaurant, et la progression du client déjà connu.

### 12.1 Ce que voit le visiteur

Un encart « Fidélité » au-dessus des « Offres du moment » (masqué pendant une recherche), une carte par programme actif qui compte le type de commande choisi :
- **règles** : « Toutes les 5 commandes → Tiramisu offert », « Tous les 50,00 € de commandes → 5,00 € offerts », « Tous les 10 achats (Café, Thé) → … » ; pour un parcours, une ligne par étape avec la commande cumulée (« Après votre 1re commande → Entrée offerte », « Après votre 3e commande → –10 % ») et « Puis le parcours recommence » ;
- **mentions** : minimum de commande de la récompense, « Puis le parcours recommence » pour un parcours en boucle. Aucune mention du téléphone (ne pas suggérer d'essayer d'autres numéros).

**Client reconnu** : il n'existe pas encore de compte client ScanNOrder (`wello-resto-scannorder/docs/comptes-client.md`). « Reconnu » veut dire que l'appareil a mémorisé un téléphone après une commande (`customerProfile`). Le front envoie ce numéro, l'encart ajoute alors « Bonjour Sarah, voici où vous en êtes. », une barre de progression par programme (« 2 / 5 commandes · Encore 3 commandes avant : Tiramisu offert », « Étape 2 sur 3 »), les étapes d'un parcours déjà reçues dans le tour en cours cochées et grisées, et les récompenses qui l'attendent avec leur date de fin (3 au plus, puis « et N autres », « Appliquée automatiquement »). Le prénom vient de l'appareil, jamais de l'API.

**Badge sur les produits** (client reconnu, récompense « produit offert » disponible) : « Offert » sur le produit, « Offert au choix » quand la récompense laisse le choix entre plusieurs produits, « Offert au paiement » une fois l'un d'eux au panier (les autres choix perdent leur badge : un seul produit offert par récompense). Le type de commande de la récompense est respecté. Le prix de la carte ne change pas : c'est le paiement qui choisit l'unité offerte (la moins chère) et vérifie le minimum de commande ; le prix du panier sur la carte n'envoie d'ailleurs pas le client.

### 12.2 API

- `GET /scannorder/{slug}/menu` et `GET /scannorder/{slug}/loyalty_programs` : chaque programme porte maintenant ses règles (`type`, `target_value`, `target_order_types`, `target_products`, `reward` avec produits offerts, minimum, plafond, `steps` d'un parcours, `loop`). Seuls les programmes `enabled` **et `available`** (« Actif » au back-office) sont montrés. Champs ajoutés, rien de retiré : un ancien front les ignore.
- `POST /scannorder/{slug}/loyalty/progress` `{ "tel": "+336…" }` → `{ recognized, programs: [{ program_id, done, target, next_step, completed }], rewards: [{ reward_id, reward_type, reward_value, product_ids, expires_at, order_types }] }`. Numéro inconnu de l'établissement : `recognized: false` et rien d'autre. POST pour que le numéro ne passe ni dans l'URL ni dans les journaux d'accès ; limite du groupe « calculs » de ScanNOrder.
- Progression : `done = current_value mod target_value` (la progression est cumulée, une récompense tombe à chaque multiple) ; parcours par `models.JourneyNextStep`.

### 12.3 Limite acceptée

Comme le calcul du prix depuis le lot 1 (D9), quiconque connaît le numéro d'un client peut voir sa progression et ses récompenses chez ce restaurant. Aucun nom, e-mail ni historique de commande n'est renvoyé. Les comptes client (connexion par code) lèveront cette limite.

### 12.4 Tests

- API : `TestLoyaltyProgress` (unitaire : commandes, montant, parcours en boucle et terminé), `TestLoyaltyShowcase_Postgres` (programmes par type de commande, produits, étapes, programme inactif caché, numéro inconnu, progression, récompense disponible et utilisée).
- ScanNOrder : `loyaltyPrograms.test.ts` (normalisation, règles, progression), `LoyaltyShowcase.test.tsx` (visiteur, client reconnu, numéro inconnu).

