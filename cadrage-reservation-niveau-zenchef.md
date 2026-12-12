# Module de réservation — cadrage « au niveau de Zenchef »

| | |
|---|---|
| **Objet** | Ce qu'il manque au module de réservation pour tenir face à Zenchef, et comment le construire sans risque |
| **Statut** | Plan final du 2026-12-11. **Lot A codé le 2026-12-11** (non commité, migration 236 à jouer — `docs/robustesse-alertes.md` §8-9) ; B à F pas commencés. Décisions d'Ilies des 2026-12-10 et 2026-12-11 ; types vérifiés sur les DDL de production et de staging (`migrations/ddl/`, 2026-12-11). Rapatrié de la branche `claude/lucid-volta-cmag3x`, qui n'est plus utilisée : la suite se fait sur `staging` |
| **Pour coder** | Une fiche par lot (§6), à suivre telle quelle : elles font foi pour l'implémentation. Ce document garde la vue d'ensemble et le pourquoi |
| **Suit** | `cadrage-fonctionnel-reservation-welloresto.md` (v0.6), `cadrage-technico-fonctionnel-lot1.md` |
| **Dépôts touchés** | `ib-welloresto-api`, `wello_resto_flutter` (caisse), `wello-back-office`, `luxury-table-booking` (site de réservation) |

---

## 0. Décisions

