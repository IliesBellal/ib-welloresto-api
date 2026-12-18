# Recette du module de réservation — liste des tests à faire à la main

| | |
|---|---|
| **Pour** | Ilies, avant la mise en production du plan « au niveau de Zenchef » (lots A à F) |
| **Où** | Staging, établissement pilote **2** (`brasseriedumidi`) |
| **Fiches** | `reservation-empreinte.md` (D), `reservation-tables.md` (E), `reservation-widget.md` (F) |
| **Écrit le** | 2026-12-15 |

Chaque ligne : **ce qu'on fait → ce qu'on doit voir**. Cocher au fur et à mesure ; noter l'écart en face de ce qui ne va pas.

Adresses de staging : site de réservation `https://rsv-staging.onrender.com/restaurant/brasseriedumidi` ; API `https://welloresto-api-staging.onrender.com`.

Cartes de test Stripe (mode test uniquement) :

| Carte | Effet |
|---|---|
| `4242 4242 4242 4242` | tout passe |
| `4000 0025 0000 3155` | demande une validation 3D Secure |
| `4000 0000 0000 9995` | refusée (fonds insuffisants) |
| `4000 0000 0000 0341` | s'enregistre, mais le prélèvement échoue plus tard |
| `4000 0000 0000 0259` | le prélèvement passe, puis le client le conteste (litige) |

Date de validité future, CVC quelconque.

---

## 0. Avant de commencer

