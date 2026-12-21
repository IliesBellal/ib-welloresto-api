# Réservation — créneaux, placement et historique (suite du lot E)

Suite de [reservation-tables.md](reservation-tables.md) (lot E, placement automatique par table). Décisions prises par Ilies le 2026-12-21, livrées dans cet ordre :

1. Horaires : les créneaux de réservation ne modifient plus les horaires d'ouverture (§1).
2. Historique de chaque réservation (§2).
3. Moteur : type de remplissage, couverts minimum, fermetures de salles et de tables, capacité calculée à partir des tables, fin de la surréservation (§3).
4. Réorganisation des réservations placées automatiquement (§4).
5. Écrans du back-office, puis de la caisse (§5). La caisse attend le code du lot E côté caisse, pas encore poussé sur `staging`.

---

## 1. Horaires d'ouverture et créneaux de réservation

### 1.1 Problème corrigé

Une plage `hours_of_operation` porte à la fois les horaires d'ouverture (`day_of_week_from/to`, `hour_from`, `hour_to`, lus aussi par la caisse, ScanNOrder, la livraison et Uber Eats) et les réglages de réservation (`booking_capacity`, `first_booking_time`, `last_booking_time`). Les deux écrans du back-office s'écrasaient :

- **Réservations › Paramètres › Horaires** envoyait `hour_from` / `hour_to` = première / dernière heure de réservation, désactivait toutes les plages puis les recréait : un restaurant ouvert de 12:00 à 14:30 avec une dernière réservation à 13:30 devenait « ouvert » jusqu'à 13:30. Une plage du lundi au vendredi était envoyée une fois par jour avec le même identifiant : seul le dernier jour restait.
- **Établissement › Horaires d'ouvertures** envoyait `first_booking_time` / `last_booking_time` à vide (la réservation reprenait toute la plage) et affichait un second champ « couverts ».

### 1.2 Règles

| | Établissement › Horaires d'ouvertures | Réservations › Paramètres › Créneaux |
|---|---|---|
| Jours, heures d'ouverture, ajout / suppression de plage | oui | non (lecture seule) |
| Réservations acceptées, première / dernière heure, places | non | oui |
| Lien vers l'autre écran | « Modifier les créneaux de réservation » (module Réservation) | « Modifier les horaires d'ouverture » |

- **API, réservations** (`PUT /bookings/settings/hours`, `BookingWindowPatch`, `internal/modules/bookings/hours_window.go`) : met à jour les champs de réservation des plages existantes, par `id`, sans désactiver ni créer de plage. Champ absent = inchangé ; heure `""` = vide (la plage d'ouverture fait foi). Première et dernière heure comprises dans la plage d'ouverture (une plage qui passe minuit est un seul service), première ≤ dernière. Ligne sans `id` ignorée (ancien écran). Erreurs : `hour_not_found` (404), `invalid_booking_time`, `booking_time_outside_opening`, `booking_time_order` (400), avec un `message` en français.
- **API, ouverture** (`/pos/settings/hours_of_operations`, `internal/modules/pos/repository.go`) : une mise à jour garde les champs de réservation qu'elle n'envoie pas (`COALESCE`). Une création prend ceux envoyés (l'écran reporte ceux de la plage d'origine), sinon 0 place. Après chaque écriture, `normalizeBookingWindows` remet à vide une première ou dernière heure de réservation sortie de la plage.
- **Réservations acceptées : non** (`hours_of_operation.bookings_enabled`, migration 248) : la plage reste ouverte mais n'est proposée ni en ligne ni dans les disponibilités de la caisse, et un déplacement de réservation vers elle est refusé. Le personnel peut toujours saisir une réservation à la main. Lu par `openinghours.BookingsEnabledSQL` (`to_jsonb`) : sans la migration, toutes les plages acceptent des réservations.
- **Réservations hors des nouveaux horaires** (`GET /bookings/settings/hours/outside`, `hours_outside.go`) : après un enregistrement des horaires d'ouverture, le back-office liste les réservations à venir (400 jours, 200 au plus) dont l'heure d'arrivée ne tombe plus dans aucune plage valide. Rien n'est annulé ni déplacé.
- **Site de réservation** (`GET /rsv/{slug}/open-hours`, `reservation.GetOpenHours`) : une plage couvre tous ses jours (avant : seul le premier jour d'une plage du lundi au vendredi), les jours réservables ne comptent que les plages qui acceptent des réservations, les horaires affichés restent ceux d'ouverture.

### 1.3 Déploiement

1. Migration `248_hours_bookings_enabled` (rejouable) **avant** l'API : sans elle, enregistrer « Réservations acceptées : non » échoue.
2. API puis back-office. Un ancien back-office ne peut plus modifier les horaires d'ouverture depuis l'écran des réservations (lignes sans `id` ignorées, heures d'ouverture jamais écrites).

### 1.4 Décisions

| # | Décision | Pourquoi |
|---|---|---|
| H1 | Les plages se créent et changent d'heures uniquement dans les horaires d'ouverture. | Une seule source pour l'ouverture, lue par la caisse, ScanNOrder et Uber Eats. |
| H2 | Première et dernière heure de réservation gardées, dans la plage d'ouverture. | Ouvert jusqu'à 15:00 avec une dernière réservation à 13:45, c'est courant. |
| H3 | « Réservations acceptées : non » par plage (colonne `bookings_enabled`). | Avant, il fallait supprimer la plage, ce qui fermait aussi l'établissement. |
| H4 | Nouvelle plage sans plage d'origine : 0 place, avec un message dans le back-office. | Pas de valeur inventée (avant : 20). En mode tables, les places viennent des tables (§3). |
| H5 | Réservations hors des nouveaux horaires signalées, jamais annulées. | Le restaurateur décide : prévenir le client ou garder la réservation. |
