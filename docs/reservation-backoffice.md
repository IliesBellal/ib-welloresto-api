# Réservation — gestion depuis le back-office

Suite de [reservation-tables-v2.md](reservation-tables-v2.md) et [reservation-empreinte.md](reservation-empreinte.md). Demande d'Ilies du 2026-12-25 : gérer les réservations depuis le back-office (accepter, refuser, créer, prélever…) et préparer son plan de table très facilement avant le service.

Ordre : réparations (§1), puis lot 1 (vue du jour, création, fiche complète), lot 2 (planning des tables, calendrier, liste d'attente, impression), lot 3 (habitudes des clients).

## 0. Décisions d'Ilies (2026-12-25)

| # | Décision | Pourquoi |
|---|---|---|
| B1 | Tout le personnel peut prélever et rembourser depuis le back-office, sans permission dédiée. | Chaque action est tracée dans l'historique de la réservation. |
| B2 | L'établissement peut réserver sur un créneau complet, à la création comme à la modification, avec un avertissement. **Jamais en ligne.** | Le restaurateur connaît sa salle ; un client, non. |
| B3 | L'empreinte bancaire des réservations prises par téléphone sort de ce chantier. | À faire après la mise en service. |
| B4 | Préparer le plan de table du service doit être très facile, avec un bouton de placement automatique. | Fait avant chaque soirée. |

## 1. Réparations (2026-12-25)

| Défaut | Cause | Correction |
|---|---|---|
| La fiche d'une réservation ne s'ouvrait pas, son historique non plus : accepter, refuser et prélever étaient inaccessibles. | L'API répond `status: "ok"` à `GET /bookings/{id}` et `/history`, le back-office n'acceptait que `"1"`. | Back-office : `"ok"` et `"1"` sont des succès (`unwrapBookingsData`). L'API ne change pas, la caisse lit les mêmes réponses. |
| Début et fin vides dans la fiche, liste des tables non chargée. | L'écran lisait `start_date` / `end_date`, que l'API ne remplit pas. | Lecture de `booking_date_from` / `booking_date_to` (secondes Unix) ; les deux champs jamais remplis sont retirés du type. |
| « Refuser » échouait toujours sur une réservation confirmée. | L'API n'autorise pas `confirmed → denied`. | Bouton réservé aux demandes en attente ; une réservation confirmée s'annule (lot 1). |
| Le filtre de dates excluait le dernier jour, et rien ne sortait pour un seul jour. | `date_to` = « 2026-12-25 » comparé à minuit, en UTC. | API : `date_from` / `date_to` lus à l'heure de l'établissement, jour de fin compris (`parseListDateBounds`). Les deux formats sont acceptés : « jour » (back-office) et « jour heure » (caisse). |
| « dupont » ne trouvait pas « Dupont ». | `LIKE` distingue les majuscules en Postgres. | API : comparaison en minuscules ; le numéro de réservation est aussi cherché. |
| L'assistant du back-office affichait de mauvaises heures de réservation. | Secondes Unix lues comme des millisecondes. | Conversion dans `info.bookings`. |

Effet sur la caisse : son filtre « jour » est désormais calculé à l'heure du restaurant et non plus en UTC, donc plus juste d'une ou deux heures autour de minuit.

Tests : `internal/modules/bookings/list_filters_test.go`, `postgres_integration_test.go` (recherche en minuscules sur un seul jour) ; back-office `src/services/__tests__/reservationsService.test.ts`.

**Rectificatif du même jour.** La fiche ne proposait encore que les tables déjà attribuées : `getBookingAvailability` lisait un niveau de trop dans la réponse de l'API et renvoyait toujours une liste vide. Corrigé et testé, sur `staging` et `main`.

## 2. API du back-office (lots 1 à 3)

Code : `internal/modules/bookings/service_plan.go` (routes, SQL), `internal/modules/bookingcore/tables/service_plan.go` (placement, fonction pure). Toutes les routes sont sous `/bookings`, réservées au personnel connecté, bornées à son établissement.

| Route | Rôle |
|---|---|
| `GET /bookings/day?date=AAAA-MM-JJ` | Toute la journée locale en un appel : services ouverts, réservations (client, tables, garantie, habitudes), tables fermées ce jour-là. |
| `GET /bookings/calendar?from=…&to=…` | Un résumé par jour (couverts attendus, capacité, demandes en attente, réservations à placer). 62 jours au plus. |
| `PUT /bookings/plan/tables` | Attribue des tables à plusieurs réservations, tout ou rien : poser, échanger, retirer, annuler. Contrôle sur l'état final ; `409 table_conflict` si une table est prise. |
| `POST /bookings/plan/auto-place` | Placement automatique d'un service (§3). |
| `PATCH /bookings/{id}/customer-profile` | Note de l'équipe et repère VIP du client (§5). |
| `PATCH /bookings/{id}/reschedule` | Existante ; accepte en plus `location_ids` (tables) et `force` (créneau complet, B2). |

Les réservations qui attendent encore la carte de leur client (`awaiting_guarantee`) n'apparaissent pas dans la journée : elles ne sont pas prises.

Choix :

- **Heures.** Les listes sont en secondes Unix, l'écran les affiche à l'heure du restaurant (`timezone` de la réponse), jamais à celle du navigateur.
- **Créneau complet (B2).** À la création, le personnel n'a jamais été bloqué. À la modification, l'API refuse (`slot_unavailable`), l'écran prévient, et un second envoi avec `force` passe. L'historique garde `over_capacity`. Le parcours en ligne n'a pas ce champ.
- **Blocages et préavis en ligne** ([reservation-tables-v2.md](reservation-tables-v2.md) §6) : ils ne concernent jamais le personnel.
- **Messages au client.** Il n'est prévenu que si la date, l'heure, le nombre de couverts ou ses coordonnées changent. Une note, une durée ou une table changée ne lui envoie plus rien. **Vaut aussi pour la caisse**, qui appelle la même route.

### Défaut corrigé : première heure du service refusée

`CheckCapacityForWindow` comparait une heure UTC aux heures d'ouverture locales, et appliquait la dernière heure de réservation au départ au lieu de l'arrivée. Déplacer une réservation vers la première heure du service (19 h 00 en hiver, pour une ouverture à 19 h 00) était refusé, depuis la caisse aussi. Corrigé dans `rangeCovers`, testé par `range_covers_test.go`.

## 3. Plan de table et placement automatique

L'équipe prépare le service depuis l'onglet « Plan de table » : les réservations à gauche, la salle à droite.

- **Glisser** une réservation sur une table, ou **toucher l'une puis l'autre** (tablette, téléphone). Les tables libres passent au vert, les trop petites en orange, les prises s'effacent.
- Déposer sur la table d'une autre réservation **échange** les deux quand c'est possible.
- Un groupe trop grand pour une table prend les tables réunies connues (`location_combinations`) ; « Réunir des tables » en ajoute d'autres à la main.
- Tout est enregistré tout de suite ; **« Annuler »** revient en arrière, geste après geste (30 au plus, jusqu'à la fermeture de la page).

Bouton **« Placement automatique »** (`auto-place`) :

1. il place les réservations confirmées du service affiché qui n'ont pas de table, du plus grand groupe au plus petit, sur la table la plus juste (ou dans l'ordre choisi par l'établissement) ;
2. il ne touche ni aux tables choisies par l'équipe, ni aux clients installés, ni à l'autre service, ni aux demandes en attente de réponse ;
3. s'il reste des réservations sans table et qu'en déplacer d'autres suffirait, il l'indique et propose **« Réorganiser les tables »**. Seules les réservations placées automatiquement bougent alors.

| # | Décision | Pourquoi |
|---|---|---|
| B5 | Le bouton marche aussi quand l'établissement gère ses réservations « par couverts ». | La demande est de préparer la soirée, pas de changer de mode. |
| B6 | Réorganiser est possible le jour même, contrairement au placement automatique en ligne (jamais le jour même). | C'est l'équipe qui le demande, pour ce service, et elle voit le résultat. |
| B7 | Une table placée par le bouton ne bloque pas un changement d'heure en mode « par couverts » : si elle est prise à la nouvelle heure, elle est libérée. | L'équipe ne l'a pas choisie elle-même. |
| B8 | Aucun message au client quand sa table change. | Il ne connaît pas sa table. |

## 4. Écrans du back-office

Menu « Réservations » : **Journée** (page d'accueil), **Calendrier**, **Liste complète**, Paramètres, Widget.

- **Journée** (`/reservations/day`) : service affiché par défaut = celui en cours, ou le plus chargé un autre jour ; couverts attendus sur la capacité ; bandeau « à traiter » (demandes en attente et absences à facturer, toutes dates) ; trois vues : liste par heure d'arrivée, plan de table, planning.
- **Planning** : tables en lignes, heures en colonnes. Glisser vers le haut ou le bas change la table ; vers la gauche ou la droite, l'heure, après confirmation puisque le client est prévenu. Un clic dans le vide ouvre une réservation à cette heure sur cette table.
- **Nouvelle réservation** : dans l'ordre d'un appel, combien, quand, qui. Places libres affichées sur chaque créneau, client retrouvé par son numéro ou son nom, table facultative.
- **Fiche** : actions selon le statut, table, client, garantie, historique. L'annulation demande « Facturer l'annulation ? » quand le délai gratuit est dépassé et que la carte est enregistrée ; rien n'est prélevé sans ce choix.
- **Calendrier** : le mois montre le remplissage, la semaine le détail par service.
- **Liste d'attente** (si activée dans les paramètres) et **feuille de service** à imprimer.

La page se rafraîchit toutes les 20 secondes, et après chaque action. Pas de WebSocket : le back-office n'en a pas.

Code : `src/pages/reservations/{Day,Calendar,List}.tsx`, `src/components/reservations/day/`, logique testée dans `src/lib/bookings/`.

## 5. Habitudes des clients (lot 3)

Visites, absences, annulations et dernière venue sont calculées à partir des réservations de l'établissement, sans rien stocker. Une réservation confirmée dont la date est passée compte comme une visite.

- **Note de l'équipe** (`customer.team_note`, 255 caractères) et **VIP** (`customer.vip`) : migration **257**. Reprises à chaque venue et sur la feuille de service. Sans la migration, `GET /bookings/day` renvoie `customer_profile: false` et l'écran ne les propose pas.
- La note n'utilise **pas** `customer_additional_info` : la caisse y écrit le complément d'adresse, à chaque commande et même vide. La note aurait été effacée à la commande suivante.
- L'historique note qu'une note ou un repère VIP a changé, jamais le texte de la note.

Les allergies n'ont pas de champ dédié : ce sont des données de santé, qui demandent un accord explicite du client. À décider avant d'en ajouter un.

## 6. Mise en service

1. Migrations à appliquer : **257** (note et VIP), et celles des lots précédents si elles manquent encore : 248, 250, 256. L'API démarre sans elles, les fonctions concernées restent éteintes.
2. API avant back-office : les nouveaux écrans appellent les routes du §2.

Tests : `go test ./internal/modules/bookings/... ./internal/modules/bookingcore/...` ; sur Postgres, `TestServicePlan_Postgres` (journée, échange, conflit, placement, réorganisation, annulation, créneau complet, note). Back-office : `src/lib/bookings/*.test.ts`, `src/components/reservations/day/day.test.tsx`.
