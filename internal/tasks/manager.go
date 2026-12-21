package tasks

import (
	"context"
	"database/sql"
	"log"
	aicache "welloresto-api/internal/ai/cache"
	"welloresto-api/internal/fiscalarchive"
	"welloresto-api/internal/infrastructure/mailer"
	stripeclient "welloresto-api/internal/infrastructure/stripe"
	"welloresto-api/internal/modules/bookings"
	dunningModule "welloresto-api/internal/modules/dunning"
	"welloresto-api/internal/modules/order_life_cycle"
	payoutsModule "welloresto-api/internal/modules/payouts"
	accountingSyncModule "welloresto-api/internal/modules/accountingsync"
	deliverooModule "welloresto-api/internal/modules/deliveroo"
	accountingExportModule "welloresto-api/internal/modules/pos/accounting"
	ubereatsModule "welloresto-api/internal/modules/ubereats"
	smsBillingModule "welloresto-api/internal/modules/smsbilling"
	subscriptionInvoicesModule "welloresto-api/internal/modules/subscriptioninvoices"
	subscriptionsModule "welloresto-api/internal/modules/subscriptions"
	upsellModule "welloresto-api/internal/modules/upsell"

	"go.uber.org/zap"
)

// TasksManager centralise toutes les dépendances nécessaires aux tâches CRON
type TasksManager struct {
	// CustomerAccounts : relances des ardoises (SendCustomerAccountReminders).
	// Nil tant que SetupRoutes ne l'a pas branché.
	CustomerAccounts CustomerAccountReminderRunner

	DB             *sql.DB
	EmailService   *mailer.Service
	OrderService   *order_life_cycle.OrdersLifeCycleService
	StripeService  *stripeclient.StripeManager
	BookingService *bookings.BookingsService
	AICache        *aicache.Cache
	UpsellRepo     *upsellModule.Repository
	// DunningService — LOT B B2b-1 : cascade d'impayé (RunDunningCascade).
	DunningService *dunningModule.Service
	// SubscriptionsService — LOT B B2c-1 : échéances de trial (RunTrialExpiryCheck).
	SubscriptionsService *subscriptionsModule.Service
	// FiscalArchiveStore — conformité caisse lot D : bucket R2 privé des
	// archives fiscales (RunFiscalArchives). Nil si R2 est indisponible.
	FiscalArchiveStore fiscalarchive.Store
	// PayoutService — justificatifs de versement (RunPayoutDocuments). Nil
	// tant que SetupRoutes ne l'a pas branché.
	PayoutService *payoutsModule.Service
	// SubscriptionInvoiceService — envoi des factures d'abonnement
	// (RunSubscriptionInvoiceDocuments). Nil tant que SetupRoutes ne l'a pas branché.
	SubscriptionInvoiceService *subscriptionInvoicesModule.Service
	// SMSBillingService — consommation SMS ajoutée à la facture d'abonnement
	// (RunSMSBilling). Nil tant que SetupRoutes ne l'a pas branché.
	SMSBillingService *smsBillingModule.Service
	// AccountingSyncService — envoi des écritures de ventes aux logiciels de
	// comptabilité (RunAccountingSync). Nil tant que SetupRoutes ne l'a pas branché.
	AccountingSyncService *accountingSyncModule.Service
	// AccountingExportService — export comptable mensuel automatique
	// (RunAccountingExports). Nil tant que SetupRoutes ne l'a pas branché.
	AccountingExportService *accountingExportModule.AccountingService
	// DeliverooService — réveils par compte (RunDeliverooWakeups). Nil tant que
	// SetupRoutes ne l'a pas branché.
	DeliverooService *deliverooModule.DeliverooService
	// UberEatsService — réveils par compte (RunUberEatsWakeups). Nil tant que
	// SetupRoutes ne l'a pas branché.
	UberEatsService *ubereatsModule.UberEatsService
	// IndexNow — signalement des pages ScanNOrder modifiées (RunIndexNow).
	// Nil tant que SetupRoutes ne l'a pas branché.
	IndexNow IndexNowRunner
	// ReviewRequests — demandes d'avis Google par e-mail (RunReviewRequests).
	// Nil tant que SetupRoutes ne l'a pas branché.
	ReviewRequests ReviewRequestsRunner
	// LoyaltyMessages — annonces et rappels de fidélité (RunLoyaltyMessages).
	// Nil tant que SetupRoutes ne l'a pas branché.
	LoyaltyMessages LoyaltyMessagesRunner
	// BookingGuarantees — empreinte bancaire des réservations
	// (booking_guarantees.go). Nil tant que SetupRoutes ne l'a pas branché.
	BookingGuarantees BookingGuaranteesRunner
	// OpsAlerts — alerte e-mail à l'équipe (RunOpsAlerts,
	// docs/robustesse-alertes.md). Sans destinataire, la tâche ne fait rien.
	OpsAlerts OpsAlertsConfig
	Logger   *zap.Logger
}

