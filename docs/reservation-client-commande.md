# Client de la réservation sur la commande, demande d'avis Google (lot B)

| | |
|---|---|
| **Objet** | Une commande ouverte sur une table réservée appartient au client de la réservation (fidélité, récompenses, demande d'avis Google) ; la demande d'avis fonctionne aussi pour les établissements abonnés à la seule réservation |
| **Statut** | Cadrage prêt à coder. Décision D9 d'Ilies (2026-12-10) |
| **Vue d'ensemble** | [`cadrage-reservation-niveau-zenchef.md`](../cadrage-reservation-niveau-zenchef.md) (lot B, §2) |
| **Dépôts touchés** | `ib-welloresto-api`, `wello_resto_flutter` (caisse), `wello-back-office` |
| **Prérequis** | Lot A (`safego`, `diagnostics.Record` en `error` = alerte). Indépendant des lots C, D, E |

---

## 0. Comment lire cette fiche

Écrite pour être codée par une autre session. Chemins et lignes du 2026-12-11 : si une ligne a bougé, chercher la fonction. Les statuts de réservation sont ceux de `internal/modules/bookingcore/status_machine.go` (`pending`, `confirmed`, `seated`, `completed`, `cancelled`, `no_show`, `denied`).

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

Vérifier le nom réel de la colonne de liaison (`bookings.order_id`, posée par `SetBookingSeatedWithOrder`).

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

- Migration (§6) : `booking_waitlist` gagne `location_id varchar(64) NULL` et `seated_at timestamptz NULL`.
- `PATCH /bookings/waitlist/{id}/seat` accepte un corps facultatif `{"location_id": "…"}` (table choisie) ; `transitionWaitlist` pose `seated_at = now()` et `location_id` quand la cible est `seated`. Sans corps : comportement actuel.
- Le crochet, à défaut de réservation, cherche une entrée `seated` sur l'une des tables, installée depuis moins de 30 min, avec `customer_id` non nul et non encore liée (ajouter `order_id varchar(64) NULL` à `booking_waitlist` pour ne la lier qu'une fois), et pose son client sur la commande (même garde « pas de client existant »).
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

Vérifier le nom de la colonne du module Réservation dans `subscriptions` (`bookings_enabled`, cf. `internal/modules/subscriptions/overrides_repository.go`, `CodeReservation`).

### 5.2 Réglage visible depuis Réservations

- Stockage **inchangé** : `scannorder_settings.review_request_enabled`, `google_review_url` (ligne créée à la demande).
- API : les routes existantes `GET/PATCH /integrations/scannorder/seo` et `POST …/review-request/test` (`cmd/api/routes.go` ~l. 2421–2458) servent aussi la page Réservations. Vérifier la permission qui les protège : si elle exige un droit ScanNOrder, ajouter `AnyOf(<droit actuel>, permission.BookingsManage)` **seulement** pour le `PATCH` des champs `review_request_enabled` / `google_review_url` et pour le test. Ne pas ouvrir le reste des réglages SEO.
- Back-office : extraire le bloc « Demande d'avis Google » de `src/components/integrations/ScanNOrderSeoPanel.tsx` en composant réutilisable (`src/components/reviews/GoogleReviewRequestSettings.tsx`, service existant `src/services/scannorderSeoService.ts`) et l'afficher aussi dans `src/pages/reservations/Settings.tsx`.

### 5.3 Réservation sans commande

Un client venu, servi sans commande en caisse liée (ou dont la commande n'a pas d'e-mail), doit aussi recevoir la demande.

- Migration (§6) : `review_requests.order_id` devient **nullable**, nouvelle colonne `booking_id varchar(64) NULL` avec contrainte d'unicité, contrainte `CHECK (order_id IS NOT NULL OR booking_id IS NOT NULL)`.
- Nouvelle requête `ListBookingCandidates(ctx, from, to, limit)` : réservations `completed`, ou `seated` dont la fin prévue est passée, dans la fenêtre, avec e-mail client, mêmes conditions d'établissement (réglage, lien, abonnement §5.1, fiche d'équipe exclue), **sans** commande close liée qui serait elle-même candidate (`bookings.order_id` nul, ou commande liée sans client avec e-mail), et `NOT EXISTS (review_requests WHERE booking_id = b.booking_id)`. Jamais `no_show`, `cancelled`, `denied`, `pending`.
- Le service traite ces candidats comme les commandes : même délai (90 min après la fin), mêmes contrôles de désinscription et de plafond (par `email_hash` : un client ne reçoit jamais deux demandes pour la même visite, ni plus d'une tous les 90 jours).
- Commande de non-présentation (lot D, `order_source = 'RESERVATION'`) : exclue de `ListCandidates` (`AND o.order_source IS DISTINCT FROM 'RESERVATION'`). Ajouter la condition dès ce lot, sans attendre le lot D.

---

## 6. Migrations

`238_booking_customer_on_order` (numéro à ajuster) :

```sql
-- up
ALTER TABLE booking_waitlist
    ADD COLUMN IF NOT EXISTS location_id varchar(64) NULL,
    ADD COLUMN IF NOT EXISTS seated_at   timestamptz NULL,
    ADD COLUMN IF NOT EXISTS order_id    varchar(64) NULL;

ALTER TABLE review_requests ALTER COLUMN order_id DROP NOT NULL;
ALTER TABLE review_requests ADD COLUMN IF NOT EXISTS booking_id varchar(64) NULL;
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

Vérifier les types réels de `bookings.booking_id`, `locations.location_id` et `booking_waitlist.id` avant d'écrire (`\d`). Code tolérant à la migration absente : colonne manquante → la fonctionnalité concernée est sautée avec un log `Warn` (une fois), jamais d'erreur à l'appelant.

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

- [ ] `current_booking` dans `GET /locations` (+ champs client).
- [ ] Caisse : DTO, remplissage de `CustomerSession`, bandeau, tests.
- [ ] `FindBookingForOrderTables`, `SetBookingOrder`, `AttachOrderToBooking`.
- [ ] Appel depuis `UpdateOrder` quand les tables changent.
- [ ] Liste d'attente : table à l'installation, liaison au client.
- [ ] `order_customer_kept`, `booking_hook_failed`.
- [ ] Demande d'avis : abonnement Réservation, réglage dans Réservations › Paramètres, candidats réservation, exclusion `RESERVATION`.
- [ ] Migration 238 `.up` / `.down`.
- [ ] Tests §7.
- [ ] `docs/fidelite-parcours-et-cadeaux.md` (§10.6) et `docs/scannorder-seo.md` mis à jour ; `docs/decisions.md` : entrée datée.
