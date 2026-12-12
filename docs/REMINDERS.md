# Reminders

Liste d'infos et d'actions à ne pas oublier. **À vérifier environ une fois par semaine** : au début d'une session, si `Dernière vérification` date de plus de 7 jours, relire cette liste, signaler à Ilies ce qui est échu ou proche (≤ 14 jours), puis mettre à jour la date.

Dernière vérification : **2026-12-11**

## À venir

| Échéance | Sujet | Action |
|---|---|---|
| **2027-01-15** | Copie des mails (bcc `iliesbellal@gmail.com`) et des SMS (second SMS vers `+33609217928`) | La retirer : étapes dans [copie-mails-sms.md](copie-mails-sms.md) (`copy.go` des packages `brevo_mailer` et `brevo_sms`). Pas de variable d'environnement : retrait par le code. Prolongée le 2026-12-11 (d'abord prévue le 2026-12-15). |
| avant la recette du lot D (site de réservation) | Clé publique Stripe du site de réservation | Poser `VITE_STRIPE_PUBLISHABLE_KEY` (clé publique de test de la plateforme, `pk_test_…`) sur le déploiement staging de `luxury-table-booking`, puis la clé `pk_live_…` en production. Sans elle, le formulaire de carte de l'empreinte ne s'affiche pas ([reservation-empreinte.md](reservation-empreinte.md) §17.4). Demandé le 2026-12-12. |
| fin décembre 2026 | Revue de l'upsell | Les points différés sont dans [UPSELL_COMPLETION.md](UPSELL_COMPLETION.md), section « Reporté ». |

## Infos à connaître

- La copie des mails (bcc) et des SMS (second SMS, consomme du volume Brevo) est **active** depuis le 2026-10-27, OTP et réinitialisations de mot de passe compris.

## Terminé

*(déplacer ici les lignes traitées, avec la date)*
