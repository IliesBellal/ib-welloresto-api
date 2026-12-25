# Widget de réservation pour le site du restaurant (lot F)

| | |
|---|---|
| **Objet** | Un widget à coller sur le site du restaurant, qui fonctionne comme celui de Zenchef : bouton flottant, fenêtre de réservation, ouverture depuis n'importe quel bouton du site, affichage dans une page. Réglages dans le back-office, mesure d'audience dans la page Analyse, démonstration sur le site vitrine |
| **Statut** | Plan final du 2026-12-11. Décisions d'Ilies du 2026-12-11 (D17 de la vue d'ensemble, W1 à W8 ci-dessous). **Codé le 2026-12-14 sur `staging`** : API (§13, W9 à W17), site de réservation et script (§14, W18 à W22), back-office (§15, W23 à W25), vitrine (§16, W26) ; migrations 243 et 244 à appliquer ; recette de bout en bout à faire |
| **Vue d'ensemble** | [`cadrage-reservation-niveau-zenchef.md`](../cadrage-reservation-niveau-zenchef.md) (lot F) |
| **Dépôts touchés** | `luxury-table-booking` (site de réservation, `rsv.welloresto.fr` : script du widget et mode intégré), `ib-welloresto-api`, `wello-back-office`, `wello-resto-vitrine` |
| **Prérequis** | Lot A (robustesse). Lot D pour l'étape « carte bancaire » dans le widget (§5). Tout part en production avec le reste du plan (D16) |

---

## 0. Comment lire cette fiche

- Écrite pour être codée par une autre session. Chemins du 2026-12-11.
- Référence fonctionnelle : le widget Zenchef, tel que le décrit son extension WordPress (sources en fin de fiche). On reproduit **les comportements**, avec **nos propres noms** (`data-wr-…`, `WelloResto.open()`), notre code et notre marque : rien n'est repris de Zenchef.
- Le site de réservation est une application Vite + React (`luxury-table-booking`, routes `/restaurant/:slug`, `/restaurant/:slug/booking/:bookingNumber`, `/restaurant/:slug/attente/:token`), qui appelle `/rsv/{slug}/…` de l'API. Il est servi par `rsv.welloresto.fr` (production) et `rsv-staging.onrender.com` (staging), déjà autorisés par le CORS de l'API.

---

## 1. Décisions

| # | Décision |
|---|---|
| W1 | **Comportements de Zenchef** : un script sur le site du restaurant affiche un **bouton flottant** qui ouvre une **fenêtre** contenant le parcours de réservation ; tout élément portant `data-wr-action="open"`, ou un lien `#wr-reservation`, l'ouvre aussi ; une API JavaScript `WelloResto.open()`, `.close()`, `.toggle()` ; un **mode « dans la page »** (formulaire affiché dans un emplacement du site) ; ouverture automatique après un délai ; position, couleur, texte du bouton, bouton masquable, langue. |
| W2 | **Le parcours affiché est le site de réservation lui-même**, en mode intégré (`?embed=1`), dans une `iframe` servie par `rsv.welloresto.fr`. Un seul parcours à maintenir ; aucun appel à l'API depuis le site du restaurant, sauf la configuration et la mesure d'audience (§3.4). |
| W3 | **Réglages dans le back-office**, Réservations › Widget, stockés chez nous : changer la couleur ou le texte ne demande pas de recoller le code. Page soignée « à la Stripe » : aperçu en direct, code à copier en un clic, instructions par plateforme. Les attributs du code collé l'emportent sur les réglages. |
| W4 | **Langues** : français seul au lancement, mais **code prêt** pour en ajouter : tous les textes du site de réservation et du widget dans un catalogue par langue, dates et montants mis en forme selon la langue, attribut `data-lang`. Les e-mails et SMS ne changent pas dans ce lot. |
| W5 | **Mesure d'audience dans la page Analyse du back-office** (nouvel onglet « Réservation »), anonyme comme celle de ScanNOrder et des bornes (`docs/mesure-audience.md`, D17 et D22) : ni cookie, ni identifiant persistant, ni traceur tiers, **rien d'écrit sur le site du restaurant**. |
| W6 | **Démonstration sur le site vitrine** (page Réservation), branchée sur l'**établissement 2** en production. |
| W7 | **Pas d'extension WordPress** : le code se colle tel quel (WordPress, Wix, Squarespace, Webflow, site sur mesure) ; la page du back-office explique comment, plateforme par plateforme. |
| W8 | **La carte de l'empreinte se saisit dans la page** (Stripe Embedded Checkout, `ui_mode=embedded`) : la page de paiement hébergée par Stripe ne peut pas s'afficher dans une `iframe`. Même parcours sur le site de réservation et dans le widget ; remplace la redirection de la fiche D (§5). |

Les réservations venues du widget ont `bookings.source = 'widget'` (colonne existante, `varchar(16)` ; le site de réservation écrit déjà `'web'`, le personnel `'staff'`).

---

## 2. Code à coller

```html
<script src="https://rsv.welloresto.fr/widget/v1.js" data-restaurant="le-bistrot" async></script>
```

C'est tout. Le bouton flottant apparaît, avec la couleur et le texte réglés dans le back-office.

