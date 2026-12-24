# Promotions par canal de vente

Une promotion peut être limitée à certains canaux : **caisse (POS)**, **borne (KIOSK)**, **ScanNOrder (SNO)**. Par défaut — et pour toutes les promotions existantes — elle s'applique partout.

Statut : codé le 2026-12-20, **staging uniquement**. Migration 247 à appliquer avant l'API.

## Règle

| `discount_channels` | Effet |
|---|---|
| `NULL` ou vide | tous les canaux (comportement historique) |
| `POS KIOSK SNO` (jetons séparés par des espaces, comme `discount_order_type`) | uniquement les canaux cités |

Sélectionner les trois canaux, ou aucun, revient à « tous » : l'API stocke alors `NULL`. Un canal inconnu est refusé (HTTP 400, `invalid_channels`).

Le canal s'ajoute aux autres conditions (mode de commande, dates, créneaux, code, minimum) : une promotion s'applique si **toutes** sont remplies.

## D'où vient le canal

Du **point d'entrée du pricing**, jamais d'une valeur envoyée par le client : `PricingRequest.Channel` est `json:"-"`, un corps `{"channel": "KIOSK"}` est ignoré (test `TestPricingRequest_ChannelIsNeverReadFromJSON`).

| Canal | Route | Où il est posé |
|---|---|---|
| Caisse | `POST /orders/pricing` | `OrdersService.GetPricing` (`orders/service.go`) |
| Borne | `POST /kiosk/pricing`, `POST /kiosk/orders` | `kiosk.Service.ComputePricing` et `kiosk.Service.CreateOrder` |
| ScanNOrder | `POST /{slug}/pricing`, création de commande | `scannorder.Service.GetPricingSNO` (appelé aussi par `CreateOrderSNO`) |

Les trois convergent vers `OrdersService.ComputePricing` → `applyDiscounts`, qui ignore la promotion si `models.ChannelListHasChannel(d.DiscountChannels, req.Channel)` est faux. Un appelant qui ne pose pas de canal (`""`) n'est jamais filtré.

## Ce qui est filtré

- **Le calcul** (`applyDiscounts`) : une promotion exclue d'un canal n'est ni appliquée, ni « consommée » (elle ne bloque pas une promotion non cumulable suivante).
- **Les listes affichées** : `kiosk.Repository.GetDiscounts` (borne) et `scannorder.Repository.GetDiscounts` (ScanNOrder, y compris le hub franchise). Filtre SQL `COALESCE(d.discount_channels, '') = '' OR d.discount_channels LIKE '%KIOSK%'` (resp. `%SNO%`). Sans lui, la borne afficherait une promotion que le pricing n'applique pas.
- **La caisse n'a pas de liste de promotions** : elle reçoit les prix remisés de `POST /orders/pricing` et les renvoie tels quels à la création.

## Décisions

1. **Le canal se déduit de la route, pas d'un champ envoyé.** Un client modifié ne peut pas se donner une promotion réservée à un autre canal via le pricing.
2. **Même forme que `discount_order_type`** (texte, jetons séparés par des espaces, vide = tout) plutôt qu'une table ou trois booléens : même lecture dans les requêtes, même sémantique « vide = tous ». L'API expose en revanche un tableau `channels` (`["POS","KIOSK"]`, `null` = tous).
3. **Pas de recalcul serveur à la création côté caisse** : `PrepareCreateOrder` accepte les prix envoyés par la tablette (recalcul désactivé le 2026-09-19, `docs/decisions.md`). Le filtre du pricing suffit pour une caisse normale ; une caisse modifiée à la main pourrait envoyer un prix remisé de son choix — comme avant ce chantier. Si le recalcul est réactivé, il devra poser `Channel = POS`.
4. **Uber Eats et Deliveroo** n'utilisent pas ce moteur : non concernés.
5. **Migration à appliquer avant l'API** : le pricing lit `discount_channels`. Sans elle, le pricing échoue pour tous les marchands.

## API (module `discounts`)

- `GET /discounts…` : chaque promotion porte `channels` (`null` = tous, sinon `["POS","KIOSK"]`).
- Création : `"channels": ["POS","KIOSK"]` (absent, `null` ou `[]` = tous).
- Mise à jour : clé absente = inchangé ; `[]` ou `null` = tous les canaux.

## Fichiers

- Migration : `migrations/todo/247_discount_channels.{up,down}.sql`
- Types et règles : `internal/models/sales_channel.go`
- Moteur : `internal/modules/orders/discounts_engine.go`, `orders/repository.go` (`GetDiscounts`)
- Listes : `kiosk/repository.go`, `scannorder/repository.go`
- CRUD : `internal/modules/discounts/{models,repository,service,handler,errors}.go`
- Tests : `models/sales_channel_test.go`, `orders/discounts_engine_test.go` (`TestApplyDiscounts_SalesChannel*`), `orders/discounts_channel_test.go` (caisse de bout en bout), `discounts/channels_test.go`, listes borne et ScanNOrder.

## Recette sur staging

Après application de la migration 247 :

1. Une promotion « borne seule » : visible et appliquée sur la borne ; absente du bandeau ScanNOrder et sans effet sur le pricing de la caisse et de ScanNOrder.
2. Une promotion « caisse + ScanNOrder » : appliquée sur ces deux canaux, absente de la liste et du pricing de la borne.
3. Une promotion existante (sans canal) : inchangée sur les trois.
4. Modifier les canaux depuis le back-office, puis les remettre à « tous » : la colonne repasse à `NULL`.

Non couvert par un test automatique : la pose du canal par la borne et par ScanNOrder (les services reçoivent le `OrdersService` concret, sans point d'injection) — à vérifier par les points 1 et 2. Les tests d'intégration Postgres (`-tags postgres_integration`) lisent la nouvelle colonne : à relancer sur la base de dev une fois la migration appliquée.
