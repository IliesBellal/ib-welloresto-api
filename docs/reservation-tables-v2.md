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

## 3. Moteur de placement : remplissage, couverts minimum, fermetures, capacité

S'applique en mode « tables » (lot E). En mode couverts, seule la fin de la surréservation (§3.5) change quelque chose.

### 3.1 Type de remplissage

Réglage `table_fill_mode` de `PUT /bookings/settings` (relu dans `GET /bookings/settings`). Un changement ne vaut que pour les placements suivants : rien n'est déplacé.

| Valeur | Libellé | Choix, dans l'ordre |
|---|---|---|
| `best_fit` (défaut) | Remplir au mieux | Le moins de places vides → le moins de tables → la solution qui laisse libres le plus de combinaisons → le moins de trous dans le service → identifiant. Une combinaison de deux tables de 2 passe donc avant une table de 6 pour 4 personnes. |
| `avoid_joining` | Éviter de rapprocher des tables | Une table seule si une convient ; une combinaison seulement sinon (comportement d'avant). |
| `priority` | Ordre de priorité | La première table de l'ordre (salle puis table) qui suffit ; sinon la première combinaison. Seuls les couverts minimum protègent les grandes tables. |

Moteur : `bookingcore/tables/place.go` (`FillMode`, `candidate.better`), déterministe, tests `TestPlaceFillModes`, `TestPlacePriority`, `TestPlaceBestFitKeepsCombinations`.

### 3.2 Ordre de priorité et couverts minimum

`GET /bookings/settings/table-priority` : salles actives puis tables dans l'ordre, avec `seats`, `walk_in_only`, `booking_min_covers` et le type de remplissage. `PUT` (permission « paramètres de réservation ») reçoit la même liste : rang = position, `booking_min_covers` 0 = aucun. Une table rangée dans une autre salle que la sienne, ou d'un autre établissement : `400 unknown_table`, rien n'est écrit. Une salle ou une table absente de la liste garde son rang.

**Couverts minimum** : la table n'est proposée en ligne et placée automatiquement qu'à partir de ce nombre de personnes, combinaisons comprises si une de leurs tables l'exige. Le personnel peut y placer qui il veut.

### 3.3 Fermetures à la réservation

Une salle ou une table fermée reste au plan et en caisse ; elle n'est plus proposée en ligne ni placée automatiquement, et les combinaisons qui la contiennent sont écartées. Le personnel peut toujours y placer quelqu'un à la main (avertissement à l'écran, lot 5).

| Route | Effet |
|---|---|
| `GET /bookings/closures` | Fermetures en cours ou à venir (et toutes les « chaque année »), avec le nom de la salle ou de la table et l'auteur. |
| `POST /bookings/closures` | `{floor_id` **ou** `location_id, starts_on, ends_on, yearly, label}` (back-office : dates locales, bornes comprises, `ends_on` absent = sans limite) ou `{…, scope: "today" \| "open_ended"}` (caisse : pour aujourd'hui / à partir d'aujourd'hui sans limite, date du jour de l'établissement). |
| `DELETE /bookings/closures/{id}` | Réouverture ; la ligne est gardée (`deleted_at`, `deleted_by`). |

« Chaque année » : mois et jour seulement, période de moins d'un an, à cheval sur le Nouvel An possible (terrasse du 1er novembre au 31 mars).

À la fermeture, sous le verrou de capacité, les réservations confirmées à venir (400 jours) placées sur une table concernée un jour fermé :
- **placées automatiquement** : replacées ailleurs, ou « à placer » s'il n'y a plus de place ;
- **placées par le personnel** : gardées ; la fiche renvoie `closed_location_ids` (alerte « Table fermée »).

Réponse : `{closure, effects: {replaced, needs_placement, staff_kept}}` (identifiants), pour afficher « N réservations à replacer ». À la réouverture, les réservations « à placer » de la période sont retentées (`effects.replaced`). Chaque déplacement est noté (`booking_auto_placed` / `booking_needs_placement` avec `trigger: "closure:<id>"` ou `"reopen:<id>"`).

Accès : gestion courante (comme le choix des tables), sans permission de paramétrage, la caisse devant pouvoir fermer une table pour la soirée.

### 3.4 Capacité en mode « tables »

Le nombre de places d'un créneau est celui des tables **ouvertes** ce jour-là (tables « sans réservation » comprises, puisqu'elles servent aussi) ; la capacité saisie par plage ne sert plus et `GET /bookings/settings` renvoie `table_seats` pour l'afficher en lecture seule. Pas de rythme d'arrivée pour l'instant. Les créneaux restent filtrés par l'existence d'une table libre pour le groupe.

### 3.5 Fin de la surréservation

La migration `251_remove_overbooking` replie le pourcentage dans la capacité de chaque plage (40 places + 10 % → 44, arrondi vers le bas), puis le met à 0 : le nombre de réservations acceptées en ligne ne change pas. L'API ignore `overbooking_percent` à l'écriture et le renvoie à 0 (les anciennes caisses restent compatibles).

### 3.6 Déploiement

1. Migration `250_booking_placement` (colonnes `table_fill_mode`, `booking_priority`, `booking_min_covers`, table `booking_closures`). Sans elle l'API marche comme avant (remplir au mieux, aucune fermeture) ; enregistrer un autre type de remplissage, l'ordre ou une fermeture répond `409 placement_migration_pending`.
2. Migration `251_remove_overbooking`, **avant** l'API : sinon les établissements qui avaient un pourcentage perdent ces places en ligne jusqu'à la migration.
3. API.

### 3.7 Décisions

| # | Décision | Pourquoi |
|---|---|---|
| P1 | Couverts minimum dans une colonne, pas dans `attributes`. | Les anciens clients du plan réécrivent `attributes` en entier et l'effaceraient. |
| P2 | Fermetures écartées de tout choix automatique, personnel compris (`SuggestTables`) ; seul le choix manuel passe outre. | Une table fermée proposée par la suggestion serait une contradiction à l'écran. |
| P3 | Placement du personnel jamais déplacé par une fermeture. | Règle du lot E : le choix du personnel n'est jamais touché, seulement signalé. |
| P4 | Ordre stocké dans `floors.booking_priority` et `locations.booking_priority`. | Indépendant de l'ordre d'affichage du plan (`location_order`), qui sert de départage. |
| P5 | Capacité en mode « tables » = places des tables ouvertes, tables « sans réservation » comprises. | Elles accueillent aussi des clients ; les exclure du total donnerait un service plus petit que la salle. Le placement en ligne, lui, ne les utilise pas. |
| P6 | Fermeture et réouverture par la caisse sans permission de paramétrage. | Fermer une table cassée pour la soirée est un geste de service. |

## 4. Réorganisation des réservations placées automatiquement

### 4.1 Règle

Quand le placement d'une réservation ne trouve aucune table libre, le moteur cherche s'il peut **déplacer d'autres réservations** pour en libérer. Il retient la solution qui en déplace **le moins possible**. Il n'y a pas d'autre limite que le temps de calcul. Le client ne connaît jamais son numéro de table : un déplacement ne change rien pour lui.

Réservations déplaçables (`tables.Busy.Movable`, fixé dans `LoadTableSnapshot`) :
- confirmées, et toutes leurs tables attribuées automatiquement (`assigned_by = 'auto'`) ;
- **jamais le jour même** : la date locale de la réservation déplacée doit être après aujourd'hui. Une réservation pour ce soir ne fait donc jamais bouger personne, puisque celles qui la chevauchent sont du même jour ;
- jamais une réservation dont le personnel a choisi une table, ni une commande ouverte.

Une réservation déplacée :
- reste dans **sa salle** ;
- va sur des tables libres pendant **toute sa durée** ;
- suit les règles en ligne : ni table fermée ce jour-là, ni table réservée au passage, ni sous le minimum de couverts ;
- ne bouge qu'une fois par calcul (pas de va-et-vient) ; une chaîne de déplacements reste possible.

### 4.2 Moteur

`tables.Reorganize` (pur, `bookingcore/tables/reorganize.go`) : recherche par nombre de déplacements croissant (1, 2, …). À chaque étape, on essaie les tables et combinaisons possibles de la demande dans l'ordre du type de remplissage ; les réservations gênées doivent être déplaçables et sont replacées à leur tour (le moins de places vides d'abord). Déterministe. Budget : 50 000 essais et 500 ms ; au-delà, rien n'est déplacé et on fait comme avant (« à placer », ou créneau non proposé). Tests : `TestReorganize*`, dont 400 salles aléatoires où chaque plan trouvé est vérifié (aucune table prise deux fois, salle gardée, places suffisantes, réservations fixes intactes).

