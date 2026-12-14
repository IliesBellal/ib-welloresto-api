# Disponibilité par table, combinaisons et placement automatique (lot E)

| | |
|---|---|
| **Objet** | Proposer en ligne seulement les créneaux pour lesquels une table (ou une combinaison de tables) est vraiment libre, et placer automatiquement les réservations confirmées, sans nouveau réglage obligatoire |
| **Statut** | Plan final du 2026-12-11. **API, back-office et caisse codés le 2026-12-14** (§12, §12.6) : API et back-office poussés sur `staging`, caisse non commitée. Migration 242 à appliquer. Décision D1 d'Ilies (2026-12-10) et propositions retenues (plus petite table, repli « couverts », verrou, mise en route progressive) |
| **Vue d'ensemble** | [`cadrage-reservation-niveau-zenchef.md`](../cadrage-reservation-niveau-zenchef.md) (lot E, §3) |
| **Dépôts touchés** | `ib-welloresto-api`, `wello-back-office` (éditeur du plan, réglages), `wello_resto_flutter` (pastille « à placer », attribution) |
| **Prérequis** | Lot A (verrou `booking-capacity:{merchant}`, `safego`, alertes). Indépendant des lots B, C, D |

---

## 0. Comment lire cette fiche

- Écrite pour être codée par une autre session. Chemins et lignes du 2026-12-11.
- **Le mode actuel (« couverts ») ne change pas** et reste le défaut. Tout ce qui suit ne s'applique qu'aux établissements passés en mode `tables`, et retombe sur `covers` au moindre problème.
- Le cœur (combinaisons, placement) est écrit en **fonctions pures**, sans base ni réseau, testées en tableau et par *fuzzing* : aucune entrée, même absurde, ne doit provoquer de panique.

---

## 1. Principes

1. **Zéro réglage nouveau obligatoire** : le moteur utilise le plan déjà dessiné (tables, places, positions, rotation, obstacles, salles), publié par `POST /locations/plan/publish` (`internal/modules/locations/publish.go`, `PublishPlan`).
2. **Jamais de refus silencieux** : sans table, le créneau n'est pas proposé en ligne ; une réservation du personnel, ou acceptée par surréservation, est créée « à placer » — jamais perdue.
3. **Repli automatique sur `covers`** dès qu'il y a un doute (§7).
4. **Une attribution faite à la main n'est jamais changée automatiquement.**

---

## 2. Existant

| Élément | Où |
|---|---|
| Tables | `models.Location` (`internal/models/orders_model.go` ~l. 180) : `LocationID`, `Seats`, `FloorID`, `Shape`, `X`, `Y`, `W` (`width`), `H` (`height`), `Angle`, `Attributes *TableAttributes` (`pmr`, `terrace`, `vip`, `window`, stockés dans `locations.attributes`, migration 064). **Tables : `x`/`y` = coin haut-gauche avant rotation, rotation autour du centre** (`wello-back-office/src/lib/floorplan/types.ts` l. 32). |
| Obstacles | `locations.Obstacle` (`internal/modules/locations/models.go` ~l. 93) : `Type` (`wall`, `door`, `window`, `stairs`, `plant`, `bar`, `pillar`, `cash_register`), `X`, `Y`, `Width`, `Height`, `Angle`, `FloorID`, `Enabled`. **Obstacles : `x`/`y` = centre.** |
| Réservations ↔ tables | Table `booked_location` (`booking_id`, `location_id`, unicité migration 052). Attribution par le personnel : `PATCH /bookings/{booking_id}/locations`. |
| Disponibilité | `bookingcore.ComputeSlots` (`internal/modules/bookingcore/availability.go` ~l. 157) : par plage horaire (`SlotRange.BookingCapacity`), occupation en **couverts** par intervalle (`BuildOccupationByInterval` ~l. 130), surréservation (`OverbookingPercent`), durée par nombre de couverts (`ResolveDurationMinutes` ~l. 115). Appelée par `reservation.buildComputedAvailability` (`internal/modules/reservation/service.go`). |
| Placement | Aucun : manuel en caisse (`lib/ui/views/bookings/booking_table_assignment_sheet.dart`). |

---

## 3. Données

### 3.1 Migration `table_mode` (numéro : le suivant libre)

Types (DDL de production et de staging du 2026-12-11) : `locations.location_id`, `floors.id` et les colonnes de `booked_location` sont des `integer` ; `merchant_id` est un `varchar(64)` ; `booked_location` a bien l'unicité `(booking_id, location_id)` (`uq_booked_location_uq_booked_location`). Les fonctions pures (§4, §5) gardent des identifiants `string`, comme `models.Location.LocationID`.

