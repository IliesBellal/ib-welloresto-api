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

---

## 2. Historique de chaque réservation

### 2.1 Règle

Toute action sur une réservation est notée dans `booking_events` (migration 059), dans la même transaction que l'action quand il y en a une. Le journal ne contient **aucune donnée personnelle du client** : des identifiants (`customer_id`, tables, motif) et des écarts seulement. Le nom, le téléphone et l'e-mail vivent sur la fiche client ; l'anonymiser anonymise donc la réservation, ses commandes et son historique. La note de la réservation n'est jamais recopiée (`comment_changed: true` seulement).

L'écriture passe par un point de sauvegarde (`bookingevents.Log`) : un échec du journal ne fait jamais échouer l'action, ni la transaction qui l'entoure sous Postgres.

### 2.2 Événements

| Événement | Quand | Source | Métadonnées |
|---|---|---|---|
| `booking_created` | Toute création (`bookingcore.CreateBooking`) | `pos` / `backoffice` (personnel), `public` (en ligne) | `status`, `party_size`, `booking_date_from/to` (UTC, RFC 3339), `channel` (`staff`, `web`, `widget`), `customer_id` |
| `booking_accepted` | Demande acceptée par le personnel ; ou confirmée automatiquement après l'enregistrement de la carte (`source: system`, `auto: true`) | personnel / `system` | `previous_status` |
| `booking_denied` | Demande refusée | personnel | `previous_status`, `deletion_reason_id` |
| `booking_cancelled` | Annulation par le personnel, le client en ligne, par SMS, à l'expiration d'une demande ou d'une carte non enregistrée (existait) | personnel / `public` / `system` | `previous_status`, `deletion_reason_id`, `late_cancellation`, `reason` |
| `booking_modified` | Modification par le personnel ou le client en ligne | personnel / `public` | Écarts `{from, to}` : `booking_date_from/to`, `party_size`, `customer_id`, `status`, `location_ids` ; `comment_changed` |
| `booking_tables_changed` | Tables choisies par le personnel (seulement si elles changent) | personnel | `from_location_ids`, `to_location_ids` |
| `booking_auto_placed`, `booking_needs_placement` | Placement automatique (lot E, existait) | `system` | tables, combinaison, motif |
| `booking_seated`, `booking_completed`, `no_show` | Arrivée, départ, absence (existait) | personnel / `system` | `previous_status` |
| `booking_message_sent` | Message remis au prestataire (Brevo) | `system` | `kind` (`confirmation`, `reminder`, `modification`, `cancellation`, `reconfirmation`), `channel` (`email`, `sms`), `provider_message_id` |
| `guarantee_*`, `waitlist_*`, `sms_*`, `order_customer_kept` | Empreinte, liste d'attente, réponses SMS, commande liée (existaient) | — | — |

**Personnel : caisse ou back-office.** Le middleware d'authentification dépose l'en-tête `X-App-Source` dans le contexte (`models.ContextAppSource`) ; `bookingevents.StaffSource(ctx)` donne `backoffice` pour le back-office, `pos` sinon. L'acteur est l'identifiant du membre du personnel. Avant ce lot, toutes les actions étaient notées `pos`, y compris celles du back-office.

### 2.3 Lecture

`GET /bookings/{booking_id}/history` (mêmes droits que la lecture de la réservation) :

```json
{ "status": "ok", "events": [
  { "id": "bev_…", "event_type": "booking_modified", "source": "backoffice",
    "actor_id": "usr_…", "actor_name": "Marie Martin",
    "metadata": { "party_size": { "from": 2, "to": 4 } },
    "created_at": "2026-12-21T18:02:11Z" } ] }
```

Du plus ancien au plus récent ; `actor_name` est le nom du membre du personnel (vide pour le client et les actions automatiques) ; `404` pour une réservation d'un autre établissement. Index facultatif : migration `249_booking_events_booking_index` (la lecture marche sans).

Back-office : bloc « Historique » de la fiche réservation (il remplace celui de l'empreinte, dont les événements y figurent). Caisse : au lot 5.

### 2.4 Bug corrigé au passage

La modification en ligne (`POST /rsv/{slug}/booking/{number}/update`) vérifiait les places pour le nouveau nombre de couverts mais n'enregistrait que la date et le statut : le changement de couverts et de note était perdu sans message. Les deux sont maintenant enregistrés (couverts à 0 ou note absente : inchangés), avec les mêmes bornes de couverts qu'à la création.

### 2.5 Décisions

| # | Décision | Pourquoi |
|---|---|---|
| J1 | Identifiants et écarts seulement, jamais le nom, le téléphone, l'e-mail ni le texte de la note. | L'anonymisation de la fiche client suffit (RGPD), sans repasser sur le journal. |
| J2 | Le journal ne bloque jamais l'action (point de sauvegarde, erreur ignorée et journalisée). | Une réservation perdue coûte plus qu'une ligne d'historique manquante. |
| J3 | Messages notés à la remise au prestataire, pas à la livraison. | La livraison arrive plus tard par webhook (`outbound_messages`) ; l'historique dit ce qui a été envoyé. |
| J4 | Actions sans effet (accepter une réservation déjà confirmée, mêmes tables) non notées. | L'historique reste lisible. |
| J5 | Expiration d'une demande : `booking_cancelled` avec `reason: pending_expired` (existant), pas de nouvel événement. | Même effet pour le client et le carnet. |
