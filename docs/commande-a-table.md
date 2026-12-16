# Commande à table (ScanNOrder sur place)

Décidé le 2026-12-16 avec Ilies. Un client scanne le QR de sa table (imprimé, ou
affiché par la caisse) et arrive sur la carte en mode sur place forcé. Tout ce
que commandent les téléphones d'une table va dans **une seule note**, celle que
le personnel voit et encaisse sur la caisse.

Dépôts : `ib-welloresto-api` (ce document), `wello-resto-scannorder` (front),
`wello_resto_flutter` (caisse), `wello-back-office`.

## 1. Décisions

| # | Décision | Pourquoi |
|---|---|---|
| D1 | **Une note par table.** Tous les téléphones d'une table ajoutent leurs lignes à la commande ouverte de la table ; la première commande la crée. Une note ouverte par le serveur est reprise de la même façon. | La caisse ne connaît qu'une commande ouverte par table (`openOrderId`) ; une addition, une clôture, un ticket NF525. |
| D2 | Création et ajout **sous verrou** (`pg_advisory_xact_lock` sur la table, puis sur la note) : deux téléphones à quelques secondes d'écart ne créent jamais deux notes. | Course entre deux « trouver ou créer ». |
| D3 | L'ajout **insère des lignes**, jamais de réécriture complète de la note. | Une réécriture perdrait les lignes d'un autre téléphone. |
| D4 | **Stripe n'est jamais obligatoire** pour commander à table. La garde « commande en ligne » (`onlineOrderingEnabled`) ne s'applique pas aux QR de table. | On paie en caisse, ou en ligne si l'établissement le permet (lot 5). |
| D5 | Commande refusée **caisse fermée ou hors horaires** (`pos_closed`), comme l'emporter. Les appels (serveur, addition) restent possibles. | Cuisine fermée : on demande au serveur. L'addition se demande souvent après l'heure. |
| D6 | **Pas de validation manuelle par défaut.** Réglage `scan_order.auto_accept_table_printed` (`merchant_parameters.auto_accept_sno_table_printed_orders`, vrai par défaut) : faux, la **création** d'une note par un QR imprimé arrive « à accepter » ; les ajouts suivants et les QR affichés par la caisse sont toujours acceptés. | Demandé « peut-être » ; un QR imprimé peut être photographié. |
| D7 | **Aucune identité demandée** au client. Client de la note = client de la réservation de la table s'il y en a une, sinon le serveur le rattache depuis la caisse. | La table suffit. |
| D8 | Suites **automatiques**, délai Scan&Order de l'établissement (réglage existant `sno_course_delay_minutes`, conseillé moyen/haut). Pas de bouton client ; le personnel réclame ou annule depuis la caisse. | — |
| D9 | **Deux sortes de QR de table** (§3) : imprimé (permanent) et affiché par la caisse (supprimé à la fin de la note). Les autres QR (principal, flyers emporter/livraison, carte seule, serveur) **ne changent pas**. | Un autocollant ne doit pas mourir au premier service ; un flyer ne doit jamais casser. |
| D10 | Mise à jour de la note côté client par **relecture périodique + bouton « Actualiser »**, pas de WebSocket public. | Une seule instance d'API ; un WebSocket public = connexions ouvertes sans authentification, à plafonner, pour un gain nul. |
| D11 | **Appeler un serveur / Demander l'addition** : la caisse sait quelle table appelle et pour quoi ; ni historique ni suivi de qui répond. Le client voit seulement « Appel envoyé ». | Besoin exprimé. |
| D12 | **Régler l'addition** en ligne dès le départ (lot 5) : tout, part égale, montant libre, assistant par plats. Jamais plus que le reste dû **moins les paiements en cours**. Paiements rattachés à la caisse `SCANNORDER`. Commission Stripe + WelloResto. | Un trop-perçu remboursé coûte les frais Stripe. |
| D13 | La note est **clôturée par le personnel** ; un paiement en ligne apparaît dans la note sur la caisse, avec un badge « Payée » sur le plan de salle. | Ne jamais clôturer dans le dos du personnel. |
| D14 | Pourboire : plus tard. | — |
| D15 | **Frais à la charge de l'établissement** : commission WelloResto (`application_fee`, mêmes frais que les commandes ScanNOrder) et frais Stripe sont prélevés sur le versement, jamais ajoutés au client. | Le client paie exactement sa part. |
| D16 | **Pas de paiement tant que la note n'est pas acceptée** par le personnel (note d'un QR imprimé « à accepter »). | On n'encaisse pas une note que la cuisine n'a pas vue. |
| D17 | **Pas de remboursement partiel pour l'instant.** Annuler un paiement en ligne depuis la caisse le rembourse en entier (commission restituée) ; le partiel est un autre chantier. | `RefundAsync` existe mais n'est branché nulle part. |

## 2. Hors périmètre, limites connues

