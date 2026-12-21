package main

import (
	"time"

	"welloresto-api/internal/safego"
	"welloresto-api/internal/tasks"

	"github.com/robfig/cron/v3"
	"go.uber.org/zap"
)

func SetupTasks(
	log *zap.Logger,
	taskManager *tasks.TasksManager,
) {
	// Logger cron branché sur zap (verbose pour tracer les skips).
	cronLog := cron.VerbosePrintfLogger(zap.NewStdLog(log.Named("cron")))

	// Chaîne appliquée à chaque job :
	//  - SkipIfStillRunning : jamais deux exécutions parallèles d'un même job
	//    (critique avec le pool MySQL limité à 1 connexion) ;
	//  - Recover : un panic dans une tâche ne tue pas le process.
	// Recover est volontairement À L'INTÉRIEUR de SkipIfStillRunning : un panic
	// non récupéré laisserait le job marqué "en cours" et il ne serait plus
	// jamais exécuté.
	c := cron.New(cron.WithChain(
		cron.SkipIfStillRunning(cronLog),
		cron.Recover(cronLog),
	))

	add := func(spec string, job func()) {
		if _, err := c.AddFunc(spec, job); err != nil {
			log.Error("CRON: enregistrement de tâche échoué",
				zap.String("spec", spec), zap.Error(err))
		}
	}

	// ── Réservation ──────────────────────────────────────────────────────────
	add("@hourly", taskManager.ExpirePendingBookings)
	add("@every 5m", taskManager.ExpireWaitlistNotifications)
	add("@every 30m", taskManager.SendBookingReminders)
	// Empreinte bancaire (docs/reservation-empreinte.md §5.4, §9) : carte non
	// enregistrée, prélèvements sans réponse, échéances.
	add("@every 5m", taskManager.ExpireAwaitingGuarantees)
	add("@every 10m", taskManager.ReconcileBookingGuarantees)
	add("@every 10m", taskManager.AutoChargeBookingGuarantees)
	add("30 4 * * *", taskManager.ExpireBookingGuarantees)

	// ── Commandes / paiements ────────────────────────────────────────────────
	// Un job par tâche : SkipIfStillRunning protège chaque tâche
	// indépendamment et une tâche lente n'en retarde pas une autre.
	add("@hourly", taskManager.CloseOrders)
	// Relances des ardoises (compte client), à 10 h heure de l'établissement.
	add("5 * * * *", taskManager.SendCustomerAccountReminders)
	add("@every 1m", taskManager.DenyOrders)
	add("@hourly", taskManager.SendLoyaltyProgrammReminder) // stub non implémenté (no-op)
	add("@hourly", taskManager.CapturePayments)
	add("@hourly", taskManager.CancelPayments)
	// Facture PDF des commandes en ligne closes, payées par Stripe, dès 25 € TTC
	// (docs/emails-styles.md). Fenêtre de 2 h : 5 minutes laissent le temps
	// de retenter un envoi en échec.
	add("@every 5m", taskManager.RunOnlineOrderInvoices)
	// Suites : voir startOrderCoursesLoop (hors cron, toutes les 5 s).

	// ── Temps de préparation moyen (simulation capacité parallèle) ──────────
	add("@every 15m", taskManager.UpdateAverageDistributionTime)

	// ── Temps de trajet livraison moyen (fallback + estimation pré-checkout) ──
	add("@every 15m", taskManager.UpdateAverageDeliveryTime)

	// ── Produits populaires : fenêtre glissante 30 jours, recalcul quotidien
	// à 2h du matin (un recalcul mensuel laissait les flags périmés). ────────
	add("0 2 * * *", taskManager.UpdatePopularProducts)

	// Chaque nuit à 3h : recalcul des patterns market basket
	add("0 3 * * *", taskManager.RecomputeUpsellPatterns)

	// Chaque nuit à 3h30 : garde-fou anti-redérive des compteurs client
	// (PROMPT 26 Phase 4) — échantillon de 500 clients comparés à un
	// recalcul live, jamais une correction (voir cmd/backfill_customer_stats
	// pour ça). Placé entre RecomputeUpsellPatterns (3h) et
	// CleanupExpiredPasswordResets (4h30), dans le même créneau creux 3h-5h
	// que le reste de la maintenance de nuit.
	add("30 3 * * *", taskManager.ReconcileCustomerStats)

	// 1er du mois à 4h : purge des anciennes suggestions
	add("0 4 1 * *", taskManager.CleanupOldUpsellSuggestions)

	// ── Facturation plateforme (LOT B B2b-1 / B2c-1) ─────────────────────────
	// Cascade d'impayé + échéances de trial : toutes deux ré-évaluées à
	// chaque exécution (jamais un envoi planifié à l'avance), donc une
	// cadence horaire suffit pour respecter la granularité réelle du brief
	// (hebdomadaire pour les relances d'impayé, J-7/J-1/48h pour les trials)
	// sans sur-solliciter la base. Même créneau cron pour les deux — B2c-1
	// étend explicitement celui-ci plutôt que d'en enregistrer un second.
	add("@hourly", taskManager.RunDunningCascade)
	add("@hourly", taskManager.RunTrialExpiryCheck)
	// Consommation SMS du mois écoulé ajoutée à la facture d'abonnement Stripe
	// (docs/sms-facturation.md) : rejouable, un mois en attente d'abonnement
	// facturable est repris au passage suivant.
	add("@hourly", taskManager.RunSMSBilling)

	// ── Conformité caisse (lot B) ────────────────────────────────────────────
	// Clôtures fiscales journalières, mensuelles et annuelles scellées
	// (docs/attestation-conformite-02-lot-B-brief.md). Idempotent entre
	// instances ; rattrapage initial : cmd/backfill_fiscal_closures.
	add("@hourly", taskManager.RunFiscalClosures)
	// Archives fiscales mensuelles (lot D) : une par mois clos, une seule
	// instance à la fois, rattrapage des mois passés compris
	// (docs/attestation-conformite-05-lot-D-brief.md).
	add("@hourly", taskManager.RunFiscalArchives)
	// Export comptable (PDF) du mois entier, généré à la clôture fiscale
	// mensuelle de chaque établissement et listé dans le popup « Export
	// comptable » du back-office (docs/EXPORT_COMPTABLE_MODES_CLOTURE.md).
	add("@hourly", taskManager.RunAccountingExports)
	// Synchronisation comptable : envoie au logiciel de comptabilité de chaque
	// établissement connecté (Pennylane…) l'écriture de ventes de chaque
	// clôture fiscale journalière (docs/accounting-sync.md). Placée après
	// RunFiscalClosures : elle lit les clôtures qu'elle vient d'écrire.
	add("@hourly", taskManager.RunAccountingSync)

	// ── Marketplaces ─────────────────────────────────────────────────────────
	// Réveils par compte Deliveroo : ouverture du site, republication du menu
	// modifié, alignement des disponibilités (docs/deliveroo-menu-sync.md).
	// Chaque passage ne traite que les comptes dont le réveil est échu.
	add("@every 1m", taskManager.RunDeliverooWakeups)
	// Réveils par compte Uber Eats : republication du menu modifié, alignement
	// des disponibilités, filet de sécurité (docs/ubereats-menu-sync.md).
	add("@every 1m", taskManager.RunUberEatsWakeups)

	// ── Justificatifs de versement ───────────────────────────────────────────
	// Relevé de versement + facture de commission de chaque payout Stripe payé
	// (docs/payouts-justificatifs.md). Le webhook payout.paid met le payout en
	// file ; cette tâche le traite, et retente toutes les heures tant que Stripe
	// n'a pas fini de rapprocher les lignes du payout.
	add("@hourly", taskManager.RunPayoutDocuments)
	// Facture de commission et récapitulatif de chaque mois, émis à partir du 3 :
	// indépendants du rythme des virements.
	add("@hourly", taskManager.RunCommissionInvoices)
	// Facture Stripe de chaque paiement d'abonnement, envoyée au restaurateur
	// (le webhook invoice.paid met la facture en file).
	add("@hourly", taskManager.RunSubscriptionInvoiceDocuments)

	// ── RBAC ─────────────────────────────────────────────────────────────────
	// Réconcilie le rôle admin de chaque établissement avec le catalogue de
	// permissions — un ajout au catalogue n'a plus besoin d'un lancement manuel
	// de cmd/seed_system_roles (voir docs/decisions.md, RBAC lot 10 : la
	// dépendance manuelle avait laissé 29/30 rôles admin de staging incomplets
	// plus d'une semaine). Idempotent, cadence horaire comme les autres tâches
	// de fond de ce poids.
	add("@hourly", taskManager.ReconcileSystemRolePermissions)

	// ── Assistant ────────────────────────────────────────────────────────────
	// Apprentissage autonome des synonymes (docs/assistant.md) : promotion,
	// rétrogradation et passage en global, à partir des signaux de l'heure.
	add("@hourly", taskManager.RunAssistantLearning)

	// ── Sécurité ─────────────────────────────────────────────────────────────
	// Chaque nuit à 4h30 : purge des demandes de réinitialisation de mot de passe.
	// 4h30 et non 4h pour ne pas tomber en même temps que la purge upsell le 1er
	// du mois — deux DELETE simultanés se disputeraient l'unique connexion DB.
	add("30 4 * * *", taskManager.CleanupExpiredPasswordResets)

	// ── Self-onboarding (LOT A Semaine 2, Chantier 6a) ──────────────────────
	// Chaque nuit à 4h45 : purge des sessions de signup de plus de 30 jours.
	// 4h45 pour rester dans le même créneau creux que les autres tâches de
	// sécurité/maintenance de nuit (3h-5h), sans coïncider avec elles.
	add("45 4 * * *", taskManager.CleanupExpiredSignupSessions)

	// Chaque nuit à 4h50 : purge des refresh tokens de borne et d'écran CDS
	// révoqués ou expirés depuis plus de 30 jours (une ligne par rotation).
	add("50 4 * * *", taskManager.CleanupDeadDeviceTokens)

	// ── Logs de requêtes API ─────────────────────────────────────────────────
	// Chaque nuit à 5h : purge des lignes api_request_logs plus vieilles que
	// apiRequestLogRetentionDays (30 jours). Quotidienne et non mensuelle : une
	// purge mensuelle laissait la table monter jusqu'à rétention + 30 jours.
	add("0 5 * * *", taskManager.CleanupOldRequestLogs)
	add("30 5 * * *", taskManager.CleanupOldDiagnosticEvents)
	// Assistant : texte libre retiré après 90 jours, purge après 400 jours (RGPD).
	add("40 5 * * *", taskManager.CleanupAssistantData)
	// Mesure d'audience ScanNOrder : conservation 25 mois (CNIL, exemption de consentement).
	add("45 5 * * *", taskManager.CleanupOldAudienceEvents)

	// ── Référencement ScanNOrder ─────────────────────────────────────────────
	// Pages établissement et hubs modifiés (carte, référencement) signalés aux
	// moteurs IndexNow — Bing, Yahoo… (docs/scannorder-seo.md). Sans
	// INDEXNOW_KEY (staging), ne fait rien.
	add("@every 15m", taskManager.RunIndexNow)
	// Demandes d'avis Google par e-mail, 1 h 30 après la clôture des commandes
	// ScanNOrder, de 9 h à 21 h heure de l'établissement (docs/scannorder-seo.md).
	add("@every 15m", taskManager.RunReviewRequests)
	// Fidélité : annonce des récompenses émises et rappel avant leur fin, du
	// lundi au samedi de 9 h à 20 h, pour les établissements qui les ont
	// activés (docs/fidelite-parcours-et-cadeaux.md §11).
	add("@every 15m", taskManager.RunLoyaltyMessages)

	// ── Alerte à l'équipe ────────────────────────────────────────────────────
	// Erreurs de diagnostic_events (panique rattrapée, envoi échoué, Stripe…)
	// envoyées par e-mail à OPS_ALERT_EMAIL, regroupées, sans re-signaler un
	// même groupe pendant 6 h (docs/robustesse-alertes.md). Sans la variable,
	// ne fait rien.
	add("@every 15m", taskManager.RunOpsAlerts)

	// Démarrage du Cron en arrière-plan
	c.Start()
	log.Info("✅ Système CRON démarré (toutes tâches actives, protégées par SkipIfStillRunning + Recover)")

	startOrderCoursesLoop(taskManager)
}

// startOrderCoursesLoop envoie les suites programmées toutes les 5 s (délai
// après la suite précédente, ou fin des 5 s d'annulation de « Réclamer »).
// Boucle dédiée plutôt qu'une entrée cron : le logger cron verbeux écrirait
// deux lignes toutes les 5 s. Les passages sont séquentiels (jamais deux en
// parallèle) ; une panique est rattrapée et signalée, puis la boucle repart.
func startOrderCoursesLoop(taskManager *tasks.TasksManager) {
	const interval = 5 * time.Second
	// Une panique est rattrapée et signalée par safego.Loop, qui relance la
	// boucle (attente 1 s, 2 s, 4 s…, 30 s au plus).
	safego.Loop("tasks.order_courses", func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			taskManager.FireDueOrderCourses()
		}
	})
}
