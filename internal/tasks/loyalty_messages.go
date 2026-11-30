package tasks

import (
	"context"
	"time"

	"welloresto-api/internal/fiscal"
	"welloresto-api/internal/modules/loyaltymessages"

	"go.uber.org/zap"
)

const (
	loyaltyMessagesRunBudget = 4 * time.Minute
	// loyaltyMessagesTaskLock : une seule instance envoie à la fois, pour
	// qu'aucun client ne reçoive deux fois le même message.
	loyaltyMessagesTaskLock = "loyalty:messages-task"
)

// LoyaltyMessagesRunner envoie les messages de fidélité dus
// (loyaltymessages.Service).
type LoyaltyMessagesRunner interface {
	Run(ctx context.Context) (loyaltymessages.RunResult, error)
}

// RunLoyaltyMessages : toutes les 15 minutes (docs/fidelite-parcours-et-cadeaux.md
// §11). Annonce des récompenses émises et rappel avant leur fin, pour les
// établissements qui les ont activés.
func (tm *TasksManager) RunLoyaltyMessages() {
	if tm.LoyaltyMessages == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), loyaltyMessagesRunBudget)
	defer cancel()

	release, ok, err := fiscal.TryLock(ctx, tm.DB, loyaltyMessagesTaskLock)
	if err != nil {
		tm.logError("[CRON] RunLoyaltyMessages: verrou de tâche échoué", zap.Error(err))
		return
	}
	if !ok {
		tm.logDebug("[CRON] RunLoyaltyMessages: une autre instance envoie les messages")
		return
	}
	defer release()

	res, err := tm.LoyaltyMessages.Run(ctx)
	if loyaltymessages.IsConfigError(err) {
		tm.logDebug("[CRON] RunLoyaltyMessages: SCANNORDER_BASE_URL ou moyen d'envoi absent")
		return
	}
	if err != nil {
		tm.logError("[CRON] RunLoyaltyMessages: lecture des récompenses échouée", zap.Error(err))
		return
	}
	if res.Sent+res.Skipped+res.Failed > 0 {
		tm.logInfo("[CRON] RunLoyaltyMessages: terminé",
			zap.Int("envoyes", res.Sent), zap.Int("ecartes", res.Skipped), zap.Int("echecs", res.Failed))
	}
}
