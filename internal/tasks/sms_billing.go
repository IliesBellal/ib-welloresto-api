package tasks

import (
	"context"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/fiscal"
	"welloresto-api/internal/modules/smsbilling"

	"go.uber.org/zap"
)

const (
	// smsBillingRunBudget borne un passage horaire.
	smsBillingRunBudget = 10 * time.Minute
	// smsBillingTaskLock : une seule instance facture à la fois.
	smsBillingTaskLock = "sms-billing:invoice-items-task"
)

// RunSMSBilling ajoute à la facture d'abonnement Stripe de chaque
// établissement sa consommation SMS du mois écoulé (docs/sms-facturation.md),
// à partir des SMS de janvier 2027. Horaire et rejouable : un mois en attente
// d'un abonnement facturable est facturé dès que l'abonnement l'est.
func (tm *TasksManager) RunSMSBilling() {
	if tm.SMSBillingService == nil {
		tm.logError("[CRON] RunSMSBilling: service de facturation SMS indisponible")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), smsBillingRunBudget)
	defer cancel()

	release, ok, err := fiscal.TryLock(ctx, tm.DB, smsBillingTaskLock)
	if err != nil {
		tm.logError("[CRON] RunSMSBilling: verrou de tâche échoué", zap.Error(err))
		return
	}
	if !ok {
		tm.logDebug("[CRON] RunSMSBilling: une autre instance facture les SMS")
		return
	}
	defer release()

	res, err := tm.SMSBillingService.Run(ctx, time.Now(), smsbilling.StartMonth)
	if dbx.IsMissingSchema(err) {
		tm.logWarn("[CRON] RunSMSBilling: migrations 252/253 non jouées, aucun SMS facturé", zap.Error(err))
		return
	}
	if err != nil {
		tm.logError("[CRON] RunSMSBilling: lecture de la consommation échouée", zap.Error(err))
		return
	}
	if res.Billed+res.Failed > 0 {
		tm.logInfo("[CRON] RunSMSBilling: terminé",
			zap.Int("factures", res.Billed), zap.Int64("montant_centimes_ht", res.Amount),
			zap.Int("en_attente", res.Deferred), zap.Int("exclus", res.Excluded), zap.Int("echecs", res.Failed))
	}
}