```sql
-- up
CREATE TABLE IF NOT EXISTS table_combinations (
    id                bigserial    PRIMARY KEY,
    merchant_id       varchar(64)  NOT NULL,
    floor_id          integer      NOT NULL,   -- floors.id
    location_ids      integer[]    NOT NULL,   -- locations.location_id, triés (2 ou 3)
    seats             integer      NOT NULL,
    seats_overridden  boolean      NOT NULL DEFAULT false,
    source            varchar(10)  NOT NULL,
    enabled           boolean      NOT NULL DEFAULT true,
    created_at        timestamptz  NOT NULL DEFAULT now(),
    updated_at        timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT uq_table_combinations UNIQUE (merchant_id, location_ids),
    CONSTRAINT chk_table_combinations_source CHECK (source IN ('auto', 'manual')),
    CONSTRAINT chk_table_combinations_size CHECK (cardinality(location_ids) BETWEEN 2 AND 3),
    CONSTRAINT chk_table_combinations_seats CHECK (seats > 0)
);
CREATE INDEX IF NOT EXISTS idx_table_combinations_merchant ON table_combinations (merchant_id) WHERE enabled;

ALTER TABLE booked_location
    ADD COLUMN IF NOT EXISTS assigned_by varchar(10) NOT NULL DEFAULT 'staff';
ALTER TABLE booked_location
    ADD CONSTRAINT chk_booked_location_assigned_by CHECK (assigned_by IN ('auto', 'staff'));

ALTER TABLE bookings_settings
    ADD COLUMN IF NOT EXISTS table_mode varchar(10) NOT NULL DEFAULT 'covers';
ALTER TABLE bookings_settings
    ADD CONSTRAINT chk_bookings_settings_table_mode CHECK (table_mode IN ('covers', 'tables'));

ALTER TABLE bookings ADD COLUMN IF NOT EXISTS needs_placement boolean NOT NULL DEFAULT false;

-- down
ALTER TABLE bookings DROP COLUMN IF EXISTS needs_placement;
ALTER TABLE bookings_settings DROP CONSTRAINT IF EXISTS chk_bookings_settings_table_mode;
ALTER TABLE bookings_settings DROP COLUMN IF EXISTS table_mode;
ALTER TABLE booked_location DROP CONSTRAINT IF EXISTS chk_booked_location_assigned_by;
ALTER TABLE booked_location DROP COLUMN IF EXISTS assigned_by;
DROP TABLE IF EXISTS table_combinations;
```

- `assigned_by` vaut `staff` par défaut : **toutes les attributions existantes sont considérées comme manuelles** et ne seront jamais déplacées.
- `needs_placement` = « à placer » : réservation confirmée sans table en mode `tables`.
- Code tolérant à la migration absente : `table_mode` illisible → `covers`.

### 3.2 Attribut « Réservée au passage »

`models.TableAttributes` gagne `WalkInOnly bool json:"walk_in_only"`, **faux par défaut** (un attribut absent — ancienne donnée, ancien client — vaut « réservable »). Écrit là où `pmr`, `terrace`, `vip`, `window` le sont déjà (publication du plan). Une table `walk_in_only` n'est **jamais** proposée en ligne ; le personnel peut toujours y placer une réservation.

---

## 4. Combinaisons (calcul automatique, corrigeable)

### 4.1 Fonction pure

Paquet `internal/modules/bookingcore/tables` (sans dépendance à la base) :

```go
type TableGeom struct {
	ID      string
	FloorID string
	Seats   int
	X, Y    float64 // coin haut-gauche avant rotation
	W, H    float64
	Angle   float64 // degrés, autour du centre
}

type ObstacleGeom struct {
	FloorID string
	Type    string  // wall, bar, stairs, pillar, cash_register, door, plant, window
	X, Y    float64 // centre
	W, H    float64
	Angle   float64
}

type ComputedCombination struct {
	LocationIDs []string // triés
	FloorID     string
	Seats       int      // somme des places
}

// ComputeCombinations : toutes les paires voisines et tous les triplets en
// chaîne, au plus MaxCombinations, les plus petites en places d'abord.
func ComputeCombinations(tables []TableGeom, obstacles []ObstacleGeom) []ComputedCombination

const MaxCombinations = 200
```

Règles :

