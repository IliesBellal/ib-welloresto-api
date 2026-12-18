# Clients Uber Eats : reconnaître un client qui recommande

Décidé le 2026-12-16. Statut : **codé, testé sur staging, rien n'est encore appliqué en production.**

## 1. Le problème

Uber Eats anonymise ses clients : prénom + initiale du nom, numéro temporaire (avec un code pour l'appeler). Le webhook lit pourtant un identifiant stable du convive (`eater.id`, `internal/webhook/ubereats/service/customer_mapper.go` → `BrandCustomerID`), mais :

- `upsertCustomer` (`order_life_cycle/repository.go`) ne le recopiait pas ;
- `UpdateOrCreateCustomer` n'avait aucune recherche : sans `customer_id`, c'est toujours un INSERT ;
- la colonne `customer.customer_brand_id` existe mais n'était dans aucune liste d'écriture.

Résultat : **chaque commande Uber Eats créait une nouvelle fiche client** (et chaque mise à jour de commande aussi). Aucun historique, aucune statistique ni fidélité par client possible.

**Mesure (prod, 2026-12-16, journal d'appels sortants)** : sur 485 commandes lues, 409 `eater.id` distincts, dont **53 reviennent** (13 %). L'identifiant est donc stable d'une commande à l'autre pour une même personne.

## 2. Ce qui change

| Élément | Changement |
|---|---|
| `models.Customer` | champ `CustomerBrandID` |
| `customers/repository.go` | `customer_brand_id` écrit (création et mise à jour) ; `FindCustomerIDByBrandID(merchant, brand, id)` : fiche **active** du même établissement, la plus ancienne |
| `order_life_cycle/repository.go` | `upsertCustomer` transmet l'identifiant et, sans `customer_id`, retrouve la fiche (`findExistingBrandCustomer`) puis la met à jour au lieu d'en créer une |
| `migrations/todo/245_customer_brand_id_index.up.sql` | index partiel de recherche, **non unique**, purement un gain de vitesse |
| `cmd/backfill_uber_eater_ids` | remplit `customer_brand_id` sur les fiches existantes |
| `cmd/merge_duplicate_customers --by=brand-id` | fusionne les fiches d'un même convive |

Règles :

- Un client n'est **jamais** partagé entre deux établissements (recherche bornée au `merchant_id`).
- Une fiche désactivée (fusionnée, supprimée) n'est jamais réutilisée.
- Une erreur de recherche ne fait jamais perdre la commande : elle est journalisée et une fiche est créée, comme avant (la fusion rattrape ensuite). Même principe que l'enregistrement du client d'une commande de plateforme (`marketplace_import_degraded`).
- Sans `eater.id` dans le payload, comportement inchangé : une fiche par commande.
- Les coordonnées de la fiche (nom, numéro temporaire et son code, adresse) sont mises à jour à chaque commande : le numéro temporaire d'Uber expire, c'est celui de la dernière commande qui compte.
- **Pas d'index unique**, volontairement : une commande payée ne doit jamais échouer sur un doublon, et deux commandes simultanées du même convive (course rarissime) se rattrapent à la prochaine fusion.
- Deliveroo n'est pas traité : son payload n'a pas d'identifiant de client exploitable dans notre mapper.

## 3. Rattrapage des données existantes

Source des anciens `eater.id` : le journal d'appels sortants (`api_request_logs`) conserve la réponse d'Uber à chaque lecture de commande. L'outil rattache chaque commande journalisée à notre commande (`orders.brand_order_id` = id de commande Uber), donc à sa fiche client, qui reçoit l'`eater.id`.

**Limite** : une commande plus ancienne que la rétention du journal n'a plus de trace de son `eater.id` → sa fiche reste sans identifiant et ne peut pas être fusionnée (on ne rapproche jamais sur le seul prénom + initiale : trop de faux positifs). Le rapport de l'outil chiffre ces fiches.

`customer_brand_id` « vide » existe sous deux formes en base, `NULL` et chaîne vide : les deux sont traitées comme vides. Une valeur déjà renseignée n'est jamais écrasée (staging en contient 2164, des UUID de 36 caractères d'origine inconnue ; le rapport les compte).

### Déroulé en production (chaque étape se vérifie avant la suivante)

Tous les outils sont en **dry-run par défaut** (tout est écrit dans une transaction annulée) : relancer avec `--apply` fait exactement ce que le rapport a annoncé.

1. Appliquer la migration `245` (optionnelle : sans elle, tout fonctionne, la recherche est juste moins rapide).
2. Déployer l'API : à partir de là les nouvelles commandes écrivent l'identifiant et réutilisent les fiches.
3. Rattrapage des identifiants :
   ```
   POSTGRES_URL="postgres://…" go run ./cmd/backfill_uber_eater_ids            # rapport
   POSTGRES_URL="postgres://…" go run ./cmd/backfill_uber_eater_ids --apply
   ```
   Le rapport annonce aussi combien de groupes de doublons la fusion va trouver.
4. Fusion des doublons :
   ```
   POSTGRES_URL="postgres://…" go run ./cmd/merge_duplicate_customers --by=brand-id            # rapport
   POSTGRES_URL="postgres://…" go run ./cmd/merge_duplicate_customers --by=brand-id --merchant=<id>  # un établissement d'abord
   POSTGRES_URL="postgres://…" go run ./cmd/merge_duplicate_customers --by=brand-id --apply
   ```
   Idempotent : les fiches absorbées sont désactivées (`enabled = false`, jamais supprimées), un second passage ne trouve rien.

### Ce que fait la fusion (`--by=brand-id`)

Réutilise tout le mécanisme de la fusion par téléphone : la plus ancienne fiche est conservée, les commandes, réservations et autres références sont rattachées à elle, les compteurs (commandes, total dépensé, dernière commande) sont **recalculés depuis les vraies commandes**. En plus, pour une fiche de plateforme, la fiche conservée reprend les coordonnées de la **plus récente** (numéro temporaire + code, adresse, nom) : c'est la seule dont le numéro fonctionne encore.

## 4. Fidélité : ce qui est vrai aujourd'hui

- Les **statistiques** client (nombre de commandes, total dépensé, dernière commande) comptent déjà les commandes Uber Eats (« cross-canal », PROMPT 26). Elles étaient simplement éparpillées sur autant de fiches que de commandes : la fusion les remet sur une seule fiche, et le rattrapage les rend justes rétroactivement.
- Les **programmes de fidélité** (paliers, récompenses) restent limités à `WELLO_RESTO` (`UpdateLoyaltyFromOrder`, `customers/repository.go`), et la fusion les recalcule sous cette même règle. **Aucun changement ici** : voir la question en suspens ci-dessous.

### Question en suspens : faire compter Uber Eats dans les programmes de fidélité ?

À décider avant tout code, car cela crée de l'argent (réductions) rétroactivement :

- une récompense ne peut pas être utilisée sur une commande Uber Eats (le prix vient de la plateforme) ;
- elle ne peut être utilisée qu'en direct (ScanNOrder, identification par téléphone), or un client Uber n'a qu'un numéro temporaire, pas de numéro réel ;
- les messages de fidélité ne partent qu'aux clients ayant consenti (`advertising_consent`), ce qui n'est jamais le cas d'un client Uber.

Un client Uber ne pourrait donc cumuler des points que pour rien, tant qu'on ne sait pas le rattacher à un numéro réel.
