# Empreinte bancaire des réservations (lot D)

| | |
|---|---|
| **Objet** | Demander une carte bancaire à la réservation en ligne, et permettre au restaurant de prélever des frais en cas d'absence ou d'annulation tardive, ou de libérer la carte |
| **Statut** | Plan final du 2026-12-11. Décisions d'Ilies des 2026-12-10 et 2026-12-11 (D2 à D7, D11 à D15). Partie 1 (fondations dans l'API, §16), partie 2 (Stripe, routes, webhooks, tâches, §17) et partie 3 (écrans, §18) codées le 2026-12-12 : API, site et back-office sur `staging` ; caisse non commitée (livrée par Ilies). Suites du 2026-12-13 (D16 à D25 : prélèvement automatique, transitions, libellé, lien par e-mail seulement, §19) codées le même jour ; migration 241 à appliquer. Recette de bout en bout à faire |
| **Vue d'ensemble** | [`cadrage-reservation-niveau-zenchef.md`](../cadrage-reservation-niveau-zenchef.md) (lot D, §4) |
| **Dépôts touchés** | `ib-welloresto-api`, `luxury-table-booking` (site de réservation), `wello_resto_flutter` (caisse), `wello-back-office` |
| **Prérequis** | Lot A (robustesse, alertes). **Lot C1 (lignes de frais : table et lecteurs) codé et recetté** avant de recetter le prélèvement (§14) ; le reste du lot peut être codé en parallèle |

---

## 0. Comment lire cette fiche

- Écrite pour être codée par une autre session. Chemins et lignes du 2026-12-11 : si une ligne a bougé, chercher la fonction.
- Montants **en centimes**, devise **EUR**.
- Tout appel Stripe se fait **sur le compte connecté** de l'établissement (en-tête `Stripe-Account`, `params.SetStripeAccount(acct)` dans stripe-go), avec un délai de 10 s (lot A).
- Modèle de code à suivre : `internal/infrastructure/stripe/checkout_pos_qr.go` (stripe-go **v84**) et `internal/webhook/stripe/pos_qr.go` (aiguillage d'un canal par métadonnée).

---

## 1. Décisions

| # | Décision |
|---|---|
| D2 | L'empreinte est une **carte enregistrée** (Stripe SetupIntent), pas un montant bloqué. |
| D3 | Le prélèvement est **manuel**, depuis la caisse ou le back-office, possible **plusieurs jours après** le service. Jamais automatique. **Modifié le 2026-12-13** : prélèvement automatique en option par établissement, désactivé par défaut (D18 à D22, §19). |
| D4 | Délai maximum : **7 jours après l'heure de la réservation** (décision d'Ilies, 2026-12-11). Au-delà, la carte est libérée. Constante dans le code (`GuaranteeChargeWindow = 7 * 24 * time.Hour`), pas un réglage. |
| D5 | Stripe indisponible à la réservation → réservation **acceptée sans empreinte**, signalée en caisse, alerte à l'équipe. |
| D6 | **Aucune commission** WelloResto (pas d'`application_fee_amount`). |
| D7 | **Pas de permission dédiée**, mais chaque action est **tracée** (qui, quand, depuis quel écran, quel montant, quel résultat). |
| D11 | Un prélèvement réussi est enregistré comme une **commande clôturée** portant **une ligne de frais** `no_show` (lot C) et un paiement Stripe. Elle passe par la caisse : ticket, chaîne fiscale, clôture du **jour du prélèvement**. |
| D12 | L'**annulation tardive** est traitée comme une absence : même type de frais, libellé différent (« Frais de non-présentation » / « Frais d'annulation tardive »). |
| D15 | Le frais a **sa propre catégorie de TVA, à 10 %** : `tva_categories.tva_id = -2` (constante `models.TVACategoryNoShowID`, comme `-1` pour la livraison), créée par la migration §3.1. **Aucun réglage par établissement.** Le taux est lu dans la catégorie, jamais écrit dans le code : le changer, c'est modifier la ligne ; les commandes déjà créées gardent leur taux figé. Décision d'Ilies (2026-12-11) : 10 %, on reste là-dessus pour le moment. |
| D14 | Le client **coche une case d'acceptation** de la politique avant de saisir sa carte ; le texte exact et l'heure d'acceptation sont enregistrés. |

La commande de frais est **exclue** de : la fidélité (aucun gain), la demande d'avis Google, les statistiques client (nombre de commandes, total dépensé, panier moyen), la production (aucun ticket cuisine, aucune impression automatique). Le client reçoit son **ticket par e-mail**. Un remboursement ou un litige perdu produit un **avoir**.

---

## 2. Vue d'ensemble du parcours

```
Site de réservation                API                                   Stripe (compte du restaurant)
───────────────────                ───                                   ─────────────────────────────
créneau + coordonnées
politique + case cochée  ──►  création résa « awaiting_guarantee »
                               client Stripe + Checkout mode=setup ──►  formulaire Stripe intégré à la page
                               (ui_mode=embedded, lot F §5)              (carte, 3-D Secure)
                                                                    ◄──  checkout.session.completed (webhook)
                               empreinte « active », résa confirmée
fin du formulaire         ◄──   (ou interrogation de Stripe si le webhook tarde)

Caisse / back-office
résa « no_show » ou annulation tardive
« Prélever 40 € »        ──►  PaymentIntent hors session        ──►  paiement
                                                                    ◄──  succès (réponse + webhook)
                               commande clôturée + ligne de frais + paiement BOOKING + ticket
                               e-mail au client avec le ticket
```

---

## 3. Données

### 3.1 Migration `booking_guarantees` (numéro : le suivant libre)

Types (DDL de production et de staging du 2026-12-11) : `bookings.booking_id` et `orders.order_id` sont des `integer` ; `bookings.status` est un `varchar(20)` **sans contrainte** (`awaiting_guarantee` tient en 18 caractères : rien à modifier en base) ; `bookings_settings.merchant_id` est un `varchar(64)` ; `orders.cash_register_id` est un `varchar(11)` (`RESERVATION` en fait 11) ; `tva_categories.tva_id` est une colonne d'identité.

```sql
-- up

-- Réglages (bookings_settings, une ligne par établissement)
ALTER TABLE bookings_settings
    ADD COLUMN IF NOT EXISTS guarantee_enabled                  boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS guarantee_amount_per_person_cents  integer NULL,
    ADD COLUMN IF NOT EXISTS guarantee_min_party_size           integer NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS guarantee_free_cancellation_hours  integer NOT NULL DEFAULT 24;

-- Réservation
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS late_cancellation boolean NOT NULL DEFAULT false;
-- bookings.status : varchar(20) sans contrainte, rien à faire pour 'awaiting_guarantee'.

-- Empreinte : une ligne par réservation
CREATE TABLE IF NOT EXISTS booking_guarantees (
    id                        bigserial    PRIMARY KEY,
    booking_id                integer      NOT NULL UNIQUE,   -- bookings.booking_id
    merchant_id               varchar(64)  NOT NULL,
    status                    varchar(20)  NOT NULL,
    amount_per_person_cents   integer      NOT NULL,
    party_size                integer      NOT NULL,
    free_cancellation_hours   integer      NOT NULL,
    policy_text               text         NOT NULL,
    policy_accepted_at        timestamptz  NULL,
    stripe_account_id         varchar(64)  NULL,
    stripe_customer_id        varchar(64)  NULL,
    checkout_session_id       varchar(255) NULL,
    setup_intent_id           varchar(255) NULL,
    payment_method_id         varchar(255) NULL,
    card_brand                varchar(20)  NULL,
    card_last4                char(4)      NULL,
    charged_amount_cents      integer      NULL,
    refunded_amount_cents     integer      NOT NULL DEFAULT 0,
    fee_order_id              integer      NULL,              -- orders.order_id
    charge_deadline           timestamptz  NOT NULL,
    released_at               timestamptz  NULL,
    released_reason           varchar(40)  NULL,
    created_at                timestamptz  NOT NULL DEFAULT now(),
    updated_at                timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT chk_booking_guarantees_status CHECK (status IN (
        'awaiting', 'active', 'unavailable', 'charge_pending', 'charged',
        'charge_failed', 'requires_action', 'released', 'expired', 'refunded', 'disputed'))
);
CREATE INDEX IF NOT EXISTS idx_booking_guarantees_merchant_status ON booking_guarantees (merchant_id, status);
CREATE INDEX IF NOT EXISTS idx_booking_guarantees_deadline ON booking_guarantees (charge_deadline)
    WHERE status IN ('active', 'charge_failed', 'requires_action');

-- Tentatives de prélèvement (hors session ou lien de paiement)
CREATE TABLE IF NOT EXISTS booking_guarantee_attempts (
    id                  bigserial    PRIMARY KEY,
    guarantee_id        bigint       NOT NULL REFERENCES booking_guarantees(id),
    attempt_no          integer      NOT NULL,
    kind                varchar(20)  NOT NULL,
    amount_cents        integer      NOT NULL,
    fee_label           varchar(120) NOT NULL,
    payment_intent_id   varchar(255) NULL UNIQUE,
    checkout_session_id varchar(255) NULL,
    status              varchar(20)  NOT NULL,
    decline_code        varchar(60)  NULL,
    error_message       text         NULL,
    actor_user_id       varchar(64)  NULL,
    actor_source        varchar(20)  NOT NULL,
    fee_order_id        integer      NULL,
    created_at          timestamptz  NOT NULL DEFAULT now(),
    updated_at          timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT uq_bga_attempt UNIQUE (guarantee_id, attempt_no),
    CONSTRAINT chk_bga_kind   CHECK (kind IN ('off_session', 'payment_link')),
    CONSTRAINT chk_bga_status CHECK (status IN ('pending', 'succeeded', 'failed', 'requires_action', 'canceled')),
    CONSTRAINT chk_bga_source CHECK (actor_source IN ('pos', 'backoffice', 'system')),
    CONSTRAINT chk_bga_amount CHECK (amount_cents >= 50)
);
-- Jamais deux tentatives en cours pour la même empreinte.
CREATE UNIQUE INDEX IF NOT EXISTS uq_bga_one_pending ON booking_guarantee_attempts (guarantee_id) WHERE status = 'pending';

-- Canal de vente de la commande de frais
ALTER TABLE orders DROP CONSTRAINT IF EXISTS chk_orders_order_source;
ALTER TABLE orders ADD CONSTRAINT chk_orders_order_source
    CHECK (order_source IS NULL OR order_source IN ('WELLO_RESTO_POS', 'KIOSK', 'SCANNORDER', 'UBER_EATS', 'DELIVEROO', 'RESERVATION'));

-- Catégorie de TVA dédiée aux frais de non-présentation (D15) : 10 %.
-- tva_id fixe (-2, comme -1 pour la livraison), d'où OVERRIDING SYSTEM VALUE
-- (tva_id est une colonne d'identité). Type NO_SHOW : aucun libellé
-- order_type, donc absente de GET /tva_rates (taux proposés pour les produits).
-- Vérifier avant de jouer que -2 est libre en production :
--   SELECT * FROM tva_categories WHERE tva_id < 1;
INSERT INTO tva_categories (tva_id, delivery_type, tva_title, tva_desc, tva_rate, show_in_report, enabled)
OVERRIDING SYSTEM VALUE
VALUES (-2, 'NO_SHOW', 'TVA Non-présentation 10%',
        'Frais de non-présentation et d''annulation tardive des réservations', 10, false, true)
ON CONFLICT (tva_id) DO NOTHING;

-- Type de frais 'no_show' : déjà prévu par la migration order_fees (lot C1).
```

```sql
-- down
ALTER TABLE orders DROP CONSTRAINT IF EXISTS chk_orders_order_source;
ALTER TABLE orders ADD CONSTRAINT chk_orders_order_source
    CHECK (order_source IS NULL OR order_source IN ('WELLO_RESTO_POS', 'KIOSK', 'SCANNORDER', 'UBER_EATS', 'DELIVEROO'));
-- (échoue s'il existe des commandes RESERVATION : voulu, on ne les efface pas)
DELETE FROM tva_categories WHERE tva_id = -2 AND delivery_type = 'NO_SHOW';
DROP TABLE IF EXISTS booking_guarantee_attempts;
DROP TABLE IF EXISTS booking_guarantees;
ALTER TABLE bookings DROP COLUMN IF EXISTS late_cancellation;
ALTER TABLE bookings_settings
    DROP COLUMN IF EXISTS guarantee_free_cancellation_hours,
    DROP COLUMN IF EXISTS guarantee_min_party_size,
    DROP COLUMN IF EXISTS guarantee_amount_per_person_cents,
    DROP COLUMN IF EXISTS guarantee_enabled;
```

Commentaires SQL (`COMMENT ON`) sur chaque table et colonne non évidente, comme les migrations récentes. **Jamais de numéro de carte** : seulement marque et 4 derniers chiffres.

Code tolérant à la migration absente : réglages illisibles → empreinte considérée désactivée (log `Warn` une fois). La réservation fonctionne comme aujourd'hui.

### 3.2 Statut de réservation `awaiting_guarantee`

Fichier : `internal/modules/bookingcore/status_machine.go`.