- Tables prises en compte : `Seats > 0`, `W > 0`, `H > 0`, valeurs finies (pas de `NaN`/`Inf`). Les autres sont ignorées.
- **Voisines** si : même `FloorID` ; **écart entre les deux rectangles tournés** ≤ moitié du plus petit côté de la plus petite des deux (règle relative : le plan n'est pas à l'échelle) ; le segment entre leurs **centres** ne traverse aucun obstacle de type `wall`, `bar`, `stairs`, `pillar`, `cash_register`, `door`, `plant` (les `window` ne bloquent pas), obstacle traité comme rectangle tourné.
- Distance entre rectangles tournés : 0 s'ils se chevauchent (test des axes séparateurs), sinon le minimum des distances point-segment entre leurs sommets et arêtes.
- **Combinaison** : 2 tables voisines, ou 3 tables A–B–C où A–B et B–C sont voisines. Pas au-delà de 3.
- Tri : places croissantes, puis identifiants ; tronqué à `MaxCombinations`.
- Complexité bornée : au plus 300 tables par salle prises en compte (au-delà, `ComputeCombinations` renvoie une liste vide et un indicateur `TooManyTables` pour le message de §7).

### 4.2 Après chaque publication du plan

Dans `LocationsService.PublishPlan`, **après** le retour de `s.locationsRepo.PublishPlan` (donc hors de sa transaction), lancer `safego.GoCtx(ctx, "tables.recompute_combinations", …)` qui :

1. relit tables et obstacles actifs de l'établissement ;
2. calcule `ComputeCombinations` avec un délai de 2 s (`context.WithTimeout` vérifié entre les salles) ;
3. dans une transaction, réconcilie `table_combinations` :
   - combinaisons `auto` calculées et absentes → insérées (`enabled = true`) ;
   - combinaisons `auto` existantes et toujours calculées → gardées telles quelles (un `enabled = false` ou un `seats` modifié par le restaurateur est **conservé**) ;
   - combinaisons `auto` qui ne sont plus calculées → supprimées ;
   - combinaisons `manual` → gardées tant que toutes leurs tables existent et sont actives, supprimées sinon ;
   - `seats` recalculé pour les lignes où `seats_overridden = false`.
4. Échec ou délai dépassé → combinaisons **inchangées**, `diagnostics.Record` `table_combinations_failed` (`error` → alerte). **La publication du plan n'est jamais bloquée ni annulée.**

### 4.3 Routes (permission existante `seating_plan.manage`)

| Méthode et chemin | Corps | Effet |
|---|---|---|
| `GET /locations/combinations` | — | Liste (id, salle, tables, places, source, activée) |
| `POST /locations/combinations` | `{ "location_ids": ["…","…"], "seats": 6 }` | Combinaison `manual` (2 ou 3 tables actives de la même salle ; `seats` facultatif, défaut = somme) |
| `PATCH /locations/combinations/{id}` | `{ "enabled": false }` et/ou `{ "seats": 7 }` | Désactiver/réactiver ; changer les places (`seats_overridden = true`) |
| `DELETE /locations/combinations/{id}` | — | `manual` : supprimée ; `auto` : `409`, la désactiver à la place |
| `POST /locations/combinations/recompute` | — | Relance le calcul (§4.2) de façon synchrone, renvoie la liste |

### 4.4 Éditeur du back-office

Fichiers : `src/components/locations/FloorPlanEditor.tsx`, `FloorPlanCanvas.tsx`, `ToolBar.tsx`, `src/lib/floorplan/` (types, géométrie), service des emplacements.

- Liens en **pointillés** entre les centres des tables d'une combinaison active (grisés si désactivée), affichables/masquables.
- Clic sur un lien : panneau « Combinaison T3 + T4 — 6 places » avec « Désactiver » et le nombre de places modifiable.
- Sélection de 2 ou 3 tables → bouton « Combiner » (combinaison `manual`).
- Case « Réservée au passage » dans les propriétés d'une table.
- Après « Publier », recharger les combinaisons quelques secondes plus tard (le calcul est asynchrone) ou proposer « Recalculer ».

---

## 5. Disponibilité en mode `tables`

### 5.1 Moteur de placement (fonction pure)

Dans `internal/modules/bookingcore/tables` :

```go
type Table struct {
	ID         string
	Seats      int
	WalkInOnly bool
}

type Combination struct {
	ID       int64
	TableIDs []string
	Seats    int
}

// Busy : une occupation existante (réservation active ou commande ouverte).
type Busy struct {
	TableIDs []string  // vide = réservation sans table, à placer d'abord
	Start    time.Time
	End      time.Time
	Party    int
	Ref      string    // booking_id ou order_id, pour les journaux
}

type Request struct {
	Party  int
	Start  time.Time
	End    time.Time
	Online bool        // exclut les tables walk_in_only
}

type Placement struct {
	TableIDs      []string
	CombinationID *int64
}

// Place renvoie le placement choisi pour req, ou ok=false. Déterministe.
func Place(tables []Table, combos []Combination, busy []Busy, req Request) (p Placement, ok bool)
```

