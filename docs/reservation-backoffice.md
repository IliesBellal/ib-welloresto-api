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