// NewTasksManager crée une nouvelle instance du gestionnaire avec les dépendances injectées
func NewTasksManager(
	db *sql.DB,
	email *mailer.Service,
	order *order_life_cycle.OrdersLifeCycleService,
	stripe *stripeclient.StripeManager,
	booking *bookings.BookingsService,
	aiCache *aicache.Cache,
	upsellRepo *upsellModule.Repository,
	dunningService *dunningModule.Service,
	subscriptionsService *subscriptionsModule.Service,
	fiscalArchiveStore fiscalarchive.Store,
	logger *zap.Logger,
) *TasksManager {
	return &TasksManager{
		DB:                   db,
		EmailService:         email,
		OrderService:         order,
		StripeService:        stripe,
		BookingService:       booking,
		AICache:              aiCache,
		UpsellRepo:           upsellRepo,
		DunningService:       dunningService,
		SubscriptionsService: subscriptionsService,
		FiscalArchiveStore:   fiscalArchiveStore,
		Logger:               logger,
	}
}

// logDebug / logInfo / logWarn / logError : wrappers nil-safe autour du
// zap.Logger injecté. Fallback stdlib si le logger est absent, pour qu'aucune
// tâche CRON ne panique ni ne perde ses logs.
func (tm *TasksManager) logDebug(msg string, fields ...zap.Field) {
	if tm.Logger != nil {
		tm.Logger.Debug(msg, fields...)
	}
}

func (tm *TasksManager) logInfo(msg string, fields ...zap.Field) {
	if tm.Logger != nil {
		tm.Logger.Info(msg, fields...)
		return
	}
	log.Println(msg)
}

func (tm *TasksManager) logWarn(msg string, fields ...zap.Field) {
	if tm.Logger != nil {
		tm.Logger.Warn(msg, fields...)
		return
	}
	log.Println(msg)
}

func (tm *TasksManager) logError(msg string, fields ...zap.Field) {
	if tm.Logger != nil {
		tm.Logger.Error(msg, fields...)
		return
	}
	log.Println(msg)
}

func (tm *TasksManager) ExpirePendingBookings() {
	if tm.BookingService == nil {
		tm.logWarn("booking pending expiration skipped: booking service unavailable")
		return
	}

	rows, err := tm.BookingService.ExpirePendingBookings(context.Background())
	if err != nil {
		tm.logError("booking pending expiration failed", zap.Error(err))
		return
	}

	tm.logInfo("booking pending expiration finished", zap.Int64("rows_affected", rows))
}

// ExpireWaitlistNotifications expire les entrées de liste d'attente notified
// dont le délai est dépassé et notifie l'entrée suivante. Même schéma dormant
// que ExpirePendingBookings : tâche prête, activée manuellement dans SetupTasks.
func (tm *TasksManager) ExpireWaitlistNotifications() {
	if tm.BookingService == nil {
		tm.logWarn("waitlist expiration skipped: booking service unavailable")
		return
	}

	rows, err := tm.BookingService.ExpireWaitlistNotifications(context.Background())
	if err != nil {
		tm.logError("waitlist expiration failed", zap.Error(err))
		return
	}

	tm.logInfo("waitlist expiration finished", zap.Int64("rows_affected", rows))
}

// SendBookingReminders envoie le rappel avant service (J-1 par défaut) aux
// réservations confirmed à venir qui n'en ont pas encore reçu. Même schéma
// dormant que les deux autres tâches réservation : prête, activée
// sélectivement dans SetupTasks.
func (tm *TasksManager) SendBookingReminders() {
	if tm.BookingService == nil {
		tm.logWarn("booking reminders skipped: booking service unavailable")
		return
	}

	rows, err := tm.BookingService.SendBookingReminders(context.Background())
	if err != nil {
		tm.logError("booking reminders failed", zap.Error(err))
		return
	}

	tm.logInfo("booking reminders finished", zap.Int64("rows_affected", rows))
}