Algorithme de `Place` :

1. Tables occupées sur `[req.Start ; req.End[` : celles des `Busy` qui chevauchent.
2. Les `Busy` **sans table** qui chevauchent sont placés d'abord, du plus grand au plus petit groupe, par la même règle (étapes 3 et 4) sur les tables restantes ; ceux qui ne trouvent pas de place sont ignorés (ils sont déjà « à placer »).
3. Candidats simples : tables libres avec `Seats >= Party` (et non `WalkInOnly` si `Online`).
4. Candidats combinés : combinaisons actives dont toutes les tables sont libres, `Seats >= Party` (et aucune table `WalkInOnly` si `Online`).
5. Choix : **la plus petite table** qui convient ; sinon **la plus petite combinaison** ; à égalité de places, celle dont la plage libre autour de `[Start ; End[` est la plus courte (moins de trous dans le service) ; puis identifiant le plus petit.

### 5.2 Calcul des créneaux

Dans `reservation.buildComputedAvailability` (et la disponibilité vue par le personnel, `GET /bookings/availability/{date}`), quand `table_mode = 'tables'` et le plan utilisable (§7) :

1. `ComputeSlots` comme aujourd'hui : **le plafond en couverts par plage horaire reste vérifié** (rythme de la cuisine).
2. Pour chaque créneau restant : `Place(…)` avec la durée `ResolveDurationMinutes(party)`, `Online = true` pour le site public.
   - `Busy` = réservations actives qui chevauchent (statuts de `ActiveStatusesSQL`, y compris `awaiting_guarantee` si le lot D est livré) avec leurs tables (`booked_location`), ou sans table ;
   - le jour même : tables avec une **commande ouverte** = occupées de l'ouverture de la commande jusqu'à `max(ouverture + durée par défaut, maintenant + 15 min)`.
3. Créneau proposé si `Place` trouve, **ou** si `overbooking_percent > 0` et que le plafond en couverts, surréservation comprise, le permet (la réservation sera alors « à placer »).
4. Charger tables, combinaisons et occupations **une fois** par appel (pas une requête par créneau).

### 5.3 Création

Dans la transaction verrouillée du lot A (`booking-capacity:{merchant}`) : re-vérifier le créneau par le même calcul. Le personnel n'est **jamais** bloqué : sans place, avertissement en caisse (« Aucune table libre : la réservation sera à placer ») puis création.

---

## 6. Placement automatique

### 6.1 Quand

À la **confirmation** : acceptation automatique à la création, ou acceptation par le personnel (`PATCH /bookings/{booking_id}/accept`). Dans la même transaction verrouillée que la transition (`bookingcore`), seulement si `table_mode = 'tables'` et que la réservation **n'a pas déjà de table** :

- placement trouvé → lignes `booked_location` avec `assigned_by = 'auto'`, `needs_placement = false`, `booking_events` `booking_auto_placed` (tables, combinaison) ;
- rien → `needs_placement = true`, notification à la caisse (`UpdateBooking`), `booking_events` `booking_needs_placement`. **Jamais de refus après coup.**

### 6.2 Modification (heure ou couverts)

- Tables actuelles `staff` → **jamais touchées** ; si elles ne conviennent plus (trop petites, occupées), `needs_placement = true` et notification, sans rien déplacer.
- Tables actuelles `auto` → gardées si elles conviennent et restent libres ; sinon nouveau `Place` ; sinon « à placer ».

### 6.3 Personnel

`PATCH /bookings/{booking_id}/locations` (existant) : écrit `assigned_by = 'staff'` et `needs_placement = false`. La caisse (`booking_table_assignment_sheet.dart`) propose en tête la table ou la combinaison suggérée par `Place` (nouveau champ `suggested_location_ids` dans `GET /bookings/{booking_id}`, calculé à la demande, `Online = false`).

---

## 7. Sans risque

| Situation | Ce qui se passe | Restaurant | Équipe |
|---|---|---|---|
| Deux réservations simultanées sur la dernière table | Vérification, création et placement dans **une seule transaction** sous le verrou `booking-capacity:{merchant}` (lot A) | — | — |
| Plan inutilisable (aucune table active avec des places, ou plus de 300 tables par salle) | Mode `covers` pour cet établissement | Message dans Réservations › Paramètres, interrupteur grisé | — |
| Erreur, panique ou calcul de plus de 2 s | Mode `covers` **pour cette demande** ; réservation acceptée si le plafond le permet, `needs_placement = true` | Pastille « à placer » | `booking_table_engine_failed` (`error`) |
| Aucune table au placement | Réservation « à placer », jamais refusée après coup | Notification + pastille | — |
| Calcul des combinaisons en échec | Combinaisons inchangées, publication du plan intacte | — | `table_combinations_failed` |