### 4.3 Où elle s'applique

- **Créneaux en ligne** et créneaux de la caisse : un créneau est proposé si une réorganisation existe (budget de 500 ms commun à tous les créneaux du jour ; épuisé, les créneaux restants ne sont proposés que si une table est libre).
- **Placement automatique** (`PlaceBooking`) : création en ligne ou par le personnel, acceptation, empreinte enregistrée, fermeture d'une table, réouverture. Les déplacements et le placement sont écrits dans la même transaction, sous le verrou de capacité de l'établissement : tout ou rien. Une réservation qui a changé entre-temps fait tout annuler (« à placer »).

### 4.4 Bouton « Placement automatique »

`POST /bookings/{booking_id}/auto-place` (gestion courante, caisse comprise) : place une réservation confirmée comme le ferait la réservation en ligne, réorganisation comprise. Réponse `{booking, placed, needs_placement, moved}`. Refus :
- `409 table_mode_off` : mode couverts ;
- `409 not_confirmed` : réservation non confirmée ;
- `409 staff_tables` : la réservation a des tables choisies par l'équipe. Les retirer d'abord : le bouton ne défait jamais un choix du personnel.

Le jour même, le bouton n'utilise que les tables libres (règle 4.1).

### 4.5 Historique

- Réservation déplacée : `booking_moved` `{from_location_ids, to_location_ids, for_booking_id, combination_id?, trigger?}`, source `system`.
- Réservation placée grâce aux déplacements : `booking_auto_placed` avec `moved_booking_ids`.
- `trigger` : `manual` (bouton), `closure:<id>`, `reopen:<id>`.

