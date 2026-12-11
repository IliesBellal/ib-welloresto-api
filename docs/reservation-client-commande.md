# Client de la réservation sur la commande, demande d'avis Google (lot B)

| | |
|---|---|
| **Objet** | Une commande ouverte sur une table réservée appartient au client de la réservation (fidélité, récompenses, demande d'avis Google) ; la demande d'avis fonctionne aussi pour les établissements abonnés à la seule réservation |
| **Statut** | Codé le 2026-12-11 (API, back-office, caisse), non commité ; migration 237 à jouer ; recette manuelle à faire (§10). Décision D9 d'Ilies (2026-12-10) |
| **Vue d'ensemble** | [`cadrage-reservation-niveau-zenchef.md`](../cadrage-reservation-niveau-zenchef.md) (lot B, §2) |
| **Dépôts touchés** | `ib-welloresto-api`, `wello_resto_flutter` (caisse), `wello-back-office` |
| **Prérequis** | Lot A (`safego`, `diagnostics.Record` en `error` = alerte). Indépendant des lots C, D, E |

---

## 0. Comment lire cette fiche

Écrite pour être codée par une autre session. Chemins et lignes du 2026-12-11 : si une ligne a bougé, chercher la fonction. Les statuts de réservation sont ceux de `internal/modules/bookingcore/status_machine.go` (`pending`, `confirmed`, `seated`, `completed`, `cancelled`, `no_show`, `denied`).

**Ordre de livraison** : la partie API (B2 §4, B3 §5, migration §6) part d'abord, sans attendre une version de la caisse. À elle seule, elle corrige le cas le plus courant (réservation installée à la main avant la commande). La partie caisse (B1 §3) suit avec la prochaine version de la caisse ; elle apporte les récompenses dès le premier article.

---

## 1. Règle

> Une commande ouverte sur une ou plusieurs tables appartient au client de la réservation qui occupe l'une de ces tables **maintenant** — réservation `confirmed`, ou `seated` sans commande liée, dont la plage `[début − 30 min ; fin prévue]` contient l'heure actuelle — **sauf si la caisse a déjà choisi un autre client**.

- Deux réservations candidates (créneaux dos à dos) : celle dont le début est le plus proche de l'heure actuelle (règle actuelle de `FindConfirmedBookingForAutoSeat`).
- Une commande qui a déjà un client n'est **jamais** modifiée.
- Fin prévue : `bkgEndOfBooking("b")` (`internal/modules/bookings/repository.go`), qui gère déjà durée et date de fin. La règle actuelle tolère aussi **fin + 30 min** : la garder (`+ INTERVAL '30' MINUTE`), pour ne pas restreindre l'existant.

---

## 2. Existant et trous

`order_life_cycle.createOrder` (`internal/modules/order_life_cycle/service.go` ~l. 1207) appelle `BookingsService.AutoSeatForOrder` (`internal/modules/bookings/auto_hooks.go`) **après** la création, en « fire-and-forget » (erreur journalisée seulement) :

1. `FindConfirmedBookingForAutoSeat` (`bookings/repository.go` ~l. 1003) : réservation **`confirmed`** seulement ;
2. `SetBookingSeatedWithOrder` : passe `seated` et pose `bookings.order_id` ;
3. `AttachBookingCustomerToOrder` : pose le client si `orders.customer_id IS NULL`.

| Cas | Aujourd'hui |
|---|---|
| Réservation installée à la main (`PATCH /bookings/{id}/seat`, `seat_complete.go`) avant la commande | Rien : statut `seated`, le crochet ne cherche que `confirmed`. Cas probablement le plus courant. |
| Tables changées après l'ouverture (`POST /orders/{order_id}/update` → `UpdateOrder` ~l. 1325) | Rien : le crochet ne joue qu'à la création. |
| Client installé depuis la liste d'attente (`PATCH /bookings/waitlist/{id}/seat`) | Rien : `booking_waitlist` n'a ni table ni commande. |
| Fidélité | Le client est posé **après** le calcul du prix : récompenses absentes à la création, bandeau `LoyaltyRewardsBanner` vide au premier envoi. |
| Demande d'avis | `reviewrequests.ListCandidates` exige `subscriptions.scannorder_enabled` : jamais envoyée à un abonné Réservation seul. Réglage uniquement dans la page ScanNOrder du back-office. |

---

## 3. Caisse : le client connu dès le premier article (B1)

### 3.1 API — `GET /locations`

Fichiers : `internal/modules/locations/repository.go` (`nextActiveBooking` ~l. 439, appelé ~l. 227), `internal/models/orders_model.go` (`LocationBooking` ~l. 240).

- `nextActiveBooking` choisit la **prochaine** réservation (future d'abord) : c'est voulu pour l'affichage du plan, **ne pas le changer**.
- Ajouter un second résumé, **`current_booking`**, calculé par une nouvelle fonction `currentBooking(bookings, now)` selon la règle §1 (statut `confirmed`, ou `seated` sans `order_id` ; plage `[début − 30 min ; fin + 30 min]` ; la plus proche).
- Vérifier que la requête qui charge `loc.Bookings` (`queryBookings`) remonte bien `seated` et `order_id` ; l'étendre sinon.
- `LocationBooking` gagne (champs facultatifs, `omitempty`) :

```go
Status         string  `json:"status,omitempty"`
CustomerID     *string `json:"customer_id,omitempty"`
CustomerFirstName string `json:"customer_first_name,omitempty"`
CustomerLastName  string `json:"customer_last_name,omitempty"`
CustomerPhone  string  `json:"customer_phone,omitempty"`
CustomerEmail  string  `json:"customer_email,omitempty"`
```

- `models.Location` gagne `CurrentBooking *LocationBooking json:"current_booking,omitempty"`.
- Le plan de salle (`booking`, `booking_conflict`) est inchangé.

### 3.2 Caisse (Flutter)

Fichiers : `lib/models/customers/table_location/location_booking_dto.dart` (+ régénération `build_runner`), le DTO de table qui porte `booking`, `lib/controllers/order/…/order_draft_manager.dart` (`setLocations`, ~l. 441), `lib/data/services/customer_session.dart`.

- `LocationBookingDto` gagne les champs ci-dessus ; le DTO de table gagne `currentBooking`.
- Dans `OrderDraftManager.setLocations` (ouverture d'une **nouvelle** commande sur des tables) : si `CustomerSession` est **vide** et qu'une des tables a un `currentBooking` avec `customerId`, remplir la session avec ce client (même chemin que la sélection manuelle, `_customerSession.setCustomer(...)` vers la ligne 251), et retenir `bookingId` dans le brouillon pour l'affichage.
- Bandeau au-dessus du panier : « Réservation de Jean Dupont · 4 couverts », avec « Changer de client » / « Retirer ». Couleurs via `context.colors` / `context.wello` (mode sombre).
- Une commande existante rouverte n'est jamais modifiée par ce mécanisme.
- Tests : `test/` — tables sans réservation, avec réservation et session vide (client posé), avec réservation et session déjà remplie (inchangée).

Effet : le calcul du prix reçoit le client dès le premier article ; récompenses et bandeau fidélité fonctionnent tout de suite.

---

## 4. API : filet de sécurité (B2)

Pour les anciennes versions de la caisse, les oublis et les changements de table.

### 4.1 Recherche de la réservation

Remplacer `FindConfirmedBookingForAutoSeat` par `FindBookingForOrderTables(ctx, merchantID string, locationIDs []string) (bookingID, status string, err error)` :

```sql
SELECT b.booking_id, b.status
FROM bookings b
INNER JOIN booked_location bl ON bl.booking_id = b.booking_id
WHERE bl.location_id IN (…)
  AND b.merchant_id = ?
  AND (b.status = 'confirmed' OR (b.status = 'seated' AND b.order_id IS NULL))
  AND b.booking_date_from - INTERVAL '30' MINUTE <= <now>
  AND <bkgEndOfBooking("b")> + INTERVAL '30' MINUTE >= <now>
GROUP BY b.booking_id, b.status, b.booking_date_from
ORDER BY <bkgAbsSecondsFromNow("b.booking_date_from")> ASC
LIMIT 1
```

Colonne de liaison : `bookings.order_id` (`integer NULL`, DDL du 2026-12-11), posée par `SetBookingSeatedWithOrder`.

### 4.2 Crochet `AttachOrderToBooking`

Renommer `AutoSeatForOrder` en `AttachOrderToBooking(ctx, merchantID, orderID string, locationIDs []string) error` (garder un alias si d'autres appelants existent) :

1. chercher la réservation (§4.1) ; aucune → chercher une entrée de liste d'attente (§4.4) ; rien → retour ;
2. réservation `confirmed` → `SetBookingSeatedWithOrder` (inchangé) ; réservation `seated` sans commande → nouvelle fonction `SetBookingOrder(ctx, merchantID, bookingID, orderID)` qui pose **seulement** `order_id` (`UPDATE … WHERE booking_id = ? AND order_id IS NULL`, sans changer le statut) ;
3. `AttachBookingCustomerToOrder` (inchangé : n'écrit que si `orders.customer_id IS NULL`) ; s'il n'a rien écrit parce que la commande a déjà un autre client, événement `booking_events` **`order_customer_kept`** (source `system`, métadonnées `order_id`, `order_customer_id`), sans alerte ;
4. événement `booking_seated` (si transition) comme aujourd'hui, notification caisse.

### 4.3 Appels

- `createOrder` : inchangé, appelle `AttachOrderToBooking`.
- **`UpdateOrder`** (`service.go` ~l. 1325) : après le `COMMIT`, si l'ensemble des tables de la commande a changé et que la commande n'a **pas** encore de réservation liée (`SELECT 1 FROM bookings WHERE order_id = ?`), appeler `AttachOrderToBooking` avec les nouvelles tables.
- Les deux appels restent « fire-and-forget » : lancés **après** la transaction de la commande, leur erreur ne remonte jamais. En plus du log existant : `diagnostics.Record(ctx, {Kind: "booking_hook_failed", Severity: error, SubjectType: "order", SubjectID: orderID, Data: {"stage": "create"|"update", "error": …}})`.

### 4.4 Liste d'attente

- Migration (§6) : `booking_waitlist` gagne `location_id integer NULL` (comme `locations.location_id`) et `seated_at timestamptz NULL`.
- `PATCH /bookings/waitlist/{id}/seat` accepte un corps facultatif `{"location_id": "…"}` (table choisie) ; `transitionWaitlist` pose `seated_at = now()` et `location_id` quand la cible est `seated`. Sans corps : comportement actuel.
- Le crochet, à défaut de réservation, cherche une entrée `seated` sur l'une des tables, installée depuis moins de 30 min, avec `customer_id` non nul et non encore liée (ajouter `order_id integer NULL` à `booking_waitlist` pour ne la lier qu'une fois), et pose son client sur la commande (même garde « pas de client existant »). `booking_waitlist.customer_id` est un `varchar(64)` alors que `orders.customer_id` est un `integer` : convertir, en ignorant une valeur non numérique (aucune sur staging au 2026-12-11).
- Caisse : l'action « Installer » de la liste d'attente propose de choisir la table (facultatif, « Passer » possible).

---

## 5. Demande d'avis Google (B3)

Module `internal/modules/reviewrequests` (délai 90 min, fenêtre 48 h, plafond 90 jours par client, heures 9–21, 5 commandes max par client et par jour), tâche `RunReviewRequests` toutes les 15 min.

### 5.1 Abonnement

`ListCandidates` (`reviewrequests/repository.go` ~l. 53) :

```sql
-- avant
AND (sub.status IN ('suspended', 'canceled') OR sub.scannorder_enabled = FALSE)
-- après
AND (sub.status IN ('suspended', 'canceled')
     OR (COALESCE(sub.scannorder_enabled, FALSE) = FALSE AND COALESCE(sub.bookings_enabled, FALSE) = FALSE))
```

Colonne vérifiée : `subscriptions.bookings_enabled` (`boolean NOT NULL DEFAULT false`, DDL du 2026-12-11).

### 5.2 Réglage visible depuis Réservations

- Stockage **inchangé** : `scannorder_settings.review_request_enabled`, `google_review_url` (ligne créée à la demande).
- API : les routes existantes `GET/PATCH /integrations/scannorder/seo` et `POST …/review-request/test` (`cmd/api/routes.go` ~l. 2421–2458) servent aussi la page Réservations. Vérifier la permission qui les protège : si elle exige un droit ScanNOrder, ajouter `AnyOf(<droit actuel>, permission.BookingsManage)` **seulement** pour le `PATCH` des champs `review_request_enabled` / `google_review_url` et pour le test. Ne pas ouvrir le reste des réglages SEO.
- Back-office : extraire le bloc « Demande d'avis Google » de `src/components/integrations/ScanNOrderSeoPanel.tsx` en composant réutilisable (`src/components/reviews/GoogleReviewRequestSettings.tsx`, service existant `src/services/scannorderSeoService.ts`) et l'afficher aussi dans `src/pages/reservations/Settings.tsx`.

### 5.3 Réservation sans commande

Un client venu, servi sans commande en caisse liée (ou dont la commande n'a pas d'e-mail), doit aussi recevoir la demande.

- Migration (§6) : `review_requests.order_id` devient **nullable**, nouvelle colonne `booking_id integer NULL` (comme `bookings.booking_id`) avec contrainte d'unicité, contrainte `CHECK (order_id IS NOT NULL OR booking_id IS NOT NULL)`. `review_requests.order_id` reste un `varchar(64)` (existant) ; son unicité `uq_review_requests_order` accepte plusieurs `NULL`.
- Nouvelle requête `ListBookingCandidates(ctx, from, to, limit)` : réservations `completed`, ou `seated` dont la fin prévue est passée, dans la fenêtre, avec e-mail client, mêmes conditions d'établissement (réglage, lien, abonnement §5.1, fiche d'équipe exclue), **sans** commande close liée qui serait elle-même candidate (`bookings.order_id` nul, ou commande liée sans client avec e-mail), et `NOT EXISTS (review_requests WHERE booking_id = b.booking_id)`. Jamais `no_show`, `cancelled`, `denied`, `pending`.
- Le service traite ces candidats comme les commandes : même délai (90 min après la fin), mêmes contrôles de désinscription et de plafond (par `email_hash` : un client ne reçoit jamais deux demandes pour la même visite, ni plus d'une tous les 90 jours).
- Commande de non-présentation (lot D, `order_source = 'RESERVATION'`) : exclue de `ListCandidates` (`AND o.order_source IS DISTINCT FROM 'RESERVATION'`). Ajouter la condition dès ce lot, sans attendre le lot D.

---

## 6. Migrations

`booking_customer_on_order` (numéro : le suivant libre) :

```sql
-- up
ALTER TABLE booking_waitlist
    ADD COLUMN IF NOT EXISTS location_id integer     NULL,
    ADD COLUMN IF NOT EXISTS seated_at   timestamptz NULL,
    ADD COLUMN IF NOT EXISTS order_id    integer     NULL;

ALTER TABLE review_requests ALTER COLUMN order_id DROP NOT NULL;
ALTER TABLE review_requests ADD COLUMN IF NOT EXISTS booking_id integer NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_review_requests_booking ON review_requests (booking_id) WHERE booking_id IS NOT NULL;
ALTER TABLE review_requests ADD CONSTRAINT chk_review_requests_subject
    CHECK (order_id IS NOT NULL OR booking_id IS NOT NULL);

-- down
ALTER TABLE review_requests DROP CONSTRAINT IF EXISTS chk_review_requests_subject;
DROP INDEX IF EXISTS uq_review_requests_booking;
ALTER TABLE review_requests DROP COLUMN IF EXISTS booking_id;
DELETE FROM review_requests WHERE order_id IS NULL;
ALTER TABLE review_requests ALTER COLUMN order_id SET NOT NULL;
ALTER TABLE booking_waitlist
    DROP COLUMN IF EXISTS order_id,
    DROP COLUMN IF EXISTS seated_at,
    DROP COLUMN IF EXISTS location_id;
```

Types vérifiés sur les DDL de production et de staging du 2026-12-11 (`migrations/ddl/`). Code tolérant à la migration absente : colonne manquante → la fonctionnalité concernée est sautée avec un log `Warn` (une fois), jamais d'erreur à l'appelant.

`booking_events` : nouveau type `order_customer_kept` dans `internal/modules/bookingevents/events.go`.

---

## 7. Tests et critères d'acceptation

Tests d'intégration Postgres (`bookings`, `order_life_cycle`, `reviewrequests`) :

| Cas | Attendu |
|---|---|
| Réservation `confirmed` sur T1, commande créée sur T1 sans client | Réservation `seated` + `order_id`, client posé (existant, non régressé) |
| Réservation **`seated`** sans commande sur T1, commande créée sur T1 | `order_id` posé, statut inchangé, client posé |
| Commande créée sur T2 puis déplacée sur T1 (`UpdateOrder`) | Lien et client posés à la modification |
| Commande avec un autre client | Client inchangé, événement `order_customer_kept` |
| Réservation hors plage (commence dans 2 h) | Rien |
| Entrée de liste d'attente installée sur T1 il y a 10 min, commande sur T1 | Client posé, entrée liée une seule fois |
| Abonné Réservation seul, commande close avec e-mail | Demande d'avis envoyée |
| Réservation `completed` sans commande, avec e-mail | Demande envoyée une fois ; aucune seconde demande si une commande de la même visite est aussi candidate |
| Réservation `no_show` | Jamais de demande |
| Erreur dans le crochet (table absente simulée) | Commande créée, événement `booking_hook_failed` |

Critère : sur un établissement de test, réserver, installer à la main, ouvrir la commande en caisse → le client et ses récompenses s'affichent avant le premier article.

---

## 8. Liste de contrôle

- [x] `current_booking` dans `GET /locations` (+ champs client).
- [x] Caisse : DTO, remplissage de `CustomerSession`, bandeau, tests.
- [x] `FindBookingForOrderTables`, `SetBookingOrder`, `AttachOrderToBooking`.
- [x] Appel depuis `UpdateOrder` quand les tables changent.
- [x] Liste d'attente : table à l'installation, liaison au client.
- [x] `order_customer_kept`, `booking_hook_failed`.
- [x] Demande d'avis : abonnement Réservation, réglage dans Réservations › Paramètres, candidats réservation, exclusion `RESERVATION`.
- [x] Migration `booking_customer_on_order` `.up` / `.down` (numéro 237).
- [x] Tests §7 (voir §9.5 ; la liste d'attente et la demande d'avis par réservation attendent la migration 237 sur staging).
- [x] `docs/fidelite-parcours-et-cadeaux.md` (§10.6) et `docs/scannorder-seo.md` mis à jour ; `docs/decisions.md` : entrée datée.

---

## 9. Implémentation (2026-12-11)

### 9.1 API

- **`GET /locations`** : `internal/modules/locations/current_booking.go` (`loadCurrentBookings`), appelé par `GetLocations` avant l'assemblage final. Une requête `DISTINCT ON (location_id)` avec la règle §1 et le client de la fiche (`LEFT JOIN customer`). `customer_id` n'est renvoyé que si la fiche existe. Dates en RFC 3339 UTC. Une erreur laisse `current_booking` vide avec un `Warn` : le plan de salle ne casse jamais. Le choix de `booking` (prochaine réservation) est inchangé.
- **Crochet** : `bookings.AttachOrderToBooking` (`auto_hooks.go`) remplace `AutoSeatForOrder`. Les requêtes sont dans `order_link_repository.go` : `FindBookingForOrderTables`, `OrderHasBooking`, `SetBookingOrder`, `FindSeatedWaitlistForOrderTables`, `LinkWaitlistToOrder`, `AttachCustomerToOrder`, `SeatWaitlistEntryAt`. `AttachBookingCustomerToOrder` renvoie maintenant `(bool, error)`. Quand la commande a déjà un **autre** client que celui de la réservation (ou de l'entrée de liste d'attente), il est gardé et journalisé `order_customer_kept`, sans alerte. Le même client ne journalise rien : c'est le cas normal avec la nouvelle caisse (`isOtherCustomer`, `GetBookingCustomerID`).
- **Appels** : `order_life_cycle/booking_hook.go`. `attachOrderToBooking` rattrape les paniques et enregistre `booking_hook_failed` (severity `error`) ; l'erreur ne remonte jamais à la commande. `createOrder` l'appelle après la création. `UpdateOrder` l'appelle après le `COMMIT`, seulement si l'ensemble des tables a changé (`sameIDSet`).
- **Liste d'attente** : `PATCH /bookings/waitlist/{id}/seat` accepte `{"location_id": "…"}` (facultatif, chiffres seulement, sinon 400). Il pose `seated_at` et `location_id` (`SeatWaitlistEntryAt`). Sans la migration 237, il retombe sur l'ancien changement de statut (`Warn` une fois).
- **Tolérance à la migration** : `dbx.IsMissingSchema` (codes 42P01 et 42703) est utilisé par le crochet (liste d'attente sautée), la liste d'attente (ancien chemin) et la demande d'avis (candidats réservation sautés). Chaque cas donne un `Warn` une seule fois par processus. `ops_alerts` utilise la même fonction.
- **Demande d'avis** (`reviewrequests`) : abonnement accepté = ScanNOrder **ou** Réservation, hors abonnement suspendu ou résilié (`subscriptionExcluded`). Les commandes `RESERVATION` sont exclues. `ListBookingCandidates` couvre les réservations `completed` ou `seated` terminées dans la fenêtre, avec e-mail, hors personnel. Elles sont écartées si la commande liée a un client avec e-mail (la commande s'en charge). `Insert` est idempotent par `booking_id` (`ON CONFLICT DO NOTHING`) et `Finish` cible la ligne par son jeton.
- **Réglage depuis Réservations** : `PATCH /integrations/scannorder/seo/review-request` (lien Google et interrupteur seulement ; crée la ligne de réglages au besoin). La route et `POST …/review-request/test` passent sous `RequireAnyPermission(PlatformsManage, BookingsManage)` (nouveau middleware).

### 9.2 Back-office

- `src/components/reviews/` : `GoogleReviewRequestSettings` (carte autonome : chargement, erreur, enregistrement, e-mail de test), `ReviewRequestHelp` (étapes pour trouver le lien Google, règles d'envoi) et `reviewRequestLabels`. Le panneau ScanNOrder › Référencement réutilise ces morceaux.
- La carte est affichée dans Réservations › Paramètres. `scannorderSeoService` gagne `getOrNull` (404 = pas encore de réglages) et `updateReviewRequest`.

### 9.3 Caisse

- `LocationBookingDto` gagne `status`, `customerId` et les champs client (facultatifs, l'ancienne API reste lisible), plus `hasCustomer` et `displayCustomerName`. `TableLocationDto` et `TableLocationResponse` gagnent `currentBooking`, que `atTime` conserve. Pas de `build_runner` : ces DTO sont écrits à la main.
- `OrderDraftManager.setLocations` appelle `_applyBookingCustomer` et renvoie vrai si le client a changé ; `OrderController.setLocations` relance alors le calcul du prix si le panier n'est pas vide. Règles :
  - seulement une **nouvelle** commande (pas de `selectedOrderId`) et une session **vide** (`CustomerSession.hasCustomerData`) ;
  - le client est posé comme une sélection manuelle (identifiant, prénom, nom, téléphone, e-mail ; consentement non envoyé) ;
  - les couverts vides prennent ceux de la réservation ;
  - une table retirée reprend ce que sa réservation avait posé, tant que le caissier n'a pas changé de client : une erreur de table ne laisse pas un mauvais client sur la commande ;
  - une autre table réservée pose son propre client ;
  - « Retirer » écarte la réservation jusqu'à la fin de la saisie.
- Bandeau `TableBookingBanner`, au-dessus des récompenses : « Réservation de Jean Dupont », puis « 4 couverts · 19:30 ». Il porte deux boutons : « Changer de client » (ouvre la recherche, `openCustomerDialog(showSearch: true)`) et « Retirer ». Couleurs `context.wello.blueTint*` / `primaryStrong`, mode sombre compris. Il n'apparaît que si le client de la saisie est celui de la réservation.
- Le pavé « couverts » propose d'abord les couverts de la réservation (`order_type_dialog.dart`).
- Liste d'attente : « Placer » ouvre `WaitlistSeatTableSheet` (plan de salle, une table). Choix possibles : « Passer » place sans table, fermer ne place pas. Si le plan est injoignable, on peut toujours placer sans table. `seatWaitlistEntry(id, locationId:)` envoie `{"location_id"}` seulement si une table est choisie.

### 9.4 Choix faits en codant

- **Client retiré quand la table change** : ce cas n'était pas dans la fiche. Sans lui, une table réservée touchée par erreur puis désélectionnée laissait son client (et ses récompenses) sur la commande d'un autre.
- **E-mail repris de la réservation** : la recherche manuelle vide l'e-mail. Ici il est gardé, car c'est celui de la même fiche et il remplit un e-mail obligatoire. Le consentement marketing n'est jamais envoyé : `false` vaut « aucune information » depuis le 2026-12-10.
- **Libellés** : la liste d'attente de la caisse dit « Placer » ; le panneau garde ce mot (« Placer à une table », « Passer », « Placer »).
- **`order_customer_kept` seulement pour un autre client** : la fiche disait « s'il n'a rien écrit parce que la commande a déjà un autre client ». La première version journalisait dès que la commande avait un client ; avec la caisse B1, cela aurait produit un événement à chaque commande sur table réservée.

### 9.5 Tests

- **API, unitaires** : `bookings/auto_hooks_test.go` (requête, déjà liée, rien trouvé, `confirmed`, `seated`, prise par une autre commande, liste d'attente, migration absente), `order_life_cycle/booking_hook_test.go` (jamais propagé : erreur, panique ; ensemble de tables), `reviewrequests/service_test.go` (candidat réservation, erreur réservation sans perdre les commandes), `scannorderseo` (seuls les deux champs), `middleware` (`RequireAnyPermission`), `dbx` (`IsMissingSchema`), `customers` (insertion sans valeurs absentes), `bookingcore` (dates à tout décalage).
- **API, Postgres sur staging (passés le 2026-12-11)** : `bookings/order_link_postgres_integration_test.go` (installée à la main, confirmée, autre client gardé + événement, même client sans événement, réservation dans 2 h ; la liste d'attente est sautée sans 237), `locations/current_booking_postgres_integration_test.go` (réservation en cours avec client, installée avec commande exclue, installée sans fiche, réservation dans 2 h), `reviewrequests/postgres_integration_test.go` (abonnement Réservation seul, aucun abonnement, `RESERVATION` ; le cas réservation est sauté sans 237).
- **Caisse** : `test/controllers/order_table_booking_test.go` (14 cas : sans réservation, réservation sans fiche, session vide, client déjà choisi, couverts déjà saisis, table retirée, autre table réservée, client changé à la main, « Retirer » puis commande suivante, commande enregistrée rouverte, prix recalculé avec le client, lecture JSON) et `test/ui/table_booking_banner_test.dart` (bandeau clair et sombre, boutons ; placement : plan injoignable puis « Passer », fermeture sans placement).
- **Pas couvert** : un test Postgres de `UpdateOrder` complet (le changement de tables est testé par `sameIDSet` et le crochet par le test Postgres des `bookings`).

---

## 10. À faire par Ilies

1. **Migration 237** (`migrations/todo/237_booking_customer_on_order.up.sql`) sur staging, puis en production. L'ordre est indifférent : sans elle, le code saute la liste d'attente et la demande d'avis par réservation, avec un `Warn`. Ensuite, me demander de relancer les deux tests Postgres sautés.
2. **Recette caisse** (établissement de test) :
   - réserver, ouvrir une commande sur la table : client, couverts et bandeau avant le premier article ; ajouter un article : récompenses affichées ;
   - toucher la table par erreur puis en choisir une autre : le client repart ;
   - « Retirer », « Changer de client » ;
   - rouvrir une commande enregistrée : rien ne change ;
   - liste d'attente : « Placer » avec une table, puis ouvrir une commande sur cette table : le client est posé (après la 237) ; « Passer » ;
   - mode sombre.
3. **Recette API sans nouvelle caisse** : réservation installée à la main, commande créée sur la table depuis une caisse actuelle : la réservation reçoit la commande, la commande le client. Déplacer une commande vers une table réservée : même résultat.
4. **Recette back-office** : Réservations › Paramètres › carte « Avis Google ». Pour un établissement abonné à la seule réservation : lien, interrupteur, e-mail de test.
5. **Version de caisse** : la partie B1 part avec la prochaine version que tu publies ; rien n'est poussé sur `wello_resto_flutter`.