- **La caisse réécrit toute la note à l'enregistrement** (`UpdateOrder` supprime
  les lignes absentes de ce qu'elle envoie, sans contrôle de version). Un serveur
  qui a la note ouverte pendant qu'un client commande deux cafés, puis
  enregistre, efface les cafés. Reporté (« post-travaux ») : contrôle de version
  (409 `order_changed`) et version minimale de caisse.
- Une note créée par la caisse **au même instant** qu'un téléphone commande sur
  une table libre peut donner deux notes : la caisse ne prend pas le verrou de
  table.
- Les promotions sont calculées sur le panier de chaque téléphone, pas sur
  l'ensemble de la note.

## 3. QR codes de table

Colonnes ajoutées à `qrcodes` (migration 246) : `printed` (booléen) et
`order_id` (note liée).

| | QR imprimé (`printed = true`) | QR affiché par la caisse (`printed = false`, `order_id` renseigné) | Autres QR (sans `location_id`, ou de serveur) |
|---|---|---|---|
| Création | back-office, par table | caisse, depuis la table | inchangée |
| Expiration | jamais | quand sa note est close | inchangée (principal permanent, serveur 2 h) |
| Suppression | jamais ; révocation (`deleted`) depuis le back-office, qui en crée un nouveau | à la clôture ou à l'annulation de sa note | inchangée |
| Note atteinte | la note ouverte de **sa table** | **sa note**, où qu'elle soit (table changée, tables réunies) | — |

- Changement de table depuis la caisse : la table du QR affiché suit celle de la
  note. L'autocollant de l'ancienne table mène désormais à une table libre.
- Les QR de table antérieurs à la migration (ancienne caisse PHP) restent non
  imprimés : expiration 2 h et suppression à la clôture, comme avant.
- Table supprimée du plan ou QR révoqué : `table_unavailable` (jamais traité
  comme le QR principal).
- Codes : UUID (un code lisible se devinerait).

## 4. Suites des lignes ajoutées

Étape d'une ligne = `course_step` de sa catégorie (aucune = part tout de suite).
Étape d'une suite en attente = étapes de ses lignes. Pour chaque étape ajoutée,
dans l'ordre croissant (`PlaceTableCourses`, fonction pure) :

1. une suite **en attente** contient déjà cette étape → la ligne la rejoint ;
2. une suite en attente (ou créée par cet ajout) a une étape plus petite :
   - une suite en attente suivante a une étape plus grande → la ligne rejoint la
     première de celles-ci (jamais servie avant ce qui la précède) ;
   - sinon → nouvelle suite **à la fin**, au délai Scan&Order ;
