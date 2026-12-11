# Tests du cycle de vie d'une commande

Tests d'intégration :
[internal/modules/order_life_cycle/lifecycle_scenarios_postgres_integration_test.go](../internal/modules/order_life_cycle/lifecycle_scenarios_postgres_integration_test.go)
(`TestOrderLifecycleScenarios`, 66 scénarios S01 à S66).

Origine : erreur de production du 2026-12-01 sur `POST /orders/45539/update`
(`fk_discount_redemptions_order_item_id`, SQLSTATE 23503). Le but est de
couvrir tout le cycle de vie d'une commande et toutes ses interactions, puis de
lister ce qu'il faut corriger. **Aucun correctif n'est appliqué à ce stade** :
les tests en échec décrivent le comportement attendu.

## Lancer les tests

```bash
DB_DIALECT=postgres POSTGRES_URL="$RENDER_STAGING_DATABASE_URL" \
  go test -tags postgres_integration ./internal/modules/order_life_cycle/ \
  -run TestOrderLifecycleScenarios -count=1 -v
```

Durée : environ 2 min 30 sur staging. Les tests créent deux établissements de
test (siret `siret-olc-scen` et `siret-olc-scnb`), puis les suppriment avec
toutes leurs données à la fin, ou au début du lancement suivant si un lancement
a été interrompu. Vérifié après exécution : aucun établissement, aucune
commande, aucun paiement ni aucun ticket orphelin ne reste.

## Décisions

- **Tests au niveau du service**, pas du repository : ils passent par les
  mêmes fonctions que les routes de la caisse (`PrepareCreateOrder`,
  `PrepareUpdateOrder`, `AddPayment`, `SetDelivered`, `ReopenClosedOrder`,
  `SetOrderDeleted`, `DenyOrder`, `ProcessRefund`…). Les dépendances sont
  réelles : lecture des commandes (`orders.OrdersService`), journal d'audit,
  tickets fiscaux, clients et fidélité, réservations. Les plateformes (Uber
  Eats, Deliveroo), Stripe, Redis et le stock ne sont pas branchés, car les
  scénarios ne portent que sur des commandes Wello Resto.
- **Base staging** : il n'y a pas de Postgres local (Docker absent). Les tests
  n'écrivent que dans leurs propres établissements de test.
- **Une assertion décrit le comportement attendu.** Un échec signale donc une
  anomalie du code. Deux scénarios (S25, S40) font exception : ils sont
  marqués « comportement actuel » et figent un comportement discutable en
  attendant une décision.
- **S26** (paiement sur compte client) est sauté sur staging : la colonne
  `customer_account_settings.reminders_disabled` (migration 221, rangée dans
  `migrations/done/`) n'existe pas dans cette base.
- **S49** simule le second appui d'un double appui concurrent : il appelle
  directement `SetDeliveredLocal` sur une commande déjà close, avec une date de
  clôture ramenée à la veille pour que le changement soit visible.
- **S63** : si le service panique, le test annule le contexte pour libérer la
  transaction restée ouverte (`dbutils.RunInTx` ne fait pas de rollback sur
  panique).

## Catalogue et résultats (exécution du 2026-12-01 sur staging)

46 réussis, 19 en échec, 1 sauté.