Attributs facultatifs (ils l'emportent sur les réglages du back-office) :

| Attribut | Valeurs | Effet |
|---|---|---|
| `data-restaurant` | identifiant public (`slug`) | **Obligatoire.** L'établissement. |
| `data-lang` | `fr` (seule langue au lancement) | Langue du bouton et du parcours. Langue inconnue → `fr`. |
| `data-color` | `#RRGGBB` | Couleur du bouton et du parcours. |
| `data-position` | `bottom-right`, `bottom-left` | Position du bouton flottant. |
| `data-button-text` | texte, 40 caractères au plus | Texte du bouton. |
| `data-hide-button` | `true` | Pas de bouton flottant : ouverture par les boutons du site seulement. |
| `data-auto-open` | secondes (`0` = jamais) | Ouverture automatique après ce délai, une fois par onglet. |
| `data-source` | texte court (`site`, `instagram`…) | Source enregistrée par la mesure d'audience (§7). |

Ouvrir le widget depuis le site du restaurant :

```html
<button data-wr-action="open">Réserver une table</button>
<a href="#wr-reservation">Réserver</a>
<script>WelloResto.open();</script>
```

Afficher le parcours **dans la page** (sans fenêtre) :

```html
<div data-wr-booking-inline></div>
<script src="https://rsv.welloresto.fr/widget/v1.js" data-restaurant="le-bistrot" async></script>
```

Le code est le même en staging avec `https://rsv-staging.onrender.com/widget/v1.js`.

---

## 3. Le script `widget/v1.js` (dépôt `luxury-table-booking`)

### 3.1 Construction

- Second point d'entrée Vite, en mode bibliothèque : `src/widget/loader.ts` → `dist/widget/v1.js` (format IIFE). **TypeScript sans React ni dépendance**, objectif moins de 15 Ko compressé.
- Chemin versionné (`/widget/v1.js`) : un changement incompatible donnera `v2.js`, et `v1.js` restera servi.
- L'origine du site de réservation et l'adresse de l'API sont lues **dans l'adresse du script lui-même** (`document.currentScript.src`) et dans les variables de construction : le même code marche en staging et en production.

### 3.2 Comportement

1. **Une seule instance par page** : un second script est ignoré (avertissement dans la console).
2. Lecture des attributs, puis `GET {API}/rsv/{slug}/widget-config` (§6.2). Réponse `enabled: false`, établissement inconnu ou module Réservation inactif → **rien n'est affiché** (avertissement dans la console).
3. Configuration illisible ou API injoignable → bouton affiché avec les valeurs par défaut : le site du restaurant propose toujours la réservation ; le parcours affichera sa propre erreur.
4. **Bouton flottant** dans un *Shadow DOM* : les styles du site ne le cassent pas, et les nôtres ne touchent pas au site. Accessible : `<button>`, libellé, contraste suffisant (texte blanc ou noir selon la couleur), focus visible.
5. **Ouverture** (bouton, `data-wr-action="open"`, lien `#wr-reservation`, `WelloResto.open()`, ouverture automatique) : panneau ancré près du bouton, ou feuille venant du bas sur téléphone (§17), contenant l'`iframe` `https://rsv.welloresto.fr/restaurant/{slug}?embed=1&lang=…&visit=…&src=…&host=…`. L'`iframe` n'est créée qu'à la **première ouverture** ; au survol du bouton, une connexion préalable (`preconnect`) accélère le chargement.
6. **Fermeture** : bouton « Fermer » **dans la fenêtre du script** (il marche même si le parcours n'a pas chargé), touche Échap, clic sur le voile. `role="dialog"`, `aria-modal`, focus piégé dans la fenêtre puis rendu au bouton d'origine, défilement de la page bloqué pendant l'ouverture, animation coupée si `prefers-reduced-motion`.
7. **Parcours qui ne charge pas** (bloqueur, politique de sécurité du site) : au bout de 8 s sans message `wr:ready`, la fenêtre propose « Ouvrir la réservation dans un nouvel onglet » (adresse de la page de réservation).
8. **Mode dans la page** : si un élément `[data-wr-booking-inline]` existe, l'`iframe` y est placée directement (pas de bouton ni de fenêtre) ; sa hauteur suit le contenu (message `wr:resize`).
9. **Ne jamais casser le site du restaurant** : tout le script dans un `try/catch`, chargement `async`, aucune variable globale autre que `window.WelloResto`, **aucun cookie ni stockage** écrit sur le site du restaurant.

### 3.3 Messages entre le script et le parcours

`postMessage`, origine **vérifiée des deux côtés** (`event.origin` = origine du site de réservation ; côté parcours, `event.source === window.parent`). Messages du parcours vers le script :

| Message | Données | Effet |
|---|---|---|
| `wr:ready` | — | Parcours chargé (annule le délai de 8 s). |
| `wr:resize` | `height` | Hauteur du contenu : celle de l'`iframe` (mode dans la page) ou de la fenêtre (§17). |
| `wr:close` | — | Le parcours demande la fermeture (par exemple après « Terminer »). |
| `wr:booking_confirmed` | `party_size`, `date` (jour), `status` | Réservation enregistrée. **Aucune donnée personnelle.** |

Sur `wr:booking_confirmed`, le script émet sur la page du restaurant un événement `welloresto:booking-confirmed` (`CustomEvent`, mêmes données) et, si `window.dataLayer` existe, y pousse `{event: "welloresto_booking_confirmed", party_size}` : le restaurant qui a son propre Google Tag Manager peut compter ses réservations sans que nous chargions le moindre traceur.

### 3.4 Appels à l'API depuis le site du restaurant

Seuls deux appels partent du site du restaurant, sans cookie ni authentification : `GET /rsv/{slug}/widget-config` et `POST /rsv/events` (§7.2). Ces deux routes répondent `Access-Control-Allow-Origin: *` (sans `Allow-Credentials`) : à ajouter dans `internal/middleware/cors.go` **pour ces deux routes seulement**, la liste blanche du reste ne change pas. Tous les autres appels partent de l'`iframe`, donc de `rsv.welloresto.fr`, déjà autorisé.

---

## 4. Le site de réservation en mode intégré (`?embed=1`)

Fichiers : `src/App.tsx`, `src/pages/Index.tsx`, `src/pages/Reservation.tsx`, `src/components/RestaurantHeader.tsx`, `src/lib/api.ts`, `src/lib/storage.ts`, nouveau `src/lib/embed.ts`.

- `src/lib/embed.ts` lit une fois `embed`, `lang`, `visit`, `src`, `host` dans l'adresse et les garde pour la session de l'onglet (en mémoire, et dans l'adresse lors des navigations internes).
- **Mise en page compacte** : en-tête réduit (nom du restaurant, sans grande image), marges réduites, pas de pied de page. La fermeture est assurée par le script (§3.2) ; à la fin du parcours, un bouton « Terminer » envoie `wr:close`.
- **Liens qui sortent du parcours** (page de la réservation, conditions) : `target="_blank"`. L'écran de confirmation garde le récapitulatif dans le widget et propose « Voir ma réservation » dans un nouvel onglet.
- **Création** : `createBooking` envoie `channel: "widget"` en mode intégré, `"web"` sinon, plus `visit_source` et `host` (§7.3). L'API écrit `bookings.source = 'widget'` pour `channel = "widget"`, `'web'` pour toute autre valeur.
- **Stockage** : `src/lib/storage.ts` protège déjà `localStorage` par `try/catch` ; dans une `iframe` sur un autre site, le navigateur peut le cloisonner ou le refuser : le parcours doit fonctionner sans (vérifier chaque lecture).
- **Couleur** : `data-color` (transmis par le script dans l'adresse) l'emporte sur `design.primary_color` de l'établissement (`src/lib/branding.ts`).
- **Mise en cadre autorisée** : le site de réservation ne doit envoyer ni `X-Frame-Options` ni `frame-ancestors` restrictif (vérifier la configuration de l'hébergement Render). Toutes ses pages deviennent intégrables : l'annulation d'une réservation garde sa fenêtre de confirmation, ce qui suffit contre une page piège.

---

## 5. Carte de l'empreinte dans la page (W8, modifie la fiche D §5)

- L'API crée la session Checkout avec **`ui_mode=embedded`** (`stripe.CheckoutSessionUIModeEmbedded`, stripe-go v84), `return_url` = `{site}/restaurant/{slug}/booking/{bookingNumber}?guarantee=return&session_id={CHECKOUT_SESSION_ID}` et `redirect_on_completion=if_required`, à la place de `success_url` / `cancel_url`. Tout le reste de la fiche D §5.2 est inchangé (`mode=setup`, compte connecté, métadonnées, texte de politique, `expires_at`).
- Réponses : `client_secret` (et `stripe_account_id`) à la place de `checkout_url`, pour la création comme pour `guarantee/retry`.
- Site : étape « Carte bancaire » dans le parcours ; `loadStripe(VITE_STRIPE_PUBLISHABLE_KEY, { stripeAccount })`, puis `stripe.initEmbeddedCheckout({ fetchClientSecret, onComplete })`, monté dans l'étape. `onComplete` → écran « Validation de votre carte… » et appel de `guarantee-status` (fiche D §5.3). Nouvelle variable de construction du site : **`VITE_STRIPE_PUBLISHABLE_KEY`**, clé publique de la plateforme (de test sur staging).
- **À vérifier en tout premier, en mode test** : la version de l'API Stripe utilisée par stripe-go v84 accepte `mode=setup` avec `ui_mode=embedded` sur un compte connecté (3-D Secure compris). Si ce n'est pas le cas : s'arrêter et le signaler ; le repli est d'ouvrir la page Stripe hébergée dans un **nouvel onglet** (jamais dans le widget).
- Le lien de paiement envoyé après un refus (fiche D §7.3) reste une page Stripe hébergée : il est ouvert depuis un e-mail ou un SMS, hors du widget.

---

## 6. Réglages (back-office)

### 6.1 Données

Migration `booking_widget_settings` (numéro : le suivant libre ; `merchant_id varchar(64)` comme partout) :

```sql
-- up
CREATE TABLE IF NOT EXISTS booking_widget_settings (
    merchant_id        varchar(64)  PRIMARY KEY,
    enabled            boolean      NOT NULL DEFAULT true,
    color              varchar(7)   NULL,      -- #RRGGBB ; NULL = design.primary_color de l'établissement
    button_text        varchar(40)  NULL,      -- NULL = texte par défaut de la langue
    position           varchar(12)  NOT NULL DEFAULT 'bottom-right',
    show_button        boolean      NOT NULL DEFAULT true,
    auto_open_seconds  integer      NOT NULL DEFAULT 0,
    updated_at         timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT chk_bws_position CHECK (position IN ('bottom-right', 'bottom-left')),
    CONSTRAINT chk_bws_color    CHECK (color IS NULL OR color ~ '^#[0-9A-Fa-f]{6}$'),
    CONSTRAINT chk_bws_auto     CHECK (auto_open_seconds BETWEEN 0 AND 120)
);
COMMENT ON TABLE booking_widget_settings IS 'Réglages du widget de réservation à coller sur le site du restaurant (docs/reservation-widget.md). Absence de ligne = valeurs par défaut.';

-- down
DROP TABLE IF EXISTS booking_widget_settings;
```

Le widget est **actif par défaut** dès que le module Réservation l'est : coller le code suffit. Code tolérant à la table absente : valeurs par défaut.

### 6.2 Routes

| Méthode et chemin | Droits | Effet |
|---|---|---|
| `GET /bookings/widget` | `bookings.manage` | Réglages + `slug` + `script_url` + extraits de code prêts à copier |
| `PUT /bookings/widget` | `bookings.manage` | Enregistre (`422` si une valeur est hors des limites ci-dessus) |
| `GET /rsv/{slug}/widget-config` | public, `Access-Control-Allow-Origin: *`, même limite que `open-hours` | `{enabled, color, button_text, position, show_button, auto_open_seconds, languages: ["fr"]}` ; en-tête `Cache-Control: public, max-age=300` |

### 6.3 Page Réservations › Widget (`wello-back-office`)

Nouvelle page `src/pages/reservations/Widget.tsx`, route `/reservations/widget` (même garde que `/reservations/settings` : module `bookings`, droit `bookings.manage`), entrée de menu « Widget » sous Réservations.

- **À gauche, les réglages** : activé, couleur (pastille + champ hexadécimal, « Couleur de l'établissement » par défaut), texte du bouton, position, bouton flottant affiché ou non, ouverture automatique (désactivée / après N secondes).
- **À droite, l'aperçu en direct** : une fausse page de site dans une `iframe` (`https://rsv…/widget/preview.html?restaurant={slug}&color=…`) qui charge le **vrai** script avec les réglages en cours, avant même l'enregistrement.
- **En dessous, le code** : bloc de code à police fixe, bouton « Copier » (retour « Copié »), onglets **HTML · WordPress · Wix · Squarespace · Webflow** avec trois étapes chacun (où coller le code), puis « Ouvrir le widget depuis vos boutons » (`data-wr-action`, lien `#wr-reservation`), « Afficher la réservation dans une page » (mode dans la page) et, replié, « Pour votre prestataire web » (adresses à autoriser si le site a une politique de sécurité : `script-src` et `frame-src` du site de réservation, `connect-src` de l'API).
- Rendu soigné et sobre, sur le modèle des pages d'intégration de Stripe : beaucoup d'air, hiérarchie claire, aucun texte technique hors du bloc replié (règle « pas de texte technique dans l'interface »). Couleurs du design system du back-office, mode sombre compris.

---

## 7. Mesure d'audience (W5)

### 7.1 Principes

Mêmes règles que `docs/mesure-audience.md` : événements anonymes, ni IP, ni cookie, ni identifiant persistant ; conservation 25 mois (`CleanupOldAudienceEvents`). La « visite » est un identifiant tiré au hasard **en mémoire** par le script à chaque chargement de page (jamais stocké sur le site du restaurant), transmis au parcours dans l'adresse. Le site de réservation ouvert directement (hors widget) tire le sien par onglet, comme ScanNOrder (D20). `host` = **nom de domaine seul** de la page qui porte le widget (jamais le chemin ni les paramètres).

### 7.2 Données et collecte

Migration `rsv_audience` (numéro : le suivant libre) :

```sql
-- up
CREATE TABLE IF NOT EXISTS rsv_events (
    id           bigserial    PRIMARY KEY,
    merchant_id  varchar(64)  NOT NULL,
    event_type   varchar(32)  NOT NULL,
    channel      varchar(10)  NOT NULL,   -- web | widget
    visit_id     varchar(36)  NULL,
    source       varchar(32)  NULL,
    host         varchar(255) NULL,
    detail       varchar(32)  NULL,       -- widget_open : button | link | auto | api | inline
    created_at   timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT chk_rsv_events_channel CHECK (channel IN ('web', 'widget')),
    CONSTRAINT chk_rsv_events_type CHECK (event_type IN (
        'widget_load', 'widget_open', 'form_view', 'slots_view', 'slot_selected',
        'details_view', 'guarantee_view'))
);
CREATE INDEX IF NOT EXISTS idx_rsv_events_merchant ON rsv_events (merchant_id, created_at);

CREATE TABLE IF NOT EXISTS rsv_booking_attributions (
    booking_id   integer      PRIMARY KEY,   -- bookings.booking_id
    merchant_id  varchar(64)  NOT NULL,
    channel      varchar(10)  NOT NULL,
    source       varchar(32)  NULL,
    host         varchar(255) NULL,
    created_at   timestamptz  NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_rsv_attr_merchant ON rsv_booking_attributions (merchant_id, created_at);

-- down
DROP TABLE IF EXISTS rsv_booking_attributions;
DROP TABLE IF EXISTS rsv_events;
```

| Événement | Envoyé par | Quand |
|---|---|---|
| `widget_load` | script | Bouton affiché (une fois par chargement de page) |
| `widget_open` | script | Ouverture, `detail` = déclencheur |
| `form_view` | parcours | Étape 1 affichée (canal `web` ou `widget`) |
| `slots_view` | parcours | Créneaux affichés |
| `slot_selected` | parcours | Créneau choisi |
| `details_view` | parcours | Formulaire des coordonnées affiché |
| `guarantee_view` | parcours | Étape « carte bancaire » affichée (lot D) |

- `POST /rsv/events` `{visit_id?, events: [{type, slug, channel, source?, host?, detail?}]}` : 25 événements au plus par lot, 120 lots par minute et par IP, `Access-Control-Allow-Origin: *`, réponse `204`. Établissement inconnu ou événement mal formé ignoré seul ; corps illisible → `400`. Envoi par lots et en tâche de fond côté client (`navigator.sendBeacon` en fin de page) : **un échec de la mesure n'a jamais d'effet sur la réservation**.
- La **réservation** n'est pas un événement envoyé par le navigateur : `POST /rsv/{slug}/booking/create` accepte `channel`, `visit_source` et `host` et écrit `rsv_booking_attributions` dans la même transaction que la réservation (modèle `sno_order_attributions`, sans `visit_id`).
- `CleanupOldAudienceEvents` purge aussi `rsv_events` et `rsv_booking_attributions` après 25 mois.

### 7.3 Onglet « Réservation » de la page Analyse

- `POST /analytics/bookings` `{date_from, date_to, merchant_ids?}`, mêmes droits et même périmètre que `POST /analytics/scannorder` → `{scope, audience_since, totals, funnel, channels, sources, hosts, statuses, daily, by_merchant}` :
  - `totals` : réservations, couverts, taux d'absence (`no_show` ÷ réservations passées), annulations tardives, montant prélevé par les empreintes (lot D) ;
  - `funnel` : `widget_load` → `widget_open` → `form_view` → `slot_selected` → `details_view` → `guarantee_view` → réservations, par canal ;
  - `channels` : réservations et couverts par `bookings.source` (`widget`, `web`, `staff`, autres) ;
  - `sources`, `hosts` : réservations par source et par site d'origine (attributions) ;
  - `statuses` : répartition par statut ; `daily` ; `by_merchant`.
- Back-office : `src/components/analytics/BookingAnalyticsTab.tsx`, onglet `reservation` ajouté à `TABS` de `src/pages/DashboardAnalysis.tsx`, même mise en page que les onglets ScanNOrder et Borne. Affiché si le module Réservation est actif. Avant `audience_since`, l'entonnoir affiche « mesure en place depuis le … ».
- `docs/mesure-audience.md` : nouvelle section « Réservation » (décisions W5, événements, routes).

### 7.4 Confidentialité

- Politique de confidentialité du site vitrine (`wello-resto-vitrine`, `src/pages/confidentialite.astro`, §8) : ajouter la mesure du parcours de réservation et du widget (finalité, aucun cookie, aucun croisement, 25 mois).
- Page Widget du back-office : une phrase simple, « Le widget ne dépose aucun cookie sur votre site », sans conseil juridique.

---

## 8. Langues (W4)

- **Site de réservation** : nouveau dossier `src/i18n/` : `fr.ts` (tous les textes visibles, y compris messages d'erreur et libellés d'accessibilité), `index.ts` (`t(key, params)`, `useLocale()`, `SUPPORTED_LOCALES = ["fr"]`). Langue = `?lang=` (ou `data-lang` transmis par le script), sinon `fr` ; une langue non prise en charge retombe sur `fr`.
- Remplacer les `toLocaleDateString("fr-FR", …)` et les montants formatés à la main par `Intl.DateTimeFormat` / `Intl.NumberFormat` avec la langue courante (`src/pages/Index.tsx`, `Reservation.tsx`, `Waitlist.tsx`, `src/lib/api.ts` `formatBookingDate`).
- **Script du widget** : textes par défaut (bouton, « Fermer », « Ouvrir dans un nouvel onglet ») dans le même catalogue, importé au moment de la construction.
- **API** : le parcours affiche des textes à partir des **codes** renvoyés par l'API (`data.status`), jamais des phrases de l'API, sauf `policy_text` (fiche D §4.1) : `bookingguarantee.PolicyText` prend une langue en paramètre (français seul pour l'instant).
- Test : chaque clé de `fr.ts` existe dans tout autre catalogue ajouté plus tard (test de parité, vide tant qu'il n'y a qu'une langue) ; aucun texte français écrit en dur dans `src/pages` et `src/components` (test qui cherche les lettres accentuées hors de `src/i18n`).
- Ajouter une langue = un fichier `xx.ts` + `SUPPORTED_LOCALES` ; les e-mails et SMS restent en français (hors de ce lot).

---

## 9. Démonstration sur le site vitrine (W6)

- `wello-resto-vitrine`, `src/pages/fonctionnalites/reservation.astro` : nouvelle section « Essayez le widget », avec le **vrai** code en mode dans la page (`data-wr-booking-inline`) et un bouton qui ouvre la fenêtre (`data-wr-action="open"`), sur l'établissement **2** (`data-restaurant` = son `slug` en production ; `rsv-staging` et le `slug` de staging pendant la recette). Balise `<script is:inline>` (Astro ne doit pas la regrouper).
- Mention sous la démonstration : « Démonstration : votre demande est envoyée à notre restaurant de test. »
- **Les réservations faites depuis la démonstration sont de vraies réservations de l'établissement 2**, avec l'e-mail de confirmation au visiteur. Avant la mise en production, vérifier les réglages de l'établissement 2 : module Réservation actif, acceptation automatique, **SMS coupés** (facturés), empreinte coupée, demande d'avis Google coupée.
- **Textes de la page à mettre à jour** : elle dit aujourd'hui qu'aucune empreinte bancaire n'existe. Avec ce plan : empreinte bancaire, widget, placement par table, statistiques. Suivre le processus du dépôt vitrine (`docs/copy/welloresto-copy-reservation.md`, `docs/decisions-log.md`), textes validés par Ilies.

---

## 10. Sans risque

| Situation | Ce qui se passe |
|---|---|
| API injoignable au chargement | Bouton affiché avec les valeurs par défaut ; le parcours affiche son erreur à l'ouverture |
| Widget désactivé, établissement inconnu, module coupé | Rien n'est affiché (avertissement dans la console) |
| `iframe` bloquée (bloqueur, politique de sécurité du site) | Après 8 s, lien « Ouvrir dans un nouvel onglet » |
| Erreur dans le script | Rattrapée : le site du restaurant n'est jamais touché |
| Message d'une autre origine | Ignoré (origine vérifiée des deux côtés) |
| Mesure d'audience en échec | Ignorée ; jamais d'effet sur la réservation |
| Stockage refusé dans l'`iframe` | Parcours complet sans stockage |
| Embedded Checkout refusé par Stripe pour `mode=setup` | Arrêt et signalement au début du lot ; repli : page Stripe dans un nouvel onglet (§5) |

---

## 11. Tests et critères d'acceptation

- **Script** (Vitest + jsdom, `src/widget/*.test.ts`) : lecture des attributs, une seule instance, ouverture et fermeture par chaque déclencheur, API `open` / `close` / `toggle`, focus piégé puis rendu, messages d'une autre origine ignorés, configuration illisible → valeurs par défaut, aucune exception vers la page, aucune écriture de cookie ni de stockage.
- **Parcours de bout en bout** (Playwright, `playwright-fixture.ts`) : une page de test servie sur **une autre origine** charge le script ; réservation complète en fenêtre, en mode dans la page (hauteur suivie) et sur mobile ; étape carte avec les cartes de test Stripe (`4242…`, `4000 0027 6000 3184` avec 3-D Secure) ; fermeture au milieu puis réouverture.
- **API** (intégration Postgres) : `widget-config` (valeurs par défaut sans ligne, `enabled = false`, en-têtes CORS `*` sur ces deux routes et **pas** sur les autres), `POST /rsv/events` (limites, types invalides ignorés), `bookings.source = 'widget'` et attribution écrite avec la réservation, `POST /analytics/bookings` (entonnoir, canaux, taux d'absence), purge à 25 mois.
- **Back-office** : page Widget (enregistrement, aperçu qui suit les réglages, copie), onglet Réservation.
- **Vitrine** : construction sans erreur ; démonstration fonctionnelle contre staging pendant la recette.
- **Critère** : sur un site de test externe, coller le code d'une ligne, réserver avec empreinte, retrouver la réservation (`source = widget`) en caisse et au back-office, et la voir dans l'onglet Réservation de la page Analyse, avec son site d'origine.

---

## 12. Liste de contrôle

- [x] Vérification Stripe : `mode=setup` + `ui_mode=embedded` sur compte connecté, en mode test (§5) — faite et codée au lot D (2026-12-12).
- [x] Site de réservation : catalogue de langues et `Intl` (§8) — 2026-12-15 (§14.3).
- [x] Site de réservation : mode intégré `?embed=1`, messages `wr:*`, `channel` / `visit_source` / `host` à la création, mise en cadre autorisée — 2026-12-14 (§14).
- [x] Script `widget/v1.js` (bouton, fenêtre, mode dans la page, API JS, déclencheurs, repli 8 s) + page `widget/preview.html` — 2026-12-14 (§14).
- [x] Étape carte en Embedded Checkout (site et widget) ; `VITE_STRIPE_PUBLISHABLE_KEY` ; fiche D alignée — lot D (fiche D §18.1).
- [x] API : migration `booking_widget_settings` (243), routes `/bookings/widget` et `/rsv/{slug}/widget-config`, CORS `*` sur deux routes.
- [x] API : migration `rsv_audience` (244), `POST /rsv/events`, attributions, `bookings.source = 'widget'`, purge, `POST /analytics/bookings`.
- [x] Back-office : page Réservations › Widget, onglet Réservation de la page Analyse — 2026-12-14 (§15).
- [x] Vitrine : démonstration (établissement 2), textes de la page Réservation, politique de confidentialité — 2026-12-14, sur `staging`, **textes à valider par Ilies** (§16).
- [ ] Établissement 2 en production : réglages vérifiés (§9).
- [ ] Tests §11.
- [ ] `docs/mesure-audience.md`, `docs/decisions.md` (entrée datée), `CLAUDE.md` si une variable ou une tâche est ajoutée.

---

## 13. Mise en œuvre (API, 2026-12-14)

### 13.1 Décisions prises en codant

| # | Décision | Pourquoi |
|---|---|---|
| W9 | **Seuils de `/rsv/{slug}/…` par visiteur et par établissement** (adresse vue derrière le proxy + `slug`, `reservation.ClientKey`) au lieu de l'adresse de connexion. Valeurs inchangées : 60/min en lecture, 10/min en écriture. | L'adresse de connexion est celle du proxy de l'hébergeur : le seuil de 10 créations par minute était commun à **tous les clients de tous les restaurants**. Le widget multiplie les visites ; c'est l'erreur relevée pour ScanNOrder (`scannorder.AudienceGlobalPerMinute`). |
| W10 | `GET /rsv/{slug}/widget-config` répond `200 {enabled: false}` pour un établissement inconnu, une réservation en ligne fermée (réglages ou abonnement) ou un widget désactivé ; réponse mise en cache 5 min. Une erreur (base indisponible) n'est pas mise en cache : le script affiche alors son bouton par défaut (§3.2). | Le script distingue « ne rien afficher » de « configuration illisible » sans cas particulier. |
| W11 | **Une seule règle pour les deux routes ouvertes** (`middleware.CORSHandler`, `IsPublicWidgetPath`) : toute origine, sans cookie, en-têtes `Accept` et `Content-Type` ; toutes les autres routes gardent la liste blanche. | Aucune route existante n'est ouverte par erreur ; testé (`cors_widget_test.go`). |
| W12 | `POST /rsv/events` : un événement mal formé ou d'un établissement inconnu est **ignoré seul** ; lot vide ou de plus de 25 → `400` ; identifiant de visite illisible oublié (pas de `400`) ; corps lu quel que soit son type ; robots écartés (`helpers.IsAutomatedUserAgent`, partagé avec ScanNOrder) ; 600 événements par minute et par établissement au plus. `widget_load` et `widget_open` n'existent que sur le canal `widget` ; `host` n'est gardé que sur ce canal. | La mesure ne gêne jamais ; `sendBeacon` envoie du `text/plain` sans requête préalable. |
| W13 | `visit_id` en `uuid` (comme `sno_events`) plutôt que `varchar(36)`. | Valeur vérifiée par la base, même type que les autres tables d'audience. |
| W14 | **Origine écrite pour toute réservation en ligne** (`web` comme `widget`), dans la transaction de création, isolée par un point de sauvegarde : table absente ou erreur → réservation créée quand même (testé sans la migration 244). | Canal comparable dans l'onglet ; la réservation passe avant la statistique. |
| W15 | Onglet Réservation : **date du repas** pour les totaux, statuts, canaux, série et établissements ; **date de la demande** pour l'entonnoir, les sources et les sites. Réservations en attente de carte exclues ; statuts historiques ramenés au vocabulaire cible (`bookingcore.NormalizedStatusSQL`) ; taux d'absence = absences ÷ réservations passées qui devaient venir (confirmée, installée, terminée, absente) ; prélevé = prélèvements des empreintes moins remboursements. | Voir `docs/mesure-audience.md` R5. |
| W16 | Corps des routes `/rsv/` limité à 64 Ko à la racine du routeur, avant les journaux qui lisent tout le corps (comme `/scannorder/`). | Route publique ouverte à toute origine. |
| W17 | `bookingguarantee.PolicyText` garde son catalogue de textes français (`frTexts`) sans paramètre de langue tant qu'il n'y a qu'une langue. | Le paramètre s'ajoutera avec la deuxième langue, en même temps que son catalogue. |

### 13.2 Code

- Module `internal/modules/bookingwidget` : `models.go`, `normalize.go` (canal, source, domaine seul, réglages), `repository.go` (réglages tolérants à la table absente, slug, événements, `InsertAttribution`), `service.go` (vue des réglages avec adresses et extraits de code, configuration publique, `RecordEvents`), `budget.go` (plafond par établissement, `ClientKey`), `handler.go`.
- `reservation` : `BookingRequest.Channel`, `VisitSource`, `Host` ; `bookings.source` = `NormalizeChannel` ; `RecordAttribution` dans la transaction de création ; `ClientKey` (W9).
- `analytics/bookings.go` : `POST /analytics/bookings`.
- `middleware/cors.go` : `CORSHandler` ; `tasks/audience.go` : purge de `rsv_events` et `rsv_booking_attributions` ; `helpers/automated_user_agent.go`.

### 13.3 Routes

| Route | Droits | Réponse |
|---|---|---|
| `GET /bookings/widget` | `bookings.manage` | `{settings: {enabled, color, button_text, position, show_button, auto_open_seconds}, available, slug, booking_enabled, merchant_color, script_url, booking_url, preview_url, snippets: {script, button, link, inline}}` |
| `PUT /bookings/widget` | `bookings.manage` | Même réponse ; corps = `settings` ; `422 widget_invalid_color` / `_button_text` / `_position` / `_auto_open`, `503 widget_unavailable` sans la migration 243 |
| `GET /rsv/{slug}/widget-config` | public, toute origine | `{enabled, color, button_text?, position, show_button, auto_open_seconds, languages}` |
| `POST /rsv/events` | public, toute origine | `204` (voir `docs/mesure-audience.md`) |
| `POST /analytics/bookings` | `reports.sales.read` | voir `docs/mesure-audience.md` |

### 13.4 Tests

- `go test ./internal/modules/bookingwidget/ ./internal/middleware/ ./internal/modules/reservation/` : normalisation (domaines, sources, réglages, 40 caractères accentués), événements, plafond, extraits échappés, CORS des deux routes et liste blanche des autres, clé des seuils résolue dans le sous-routeur.
- Intégration (`-tags postgres_integration`, passent sur staging le 2026-12-14 **sans** les migrations 243 et 244, et vérifient alors les replis) : `TestBookingWidget_Postgres`, `TestWidgetBookingSource_Postgres` (`source = 'widget'` / `'web'`, réservation créée sans la table d'origine), `TestBookingStats_Postgres`. À relancer après les migrations : les mêmes tests vérifient alors l'enregistrement des réglages, les événements écrits et l'origine.

### 13.5 Déploiement

Migrations 243 et 244 avant ou avec le code : sans elles, widget actif avec les valeurs par défaut, réglages non enregistrables (`503`), mesure et origine ignorées, réservations normales. Aucune nouvelle variable : le script et le parcours sont servis par le site de réservation (`PUBLIC_RESERVATION_BASE_URL`).

---

## 14. Mise en œuvre (site de réservation et script, 2026-12-14 et 15)

Dépôt `luxury-table-booking`, branche `staging` (commits 5a04fff et d440f00).

### 14.1 Décisions prises en codant

| # | Décision | Pourquoi |
|---|---|---|
| W18 | **Ouverture automatique seulement pour un visiteur qui arrive d'un autre site** (`document.referrer` d'une autre origine), ou en aperçu ; annulée dès que le visiteur ouvre lui-même. Rien n'est mémorisé. | « Une fois par onglet » demandait d'écrire dans le stockage du site du restaurant (§7.4 : aucun cookie ni stockage). |
| W19 | Déclencheur de `widget_open` : bouton flottant = `button` ; éléments du site (`data-wr-action`, `#wr-reservation`) = `link` ; `WelloResto.*` = `api` ; mode dans la page = `inline` ; ouverture automatique = `auto`. | Savoir ce qui ouvre le widget sans lire de donnée personnelle. |
| W20 | Textes du script dans un petit catalogue à part (`src/i18n/widget.ts`), le reste dans `src/i18n/fr.ts`. | Le script reste léger (6,7 Ko gzip pour un objectif de 15). |
| W21 | Aucun message de la page du restaurant vers le parcours ; messages `wr:ready`, `wr:resize`, `wr:close`, `wr:booking_confirmed` dans l'autre sens, vérifiés par origine **et** par fenêtre d'origine. Feuille de style « constructible » (CSP) et aucun `innerHTML` (Trusted Types). Mode dans la page : « Terminer » recharge l'écran de départ ; les boutons du site ouvrent toujours la fenêtre. | Un site n'a pas à se faire confiance mutuellement avec le parcours ; compatible avec les politiques de sécurité strictes. |
| W22 | Le test de bout en bout est un script autonome (`npm run test:widget-e2e`, Playwright, page de test sur une autre origine, API simulée), car la configuration Playwright du dépôt dépend d'un paquet absent. | Le critère « sur un site externe » doit rester vérifiable. |

### 14.2 Code

- `src/widget/widget.ts` (sans React) et `loader.ts` → `dist/widget/v1.js` (`vite.widget.config.ts`, lancé par `npm run build` après le site) ; `public/widget/preview.html` (aperçu du back-office).
- Mode intégré : `src/lib/embed.ts` (`?embed=1&lang&visit&src&host&parent&color`, recopiés dans les navigations internes), `src/lib/audience.ts` (événements par lots, `sendBeacon`), `bookingOrigin()` dans `createBooking`.
- **La commande de construction de Render doit être `npm run build`** (elle construit aussi le script).

### 14.3 Langues (§8)

- `src/i18n/` : `fr.ts` (tous les textes visibles, messages d'erreur par code `errors.<code>`, libellés d'accessibilité, politique de l'empreinte), `index.ts` (`t`, `tp` avec pluriels `_one` / `_other` selon `Intl.PluralRules`, `people`, `formatDate`, `formatEuros`, `intlLocale`), `rich.tsx` (`tx` : éléments dans une phrase), `dates.ts` (calendrier et boutons de mois). Langue = `?lang=` ; langue inconnue → français ; clé absente d'un autre catalogue → texte français.
- Dates, heures, montants et noms des jours viennent d'`Intl` dans la langue du parcours ; Stripe reçoit la même langue ; le message d'une erreur vient du **code** renvoyé par l'API, jamais d'une phrase de l'API (sauf `policy_text`, W17).
- Tests (`src/i18n/i18n.test.ts`) : parité des catalogues et des `{valeurs}`, formes plurielles, codes d'erreur, **aucune lettre accentuée en dur** hors `src/i18n` (commentaires retirés ; seuls les 4 messages de console destinés au prestataire web sont exclus).
- Ajouter une langue = `xx.ts` (mêmes clés), `widget.ts`, `SUPPORTED_LOCALES`, `INTL_LOCALES`, `DATE_FNS_LOCALES` (`dates.ts`).

### 14.4 Vérifié

`vitest` 58 tests ; `tsc` propre ; `eslint` : seules les 2 erreurs déjà présentes (`ui/command.tsx`, `ui/textarea.tsx`) ; construction ; `npm run test:widget-e2e` (réservation complète dans la fenêtre depuis un autre site, mesure, Échap, hauteur du mode dans la page, mobile, aucune erreur ni appel externe inattendu).

---

## 15. Mise en œuvre (back-office, 2026-12-14)

Dépôt `wello-back-office-staging`, branche `staging` (commit 8509722).

| # | Décision | Pourquoi |
|---|---|---|
| W23 | Page **Réservations › Widget** (`/reservations/widget`, module Réservation, `bookings.manage`) : réglages, aperçu en direct (`widget/preview.html`, suit les réglages après 600 ms), guides WordPress / Wix / Squarespace / Webflow, partie « Pour votre prestataire web » repliée. L'état modifié est dérivé (`edited ?? réglages enregistrés`), sans effet de synchronisation. | Un restaurateur installe seul le widget ; le technique reste à part. |
| W24 | Onglet **Réservation** de la page Analyse : visible seulement avec le module Réservation ; entonnoir avec bascule widget / site, canaux, sources, sites d'origine, série, statuts, comparaison par établissement ; note sur les deux bases de date (R5) et sur `audience_since`. | Même mise en page que les onglets ScanNOrder et Borne. |
| W25 | La liste des réservations affiche la source « Widget » (violet). | Retrouver les réservations du widget. |

Vérifié : 501 tests, build, `tsc` au niveau de référence (54 erreurs déjà présentes, aucune dans les fichiers ajoutés), contrôle visuel dans Chromium avec une API simulée. **La caisse affiche déjà « Web » pour une réservation du widget** (cas `widget` de `booking_list_item_tile.dart`) : rien à changer.

---

## 16. Mise en œuvre (vitrine, 2026-12-14)

Dépôt `wello-resto-vitrine`, branche `staging` (commit 778e007) ; détail dans son `docs/decisions-log.md`.

| # | Décision | Pourquoi |
|---|---|---|
| W26 | Démonstration (`BookingWidgetDemo.astro`, page Réservation) avec le **vrai** script, en mode dans la page et par un bouton ; réglée par `BOOKING_DEMO_RESTAURANT` (slug ; **vide = section absente**) et `BOOKING_SITE_URL` (défaut `https://rsv.welloresto.fr`). Recette : `brasseriedumidi` sur `https://rsv-staging.onrender.com`. | Montrer le produit réel sans afficher une démonstration vide si le réglage manque. |

Textes de la page (section empreinte / placement par table / statistiques, démonstration, FAQ) et politique de confidentialité 1.2 : **proposés, à valider par Ilies** (`docs/copy/welloresto-copy-reservation.md` v3) ; ne pas fusionner dans `main` avant la mise en production du plan. Date d'entrée en vigueur de la politique à reporter ce jour-là.

## 17. Nouveau design du parcours et du widget (2026-12-24)

Dépôt `luxury-table-booking`, branche `staging`. Demande d'Ilies : un affichage plus fin (comparé à Zenchef), adapté à tous les écrans. Trois maquettes proposées, retenues : **A** (tout sur un écran) pour le widget et le téléphone, **disposition large de B** (récapitulatif à gauche) pour la page sur ordinateur.

### 17.1 Dispositions

Un seul parcours, qui change de forme selon la place **du cadre** (et non de l'appareil) : le widget en profite sans code à part. Seuils dans `tailwind.config.ts` (`wide`, `xwide`, `low`) et `hooks/use-layout.ts`.

| Place | Affichage |
|---|---|
| < 600 px | Une colonne : convives, sept jours (calendrier à la demande), horaires. |
| ≥ 600 px | Deux colonnes : convives et calendrier, horaires. |
| ≥ 840 px et plus de 480 px de haut | Récapitulatif à gauche en plus ; carte centrée sur la page de réservation. |
| ≤ 480 px de haut (téléphone couché) | Deux colonnes, sept jours au lieu du calendrier. |

Fenêtre du widget : **panneau ancré** de 400 px à côté du bouton si l'écran fait au moins 641 × 481 px (pas de voile, la page reste utilisable) ; sinon **feuille venant du bas** avec voile ; toute la fenêtre si l'écran fait 480 px de haut ou moins. Sa hauteur suit le contenu (500 px au moins, dans la limite de l'écran).

### 17.2 Décisions

| # | Décision | Pourquoi |
|---|---|---|
| W27 | Deux étapes au lieu de trois : un appui sur l'horaire mène aux coordonnées, sans « Continuer », à toutes les tailles (la maquette B en gardait un). La saisie est gardée si le visiteur revient changer l'horaire. | Moins de gestes ; même comportement partout. |
| W28 | Premier jour ouvert choisi d'office ; s'il n'a aucun horaire, le parcours consulte les suivants (6 jours au plus) tant que le visiteur n'a rien touché. Sans résultat, retour au premier. | Des horaires visibles dès l'ouverture. |
| W29 | Seuls les horaires réservables sont affichés, par service (Matin, Midi, Après-midi, Soir). Un service sans horaire est « Complet » ; un service déjà passé aujourd'hui disparaît. « Aujourd'hui » est celui du restaurant, pas celui de l'appareil. | L'API rend les horaires passés indisponibles comme les complets : ils seraient annoncés complets à tort. |
| W30 | Liste d'attente proposée quand **toute la journée** est complète, pas service par service comme sur la maquette. | L'inscription ne porte ni date ni service (`POST /rsv/{slug}/waitlist`). |
| W31 | Calendrier par semaines à partir de la semaine en cours (5 semaines ; 2 sur téléphone couché). | Aucune semaine passée ne prend de place. |
| W32 | Panneau ancré : pas de défilement bloqué ni de focus piégé ; Échap ne ferme que si le focus est dans le panneau ; ouverture automatique sans prendre le focus. Bouton masqué tant que le panneau est ouvert. | Le site du restaurant doit rester utilisable à côté. |
| W33 | Paramètre `layout=inline` ajouté à l'adresse en mode dans la page : fond transparent, cadre fin, pas de place réservée au bouton « Fermer ». | Le fond du site du restaurant reste visible. |
| W34 | Couleur du restaurant réservée aux choix en cours et au bouton principal ; un filet garde le contour visible si elle est très claire, et l'anneau de focus reprend alors la couleur du texte. | Lisible avec n'importe quelle couleur. |
| W35 | Annulation (réservation, liste d'attente) confirmée à la place des boutons, et non dans un bandeau en haut. | Le bandeau passait sous le bouton « Fermer » du widget. |
| W36 | Modification sur un seul écran, avec les mêmes composants. L'horaire actuel reste proposé pour le même jour et au plus autant de convives. | L'API exclut la réservation modifiée de son calcul, pas la liste des créneaux affichée. |

**Mesure d'audience** : `slots_view` part maintenant dès que les premiers horaires s'affichent, presque en même temps que `form_view`. Dans l'entonnoir, l'écart entre ces deux étapes n'est plus comparable avec les chiffres d'avant.

### 17.3 Code

- Règles des jours et des services, sans affichage : `src/lib/days.ts`.
- `BookingPicker` (convives, jour, horaire ; création et modification), `DatePicker`, `GuestSelector`, `TimeSlotSelector`, `BookingShell` (surface et dispositions), `FormFields` (champs groupés, texte de 16 px pour qu'iOS n'agrandisse pas la page), `StatusParts`, `ConfirmPanel`.
- Script : `applyMode` et `DOCKED_QUERY` dans `src/widget/widget.ts`.
- Plus utilisés, laissés en place : `components/Stepper.tsx`, `components/ui/calendar.tsx`, `i18n/dates.ts`.

### 17.4 Vérifié

- 76 tests unitaires (dont `days.test.ts`, `Index.test.tsx`, modes de la fenêtre dans `widget.test.ts`), types, construction, `npm run test:widget-e2e`.
- Parcours complet dans Chromium, API simulée : widget en 320 × 568, 390 × 760, 740 × 360, 768 × 1024 et 1280 × 800 ; dans la page à trois largeurs ; page seule en 390, 768, 844 × 390 et 1280 ; couleur claire ; jour complet. Aucun débordement horizontal, aucune erreur.
- **À vérifier sur appareil réel** : iPhone (clavier ouvert dans la feuille, barre d'adresse de Safari) et formulaire de carte Stripe dans le panneau de 400 px.
- Vitrine : le cadre de la démonstration (`.wr-demo-inline`, fond gris, 640 px de haut au moins) laisse une bande grise sous le parcours, plus court qu'avant. Non modifié.

### 17.5 Animations (2026-12-24)

Demande d'Ilies : des animations fluides et plaisantes. Règles : mouvements courts (0,15 à 0,45 s), une seule courbe (`ease-soft`), aucun geste retardé, et rien ne bouge si le visiteur a demandé moins d'animations sur son appareil.

| # | Décision | Pourquoi |
|---|---|---|
| W37 | Le fond du choix en cours **glisse** d'une case à l'autre (convives, sept jours, calendrier). Les horaires se posent l'un après l'autre (0,2 s d'écart au plus) quand ils répondent à un autre choix, pas quand les mêmes sont relus. | On voit ce qui a changé. |
| W38 | L'écran part vers la gauche en avançant, vers la droite en revenant. La sortie dure 0,14 s et laisse voir l'horaire choisi. Le calendrier tourne ses pages dans le même sens. | Repère dans le parcours. |
| W39 | Dans la fenêtre du widget, le cadre prend sa hauteur finale **tout de suite** et seule la fenêtre glisse (`--wr-h`). Hors widget, ce sont les blocs qui glissent (`SmoothHeight`). | Animer la hauteur dans le cadre enverrait un message par image et ferait clignoter la barre de défilement. |
| W40 | Ouverture : le panneau grandit depuis le coin du bouton, la feuille monte du bas. Fermeture animée (`CLOSE_MS`, 0,2 s), mais le widget est considéré fermé aussitôt (focus rendu, défilement libéré) et peut être rouvert entre-temps. | Le site du restaurant n'attend jamais. |
| W41 | Confirmation : coche dessinée, halo, puis les lignes se posent. « Votre table est prête » : la cloche se balance deux fois. | Seuls moments où l'animation attire l'attention. |

**Code** : `src/components/Motion.tsx` (`Pill`, `SmoothHeight`, `Swap`), mouvements dans `tailwind.config.ts` (`rise`, `fade`, `pop`, `slide-next`, `slide-prev`, `shimmer`, `ring`) et `.wr-cascade` dans `src/index.css` ; feuille de style de `src/widget/widget.ts`.

**Vérifié** : 77 tests unitaires, types, construction, `npm run test:widget-e2e` (son API simulée ne dépend plus de l'heure : il échouait après 19 h), mêmes parcours et mêmes tailles qu'au §17.4, mouvement réduit, captures ralenties. À l'ouverture du widget, dans Chromium avec une API simulée : premiers contenus en 0,4 s, tout est posé en 0,6 s. **À voir sur téléphone réel** : la fluidité.

### 17.6 Services déroulables (2026-12-24)

Demande d'Ilies : pouvoir dérouler Matin, Midi, Après-midi et Soir.

| # | Décision | Pourquoi |
|---|---|---|
| W42 | Un seul service déroulé à la fois, à toutes les tailles ; les autres montrent leur nombre d'horaires. À l'arrivée, le premier qui a des horaires ; en modification ou au retour des coordonnées, celui de l'horaire choisi. | Écran court, sans cacher qu'il reste de la place ailleurs. |
| W43 | Le service déroulé le reste quand le visiteur change de jour ou de nombre de convives, s'il a encore des horaires. Un service complet ne se déroule pas ; un service seul à avoir des horaires reste déroulé. | Celui qui cherche un soir compare les soirs sans rouvrir à chaque fois. |

**Code** : `openService` (`src/lib/days.ts`), `TimeSlotSelector`, `useGlide` (`src/hooks/use-glide.ts`, glissement des services), réglages communs des animations dans `src/lib/motion.ts`. **Vérifié** : 78 tests unitaires, types, construction, `npm run test:widget-e2e`, mêmes parcours et tailles qu'au §17.4.

### 17.7 Mention et chargement WelloResto (2026-12-24)

Demande d'Ilies : « Propulsé par WelloResto » et le chargement au reflet gris, comme sur ScanNOrder.

| # | Décision | Pourquoi |
|---|---|---|
| W44 | Mention en bas de toutes les pages du parcours, widget compris, avec un lien vers welloresto.fr (`utm_source=reservation`, `utm_medium=powered_by`, `utm_campaign` = slug, `utm_content` = `page`, `widget` ou `inline`). | Mêmes repères de mesure que ScanNOrder. |
| W45 | « Vous êtes restaurateur ? Découvrez WelloResto » sous les pages de réservation et de liste d'attente seulement, **jamais dans le widget**. | Pas de démarchage sur le site d'un restaurant. |
| W46 | Logo et nom au reflet gris à chaque chargement de page : dès l'arrivée du HTML (`index.html`), pendant la lecture du restaurant ou de la réservation, et dans la fenêtre du widget avant l'arrivée du parcours. Aussi pendant l'ouverture du formulaire de carte. Les horaires gardent leurs cases grises. | Plus d'écran blanc ; un seul chargement visible, sans saut entre les trois. |

**Code** : `src/components/Brand.tsx` (`PoweredBy`, `BrandSplash`), styles `wr-splash` dans `index.html`, copie `.splash` dans `src/widget/widget.ts` (le script passe de 7,6 à 9,2 Ko compressés), logo `public/logo-welloresto-mark-blanc.svg`. **Vérifié** : 78 tests unitaires, types, construction, `npm run test:widget-e2e`, mêmes parcours et tailles qu'au §17.4, captures avec un réseau lent.

### 17.8 Services en cartes et protection du site (2026-12-25)

Demandes d'Ilies : voir d'un coup d'œil ce qui se touche ; protéger la page qui affiche le formulaire de carte (empreinte).

| # | Décision | Pourquoi |
|---|---|---|
| W47 | Un service qui se déroule est une **carte** : fond blanc, bordure, ombre légère, flèche dans une pastille ; bordure plus foncée quand il est ouvert. Un service complet est un bandeau gris sans bordure ni flèche ; un service seul à avoir des horaires n'a pas de carte (rien à toucher, ses horaires sont affichés). | Bordure = se touche, partout dans le parcours (horaires, boutons, services). |
| W48 | Politique de sécurité (Content-Security-Policy) sur toutes les pages du site : seuls nos scripts et ceux de Stripe s'exécutent, seuls les cadres de Stripe et de Link s'affichent, les données ne partent que vers notre API et Stripe. | Un script étranger ne peut ni remplacer ni imiter le formulaire de carte. Attendu par les règles bancaires (SAQ A) depuis avril 2025. |
| W49 | Politique posée dans `index.html` à la construction, pas dans les en-têtes de l'hébergeur. | Suivie dans le code, identique sur staging et en production, adresse de l'API prise dans `VITE_API_BASE_URL`. |

**À savoir** :

- Tout nouveau service externe du site (mesure d'audience, police, carte, paiement) doit être ajouté dans `src/lib/csp.ts`, sinon le navigateur le bloque. Aucun script en ligne dans `index.html` (un test le vérifie).
- Le serveur de développement (`npm run dev`) n'a pas la politique : essayer un nouveau service externe sur la version construite.
- Le widget (`v1.js`) s'exécute sur le site du restaurant, qui a sa propre politique ; celle-ci ne protège que le parcours affiché dans le cadre. Le site doit rester affichable dans le cadre de n'importe quel site : pas de restriction `frame-ancestors`.
- Les styles en ligne restent autorisés (couleurs du restaurant, animations), et les images de toute adresse `https` (logo du restaurant).

**Code** : `TimeSlotSelector`, `src/lib/csp.ts` (liste des origines), `vite.config.ts` (pose à la construction), `src/lib/apiBaseUrl.ts`. **Vérifié** : 81 tests unitaires, types, construction, `npm run test:widget-e2e`, captures à 9 tailles et situations ; script, cadre et envoi vers une adresse étrangère bloqués ; vrai formulaire Stripe en mode test (compte de la plateforme) derrière la politique, carte avec 3D Secure enregistrée jusqu’au bout. Non vérifié : Apple Pay et Google Pay sur un vrai téléphone, compte connecté d’un restaurant.

---

## Sources

- Comportements du widget Zenchef : [extension WordPress « Zenchef widget integration »](https://wordpress.org/plugins/zenchef-widget-integration/), [README](https://cdn.jsdelivr.net/wp/zenchef-widget-integration/trunk/README.txt) (bouton flottant, fenêtre en `iframe`, `data-zc-action="open"`, `ZcWidget.open()`, mode dans la page, ouverture automatique, couleur, position, langue).
- Origines à autoriser pour Stripe : [guide de sécurité Stripe](https://docs.stripe.com/security/guide#content-security-policy) ; protection contre les scripts : [PCI SSC, critères SAQ A](https://blog.pcisecuritystandards.org/faq-clarifies-new-saq-a-eligibility-criteria-for-e-commerce-merchants).
- Stripe : `ui_mode` `embedded` présent dans stripe-go v84 (`CheckoutSessionUIModeEmbedded`, `RedirectOnCompletion`) ; Checkout intégré à vérifier en mode `setup` au début du lot (§5).