Mise en œuvre du repli : une seule fonction `resolveTableMode(ctx, merchantID) (mode string, engine *tables.Snapshot)` qui charge les données ; tout appel à `Place` passe par un enrobage `safePlace(ctx, …)` avec `recover` et délai, qui renvoie `(placement, ok, fellBack bool)`. `fellBack = true` → comportement `covers` + diagnostic.

---

## 8. Mise en route

- Réservations › Paramètres (`wello-back-office/src/pages/reservations/Settings.tsx`) : interrupteur « Placement automatique par table » (`table_mode`, écrit par `PUT /bookings/settings`, permission `bookings.manage`).
- Contrôle de préparation renvoyé par `GET /bookings/settings` : `table_mode_readiness: { ready, active_tables_with_seats, combinations, reasons[] }`. `ready = false` (aucune table avec des places) → interrupteur grisé et explication (« Dessinez vos tables et leurs places dans le plan de salle »).
- Activer `tables` ne déplace **aucune** réservation existante ; les réservations confirmées sans table **à venir** sont marquées `needs_placement` par une passe unique à l'activation, avec un récapitulatif à l'écran (« 3 réservations à placer »).
- Établissements existants laissés en `covers`. Activation d'abord sur quelques pilotes, avec Ilies, avant d'en faire le défaut des nouveaux établissements.
- **Pilote : l'établissement `merchant_id` 2** (choisi par Ilies le 2026-12-14). C'est sur lui que se fait le critère du §10 (plan réel, soirée simulée), une fois la migration 242 appliquée.

---

## 9. Caisse (`wello_resto_flutter`)

- Liste des réservations (`booking_list_item_tile.dart`) : pastille « À placer » quand `needs_placement`.
- Notification `UpdateBooking` reçue pour une réservation passée « à placer » : bandeau discret dans l'onglet réservations.
- Attribution (`booking_table_assignment_sheet.dart`) : suggestion en tête (§6.3), combinaisons affichées comme « T3 + T4 (6 places) ».
- Couleurs via `context.colors` / `context.wello`.

---

## 10. Tests et critères d'acceptation

- **Fonctions pures** (`go test ./internal/modules/bookingcore/tables/...`) :
  - tableaux de cas : deux tables côte à côte (voisines), séparées par un mur (non voisines), éloignées, tournées à 45°, salles différentes, table sans place, triplet en chaîne, plafond de 200 ;
  - `Place` : plus petite table d'abord, combinaison seulement si aucune table seule, `walk_in_only` exclue en ligne mais permise au personnel, réservations sans table placées d'abord, déterminisme (même entrée → même sortie) ;
  - **fuzzing** (`func FuzzComputeCombinations`, `func FuzzPlace`) : entrées aléatoires (dont `NaN`, tailles négatives, 0 table) → jamais de panique.
- **Intégration Postgres** : publication du plan → combinaisons créées ; désactivation conservée après une nouvelle publication ; combinaison `manual` supprimée quand une de ses tables disparaît ; créneaux en mode `tables` (une seule table de 4 places réservée → le créneau disparaît en ligne pour 4 couverts) ; surréservation → « à placer » ; deux créations simultanées → une seule ; attribution `staff` jamais déplacée par une modification.
- **Critère** : sur un établissement pilote, avec son plan réel, une soirée de réservations simulées place chaque réservation sur la plus petite table libre, et aucune double attribution n'est possible.

---

## 11. Liste de contrôle

- [x] Migration `table_mode` `.up` / `.down`.
- [x] `TableAttributes.WalkInOnly` (API) — [x] éditeur.
- [x] Paquet `bookingcore/tables` : `ComputeCombinations`, `Place`, tests et fuzzing.
- [x] Recalcul des combinaisons après publication (asynchrone, protégé) + routes `/locations/combinations`.
- [x] Disponibilité en mode `tables` (public et personnel), chargement en une fois.
- [x] Placement à la confirmation et à la modification ; `assigned_by`, `needs_placement`, événements `booking_auto_placed`, `booking_needs_placement`.
- [x] Repli `covers` + diagnostics.
- [x] Interrupteur, contrôle de préparation, passe d'activation.
- [x] Éditeur du plan (liens, « Combiner », réservée au passage) ; réglage et pastille au back-office.
- [x] Caisse : pastille, bandeau, suggestion, combinaisons (non commitée).
- [ ] Tests §10 : intégration Postgres écrite (§12.4), à relancer avec la migration 242 ; critère pilote à faire sur l'établissement 2.
- [x] `docs/plan-de-salle-publication.md` et `docs/decisions.md` mis à jour.

