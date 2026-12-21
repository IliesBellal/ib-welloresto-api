# Facturation des SMS aux établissements

Mis en place le 2026-12-21. La consommation SMS d'un établissement est ajoutée à sa facture d'abonnement Stripe et prélevée avec elle. Le comptage est décrit dans [sms-comptage-segments.md](sms-comptage-segments.md).

## Décisions (Ilies, 2026-12-21)

| Sujet | Décision |
|---|---|
| Prix | `merchant_marketing_settings.sms_unit_price` par segment, **HT** (7 c par défaut), TVA comme l'abonnement |
| Quand | Les SMS du mois M vont sur la première facture d'abonnement émise après la fin de M |
| Sans abonnement facturable | Le mois attend et est facturé dès que l'abonnement l'est |
| Départ | SMS de **janvier 2027** (`smsbilling.StartMonth`). Les mois d'avant ne sont jamais facturés |
| Exclu | Établissement **2** (test), jamais facturé (`excludedMerchants`) |
| Libellé | « SMS décembre 2026 », sans détail |

## Fonctionnement

La tâche `RunSMSBilling` (toutes les heures, verrou `sms-billing:invoice-items-task`, `internal/tasks/sms_billing.go`) appelle `smsbilling.Service.Run` :

1. Elle lit les mois de `merchant_sms_monthly` terminés depuis plus d'une heure (UTC), à partir de janvier 2027, de coût non nul et absents de `merchant_sms_invoice_items`.
2. Elle facture un mois si l'établissement a un abonnement Stripe **mensuel**, au statut `active` ou `past_due`, et un client Stripe (`platform_billing_customers`). Sinon le mois attend : essai sans prélèvement, `setup`, `suspended`, annuel, aucun abonnement Stripe.
3. Elle crée chez Stripe une ligne en attente (`InvoiceItem`) d'un montant égal à `total_cost`, rattachée à **l'abonnement** de l'établissement. Stripe la reprend dans la prochaine facture de cet abonnement, à sa date de renouvellement, même quand le client Stripe est partagé entre plusieurs établissements.
4. Elle note la ligne dans `merchant_sms_invoice_items` (montant et segments figés, id `ii_…`).

La ligne ne porte aucun réglage de TVA propre : elle suit ceux de la facture d'abonnement, configurés chez Stripe (le code n'en pose aucun).

Metadata de la ligne : `billing_key` (`sms-<merchant>-<AAAA-MM>`), `merchant_id`, `code=sms`, `month`, `segments`.

### Jamais deux fois

- La clé primaire `(merchant_id, month)` de `merchant_sms_invoice_items` empêche de facturer deux fois le même mois.
- Si la ligne a été créée chez Stripe mais que la base n'a pas pu la noter, le passage suivant la retrouve par `billing_key` et la note sans en créer une autre. En plus, la clé d'idempotence Stripe couvre les 24 premières heures.
- Une erreur (Stripe ou base) sur un mois est journalisée en `error` et retentée au passage suivant. Les autres mois continuent.

L'impayé suit le circuit de l'abonnement : la facture qui porte les SMS passe par le même prélèvement SEPA et, en cas d'échec, par la même cascade de relances (dunning).

## Déploiement

1. Jouer `migrations/todo/252_merchant_sms_segments.up.sql` puis `253_merchant_sms_invoice_items.up.sql`. Elles sont rejouables, à appliquer avant l'API.
2. Déployer l'API. Sans les migrations, `RunSMSBilling` ne facture rien et le signale (warning à chaque passage).

Le premier passage qui facture aura lieu le **1er février 2027 vers 1 h UTC**, pour les SMS de janvier.

## Vérifier

```bash
# Aperçu (rien n'est écrit) : ce que la tâche facturerait maintenant
POSTGRES_URL=... go run ./cmd/sms_billing

# Essai sur staging avec la clé Stripe de test : facturer un mois passé
POSTGRES_URL=... STRIPE_API_KEY=sk_test_... go run ./cmd/sms_billing --from=2026-11 --apply
```

`--from` antérieur à janvier 2027 est refusé avec une clé Stripe de production.

## Limites connues

- Si l'abonnement Stripe est annulé alors qu'une ligne SMS est en attente, la ligne reste en attente chez Stripe. Il faut la facturer ou la supprimer à la main.
- L'abonnement annuel n'a pas de chemin Stripe (`ErrAnnualStripeSubscriptionNotSupported`) : ses SMS attendent.