Pas de nom du client dans le journal : l'écran affiche le numéro de la réservation pour laquelle on a déplacé.

### 4.6 Décisions

| # | Décision | Pourquoi |
|---|---|---|
| R1 | Pas de plafond de déplacements, le moins possible, budget de 500 ms. | Décision d'Ilies : le jour même étant exclu, la salle n'est pas encore préparée, et le client ne voit pas sa table. |
| R2 | La réorganisation vaut pour tout placement automatique, y compris une réservation saisie par le personnel sans table. | Le placement automatique doit donner le même résultat partout ; seuls des jours futurs sont touchés. |
| R3 | Le bouton refuse une réservation qui a des tables choisies par l'équipe. | Règle du lot E : un choix du personnel n'est jamais défait automatiquement. |
| R4 | Les réservations « à placer » ne bloquent pas la réorganisation. | Elles n'occupent aucune table et sont déjà signalées à l'équipe. |
| R5 | Pas de passe d'optimisation la veille pour l'instant. | Décision d'Ilies ; à revoir sur les chiffres (`booking_moved`, « à placer »). |

## 5. Écrans

### 5.1 Back-office (`wello-back-office`, branche `staging`)

Réservations › Paramètres, carte « Placement automatique par table » et, en mode « tables » :
- **Type de remplissage** : trois choix avec leur explication ; enregistré tout de suite (`PUT /bookings/settings` avec `table_fill_mode`).
- **Ordre de priorité et couverts minimum** : salles puis tables à glisser (ou flèches), minimum de couverts par table (vide = aucun, pas plus que les places). L'ordre ne s'affiche qu'en mode « Ordre de priorité » ; le minimum, toujours.
- **Fermetures à la réservation** : liste (période, motif, auteur), « Fermer une salle ou une table » (du / au, sans limite, chaque année, motif), « Rouvrir ». Après l'enregistrement, le message reprend `effects` : réservations déplacées, à replacer, gardées par l'équipe.
- **Créneaux** : places en lecture seule en mode « tables » ; champ de surréservation supprimé.

