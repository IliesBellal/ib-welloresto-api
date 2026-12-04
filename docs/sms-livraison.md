# SMS de livraison (2026-12-04)

SMS envoyé au client quand le livreur part vers lui, avec le lien de suivi.
Réglé dans le back-office : Établissement › Livraison › « SMS de livraison ».

## Quand le SMS part

Toutes ces conditions à la fois :

- livraison premium (`user.DeliveryEnabled`, vérifié dans `delivery_sessions`) ;
- `merchant_marketing_settings.sms_enabled` : interrupteur général des SMS ;
- `delivery_sms_enabled` : interrupteur de ce SMS seul (migration 234, vrai par
  défaut, donc rien ne change pour l'existant) ;
- un QR code ScanNOrder actif et un téléphone valide.

Texte vide : texte par défaut (`defaultTrackingTemplate`).

## Réglage

`GET /pos/settings/delivery_sms` : tout compte connecté.
`PUT /pos/settings/delivery_sms` : `settings.manage` et livraison premium
(sinon 403).

| Champ | Règle |
|---|---|
| `enabled` | interrupteur de ce SMS |
| `template` | 160 caractères au plus, `{tracking_url}` obligatoire, `{order_id}` (numéro de retrait) facultatif, aucun autre marqueur |
| `sender_name` | vide (« Wello Resto ») ou 11 caractères au plus, lettres sans accent, chiffres, espaces, au moins une lettre |
| `premium`, `sms_available` | en lecture seule : livraison premium, `sms_enabled` |

SMS éteint : le texte n'est pas contrôlé, pour qu'un ancien texte incorrect
n'empêche jamais d'éteindre.

## Décisions

- **Interrupteur à part** : éteindre ce SMS ne coupe ni la fidélité ni les
  relances d'ardoise. `sms_enabled` n'est pas modifiable ici.
- **Nom d'expéditeur partagé** avec la fidélité et les relances d'ardoise ; la
  carte le dit.
- **Sans livraison premium** (demande d'Ilies) : champs visibles, bloqués, renvoi
  vers la page d'abonnement.
- Établissement sans ligne de réglages : affiché éteint ; la ligne est créée au
  premier enregistrement, avec `sms_enabled` vrai (défaut de la colonne).

## Mise en production

Migration 234, puis API, puis back-office. Code :
`internal/modules/merchantsms/delivery_sms.go`.
