# SMS de livraison (2026-12-04)

SMS envoyé au client quand le livreur part vers lui, avec le lien de suivi.
Réglé dans le back-office : Établissement › Livraison › « SMS de livraison ».

## Quand le SMS part

Toutes ces conditions à la fois :

- livraison premium (`user.DeliveryEnabled`, vérifié dans `delivery_sessions`) ;
- `merchant_marketing_settings.sms_enabled` : interrupteur général des SMS ;
- `delivery_sms_enabled` : interrupteur de ce SMS seul (migration 234, **faux par
  défaut**) ;
- un QR code ScanNOrder actif et un téléphone valide.

Texte vide : texte par défaut (`defaultTrackingTemplate`).

## Réglage

`GET /pos/settings/delivery_sms` : tout compte connecté.
`PUT /pos/settings/delivery_sms` : `settings.manage` et livraison premium
(sinon 403).

| Champ | Rôle |
|---|---|
| `enabled` | interrupteur de ce SMS, **seul champ modifiable** |
| `template` | texte du SMS, en lecture seule |
| `sender_name` | expéditeur qui partira vraiment (« Wello Resto » si le nom enregistré est vide ou dépasse 11 caractères), en lecture seule |
| `premium`, `sms_available`, `sms_unit_price` | en lecture seule : livraison premium, `sms_enabled`, prix d'un SMS en centimes |

Un texte ou un expéditeur envoyé au `PUT` est ignoré.

## Décisions

- **Éteint par défaut** (décision d'Ilies, 2026-12-04) : chaque SMS est facturé.
  La migration l'éteint donc aussi pour les établissements qui l'envoyaient déjà ;
  ils doivent l'activer dans le back-office.
- **Facturation annoncée** dans le back-office : prix affiché dans la carte, et
  confirmation avec le prix au moment d'activer.
- **Interrupteur à part** : éteindre ce SMS ne coupe ni la fidélité ni les
  relances d'ardoise. `sms_enabled` n'est pas modifiable ici.
- **Texte et expéditeur non modifiables pour l'instant** (décision d'Ilies,
  2026-12-04). Le back-office les montre avec un aperçu façon iPhone ; pour
  changer l'expéditeur, l'établissement contacte le support. Le nom
  d'expéditeur sert aussi à la fidélité et aux relances d'ardoise.
- **Sans livraison premium** (demande d'Ilies) : champs visibles, bloqués, renvoi
  vers la page d'abonnement.
- Établissement sans ligne de réglages : affiché éteint ; la ligne est créée au
  premier enregistrement, avec `sms_enabled` vrai (défaut de la colonne).

## Mise en production

Migration 234, puis API, puis back-office. Code :
`internal/modules/merchantsms/delivery_sms.go`.