- Nouveau statut `StatusAwaitingGuarantee = "awaiting_guarantee"`.
- Transitions : `awaiting_guarantee → confirmed | pending | cancelled`.
- **Occupe le créneau** : ajouté à `ActiveStatusesSQL` et à `IsActiveForConflict`.
- **Invisible** dans les listes du personnel (caisse, back-office, `GET /locations`) : exclu par défaut des requêtes de liste (`ListBookingsBackOffice`, `SearchBookings`, chargement des réservations de `locations`). Attention : `locations/repository.go` (`activeBookingStatuses`) réutilise `ActiveStatusesSQL` : l'y exclure explicitement. Paramètre `include_awaiting=true` pour le back-office si besoin de diagnostic.
- Jamais de rappel, de demande d'avis ni de message pour une réservation dans ce statut.

### 3.3 Statuts de l'empreinte

| Statut | Sens | Suivants possibles |
|---|---|---|
| `awaiting` | Checkout créé, carte pas encore enregistrée | `active`, `released` (abandon), `unavailable` |
| `unavailable` | Stripe indisponible ou compte inactif : réservation sans empreinte (D5) | — (terminal) |
| `active` | Carte enregistrée, prélevable selon la réservation | `charge_pending`, `charged`, `charge_failed`, `requires_action`, `released`, `expired` |
| `charge_pending` | Prélèvement envoyé, résultat attendu | `charged`, `charge_failed`, `requires_action` |
| `charge_failed` | Dernier prélèvement refusé ; carte toujours enregistrée | `charge_pending`, `requires_action`, `released`, `expired` |
| `requires_action` | La banque demande une validation : seul le lien de paiement peut aboutir | `charge_pending`, `charged`, `released`, `expired` |
| `charged` | Prélevé ; commande de frais créée | `refunded`, `disputed` |
| `released` | Carte supprimée sans prélèvement (venu, annulé à temps, refusé, libéré à la main, abandon) | — |
| `expired` | Délai D4 dépassé, carte supprimée | — |
| `refunded` | Entièrement remboursé (avoir émis) | — |
| `disputed` | Litige ouvert par le client | `charged` (gagné), `refunded` (perdu) |

Toute transition passe par **une seule fonction** du dépôt qui vérifie le statut de départ (`UPDATE … WHERE id = ? AND status IN (…)`, 0 ligne = transition refusée, aucune action Stripe). C'est ce qui rend webhooks et doubles clics sans danger.

---

## 4. Réglages (back-office)

Réservations › Paramètres, bloc « Empreinte bancaire ». Écriture par `PUT /bookings/settings` (permission existante `bookings.manage`), lecture par `GET /bookings/settings`.

| Champ | Règle |
|---|---|
| `guarantee_enabled` | Activable seulement si le compte Stripe Connect est **actif** (`charges_enabled`, même recherche que `qrPaymentStripeAccount` dans `order_life_cycle/qr_payment.go` ~l. 196 — extraire une fonction partagée) **et** si les champs ci-dessous sont valides. Sinon `422` avec un code (`guarantee_stripe_not_ready`, `guarantee_amount_required`, `guarantee_tva_missing` si la catégorie `-2` est absente ou désactivée). |
| `guarantee_amount_per_person_cents` | Obligatoire à l'activation, de 100 (1 €) à 50 000 (500 €). |
| `guarantee_min_party_size` | ≥ 1 ; empreinte demandée à partir de ce nombre de couverts. |
| `guarantee_free_cancellation_hours` | 0 à 168. |
| `guarantee_auto_charge` | Ajouté le 2026-12-13 (§19, migration 241) : prélèvement automatique après une absence ou une annulation tardive par le client. Désactivé par défaut. |