| # | Scénario | Résultat |
|---|---|---|
| S01 | Création caisse sur place complète (client, table, supplément, sans, commentaires) | ❌ A15 |
| S02 | Produit en rupture : refusée, rien d'écrit | ✅ |
| S03 | Sans appareil : refusée | ❌ A14 |
| S04 | Caisse fermée : refusée | ✅ |
| S05 | Commande à 0 € payée d'emblée | ✅ |
| S06 | Paiement saisi à la création | ✅ |
| S07 | Paiement à la création refusé : pas de commande fantôme | ❌ A6 |
| S08 | Récompense déjà utilisée : refusée sans commande | ✅ |
| S09 | Numérotation (+1, retour à 1 après 99) | ✅ |
| S10 | Remise produit : liaison `discount_redemptions` écrite | ✅ |
| S11 | Remise sur une ligne de quantité 2 | ❌ A13 |
| S12 | Prix remisé modifié : liaison mise à jour | ✅ |
| S13 | Remise retirée d'une ligne conservée | ✅ |
| S14 | Suppression d'une ligne remisée (cas 45539) | ❌ A2 |
| S15 | Remplacement de toutes les lignes dont une remisée | ❌ A2 |
| S16 | Remise inconnue ignorée, remise historique convertie | ✅ |
| S17 | Annulation d'une commande remisée | ✅ |
| S18 | Produit offert : consommé, rendu, reconsommé | ✅ |
| S19 | Annulation : récompense rendue | ✅ |
| S20 | Refus : récompense rendue | ✅ |
| S21 | Clôture : récompense gardée, statistiques client +1 | ✅ |
| S22 | Réouverture + reclôture : rien de compté en double | ✅ |
| S23 | Réouverture + annulation : fidélité retirée | ❌ A11 |
| S24 | Client existant rattaché sans doublon | ✅ |
| S25 | Modification sans client (comportement actuel : client retiré) | ✅ D1 |
| S26 | Paiement sur compte client | ⏭ migration 221 absente de staging |
| S27 | Réservation : installée, client rattaché, terminée à la clôture | ✅ |
| S28 | Annulation de la commande d'une réservation installée | ❌ A12 |
| S29 | Réservation hors créneau ou sur une autre table : non installée | ✅ |
| S30 | Le client de la réservation n'écrase pas celui de la commande | ✅ |
| S31 | Paiements partiels, solde, sur-paiement refusé | ✅ |
| S32 | Titre-restaurant | ✅ |
| S33 | Annulation d'un paiement (journal) | ✅ |
| S34 | Annulation d'un paiement d'une commande close : refusée | ✅ |
| S35 | Paiement plateforme non annulable | ✅ |
| S36 | Paiement de vente négatif ou nul | ❌ A3 |
| S37 | Paiement sur une commande close : rien d'écrit | ✅ |
| S38 | Modification sans changement de prix d'une commande soldée | ❌ A8 |
| S39 | Prix augmenté après paiement : clôture refusée puis acceptée | ✅ |
| S40 | Prix baissé sous le montant payé (comportement actuel) | ✅ D2 |
| S41 | Production terminée, prête, servie (à emporter) | ✅ |
| S42 | Retour en production : motif contrôlé | ✅ |
| S43 | Modification après service : même quantité / quantité augmentée | ✅ |
| S44 | Quantité réduite sous la quantité servie | ❌ A9 |
| S45 | Départ en livraison d'une commande caisse | ❌ A10 |
| S46 | Clôture non soldée : refusée | ✅ |
| S47 | Clôture soldée : ticket, journal, commande servie | ✅ |
| S48 | Double clôture séquentielle : un seul ticket | ✅ |
| S49 | Clôture rejouée sous verrou (double appui concurrent) | ❌ A5 |
| S50 | Actions sur une commande close : ignorées ou refusées | ✅ |
| S51 | Réouverture, modification, reclôture : avoir + nouveau ticket | ✅ |
| S52 | Réouverture + reclôture sans changement : pas de ticket | ✅ |
| S53 | Réouverture refusée : registre fermé | ✅ |
| S54 | Annulation d'une commande payée | ✅ |
| S55 | Refus d'une commande payée | ✅ |
| S56 | Annulation d'une commande close : sans effet | ✅ |
| S57 | Annulation refusée : registre fermé | ✅ |
| S58 | Remboursement partiel : paiement négatif + avoir | ✅ |
| S59 | Remboursement supérieur au ticket : refusé | ✅ |
| S60 | Remboursements cumulés supérieurs au ticket | ❌ A4 |
| S61 | Remboursement sans ticket : refusé | ✅ |
| S62 | Paiement par un autre établissement | ❌ A1 |
| S63 | Modification par un autre établissement | ❌ A7 |
| S64 | Production, service, livraison par un autre établissement | ❌ A1 |
| S65 | Lecture des paiements par un autre établissement | ❌ A1 |
| S66 | Annulation, réouverture, remboursement par un autre établissement | ❌ A1 (remboursement ; annulation et réouverture sont bien refusées) |

## Anomalies