3. sinon (rien en attente avant elle) :
   - aucune suite en attente → nouvelle suite à la fin, **envoyée tout de suite** ;
   - des suites en attente, toutes plus tardives → ligne hors suite, part tout de
     suite (créer une suite envoyée derrière des suites en attente casserait
     l'ordre des suites).

Une note neuve est le cas « rien en attente » : S1 tout de suite, suivantes au
délai, comme avant. Aucune suite existante n'est renumérotée.

## 5. Contrat d'API

### Public (ScanNOrder, `{code}` = code du QR)

- `GET /scannorder/{code}` : `merchant.table` (absent hors QR de table) :
  `{ "location_id", "name", "printed" }`. Une commande à table ne dépend pas de
  `online_ordering_enabled`.
- `POST /scannorder/{code}/orders` (QR de table) : crée ou complète la note.
  Réponse `action = "get_order"`, `order_id` / `public_id` de la note, `appended`
  (vrai si la note existait). Refus : `pos_closed`, `table_unavailable`,
  `unavailable_products`, `order_unavailable`.
- `GET /scannorder/{code}/table` : la note ouverte de la table (`order` nul si la
  table est libre) — lignes (nom, quantité, prix, suite, envoyée), suites, total,
  payé, reste dû — et les appels en cours. Aucune donnée client.
- `POST /scannorder/{code}/table/calls` `{ "type": "waiter" | "bill" }` →
  `{ "status": "1" }`. Un appel du même type déjà en cours ne renvoie pas de
  notification.

- `POST /scannorder/{code}/table/payments` `{ "amount": centimes }` : ouvre une
  session Stripe Checkout pour une part de la note, sur le compte Connect de
  l'établissement. `status = "success"` → `url` (page Stripe), `amount`,
  `expires_at`. Refus (statut, HTTP 200) : `table_payment_unavailable` (pas de
  Stripe / commande en ligne coupée / abonnement suspendu), `table_no_note`,
  `table_note_not_accepted`, `table_nothing_due`,
  `table_payment_invalid_amount` (+ `payable`, le maximum possible). Minimum
  0,50 € (Stripe) : en dessous, le reste se règle en caisse.
- `POST /scannorder/{code}/table/payments/{token}/cancel` : le client est revenu
  de Stripe sans payer (le `token` est dans l'adresse de retour, `?pay=cancel&r=`) ;
  la part est libérée et la session expirée.
- `GET /scannorder/{code}/table` ajoute `order.payable` (maximum d'une nouvelle
  part : reste dû moins les parts en cours ; 0 si note non acceptée, soldée ou
  paiement indisponible), `order.lines[].unit_price` (prix indicatif d'une unité,
  pour l'assistant « choisir mes plats ») et `table.online_payment`.

#### Règlement : fonctionnement

- Une part réserve son montant dans `table_payment_sessions` **sous verrou de la
  note** : deux téléphones qui paient en même temps ne dépassent jamais le reste
  dû. Une part est « en cours » tant que sa session n'a pas expiré et n'a pas
  donné de paiement ; un abandon libère le montant au retour de Stripe, ou à
  l'expiration de la session (≈ 40 min).
- Le paiement n'est écrit que par le webhook `checkout.session.completed`
  (`channel = pos_qr`, le même que les parts demandées par la caisse) : paiement
  `STRIPE` sur le registre `SCANNORDER`, notification à la caisse, frais réels
  relus. Si la note a été close ou soldée entre-temps, le webhook rembourse le
  client automatiquement.
- La note n'est **jamais close** par un paiement (D13).
- Limite connue : l'assistant « choisir mes plats » ne sait pas quels plats un
  autre convive a déjà payés ; seul le montant est plafonné. Les prix de ligne
  sont indicatifs (promotions calculées sur l'ensemble de la note ignorées).
- **À trancher (comptabilité)** : le rapport comptable exclut les commandes
  `created_by = SCANNORDER` et les paiements `STRIPE` / `SCANNORDER` de sa base
  (`pos/accounting`). Une note de table créée par un téléphone en hérite, même
  réglée en caisse. À arbitrer avant d'exporter la comptabilité d'un
  établissement qui prend des commandes à table.

### Caisse et back-office (authentifiés)

- `GET /locations` : chaque table porte `open_order_paid` (vrai quand sa commande
  ouverte est entièrement réglée) ; la caisse affiche « Payée » sur le plan et
  dans la fiche de la table. La note reste ouverte jusqu'à sa clôture par le
  personnel (D13).
- `GET /locations/calls` : appels en cours `[{ location_id, type, called_at }]`
  (expirés au bout de 30 min).
- `DELETE /locations/{location_id}/calls` : éteint les appels de la table.
- `POST /locations/{location_id}/qrcode` : QR affiché par la caisse
  `{ code, url }`, lié à la note ouverte de la table (le même tant qu'elle est
  ouverte).
- `GET /locations/qrcodes` : QR imprimés `[{ location_id, location_name,
  floor_id, code, url }]`.
- `POST /locations/qrcodes` `{ "location_ids": [...] }` (vide = toutes) : crée
  les QR imprimés manquants.
- `POST /locations/{location_id}/qrcodes/regenerate` : révoque le QR imprimé et
  en crée un nouveau.
- Réglages `scan_order.waiter_call_enabled` / `scan_order.bill_request_enabled` (`merchant_parameters.sno_table_waiter_call_enabled` / `sno_table_bill_request_enabled`, vrais par défaut) : affichent ou non « Appeler un serveur » / « Demander l'addition » ; `merchant.table.waiter_call` / `bill_request` les portent, et un appel coupé répond `table_call_disabled`.
- Réglage : `scan_order.auto_accept_table_printed` dans les réglages caisse / back-office (GET/PATCH existants, à côté de `auto_accept_takeaway`).

### Temps réel caisse

Notification `TABLE_CALL` (WebSocket + FCM) `{ location_id, type }` ; la note
modifiée envoie `UPDATE_ORDER` comme toute commande.

## 6. Lots

1. **API** : migration 246, QR de table, note unique sous verrou, ajout de
   lignes et suites, garde ouverture, sans Stripe, lecture de la note, appels,
   QR imprimés et QR de caisse, réglage.
2. **Front** : mode table (mode verrouillé, bandeau, pas de formulaire client),
   page de la note (relecture + « Actualiser »), boutons d'appel.
3. **Caisse** : plan de salle (sonnette rouge, badge d'appels, badge « Payée »),
   QR de la table, impression des lignes ajoutées.
4. **Back-office** : QR imprimés (génération, révocation, planche à imprimer),
   réglages.
5. **Régler l'addition** (Stripe, caisse `SCANNORDER`, partage, assistant par
   plats, plafond tenant compte des paiements en cours). **Fait** : API
   (`table_payment.go`, migration 246), front (`TablePayment`), caisse
   (badge « Payée »). Remboursement partiel : autre chantier (D17).

## 7. Déploiement

Migration `246_table_ordering` **avant** l'API (l'API lit les nouvelles
colonnes). Sans elle, `GET /scannorder/{code}` échoue pour tous les QR.