---

## 12. Mise en œuvre (API, 2026-12-14)

### 12.1 Décisions prises en codant

| # | Décision | Pourquoi |
|---|---|---|
| E1 | `ComputeCombinations(ctx, tables, obstacles) (Result, error)` : `Result{Combinations, TooManyTables}` au lieu d'une liste seule. | Le délai de 2 s (§4.2) passe par le contexte, vérifié entre les salles ; l'indicateur « trop de tables » est un champ du résultat. |
| E2 | Triplets : autour d'une table du milieu, parmi ses 12 voisines les plus proches ; dédoublonnés par identifiants triés. | Borne le coût sur un grand plan ; un triplet « en chaîne » a toujours une table au milieu. |
| E3 | Une table sans salle (`floor_id` NULL) n'entre dans aucune combinaison calculée ni manuelle, mais se place seule. | Sans salle, sa position n'a pas de sens. |
| E4 | Le placement automatique n'utilise **jamais** une table « réservée au passage », même pour une réservation du personnel ; la suggestion au personnel (`suggested_location_ids`), si. | Ces tables sont gardées pour les clients sans réservation ; le personnel peut toujours y placer à la main. |
| E5 | Modification par le personnel : ses propres tables occupées sur le nouveau créneau → `409 table_conflict`, comme avant ; trop petites → « à placer », sans rien déplacer. Les tables `auto` ne bloquent jamais : revues après le déplacement. | Garder une table occupée créerait une double attribution, interdite (§10) ; le personnel agit sur le moment et voit le conflit. |
| E6 | Modification par le client : tables du personnel gardées, « à placer » si elles ne conviennent plus. | Le client ne voit pas les tables ; une attribution manuelle n'est jamais changée automatiquement (§1.4). |
| E7 | Le personnel retire toutes les tables d'une réservation confirmée (mode `tables`) → « à placer », pas de nouveau placement automatique. | Il vient de choisir ; un placement automatique le contredirait. |
| E8 | Surréservation réglée (`overbooking_percent > 0`) : le plafond en couverts suffit pour proposer un créneau (§5.2, étape 3) ; la réservation sans table est « à placer ». | Le restaurateur a choisi d'accepter plus qu'il ne peut asseoir. |
| E9 | Disponibilité du personnel (`GET /bookings/availability/{date}`) : filtre calculé pour le plus petit groupe accepté, comme le calcul en couverts existant. | Cette vue n'a pas de nombre de couverts. |
| E10 | Toute lecture ou écriture du mode `tables` tourne dans un point de sauvegarde quand une transaction est ouverte ; `PlaceBooking` ne renvoie pas d'erreur. Échec → `booking_table_engine_failed` (`error`) et réservation « à placer ». | Une erreur Postgres rend la transaction inutilisable : la création ou l'acceptation échouerait. Testé sans la migration 242 (`TestTableModeWithoutSchema_Postgres`). |
| E11 | Délai de 2 s : vérifié entre deux créneaux (disponibilité) et après l'appel (placement). Pas de goroutine par appel. | `Place` est une fonction pure et bornée (pas d'entrée/sortie) ; une goroutine par créneau coûterait plus que le calcul. |
| E12 | Plus de 300 tables dans une salle : interrupteur grisé (`too_many_tables`), combinaisons non calculées pour cette salle ; un établissement déjà en mode `tables` continue avec ses tables seules. | Seul le calcul des combinaisons dépend de la taille d'une salle. |
| E13 | Combinaisons actives ajoutées à `GET /locations` (`combinations`) pour la caisse. | `GET /locations/combinations` demande `seating_plan.manage`, que le personnel de salle n'a pas forcément. |
| E14 | Recalcul et création manuelle sous un verrou par établissement (`table-combinations:{merchant}`), dans une transaction. | Deux publications rapprochées, ou publication + « Recalculer », ne se croisent pas. |
| E15 | Placement : occupations chargées 12 h avant et après la réservation. | Seules celles qui la chevauchent bloquent une table ; les voisines départagent deux tables équivalentes (moins de trous). |
| E16 | Lecture des nouvelles colonnes par `to_jsonb(...)->>'…'`. | Le code tourne avant la migration 242 : `covers`, pas de pastille, aucune erreur. |

### 12.2 Code