| # | Gravité | Anomalie | Scénarios | Correctif proposé |
|---|---|---|---|---|
| A1 | Critique | **Pas de cloisonnement par établissement** sur plusieurs routes `/orders/{order_id}/…`. Un utilisateur connecté d'un autre établissement peut encaisser sur la commande (et la marquer payée), la rembourser (l'avoir part dans sa propre chaîne de tickets), lire ses paiements, changer le statut de production, la marquer servie ou la mettre en livraison. Les `order_id` sont des entiers qui se suivent. Cause : `OrderStillOpen`, `addPaymentAndReturnID`, `GetPaymentsForOrder`, `GetSaleReceiptByOrderID`, `UpdateProductionStatus`, l'`UPDATE orderitems` de `SetDistributedProducts` et `MarkOrderAsDeliveryStarted` ne filtrent que sur `order_id`. L'annulation, le refus et la réouverture sont protégés (contrôle dans `fiscal`). | S62, S64, S65, S66 | Contrôle d'appartenance en tête de chaque opération : `OrderStillOpen(ctx, merchantID, orderID)` renvoie `ErrNotFound` pour une commande d'un autre établissement. Ajouter `AND merchant_id = ?` aux requêtes citées. |
| A2 | Critique (prod) | **Retirer une ligne remisée d'une commande échoue** en 500 (commande 45539). `deleteRemovedOrderItems` nettoie `extra`, `without`, `order_item_configuration`, `session_orderitem` et `order_comments`, mais pas `discount_redemptions`, qui référence la ligne par une clé étrangère (migration 118). | S14, S15 | Ajouter `DELETE FROM discount_redemptions WHERE order_item_id IN (…) AND scope = 'PRODUCT_LINE'` en tête de la liste des tables nettoyées ([repository.go:2323](../internal/modules/order_life_cycle/repository.go#L2323)). |
| A3 | Critique | **Un paiement de vente négatif ou nul est accepté** (`POST /orders/{id}/payments/create`). Un montant négatif est un remboursement déguisé : ni avoir, ni droit `POSRefund`, ni contrôle du ticket d'origine. Un montant nul ajoute une ligne vide à la chaîne des paiements. | S36 | Refuser `amount <= 0` pour une opération `SALE` dans `AddPayment` (service) et dans `addPaymentAndReturnID` (repository). |
| A4 | Critique | **Remboursements cumulés sans plafond** : chaque remboursement n'est comparé qu'au total du ticket de vente, jamais à ce qui a déjà été remboursé. Deux remboursements de 8 € passent sur une vente de 10 €. | S60 | Comparer au reste du ticket, c'est-à-dire la vente moins les avoirs suivants (`head.Remaining` de `GetReceiptChainHead`), sous le verrou de la chaîne. |
| A5 | Majeur | **Une clôture rejouée sur une commande close la réécrit** : `setDeliveredLocal` verrouille la ligne mais ne vérifie pas l'état. Lors d'un double appui concurrent, les deux requêtes passent `OrderStillOpen`. La seconde redate `delivered_on`, donc la vente peut changer de jour fiscal (d'un jour sur l'autre près de minuit), et elle relance la déduction de stock. Le ticket n'est pas doublé (comparaison de vente). | S49 | Dans `setDeliveredLocal`, sous le `FOR UPDATE`, renvoyer « déjà close » si `state <> 'OPEN'`. `DeliverOrder` s'arrête alors sans ticket, sans stock et sans notification. |
| A6 | Majeur | **Création caisse non transactionnelle** : seules les commandes de plateforme sont créées dans une transaction. Si une étape échoue après l'insertion de la commande (paiement refusé, gel de la TVA…), la caisse reçoit une erreur alors que la commande et ses lignes restent en base. | S07 | Créer toute commande dans `RunInTx` (comme les commandes de plateforme, avec `WithSavepoints` pour les étapes tolérantes). |
| A7 | Majeur | **`UpdateOrder` panique** quand la commande n'est pas lisible : `oldOrders.Orders[0]` sur une réponse vide ou nulle, et l'erreur de lecture est ignorée. C'est ce qui arrive avec une commande d'un autre établissement (c'est la panique qui l'empêche par hasard d'être modifiée). La transaction reste ouverte jusqu'à la fin de la requête, car `RunInTx` ne fait pas de rollback sur panique. | S63 | Contrôler l'erreur et la longueur, renvoyer `ErrNotFound`. Rollback sur panique dans `RunInTx` (`defer`). |
| A8 | Majeur | **Toute modification repasse la commande en « non payée »** : `updateOrderBase` force `isPaid = FALSE`, même quand la commande reste soldée. La caisse affiche à encaisser une commande déjà payée. La clôture reste possible, car elle recompte les paiements. | S38 | Recalculer `isPaid` à partir des paiements actifs (`price <= somme`) à la fin de `UpdateOrder`, comme le fait `addPaymentAndReturnID`. |
| A9 | Majeur | **Quantité réduite sous la quantité servie** : la ligne garde `distributed_quantity = 3` pour `quantity = 2`. La production affiche −1 unité à préparer et la ligne repasse en `CREATION` alors qu'elle est entièrement servie. | S44 | Dans l'upsert de ligne : `distributed_quantity = LEAST(distributed_quantity, EXCLUDED.quantity)` (de même pour `ready_for_distribution_quantity`), et la ligne reste servie si `distributed_quantity >= quantité`. |
| A10 | Majeur | **Départ en livraison d'une commande caisse en 500** : `MarkOrderAsDeliveryStarted` lit `brand_order_id` (NULL pour Wello Resto) dans une `string`. La commande est pourtant déjà passée `EN_ROUTE_TO_DROPOFF`, car la mise à jour a lieu avant la lecture, hors transaction. Ce point était déjà relevé dans `postgres_integration_test.go`, mais pas corrigé. | S45 | Lire `brand` et `brand_order_id` en `sql.NullString`. |
| A11 | Majeur | **Fidélité jamais retirée** : une commande close puis rouverte et annulée garde sa progression de fidélité. Si elle a fait franchir un palier, la récompense émise reste aussi. Les statistiques client, elles, sont bien retirées. | S23 | À décider : retirer la ligne `customer_loyalty_progress_order` et décrémenter la progression à l'annulation. Que faire d'une récompense déjà émise (la révoquer si elle n'a pas été utilisée ?) |
| A12 | Moyen | **Réservation laissée « seated » sans commande** : l'annulation détache la commande (`ClearBookings`) sans toucher au statut. Sans nouvelle commande sur la table, la réservation ne sera jamais terminée automatiquement. Depuis le lot B réservation (2026-12-11, `docs/reservation-client-commande.md`), une nouvelle commande sur la table la reprend (`AttachOrderToBooking` prend aussi une réservation installée sans commande) ; S28 le vérifie. | S28 | À décider : terminer ou remettre en `confirmed` une réservation installée restée sans commande. |
| A13 | Moyen (à confirmer) | **Montant de remise compté pour une seule unité** : `amount_applied_cents = base_price - price` (prix unitaire), sans multiplier par la quantité. Le rapport des remises (analytics) sous-évalue les remises des lignes de quantité supérieure à 1. La reprise historique (migration 119) applique la même formule. | S11 | Multiplier par la quantité (écriture en direct et reprise des lignes existantes), après avoir confirmé la sémantique de `discounted_quantity`. |
| A14 | Mineur | **Fiche client créée alors que la commande est refusée** (appareil absent, caisse fermée) : `upsertCustomer` passe avant ces contrôles. | S03 | Faire les contrôles d'appareil et de caisse avant le client (ou A6). |
| A15 | Mineur | **`extra.order_id` et `without.order_id` contiennent l'identifiant de la ligne** pour les lignes créées avec la commande. Pour une ligne réécrite par une modification, ils contiennent bien la commande. Aucun code ne lit ces colonnes aujourd'hui. | S01 | Écrire `req.Order.OrderID` dans `insertExtrasWithoutsConfigs`. Reprise éventuelle des données. |

### Comportements à trancher (figés par les tests)

| # | Comportement actuel | Scénario |
|---|---|---|
| D1 | Une modification dont le payload n'a pas de client retire le client de la commande (`customer_id = NULL`), y compris celui rattaché par une réservation. | S25 |
| D2 | Une commande dont le prix baisse sous le montant déjà payé ne peut plus être close : l'erreur est « non soldée », alors que c'est un trop-perçu. Il faut annuler un paiement puis encaisser à nouveau. | S40 |

### Repérés à la lecture du code, non couverts par un test

- `DeleteOrder` avale l'erreur de `OrderStillOpen` (`return nil`).
- `DenyOrder` et `SetReadyForDistribution` notifient une commande close avec
  un `merchantID` encore vide : la notification ne part vers aucun appareil.
- Les étapes « non bloquantes » exécutées dans une transaction sans point de
  sauvegarde (`ProcessOrderLoyalty` à la clôture, puis
  `upsertOrderItemDiscountRedemption` et `insertOrderItemComment` dans
  `UpdateOrder`) ne le sont pas : en Postgres, une erreur SQL invalide toute
  la transaction.
- `SetDistributedProducts` ignore les erreurs des mises à jour de lignes.
- `GetNextOrderNum` lit le dernier numéro sans verrou : deux créations
  simultanées peuvent recevoir le même numéro.