- `GET /bookings/settings/guarantee` renvoie, en plus des réglages, l'état du compte Stripe (`stripe_ready`), l'aperçu du texte de politique (§4.1) et le taux de TVA appliqué (lu dans la catégorie `-2`, affiché pour information, non modifiable).
- **Interaction avec `cancel_booking_limit_offset_hours`** (réglage existant, délai jusqu'auquel le client peut annuler en ligne, **48 h** par défaut en base, DDL du 2026-12-11) : entre `guarantee_free_cancellation_hours` et ce délai, l'annulation en ligne reste possible mais est **tardive** ; après ce délai, le client ne peut plus annuler en ligne. Avec les valeurs par défaut (48 h pour annuler en ligne, 24 h gratuites), une annulation en ligne n'est donc jamais tardive : l'annulation tardive passe toujours par le personnel (§7.5). Afficher cette explication sous les champs.
- Bouton « Activer les paiements » quand Stripe n'est pas prêt : même parcours que la page ScanNOrder (`POST /integrations/scannorder/onboarding`), retour vers Réservations › Paramètres.

### 4.1 Texte de la politique

**Généré** par une fonction unique `bookingguarantee.PolicyText(amountPerPerson, freeCancellationHours int, partySize int) string`, jamais saisi librement :

> « En cas d'absence ou d'annulation moins de 24 h avant votre réservation, des frais de 20,00 € par personne (80,00 € pour 4 personnes) pourront être prélevés sur cette carte, au plus tard 7 jours après la date de la réservation. Aucun montant n'est prélevé aujourd'hui. »

Avec 0 h de délai gratuit : « En cas d'absence, … ». Le texte affiché au client est **celui qui est enregistré** dans `booking_guarantees.policy_text` (D14).

---

## 5. Parcours du client (site de réservation)

### 5.1 API publique

| Méthode et chemin | Changement |
|---|---|
| `GET /rsv/{slug}/open-hours` (ou la route qui renvoie la configuration publique) | Ajoute `guarantee: { enabled, amount_per_person_cents, min_party_size, free_cancellation_hours }` (absent si désactivé ou Stripe pas prêt). |
| `POST /rsv/{slug}/booking/create` | Corps : nouveau champ `guarantee_accepted` (booléen). Si l'empreinte s'applique (activée, `party_size >= min`, compte prêt) et que `guarantee_accepted` n'est pas `true` → `{"status": "guarantee_acceptance_required"}` sans rien créer. Sinon, réponse habituelle + `guarantee: { required: true, client_secret, stripe_account_id, policy_text }` et statut de réservation `awaiting_guarantee`. |
| `GET /rsv/{slug}/booking/{booking_id}` | Ajoute `guarantee: { status, card_brand, card_last4, policy_text, late_cancellation_fee_cents, payment_due }` (`late_cancellation_fee_cents` > 0 si une annulation maintenant serait tardive ; `payment_due: { amount_cents, fee_label, expires_at }` si un lien de paiement envoyé par le restaurant attend, §7.3). |
| `GET /rsv/{slug}/booking/{booking_id}/guarantee/payment` | **Ajouté en partie 2.** Adresse de la page de paiement Stripe du lien en attente : `{ status: "1", url }`. Lue chez Stripe à chaque appel ; lien payé mais webhook pas encore reçu → paiement enregistré et `409 guarantee_already_paid` ; lien expiré → fermé et `404 guarantee_no_payment_due`. Limitée à 10 appels par minute. |
| `GET /rsv/{slug}/booking/{booking_id}/guarantee-status` | **Nouveau.** Renvoie `{ booking_status, guarantee_status }`. Si l'empreinte est `awaiting` depuis plus de 10 s, l'API interroge Stripe (session Checkout) et applique le résultat comme le ferait le webhook (§6.1), puis répond. Limité comme les autres routes publiques. |
| `POST /rsv/{slug}/booking/{booking_id}/guarantee/retry` | **Nouveau.** Si la réservation est encore `awaiting_guarantee` : nouvelle session Checkout (l'ancienne est expirée), renvoie son `client_secret`. Sinon `409`. |
| `DELETE /rsv/{slug}/booking/{booking_id}/cancel` | Si l'annulation est tardive et l'empreinte `active` : réservation `cancelled`, `late_cancellation = true`, empreinte **gardée** (prélevable). Sinon : empreinte libérée. |
| `POST /rsv/{slug}/booking/{booking_id}/update` | Changement de couverts : `party_size` de l'empreinte mis à jour (montant par personne inchangé). Si le nouveau nombre passe sous `min_party_size` : empreinte libérée. S'il passe au-dessus pour une réservation sans empreinte : pas de nouvelle demande (le client n'est pas renvoyé vers Stripe), noté dans `booking_events`. |

### 5.2 Création (dans `reservation.CreateReservation`)

Dans la transaction verrouillée du lot A (§5 de `docs/robustesse-alertes.md`), **sans aucun appel Stripe** :

1. créer la réservation au statut `awaiting_guarantee` ;
2. créer la ligne `booking_guarantees` : `status = 'awaiting'`, réglages figés, `policy_text`, `policy_accepted_at = now()`, `charge_deadline = début de la réservation + 7 jours`, `stripe_account_id`.

Après le `COMMIT` :

3. créer le client Stripe sur le compte connecté (e-mail, nom, téléphone ; métadonnées `booking_id`, `merchant_id`) ;
4. créer la session **Checkout `mode=setup`, `ui_mode=embedded`** (formulaire intégré à la page, widget compris : `docs/reservation-widget.md` §5) : `customer`, `payment_method_types=[card]`, `currency=eur`, `setup_intent_data.metadata` et `metadata` = `{channel: "booking_guarantee", booking_id, merchant_id, guarantee_id}`, `custom_text.submit.message` = le texte de la politique (≤ 1 200 caractères), `return_url` = `{site}/restaurant/{slug}/booking/{bookingNumber}?guarantee=return&session_id={CHECKOUT_SESSION_ID}`, `redirect_on_completion=if_required`, `expires_at` = maintenant + 31 min (minimum Stripe : 30 min) ;
5. enregistrer `stripe_customer_id`, `checkout_session_id` ; répondre `client_secret`.

À vérifier en tout premier, en mode test : `mode=setup` avec `ui_mode=embedded` sur un compte connecté (stripe-go v84). Refusé → s'arrêter et le signaler (repli : page Stripe hébergée dans un nouvel onglet, `docs/reservation-widget.md` §5).

**Échec à l'étape 3 ou 4** (délai de 10 s, erreur Stripe, compte devenu inactif) → D5 : réservation passée au statut qu'elle aurait eu sans empreinte (`confirmed` si acceptation automatique, sinon `pending`), empreinte `unavailable`, messages de confirmation habituels, `booking_events` `guarantee_unavailable`, `diagnostics.Record` `guarantee_stripe_unavailable` (sévérité `error` → alerte équipe). La réponse au client est une confirmation normale, sans `client_secret`.

URL du site de réservation : chercher la variable ou la constante déjà utilisée pour les liens des e-mails de réservation (`bookingcomm`), ne pas en créer une seconde.

### 5.3 Site `luxury-table-booking`

Fichiers : `src/pages/Index.tsx` (parcours), `src/pages/Reservation.tsx` (page de la réservation), `src/lib/api.ts` (types et appels).

- Après les coordonnées, si `guarantee` s'applique au nombre de couverts : encadré « Empreinte bancaire » avec le texte de politique (calculé côté client pour l'aperçu, **remplacé** par `policy_text` renvoyé par l'API), et une **case à cocher obligatoire** : « J'accepte ces conditions et l'enregistrement de ma carte. » Bouton « Continuer vers le paiement sécurisé ».
- Réponse avec `client_secret` → étape « Carte bancaire » dans le parcours : `loadStripe(VITE_STRIPE_PUBLISHABLE_KEY, { stripeAccount })`, puis `stripe.initEmbeddedCheckout({ fetchClientSecret, onComplete })` monté dans l'étape, sans redirection (même parcours dans le widget). Nouvelle variable de construction du site : `VITE_STRIPE_PUBLISHABLE_KEY` (clé publique de la plateforme, de test sur staging).
- `onComplete` (ou retour `?guarantee=return` si Stripe a dû rediriger) : écran « Validation de votre carte… », appel de `guarantee-status` toutes les 2 s pendant 60 s au plus ; `confirmed`/`pending` → écran de confirmation habituel (avec « Carte Visa •••• 4242 enregistrée ») ; échec ou délai → message et bouton « Réessayer » (`guarantee/retry`).
- Client qui quitte l'étape sans enregistrer sa carte (retour, fermeture du widget) puis revient sur la page de sa réservation : « Votre réservation n'est pas encore confirmée » + « Enregistrer ma carte » (`guarantee/retry`) ; rappel que la place est gardée 15 minutes.
- Page de la réservation : politique et carte affichées ; le bouton d'annulation affiche, si `late_cancellation_fee_cents > 0`, « Annulation tardive : 80,00 € pourront être prélevés » avant confirmation.
- Vérifier le parcours avec la compétence `verify` du dépôt (navigateur contre un faux `/rsv`).

### 5.4 Abandon

Tâche `ExpireAwaitingGuarantees` toutes les 5 min (`cmd/api/tasks.go`, à côté de `ExpireWaitlistNotifications`) : pour chaque empreinte `awaiting` créée il y a plus de **15 min** :

1. relire la session Checkout chez Stripe : `complete` → traiter comme le webhook (§6.1) et passer à la suivante ;
2. sinon : expirer la session (`checkout/sessions/{id}/expire`), réservation `cancelled` (source `system`, motif `guarantee_abandoned`), empreinte `released` (`released_reason = 'abandoned'`), créneau libéré. Aucun message au client (il n'a jamais reçu de confirmation).
3. Stripe injoignable → ne rien annuler, réessayer au passage suivant ; après 1 h, alerte `guarantee_state_mismatch`.

---

## 6. Webhooks Stripe

Nouveau fichier `internal/webhook/stripe/booking_guarantee.go`. Dans `dispatchEvent` (`internal/webhook/stripe/service.go`), **avant** le `switch` par défaut (comme `posQREvent`), pour que les traitements ScanNOrder ne s'appliquent jamais à ces paiements :

- `checkout.session.*`, `payment_intent.*`, `setup_intent.*` : aiguillés si `metadata.channel == "booking_guarantee"` (fonction `bookingGuaranteeEvent(data)`, modèle `posQREvent`) ;
- `charge.refunded`, `charge.dispute.created`, `charge.dispute.closed` : aiguillés si le `payment_intent` de la charge existe dans `booking_guarantee_attempts` (**recherche en base**, ne pas compter sur les métadonnées de la charge).

Le service webhook reçoit une interface `bookingGuaranteeHandler` (implémentée par le module `bookingguarantee`), injectée dans `cmd/api/routes.go`. L'`event.Account` est passé à chaque méthode et comparé au `stripe_account_id` de l'empreinte (différent → refus, `guarantee_state_mismatch`).

### 6.1 Carte enregistrée (`checkout.session.completed`, `mode=setup`)

1. Relire le SetupIntent (`expand: payment_method`) sur le compte connecté : `status == succeeded`.
2. Transition `awaiting → active` (si 0 ligne : déjà traité, retour `200`) ; enregistrer `setup_intent_id`, `payment_method_id`, `card_brand`, `card_last4`.
3. Réservation `awaiting_guarantee → confirmed` (acceptation automatique) ou `pending`, par `bookingcore` (transition et événement habituels).
4. Messages habituels de confirmation (le gabarit `booking_confirmation.html` gagne un bloc « Empreinte bancaire » avec la politique enregistrée).
5. `booking_events` `guarantee_saved`.

Réservation déjà `cancelled` par l'abandon (course entre la tâche et le paiement) → supprimer la carte (detach), empreinte `released` (`released_reason = 'late_setup'`), `diagnostics` `guarantee_state_mismatch` en `warn`.

### 6.2 Prélèvement (`payment_intent.succeeded` / `payment_intent.payment_failed`, et `checkout.session.completed` `mode=payment` du lien de paiement)

Appellent la même fonction que la réponse synchrone du prélèvement (§7.2) : `finalizeAttempt(ctx, attemptID, piStatus)`. Idempotente.

### 6.3 Remboursement (`charge.refunded`)

`refunded_amount_cents` = cumul remboursé de la charge ; pour la **différence** avec ce qui est déjà enregistré : avoir (§8.3). Cumul = montant prélevé → empreinte `refunded`.

### 6.4 Litige

- `charge.dispute.created` → empreinte `disputed`, `booking_events` `guarantee_disputed`, notification au restaurant (caisse) et `diagnostics` `guarantee_disputed` en `warn`. La réponse au litige se fait dans le tableau de bord Stripe du restaurant ; la fiche de la réservation fournit les preuves (politique acceptée, heure d'acceptation, e-mail de confirmation envoyé, statut d'absence et son auteur).
- `charge.dispute.closed` : `won` → `charged` ; `lost` → avoir du montant contesté (§8.3), `refunded`.

---

## 7. Actions du personnel

### 7.1 Routes (module `internal/modules/bookingguarantee`)

Sous `r.Route("/bookings", …)` (`cmd/api/routes.go` ~l. 2305), authentification habituelle, **aucune permission supplémentaire** (D7) :

| Méthode et chemin | Corps | Réponse |
|---|---|---|
| `GET /bookings/{booking_id}/guarantee` | — | Empreinte, tentatives, historique (événements `guarantee_*`), actions possibles (`can_charge`, `max_amount_cents`, `can_release`, `can_send_link`, `can_refund`), `cancel_would_be_late` (annuler maintenant serait tardif, §7.5) |
| `POST /bookings/{booking_id}/guarantee/charge` | `{ "amount_cents": 8000, "source": "pos" \| "backoffice" }` | `{ "status": "charged" \| "charge_pending" \| "charge_failed" \| "requires_action", "message": "…", "fee_order_id": "…" }` |
| `POST /bookings/{booking_id}/guarantee/payment-link` | `{ "amount_cents": 8000, "channel": "email" \| "sms", "source": … }` | `{ "status": "sent", "expires_at": "…" }` |
| `POST /bookings/{booking_id}/guarantee/release` | `{ "reason": "…" (facultatif), "source": … }` | empreinte |
| `POST /bookings/{booking_id}/guarantee/refund` | `{ "amount_cents": 8000, "reason": "…", "source": … }` | `{ "status": "refund_pending" }` (l'avoir est émis au webhook) |
| `GET /bookings/guarantees?filter=to_process` | — | Réservations `no_show` ou annulées tardivement avec une empreinte `active`, `charge_failed` ou `requires_action`, avant leur échéance |

L'auteur (`user_id`) vient du jeton ; `source` vient du corps (`pos` ou `backoffice`, défaut `pos`).

La liste du personnel `GET /bookings` renvoie aussi `guarantee_status` (absent sans empreinte) pour les pastilles de la caisse. Il est lu par une requête à part (`GuaranteeStatuses`) : si elle échoue, la liste part sans pastilles et l'échec est journalisé (`warn`), la liste ne tombe jamais pour l'empreinte.

### 7.2 Prélever

Conditions (sinon `409` avec un code) : réservation `no_show`, ou `cancelled` avec `late_cancellation = true` ; empreinte `active` ou `charge_failed` ; maintenant ≤ `charge_deadline` ; montant entre 50 et `amount_per_person_cents × party_size` (à la **baisse** seulement) ; moins de 3 tentatives `off_session`.

Déroulé :

1. Dans une transaction verrouillée (`dbutils.RunInTxLocked`, clé `"booking-guarantee:" + bookingID`) : créer la tentative `pending` (`attempt_no` suivant ; l'index unique `uq_bga_one_pending` garantit une seule tentative en cours), empreinte → `charge_pending`, `booking_events` `guarantee_charge_attempted` (auteur, montant, source). Libellé du frais figé dans la tentative : « Frais de non-présentation » ou « Frais d'annulation tardive ».
2. Après le `COMMIT`, PaymentIntent sur le compte connecté : `amount`, `currency=eur`, `customer`, `payment_method`, `off_session=true`, `confirm=true`, `description` = « {libellé} — {nom de l'établissement} — réservation {numéro} », `metadata` = `{channel: "booking_guarantee", booking_id, merchant_id, guarantee_id, attempt_id}`, **clé d'idempotence** `bkg-guarantee-{booking_id}-{attempt_no}`, **pas** d'`application_fee_amount` (D6).
3. Enregistrer `payment_intent_id` sur la tentative, puis `finalizeAttempt` selon le statut renvoyé :
   - `succeeded` → §8 (commande de frais), tentative `succeeded`, empreinte `charged`, `charged_amount_cents` ;
   - `processing` → reste `charge_pending` (le webhook conclura) ;
   - erreur carte `authentication_required` (ou statut `requires_action`) → tentative `requires_action`, empreinte `requires_action`, message « La banque du client demande une validation : envoyez-lui un lien de paiement » ;
   - autre refus → tentative `failed` (`decline_code`, message Stripe traduit en français pour les codes courants : fonds insuffisants, carte expirée, carte refusée), empreinte `charge_failed` ;
   - délai ou erreur réseau → reste `charge_pending` ; la tâche §9.2 relira le PaymentIntent.
4. `booking_events` `guarantee_charged` ou `guarantee_charge_failed` (code de refus).

Le bouton de la caisse et du back-office est désactivé tant qu'une tentative est en cours.

### 7.3 Lien de paiement

Quand la banque demande une validation (ou au choix du personnel après un refus) : session **Checkout `mode=payment`** sur le compte connecté (modèle `internal/modules/customer_accounts/payment_link.go`, sans commission), une ligne au libellé du frais, `customer` = le client Stripe, `metadata` = mêmes clés + `attempt_id`, `expires_at` = maintenant + 24 h. Tentative `kind = 'payment_link'`, `pending`. Envoi par e-mail (nouveau gabarit `booking_guarantee_payment_link.html`, bouton vers la page Stripe) ; **le SMS a été retiré le 2026-12-13** (D17, §19) : ce qui suit sur le SMS est l'historique de la partie 2. Avant : ou SMS (compteur `merchantsms`). Le SMS porte un **lien court vers la page de la réservation** (`{site}/restaurant/{slug}/booking/{numéro}?guarantee=pay`), qui affiche les frais dus et un bouton « Régler les frais » ouvrant la page Stripe (`…/guarantee/payment`, §5.1) ; l'adresse Stripe seule ferait compter plusieurs SMS à l'établissement. Sans code de site de réservation, le SMS garde l'adresse Stripe. Au plus 3 liens par empreinte. `booking_events` `guarantee_payment_link_sent`. Le paiement conclut par le webhook (§6.2).

### 7.4 Libérer

Conditions : empreinte `active`, `charge_failed` ou `requires_action`. Supprimer la carte (`payment_methods/{id}/detach` sur le compte connecté), empreinte `released` (`released_reason = 'staff'`), `booking_events` `guarantee_released` (auteur, motif). Échec Stripe → `502` au personnel avec « Réessayez », rien n'est changé.

### 7.5 Annulation par le personnel

`PATCH /bookings/{booking_id}/cancel` accepte un champ facultatif `late` (booléen). La caisse et le back-office, quand l'annulation intervient après le délai gratuit et qu'une empreinte est active, demandent : « Annulation tardive (frais prélevables) ? » — **non** par défaut. **Remplacé le 2026-12-13** (D23, §19.3) : la caisse demande « Facturer l'annulation ? » et prélève tout de suite si oui. `late = true` → `late_cancellation = true`, empreinte gardée ; sinon empreinte libérée.

Le « délai gratuit dépassé » est calculé par l'API, pas par l'écran : `cancel_would_be_late` dans la fiche de l'empreinte (même règle que l'annulation en ligne, `isLate` : carte `active`, réservation `pending` ou `confirmed`, début dans moins de `free_cancellation_hours`). Le fuseau de l'établissement reste ainsi côté API. Le back-office n'a pas d'action d'annulation : la question n'existe qu'à la caisse.

---

## 8. Commande de frais (D11)

### 8.1 Création

Nouvelle fonction dans `internal/modules/order_life_cycle` : `CreateBookingFeeOrder(ctx, in BookingFeeOrderInput) (orderID string, err error)`.

```go
type BookingFeeOrderInput struct {
	MerchantID      string
	CustomerID      *string // client de la réservation
	BookingID       string
	FeeLabel        string  // « Frais de non-présentation » / « Frais d'annulation tardive »
	AmountCents     int64
	PaymentIntentID string
	StripeAccountID string
	ActorUserID     string  // auteur du prélèvement, ou models.StripeWebhookUserID
	CustomerEmail   *string
}
```

Dans **une transaction** `dbutils.RunInTxLocked(ctx, db, "booking-fee-order:" + PaymentIntentID, …)` :

1. **Idempotence** : si un paiement existe déjà pour ce PaymentIntent (`stripe_payments.payment_intent_id`, cf. `GetActivePaymentsByIntent` dans `internal/webhook/stripe/repository.go`), renvoyer sa commande sans rien créer.
2. Lire le taux de la catégorie `models.TVACategoryNoShowID` (`-2`, D15) dans `tva_categories` ; introuvable ou désactivée → erreur et `diagnostics` en `error` (pas de taux par défaut).
3. Insérer la commande **par le même chemin que les autres commandes** (`insertOrderBase` de `repository.go` ~l. 2372, avec une `models.RequestObject` minimale ; vérifier qu'il accepte une commande sans ligne d'article, sinon extraire de `insertOrderBase` la partie commune plutôt que d'écrire un `INSERT` parallèle) : `brand = WELLO_RESTO`, `order_type = IN`, `created_by = "RESERVATION"`, `cash_register_id = "RESERVATION"` (11 caractères, tient dans `orders.cash_register_id varchar(11)` ; nouvelle sentinelle `models.ReservationCashRegisterID`, à côté de `ScanNOrderCashRegisterID` et `KioskCashRegisterID` dans `internal/models/users_models.go`), `customer_id`, `price = AmountCents`, `ht = arrondi(Amount / (1 + taux/100))` (`helpers.RoundToNearestInt`), `tva = price − ht`, aucune table, aucun article.
4. `order_source = 'RESERVATION'` : ajouter `SourceReservation = "RESERVATION"` dans `order_life_cycle/source.go` et le cas `createdBy == "RESERVATION"` dans `resolveOrderSource`.
5. Ligne de frais : `insertOrderFee(ctx, orderID, merchantID string, fee models.OrderFee) error` (lot C1), appelée avec `Type = no_show`, `Label = FeeLabel`, `Amount`, `TVAID = models.TVACategoryNoShowID` et `TVARate` = le taux lu à l'étape 2 (figé dès la création).
6. Paiement par la fonction d'insertion scellée existante (`AddPayment` du dépôt, ~l. 215 : chaîne `payments`) : `MOP = models.BookingFeeMOP` (`BOOKING`, décision du 2026-12-12, §16.2 ; prévu `STRIPE` à l'origine), `Amount`, `OperationType = Sale`, `PaymentIntentID`, `CashRegisterID = "RESERVATION"`, `UserID = ActorUserID`, `CustomerEmail`.
7. Clôture par le **même chemin que `DeliverOrder`** : `SetDeliveredLocal` + `HandlerFiscalReceiptGeneration` dans la même transaction (`service.go` ~l. 291). **Ne pas** appeler la suite de `DeliverOrder` (stocks, `AutoCompleteForOrder`, plateformes) : écrire une fonction `closeFeeOnlyOrder` qui ne fait que ces deux étapes.
8. **Aucune notification de commande** à la caisse (pas d'impression automatique, pas de production). Seule une notification `UpdateBooking` part, après le `COMMIT`.

Après le `COMMIT` : frais Stripe du paiement (`PaymentFees` / `UpdateFees`, comme `pos_qr.go`), au mieux ; e-mail au client (§8.4).

**Échec de la création** alors que Stripe a encaissé : la tentative reste `succeeded` côté Stripe mais sans `fee_order_id`. Empreinte `charged`, `diagnostics.Record` `guarantee_order_creation_failed` (sévérité `error` → alerte), nouvelle tentative de création par la tâche §9.2 toutes les 10 min (idempotente). **Jamais de remboursement automatique.**

### 8.2 Rapport de caisse (Z)

La commande porte la sentinelle `RESERVATION` comme les commandes ScanNOrder portent `SCANNORDER`. Dans `internal/modules/cash_registers/repository.go` :

- `collectedPaymentsPreviewSQL` (~l. 192) : ajouter `OR (p.mop = 'BOOKING' AND p.cash_register_id = 'RESERVATION')` ;
- à la fermeture (~l. 470, « Associer paiements ») : même requalification (`paymentsRequalifySQL`) pour `p.mop = 'BOOKING' AND p.cash_register_id = 'RESERVATION'` ;
- `register_orders.go` : traiter `RESERVATION` comme `KIOSK` si la liste des commandes d'une caisse en dépend.
- Ventilation de TVA du rapport : `register_vat.go` n'affiche que les catégories `show_in_report IS TRUE OR tva_id = -1` ; ajouter `OR all_tva.tva_id = -2`, et vérifier qu'une catégorie sans montant n'ajoute pas de ligne vide au rapport.

Le paiement apparaît ainsi dans le Z de la première caisse fermée après le prélèvement. La clôture fiscale du jour le compte par `delivered_on` (jour du prélèvement).

### 8.3 Avoir (remboursement, litige perdu)

Nouvelle fonction `RefundBookingFeeOrder(ctx, orderID string, amountCents int64, stripeRefundID string)` : sur le modèle de `ProcessRefund` (`service.go` ~l. 1108), sans caisse d'appareil : paiement négatif `OperationType = Refund`, `MOP = BOOKING`, `CashRegisterID = "RESERVATION"`, puis `receiptService.GenerateRefundReceipt`. Idempotente par `stripeRefundID` (commentaire du paiement ou colonne dédiée : vérifier ce que `stripe_payments` permet). Le remboursement est **demandé** par l'action du personnel (§7.1, Stripe `refunds` sur le compte connecté, clé d'idempotence `bkg-guarantee-refund-{booking_id}-{n}`) ou fait depuis le tableau de bord Stripe ; **l'avoir est émis au webhook** `charge.refunded` dans les deux cas.

### 8.4 E-mail au client

Gabarit `booking_guarantee_charged.html` : établissement, date de la réservation, motif (libellé), montant, carte (marque et 4 chiffres), rappel de la politique acceptée, et le **ticket PDF en pièce jointe** (même génération que `SendInvoiceByEmail`, `service.go` ~l. 1405 — extraire une fonction qui ne dépend pas du contexte HTTP). Méthode synchrone du mailer ; un échec écrit `booking_events` `guarantee_receipt_email_failed` et un `diagnostics` en `warn`, sans jamais annuler quoi que ce soit.

### 8.5 Exclusions

| Où | Changement |
|---|---|
| Fidélité et statistiques client | `customers.CustomersRepository.UpdateLoyaltyFromOrder` (`internal/modules/customers/repository.go` ~l. 1723) : retour immédiat si `order_source = 'RESERVATION'`. Même exclusion dans le périmètre canonique du recalcul (`customers/repository.go` ~l. 1600, `cmd/backfill_customer_stats`, `ReconcileCustomerStats`). |
| Demande d'avis | `reviewrequests.ListCandidates` : `AND o.order_source IS DISTINCT FROM 'RESERVATION'` (déjà prévu au lot B). |
| Analyses | Chiffre d'affaires et TVA : **inclus**. Nombre de commandes et panier moyen : **exclus** (`o.order_source IS DISTINCT FROM 'RESERVATION'`). |
| Export comptable | Canal `RESERVATION` libellé « Réservation » dans le filtre par canal (`docs/EXPORT_COMPTABLE_MODES_CLOTURE.md`, page d'export du back-office). Ligne de produit « Frais de non-présentation » (lot C, §6). |
| Production, stocks, impression automatique | Rien (commande créée clôturée, sans article, sans notification de commande). Vérifier dans la caisse que `OrderController` n'imprime pas une commande reçue déjà clôturée. |

---

## 9. Cycle de vie automatique

### 9.1 Libérations

| Événement | Action |
|---|---|
| Réservation `completed` (le client est venu) | Libérer tout de suite (`released_reason = 'completed'`). |
| Réservation `seated` | Rien (le prélèvement n'est de toute façon pas possible sur une réservation `seated`). Depuis le 2026-12-13 : un prélèvement automatique prévu est annulé (client arrivé en retard, `no_show → seated`, §19). |
| `cancelled` sans `late_cancellation`, `denied` | Libérer. |
| Échéance `charge_deadline` passée, pas prélevée | Tâche quotidienne `ExpireBookingGuarantees` (`30 4 * * *`) : détacher la carte, `expired`, `booking_events` `guarantee_expired`. |

Les libérations sont déclenchées par la fonction de transition de réservation de `bookingcore` (un seul point d'appel), **après** le `COMMIT` de la transition, en « fire-and-forget » (`safego.GoCtx`) : un échec Stripe laisse l'empreinte `active` et la tâche quotidienne réessaie (en plus de son travail d'échéance, elle libère les empreintes `active` dont la réservation est `completed`, `denied` ou annulée à temps).

### 9.2 Tâche de rattrapage (toutes les 10 min)

`ReconcileBookingGuarantees` :

- tentatives `pending` de plus de 10 min → relire le PaymentIntent (ou la session du lien) et appeler `finalizeAttempt` ; encore en attente après 1 h → `diagnostics` `guarantee_charge_pending_too_long` (`error`) ;
- tentatives `succeeded` sans `fee_order_id` → `CreateBookingFeeOrder` (idempotente) ;
- empreintes `awaiting` : traitées par `ExpireAwaitingGuarantees` (§5.4), pas ici.

---

## 10. Caisse et back-office

### 10.1 Caisse (`wello_resto_flutter`)

Architecture habituelle : `BookingGuaranteeApi` (`lib/data/api/`) → `BookingGuaranteeService` (`lib/data/services/`) → `BookingGuaranteeController` (`lib/controllers/`), enregistrés dans `lib/main.dart`.

- `booking_list_item_tile.dart` : pastille « Empreinte » (carte enregistrée), « Sans empreinte » (`unavailable`), « Prélèvement refusé », « Prélevé ».
- `booking_detail_sheet.dart` : bloc « Empreinte bancaire » — « Visa •••• 4242 — active », montant prévu, échéance, historique (« Prélevé 80,00 € par Marie le 14/12 à 10:12 depuis la caisse ») ; boutons selon `can_*` : **Prélever** (fenêtre avec le montant, modifiable à la baisse, confirmation), **Envoyer un lien de paiement** (e-mail ; SMS retiré le 2026-12-13), **Libérer**, **Rembourser** (si prélevé).
- Annulation (`booking_action_buttons.dart`) : la question « Annulation tardive ? » (§7.5).
- Couleurs via `context.colors` / `context.wello`. Pas de chaîne de prix formatée à la main : `fr_FR` via `intl`.

### 10.2 Back-office (`wello-back-office`)

- `src/pages/reservations/Settings.tsx` : bloc « Empreinte bancaire » (§4), aperçu du texte de politique, taux de TVA appliqué (affiché, non modifiable), état Stripe et bouton « Activer les paiements ».
- `src/pages/reservations/List.tsx` : colonne ou pastille d'empreinte, filtre « Empreintes à traiter » (`GET /bookings/guarantees?filter=to_process`), mêmes actions que la caisse dans le détail d'une réservation (`source = "backoffice"`).

---

## 11. Événements (`internal/modules/bookingevents/events.go`)

Nouveaux types : `guarantee_requested`, `guarantee_saved`, `guarantee_unavailable`, `guarantee_charge_attempted`, `guarantee_charged`, `guarantee_charge_failed`, `guarantee_payment_link_sent`, `guarantee_released`, `guarantee_expired`, `guarantee_refund_requested`, `guarantee_refunded`, `guarantee_disputed`, `guarantee_dispute_closed`, `guarantee_receipt_email_failed`, puis (2026-12-13, §19) `guarantee_auto_charge_scheduled` (date, montant) et `guarantee_auto_charge_cancelled` (motif). Nouvelle source **`backoffice`** à côté de `pos`, `system`, `sms`, `public`. Chaque événement porte dans ses métadonnées : montant, tentative, code de refus Stripe le cas échéant, identifiant de commande de frais. Jamais de donnée de carte autre que marque et 4 chiffres.

---

## 12. Sans risque (D5, D10)

| Situation | Ce qui se passe | Restaurant | Équipe |
|---|---|---|---|
| Stripe ne répond pas à la réservation | Réservation acceptée sans empreinte | Pastille « Sans empreinte » | `guarantee_stripe_unavailable` |
| Webhook en retard | La page de retour interroge Stripe via l'API | — | — |
| Webhook perdu | Les tâches §5.4 et §9.2 relisent Stripe | — | Alerte après 1 h |
| Prélèvement sans réponse | `charge_pending`, relu après 10 min | « Prélèvement en cours » | Alerte après 1 h |
| Double clic, même webhook reçu deux fois | Index unique d'une tentative en cours, transitions conditionnelles, clé d'idempotence Stripe, création de commande idempotente par PaymentIntent | — | — |
| Prélevé mais commande non créée | Recréée toutes les 10 min | — | `guarantee_order_creation_failed` |
| Compte Stripe désactivé après coup | Nouvelles réservations sans empreinte ; actions sur les empreintes existantes en erreur explicite | Message dans les réglages | Alerte |
| Panique dans le module | Rattrapée (`safego`, middleware HTTP, `cron.Recover`) | — | `panic_recovered` |

---

## 13. Tests et critères d'acceptation

- **Stripe** : interface autour des appels Stripe du module (comme les autres services testés) pour des tests unitaires sans réseau ; tests de bout en bout en mode test Stripe sur un compte connecté de test (cartes `4242…` succès, `4000 0027 6000 3184` authentification exigée, `4000 0000 0000 9995` fonds insuffisants).
- **Intégration Postgres** :
  - création avec empreinte → `awaiting_guarantee` occupe le créneau ; deux réservations simultanées sur la dernière place → une seule (verrou du lot A) ;
  - webhook carte enregistrée → `confirmed`, empreinte `active` ; reçu deux fois → un seul effet ;
  - abandon → annulation et créneau libéré ; abandon alors que la session est payée → confirmée ;
  - prélèvement réussi → une commande close, `order_source = 'RESERVATION'`, une ligne de frais `no_show` au taux de la catégorie choisie, un paiement `BOOKING` sur la sentinelle `RESERVATION`, un ticket, `cmd/verify_fiscal` OK, pas de crédit fidélité ni de statistique client ;
  - même PaymentIntent finalisé deux fois (réponse + webhook) → une seule commande ;
  - refus, authentification exigée, 3 tentatives max, montant au-delà du maximum refusé ;
  - remboursement partiel puis total → deux avoirs, empreinte `refunded` ;
  - libération sur `completed`, sur annulation à temps ; échéance passée → `expired` ;
  - fermeture de caisse → le paiement `RESERVATION` est rattaché et apparaît dans le Z.
- **Site** : parcours complet avec la compétence `verify` (acceptation obligatoire, retour, annulation tardive annoncée).
- **Critère** : sur un établissement de test en mode test Stripe, réserver en ligne avec une carte de test, marquer absent en caisse, prélever → le client reçoit l'e-mail avec le ticket, la commande apparaît dans l'historique et dans le Z, la vérification fiscale passe.

---

## 14. Ordre de mise en service

Tout le plan part en production ensemble (D16 de la vue d'ensemble).

1. Staging : lot C1 recetté (lignes de frais : table, lecteurs et fronts, vérification fiscale passée) avant de recetter le prélèvement.
2. Production : migrations dans l'ordre des lots, dont `booking_guarantees` (et la catégorie de TVA `-2`) ; puis API, back-office, site de réservation, caisse. Empreinte **désactivée** partout (réglage faux par défaut).
3. CGV de WelloResto mises à jour (mention de la politique d'empreinte), en dernier.
4. Activation sur un établissement pilote en mode réel, avec Ilies.

---

## 15. Liste de contrôle

- [x] Migration `booking_guarantees` `.up` / `.down`, commentaires SQL ; catégorie de TVA `-2` (vérifier qu'elle est libre en production) ; constante `models.TVACategoryNoShowID`. (239 ; la migration refuse de continuer si `-2` existe avec un autre type.)
- [x] Statut `awaiting_guarantee` (machine d'états, conflits, listes, dont `activeBookingStatuses` de `locations`).
- [x] Rapport de caisse : catégorie `-2` dans la ventilation de TVA (§8.2).
- [x] Import de carte : vérifier qu'une catégorie de type inconnu (`NO_SHOW`) est ignorée (`loadImportTvaRates` lit toutes les catégories actives). (Vérifié : ignorée ; `GET /tva_rates` ne la renvoie pas non plus.)
- [x] Module `internal/modules/bookingguarantee` (handler, service, repository, models) + routes. (§17)
- [x] Méthodes Stripe (`internal/infrastructure/stripe/booking_guarantee.go`) : client, Checkout setup, SetupIntent, PaymentIntent hors session, Checkout paiement, detach, refund, relectures. (Vérifiées en mode test, §17.3.)
- [x] Création publique (après `COMMIT`), repli D5, routes publiques `guarantee-status` et `guarantee/retry`.
- [x] Webhooks (aiguillage avant le `switch` par défaut, recherche par PaymentIntent pour les charges).
- [x] Actions du personnel : prélever, lien, libérer, rembourser, annulation tardive.
- [x] `CreateBookingFeeOrder`, `closeFeeOnlyOrder`, `RefundBookingFeeOrder`, sentinelle `RESERVATION`, `order_source`. (Test Postgres passé sur staging le 2026-12-12.)
- [x] Z : requalification `RESERVATION`.
- [x] Exclusions fidélité, statistiques, avis, analyses ; libellé d'export. (API ; listes de canaux du back-office en partie 3.)
- [x] Tâches `ExpireAwaitingGuarantees` (5 min), `ReconcileBookingGuarantees` (10 min), `ExpireBookingGuarantees` (quotidienne).
- [x] Gabarits e-mail : bloc politique dans la confirmation, `booking_guarantee_charged.html`, `booking_guarantee_payment_link.html` + tests de rendu.
- [x] Caisse, back-office, site. (Partie 3 : site §18.1, back-office §18.2, caisse §18.3 ; caisse non commitée.)
- [x] Événements `guarantee_*`, source `backoffice`.
- [ ] Tests §13. (API : Postgres et mode test Stripe passés, §17.3 ; site et chaîne complète à la recette.)
- [x] ~~Repris de C2 (reporté le 2026-12-12, `docs/lignes-de-frais.md` §13) : `applyDeliveryRules` ventile les frais de livraison au taux de la catégorie -1 au lieu du taux le plus élevé du panier ; test 9 de `docs/lignes-de-frais.md` §8.~~ Remplacé le 2026-12-12 (§16.5) : le prix garde le taux le plus élevé du panier et `freezeOrderVAT` fige ce même taux.
- [x] `docs/decisions.md` : entrée datée ; `CLAUDE.md` si une variable ou une tâche est ajoutée.

---

## 16. Mise en œuvre — partie 1 : fondations dans l'API (2026-12-12)

Codée sur `staging` avant le module d'empreinte. La partie 2 ajoutera Stripe, les routes, les webhooks et les tâches ; la partie 3 le site, le back-office et la caisse. Rien n'est encore visible : aucune empreinte n'est demandée tant que la partie 2 n'existe pas.

### 16.1 Ce qui est fait

| Sujet | Où |
|---|---|
| Migration 239 | `migrations/todo/239_booking_guarantees.{up,down}.sql` : réglages `guarantee_*`, `bookings.late_cancellation`, tables `booking_guarantees` et `booking_guarantee_attempts`, canal `RESERVATION` dans `chk_orders_order_source`, catégorie de TVA `-2` `NO_SHOW` à 10 %. Refuse de continuer si `-2` existe déjà avec un autre type. |
| Commande de frais | `order_life_cycle/booking_fee_order.go` : `CreateBookingFeeOrder`, `closeFeeOnlyOrder`, `RefundBookingFeeOrder`. |
| Sentinelle et canal | `models.ReservationCashRegisterID`, `SourceReservation`, `models.TVACategoryNoShowID`, `models.NotBookingFeeOrderSQL`. |
| Réouverture refusée (Q4 de `docs/lignes-de-frais.md`) | `fiscal/reopen.go` : `ErrReopenBookingFeeOrder` (409, « Cette commande de frais de réservation ne peut pas être rouverte. Pour rendre l'argent au client, faites un remboursement depuis la réservation. ») ; absente de la liste des commandes réouvrables. |
| Z | `cash_registers` : requalification des paiements `BOOKING` portés par `RESERVATION` ; commandes `RESERVATION` traitées comme `KIOSK` ; catégorie `-2` dans la ventilation, seulement quand elle a un montant. |
| Moyen de paiement `BOOKING` (ajouté le 2026-12-12, §16.2) | `models.BookingFeeMOP`, libellé « Frais de réservation » (`labels`, migration 239 ; facture PDF) : sa propre ligne au Z, dans les rapports, l'export, les analyses (clé `BOOKING`), la caisse (`MethodOfPaymentEnum.bookingFee`) et le back-office (analyses, synchronisation comptable). Synchronisation comptable : compte `BOOKING` s'il est saisi, sinon celui de `STRIPE`. Exclu du rapport comptable « saisie en magasin » comme `STRIPE`. |
| Exclusions | Statistiques et fidélité client (`ApplyOrderToCustomerStats`, `UpdateLoyaltyFromOrder`, contrôle de dérive, `cmd/backfill_customer_stats`, statistiques de fidélité). Nombre de commandes et panier moyen des analyses. Périmètre « saisie en magasin » des rapports, des annulations, des statistiques et de l'export comptable. |
| Export comptable | Canal `RESERVATION` libellé « Réservation » (API). |
| Produits | Une catégorie de frais (`tva_id` négatif) n'est jamais acceptée sur un produit (`AND tva_id > 0`). |
| Statut `awaiting_guarantee` | `bookingcore` : occupe le créneau ; transitions vers `confirmed`, `pending` ou `cancelled`. Masqué des listes du personnel (caisse, plan de salle, back-office sans filtre de statut) ; lisible quand on demande la réservation par son identifiant ou son numéro. |
| TVA de la livraison (§16.5) | Taux le plus élevé de la commande, au prix (`applyDeliveryRules`, comme avant le lot) et figé sur la commande (`freezeOrderVAT`, à chaque écriture tant qu'elle est ouverte) ; catégorie `-1` seulement pour une commande sans ligne au taux connu. Le premier essai (prix au taux de `-1`) a été retiré. |

### 16.2 Choix faits en codant

- `CreateBookingFeeOrder` renvoie `(orderID, created, err)` : `created` est faux quand la commande existait déjà pour ce PaymentIntent (réponse puis webhook). `StripeAccountID` est retiré de l'entrée : les frais Stripe seront lus après le `COMMIT` par le module d'empreinte.
- Idempotence par une requête locale (`stripe_payments` joint aux paiements de vente actifs) plutôt que par `GetActivePaymentsByIntent` du paquet des webhooks, pour ne pas faire dépendre `order_life_cycle` des webhooks.
- La commande passe par `CreateOrder`, comme les autres : il accepte une commande sans article.
- La ligne `stripe_payments` du prélèvement est marquée `CAPTURED` dès la création. Le prélèvement hors session est déjà capturé ; sans ce statut, la tâche `CapturePayments` (`tasks/payments.go`) tenterait une capture 12 h plus tard.
- `RefundBookingFeeOrder(ctx, merchantID, orderID, amountCents, stripeRefundRef, userID)` n'est pas idempotente à elle seule : elle s'exécute dans la transaction du module d'empreinte, qui n'émet que la différence avec `refunded_amount_cents`, sous verrou (§6.3). Elle refuse un montant supérieur au ticket de vente. Le paiement négatif n'a pas de PaymentIntent, pour que les webhooks de remboursement ne le confondent pas avec la vente.
- Exclusions écrites `COALESCE(order_source, '') <> 'RESERVATION'` : une ancienne commande sans canal reste comptée. Les périmètres « saisie en magasin » excluent `RESERVATION` comme ils excluent déjà `SCANNORDER`.
- Une réservation `awaiting_guarantee` est masquée des listes parce que le client n'a pas encore donné sa carte et qu'elle peut disparaître dans les minutes qui suivent ; elle occupe quand même le créneau, pour qu'aucune autre réservation ne le prenne.
- **Moyen de paiement propre `BOOKING`** (demande d'Ilies du 2026-12-12 : « un label séparé des autres, avec sa propre ligne »). Avec `STRIPE`, les frais tombaient dans la ligne « ScanNOrder » du Z. Même schéma que `KIOSK` pour la borne (`docs/KIOSK_DECISIONS.md`, « Distinction MOP borne (KIOSK) vs carte bancaire (CB) ») : la ligne `stripe_payments` est écrite parce que le paiement porte un PaymentIntent, pas à cause du code. Code de 10 caractères au plus : `cash_registers_items.mop` est en `varchar(10)` (`RESERVATION`, 11 caractères, aurait fait échouer la fermeture de caisse). Sans ce code dans la caisse, `fromServerMop` l'aurait affiché comme des espèces.

### 16.3 Tests

- Unitaires : `TestApplyDeliveryRules_VATAtHighestBasketRate` (frais de 3 € : panier à 10 % → HT 273 / TVA 27 ; à 20 % → 250 / 50) ; tests d'export par canal passés à 6 canaux ; `go test ./...` vert.
- Postgres (staging) : `TestOrderLifeCycleRepository_FreezeOrderVAT_Postgres` (taux figé = le plus élevé des lignes ; commande mixte 10 % + 20 % → 20 % ; sans ligne → catégorie `-1`). Attentes mises à jour pour le lot D : 6 canaux (`TestAccountingAutoMode_Postgres`) ; commande `RESERVATION` hors du périmètre « saisie en magasin » (`TestOrderVATLinesOrderFees_Postgres`, `TestOrderFeesReaders_Postgres`, écrits au lot C1 avant cette décision). `TestOrderFeesReaders_Postgres` peut échouer s'il tourne en même temps que `pos/accounting` (données partagées) ; seul, il passe.
- Postgres : `TestCreateBookingFeeOrder_Postgres` vérifie la commande close `RESERVATION`, la ligne `no_show` à 10 %, le paiement `BOOKING` scellé sur la sentinelle et sa ligne Stripe marquée `CAPTURED`, le ticket, le client non crédité, le second appel sans doublon, la réouverture refusée, le remboursement partiel avec avoir et le refus d'un remboursement au-delà du ticket. **Passé sur staging le 2026-12-12**, migration 239 jouée. Suites Postgres relancées avec la migration (caisse, export comptable, ticket, fiscal, vérification fiscale, archive, lignes de frais, cycle de vie, analyses, commandes) : seuls les échecs connus d'avant.

### 16.4 Points ouverts

- ~~Libellé « ScanNOrder » des frais au Z~~ : tranché le 2026-12-12, moyen de paiement propre `BOOKING` (§16.2).
- ~~TVA des frais de livraison~~ : tranché le 2026-12-12, option 1 de §16.5.
- Les listes de canaux du back-office sont écrites en dur (export comptable, assistant, synchronisation comptable, rapports financiers, TVA, filtres de commandes) : `RESERVATION` y sera ajouté en partie 3.

### 16.5 TVA des frais de livraison : vérification réglementaire (2026-12-12)

Demandée par Ilies pour confirmer la règle « catégorie `-1` ». Lecture de la doctrine fiscale (BOFiP), pas un avis d'expert-comptable.

- **Base** : les frais de transport réclamés au client font partie de la base d'imposition (BOI-TVA-BASE-10-10-10 § 1, art. 267 CGI).
- **Taux** : des frais accessoires sont taxés au même taux que l'opération à laquelle ils se rattachent, même facturés à part. « Les frais de transport inclus dans la base d'imposition sont taxés au taux du produit livré » (BOI-TVA-LIQ-10-20140919 § 50 et § 70 ; version archivée, le principe est repris par BOI-TVA-CHAMP-60-30-20250514 § 90 : un élément accessoire suit l'opération dont il fait partie).
- **Transport à son propre taux (20 %)** seulement s'il est une prestation distincte de la vente : vente « départ », marchandise transportée aux risques de l'acheteur, rémunération particulière (BOI-TVA-BASE-10-20-10 § 140 à 160). Quand le vendeur répond de la marchandise jusqu'à la livraison, le transport est un élément du prix de vente (§ 170). C'est le cas d'un restaurant qui livre ses plats.
- **Repas livrés** : 10 % pour la nourriture préparée en vue d'une consommation immédiate livrée au client, alcool exclu (20 %) (BOI-TVA-LIQ-30-10-10 § 300 et § 320).
- **Commande à plusieurs taux** (plats à 10 % et alcool à 20 %) : aucun texte ne traite les frais de livraison. Deux méthodes défendables :
  - ventilation au prorata des montants de chaque taux : celui qui réalise des opérations à des taux différents doit « ventiler les recettes » (BOI-TVA-BASE-10-10-10 § 470 ; BOI-TVA-CHAMP-60-30 § 160, répartition « à proportion ») ;
  - taux le plus élevé de la commande sur la totalité des frais : ce que l'administration peut appliquer faute de ventilation (BOI-TVA-BASE-10-10-10 § 470), et la règle d'une opération unique comprenant un élément au taux normal (BOI-TVA-CHAMP-60-30 § 100). Sûr, mais il taxe un peu trop quand il y a de l'alcool.
- **Livraison faite par Uber Eats ou Deliveroo** : facturée par la plateforme, hors de ces frais.

**Conséquence** : une commande livrée sans alcool doit porter des frais de livraison à 10 %. Le système les taxe depuis le 2026-10-04 au taux de la catégorie `-1` (20 % sur staging, libellé « TVA Delivery fees 20% » ; `docs/TVA_FIGEE_LIGNES_COMMANDE.md`) : TVA trop élevée. Ce n'est pas un risque de redressement, mais l'établissement reverse plus que dû : la TVA portée sur un ticket est due même si elle est trop élevée (art. 283-3 CGI).

**Options** (choix d'Ilies attendu) :
1. **Taux le plus élevé de la commande** (recommandé) : `applyDeliveryRules` revient au taux le plus élevé du panier, et la clôture fige ce taux dans `orders.delivery_fees_tva_rate` au lieu de celui de `-1`. Un seul taux par commande : aucun lecteur ne change.
2. **Prorata** : le plus juste, mais les frais d'une commande se répartissent sur plusieurs taux, ce que les lecteurs actuels (un seul taux de frais par commande) ne savent pas faire. Naturel avec les lignes de frais de C2 (reporté).
3. Garder `-1` en le passant à 10 % : juste sans alcool, trop bas sur la part alcool d'une commande mixte. Non recommandé.

**Décision d'Ilies (2026-12-12) : option 1.** Taux de la catégorie `-1` en production : 20 %.

Mise en œuvre :
- `applyDeliveryRules` revient au taux le plus élevé du panier (le changement de la partie 1 est retiré).
- `freezeOrderVAT` fige sur la commande le taux le plus élevé de ses lignes, lu comme le ticket (taux figé de la ligne, à défaut sa catégorie). Il le fait à chaque écriture tant que la commande est ouverte. Repli sur la catégorie `-1` seulement pour une commande sans ligne au taux connu.
- Les lecteurs (ticket, Z, rapports, export, analyses) lisent déjà le taux figé : ils ne changent pas.
- Les commandes closes gardent leur taux. Pas de reprise de l'historique : un ticket émis ne change pas.

---

## 17. Mise en œuvre — partie 2 : Stripe, actions, webhooks et tâches dans l'API (2026-12-12)

Codée sur `staging` en quatre commits (`4c7ce57` module et réglages, `9a36234` parcours en ligne, `36ac35f` prélèvement, webhooks et tâches, puis tests et documentation). Rien n'est visible tant qu'un établissement n'active pas l'empreinte (désactivée par défaut) ; les écrans viennent en partie 3.

### 17.1 Ce qui est fait

| Sujet | Où |
|---|---|
| Appels Stripe | `internal/infrastructure/stripe/booking_guarantee.go` : client, session Checkout `mode=setup` intégrée, relectures, prélèvement hors session (refus de carte rendus dans le résultat, erreur = issue inconnue), lien de paiement (Checkout `mode=payment`), détachement, remboursement, état du compte. |
| Réglages | `GET` / `PUT /bookings/settings/guarantee` (écriture : permission `bookings.manage`). Activation refusée sans compte Stripe prêt (vérifié en direct) ni catégorie de TVA `-2` active. |
| Parcours en ligne | `reservation` : acceptation obligatoire (`guarantee_acceptance_required`), réservation `awaiting_guarantee` et empreinte `awaiting` dans la transaction, session Stripe après le `COMMIT`, repli D5. Routes publiques `GET …/guarantee-status` et `POST …/guarantee/retry`. Annulation tardive en ligne : drapeau posé, empreinte gardée. Bloc « Empreinte bancaire » dans l'e-mail de confirmation. |
| Actions du personnel | `GET /bookings/{id}/guarantee` (empreinte, tentatives, historique, `can_*`), `POST …/charge`, `…/payment-link` (e-mail ou SMS), `…/release`, `…/refund` ; `GET /bookings/guarantees?filter=to_process`. `PATCH /bookings/{id}/cancel` accepte `late`. |
| Conclusion d'un prélèvement | `bookingguarantee/charge.go` : `finalize`, une seule fonction pour la réponse de Stripe, les webhooks et la tâche. Commande de frais (`CreateBookingFeeOrder`), frais Stripe, e-mail `booking_guarantee_charged.html` avec le ticket PDF. |
| Webhooks | `internal/webhook/stripe/booking_guarantee.go`, aiguillés avant tout autre traitement : métadonnée `channel` pour `checkout.session.*`, `payment_intent.*`, `setup_intent.*` ; recherche en base du PaymentIntent pour `charge.refunded` et `charge.dispute.*`. Module : `bookingguarantee/webhook.go`. |
| Tâches | `ExpireAwaitingGuarantees` (5 min), `ReconcileBookingGuarantees` (10 min), `ExpireBookingGuarantees` (4 h 30, heure du serveur) ; `internal/tasks/booking_guarantees.go`, une instance à la fois (verrou). |
| Suivi de la réservation | `SyncBooking` après refus, annulation, venue, déplacement, et après l'annulation ou la modification en ligne : carte libérée, échéance et couverts suivis. |
| Gabarits | `booking_guarantee_charged.html`, `booking_guarantee_payment_link.html` (+ exemples de rendu). |

### 17.2 Choix faits en codant

- **Réglages sur une route à part** (`/bookings/settings/guarantee`) plutôt que dans `PUT /bookings/settings` : l'activation a ses propres refus (Stripe, TVA), qui n'ont pas à bloquer les autres réglages.
- **Compte Stripe vérifié en direct** (`charges_enabled`) à l'activation, à la lecture des réglages et à chaque ouverture de session.
- **Un seul point de suivi, `SyncBooking`**, appelé par le module des réservations après ses changements, au lieu de la fonction de transition de `bookingcore` (§9.1) : `bookingcore` ne contient que des règles, sans base ni Stripe. La réservation passée « venue » à la clôture de sa commande (`order_life_cycle`) n'appelle pas `SyncBooking` (dépendance circulaire) : sa carte est libérée par la tâche quotidienne. Sans risque : une réservation venue n'est pas prélevable.
- **Modification en ligne** : elle ne change pas le nombre de couverts (comportement existant). L'empreinte suit les couverts quand le personnel les change.
- **`stripe_account_id` renvoyé au site** : Stripe.js en a besoin pour un compte connecté ; ce n'est pas un secret.
- **Lien de paiement** : son envoi ne change pas le statut de l'empreinte (`requires_action` ou `charge_failed`). Une tentative en cours (index unique) bloque prélèvement et nouveau lien. Seul le paiement conclut un lien : le client peut réessayer sur la page Stripe.
- **L'argent reçu est toujours enregistré**, même si l'empreinte a été libérée ou a expiré entre-temps (lien payé juste avant sa fermeture) ; diagnostic `guarantee_state_mismatch` en `warn`. Lien payé au moment où le personnel libère la carte : paiement enregistré, libération refusée (« Les frais ont déjà été prélevés. »).
- **Issue inconnue d'un prélèvement** (délai, réseau) : la tâche renvoie la même demande avec la même clé d'idempotence, ce qui rend le résultat déjà obtenu ou fait le prélèvement s'il n'avait pas été reçu. Pas de renvoi au-delà de 23 h (Stripe garde la clé 24 h) ; l'alerte d'1 h a prévenu avant.
- **Refus définitif de Stripe** (requête invalide : carte détachée ou inutilisable, accès refusé) : rendu comme un refus (`charge_failed`), pas comme une issue inconnue qui resterait « en cours ». Constaté en mode test.
- **Remboursement** : clé `bkg-guarantee-refund-{booking_id}-{remboursé jusque-là}-{montant}`, un double clic ne rembourse qu'une fois. L'avoir est émis au webhook, sous verrou, pour la seule différence avec le cumul enregistré.
- **E-mail du ticket** envoyé au premier rattachement de la commande à la tentative (écriture conditionnelle) : réponse et webhook simultanés donnent un seul e-mail. Journalisé comme facture (`outbound_messages`, domaine `order_invoice`) pour que la tâche des factures en ligne n'en envoie pas une seconde. Envoyé même si l'établissement a coupé les e-mails de réservation : c'est un justificatif de paiement.
- **Frais Stripe** : pas encore disponibles juste après le prélèvement (constaté en mode test, disponibles 2 s plus tard). La tâche de rattrapage les relit pendant 48 h tant qu'ils valent 0.
- **Abandon** : 15 min après la dernière session (`updated_at`), pas après la création ; « Réessayer » prolonge l'attente.
- **Réservation restée `awaiting_guarantee`** après un arrêt du serveur entre deux étapes : rattrapée par la tâche d'abandon. Empreinte sans session → repli D5 avec les messages habituels ; carte enregistrée → réservation confirmée avec sa carte ; carte libérée → réservation annulée.
- **Webhooks `payment_intent.*`** : le PaymentIntent est relu chez Stripe avant d'être appliqué ; l'ordre d'arrivée des événements est sans effet.
- **Base indisponible pendant l'aiguillage d'un remboursement** : erreur renvoyée à Stripe, qui renverra l'événement ; jamais laissé au flux ScanNOrder, qui rembourserait la commande de frais.
- **Actions du personnel** : aucune permission supplémentaire (D7), source `pos` par défaut, auteur lu dans le jeton.

### 17.3 Tests

- Unitaires : texte de la politique et messages de refus, réglages, rendu des deux gabarits et du bloc de confirmation, aiguillage des webhooks (`TestDispatchBookingGuarantee` : événements d'empreinte, ScanNOrder laissé à son flux, base indisponible).
- Postgres (staging, données créées puis supprimées), Stripe et commande de frais remplacés par des doublures — `internal/modules/bookingguarantee/postgres_integration_test.go`, **7 tests passés le 2026-12-12** :
  - prélèvement réussi : commande, e-mail avec ticket, journal ; webhook du même PaymentIntent sans effet ; second prélèvement refusé ;
  - refus, validation demandée, trois tentatives au plus, montant au-delà du maximum, réservation non prélevable, échéance passée, libellé « annulation tardive » ;
  - issue inconnue puis rattrapage : même clé, mêmes paramètres, une commande ;
  - lien de paiement : canaux, une tentative à la fois, événement d'un autre compte ignoré, paiement enregistré une fois ;
  - libérations : personnel, réservation venue, échéance passée, lien payé pendant la libération ;
  - remboursements partiel puis total (webhook reçu deux fois), litige perdu et gagné ;
  - abandon, carte enregistrée sans webhook, session jamais créée, réservation restée en attente, carte enregistrée après l'abandon.
- **Mode test Stripe** sur le compte connecté de l'établissement de démonstration (`STRIPE_E2E_ACCOUNT=acct_… go test -tags stripe_e2e ./internal/infrastructure/stripe/ -run BookingGuarantee -v`, refuse toute clé qui n'est pas de test), **passé le 2026-12-12** :
  - session `mode=setup` intégrée sur un compte connecté acceptée (le point « à vérifier en tout premier » de §5.2) ;
  - prélèvement hors session réussi, rejoué avec la même clé : même PaymentIntent ;
  - refus rendu dans le résultat (`generic_decline`) ; validation demandée (carte 3184) ;
  - lien de paiement créé et fermé ; remboursements, rejoués avec la même clé : un seul ;
  - cartes détachées, second détachement sans erreur ; prélèvement sur carte détachée rendu comme un refus.
  - La carte de test « fonds insuffisants » (9995) est refusée dès son enregistrement : le refus au prélèvement est testé avec la carte 0341.

### 17.4 Points ouverts

- **SMS du lien de paiement** : réglé le 2026-12-12 (décision d'Ilies) par un lien court vers la page de la réservation (§7.3) ; `payment_due` dans la vue publique et route `…/guarantee/payment` (§5.1). Test Postgres `TestGuaranteePaymentLinkSMS_Postgres`. Le bouton « Régler les frais » du site est fait en partie 3.
- **Partie 3** : site de réservation (formulaire Stripe intégré, `VITE_STRIPE_PUBLISHABLE_KEY` — pas encore posée sur le déploiement staging du site, Ilies la pose ; attente de validation, « Réessayer », « Régler les frais »), back-office (réglages, liste « Empreintes à traiter », actions, canal `RESERVATION` dans les listes en dur), caisse (non commitée).
- **Chaîne complète** (vraie commande de frais, Z, `cmd/verify_fiscal`) : critère de §13, à faire à la recette sur l'établissement de démonstration.
- **Alertes** : une tentative sans réponse depuis plus d'1 h écrit `guarantee_charge_pending_too_long` toutes les 10 min ; l'alerte e-mail regroupe par type et par établissement (pas de renvoi avant 6 h).

---

## 18. Mise en œuvre — partie 3 : écrans (2026-12-12)

### 18.1 Site de réservation (`luxury-table-booking`, branche `staging`)

| Élément | Fait |
|---|---|
| Configuration | `open-hours` lu avec `guarantee` (`RestaurantInfo.guarantee`). |
| Coordonnées | Si l'empreinte s'applique au nombre de convives : encadré « Empreinte bancaire », texte de la politique (aperçu calculé comme `PolicyText`, vérifié par un test), **case obligatoire**, bouton « Continuer vers le paiement sécurisé ». Texte changé (autre nombre de convives) : case à recocher. `guarantee_acceptance_required` de l'API (réglages changés depuis le chargement) : encadré affiché avec le texte de l'API, configuration rechargée, rien n'est créé. |
| Carte | **Sur la page de la réservation**, pas dans une 4ᵉ étape du formulaire : la page survit à un rechargement et sert aussi au retour du client. La session de la création y est passée par l'état de navigation ; sans elle (rechargement, retour plus tard) : « Votre réservation n'est pas encore confirmée… gardée 15 minutes » + « Enregistrer ma carte » (`guarantee/retry`). Formulaire Stripe intégré (`initEmbeddedCheckout`, `stripeAccount` = compte du restaurant), un seul à la fois (ouvertures enchaînées, destruction au démontage). Formulaire qui ne s'affiche pas : « Réessayer » (nouvelle session). |
| Validation | `onComplete` ou retour `?guarantee=return` : « Validation de votre carte… », `guarantee-status` toutes les 2 s pendant 60 s. Confirmée → page relue (« Carte Visa •••• 4242 enregistrée » + politique). Délai dépassé → « Vérifier à nouveau » / « Réessayer ». Réservation annulée entre-temps → page relue (écran « annulée »). |
| Pendant l'attente | Statut `awaiting_guarantee` : écran « Dernière étape : votre carte », badge « Carte à enregistrer » ; « Modifier » masqué (le montant de la session est figé), « Annuler » gardé. |
| Annulation | `late_cancellation_fee_cents > 0` : bandeau « Annulation tardive : 40,00 € pourront être prélevés. Annuler quand même ? ». |
| Frais à régler | `payment_due` : encadré (libellé, montant, « Lien valable jusqu'au… »), bouton « Régler les frais » → `GET …/guarantee/payment` → page Stripe. Retour `?guarantee=paid` : « Paiement reçu », encadré masqué. Déjà payé : message, page relue. Paramètres `guarantee`/`session_id` retirés de l'adresse après lecture. |
| Erreurs | `request()` garde le code de l'API quand un refus arrive avec un code HTTP (routes de l'empreinte) ; messages client en français dans `STATUS_MESSAGES`. |
| Stripe.js | `@stripe/stripe-js` **v8** (Stripe.js « clover »), même version d'API que les sessions créées par l'API (stripe-go v84, `2025-12-15.clover`) ; ne pas passer en v9+ sans monter stripe-go. Clé `VITE_STRIPE_PUBLISHABLE_KEY` (ajoutée à `.env.example`) ; absente → formulaire indisponible, message au client, erreur en console. |

Fichiers : `src/lib/guarantee.ts` (textes, regroupés pour une future traduction), `src/lib/stripe.ts`, `src/components/GuaranteeCheckout.tsx`, `src/components/BookingGuarantee.tsx`, `src/lib/api.ts`, `src/pages/Index.tsx`, `src/pages/Reservation.tsx`, `src/components/BookingForm.tsx`, `src/components/StatusBadge.tsx`.

Vérifié le 2026-12-12 : tests unitaires (`src/lib/guarantee.test.ts`, 7) ; parcours dans un navigateur (iPhone 13) contre un faux `/rsv` et un faux Stripe.js, 23 contrôles passés, aucune erreur JavaScript (recette décrite dans `.claude/skills/verify/SKILL.md` du site) ; `npm run build`. **Non vérifié** : le vrai formulaire Stripe (clé publique absente en local) — à la recette, avec `VITE_STRIPE_PUBLISHABLE_KEY` posée sur le déploiement staging du site.

### 18.2 Back-office (`wello-back-office-staging`, branche `staging`)

| Élément | Fait |
|---|---|
| Réglages | Carte « Empreinte bancaire » dans Réservations › Paramètres (`GuaranteeSettingsCard`) : interrupteur, frais par personne, à partir de N couverts, annulation gratuite jusqu'à N h avant, explication des deux délais (§4, cas « jamais tardive en ligne », « entre X h et Y h », « moins de X h »), **aperçu du texte vu par le client** recalculé pendant la saisie (même texte que `PolicyText`, vérifié par un test), TVA des frais et délai de prélèvement affichés. Enregistrement propre à la carte (`PUT /bookings/settings/guarantee`), refus de l'API affichés avec leur message. |
| Stripe pas prêt | Bandeau « Paiements en ligne à activer » + « Activer les paiements » (`POST /integrations/scannorder/onboarding`, même compte que ScanNOrder) ; interrupteur bloqué tant que l'empreinte est désactivée. **Écart** : le retour de Stripe se fait sur l'adresse de retour déjà configurée pour ScanNOrder, pas sur Réservations › Paramètres (l'API ne prend pas d'adresse de retour ; pas utile de l'ajouter pour un réglage fait une fois). |
| Liste | Carte « Empreintes à traiter (N) » en haut de Réservations › Liste (`GET /bookings/guarantees?filter=to_process`), masquée quand vide ; « Traiter » ouvre le détail. Statuts `no_show` (« Absent »), `awaiting_guarantee` (« Carte en attente »), `completed` affichés et filtrables (les deux premiers). |
| Détail | Bloc « Empreinte bancaire » dans le détail d'une réservation (`BookingGuaranteePanel`) : statut, carte, frais prévus (« 20,00 € × 4 »), prélevé / remboursé, échéance, annulation tardive, conditions acceptées, historique en français. Actions selon `can_*` avec `source = "backoffice"` : **Prélever** (montant modifiable à la baisse, confirmation), **Envoyer un lien de paiement** (e-mail ou SMS), **Rembourser** (montant, confirmation), **Libérer la carte** (confirmation). |
| Canal `RESERVATION` | Ajouté à la déclaration de TVA (`vatChannels`) : sans lui, la page envoyait les 5 autres canaux et l'API **excluait** les frais de réservation de la déclaration. Libellé « Réservation » pour l'export comptable (`AccountingExportDialog`). **Pas** ajouté aux filtres d'analyse (`orderFilters.ts`, assistant) : l'API d'analyse (`analytics.OrderSources`) ne le connaît pas et refuserait le filtre ; sans filtre, les frais restent comptés dans le chiffre d'affaires (§8). |
| Pastille de la liste | Ajoutée le 2026-12-12 (demande d'Ilies) dans la colonne Statut de Réservations › Liste (`GuaranteeListBadge`), d'après `guarantee_status` de `GET /bookings` : mêmes mots que la caisse (« Empreinte », « Sans empreinte », « Prélèvement refusé », « Prélevé »). Pas de colonne : sans empreinte (empreinte non activée, réservation sous le minimum de couverts), la liste reste exactement comme avant. L'explication des délais dans les réglages dit maintenant que l'annulation tardive passe par la caisse (le back-office n'a pas d'action d'annulation). |

Vérifié le 2026-12-12 : 10 tests de rendu (`src/components/reservations/BookingGuarantee.test.tsx`), suites `src/components/reservations` et `src/services` (143 tests), lint des fichiers ajoutés, `npm run build`. **Non vérifié** dans un navigateur contre l'API (connexion requise) : à la recette.

### 18.3 Caisse (`wello_resto_flutter`, non commitée)

Comme convenu, rien n'est commité ni poussé dans la caisse : Ilies la livre par la mise à jour automatique.

| Élément | Fait |
|---|---|
| Architecture | `BookingGuaranteeApi` (`lib/data/api/booking_guarantee_api.dart`) → `BookingGuaranteeService` → `BookingGuaranteeController` (`lib/controllers/bookings/`), enregistrés dans `lib/main.dart`. Modèles dans `lib/models/bookings/booking_guarantee_dto.dart` (statut inconnu → `unknown`, pas de plantage). Chaque action part avec `source = "pos"`. Les refus de l'API (message français dans `data.message`) sont remontés tels quels dans la fenêtre d'erreur habituelle (`runApiAction`). |
| Pastilles du carnet | `BookingGuaranteePill` dans `booking_list_item_tile.dart` (les deux dispositions), d'après `guarantee_status` de `GET /bookings` (§7.1) : « Empreinte » (`active`, `charge_pending`), « Sans empreinte » (`unavailable`), « Prélèvement refusé » (`charge_failed`, `requires_action`), « Prélevé » (`charged`). Rien pour les autres statuts (carte libérée, délai dépassé, remboursé…) ni sans empreinte : un établissement qui ne l'a pas activée voit son carnet comme avant. Pas de débordement vérifié à 360, 640 et 1024 px avec la pastille la plus longue, le compte à rebours et la provenance Web. |
| Détail | Bloc « Empreinte bancaire » (`booking_guarantee_section.dart`) dans `booking_detail_sheet.dart`, pour tous les statuts (le prélèvement se fait après l'absence) : statut, carte, « Frais prévus : 20,00 € × 4 = 80,00 € », prélevé, remboursé, échéance, annulation tardive, historique en français (mêmes libellés que le back-office). Rien sans empreinte ; « L'empreinte bancaire n'a pas pu être chargée » + « Réessayer » si la lecture échoue (le reste du détail reste utilisable). Relu après chaque changement de statut de la réservation, puis 4 s plus tard (la libération de la carte par l'API suit sa réponse). |
| Actions | Selon `can_*` : **Prélever** et **Rembourser** (fenêtre de montant, proposé au maximum, modifiable à la baisse seulement, bouton désactivé hors bornes), **Envoyer un lien de paiement** (montant + « Par e-mail » / « Par SMS » selon les coordonnées du client), **Libérer la carte** (confirmation). Résultat affiché dans une fenêtre après la fin de l'action (message de l'API pour un prélèvement). Fiche relue après chaque action, réussie ou non. |
| Annulation tardive | `booking_action_buttons.dart` : « Annuler la résa » pose « Annulation tardive ? » (Oui / Non, montant maximum rappelé) seulement si la fiche chargée dit `cancel_would_be_late` ; fermer la question abandonne l'annulation. Sans empreinte ou si elle n'a pas pu être lue : annulation simple, comme avant. `PATCH …/cancel` reçoit `late: true` seulement quand c'est oui. |

Vérifié le 2026-12-12 : `flutter analyze` des fichiers touchés sans remarque ; 9 tests de modèle et de contrôleur (`test/models/booking_guarantee_test.dart` : lecture de la fiche, statut inconnu, historique, pastilles, `guarantee_status` absent, saisie des montants, réponse périmée ignorée, échec de lecture, relecture après action) ; 6 tests d'écran (`test/ui/booking_guarantee_section_test.dart` : bloc et actions permises, sans empreinte, échec de lecture, prélèvement avec montant borné, question d'annulation tardive posée ou non). Côté API, `guarantee_status` et `cancel_would_be_late` sont couverts par des tests Postgres (`TestBookingsRepository_Postgres`, `TestGuaranteeCancelWouldBeLate_Postgres`) passés sur staging. **Non vérifié** sur une tablette contre l'API : à la recette.

### 18.4 Points vérifiés et question ouverte (2026-12-12)

- **Compte Stripe** : l'empreinte et ses prélèvements passent par le compte Stripe Connect de l'établissement (`stripe_accounts`, une ligne par établissement, clé primaire `merchant_id`), le même que ScanNOrder, la borne et le TPE Stripe. Prélèvement direct sur ce compte, sans commission WelloResto (D6).
- **Différenciation** : moyen de paiement à part `BOOKING` (« Frais de réservation », renommé « Frais d'absence et d'annulation » le 2026-12-13, D16) sur le Z et dans les exports, distinct de `STRIPE` (ScanNOrder), `KIOSK` (borne) et `CB` (carte en caisse) ; commande de canal `RESERVATION`. Dans le tableau de bord Stripe : description « Frais de non-présentation — {établissement} — réservation {numéro} », métadonnée `channel = booking_guarantee`. Relevé de chaque virement (`docs/payouts-justificatifs.md`) : ligne « Frais de réservation (empreinte bancaire) » ajoutée le 2026-12-12 ; avant, ces frais tombaient dans « Autres encaissements » avec la carte en caisse.
- **Question ouverte (D3)** — **tranchée le 2026-12-13** : prélèvement automatique en option, 5 jours après la réservation (D18 à D22, §19). Question d'origine : Ilies demande s'il est possible de prélever automatiquement en cas d'absence. D3 dit « jamais automatique ». Aujourd'hui rien ne marque une réservation absente sans le personnel ; une empreinte non prélevée est libérée à son échéance. Proposition en attente de sa décision : réglage par établissement, désactivé par défaut, qui prélève le maximum quelques heures après que le personnel a marqué l'absence (le temps de corriger une erreur), jamais sur une simple réservation restée « confirmée ».

---

## 19. Suites du lot D : prélèvement automatique, transitions, libellé, lien par e-mail (2026-12-13)

Décisions d'Ilies du 2026-12-13 (réponses aux questions de §18.4), codées le même jour.

### 19.1 Décisions

| # | Décision |
|---|---|
| D16 | Le moyen de paiement `BOOKING` s'appelle **« Frais d'absence et d'annulation »** (code inchangé). Libellé de la table `labels` (migration 241), ticket PDF, relevé de virement, caisse, back-office (Z, exports, synchronisation comptable). |
| D17 | **Plus de lien de paiement par SMS** : e-mail seulement, même pour une réservation prise par téléphone. `channel = "sms"` → `400 guarantee_channel_invalid`. Les liens déjà envoyés par SMS gardent leur ligne « par SMS » dans l'historique. |
| D18 | **Prélèvement automatique**, réglage par établissement **désactivé par défaut** (`bookings_settings.guarantee_auto_charge`). Il s'applique à l'**absence notée par le personnel** et à l'**annulation tardive faite par le client** en ligne. Jamais à une annulation faite par le personnel, jamais à une réservation restée « confirmée ». Remplace « jamais automatique » de D3 pour les établissements qui l'activent. |
| D19 | Le prélèvement a lieu **5 jours après la date de la réservation, à 10 h** (heure de l'établissement), au plus tôt 24 h après l'e-mail qui l'annonce au client. S'il tomberait à moins d'1 h de l'échéance de 7 jours (D4), il n'est pas prévu : le personnel garde la main. Constantes `AutoChargeDelayDays`, `AutoChargeHour`, `AutoChargeNotice`, `AutoChargeDeadlineGap`. |
| D20 | Le client est **prévenu deux fois** : dans le texte qu'il accepte en réservant (phrase ajoutée par `PolicyText` quand le réglage est actif, figée par empreinte dans `booking_guarantees.auto_charge`) et par un **e-mail** quand le prélèvement est prévu. Sans e-mail du client, pas de prélèvement automatique. Une empreinte prise avant l'activation n'est jamais prélevée automatiquement. |
| D21 | **Annuler le prélèvement prévu = libérer la carte**, depuis la caisse ou le back-office (« Annuler le prélèvement »). Le client qui arrive en retard (`no_show → seated`) l'annule aussi. |
| D22 | **Prélèvement refusé** par la banque : alerte en caisse (`BOOKING_GUARANTEE_FAILED`) et e-mail à l'établissement. Pas de lien envoyé automatiquement, pas de nouvel essai : l'équipe décide (appeler le client, « Envoyer un lien de paiement », ou laisser). |
| D23 | **Annulation tardive par le personnel** : la caisse demande tout de suite « Facturer l'annulation ? ». « Facturer » annule (`late = true`) puis prélève le maximum ; « Ne pas facturer » annule et libère la carte. Remplace la question « Annulation tardive ? » de §7.5. |
| D24 | Transitions ajoutées : **`seated → no_show`** (correction d'une erreur ; la commande ouverte sur la table n'est plus liée à la réservation) et **`no_show → seated`** (client en retard). `no_show → confirmed` et `no_show → cancelled` restent refusées. |
| D26 | (2026-12-14) **Les frais prélevés sont toujours ceux des réglages**, à la main, par lien de paiement ou automatiquement : plus de montant modifiable à « Prélever », « Facturer l'annulation » ni « Envoyer un lien de paiement » (caisse et back-office : simple confirmation avec le montant). L'API prend le montant prévu quand `amount_cents` est absent et refuse tout autre montant (`422 guarantee_amount_fixed`, « Le montant des frais est celui de vos réglages : 80,00 € ») plutôt que de le corriger. Un seul montant par personne pour l'absence et l'annulation tardive (décision d'Ilies : les mêmes pour l'instant). Le **remboursement** garde un montant libre : Stripe rembourse exactement le montant choisi (remboursement partiel possible) sur la carte, et l'avoir du même montant est émis au webhook `charge.refunded` (§6.3, §8.3). |
| D25 | Reportés : régler l'addition avec la carte enregistrée (autre chantier après la mise en service, sans frais WelloResto) ; rattacher à la réservation une commande ouverte sur une autre table (après les tests finaux d'Ilies). |

### 19.2 API

| Élément | Fait |
|---|---|
| Migration `241_booking_guarantee_auto_charge` | `bookings_settings.guarantee_auto_charge`, `booking_guarantees.auto_charge` et `auto_charge_at`, index partiel sur les prélèvements prévus, libellé `BOOKING` de `labels`. **À appliquer** (staging, puis prod après 239 et 240). |
| Sans la migration | Tout marche comme avant : les colonnes sont lues par `to_jsonb(...)->>` (jamais d'erreur si elles manquent), l'option est vue désactivée ; l'activer répond `503 guarantee_auto_charge_unavailable` (« pas encore disponible ») ; la tâche n'écrit qu'un avertissement au premier passage. |
| Réglage | `guarantee_auto_charge` dans `GET/PUT /bookings/settings/guarantee`, avec `auto_charge_delay_days` (5) ; `policy_preview` contient la phrase. Configuration publique (`open-hours`) : `auto_charge`, `auto_charge_delay_days`, pour l'aperçu du site. |
| Création de l'empreinte | `CreateAwaiting` pose `auto_charge = true` dans la même transaction que l'empreinte quand le réglage est actif (le texte accepté l'annonce). |
| Prévoir | `SyncBooking` : absence → `scheduleAutoCharge` ; annulation tardive → idem (le client seulement, `cancelled_by = 'CUSTOMER'`) ; l'annulation en ligne appelle `SyncBookingAsync` après avoir posé le drapeau. `scheduleAutoCharge` réserve d'abord la date (`UPDATE … WHERE auto_charge_at IS NULL`, un seul passage gagne : une seule annonce), puis envoie l'e-mail ; e-mail en échec → date retirée, la tâche réessaie. Pas de date si le personnel a déjà prélevé ou tenté. Événement `guarantee_auto_charge_scheduled` (date, montant). |
| E-mail au client | `booking_guarantee_auto_charge_notice.html`, aux couleurs de l'établissement : « Prélèvement à venir », montant, date du prélèvement, carte, phrase différente pour l'absence et l'annulation tardive, téléphone du restaurant pour le contester, rappel des conditions acceptées. Sujet : « {frais} : prélèvement le {date} — {établissement} ». |
| Tâche | `AutoChargeBookingGuarantees`, **toutes les 10 min**, verrou propre (`booking-guarantees-auto-charge`) : prélèvements dus (montant maximum, source `system`, même chemin qu'un prélèvement du personnel : ticket, commande de frais, Z), puis rattrapage des absences et annulations tardives non prévues (synchronisation perdue, annonce en échec). À part de `ReconcileBookingGuarantees` : les tests d'intégration appellent cette dernière sur toute la base de staging, ils ne doivent pas déclencher de prélèvement. |
| Garde-fous | Avant de prélever : la réservation est toujours absente ou annulée tardivement par le client (sinon annulé, motif `booking_changed`) ; l'annonce est enregistrée (`guarantee_auto_charge_scheduled` à la même date), sinon **plus de prélèvement automatique** pour l'empreinte et diagnostic `guarantee_state_mismatch` (`warn`, étape `auto_charge_unannounced`) — jamais de prélèvement non annoncé. Refus métier (déjà prélevé, tentative en cours, échéance passée) → prélèvement automatique retiré (motif = code). Erreur réseau → nouvel essai au passage suivant. |
| Annuler | Client installé (`seated`) → `guarantee_auto_charge_cancelled` motif `customer_arrived`. Carte libérée → date retirée, `guarantee_released` porte `auto_charge_cancelled: true`. |
| Refus | `finalizeRefused`, pour une tentative `off_session` de source `system`, au premier passage seulement : notification caisse `BOOKING_GUARANTEE_FAILED` et e-mail `booking_guarantee_auto_charge_failed.html` à l'établissement (`merchant.email`, à défaut le premier administrateur actif) : client, téléphone, e-mail, numéro de réservation, motif du refus, échéance, bouton « Voir les réservations ». |
| Fiche | `auto_charge_at` dans la fiche (`GET /bookings/{id}/guarantee`), dans « Empreintes à traiter » et dans la vue publique de la réservation (avec `auto_charge`), seulement si l'empreinte est active et la réservation toujours concernée. |
| Transitions | `bookingcore.CanTransition` : `seated → no_show`, `no_show → seated`. `NoShowBooking` passe par `SetBookingNoShow` (statut + `order_id = NULL`) et note `previous_status` ; `SeatBooking` depuis `no_show` note `previous_status` et synchronise l'empreinte. |
| Lien de paiement | `SendPaymentLink` : canal vide ou `email` ; plus d'interface SMS dans le module (`SetMessaging(mailer, brands)`). Texte de l'e-mail : « Le prélèvement sur votre carte n'a pas abouti : utilisez le bouton ci-dessous pour les régler. » |

### 19.3 Caisse (`wello_resto_flutter`, non commitée)

- Détail : « Prélèvement automatique le 19/12 à 10:00 (80,00 €) » ; le bouton « Libérer la carte » devient « Annuler le prélèvement » (confirmation : le prélèvement n'aura pas lieu, la carte est libérée).
- Lien de paiement : plus de choix SMS ; sans e-mail du client, message « ajoutez l'adresse du client à la réservation ».
- Annulation après le délai gratuit : « Facturer l'annulation ? » — « Ne pas facturer » / « Facturer 80,00 € » (D23). Le résultat du prélèvement s'affiche après l'annulation (depuis le navigateur : le pied d'actions disparaît avec l'annulation).
- Réservation absente : pied d'actions avec « Client arrivé » (installe le client) ; réservation installée : « No-show » garde sa confirmation, qui dit que la commande ouverte n'est plus liée.
- Notification `BOOKING_GUARANTEE_FAILED` : carnet rechargé et message de 30 s « Prélèvement automatique refusé pour {client} : contactez le client ou envoyez-lui un lien de paiement », affiché même si les alertes de réservation sont coupées (il y a une décision à prendre).
- Historique : « Prélèvement automatique prévu le … », « Prélèvement automatique annulé (client arrivé) », « Carte libérée (prélèvement automatique annulé) », tentative du système « … automatiquement ».
- Moyen de paiement `BOOKING` : « Frais d'absence et d'annulation ».

### 19.4 Back-office (`wello-back-office-staging`)

- Réglages : interrupteur « Prélever automatiquement » avec son explication (délai, e-mail au client, annulation possible, annulation par l'équipe jamais automatique, empreintes déjà enregistrées inchangées) ; l'aperçu du texte client ajoute la phrase.
- Détail : ligne « Prélèvement automatique : le … (80,00 €) », bouton « Annuler le prélèvement » (libère la carte) ; « Envoyer un lien de paiement par e-mail », sans choix de canal ; historique comme la caisse (`guaranteeHistory.ts`).
- « Empreintes à traiter » : « prélevés automatiquement le … » à la place de l'échéance quand c'est prévu.
- Libellé `BOOKING` : moyens de paiement, synchronisation comptable.

### 19.5 Site de réservation (`luxury-table-booking`)

- Aperçu de la politique avec la phrase du prélèvement automatique (configuration publique).
- Annulation tardive : « 40,00 € seront prélevés automatiquement 5 jours après la date de la réservation, après un e-mail pour vous prévenir. Annuler quand même ? » quand les conditions acceptées l'annoncent ; sinon la question d'avant.
- Carte enregistrée : « Les frais seront prélevés sur cette carte le {date}. Pour toute question, contactez le restaurant. » quand un prélèvement est prévu.

### 19.6 Tests

- API, unitaires : `TestAutoChargeTime` (J+5 à 10 h, 24 h après l'annonce, trop près de l'échéance, fuseau), `TestAutoChargeable`, `TestPolicyTextAutoCharge`, transitions (`status_machine_test.go`), libellés (ticket, relevé), gabarits d'e-mail rendus.
- API, Postgres sur staging : `TestGuaranteeAutoChargeWithoutSchema_Postgres` (sans la 241 : lectures, réglages, liste à traiter, activation refusée) **passé** ; `TestGuaranteeAutoCharge_Postgres` (prévu, annonce unique, fiche et vue publique, pas avant l'heure, prélevé à l'heure, refus → alertes sans nouvel essai, client arrivé, annulation tardive client prévue / personnel jamais, empreinte d'avant l'activation, carte libérée, date sans annonce, rattrapage) **ignoré tant que la 241 n'est pas appliquée** ; toutes les autres suites de l'empreinte passées sans la 241 ; `TestAttachOrderToBooking_Postgres/absence_après_installation` (commande détachée) passé ; `TestPayoutDocuments_Postgres` réécrit et passé.
- Caisse : 25 tests (modèle, historique, contrôleur, écran : prélèvement prévu, « Client arrivé », « No-show » sur installée, « Facturer l'annulation ? »), `flutter analyze` sans nouvelle remarque.
- Back-office : 17 tests de rendu (aperçu avec la phrase, interrupteur, prélèvement prévu, historique), suite complète (461), lint, build.
- Site : 10 tests (texte avec la phrase, question d'annulation), lint, build.

**Non vérifié** : le parcours complet avec la migration 241 (test Postgres ci-dessus, à relancer après l'application), l'e-mail réel et la notification sur une tablette, à la recette.

## 20. Failles connues (à traiter plus tard)

### 20.1 Hausse du nombre de couverts sans nouvelle empreinte (relevée le 2026-12-21, jugée peu grave)

**Constat.** Le seuil `guarantee_min_party_size` n'est évalué qu'à la création de la réservation. Une modification ne redemande jamais d'empreinte, que ce soit en ligne (`POST /rsv/{slug}/booking/{number}/update`) ou par le personnel (`PATCH /bookings/{booking_id}/reschedule`).

**Conséquences.**
- Une réservation créée sous le seuil, puis portée au-dessus, reste **sans empreinte**. Exemple : seuil à 6, réservation à 4 puis à 8 en ligne. Le restaurant n'a aucune garantie pour un groupe qui en aurait exigé une.
- Une réservation **avec** empreinte suit le nouveau nombre de couverts (`followBooking` → `SetPartySize`). Le montant prélevable (`AmountPerPersonCents × PartySize`) augmente donc. Pourtant, le texte des conditions accepté par le client annonçait le montant calculé pour l'ancien nombre.
- À la baisse sous le seuil, l'empreinte est libérée (`ReleasedPartySize`) : ce sens-là est traité.

**Piste.** À la modification, si le nouveau nombre atteint le seuil et qu'il n'y a pas d'empreinte, passer la réservation en `awaiting_guarantee` avec un lien de saisie. Sinon, au minimum, refuser la hausse en ligne avec un message invitant à contacter le restaurant. Pour une hausse avec empreinte, faire accepter le nouveau montant au client, ou plafonner le prélèvement au montant accepté.