| Élément | Où |
|---|---|
| Fonctions pures | `internal/modules/bookingcore/tables/` : `geometry.go` (rectangles tournés, axes séparateurs, écart, segment qui traverse), `combinations.go` (`ComputeCombinations`), `place.go` (`Place`), `tables_test.go` (cas §10, `FuzzComputeCombinations`, `FuzzPlace`) |
| Mode, filtre, placement | `internal/modules/bookingcore/table_mode.go` (`FilterSlotsByTables`, `SafePlace`) et `table_mode_db.go` (`ReadTableMode`, `LoadTableSnapshot`, `TablesForAvailability`, `PlaceBooking`, `SetNeedsPlacement`, `SuggestTables`, `ReadTableModeReadiness`, `MarkUnplacedBookings`, `NeedsPlacementSet`) |
| Combinaisons | `internal/modules/locations/combinations*.go` ; recalcul lancé par `LocationsService.PublishPlan` (`safego.GoCtx`, `tables.recompute_combinations`) |
| Site public | `reservation.buildComputedAvailability` (filtre, aussi sous le verrou à la création), `CreateReservation` et `UpdateReservation` (`PlaceBooking` dans la transaction verrouillée) |
| Personnel | `bookings.CreateBooking`, `AcceptBooking`, `RescheduleBooking`, `AssignBookingLocations`, `ResolveAwaitingGuarantee` (empreinte enregistrée), `GetBookingByID` (suggestion), liste (pastille), `GetBookingAvailability` ; réglages dans `internal/modules/bookings/table_mode.go` |

### 12.3 API

- `GET /bookings/settings` : `table_mode` (`covers`/`tables`) et `table_mode_readiness { ready, active_tables_with_seats, combinations, reasons[] }`, raisons `unavailable` (migration 242 absente), `no_tables`, `too_many_tables`.
- `PUT /bookings/settings` : `table_mode` facultatif (absent = inchangé). Activation refusée si le plan n'est pas prêt : `422 table_mode_not_ready` avec `message`. Réponse d'une activation : `table_mode_activation { needs_placement: n }`.
- `GET /bookings/{booking_id}` : `needs_placement`, `locations[].assigned_by` (`auto`/`staff`), `suggested_location_ids` (réservation sans table ou à placer, mode `tables`).
- Liste du personnel (`GET /bookings`) : `needs_placement` par ligne.
- `GET /locations` : `combinations` (actives : `id`, `location_ids`, `seats`).
- Tables : `attributes.walk_in_only`.
- `/locations/combinations` : §4.3. Erreurs avec `message` : `invalid_combination`, `invalid_combination_seats` (1 à 999), `combination_exists`, `combination_not_found`, `combination_auto` (409, la désactiver), `combinations_unavailable` (503, migration absente), `combinations_failed`.
- Événements : `booking_auto_placed` (`location_ids`, `combination_id`, `party_size`), `booking_needs_placement` (`reason` : `no_table`, `assigned_tables_unfit` ; journalisé au passage à « à placer » seulement). Diagnostics : `booking_table_engine_failed`, `table_combinations_failed` ([DIAGNOSTIC_EVENTS.md](DIAGNOSTIC_EVENTS.md)).

### 12.4 Tests