Fiche réservation : alerte « Table fermée » (`closed_location_ids`) ; bouton « Placement automatique » pour une réservation confirmée à placer ou sans table, sans table choisie par l'équipe ; historique des déplacements (`booking_moved`) et de leur origine.

### 5.2 Caisse (`wello_resto_flutter`) — fait le 2026-12-21 (`staging`)

Branché, mêmes routes que le back-office :
- historique de la fiche : `GET /bookings/{booking_id}/history` (libellés : voir `bookingHistory.ts` du back-office) ;
- fermeture d'une salle ou d'une table depuis le plan : `POST /bookings/closures` avec `scope: "today"` (« pour aujourd'hui ») ou `"open_ended"` (« sans limite »), `DELETE /bookings/closures/{id}` pour rouvrir, `GET /bookings/closures` pour l'afficher ; message « N réservations à replacer » d'après `effects` ;
- alerte « Table fermée » sur la fiche (`closed_location_ids`) et avertissement quand l'équipe choisit une table fermée : `GET /bookings/availability/{date}` renvoie `closed_location_ids`, les tables fermées ce jour-là (mode « tables ») ;
- bouton « Placement automatique » : `POST /bookings/{booking_id}/auto-place` ;
- `overbooking_percent` vaut toujours 0 : le réglage peut disparaître de la caisse.

Ce qui a été fait côté caisse :
- fiche réservation : section HISTORIQUE (du plus récent au plus ancien, noms des tables lus dans `GET /bookings/availability/{date}` quand le journal cite une table qui n'est pas celle de la réservation) ; l'historique de l'empreinte n'est plus répété dans le bloc empreinte ;
- alerte « Table fermée » et bouton « Placement automatique » (même condition que le back-office : confirmée, aucune table posée par l'équipe, à placer ou avec une suggestion) ;
- écran d'attribution des tables : tables fermées ce jour-là listées sous le plan, confirmation avant d'y placer la réservation ;
- plan de salle en consultation, mode « tables » seulement : « Fermer à la réservation » (cette table ou toute la salle ; « Pour aujourd'hui » ou « Sans limite ») et « Rouvrir » pour une fermeture active aujourd'hui (y compris une période datée posée depuis le back-office). Les périodes datées et « chaque année » restent dans le back-office.

Non fait : aucun réglage de surréservation n'était affiché en caisse, rien à retirer.

## 6. Blocage ponctuel des réservations en ligne et préavis minimum (2026-12-25)

Demande d'Ilies, après comparaison avec Zenchef : pouvoir passer un service ou des heures en « complet », ou réduire les couverts, à une date précise. Les réglages de §1 sont hebdomadaires et les fermetures de §3.3 ne visent que des salles et des tables, en mode « tables ».

### 6.1 Règle

Un blocage (`booking_blocks`, migration 256) vaut du `starts_on` au `ends_on` (dates locales, bornes comprises), toute la journée ou de `time_from` à `time_to` (heures locales, **fin non comprise** : complet de 20 h à 21 h laisse 21 h réservable), en mode couverts comme en mode tables.

| `kind` | Effet sur les créneaux en ligne |
|---|---|
| `full` « Complet » | L'arrivée à cette heure est affichée indisponible (« Complet » sur le site). |
| `closed` « Fermé » | Les créneaux disparaissent. L'emporte sur `full`. |
| `limit` « Limiter » | Pas plus de `max_covers` couverts présents en même temps pendant la plage, réservations déjà prises comprises ; le plus petit plafond gagne, et n'ajoute jamais de places. |

- **L'équipe n'est jamais bloquée** : ni ses créneaux, ni la saisie, ni le déplacement d'une réservation ne lisent les blocages.
- **Les réservations existantes ne bougent pas.** Un client qui modifie la sienne garde son heure tant qu'il ne vient pas plus nombreux.
- Un blocage est posé sous le verrou de capacité : une réservation en ligne simultanée passe avant, ou le voit.
- Erreur de lecture des blocages : journalisée, rien n'est bloqué.

Moteur : `bookingcore/blocks.go` (`BlocksOn`, `LoadBlocks`), appliqué dans `ComputeSlots` par `SlotParams.Blocks`, rempli par `reservation.buildComputedAvailability` seulement.

### 6.2 Routes

Même accès que les fermetures (gestion courante, caisse comprise, sans permission) :
- `GET /bookings/blocks` : blocages en cours ou à venir ;
- `POST /bookings/blocks` : `{starts_on, ends_on?, time_from?, time_to?, kind, max_covers?}` ; refus `400` `block_dates`, `block_past`, `block_times`, `block_covers`, avec un `message` en français ;
- `DELETE /bookings/blocks/{id}` : réouverture, la ligne est gardée (`deleted_at`, `deleted_by`) ;
- `PUT /bookings/blocks/slots` : `{date, slots: [{time_from, time_to}], state: "full" | "limit" | "open", max_covers?}` ferme, réduit ou rouvre des créneaux d'un jour en une fois. Le dernier geste l'emporte : ce qui couvrait ces créneaux ce jour-là est retiré, et un blocage plus long (toute la journée, plusieurs jours) est découpé pour garder le reste. Les créneaux qui se touchent ne font qu'un blocage. Refus `400` `block_no_slot` en plus de ceux du `POST`. Renvoie `blocks`, comme le `GET`.

Les autres appareils sont prévenus par `bookings_updated`.

### 6.3 Caisse

Onglet Réservation, sous la date : blocages et fermetures du jour affiché, avec « Rouvrir », et « Bloquer les réservations ». Cette fenêtre sert dans le feu de l'action (choix d'Ilies, 2026-12-25) : une date avec flèches, comme celle de l'onglet, les créneaux du jour (couverts présents / places) à sélectionner un par un ou par service, puis « Fermer les réservations », « Réduire la capacité » ou « Rouvrir » (`PUT /bookings/blocks/slots`). « Fermer » pose un `full` : le site affiche « Complet ».

« Plusieurs jours » ouvre l'ancienne fenêtre (période, journée ou heures), pour les congés : elle pose un `closed` ou un `limit` par `POST /bookings/blocks`. Les salles et les tables se ferment depuis le plan de salle (§3.3). Pas encore d'écran dans le back-office.

### 6.4 Déploiement

Migration `256_booking_blocks` puis API, ordre indifférent : sans elle, aucun blocage et `409 blocks_migration_pending` à la création.

### 6.5 Préavis minimum

`min_booking_notice_minutes` était enregistré par le back-office mais ignoré : 60 minutes en dur. Il s'applique maintenant aux créneaux en ligne (60 par défaut, 0 = aucun), au-delà du jour même aussi, avec le jour de l'établissement. Les créneaux de la caisse gardent 60 minutes. Le site de réservation masque encore de lui-même les créneaux à moins de 60 minutes (`MIN_NOTICE_MINUTES`) : un préavis plus court n'y a pas d'effet tant qu'il ne lit pas `merchant.min_booking_notice_minutes`, maintenant renvoyé par `GET /rsv/{slug}/open-hours`.

### 6.6 Limites connues

- La liste d'attente n'est pas rattachée à une date : le site la propose dès qu'un jour n'a aucun créneau, « Fermé » compris.
- Pas de plafond d'arrivées par créneau (rythme de la cuisine) : reporté par Ilies.