| # | Décision | Pourquoi |
|---|---|---|
| D1 | Les **combinaisons de tables** sont calculées automatiquement depuis le plan de salle, et le restaurateur peut les corriger (en retirer, en ajouter). À réévaluer après les premiers établissements pilotes. | Rien de plus à paramétrer que le plan déjà dessiné. |
| D2 | L'**empreinte bancaire** est une **carte enregistrée** (Stripe SetupIntent), pas un montant bloqué. | Un blocage expire au bout d'environ 7 jours (§4.1) : inutilisable pour une réservation à plusieurs semaines, et incompatible avec D3. |
| D3 | Le **prélèvement** est **manuel uniquement**, depuis la caisse ou le back-office, et peut être fait **plusieurs jours après** le service. | Ne jamais prélever un client venu qu'on aurait oublié de marquer installé. |
| D4 | **Délai maximum de prélèvement** : Ilies a demandé « le maximum que Stripe propose ». Stripe n'impose **aucune limite** pour une carte enregistrée (§4.1). **7 jours après l'heure de la réservation** (décision d'Ilies, 2026-12-11) ; au-delà, la carte est supprimée. | Il faut une limite à nous : données de carte gardées le moins longtemps possible, et plus un prélèvement est tardif, plus il est contesté ou bloqué par la banque. Le restaurant décide en général le lendemain ; un prélèvement tardif surprend le client et attire les litiges. |
| D5 | **Stripe indisponible** au moment de la réservation : la réservation est **acceptée sans empreinte**, signalée en caisse, et l'équipe WelloResto est alertée. | Ne pas perdre un client à cause d'une panne qui n'est pas la sienne. |
| D6 | **Aucune commission** WelloResto sur les prélèvements (pas d'`application_fee_amount`). Les frais Stripe restent à la charge du restaurant (paiement sur son propre compte). | Décision commerciale. Les frais Stripe sont à préciser dans l'offre. |
| D7 | **Pas de permission dédiée** pour prélever ou libérer une empreinte, mais **chaque action est tracée** : qui, quand, depuis quel écran, quel montant, quel résultat. | Simplicité pour l'établissement, sans perdre la trace d'une action qui touche à l'argent. |
| D8 | Les **alertes à l'équipe WelloResto** partent **par e-mail**, à une adresse donnée par une **variable d'environnement** (`OPS_ALERT_EMAIL`). | Une panne silencieuse (SMS non envoyés, Stripe en erreur) ne doit pas durer des jours. |
| D9 | Une **commande ouverte sur une table réservée appartient au client de la réservation** : sa fidélité progresse, ses récompenses s'appliquent, et il reçoit la demande d'avis Google. | Demande d'Ilies. |
| D10 | **Aucune action ne doit pouvoir faire tomber l'API**, et **chaque repli est signalé** (au restaurant s'il peut agir, à l'équipe sinon). | Demande d'Ilies, valable pour tout le module et au-delà. |
| D11 | Un **prélèvement d'empreinte** réussi est enregistré comme une **commande clôturée** portant **une ligne de frais** et un paiement Stripe : il passe par la caisse (ticket, chaîne fiscale, clôture du jour du prélèvement), et le client reçoit son ticket par e-mail. Un remboursement ou un litige perdu donne un avoir. | Décision d'Ilies (2026-12-11). Tout l'argent encaissé suit le même chemin. |
| D12 | L'**annulation tardive** est traitée comme une absence : même frais, libellé différent (« Frais de non-présentation » / « Frais d'annulation tardive »). | Décision d'Ilies (2026-12-11). |
| D13 | Les **frais d'une commande** deviennent des **lignes de frais** (table `order_fees`), chacune avec son taux de TVA, à la place du champ `orders.delivery_fees`. Livré **avant** l'empreinte, en deux parties : C1 (la table et ses lecteurs, seule partie dont l'empreinte a besoin), puis C2 (la livraison passe en lignes), §6. **C2 reporté** (Ilies, 2026-12-12) : projet à part, après la mise en production du plan. | Projet d'Ilies de rendre les frais de livraison plus propres ; nécessaire pour D11. |
| D14 | Le client **coche une case d'acceptation** de la politique d'empreinte ; le texte exact et l'heure sont enregistrés. La commande de frais n'entre ni dans la fidélité, ni dans la demande d'avis, ni dans les statistiques client. | Décision d'Ilies (2026-12-11). |
| D15 | Le frais d'empreinte a **sa propre catégorie de TVA, à 10 %**, créée par migration (`tva_categories.tva_id = -2`, type `NO_SHOW`, absente des listes de taux des produits). Aucun réglage par établissement. Le taux est dans la catégorie, pas dans le code : le changer, c'est modifier cette ligne ; les commandes déjà créées gardent leur taux figé. | Décision d'Ilies (2026-12-11) : 10 %, on reste là-dessus pour le moment. |
| D16 | **Tout le plan est codé et recetté avant la mise en production** : API, caisse, back-office, site de réservation, widget et site vitrine partent ensemble. Empreinte et placement par table restent éteints par défaut à la mise en service, puis s'activent établissement par établissement. | Décision d'Ilies (2026-12-11). |
| D17 | Un **widget de réservation** s'intègre sur le site du restaurant, comme celui de Zenchef, et il est montré sur le site vitrine (page Réservation), branché sur l'établissement 2. Réglages dans le back-office, mesure d'audience dans la page Analyse, pas d'extension WordPress, code prêt pour d'autres langues (français seul au lancement). Fiche : `docs/reservation-widget.md` (lot F). | Décisions d'Ilies (2026-12-11). |

Les propositions suivantes ont été présentées le 2026-12-10 sans objection ; elles sont retenues sauf avis contraire :

- placement automatique sur **la plus petite table qui convient**, puis la plus petite combinaison (§3.5) ;
- **repli sur le mode actuel « par couverts »** quand le plan de salle est inutilisable ou que le calcul échoue (§3.7) ;
- **verrou par établissement** pendant la vérification et la création d'une réservation (§3.7) ;
- **demande d'avis Google ouverte aux abonnés Réservation** (sans ScanNOrder), et déclenchée aussi par une réservation terminée (§2.5) ;
- **mise en route progressive** du placement par tables, établissement par établissement (§3.6).

---

## 1. Écart avec Zenchef (2026-12-10)

Comparé aux fonctions de Zenchef décrites sur ses pages et ses notes de version 2026.

| Fonction | Zenchef | WelloResto aujourd'hui | Où c'est traité |
|---|---|---|---|
| Empreinte bancaire / prépaiement | Oui, par service et par expérience | Absent | §4 (empreinte) ; acompte plus tard |
| Disponibilité par table, combinaisons, placement automatique | Oui | Disponibilité calculée en couverts par plage horaire, placement manuel | §3 |
| Rappel + reconfirmation | Oui | Rappel 24 h avant (délai codé en dur) ; réponse OUI/NON traitée mais **SMS de demande jamais envoyé** (`SendReconfirmation`) | Hors de ce cadrage, petit chantier à part |
| Avis après la visite | Oui, publiables sur Google / TripAdvisor | Demande d'avis Google pour les commandes seulement, et seulement avec ScanNOrder ; `SendPostVisit` jamais appelé | §2.5 |
| Fiche client (allergies, tags, préférences) | Oui, tags automatiques depuis mai 2026 | Note, anniversaire, nombre de commandes et de réservations, total dépensé | Plus tard |
| Campagnes e-mail / SMS | Oui | En conception (`docs/campagnes-marketing.md`) | Chantier existant |
| Widget intégrable | Oui | Absent | Lot F |
| Réserver avec Google, Instagram, langues | Oui | Page `/restaurant/:slug` en français uniquement | Plus tard ; code prêt pour d'autres langues au lot F |
| Statistiques (no-show, sources, remplissage) | Oui | Aucune | Lot F : onglet « Réservation » de la page Analyse (audience, canaux, sources, statuts, absences) ; remplissage plus tard |
| Expériences prépayées, bons cadeaux | Oui | Absent | Plus tard |
| Assistant téléphonique IA | Option payante | Absent | Plus tard |

Avantage propre à WelloResto : la caisse est dans le même système. La dépense réelle du client est visible à son arrivée, et la réservation devient une commande sans ressaisie.

---

## 2. Client de la réservation sur la commande (D9)

### 2.1 Existant

À la création d'une commande en caisse sur des tables, `order_life_cycle.CreateOrder` appelle `BookingsService.AutoSeatForOrder` (`internal/modules/bookings/auto_hooks.go`) :

1. `FindConfirmedBookingForAutoSeat` cherche une réservation **`confirmed`** attribuée à l'une de ces tables, dont la plage `[début − 30 min ; fin + 30 min]` contient l'heure actuelle ;
2. la réservation passe `seated` et reçoit `order_id` ;
3. `AttachBookingCustomerToOrder` pose le client de la réservation sur la commande **si elle n'en a pas** (ajouté le 2026-11-30, `docs/fidelite-parcours-et-cadeaux.md` §10.6).

La commande close compte alors pour la fidélité du client et peut déclencher la demande d'avis Google (`internal/modules/reviewrequests`).

### 2.2 Ce qui ne marche pas

| Cas | Effet |
|---|---|
| Réservation **installée à la main** (`PATCH /bookings/{id}/seat`) avant l'ouverture de la commande | Le crochet ne cherche que `confirmed` : ni lien, ni client. Probablement le cas le plus courant. |
| Réservation sans table attribuée, ou commande ouverte sur une autre table | Ni lien, ni client. |
| Tables changées après l'ouverture (`POST /orders/{id}/update`) | Le crochet ne joue qu'à la création. |
| Client installé depuis la liste d'attente | Jamais relié (`booking_waitlist` ne porte ni table ni commande). |
| Fidélité | Le client est posé **après** la création : le calcul du prix de la création ne le connaît pas. Les récompenses ne s'appliquent qu'à la modification suivante, et la caisse ne les affiche pas au premier envoi. |
| Demande d'avis | Exige `subscriptions.scannorder_enabled` : **jamais envoyée** à un établissement abonné à la seule réservation. Réglage (lien Google, activation) uniquement dans la page ScanNOrder du back-office. E-mail obligatoire en ligne, **facultatif en caisse** : une réservation prise par téléphone sans e-mail ne déclenche rien. |

### 2.3 Règle cible

> Une commande ouverte sur une table dont une réservation `confirmed` ou `seated` (sans commande liée) couvre l'heure actuelle, de 30 min avant le début à la fin prévue, appartient au client de cette réservation, sauf si la caisse a déjà choisi un autre client.

Si deux réservations couvrent la même table (créneaux dos à dos), la plus proche de l'heure actuelle l'emporte (règle actuelle).

### 2.4 Mise en œuvre

**Caisse (Flutter) — le client connu dès le premier article.**

- `GET /locations` : `models.LocationBooking` (`internal/models/orders_model.go`) gagne le client de la réservation (`customer_id`, prénom, nom, téléphone, e-mail), et le statut `seated` sans commande est inclus.
- À l'ouverture d'une nouvelle commande sur une table réservée, si `CustomerSession` est vide, la caisse la remplit avec le client de la réservation et affiche « Réservation de Jean Dupont · 4 couverts ». Le personnel peut retirer ou changer le client.
- Le calcul du prix connaît donc le client dès le premier article : le bandeau des récompenses (`LoyaltyRewardsBanner`) s'affiche tout de suite.

**API — filet de sécurité** (anciennes versions de la caisse, ScanNOrder, cas oubliés) :

- `FindConfirmedBookingForAutoSeat` accepte aussi `seated` sans `order_id`, sur la plage de la règle §2.3 ;
- le crochet est aussi appelé par `UpdateOrder` quand les tables de la commande changent ;
- liste d'attente : « Installer » demande la table (facultatif). `booking_waitlist` gagne `location_id` et `seated_at` ; le crochet rattache aussi le client d'une entrée installée sur cette table depuis moins de 30 min ;
- une commande qui a déjà un autre client n'est jamais modifiée : événement `order_customer_kept` dans `booking_events`, sans alerte.

Le crochet reste « fire-and-forget » : une erreur ne fait jamais échouer la commande, elle est enregistrée dans `diagnostic_events` (§5).

### 2.5 Demande d'avis Google

- **Abonnement** : la condition devient « module ScanNOrder **ou** Réservation actif » (`scannorder_enabled OR bookings_enabled`).
- **Réglage** : le stockage ne bouge pas (`scannorder_settings.review_request_enabled`, `google_review_url`, ligne créée à la demande). Le même bloc « Demande d'avis Google » est affiché dans Réservations › Paramètres et dans la page ScanNOrder.
- **Réservation sans commande** : une réservation `completed` (ou `seated` dont l'heure de fin est passée), avec e-mail, sans commande close éligible, devient candidate. `review_requests` gagne `booking_id` (nullable, unique). Délai, plage horaire et plafond d'un envoi par client tous les 90 jours inchangés : un client ne reçoit jamais deux demandes pour la même visite. Jamais pour `no_show`, `cancelled`, `denied`.
- **SMS** : plus tard, en option facturée (compteur `merchantsms`).

### 2.6 Tests

Intégration Postgres pour chaque ligne du tableau §2.2 : client posé, commande déjà dotée d'un client non modifiée, réservation hors plage ignorée, demande d'avis envoyée une seule fois (commande + réservation de la même visite).

---

## 3. Disponibilité par table, combinaisons, placement automatique (D1)

### 3.1 Principes

- **Zéro réglage nouveau obligatoire.** Le moteur se sert du plan déjà dessiné : tables, places, positions, rotation, obstacles (`POST /locations/plan/publish`).
- **Jamais de refus silencieux.** Quand le moteur ne trouve pas de table, la réservation est refusée en ligne (créneau non proposé) ou acceptée « à placer » (personnel, surréservation) — jamais perdue.
- **Repli automatique** sur le mode actuel par couverts dès que quelque chose ne va pas (§3.7).

### 3.2 Données

| Donnée | Détail |
|---|---|
| Attribut de table **« Réservée au passage »** | `walk_in_only`, dans `locations.attributes`, **faux par défaut**. Une table cochée n'est jamais proposée en ligne ; le personnel peut toujours y placer une réservation. Nommé en négatif exprès : un attribut absent (ancienne donnée, ancien client) vaut « réservable ». |
| Table `table_combinations` | `merchant_id`, `floor_id`, ensemble trié de 2 ou 3 `location_id`, `seats` (somme des places, modifiable), `source` (`auto` / `manual`), `enabled`, dates. |
| Réglage `bookings_settings.table_mode` | `covers` (mode actuel, défaut) ou `tables`. |
| Réservation | `booked_location` gagne `assigned_by` (`auto` / `staff`) : une attribution faite à la main n'est jamais changée automatiquement. |

### 3.3 Calcul des combinaisons

Fait **après** la publication du plan, hors de sa transaction : un échec ne bloque jamais la publication (combinaisons inchangées, événement `table_combinations_failed`, alerte équipe).

Deux tables sont **voisines** si :

- elles sont dans la même salle (`floor_id`) ;
- l'écart entre leurs bords (rectangles tournés) est au plus la moitié du plus petit côté de la plus petite des deux — règle relative, car le plan n'est pas à l'échelle ;
- le segment entre leurs centres ne traverse aucun obstacle de type mur, bar, escalier, pilier, caisse, porte ou plante.

Une **combinaison** = 2 tables voisines, ou 3 tables en chaîne (A–B, B–C). Au plus 200 combinaisons par établissement (les plus petites en places d'abord), pour borner le calcul.

À chaque publication : les combinaisons `auto` sont recalculées ; une combinaison `auto` que le restaurateur a désactivée **reste désactivée** si les mêmes tables existent encore ; les combinaisons `manual` sont gardées tant que leurs tables existent.

**Éditeur du back-office** : liens en pointillés entre les tables combinées. Un clic permet de désactiver le lien ou de changer le nombre de places ; « Combiner » sur 2 ou 3 tables sélectionnées crée une combinaison `manual`.

### 3.4 Disponibilité (mode `tables`)

Pour un créneau et un nombre de couverts N :

1. **Plafond actuel** : la capacité par plage horaire (`hours_of_operation.booking_capacity`, surréservation comprise) reste vérifiée — c'est le rythme de la cuisine.
2. **Simulation de placement** sur la durée de la réservation (`ResolveDurationMinutes`) :
   - les réservations actives qui chevauchent la durée gardent leurs tables ; celles sans table sont placées d'abord, de la plus grande à la plus petite ;
   - pour le jour même, une table avec une commande ouverte est occupée jusqu'à l'ouverture de la commande + la durée par défaut ;
   - le créneau est proposé s'il reste une table libre de N places ou plus, sinon une combinaison libre ;
   - en ligne, les tables `walk_in_only` sont exclues.

**Personnel** : jamais bloqué. Sans table, avertissement en caisse puis réservation « à placer ».

**Surréservation** (`overbooking_percent > 0`) : si la simulation échoue mais que le plafond en couverts, surréservation comprise, le permet, la réservation en ligne est acceptée « à placer ».

### 3.5 Placement automatique

À la confirmation (acceptation automatique ou acceptation par le personnel) :

1. la plus petite table libre de N places ou plus ;
2. sinon la plus petite combinaison libre ;
3. à égalité, celle dont la plage libre colle le mieux à la durée (moins de trous dans la soirée).

À la modification (heure ou couverts), les tables actuelles sont gardées si elles conviennent et restent libres ; sinon nouveau placement. Sans table : « à placer », notification en caisse. Le personnel change toujours les tables en caisse (`PATCH /bookings/{id}/locations`, qui passe `assigned_by` à `staff`).

### 3.6 Mise en route

- Back-office, Réservations › Paramètres : interrupteur « Placement automatique par table » (`table_mode`), avec un contrôle de préparation : au moins une table avec des places, sinon interrupteur grisé et explication.
- Établissements existants en `covers` ; activation sur quelques pilotes avant d'en faire le défaut des nouveaux établissements.

### 3.7 Sans risque

| Situation | Ce qui se passe | Restaurant | Équipe |
|---|---|---|---|
| Deux réservations simultanées sur la dernière table | Vérification, création et placement dans **une seule transaction**, sous `pg_advisory_xact_lock` par établissement. Aujourd'hui la disponibilité est vérifiée hors transaction (`reservation.CreateReservation`) : deux réservations simultanées peuvent prendre la dernière place, **à corriger aussi en mode `covers`**. | — | — |
| Plan inutilisable (aucune table avec des places) | Mode `covers` pour cet établissement, affiché dans les réglages. | Message dans les réglages | — |
| Erreur ou calcul de plus de 2 s | Mode `covers` pour cette demande ; réservation acceptée si le plafond le permet, marquée « à placer ». | Pastille « à placer » | Alerte (`booking_table_engine_failed`) |
| Aucune table au placement | Réservation « à placer », jamais refusée après coup. | Notification + pastille | — |
| Panique dans le moteur | Rattrapée (§5.2), même repli que l'erreur. | Pastille « à placer » | Alerte |

---

## 4. Empreinte bancaire (D2 à D7)

### 4.1 Mécanisme Stripe

| | Montant bloqué (`capture_method=manual`) | **Carte enregistrée (`SetupIntent`) — retenu** |
|---|---|---|
| Ce que voit le client | Le montant bloqué sur son compte | Rien |
| Prélever | Capture du montant bloqué | Paiement « hors session » du montant prévu |
| Annuler | Libération du blocage | Suppression de la carte enregistrée |
| Durée | 7 jours en général pour un paiement en ligne ; jusqu'à environ 30 jours en « autorisation prolongée », selon le réseau de la carte et l'activité, avec des frais | Pas de limite imposée par Stripe ; la carte reste utilisable tant qu'elle est valide |

Stripe prévient qu'un paiement hors session peut quand même exiger une nouvelle validation par la banque du client : il faut un parcours de rattrapage (§4.5, lien de paiement).

**Connect.** Les paiements ScanNOrder sont des *direct charges* sur le compte Express de l'établissement (`docs/stripe-connect-scannorder.md`). L'empreinte suit le même modèle : client Stripe, SetupIntent et prélèvement créés **sur le compte connecté** (`Stripe-Account`). L'argent arrive sur le compte du restaurant, sous son nom.

### 4.2 Prérequis

Compte Stripe Connect actif (`charges_enabled`). L'activation, aujourd'hui dans la page ScanNOrder, est aussi proposée depuis Réservations › Paramètres (même compte, même parcours `POST /integrations/scannorder/onboarding`). Sans compte actif, l'interrupteur « Empreinte bancaire » est grisé avec un bouton « Activer les paiements ».

### 4.3 Réglages (back-office, `bookings_settings`)

| Réglage | Défaut |
|---|---|
| `guarantee_enabled` | faux |
| `guarantee_amount_per_person_cents` | aucun, obligatoire à l'activation |
| `guarantee_min_party_size` | 1 (empreinte demandée dès 1 couvert) |
| `guarantee_free_cancellation_hours` | 24 |

Pas de réglage de TVA : le frais utilise la catégorie dédiée (D15).

Le texte de la politique est **généré** à partir de ces valeurs, jamais saisi librement : « En cas d'absence ou d'annulation moins de 24 h avant, 20 € par personne pourront être prélevés, au plus tard 7 jours après la réservation. » Affiché avant la saisie de la carte, dans l'e-mail de confirmation et sur la page de la réservation.

### 4.4 Parcours client (site de réservation)

1. Choix du créneau et coordonnées, comme aujourd'hui ; si l'empreinte s'applique, texte de la politique et **case d'acceptation obligatoire** (D14).
2. Si l'empreinte s'applique, la réservation est créée au statut **`awaiting_guarantee`** (nouveau) : elle **occupe le créneau** (`IsActiveForConflict`, `ActiveStatusesSQL`) mais n'apparaît pas dans les listes de la caisse.
3. Création du client Stripe sur le compte connecté, puis **Stripe Checkout `mode=setup` intégré à la page** (`ui_mode=embedded`) pour ce client : formulaire fourni par Stripe, 3-D Secure compris, carte enregistrée pour un usage hors session, sans quitter le parcours, widget compris (lot F, `docs/reservation-widget.md` §5). Métadonnées `channel=booking_guarantee`, `booking_id`, `merchant_id`.
4. Retour sur la page de la réservation, qui attend la confirmation. Source de vérité : Stripe.
   - Webhook `checkout.session.completed` (aiguillé par `channel`, comme `posQREvent` et `customerAccountEvent` dans `internal/webhook/stripe/service.go`) → lecture du SetupIntent → empreinte `active` (marque et 4 derniers chiffres de la carte gardés pour l'affichage) → réservation `confirmed`, ou `pending` si l'acceptation automatique est coupée → message de confirmation habituel.
   - Si le webhook tarde, la page de retour demande à l'API, qui interroge Stripe elle-même.
5. Abandon : sans confirmation 15 min après la création, la réservation est annulée par le système et le créneau libéré. Avant d'annuler, la tâche interroge Stripe (une session payée mais un webhook perdu ne doit jamais annuler une réservation valable).

**Modification par le client** : la carte est gardée ; le montant suit le nombre de couverts (montant par personne figé à la réservation). **Annulation par le client** : avant le délai gratuit, empreinte libérée ; après, réservation `cancelled` avec `late_cancellation = true`, empreinte prélevable. Avec les valeurs par défaut (annulation en ligne possible jusqu'à 48 h avant, `cancel_booking_limit_offset_hours` ; délai gratuit de 24 h), une annulation en ligne n'est jamais tardive : l'annulation tardive passe par le personnel (fiche D §7.5).

### 4.5 Actions du personnel (caisse et back-office)

Fiche de la réservation : « Empreinte Visa •••• 4242 — active ». Aucune permission dédiée (D7).

| Action | Quand | Détail |
|---|---|---|
| **Prélever** | Réservation `no_show`, ou annulée tardivement, jusqu'à 7 jours après l'heure de la réservation (D4) | Montant proposé = montant par personne × couverts ; modifiable **à la baisse seulement**. Fenêtre de confirmation avec le montant. Paiement hors session, clé d'idempotence `bkg-guarantee-{booking_id}-{tentative}`, sans `application_fee_amount` (D6). Une fois payé : commande clôturée avec une ligne de frais (D11, §4.8). E-mail au client : montant, motif, établissement, ticket en pièce jointe. |
| **Libérer** | Tant que l'empreinte est active | Suppression de la carte sur le compte connecté, rien n'est prélevé. |
| **Envoyer un lien de paiement** | Prélèvement refusé parce que la banque demande une validation | Checkout `mode=payment` du même montant, sur le modèle de `customer_accounts/payment_link.go`, envoyé par e-mail ou SMS. |
| **Réessayer** | Prélèvement refusé (fonds insuffisants, carte refusée) | Au plus 3 tentatives, motif affiché. |
| **Rembourser** | Après un prélèvement | Remboursement Stripe, avoir émis à la confirmation de Stripe (§4.8). |

Le bouton est désactivé pendant un prélèvement en cours : jamais deux prélèvements pour la même réservation.

Back-office, liste des réservations : filtre « Empreintes à traiter » (absences et annulations tardives avec une empreinte active).

### 4.6 Cycle de vie automatique

| Événement | Empreinte |
|---|---|
| Réservation `completed` (le client est venu) | Libérée tout de suite |
| Annulée dans les délais, refusée (`denied`), abandon du paiement | Libérée |
| Absence ou annulation tardive non prélevée 7 jours après | Libérée (tâche quotidienne), événement `guarantee_expired` |

### 4.7 Traçabilité (D7)

- Table **`booking_guarantees`** : réservation, établissement, statut (`awaiting`, `active`, `unavailable`, `charge_pending`, `charged`, `charge_failed`, `requires_action`, `released`, `expired`, `refunded`, `disputed`), montant par personne figé, politique figée (texte accepté, heure d'acceptation, délai gratuit), compte Stripe, client Stripe, SetupIntent, moyen de paiement, marque et 4 derniers chiffres, montant prélevé et remboursé, commande de frais, échéance. Table **`booking_guarantee_attempts`** : chaque tentative (PaymentIntent, montant, résultat, code de refus, auteur, écran). **Jamais de numéro de carte.**
- **`booking_events`** : nouveaux types `guarantee_requested`, `guarantee_saved`, `guarantee_unavailable`, `guarantee_charge_attempted` (auteur, montant, écran), `guarantee_charged`, `guarantee_charge_failed` (code de refus Stripe), `guarantee_payment_link_sent`, `guarantee_released` (auteur ou système, motif), `guarantee_expired`. Nouvelle source `backoffice` à côté de `pos`, `system`, `sms`, `public`.
- Historique visible sur la fiche de la réservation en caisse et au back-office : « Prélevé 40 € par Marie le 14/12 à 10:12 depuis le back-office ».

### 4.8 Comptabilité (D11 à D14)

Un prélèvement réussi crée, **après la confirmation de Stripe**, une **commande clôturée** :

- canal (`order_source`) **`RESERVATION`**, nouveau ; client de la réservation ; aucun article ;
- **une ligne de frais** (`order_fees`, lot C) « Frais de non-présentation » ou « Frais d'annulation tardive », au taux de la catégorie dédiée (D15, 10 %), figé à la création ;
- un paiement `STRIPE` portant l'identifiant du PaymentIntent, rattaché au rapport Z de la première caisse fermée ensuite (comme les paiements ScanNOrder) ;
- ticket émis, chaîne fiscale, clôture du **jour du prélèvement** ; ticket envoyé au client par e-mail ;
- création **idempotente** par PaymentIntent ; si elle échoue alors que Stripe a encaissé : nouvelle tentative toutes les 10 minutes et alerte à l'équipe, jamais de remboursement automatique ;
- remboursement ou litige perdu → **avoir** ;
- exclue de la fidélité, de la demande d'avis Google, des statistiques client (nombre de commandes, panier moyen) et de la production.

Détail : [`docs/reservation-empreinte.md`](docs/reservation-empreinte.md) §8.

### 4.9 Sans risque (D5, D10)

| Situation | Ce qui se passe | Restaurant | Équipe |
|---|---|---|---|
| Stripe ne répond pas (délai 10 s) ou refuse la création | Réservation acceptée **sans empreinte** (D5), empreinte `unavailable`. | Pastille « Sans empreinte » | Alerte (`guarantee_stripe_unavailable`) |
| Webhook en retard | La page de retour interroge Stripe via l'API. | — | — |
| Webhook perdu | La tâche d'expiration interroge Stripe avant d'annuler. | — | Alerte si incohérence |
| Prélèvement sans réponse | `charge_pending`, réglé par `payment_intent.succeeded` / `payment_intent.payment_failed`, ou relu chez Stripe au bout de 10 min. | « Prélèvement en cours » | Alerte si encore en attente après 1 h |
| Même événement Stripe reçu deux fois | Traitement idempotent (statut déjà posé = rien). | — | — |
| Prélevé, mais commande de frais non créée | Nouvelle tentative toutes les 10 min, idempotente. | — | Alerte (`guarantee_order_creation_failed`) |

### 4.10 Plus tard

- **Réservation prise par téléphone** : bouton « Demander une empreinte » qui envoie au client un lien (Checkout `mode=setup`) par SMS ou e-mail. La réservation reste confirmée, avec la pastille « Empreinte demandée ».
- **Acompte** déduit de l'addition : un vrai encaissement, à faire entrer dans la chaîne fiscale.
- **Empreinte par service** (seulement le samedi soir, par exemple).

---

## 5. Robustesse et alertes (D8, D10)

### 5.1 Existant

- **Requête HTTP** : une panique est rattrapée par `middleware/logging.go` (réponse 500, le serveur continue).
- **Tâches planifiées** : `cron.Recover` et `cron.SkipIfStillRunning` (`cmd/api/tasks.go`).
- **Journal** : `diagnostics.Record` écrit dans `diagnostic_events` sans jamais bloquer (`docs/DIAGNOSTIC_EVENTS.md`). **Personne n'est prévenu** : c'est une table, pas une alerte. Table présente en production ; absente de staging jusqu'au 2026-12-11 (migration 182 rangée dans `done/` sans avoir été jouée), créée ce jour-là par Ilies.
- **Goroutines** : 69 lancements `go …` dans 26 fichiers (2026-12-11), pas tous protégés — par exemple `mailer.SendAsync`. En Go, une panique dans une goroutine non protégée **arrête toute l'API, pour tous les établissements** ; le `recover` du middleware HTTP ne la voit pas.
- **Échecs silencieux** : l'échec d'un envoi d'e-mail n'est écrit que par `log.Printf` (`internal/infrastructure/mailer/service.go`).

### 5.2 Règles

1. **Toute goroutine** passe par un lanceur protégé (`safego.Go(name, fn)`) : rattrape la panique, la journalise avec la pile, écrit `panic_recovered` (sévérité `error`) dans `diagnostic_events`. Appliqué à toutes les goroutines, pas seulement à la réservation.
2. **Tout appel externe** (Stripe, Brevo, Redis, Google) a un délai maximum et un repli défini. L'échec d'un message (e-mail, SMS) ne fait jamais échouer l'action qui l'a déclenché.
3. **Idempotence** de chaque tâche et de chaque paiement : un redémarrage ne renvoie pas un message, ne prélève jamais deux fois (modèle `reminder_sent_at`, clés d'idempotence Stripe).
4. **Échecs rendus visibles** : les échecs d'envoi Brevo (e-mail, SMS), les erreurs de crochet, les replis du moteur de tables et les indisponibilités Stripe écrivent un événement `diagnostic_events`.
5. **Deux destinataires** :
   - **le restaurant**, pour ce sur quoi il peut agir : notification et pastille en caisse (« à placer », « sans empreinte », « prélèvement refusé ») ;
   - **l'équipe WelloResto**, pour ce qu'il faut corriger chez nous : §5.3.

### 5.3 Alerte e-mail à l'équipe (D8)

- **Variable** `OPS_ALERT_EMAIL` (optionnelle : absente, avertissement au démarrage via `config.LogStartupEnv` et aucun e-mail, comme `docs/startup-env-warnings.md`).
- **Tâche toutes les 15 min** : lit les `diagnostic_events` de sévérité `error` pas encore signalés (`alerted_at` nul), les regroupe par type et établissement (nombre, première et dernière occurrence, un exemple), envoie **un seul e-mail** via le mailer existant, puis pose `alerted_at`.
- **Pas de répétition** : un même type pour un même établissement n'est pas re-signalé pendant 6 h (les occurrences restent comptées dans le journal).
- **Rien quand tout va bien.**
- **Environnement dans le sujet** (`[prod]`, `[staging]`, tiré de `ENV`) : les tâches tournent sur tous les environnements, et staging produit des erreurs sans gravité.
- Un échec d'envoi de l'alerte elle-même reste dans les logs (`alerted_at` non posé, nouvelle tentative au passage suivant).

Exemples d'alertes : moteur de tables en repli, Stripe indisponible, envois Brevo refusés (crédit épuisé, clé invalide), tâche planifiée en échec à chaque passage, panique rattrapée.

---

## 6. Découpage

| Lot | Fiche à suivre pour coder | Contenu | Pourquoi dans cet ordre |
|---|---|---|---|
| **A — Robustesse** | [`docs/robustesse-alertes.md`](docs/robustesse-alertes.md) | `safego` sur toutes les goroutines (69 lancements au 2026-12-11), échecs Brevo dans `diagnostic_events`, `alerted_at` + tâche d'alerte e-mail, verrou par établissement à la création de réservation (mode `covers`) | Prérequis de tout le reste (D10), petit, sans risque fonctionnel |
| **B — Client de la réservation** | [`docs/reservation-client-commande.md`](docs/reservation-client-commande.md) | §2 : caisse qui remplit le client, crochet étendu, liste d'attente, demande d'avis ouverte à la réservation | Petit, effet immédiat sur la fidélité et les avis ; la partie API part sans attendre une version de la caisse |
| **C1 — Lignes de frais : table et lecteurs** | [`docs/lignes-de-frais.md`](docs/lignes-de-frais.md), partie C1 | D13 : table `order_fees` ; chaque lecteur d'argent ajoute les lignes autres que la livraison à `orders.delivery_fees`. Aucune commande existante n'a de ligne : aucun résultat passé ne peut changer | Seule partie dont le lot D a besoin ; risque faible |
| **C2 — Livraison en lignes** | [`docs/lignes-de-frais.md`](docs/lignes-de-frais.md), partie C2 | La livraison devient une ligne : écriture unique, rétro-remplissage, lecteurs sur `order_fees` seul, sans changer une empreinte fiscale passée | **Reportée** (Ilies, 2026-12-12) : projet à part après la mise en production du plan, à lancer quand un nouveau type de frais sera nécessaire. Sans effet visible au lancement, risquée (chaîne fiscale, rapports passés). Seul l'alignement de la TVA de livraison au prix passe dans le lot D |
| **D — Empreinte** | [`docs/reservation-empreinte.md`](docs/reservation-empreinte.md) | §4 | Le plus attendu commercialement. Codable en parallèle de C ; mise en service après C1 |
| **E — Tables** | [`docs/reservation-tables.md`](docs/reservation-tables.md) | §3, en pilote | Le plus lourd ; s'appuie sur la refonte du plan de salle déjà livrée (obstacles, publication par lot) |
| **F — Widget** | [`docs/reservation-widget.md`](docs/reservation-widget.md) | Widget à coller sur le site du restaurant (D17) : réglages dans le back-office, mesure d'audience dans la page Analyse, démonstration sur la vitrine (établissement 2), code prêt pour d'autres langues | Après D : le widget reprend tout le parcours, empreinte comprise |
| **Dernier — CGV** | — | Mention de la politique d'empreinte dans les CGV de WelloResto (Q3) | En dernier, avant la mise en production |

Chaque fiche se lit seule : contexte, décisions, fichiers et fonctions à modifier, migrations, routes, écrans, replis, tests, critères d'acceptation et liste de contrôle. Les numéros de migration y sont indicatifs : prendre le suivant libre au moment du code (235 est déjà prise sur `origin/staging`).

**Ordre** : A, B, C1, D, E, F, puis les CGV (C2 reporté après la mise en production, 2026-12-12). Tout part en production ensemble (D16) : l'ordre sert au code et à la recette sur staging. La mise en production joue les migrations dans l'ordre des lots, puis déploie l'API, le back-office, le site de réservation, la caisse et le site vitrine.

Petits chantiers à part, déjà repérés : envoi de la demande de reconfirmation (`SendReconfirmation`) et délai du rappel réglable ; message après la visite (`SendPostVisit`).

### Migrations prévues (numéros attribués au moment du code, après 235)

| Lot | Migration |
|---|---|
| A | `diagnostic_events.alerted_at`, `ops_alerts_sent` — écrite : `migrations/todo/236_ops_alerts` |
| B | `booking_waitlist.location_id`, `seated_at`, `order_id` ; `review_requests.booking_id` (`order_id` facultatif) |
| C1 | `order_fees` (sans rétro-remplissage) |
| C2 | rétro-remplissage de `order_fees` depuis `orders.delivery_fees` — reporté avec C2 |
| D | réglages d'empreinte dans `bookings_settings` ; `bookings.late_cancellation` ; `booking_guarantees`, `booking_guarantee_attempts` ; canal `RESERVATION` dans `chk_orders_order_source` ; catégorie de TVA `-2` (D15). Statut `awaiting_guarantee` : rien en base (`bookings.status` est un `varchar(20)` sans contrainte) |
| E | `table_combinations` ; `booked_location.assigned_by` ; `bookings_settings.table_mode` ; `bookings.needs_placement` |
| F | `booking_widget_settings` ; `rsv_events`, `rsv_booking_attributions` |

Chacune avec son `.down`, le code tolérant leur absence au déploiement (modèle de la migration 182).

Types (DDL du 2026-12-11, identiques en production et en staging) : `orders.order_id`, `bookings.booking_id`, `locations.location_id`, `floors.id`, les colonnes de `booked_location` et `stripe_payments.order_id` sont des `integer` ; `merchant_id` est un `varchar(64)` partout ; `booking_waitlist.id` et `booking_waitlist.customer_id` sont des `varchar(64)`, comme `review_requests.order_id` ; `orders.cash_register_id` est un `varchar(11)`. Les fiches s'y conforment.

---

## 7. Points ouverts

| # | Question | Pour |
|---|---|---|
| Q1 | ~~Délai maximum de prélèvement~~ : **7 jours** (Ilies, 2026-12-11), D4. | — |
| Q2 | Taux de TVA des frais de livraison : le calcul du prix prend le taux le plus élevé du panier, le ticket et les rapports la catégorie -1. **Catégorie -1** (Ilies, 2026-12-11 ; décision « TVA figée » du 2026-10-04, `docs/TVA_FIGEE_LIGNES_COMMANDE.md`) : le lot D aligne le calcul du prix dessus (prévu en C2, repris par D quand C2 a été reporté le 2026-12-12). **Remplacé le 2026-12-12** après vérification réglementaire : taux le plus élevé des lignes de la commande (décision d'Ilies du 2026-12-12, `docs/reservation-empreinte.md` §16.5), au prix comme au ticket. | — |
| Q3 | Mention de la politique d'empreinte dans les CGV de WelloResto (le restaurant fixe sa politique, WelloResto l'exécute) : **en dernier**, avant la mise en production (Ilies, 2026-12-11). | — |
| Q4 | ~~Autres types de frais~~ : pas besoin pour l'instant (Ilies, 2026-12-11). | — |

---

## Sources

- Stripe — [Place a hold on a payment method](https://docs.stripe.com/payments/place-a-hold-on-a-payment-method), [Extended authorization](https://docs.stripe.com/payments/extended-authorization), [Save a card and charge it later](https://docs.stripe.com/payments/cards/save-and-reuse), [The Setup Intents API](https://docs.stripe.com/payments/setup-intents)
- Zenchef — [Release notes](https://zenchef.com/release-notes), [Payment solutions](https://www.zenchef.com/solution/payment-solutions), [Guest profiles](https://www.zenchef.com/solution/guest-profiles-restaurant), [Reviews](https://www.zenchef.com/solution/reviews-restaurant), [Call AI](https://help.zenchef.com/hc/en-gb/articles/32270919614493-Zenchef-s-Call-AI-Overview-and-Setup)
