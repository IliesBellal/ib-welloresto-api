# Robustesse et alertes à l'équipe (lot A)

| | |
|---|---|
| **Objet** | Aucune goroutine ne peut plus arrêter l'API ; les échecs silencieux deviennent visibles ; l'équipe WelloResto reçoit un e-mail quand quelque chose casse ; deux réservations simultanées ne peuvent plus prendre la même dernière place |
| **Statut** | **Codé le 2026-12-11, non commité, non déployé.** Migration `236_ops_alerts` à jouer ; tests Postgres à lancer (§9). Décisions d'Ilies des 2026-12-10 et 2026-12-11 (D8, D10) |
| **Vue d'ensemble** | [`cadrage-reservation-niveau-zenchef.md`](../cadrage-reservation-niveau-zenchef.md) (lot A, §5) |
| **Dépôts touchés** | `ib-welloresto-api` uniquement |
| **Prérequis de** | Tous les autres lots (B, C, D, E) s'appuient sur `safego`, `diagnostics.Record` et l'alerte e-mail |

---

## 0. Comment lire cette fiche

- Écrite pour être codée par une autre session. Chemins et numéros de ligne du 2026-12-11 : si une ligne a bougé, chercher la fonction.
- Le lot ne change **aucun comportement métier**, sauf A4 (verrou à la création de réservation).
- Ordre conseillé : A1 → A2 → A3 → A4. Chaque partie se recette seule sur staging ; tout le plan part en production ensemble (D16 de la vue d'ensemble).
- Prérequis : la table `diagnostic_events` (migration 182), présente en production et, depuis le 2026-12-11, en staging.

---

## 1. Existant

| Sujet | État |
|---|---|
| Panique dans une requête HTTP | Rattrapée par `internal/middleware/logging.go` (~l. 70) : réponse 500, l'API continue. |
| Panique dans une tâche planifiée | Rattrapée par `cron.Recover` (`cmd/api/tasks.go`). |
| Panique dans une **goroutine** lancée par le code | **Non rattrapée** sauf exceptions : en Go, elle **arrête tout le processus**, pour tous les établissements. Le `recover` du middleware et de `cron` ne la voit pas. |
| Journal d'anomalies | `diagnostics.Record(ctx, diagnostics.Event{…})` (`internal/diagnostics/diagnostics.go`) : écrit dans les logs puis dans `diagnostic_events` (migration 182), sans jamais bloquer ni échouer. Purge à 180 jours (`CleanupOldDiagnosticEvents`). **Personne n'est prévenu.** Table présente en production (DDL du 2026-12-11) ; créée sur staging le 2026-12-11 (la migration 182 y était rangée dans `done/` sans avoir été jouée). |
| Échec d'envoi d'e-mail | Souvent seulement `log.Printf` (ex. `internal/infrastructure/mailer/service.go`, implémentation historique). À vérifier dans `internal/infrastructure/brevo_mailer/service.go` (implémentation active) et `brevo_sms/service.go`. |
| Réservation en ligne | `reservation.CreateReservation` (`internal/modules/reservation/service.go` ~l. 161) calcule la disponibilité (`buildComputedAvailability` ~l. 200, `findMatchingSlot` ~l. 204) **hors transaction**, puis crée (`repo.CreateBookingTransaction` ~l. 232). Deux demandes simultanées voient la même place libre et la prennent toutes les deux. |

Goroutines au 2026-12-11 : **69 lancements `go …`** hors tests et hors `cmd/analytics_bench`. Pour régénérer la liste :

```bash
grep -rnE "^\s*go [a-zA-Z_]" --include=*.go internal cmd | grep -v _test.go | grep -v cmd/analytics_bench
```

| Fichier | Nombre |
|---|---|
| `internal/modules/order_life_cycle/service.go` | 16 |
| `internal/webhook/stripe/service.go` | 9 |
| `internal/webhook/deliveroo_orders/service.go` | 5 |
| `internal/infrastructure/brevo_mailer/service.go` | 5 |
| `internal/infrastructure/stripe/service.go` | 4 |
| `internal/modules/menu/import_ai_service.go` | 3 |
| `internal/infrastructure/brevo_sms/service.go` | 3 |
| `users/service.go`, `notification/notification_service.go`, `delivery_sessions/service.go`, `auth/service.go`, `infrastructure/mailer/service.go` | 2 chacun |
| `upsell/tracker.go`, `ubereats/menu_availability.go`, `merchantsms/service.go`, `menu/composition_ai_service.go`, `googlemaps/service.go`, `deliveroo/wakeups.go`, `deliveroo/publish.go`, `deliveroo/availability.go`, `admin/upsell_handler.go`, `middleware/request_logger/logger.go`, `middleware/rbacobserve/observer.go`, `infrastructure/websocket/handler.go`, `diagnostics/diagnostics.go`, `cmd/api/tasks.go` | 1 chacun |

Certains ont déjà leur propre `recover` (ex. `upsell/tracker.go`, `deliveroo/*.go`, une partie de `stripe/service.go`, `cmd/api/tasks.go` ~l. 210) : les convertir aussi, pour une seule façon de faire.

---

## 2. A1 — Lanceur protégé `safego`

### 2.1 Paquet `internal/safego`

```go
// Package safego lance des goroutines dont une panique ne peut pas arrêter
// l'API : elle est rattrapée, journalisée avec sa pile et enregistrée dans
// diagnostic_events (kind panic_recovered, sévérité error), ce qui déclenche
// l'alerte e-mail à l'équipe (docs/robustesse-alertes.md).
package safego

// Go lance fn dans une goroutine protégée. name identifie le site d'appel
// (stable, minuscules et points : "orders.notify_platform") ; il apparaît
// dans les logs, dans diagnostic_events et dans l'alerte.
func Go(name string, fn func())

// GoCtx : idem, avec un contexte dont sont lus l'établissement, l'utilisateur
// et l'identifiant de requête pour l'événement. ctx n'est PAS transmis à fn
// (une goroutine survit souvent à sa requête) : fn construit le sien.
func GoCtx(ctx context.Context, name string, fn func())

// Loop lance une boucle de longue durée (file d'attente, hub) : après une
// panique, fn est relancée après une attente croissante (1 s, 2 s, 4 s…,
// 30 s au plus), indéfiniment. Utilisé pour les travailleurs qui ne doivent
// jamais mourir en silence.
func Loop(name string, fn func())
```

Comportement de la récupération (fonction interne `recoverAndReport(name, merchantID, userID, requestID)`) :

1. `if r := recover(); r != nil` ;
2. `zap.L().Error("goroutine panic recovered", zap.String("name", name), zap.Any("panic", r), zap.ByteString("stack", debug.Stack()))` ;
3. `diagnostics.Record(ctx, diagnostics.Event{Kind: "panic_recovered", Severity: diagnostics.SeverityError, SubjectType: "goroutine", SubjectID: name, Data: {"panic": fmt.Sprint(r), "stack": pile tronquée à 8 Ko}})` ;
4. compteur Prometheus ? **Non** (pas d'infrastructure de métriques aujourd'hui) — ne pas en ajouter.

Cas particulier : la goroutine d'écriture de `diagnostics` elle-même (`go r.run()`, `internal/diagnostics/diagnostics.go`) passe par `safego.Loop`, mais sa récupération **ne doit pas** appeler `diagnostics.Record` (récursion) : ajouter une option interne ou écrire une boucle protégée locale qui ne fait que journaliser.

### 2.2 Conversion

- Chaque `go f(x)` devient `safego.Go("module.action", func() { f(x) })`. Attention à la capture des variables de boucle (Go 1.22+ : sans risque ; sinon copier avant).
- `go func() { … }()` devient `safego.Go("…", func() { … })`.
- Boucles de longue durée → `safego.Loop` : `diagnostics.run`, `request_logger`, `rbacobserve`, hub WebSocket si c'en est un (une goroutine **par connexion** reste `safego.Go`).
- Retirer les `defer func() { recover() … }()` locaux devenus redondants **seulement** s'ils ne font rien d'autre que journaliser.
- Ajouter un test (`internal/safego/safego_test.go`) : une panique dans `Go` ne fait pas échouer le test et produit l'événement ; `Loop` relance après panique.
- Ajouter une vérification statique simple : un test Go (`internal/safego/no_bare_go_test.go`) qui parcourt les fichiers `.go` hors tests et échoue s'il trouve `^\s*go ` ailleurs que dans `internal/safego` et `cmd/analytics_bench`. Message d'erreur : « utiliser safego.Go (docs/robustesse-alertes.md) ».

### 2.3 Messages qui échouent en silence

Dans `brevo_mailer/service.go` et `brevo_sms/service.go` (et `merchantsms` s'il appelle Brevo en direct) : tout échec d'envoi asynchrone écrit, en plus du log existant :

```go
diagnostics.Record(ctx, diagnostics.Event{
	Kind: "email_send_failed" /* ou "sms_send_failed" */,
	Severity: diagnostics.SeverityError,
	MerchantID: …, // si connu
	SubjectType: "template", SubjectID: templateName,
	Data: map[string]any{"status": httpStatus, "error": err.Error()},
})
```

**Jamais** l'adresse e-mail, le numéro ou le contenu du message dans `Data` (données personnelles). Un échec d'envoi ne remonte jamais à l'action qui l'a déclenché (règle déjà en place, à garder).

---

## 3. A2 — Délais des appels externes

Vérifier et, si besoin, fixer un délai maximum sur chaque client HTTP externe : Stripe (`stripe.Backends`/`HTTPClient` avec `Timeout`), Brevo, Google, Redis (délais de lecture et d'écriture du client). Valeurs : 10 s pour Stripe et Brevo, 5 s pour Google, 2 s pour Redis. Ne rien changer là où un délai existe déjà. Consigner les valeurs trouvées et posées dans la PR.

---

## 4. A3 — Alerte e-mail à l'équipe (D8)

### 4.1 Configuration

- Variable **`OPS_ALERT_EMAIL`** (une adresse, ou plusieurs séparées par des virgules). Champ `OpsAlertEmail string` dans `internal/config/config.go` (struct `App`).
- **Facultative** : absente → avertissement au démarrage dans `config.LogStartupEnv` (`internal/config/env_warnings.go`), comme les autres variables facultatives (`docs/startup-env-warnings.md`), et la tâche ne fait rien. **Ne pas** l'ajouter à `validate()` (qui rend la variable obligatoire).
- Ajouter la ligne dans `CLAUDE.md` (section Environment variables).
- Staging : la laisser vide tant que staging produit des erreurs sans gravité, ou la remplir pour tester (le sujet de l'e-mail porte l'environnement, §4.4).

### 4.2 Migration `ops_alerts` (numéro : le suivant libre)

```sql
-- up
ALTER TABLE diagnostic_events ADD COLUMN IF NOT EXISTS alerted_at timestamptz NULL;
CREATE INDEX IF NOT EXISTS idx_diagnostic_events_to_alert
    ON diagnostic_events (created_at) WHERE severity = 'error' AND alerted_at IS NULL;

CREATE TABLE IF NOT EXISTS ops_alerts_sent (
    id           bigserial   PRIMARY KEY,
    sent_at      timestamptz NOT NULL DEFAULT now(),
    kind         varchar(64) NOT NULL,   -- comme diagnostic_events.kind
    merchant_id  varchar(64) NULL,       -- comme diagnostic_events.merchant_id
    occurrences  integer     NOT NULL,
    first_at     timestamptz NOT NULL,
    last_at      timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ops_alerts_sent_group ON ops_alerts_sent (kind, merchant_id, sent_at DESC);

COMMENT ON COLUMN diagnostic_events.alerted_at IS 'Date à laquelle l''événement a été traité par la tâche d''alerte (envoyé ou volontairement non renvoyé). NULL = pas encore traité.';
COMMENT ON TABLE ops_alerts_sent IS 'Un groupe (type, établissement) inclus dans un e-mail d''alerte à l''équipe. Sert à ne pas re-signaler le même groupe pendant 6 h.';

-- down
DROP TABLE IF EXISTS ops_alerts_sent;
DROP INDEX IF EXISTS idx_diagnostic_events_to_alert;
ALTER TABLE diagnostic_events DROP COLUMN IF EXISTS alerted_at;
```

### 4.3 Tâche `RunOpsAlerts` (toutes les 15 minutes)

Fichier `internal/tasks/ops_alerts.go`, enregistrée dans `cmd/api/tasks.go` (`add("@every 15m", taskManager.RunOpsAlerts)`), protégée par `cron.Recover` et `SkipIfStillRunning` comme les autres. Algorithme :

1. `OPS_ALERT_EMAIL` vide → retour immédiat (un seul log `Debug`).
2. Dans une transaction avec `pg_advisory_xact_lock` (`dbutils.RunInTxLocked(ctx, db, "ops-alerts", …)`) pour qu'un redémarrage ou deux instances n'envoient pas deux fois :
   - lire les événements `severity = 'error' AND alerted_at IS NULL`, `ORDER BY created_at`, `LIMIT 5000` ;
   - ceux de plus de 24 h : `alerted_at = now()`, sans e-mail (arriéré au premier passage) ;
   - regrouper les autres par `(kind, merchant_id)` : nombre, première et dernière date, un exemple (`subject_type`, `subject_id`, `data` tronqué à 1 Ko) ;
   - écarter les groupes déjà présents dans `ops_alerts_sent` depuis moins de **6 h** (leurs événements reçoivent `alerted_at` sans e-mail) ;
   - s'il reste des groupes : envoyer **un seul e-mail** (§4.4), **de façon synchrone** ;
   - envoi réussi → `alerted_at = now()` sur les événements traités + une ligne `ops_alerts_sent` par groupe envoyé ; envoi échoué → **rien n'est marqué**, log `Error` (pas de `diagnostics.Record`, pour ne pas s'alimenter soi-même), nouvelle tentative au passage suivant.
3. Rien à signaler → aucun e-mail.
4. Table ou colonne absente (migration pas jouée) → un log `Warn` et retour, comme `CleanupOldDiagnosticEvents`.

### 4.4 E-mail

- Nouvelle méthode **synchrone** de `mailer.Service` : `SendOpsAlert(to []string, data OpsAlertData) error`, implémentée dans `brevo_mailer` (et dans les faux mailers des tests).
- Gabarit `internal/infrastructure/mailer/templates/ops_alert.html` (mise en page `partial_layout.html`). Sujet : `[WelloResto · prod] 3 alertes — stripe_unavailable, email_send_failed…` : environnement tiré de `ENV` (les tâches tournent sur tous les environnements), types triés par nombre décroissant, 3 au plus dans le sujet.
- Corps : un tableau par groupe — type, établissement (identifiant + nom commercial s'il est trouvable en une requête), nombre, première et dernière occurrence (heure de Paris), exemple. Une ligne en pied : « Journal complet : table diagnostic_events ».
- Jamais de donnée personnelle de client final.
- Ajouter le gabarit au test de rendu `templates_render_test.go`.

### 4.5 Types qui alertent

Tout événement `severity = 'error'` alerte. Les lots suivants en écrivent (liste de référence, à compléter dans `docs/DIAGNOSTIC_EVENTS.md`) :

| Type | Écrit par |
|---|---|
| `panic_recovered` | A1 |
| `email_send_failed`, `sms_send_failed` | A1 (§2.3) |
| `order_fees_table_missing` | lot C |
| `booking_hook_failed` | lot B |
| `guarantee_stripe_unavailable`, `guarantee_charge_pending_too_long`, `guarantee_order_creation_failed`, `guarantee_state_mismatch` | lot D |
| `booking_table_engine_failed`, `table_combinations_failed` | lot E |

Un type qui ne doit **pas** réveiller l'équipe s'écrit en `warn`.

---

## 5. A4 — Verrou par établissement à la création de réservation

Corrige la double réservation de la dernière place, **dans le mode actuel** (couverts).

- Clé : `"booking-capacity:" + merchantID`.
- `reservation.CreateReservation` (`internal/modules/reservation/service.go`) : envelopper **calcul de disponibilité + création** dans `dbutils.RunInTxLocked(ctx, db, key, func(txCtx) error { … })` (`internal/utils/dbutils/locked_tx.go`). Vérifier que `buildComputedAvailability` et `repo.CreateBookingTransaction` lisent la base via `dbx.GetDB(txCtx, …)` pour rejoindre la transaction (`bookingcore.CreateBooking` utilise déjà `dbutils.RunInTx`, qui rejoint une transaction existante).
- Rien d'externe dans la transaction : les e-mails, SMS et notifications partent **après** le `COMMIT`, comme aujourd'hui.
- Même verrou, même clé, dans `BookingsService.CreateBooking` (personnel, `internal/modules/bookings/`), dans la modification d'une réservation qui change l'heure ou le nombre de couverts (personnel et site public), et dans l'installation depuis la liste d'attente si elle crée une réservation.
- La réponse au client ne change pas (`slot_unavailable` si la place a été prise entre-temps).
- Le verrou est court (quelques requêtes) : pas de délai d'attente spécifique. Si `buildComputedAvailability` appelle un service externe (Google, Redis), le sortir de la transaction ou s'arrêter et le signaler.

Test d'intégration Postgres : capacité restante 2 couverts, deux `CreateReservation` de 2 couverts lancées en parallèle (`sync.WaitGroup`) → exactement une réussit, l'autre reçoit `slot_unavailable`.

---

## 6. Tests et critères d'acceptation

- `go test ./internal/safego/...` : panique rattrapée, événement écrit, `Loop` relancé ; test « pas de `go` nu ».
- `go test ./internal/tasks/... -run OpsAlerts` (Postgres) : regroupement, arriéré de plus de 24 h marqué sans envoi, suppression 6 h, échec d'envoi → rien de marqué, variable vide → rien.
- Test A4 ci-dessus.
- Critère : en staging, un `panic("test")` déclenché dans une goroutine (route d'administration temporaire ou test manuel) laisse l'API debout et produit un e-mail dans les 15 minutes.

---

## 7. Liste de contrôle

- [x] `internal/safego` (`Go`, `GoCtx`, `Loop`) + tests.
- [x] Sites convertis (67 réels : les 2 de `infrastructure/mailer/service.go` sont dans un bloc commenté) ; test « pas de `go` nu » (analyse syntaxique, pas une recherche de texte).
- [x] Échecs Brevo e-mail/SMS → `diagnostic_events` (sans donnée personnelle).
- [x] Délais des clients externes vérifiés (§8.2).
- [x] `OPS_ALERT_EMAIL` (config, avertissement au démarrage, `CLAUDE.md`).
- [x] Migration `236_ops_alerts` `.up` / `.down`.
- [x] `SendOpsAlert` synchrone + gabarit `ops_alert.html` + test de rendu.
- [x] Tâche `RunOpsAlerts` toutes les 15 min.
- [x] Verrou `booking-capacity:{merchant}` sur création et modification (site public, personnel) + test de concurrence (à lancer, §9). La liste d'attente ne crée pas de réservation : rien à verrouiller.
- [x] `docs/DIAGNOSTIC_EVENTS.md` : nouveaux types et règle « error = alerte ».
- [x] `docs/decisions.md` : entrée datée.

---

## 8. Implémentation (2026-12-11)

### 8.1 A1 — `safego` et échecs silencieux

- [`internal/safego/safego.go`](../internal/safego/safego.go) : `Go`, `GoCtx` (garde les valeurs du contexte sans son annulation : `context.WithoutCancel`), `Loop` (attente 1 s → 30 s, remise à 1 s si la boucle a tenu une minute ; s'arrête quand `fn` rend la main). La récupération ne panique jamais elle-même.
- `diagnostics` ne peut pas importer `safego` (qui dépend de lui) : chaque écriture y est protégée par `writeSafely`, qui journalise seulement. C'est la seule goroutine nue autorisée avec `safego` et `cmd/analytics_bench`.
- Boucles converties en `safego.Loop` : `request_logger`, `rbacobserve`, boucle des suites de commande (`cmd/api/tasks.go`, l'ancien `recover` local est remplacé), maintenance de l'import photo. Une goroutine par connexion WebSocket reste `safego.Go`.
- `recover` locaux retirés quand ils ne faisaient que journaliser (Stripe ×4, Deliveroo ×3, Uber Eats, upsell, admin). Gardé : l'import photo, qui clôt le brouillon en échec.
- **Échecs signalés** (sans adresse, numéro ni contenu ; `diagnostics.SafeError` masque e-mails et numéros recopiés par le fournisseur) :
  - `email_send_failed` : `brevo_mailer`, envois asynchrones (rendu ou envoi) ;
  - `sms_send_failed` : `brevo_sms` (asynchrone) et `merchantsms.SendAsync` (avec l'établissement), via `sms.RecordSendFailure` ;
  - `stripe_async_failed` : capture, annulation, remboursement lancés en arrière-plan (`infrastructure/stripe`). **Ajout au plan** : un remboursement qui échoue en silence laisse le client non remboursé.
  - Un refus **400** de Brevo (adresse ou numéro invalide saisi par le client) s'écrit en `warn` : consigné, sans réveiller l'équipe. Tout le reste en `error`.

**Bugs trouvés pendant la conversion et corrigés** (comportement changé, à recetter) :

1. **Appels aux plateformes partis avec un contexte déjà annulé** (`order_life_cycle/service.go`) : le délai de 30 s était créé par l'appelant avec `defer cancel()`, puis passé à une goroutine ; la fonction rendait la main aussitôt, annulant le contexte avant l'appel. Touchés : **annulation Uber Eats** (suppression de commande), **annulation Deliveroo**, **« prête » Deliveroo** (`ReadyForCollection`), **début de livraison Deliveroo** (`StartDeliverooDelivery`, goroutine imbriquée). Ces appels échouaient presque toujours (« context canceled »), sans trace visible. Le contexte naît maintenant dans la goroutine (`platformReadyAsync` pour « prête »). « Prête » Uber Eats n'était pas touché (`SetOrderReady` crée son propre contexte).
2. **Statut de synchronisation Deliveroo** à la confirmation (`webhook/deliveroo_orders`) envoyé avec le contexte du webhook, annulé dès la réponse : passe par `setSyncStatusAsync` (contexte propre), comme les autres statuts.
3. **Panique dans les notifications** (`notification_service.go`) : jeton FCM vide sans erreur → `err.Error()` sur une erreur nulle. Appelée dans beaucoup de requêtes de caisse.
4. **Panique à la réservation en ligne** (`reservation/repository.go`) : `*req.Booking.Comment` déréférencé alors que le champ est facultatif (`omitempty`) ; une réservation sans commentaire répondait 500.
5. **Connexion perdue sur panique en transaction** (`dbutils.RunInTx`) : une panique dans `fn` laissait la transaction ouverte ; sans contexte annulable (tâches), la connexion restait prise et le pool (15) s'épuisait. `RunInTx` annule maintenant la transaction puis laisse la panique continuer.

### 8.2 A2 — Délais constatés et posés

| Client | Avant | Après |
|---|---|---|
| Brevo e-mail (`brevo_mailer`) | aucun | **10 s** |
| Brevo SMS (`brevo_sms`) | aucun | **10 s** |
| Google Maps itinéraires (`googlemaps/client.go`) | aucun | **5 s** |
| FCM envoi + jeton OAuth Google (`notification`) | aucun | **10 s** (le jeton est demandé pendant des requêtes de caisse) |
| Deliveroo « collected » (`deliveroo/service.go`, requête sans contexte) | aucun | **30 s**, comme `DeliverooClient` |
| Stripe (`infrastructure/stripe/client.go`) | 80 s (défaut Stripe) | inchangé (règle : ne rien changer là où un délai existe) |
| Stripe factures (`stripe/invoices.go`) | 30 s | inchangé |
| Redis (`go-redis` v9, `ParseURL`) | défauts de la bibliothèque : connexion 5 s, lecture 3 s, écriture 3 s | inchangé |
| Google Places (SEO), Google Sign-In | 10 s | inchangé |
| Uber Eats, Deliveroo, Pennylane, IndexNow, Sirene | 15 à 30 s | inchangé |
| Anthropic / OpenAI | délai par tâche, par le contexte (`AI_TASK_*_TIMEOUT_MS`) | inchangé |

### 8.3 A3 — Alerte

- [`internal/tasks/ops_alerts.go`](../internal/tasks/ops_alerts.go) : `RunOpsAlerts` (enregistrée `@every 15m`), `planOpsAlert` (fonction pure : arriéré > 24 h et groupes signalés depuis < 6 h marqués sans envoi, groupes triés par nombre d'événements). Transaction `RunInTxLocked("ops-alerts")`, budget 2 minutes. Envoi échoué : rien n'est marqué, log `Error` (pas de `diagnostics.Record`). Table ou colonne absente : `Warn`.
- 50 groupes détaillés au plus dans l'e-mail ; au-delà, une ligne « Et N autres groupes ». Nom de l'établissement lu **hors de la transaction** (une erreur l'aurait invalidée) ; introuvable = identifiant seul.
- `mailer.OpsAlertData` ([ops_alert.go](../internal/infrastructure/mailer/ops_alert.go)) porte l'objet (`Subject()`) ; gabarit `ops_alert.html` sur `partial_layout`. Expéditeur « Wello Resto - Alertes » `security@welloresto.fr`.
- **Écart au plan** : `SendOpsAlert` n'est pas ajoutée à l'interface `mailer.Service` mais à `BrevoMailer` seul ; la tâche dépend d'une petite interface `tasks.OpsAlertSender`, branchée dans `routes.go`. Évite de modifier les trois faux mailers des tests et l'interface partagée par 15 modules.
- Un e-mail par destinataire ; l'envoi compte comme réussi dès qu'un destinataire l'a reçu (une adresse invalide n'empêche pas de prévenir les autres).
- Migration **236** (`migrations/todo/236_ops_alerts`) : le numéro 235 est déjà pris deux fois (local `235_users_haccp_temp_reminders`, distant `235_customer_advertising_consent_default`, renumérotée 255 le 2026-12-24).

### 8.4 A4 — Verrou de capacité

- [`bookingcore.WithCapacityLock`](../internal/modules/bookingcore/capacity_lock.go) (`RunInTxLocked`, clé `booking-capacity:{merchant}`), exposé au service public par `ReservationRepository.WithCapacityLock`.
- Sous le verrou : `CreateReservation` (calcul des places, doublon de téléphone, création), `UpdateReservation` (calcul, mise à jour), `BookingsService.CreateBooking` (personnel) et `RescheduleBooking` (personnel, qui contrôlait déjà les places sans verrou). Réponses inchangées (`slot_unavailable`, `-2`).
- Hors verrou : `AssignBookingLocations` (tables, pas couverts : lot E), `SeatWaitlistEntry` (change un statut, ne crée pas de réservation), acceptation d'une demande.
- Tout ce qui est sous le verrou ne lit que la base (pas de Redis ni de service externe) ; e-mails, SMS, notifications et idempotence Redis restent après la transaction.

**Test sur la base staging (2026-12-11)** : `TestCreateReservation_ConcurrentLastSeat_Postgres` lance 4 réservations en ligne simultanées de 2 couverts pour un service de 2 couverts. Avec le verrou : 1 acceptée, 3 `slot_unavailable` (3 passages sur 3). Contre-épreuve sans le verrou : 4 acceptées sur 4 (8 couverts pour 2 places). Le test ouvre ses connexions d'avance : sans cela, l'ouverture d'une connexion vers Render prenait plus de temps qu'une réservation entière, les demandes ne se chevauchaient pas et le test passait même sans verrou. Le test a fait apparaître deux bugs de la réservation en ligne, corrigés :

5. **Une réservation en ligne d'un client inconnu de l'établissement échouait** (réponse `-2`) sur Postgres, donc en production comme sur staging. `UpdateOrCreateCustomer` envoyait `customer_brand = NULL` alors que la colonne est `NOT NULL DEFAULT 'WELLO_RESTO'` (dump `migrations/ddl/ddl_prod.sql`). Un NULL envoyé explicitement ne déclenche pas le `DEFAULT`. Le flux public ne fournit pas de marque, contrairement au personnel. Correction dans [`customers/repository.go`](../internal/modules/customers/repository.go) : à la création, une valeur absente n'est plus envoyée et la valeur par défaut de la base s'applique. Seule `customer_brand` a un défaut parmi les colonnes concernées (`advertising_consent` est toujours envoyée), donc rien d'autre ne change. Un client déjà connu par son téléphone n'était pas touché (mise à jour, pas création).
6. **Le calcul des places ignorait les réservations existantes quand le serveur n'est pas en UTC.** Les dates sont lues en texte, et `database/sql` les formate dans le fuseau du serveur : `…Z` sur Render, `…+01:00` sur un poste en heure de Paris. `BuildOccupationByInterval` n'acceptait que `…Z`. Sans conséquence tant que le serveur tourne en UTC (cas habituel d'un conteneur Render, non vérifié), mais il suffisait d'un `TZ` posé sur le serveur pour accepter des réservations sans limite. Correction dans [`bookingcore/availability.go`](../internal/modules/bookingcore/availability.go) : lecture RFC 3339 avec n'importe quel décalage, ramenée en UTC (test `TestBuildOccupationByInterval_AcceptsAnyOffset`).

Tests Postgres existants relancés sur staging après ces corrections : `reservation`, `bookingcore`, `bookings`, `customers` passent. Les données de test sont supprimées par les tests eux-mêmes.

---

## 9. À faire par Ilies

1. Jouer `migrations/todo/236_ops_alerts.up.sql` (staging, puis production avec le reste du plan). Sans elle, l'API fonctionne et la tâche journalise un avertissement.
2. Renseigner `OPS_ALERT_EMAIL` (staging pour la recette, puis production).
3. Tests Postgres : `ConcurrentLastSeat` passe sur staging (§8.4). Reste `./internal/tasks/ -run OpsAlerts`, qui se met en attente tant que la migration 236 n'est pas jouée sur la base de test.
4. Réservation en ligne d'un client nouveau (téléphone inconnu de l'établissement) sur rsv.welloresto.fr : elle doit aboutir (§8.4, bug 5). Ce correctif concerne la production actuelle.
5. Recette staging :
   - alerte : insérer une erreur de test, l'e-mail doit arriver dans les 15 minutes, puis plus rien pendant 6 h pour ce groupe :
     ```sql
     INSERT INTO diagnostic_events (kind, severity, subject_type, subject_id, data)
     VALUES ('ops_alert_test', 'error', 'test', 'recette', '{"note":"test alerte équipe"}');
     ```
   - panique : pas de route de test ajoutée (une route qui fait paniquer n'a rien à faire en production) ; le rattrapage est couvert par `go test ./internal/safego/`. La première vraie panique rattrapée arrivera par l'alerte sous le type `panic_recovered`.
   - plateformes : annulation et « prête » d'une commande Uber Eats / Deliveroo de test → l'appel part bien (§8.1, bug 1) ; vérifier dans `api_request_logs` la requête sortante et sa réponse.