- `go test ./internal/modules/bookingcore/...` : cas §10, fuzzing (plus de 3 millions d'entrées par fonction en 20 s, sans panique), filtre des créneaux, tables qui conviennent encore.
- Intégration (`-tags postgres_integration`) :
  - sans la migration 242 (passent sur staging le 2026-12-14) : `TestTableModeWithoutSchema_Postgres` (transaction de l'appelant intacte), `TestTableCombinationsWithoutSchema_Postgres` (503 propre) ;
  - avec la migration 242 (ignorés tant qu'elle n'est pas appliquée) : `TestTableCombinations_Postgres` (calcul, désactivation et places saisies gardées, combinaison manuelle supprimée avec sa table, mur), `TestTableMode_Postgres` (placement sur la seule table de 4, créneau retiré en ligne, combinaison, surréservation « à placer », choix du personnel jamais déplacé, trois demandes simultanées pour la dernière table → une seule).
- Les tests existants des réservations (site, personnel, empreinte) passent sans changement de comportement en mode couverts.

### 12.5 Déploiement

Migration `242_booking_table_mode` avant ou avec le code : sans elle, tout reste en mode couverts, sans erreur, et l'activation est refusée (`unavailable`). Aucun établissement ne change de mode tout seul : le mode `tables` s'active dans Réservations › Paramètres.

### 12.6 Back-office et caisse (2026-12-14)

**Back-office** (`wello-back-office`, détail dans son `docs/plan-de-salle-editeur.md`) :
- Éditeur du plan : liens des combinaisons (`src/lib/floorplan/combinationLinks.ts`, `CombinationLinkShapes.tsx`), panneau d'un lien (`CombinationPanel.tsx`), section « Combinaisons de tables » (afficher/masquer, « Recalculer »), « Combiner ces tables » dans `MultiSelectionPanel`, case « Réservée au passage ». Service `tableCombinationsService.ts`, hook `useTableCombinations.ts`.
- Réservations › Paramètres : carte « Placement automatique par table » (`TableModeSettingsCard.tsx`). Liste : pastille « À placer » ; fiche : avertissement « À placer », « Suggestion : T3 + T4 » avec « Utiliser la suggestion », mention « Placée automatiquement ».

**Caisse** (`wello_resto_flutter`, non commitée) :
- Liste (`booking_list_item_tile.dart`) : pastille « À placer » ; carnet (`booking_list_screen.dart`) : bandeau « n réservations à placer » ; message « Aucune table libre : une réservation est à placer » quand une réservation le devient après `NEW_BOOKING` ou `UPDATE_BOOKING`.
- Attribution (`booking_table_assignment_sheet.dart` + `widgets/booking_placement_helper.dart`) : sous le plan, « À placer », la suggestion et les combinaisons « T3 + T4 (6 places) » ; un geste remplace la sélection, enregistrée à « Valider ».
- Création par le personnel : message selon le résultat (tables posées ou « à placer ») ; la feuille d'attribution ne s'ouvre que si la réservation n'a pas de table. Fiche : « À placer » ou « (placement automatique) » sur la ligne des tables.
- `walk_in_only` lu (pastille grise sur le plan, comme au back-office) ; `combinations` lues dans `GET /locations` (`TableCombinationDto`, éléments mal formés ignorés).
- Son à l'arrivée d'une réservation (`controllers/bookings/booking_arrival_alerts.dart`, appelé par `pushnotification_controller.dart`) : un seul « ding » par réservation, à son arrivée (`NEW_BOOKING`), qu'elle soit à accepter, confirmée ou à placer, avec un bandeau qui le dit. Une même réservation ne sonne jamais deux fois, même reçue à nouveau (WebSocket puis notification). Modifications, annulations et absences n'ont plus de son, seulement leur bandeau. Le réglage existant « Son et bandeau à chaque réservation reçue » coupe les deux.

| # | Décision | Pourquoi |
|---|---|---|
| E17 | Les combinaisons vivent **hors du brouillon** du plan et se relisent 2,5 s puis 7 s après une publication ; « Recalculer » est grisé tant que le brouillon n'est pas publié. | Elles ne portent que sur le plan publié (calculé par l'API en arrière-plan) ; les mélanger au brouillon les rendrait annulables par « Annuler ». |
| E18 | Une combinaison de 3 tables est dessinée par ses **2 liens les plus courts** ; un lien commun à plusieurs combinaisons n'est dessiné qu'une fois et son panneau les liste toutes. Seule la poignée au milieu du lien est cliquable. | Le triangle complet chargerait le plan ; un trait cliquable passerait sur les tables et gênerait leur déplacement. |
| E19 | « Combiner » : 2 ou 3 tables **déjà publiées** et du même étage ; les refus de l'API (déjà combinées…) sont affichés tels quels. | Une table du brouillon n'a pas encore d'identifiant côté API. |
| E20 | Activer le placement automatique demande une **confirmation** ; le désactiver, non. L'interrupteur reste désactivable même si le plan n'est plus « prêt ». | L'activation change les créneaux en ligne ; revenir en couverts est toujours sûr. |
| E21 | Caisse : une combinaison n'est proposée que si **toutes ses tables sont libres** à l'heure de la réservation et qu'**aucune ne suffit seule** au groupe (8 au plus, les plus petites d'abord) ; la suggestion, seulement si ses tables sont libres. | Pour un couple, des dizaines de combinaisons inutiles ; le serveur reste le garde-fou (`409 table_conflict`). |
| E22 | Pas de nouvel événement temps réel : la caisse compare la liste avant et après le rechargement déclenché par `NEW_BOOKING` / `UPDATE_BOOKING`. Bandeau calculé sur la liste affichée (la date choisie). | Le message existant ne porte pas la réservation ; un nouvel événement demanderait une mise à jour de l'API et de la caisse en même temps. |
| E23 | Caisse : **un seul son par réservation**, à son arrivée ; la mémoire des réservations déjà annoncées garde les 200 dernières. | Un son à chaque modification ou relecture de la même réservation devient du bruit en plein service ; la file des 200 suffit pour une journée sans grossir. |
