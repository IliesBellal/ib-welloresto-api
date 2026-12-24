# Comptage des SMS des établissements au segment

Mis en place le 2026-12-21. Préalable à la facturation des SMS sur la facture Stripe des établissements ([sms-facturation.md](sms-facturation.md)).

## Ce qui est compté

Tout SMS envoyé **pour le compte d'un établissement** passe par `internal/modules/merchantsms` : suivi de livraison, réservations, liste d'attente, planning, confirmation ScanNOrder, fidélité, relances d'ardoise. Seul un SMS accepté par Brevo est compté.

Ne sont pas comptés : les SMS propres à Wello Resto (code de connexion, relances d'impayés de l'abonnement) et la copie de contrôle (`brevo_sms/copy.go`).

## Au segment

Un SMS long est découpé en plusieurs segments, et Brevo facture chaque segment :

| Encodage | 1 segment | Au-delà, par segment |
|---|---|---|
| GSM 7 bits | 160 caractères | 153 |
| Unicode (dès un caractère hors GSM : `ê`, `’`, `«`, emoji…) | 70 | 67 |

Les caractères de la table d'extension GSM (`€ [ ] { } ^ ~ | \`) comptent double.

Le nombre de segments vient du `smsCount` de la réponse Brevo (`brevo_sms.postSMS` → `sms.SendResult.Segments`). S'il manque, il est estimé sur le texte envoyé (`sms.Segments`, même règle que ci-dessus).

## Table `merchant_sms_monthly`

Une ligne par établissement et par mois (UTC) :

| Colonne | Contenu |
|---|---|
| `sms_count` | nombre de messages |
| `segment_count` | nombre de segments facturés par Brevo (migration 252) |
| `total_cost` | segments × `merchant_marketing_settings.sms_unit_price`, en centimes (7 c par défaut) |

Les mois antérieurs à la migration 252 ont été comptés au message : la migration y met `segment_count = sms_count`.

## Déploiement

Jouer `migrations/todo/252_merchant_sms_segments.up.sql` **avant** l'API (rejouable). Sans elle, l'API compte quand même : messages et coût au segment, sans `segment_count` (repli dans `RecordSMSCost`).

## Expéditeur

Expéditeur Wello par défaut : **`WelloResto`** (sans espace), pour tous les SMS (réservations, planning, relances d'impayés, confirmation ScanNOrder, établissement sans nom d'expéditeur valable). Le nom d'expéditeur propre à l'établissement (`sms_sender_name`, 11 caractères max) reste prioritaire.