- [ ] Migrations 239 à 244 appliquées sur staging (déjà fait pour 242 à 244).
- [ ] **Compte Stripe de l'établissement 2 terminé en mode test** (aujourd'hui `action_required`) : Réservations › Paramètres › « Activer les paiements ». Sans cela, l'empreinte ne peut pas être activée.
- [ ] Réservations › Paramètres : acceptation automatique **coupée** pour la première série de tests (réservation « en attente »), puis la rallumer pour la seconde.
- [ ] Une boîte e-mail à vous comme client de test (les e-mails partent vraiment ; les SMS sont coupés sur l'établissement 2).
- [ ] Vitrine de staging : `BOOKING_DEMO_RESTAURANT=brasseriedumidi` et `BOOKING_SITE_URL=https://rsv-staging.onrender.com` posés.
- [ ] Site de réservation : commande de construction Render = `npm run build`.
- [ ] La caisse (POS) de test est connectée à staging et à l'établissement 2.

---

## 1. Réservation en ligne (site de réservation)

- [ ] Ouvrir le site : nom, logo et jours d'ouverture de l'établissement affichés.
- [ ] Choisir date, nombre de personnes, créneau → le formulaire s'ouvre avec le récapitulatif.
- [ ] Formulaire vide, e-mail invalide, téléphone invalide → messages d'erreur clairs, en français, rien n'est envoyé.
- [ ] Réservation valide (moins de couverts que le seuil d'empreinte) → page de confirmation avec numéro, statut « en attente » (acceptation manuelle).
- [ ] Jour fermé, date passée, trop loin dans le futur → créneaux absents ou refus propre.
- [ ] Créneau complet → il disparaît de la liste ; la liste d'attente est proposée.
- [ ] Liste d'attente : inscription → e-mail ; page `/attente/…` affiche la position ; quitter la liste fonctionne.
- [ ] « Retrouver ma réservation » avec numéro + e-mail → la fiche s'affiche ; avec un mauvais e-mail → refus sans révéler la réservation.
- [ ] Modifier (date, heure, personnes) → nouvelle confirmation par e-mail ; l'ancien créneau est libéré.
- [ ] Annuler dans le délai gratuit → statut « annulée », e-mail, créneau libéré, aucun frais.
- [ ] Ajouter au calendrier (Google/Apple/fichier) → l'événement a la bonne date et le bon lieu.
- [ ] Téléphone mobile (étroit) : tout est lisible, le clavier ne masque pas les boutons.
- [ ] Navigation au clavier seul (Tab, Entrée, Échap) possible sur tout le parcours.
- [ ] Onglet du navigateur : le titre contient le nom du restaurant.

## 2. Acceptation et messages

- [ ] Réservation en attente → visible dans la caisse et dans Réservations du back-office.
- [ ] Accepter → statut « confirmée » ; e-mail de confirmation reçu, aux couleurs de l'établissement, avec les bons détails.
- [ ] Refuser → e-mail de refus ; créneau libéré.
- [ ] Rallumer l'acceptation automatique → une nouvelle réservation arrive déjà « confirmée ».
- [ ] Aucun SMS ne part (SMS coupés) ; aucun message en double.
- [ ] Le lien de l'e-mail mène bien à la fiche de la réservation.

## 3. Empreinte bancaire (lot D)

**Activation**
- [ ] Réglages › Empreinte : l'interrupteur est refusé tant que Stripe n'est pas prêt ; accepté ensuite.
- [ ] Régler : frais par personne, à partir de N couverts, annulation gratuite jusqu'à N h avant.
- [ ] L'aperçu du texte de la politique correspond à vos réglages ; le taux de TVA affiché est 10 %.

**Réservation avec empreinte**
- [ ] Moins de personnes que le seuil → aucune carte demandée.
- [ ] Au seuil ou au-dessus → étape carte avec le texte de la politique et une case à cocher ; impossible de continuer sans la cocher.
- [ ] Carte `4242…` → réservation confirmée (ou en attente d'acceptation) ; la caisse montre la réservation **avec empreinte**.
- [ ] Carte `3155` → fenêtre de validation 3D Secure, puis succès.
- [ ] Carte `9995` (refusée) → message clair, possibilité de réessayer, aucune réservation fantôme.
- [ ] Fermer la page pendant la saisie de la carte → la réservation reste « en attente de garantie » puis **expire au bout de 5 minutes** ; le créneau est libéré.
- [ ] Recharger la page de retour après paiement → l'état est correct, rien n'est doublé.
- [ ] Dans la fiche : le texte accepté et l'heure d'acceptation sont enregistrés.

**Annulation par le client**
- [ ] Dans le délai gratuit → carte libérée, aucun frais.
- [ ] Après le délai (annulation tardive) → le site prévient du montant avant de confirmer ; « Annuler quand même » enregistre l'annulation tardive.

**Prélèvement par le personnel**
- [ ] Marquer « absent » dans la caisse → l'action « Prélever » apparaît ; le montant est **celui des réglages, non modifiable**.
- [ ] Prélever avec la carte `4242…` → succès ; une **commande de frais** apparaît, clôturée, avec une ligne « Frais de non-présentation » à 10 % de TVA ; le client reçoit son ticket par e-mail.
- [ ] Même prélèvement depuis le back-office → mêmes résultats ; un deuxième clic ne prélève pas deux fois.
- [ ] Carte `0341` : le prélèvement échoue → alerte dans la caisse, e-mail à l'établissement, aucun lien envoyé tout seul.
- [ ] « Envoyer un lien de paiement » (e-mail uniquement) → le lien ouvre une page de paiement ; le payer → l'empreinte passe à « prélevée » et la commande de frais est créée.
- [ ] Annulation tardive faite par le personnel : la caisse demande « Facturer l'annulation ? » ; « Facturer » prélève, « Ne pas facturer » libère la carte.
- [ ] Client « absent » qui arrive finalement (absent → installé) → l'empreinte reste utilisable ou le prélèvement prévu est annulé.
- [ ] « Libérer la carte » → plus aucun prélèvement possible.
- [ ] Au-delà de 7 jours après l'heure de la réservation → la carte est libérée toute seule (à contrôler le lendemain d'un test ancien).

**Prélèvement automatique (option)**
- [ ] Activer l'option ; le texte du site ajoute la phrase « sans geste du restaurant… ».
- [ ] Client absent ou annulation tardive → e-mail « Prélèvement à venir » avec montant, date et téléphone du restaurant.
- [ ] « Annuler le prélèvement » dans la caisse ou le back-office → plus de prélèvement prévu.
- [ ] Exécution réelle à J+5, 10 h : à attendre, ou demandez-moi un test accéléré.
- [ ] Une empreinte prise avant l'activation n'est jamais prélevée automatiquement.

**Remboursement et litige (depuis le tableau de bord Stripe de test)**
- [ ] Rembourser un prélèvement → l'empreinte passe à « remboursée » et un **avoir** apparaît.
- [ ] Carte `0259` : après le prélèvement, le litige s'ouvre → statut « contestée », notification dans la caisse.
- [ ] Litige gagné → retour à « prélevée » ; perdu → avoir.

**Chiffres**
- [ ] Rapport de caisse (Z) du jour du prélèvement : ligne « Frais d'absence et d'annulation », TVA 10 %.
- [ ] Déclaration de TVA, export comptable et statistiques : les frais figurent dans le canal « Réservation » ; ils ne comptent ni dans le nombre de commandes ni dans le panier moyen.
- [ ] La commande de frais ne donne aucun point de fidélité, aucune demande d'avis Google, aucun ticket cuisine.
- [ ] Contrôle fiscal : `cmd/verify_fiscal` sur l'établissement 2 ne signale rien après vos prélèvements (me le demander).

## 4. Plan de salle et placement par table (lot E)

- [ ] Réglages : passer le mode de `covers` à `tables`.
- [ ] Les combinaisons de tables sont calculées automatiquement ; en retirer une, en ajouter une, le résultat suit.
- [ ] Un mur ou un obstacle dessiné sur le plan empêche la combinaison de tables séparées.
- [ ] Réserver pour 2, 4, 6, 8 personnes → chaque réservation est placée sur une table ou une combinaison adaptée.
- [ ] Réserver quand toutes les tables du créneau sont prises → le créneau n'est plus proposé.
- [ ] Deux navigateurs réservent le dernier créneau en même temps → un seul passe, l'autre reçoit un refus propre.
- [ ] Déplacer une réservation d'une table à l'autre (caisse, back-office) → refusé en cas de conflit, accepté sinon.
- [ ] Plan de salle de la caisse : le bandeau horaire montre les réservations par table, y compris « en attente d'acceptation ».
- [ ] Ouvrir une commande sur la table réservée → la réservation passe « installée » et le client de la réservation est rattaché à la commande (fidélité, récompenses).
- [ ] Clore la commande → la réservation est terminée.
- [ ] Annuler cette commande → noter ce qui arrive à la réservation (anomalie connue : elle peut rester « installée »).

## 5. Widget sur un site de restaurant (lot F)

**Réglages**
- [ ] Réservations › Widget : couleur, position (droite/gauche), bouton flottant, ouverture automatique (délai) ; l'aperçu à côté change en direct.
- [ ] « Copier le code » donne une seule ligne `<script … data-restaurant="brasseriedumidi">`.
- [ ] Enregistrer, recharger → les réglages sont conservés.

**Sur une page extérieure** (un fichier HTML sur votre ordinateur ou un site de test, avec le code collé)
- [ ] Le bouton flottant apparaît à la bonne place, avec la bonne couleur.
- [ ] Clic → une fenêtre s'ouvre avec le formulaire ; une réservation complète fonctionne dedans.
- [ ] Échap, croix, clic à l'extérieur → fermeture ; le focus revient sur le bouton.
- [ ] Téléphone : la fenêtre occupe tout l'écran.
- [ ] Un lien du site avec `data-wr-action="open"` ou `#wr-reservation` ouvre le widget.
- [ ] Mode « dans la page » : un conteneur `data-wr-booking-inline` affiche le formulaire directement, sans bouton flottant.
- [ ] Console du navigateur : `WelloResto.open()`, `.close()`, `.toggle()` fonctionnent.
- [ ] Après une réservation : l'événement `welloresto:booking-confirmed` est émis (et `dataLayer` si présent), sans donnée personnelle.
- [ ] Ouverture automatique : seulement pour un visiteur venu d'un autre site ; jamais une fois qu'il a ouvert lui-même.
- [ ] Rien n'est écrit sur le site du restaurant (outils du navigateur › Application : ni cookie ni stockage).
- [ ] Le site continue de fonctionner si l'API est coupée ou le slug inconnu (le widget disparaît sans erreur visible).
- [ ] Coller le script deux fois → une seule instance.
- [ ] Interrupteur « widget désactivé » (ou module coupé) → plus de bouton, rien ne casse.
- [ ] Site avec une CSP stricte → le widget peut être bloqué : c'est attendu, noter les domaines à autoriser.

**Mesure d'audience**
- [ ] Réservations › Analyse › « Réservation » : après quelques parcours, les chiffres montent (chargements, ouvertures, étapes, réservations).
- [ ] Les réservations faites par le widget sont comptées comme venant du widget et apparaissent comme « Web » dans la caisse.
- [ ] Les navigateurs automatisés ne comptent pas.

## 6. Caisse (POS)

- [ ] **Son** : une nouvelle réservation fait un seul « ding » ; une modification ou un absent affiche un bandeau **sans son**.
- [ ] La liste des réservations montre la source (« Web » pour le widget), le statut et les pastilles (« Sans empreinte » si Stripe était en panne).
- [ ] Actions de la fiche : accepter, refuser, installer, absent, annuler, prélever, libérer, annuler le prélèvement, envoyer un lien.
- [ ] Les montants proposés sont ceux des réglages et ne sont pas modifiables.
- [ ] Pas de régression : créer et encaisser une commande normale (sur place, à emporter) → tout fonctionne comme avant.

## 7. Back-office

- [ ] Réservations : liste, filtres (statut, date, source), fiche, historique des événements (qui, quand, quoi).
- [ ] Paramètres : tout se règle et se conserve ; aucun texte technique visible.
- [ ] Analyse › Réservation : cohérente avec ce qui a été fait.
- [ ] Export comptable et déclaration de TVA : canal « Réservation » présent.

## 8. Robustesse

- [ ] Double clic sur « Prélever » et sur « Réserver » → un seul résultat.
- [ ] Couper le réseau pendant une réservation puis le rétablir → pas de doublon, message clair.
- [ ] Plus de 10 réservations par minute depuis le même navigateur → refus temporaire poli (limite attendue).
- [ ] Ouvrir la page de retour de paiement dans deux onglets → pas de double traitement.
- [ ] Journal des diagnostics : aucune erreur inattendue (`error`) pendant toute la recette ; les `warn` sont expliqués.

## 9. Pas de régression ailleurs

- [ ] Commande ScanNOrder, livraison, borne : une commande de chaque, du début à l'encaissement.
- [ ] Rapport de caisse (Z) d'une journée sans réservation : inchangé.
- [ ] Connexion d'un nouvel établissement (sans réglages ScanNOrder) : réussit (correctif de cette semaine).
- [ ] Fidélité et demandes d'avis Google : seules les vraies commandes comptent.

## 10. Vitrine

- [ ] Page Fonctionnalités › Réservation : la démonstration s'affiche (sinon, variables manquantes), le bouton ouvre le widget.
- [ ] Les cartes « Empreinte bancaire / Placement par table / Statistiques » et la FAQ sont lisibles ; textes à valider.
- [ ] Politique de confidentialité 1.2 : le paragraphe sur la réservation en ligne est présent.
- [ ] Mise en page correcte sur téléphone ; aucune feuille de style manquante.

## 11. Avant la production (ne pas cocher en recette)

- [ ] Migrations 239 à 244, dans l'ordre ; vérifier que la catégorie de TVA `-2` est libre.
- [ ] Déployer : API, back-office, site de réservation, vitrine ; tout désactivé par défaut (empreinte, placement par table).
- [ ] Régler l'établissement pilote en production : module actif, SMS, empreinte, avis Google.
- [ ] `BOOKING_DEMO_RESTAURANT` = slug de production ; vitrine fusionnée seulement ce jour-là ; date de la politique de confidentialité à remettre.
- [ ] CGV, DPA et conditions particulières relus par un juriste puis publiés.
- [ ] Ensuite : correctif « nouveau client » en production, puis le lot C2.
