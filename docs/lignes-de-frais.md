# Lignes de frais sur les commandes (lot C)

| | |
|---|---|
| **Objet** | Remplacer le champ unique `orders.delivery_fees` par des **lignes de frais** (table `order_fees`), chacune avec son libellé, son montant et son taux de TVA |
| **Statut** | Plan final du 2026-12-11, prêt à coder. Décisions d'Ilies du 2026-12-11. Livré en deux parties, C1 puis C2 (§0) |
| **Vue d'ensemble** | [`cadrage-reservation-niveau-zenchef.md`](../cadrage-reservation-niveau-zenchef.md) (lot C) |
| **Dépôts touchés** | `ib-welloresto-api` (l'essentiel), `wello_resto_flutter` et `wello-back-office` (affichage, facultatif dans ce lot) |
| **Bloque** | Lot D (empreinte), qui n'a besoin que de C1 : la dernière étape du prélèvement crée une commande avec une ligne de frais `no_show` |

---

## 0. Comment lire cette fiche

- Fiche écrite pour être codée par une autre session, sans autre contexte. Les chemins et numéros de ligne sont ceux du 2026-12-11 : si une ligne a bougé, chercher **le nom de la fonction ou de la constante**.
- **Critère numéro un : zéro changement visible sur l'existant.** Après ce lot, chaque ticket, rapport Z, export comptable, analyse et contrôle d'intégrité (`cmd/verify_fiscal --all`) sur une commande passée doit donner **exactement** le même résultat, au centime et à l'octet près pour les empreintes. Tout écart est un bug du lot, pas un effet attendu. Seule exception voulue : en C2, la ventilation HT/TVA des frais de livraison des **nouvelles** commandes suit la catégorie -1 (§9, Q1).
- C1 ne change aucune règle de TVA. C2 aligne le calcul du prix des frais de livraison sur la catégorie -1 (§9, Q1, décision d'Ilies du 2026-12-11).
- **Deux parties, livrées l'une après l'autre :**
  - **C1 — la table et ses lecteurs.** Table `order_fees` sans rétro-remplissage ; écriture des lignes autres que la livraison par le serveur seul (`insertOrderFee`, appelée par le lot D) ; chaque lecteur d'argent ajoute ces lignes à `orders.delivery_fees`. La livraison ne bouge pas. Aucune commande existante n'a de ligne : aucun ticket, rapport, export ni empreinte passé ne peut changer. C'est tout ce dont le lot D a besoin.
  - **C2 — la livraison en lignes.** Écriture unique `writeOrderFees`, taux figé, rétro-remplissage, `cmd/backfill_order_fees`, puis les lecteurs ne lisent plus que `order_fees`. C'est la partie qui touche aux résultats passés : à livrer seule et à vérifier.
  - Ordre : C1, C2, puis le lot D (D13). Tout le plan part en production ensemble (D16 de la vue d'ensemble) : les deux parties se recettent l'une après l'autre sur staging, C2 avec la comparaison au centime (§8).
  - Les sections ci-dessous indiquent la partie concernée.

---

## 1. Décisions

| # | Décision |
|---|---|
| F1 | Les frais d'une commande sont des **lignes** dans une table à part, `order_fees`, et non des lignes de `orderitems` (un frais n'est pas un produit : pas de stock, pas de fidélité, pas de remise, pas de production). |
| F2 | Chaque ligne a **son taux de TVA**, figé comme celui des lignes de commande (`docs/TVA_FIGEE_LIGNES_COMMANDE.md`). |
| F3 | Types au lancement : `delivery` (frais de livraison) et `no_show` (frais de non-présentation ou d'annulation tardive, créés par le lot D). Autres types (service, emballage) : plus tard, la contrainte `CHECK` sera élargie par une migration. |
| F4 | (C2) `orders.delivery_fees` est **gardé** comme **copie** (somme des lignes `delivery`), écrite par une seule fonction. Il n'est plus lu pour l'argent, sauf dans l'empreinte fiscale (§5.1) et pour la compatibilité de l'API. Sa suppression est hors de ce lot. |
| F5 | (C2) L'historique est **rétro-rempli** : une ligne `delivery` par commande passée dont `delivery_fees <> 0`, marquée `source = 'backfill'`. |
| F6 | (C1) Tant que la livraison n'est pas en lignes, un lecteur d'argent lit `orders.delivery_fees` **plus** les lignes de `order_fees` dont le type n'est pas `delivery`. Après C2, il lit la somme de toutes les lignes. |

---

## 2. Existant (2026-12-11)

`orders.delivery_fees` : entier, **TTC en centimes**. Son taux de TVA : `orders.delivery_fees_tva_rate` (migration 164, `real`), figé à l'écriture tant que la commande est ouverte, depuis la catégorie globale `tva_categories.tva_id = -1`. Lecture standard : `models.DeliveryFeesTVARateSQL(orderAlias, categoryAlias)` = `COALESCE(o.delivery_fees_tva_rate, catégorie -1)` (`internal/models/orders_model.go` vers la ligne 63).

### 2.1 Écritures

| Fichier | Rôle |
|---|---|
| `internal/modules/orders/service.go` `applyDeliveryRules` (~l. 988) | Calcul au prix : si `DELIVERY` et TTC < `merchant.DeliveryFeesLimit` → `merchant.DeliveryFees`, sinon 0. Ajoute aussi HT/TVA des frais au total, **au taux le plus élevé du panier** (voir §9, Q1). |
| `internal/modules/order_life_cycle/repository.go` ~l. 2393/2399 | `INSERT` de la commande (colonne `delivery_fees`). |
| idem ~l. 2754/2777 | `UPDATE` de la commande. |
| idem `freezeOrderVAT` (~l. 3561, bloc ~3586) | Fige `delivery_fees_tva_rate` depuis la catégorie -1. |
| `internal/webhook/deliveroo_orders/service.go` ~l. 336 | Écrit 0. |
| `internal/models/create_order_models.go:51`, `internal/models/request_objects.go` (~281, 340, 514, 701) | Champ `delivery_fees` des requêtes. |

### 2.2 Lectures d'argent (toutes à migrer, §6)

| Fichier | Usage |
|---|---|
| `internal/modules/receipt/repository.go` ~l. 192–195 | Ligne `'F'` « Frais de livraison » du ticket, taux `DeliveryFeesTVARateSQL`. |
| `internal/modules/order_life_cycle/invoice_pdf.go` ~l. 240, `service.go` ~1569 / 1619 (`deliveryFeesVATRateForInvoice`) | Facture PDF. |
| `internal/modules/order_life_cycle/order_consistency.go` l. 44, 56, 77, 94 | Contrôle `expected = Lines + DeliveryFees`. |
| `internal/modules/order_life_cycle/repository.go` `GetDeliveryFeesVATRate` (~3602) | Taux pour la facture. |
| `internal/modules/cash_registers/register_vat.go` ~l. 84–90, 162 | TVA du rapport de caisse. |
| `internal/modules/pos/accounting/repository.go` ~l. 323–334 | Export comptable. |
| `internal/modules/pos/reports/repository.go` ~l. 82–93 | Rapports. |
| `internal/modules/analytics/repository.go` `deliveryFeeVATRateExpr` (~503), HT (~507), filtre (~521), branches ~1223, 1287, 1343, 1401, 1468, 1521, 1574 ; `models.go` commentaires ~264, 287 | Analyses. |
| `internal/fiscal/payloads.go` `OrderClosurePayload.DeliveryFees`, `loadOrderClosure` (~180) | Empreinte fiscale de la commande. |
| `internal/fiscal/closures.go` `loadDayOrderClosures` (~452/474) | Même empreinte, en lot, pour la clôture du jour. |
| `internal/fiscalarchive/build.go` ~l. 372 | Colonne du CSV d'archive. |
| `internal/infrastructure/stripe/checkout.go` ~l. 89–97 | Ligne « livraison » de la session Checkout ScanNOrder. |
| `internal/modules/orders/orders_fetcher_builder.go` ~l. 773, 890 | DTO de commande renvoyé par l'API. |
| `internal/models/orders_model.go` ~l. 378 | Modèle. |

Configuration de l'établissement (`merchant_parameters.delivery_fees`, `delivery_fees_limit` — auth, users, pos, scannorder) : **hors périmètre**, inchangée.

Fronts qui lisent `delivery_fees` d'une commande : back-office `src/services/ordersService.ts`, `src/pages/DashboardOrderHistory.tsx` ; caisse `lib/models/orders/order_dto.dart`, `lib/data/api/responses/order_response.dart`, `lib/data/api/payloads/order_payload.dart` (envoi), `order_payload_mapper.dart`, `order_draft_manager.dart`, `order_total_guard.dart`, `order_history_details_dialog.dart`, `receipt_bytes_builder.dart` (~l. 1851). Front ScanNOrder (dépôt `wello-resto-scannorder`) : non visible depuis cette session, à vérifier.

---

## 3. Modèle cible

### 3.1 Migrations `order_fees` (C1) et `order_fees_backfill` (C2)

Numéros : les suivants libres au moment du code. Types (DDL de production et de staging du 2026-12-11) : `orders.order_id` est un `integer`, `orders.merchant_id` un `varchar(64)`, `tva_categories.tva_id` un `integer`.

```sql
-- migrations/todo/NNN_order_fees.up.sql (C1)
CREATE TABLE IF NOT EXISTS order_fees (
    id           bigserial    PRIMARY KEY,
    order_id     integer      NOT NULL REFERENCES orders(order_id) ON DELETE CASCADE,
    merchant_id  varchar(64)  NOT NULL,
    fee_type     varchar(30)  NOT NULL,
    label        varchar(120) NOT NULL,
    amount       bigint       NOT NULL,           -- TTC, centimes, > 0
    tva_id       integer      NULL,               -- tva_categories.tva_id (-1 livraison, -2 non-présentation)
    tva_rate     real         NULL,               -- taux (%) figé ; NULL = pas encore figé
    source       varchar(20)  NOT NULL DEFAULT 'app',
    created_at   timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT chk_order_fees_type   CHECK (fee_type IN ('delivery', 'no_show')),
    CONSTRAINT chk_order_fees_amount CHECK (amount > 0),
    CONSTRAINT chk_order_fees_source CHECK (source IN ('app', 'backfill'))
);
CREATE INDEX IF NOT EXISTS idx_order_fees_order ON order_fees (order_id);
CREATE INDEX IF NOT EXISTS idx_order_fees_merchant_type ON order_fees (merchant_id, fee_type);

COMMENT ON TABLE order_fees IS 'Lignes de frais d''une commande (livraison, non-présentation). Source de vérité des frais ; orders.delivery_fees en est une copie (somme des lignes delivery). Voir docs/lignes-de-frais.md.';
COMMENT ON COLUMN order_fees.amount IS 'Montant TTC en centimes, strictement positif.';
COMMENT ON COLUMN order_fees.tva_rate IS 'Taux de TVA (%) figé : à la clôture pour delivery (comme orders.delivery_fees_tva_rate), à la création pour no_show. NULL = lire la catégorie tva_id.';
COMMENT ON COLUMN order_fees.source IS 'app = écrite par le code ; backfill = rétro-remplie depuis orders.delivery_fees par la migration order_fees_backfill ou cmd/backfill_order_fees.';
```

```sql
-- migrations/todo/NNN_order_fees_backfill.up.sql (C2)
-- Jouée avant le déploiement du code C2 : sans effet sur le code C1, dont
-- les lecteurs ignorent les lignes delivery.
-- Rétro-remplissage, par lots, idempotent (rejouable sans doublon).
DO $$
DECLARE
    batch_start bigint := 0;
    batch_size  bigint := 20000;
    max_id      bigint;
BEGIN
    SELECT COALESCE(MAX(order_id), 0) INTO max_id FROM orders;
    WHILE batch_start <= max_id LOOP
        INSERT INTO order_fees (order_id, merchant_id, fee_type, label, amount, tva_id, tva_rate, source, created_at)
        SELECT o.order_id, o.merchant_id, 'delivery', 'Frais de livraison', o.delivery_fees, -1,
               o.delivery_fees_tva_rate, 'backfill', COALESCE(o.creation_date, now())
        FROM orders o
        WHERE o.order_id > batch_start AND o.order_id <= batch_start + batch_size
          AND COALESCE(o.delivery_fees, 0) > 0
          AND NOT EXISTS (SELECT 1 FROM order_fees f WHERE f.order_id = o.order_id AND f.fee_type = 'delivery');
        COMMIT;
        batch_start := batch_start + batch_size;
    END LOOP;
END $$;
```

```sql
-- migrations/todo/NNN_order_fees.down.sql (C1)
DROP TABLE IF EXISTS order_fees;

-- migrations/todo/NNN_order_fees_backfill.down.sql (C2)
DELETE FROM order_fees WHERE source = 'backfill';
```

Points à vérifier en écrivant la migration :

- **`delivery_fees` négatif** : la contrainte `amount > 0` les exclurait. Compter d'abord `SELECT count(*) FROM orders WHERE delivery_fees < 0`. S'il y en a, s'arrêter et demander à Ilies (ne pas assouplir la contrainte en silence). Staging : 0 au 2026-12-11.
- `COMMIT` dans un `DO` : même modèle que la migration 164 (Postgres 11+, hors transaction englobante). Si l'outil qui joue les migrations les enveloppe dans une transaction, retirer le `COMMIT` et faire un seul `INSERT … SELECT`.
- `tva_rate` reprend `delivery_fees_tva_rate` tel quel, **NULL compris** : une commande encore ouverte le recevra à sa clôture (§3.3), une commande close sans taux figé retombe sur la catégorie -1, exactement comme `DeliveryFeesTVARateSQL` aujourd'hui.

### 3.2 Règles d'écriture

1. **(C2) Une seule fonction écrit les frais de livraison** : `writeOrderFees(ctx, orderID, merchantID string, fees []models.OrderFee) error` dans `internal/modules/order_life_cycle/repository.go` (ou un fichier `order_fees.go` du même paquet). Elle, et elle seule :
   - remplace les lignes `delivery` de la commande (supprime celles de `source = 'app'` **et** `'backfill'`, insère les nouvelles) — les lignes d'un autre type ne sont jamais touchées par une mise à jour de commande venant d'un client ;
   - met à jour la copie `orders.delivery_fees = somme des lignes delivery` dans **la même transaction** (`dbx.GetDB(ctx, db)` pour rejoindre la transaction appelante) ;
   - refuse une commande `CLOSED` (même garde que les autres écritures de commande).
2. **(C2)** L'`INSERT` et l'`UPDATE` de commande (§2.1) appellent `writeOrderFees` avec une ligne `delivery` construite depuis `req.Order.DeliveryFees` (aucune ligne si 0). Libellé : `Frais de livraison`, `tva_id = -1`, `tva_rate` = NULL (figé à la clôture).
3. **(C1)** Les lignes `no_show` ne sont créées **que par le serveur** (lot D), jamais depuis une requête de la caisse ou de ScanNOrder, par `insertOrderFee(ctx, orderID, merchantID string, fee models.OrderFee) error` (même fichier), qui refuse le type `delivery` et une ligne sans taux figé.
4. **Totaux** : `orders.price` inclut toujours tous les frais (comme aujourd'hui pour la livraison). `orders.ht` et `orders.tva` aussi. Pour la livraison, le calcul de HT/TVA au prix (`applyDeliveryRules`) passe, **en C2**, du taux le plus élevé du panier au taux de la catégorie -1 (§9, Q1) : le TTC ne change pas, seule la ventilation HT/TVA des nouvelles commandes de livraison change ; une commande passée n'est jamais recalculée.

### 3.3 Figer les taux (C2)

Dans `freezeOrderVAT` (même transaction, juste après le bloc qui fige `delivery_fees_tva_rate`) :

```sql
UPDATE order_fees f
SET tva_rate = tc.tva_rate
FROM orders o, tva_categories tc
WHERE f.order_id = o.order_id
  AND o.order_id = ?
  AND tc.tva_id = f.tva_id
  AND f.fee_type = 'delivery'
  AND (COALESCE(o.state, '') <> 'CLOSED' OR f.tva_rate IS NULL);
```

Même condition que le bloc existant : on ne réécrit jamais le taux d'une commande déjà close qui en a un. Les lignes `no_show` ont leur taux figé dès leur création (lot D) et ne sont pas concernées.

### 3.4 Lecture standard (C1)

Ajouter dans `internal/models/orders_model.go`, à côté de `DeliveryFeesTVARateSQL` :

```go
// OrderFeeTVARateSQL : taux (%) d'une ligne de frais, figé ou, à défaut, celui
// de sa catégorie. feeAlias = order_fees, categoryAlias = tva_categories
// jointe sur tva_id. Même convention que DeliveryFeesTVARateSQL.
func OrderFeeTVARateSQL(feeAlias, categoryAlias string) string {
	return "COALESCE(" + feeAlias + ".tva_rate, " + categoryAlias + ".tva_rate)"
}
```

Pour une ligne rétro-remplie, `COALESCE(f.tva_rate, catégorie -1)` = `COALESCE(o.delivery_fees_tva_rate, catégorie -1)` : même valeur que l'ancienne lecture, c'est ce qui garantit des rapports identiques.

Et le modèle :

```go
// internal/models/order_fees.go
type OrderFee struct {
	ID       int64    `json:"id"`
	Type     string   `json:"type"`      // OrderFeeTypeDelivery | OrderFeeTypeNoShow
	Label    string   `json:"label"`
	Amount   int64    `json:"amount"`    // TTC, centimes
	TVAID    *int     `json:"tva_id,omitempty"`
	TVARate  *float64 `json:"tva_rate,omitempty"`
}

const (
	OrderFeeTypeDelivery = "delivery"
	OrderFeeTypeNoShow   = "no_show"
)
```

---

## 4. Déploiement sans trou

Les migrations sont jouées à la main (CLAUDE.md).

**C1** : migration `order_fees`, puis le code C1. Rien à rattraper : aucune ligne n'existe avant le lot D.

**C2**, ordre imposé :

1. **Migration `order_fees_backfill`** (rétro-remplissage), code C1 en production : sans effet visible, les lecteurs C1 ignorent les lignes `delivery`.
2. **Déploiement du code** C2.
3. **Rattrapage** des commandes créées ou modifiées par l'ancien code entre 1 et 2 : `go run ./cmd/backfill_order_fees --apply` (nouvelle commande, §4.1).
4. **Contrôle** : `go run ./cmd/backfill_order_fees --check` doit répondre 0 écart, puis `go run ./cmd/verify_fiscal --all` doit passer.

Le code doit **tolérer l'absence de la table** (déployé par erreur avant la migration) sans tomber : à la première erreur `undefined_table` (code Postgres `42P01`) sur `order_fees`, journaliser une fois en `Error`, écrire un `diagnostic_events` `order_fees_table_missing`, et **retomber sur l'ancien comportement** (lecture et écriture de `orders.delivery_fees` seul). Modèle : la tolérance de la migration 182 dans `internal/diagnostics`. Pas de drapeau d'environnement supplémentaire.

### 4.1 `cmd/backfill_order_fees` (C2)

- `--check` (défaut) : liste les commandes où `orders.delivery_fees` ≠ somme des lignes `delivery` de `order_fees` (en lecture seule). Code de sortie 1 s'il y en a.
- `--apply` : pour chacune, si la commande n'a **aucune** ligne `delivery`, insère la ligne `backfill` (même SQL que la migration) ; si elle en a une avec un autre montant, **ne corrige pas** : l'affiche (cas à examiner à la main).
- `--merchant <id>` facultatif.
- Même structure et même style de sortie que `cmd/backfill_fiscal_closures`.

---

## 5. Chaîne fiscale — règles de compatibilité (à respecter à la lettre ; C1 sauf mention)

### 5.1 Empreinte de commande (`OrderClosurePayload`)

Fichiers : `internal/fiscal/payloads.go` (`OrderClosurePayload`, `loadOrderClosure`) et `internal/fiscal/closures.go` (`loadDayOrderClosures`, qui doit rester strictement aligné sur `loadOrderClosure`).

```go
type OrderClosurePayload struct {
	// … champs existants inchangés, dans le même ordre …
	DeliveryFees       int64              `json:"delivery_fees"`
	// …
	Lines              []OrderLinePayload `json:"lines"`
	Fees               []OrderFeePayload  `json:"fees,omitempty"` // NOUVEAU, en dernier
}

type OrderFeePayload struct {
	ID      int64   `json:"id"`
	Type    string  `json:"type"`
	Label   string  `json:"label"`
	Amount  int64   `json:"amount"`
	TVARate float64 `json:"tva_rate"`
}
```

Règles :

1. `DeliveryFees` continue d'être lu dans `orders.delivery_fees` (la copie) : **inchangé**.
2. `Fees` ne contient que les lignes dont le type **n'est pas** `delivery`, triées par `id`. La livraison reste représentée par `delivery_fees`, comme avant. Conséquence : toute commande passée (qui n'a que de la livraison) a `Fees` vide, donc **absent du JSON** grâce à `omitempty` : son empreinte est **identique octet pour octet**.
3. **Ne pas incrémenter `fiscal.HashVersion`** (`internal/fiscal/seal.go`, actuellement 2). Le recalcul des clôtures passées par `internal/fiscalverify` utilise le code courant : changer la version casserait la vérification de tout l'historique.
4. Pour ne pas ajouter un aller-retour par commande à la clôture, charger les frais en **une requête par lot** (`WHERE order_id = ANY(?)` sur les commandes du jour dans `loadDayOrderClosures` ; une requête pour la commande dans `loadOrderClosure`).
5. Test obligatoire (§8) : empreinte d'une commande avec livraison seule, avant et après le lot → identique ; `cmd/verify_fiscal --all` passe sur une copie de la base après migration et rétro-remplissage.

### 5.2 Ticket (`receipt/repository.go`, ~l. 192)

**C1** : garder la branche `'F'` de la livraison (lecture de `o_fees.delivery_fees`) telle quelle, et **ajouter** une ligne par frais d'un autre type (requête ci-dessous, avec `AND f.fee_type <> 'delivery'`). **C2** : remplacer la branche `'F'` de la livraison par une ligne **par frais**, tous types :

```sql
SELECT 'F', NULL, 4, f.id::bigint, f.label, 1, f.amount::bigint, <OrderFeeTVARateSQL("f","tc")>
FROM order_fees f
LEFT JOIN tva_categories tc ON tc.tva_id = f.tva_id
WHERE f.order_id = ?
```

- Le libellé vient de la ligne (`Frais de livraison` pour toutes les lignes rétro-remplies et toutes les livraisons : même texte qu'aujourd'hui).
- `Kind` : `models.SnapshotKindDelivery` (`"livraison"`) pour `delivery` ; **nouveau** `models.SnapshotKindFee = "frais"` pour les autres types. Chercher tous les `switch` sur les `SnapshotKind*` (`internal/modules/receipt/printable.go`, attestations, archive) et y ajouter le nouveau cas, rendu comme une ligne d'article sans quantité.
- `LEFT JOIN` (et non `INNER JOIN` comme aujourd'hui sur la catégorie -1) : une ligne `no_show` a toujours son taux figé ; une ligne sans taux ni catégorie doit **faire échouer l'émission du ticket** avec une erreur explicite plutôt que de sortir un taux 0. Le test §8 couvre ce cas.
- Les tickets déjà émis sont scellés avec leur détail : ils ne sont jamais recalculés. Vérifier dans `receipt/reclose_postgres_integration_test.go` qu'une commande rouverte puis reclose garde le même rendu pour sa livraison.

### 5.3 Clôtures journalières, TVA

La ventilation de TVA des clôtures vient de `receipts.tax_details` (le ticket) : elle suit automatiquement §5.2. Rien d'autre à changer dans `ComputeDayClosure`, sauf §5.1.

### 5.4 Archive (`internal/fiscalarchive`)

- `build.go` (~l. 372) : la colonne `delivery_fees` du CSV des commandes reste lue dans `orders.delivery_fees` (inchangée).
- Nouveau fichier `frais.csv` (colonnes : `order_id`, `fee_id`, `type`, `label`, `amount`, `tva_rate`, `created_at`) listant les lignes **non `delivery`** des commandes du mois, **créé seulement s'il n'est pas vide**. Les mois passés n'en ont aucune : leur archive reste identique.
- `verify.go` : un fichier absent est normal ; s'il est présent, il est contrôlé par le manifeste comme les autres. Mettre à jour `notice.go` (description des fichiers).

---

## 6. Lecteurs à migrer

Principe : **tout calcul d'argent** (montant, HT, TVA, ventilation par taux) compte les lignes de `order_fees`.

- **C1** : chaque lecteur garde sa lecture actuelle de `orders.delivery_fees` et de son taux, et **ajoute** les lignes `fee_type <> 'delivery'`, chacune à son taux (§3.4). Aucune commande existante n'a de telle ligne : résultats passés identiques par construction.
- **C2** : chaque lecteur ne lit plus que `order_fees`, toutes lignes ; plus aucun ne lit `orders.delivery_fees`, à l'exception de §5.1 (empreinte) et §5.4 (colonne d'archive). Les rapports passés restent identiques parce que la somme des lignes rétro-remplies = `delivery_fees` et que leur taux se lit de la même façon (§3.4).

Le tableau décrit l'état après C2 ; en C1, appliquer la même modification aux seules lignes autres que `delivery`.

| Fichier | Changement |
|---|---|
| `receipt/repository.go` | §5.2. |
| `order_life_cycle/order_consistency.go` | `DeliveryFees` → `Fees` = `COALESCE((SELECT SUM(amount) FROM order_fees WHERE order_id = o.order_id), 0)` ; `expected() = Lines + Fees`. Renommer le champ. |
| `order_life_cycle/invoice_pdf.go`, `service.go` (`orderInvoicePDF`, `deliveryFeesVATRateForInvoice`), `repository.go` (`GetDeliveryFeesVATRate`) | La facture affiche une ligne par frais (libellé, montant, taux). `GetDeliveryFeesVATRate` est remplacée par `GetOrderFees(ctx, orderID) ([]models.OrderFee, error)` qui renvoie les taux résolus (§3.4). |
| `cash_registers/register_vat.go` | Remplacer le bloc frais par un agrégat sur `order_fees` groupé par taux résolu. |
| `pos/accounting/repository.go` | Idem. Le libellé de compte des frais de livraison ne change pas. Les lignes `no_show` vont sur leur propre libellé « Frais de non-présentation » (à confirmer par Ilies au moment du lot D ; d'ici là, aucune ligne de ce type n'existe). |
| `pos/reports/repository.go` | Idem. |
| `analytics/repository.go` | `deliveryFeeVATRateExpr` et l'expression HT deviennent une sous-requête ou une jointure agrégée sur `order_fees` ; les 7 branches suivent. Écrire **une** expression SQL partagée (fonction Go qui renvoie le fragment) plutôt que 7 copies. Le filtre « commandes avec frais » (~521) devient `EXISTS (SELECT 1 FROM order_fees …)`. |
| `infrastructure/stripe/checkout.go` | C2 seulement (aucune commande ScanNOrder n'a d'autre frais que la livraison). Une ligne Checkout par frais (libellé de la ligne), au lieu d'une ligne « livraison ». |
| `orders/orders_fetcher_builder.go`, `models/orders_model.go` | Le DTO garde `delivery_fees` et gagne `fees` (§7). |

Pour chaque requête modifiée, garder un test qui compare l'ancien et le nouveau résultat sur des commandes avec et sans livraison (§8).

---

## 7. API

### 7.1 Sortie

Toute commande renvoyée par l'API (`orders_fetcher_builder.go`, les deux constructions ~773 et ~890) garde `delivery_fees` (entier, centimes, = somme des lignes `delivery`) et gagne :

```json
"fees": [
  { "id": 9812, "type": "delivery", "label": "Frais de livraison", "amount": 250, "tva_rate": 10 }
]
```

`fees` est toujours un tableau (vide si aucun frais), jamais `null`. En C1, il ne contient que les lignes de `order_fees`, donc pas la livraison, qui reste dans `delivery_fees` ; après C2, il contient aussi la ligne `delivery`. Règle des fronts, valable dans les deux cas : afficher `delivery_fees` comme aujourd'hui, puis chaque frais dont le type n'est pas `delivery` (§10). Charger les frais en une requête pour toutes les commandes de la page (pas une par commande).

### 7.2 Entrée

- Création et modification de commande : `delivery_fees` reste accepté tel quel ; en C2, il devient une ligne `delivery` (§3.2). Aucun nouveau champ d'entrée dans ce lot.
- Un champ `fees` envoyé par un client est **ignoré** (journalisé en `Warn`) : seuls le serveur et le prix calculent les frais.

### 7.3 Prix (`/orders/pricing`)

Inchangé.

---

## 8. Tests et critères d'acceptation

Tests d'intégration Postgres (modèle : fichiers `*_postgres_integration_test.go` de `order_life_cycle`) :

**C1** : tests 4, 5, 6 et 8 (en 6 : sans ligne autre que `delivery`, résultats identiques ; avec une ligne `no_show`, chaque lecteur la compte, à son taux). **C2** : tous.

1. **Empreinte inchangée** : une commande avec livraison clôturée avant le lot (écrite par l'ancien SQL : `delivery_fees` seul), rétro-remplie, puis `LoadOrderClosure` → JSON et empreinte identiques à ceux calculés avant rétro-remplissage.
2. **Commande avec livraison créée après le lot** : une ligne `delivery`, `delivery_fees` = montant, taux figé à la clôture, ticket identique à celui de l'ancien code pour les mêmes données.
3. **Modification** : passage de `DELIVERY` à `TAKE_AWAY` → la ligne `delivery` disparaît, `delivery_fees = 0`.
4. **Commande avec une ligne `no_show`** (insérée par le test) : ticket avec la ligne « Frais de non-présentation » à son taux, `Fees` présent dans l'empreinte, `verify` passe.
5. **Ligne sans taux ni catégorie** : l'émission du ticket échoue proprement (erreur, pas de panique, pas de taux 0).
6. **Rapports identiques** : sur un jeu de commandes passées (avec et sans livraison, taux figés et non figés, commande `delivery_fees_tva_reconstructed`), comparer avant/après : rapport de caisse (`register_vat`), export comptable, rapports, chaque branche des analyses. Écart toléré : **0 centime**.
7. **Rétro-remplissage idempotent** : jouer le SQL deux fois → pas de doublon ; `--check` à 0.
8. **Table absente** : sans la migration, création et lecture de commande fonctionnent (ancien comportement) et un `diagnostic_events` est écrit une fois.
9. **(C2) Prix de la livraison** : panier à 20 %, catégorie -1 à 10 % → HT/TVA des frais au taux de la catégorie -1, TTC inchangé ; même taux sur le ticket.

Critère d'acceptation de C1 : migration + code C1 → `cmd/verify_fiscal --all` passe et rien ne change sur les commandes existantes. Critère d'acceptation de C2, sur une copie de la base de production : migration + rétro-remplissage + code → `cmd/verify_fiscal --all` passe, et les Z, exports et analyses d'un mois passé régénérés sont identiques au centime.

---

## 9. Points ouverts (ne bloquent pas le lot)

| # | Question | Pour |
|---|---|---|
| Q1 | ~~Taux de TVA des frais de livraison~~ : **catégorie -1** (décision d'Ilies, 2026-12-11, conforme à `docs/TVA_FIGEE_LIGNES_COMMANDE.md`). Le calcul du prix (`applyDeliveryRules`) prenait le taux le plus élevé du panier ; C2 l'aligne sur la catégorie -1 (§3.2, test 9). | — |
| Q2 | ~~Autres types de frais~~ : pas besoin pour l'instant (Ilies, 2026-12-11). | — |
| Q3 | Supprimer `orders.delivery_fees` quand tous les fronts lisent `fees` (pas avant la migration de l'empreinte fiscale vers `fees`, qui demanderait une version de format). | Plus tard |

---

## 10. Fronts (C1 ; nécessaires avant la mise en service du lot D)

Rien n'est cassé si les fronts ne bougent pas (`delivery_fees` reste). Pour qu'une commande de non-présentation s'affiche correctement :

- **Caisse** (`wello_resto_flutter`) : `order_response.dart` lit `fees` (tableau facultatif) ; `OrderDto` gagne `List<OrderFeeDto> fees` (`lib/models/orders/order_fee_dto.dart`, `json_serializable`, puis `build_runner`) ; `order_history_details_dialog.dart` et `receipt_bytes_builder.dart` (~l. 1851) affichent `deliveryFees` comme aujourd'hui, puis une ligne par frais dont le type n'est pas `delivery` (libellé + montant) : règle valable en C1 comme après C2 (§7.1). Le `order_payload.dart` continue d'envoyer `delivery_fees`.
- **Back-office** (`wello-back-office`) : `src/services/ordersService.ts` (type `fees?: OrderFee[]`), `src/pages/DashboardOrderHistory.tsx` (`delivery_fees` comme aujourd'hui, puis une ligne par frais autre que `delivery`).
- **ScanNOrder** : rien à faire (pas de commande de non-présentation dans ScanNOrder) ; vérifier seulement que le front ne casse pas sur un champ inconnu.

---

## 11. Liste de contrôle

**C1**

- [ ] Migration `order_fees` `.up` / `.down` (table seule).
- [ ] `models.OrderFee`, `OrderFeeTVARateSQL`, `SnapshotKindFee`.
- [ ] `insertOrderFee` (types autres que `delivery`, taux figé obligatoire).
- [ ] `OrderClosurePayload.Fees` (`omitempty`, hors `delivery`), dans `loadOrderClosure` **et** `loadDayOrderClosures` ; `HashVersion` inchangé.
- [ ] Ticket : livraison inchangée, plus une ligne par frais d'un autre type.
- [ ] Facture PDF, contrôle de cohérence, rapport de caisse, export comptable, rapports, analyses : `delivery_fees` plus les lignes autres que `delivery`.
- [ ] DTO API : `fees`.
- [ ] Archive : `frais.csv` facultatif, `verify.go`, `notice.go`.
- [ ] Tolérance à la table absente.
- [ ] Fronts (§10), avant la mise en service du lot D.
- [ ] Tests §8 de C1.
- [ ] `docs/decisions.md` : une entrée datée du jour du code.

**C2**

- [ ] Compter les `delivery_fees < 0` en production avant d'écrire la migration (staging : 0 au 2026-12-11).
- [ ] Migration `order_fees_backfill` `.up` / `.down`, rétro-remplissage idempotent.
- [ ] `writeOrderFees`, branché sur l'insertion et la mise à jour ; copie `delivery_fees` dans la même transaction.
- [ ] `freezeOrderVAT` fige les lignes `delivery`.
- [ ] `applyDeliveryRules` : HT/TVA des frais de livraison au taux de la catégorie -1 (Q1) ; test 9.
- [ ] Ticket : une ligne par frais, livraison comprise.
- [ ] Lecteurs d'argent sur `order_fees` seul ; Checkout Stripe.
- [ ] `cmd/backfill_order_fees` (`--check`, `--apply`, `--merchant`).
- [ ] Tests §8, dont la comparaison avant/après au centime.
- [ ] `docs/decisions.md` : une entrée datée du jour du code.
- [ ] Après déploiement : `--apply`, `--check` à 0, `cmd/verify_fiscal --all`.
