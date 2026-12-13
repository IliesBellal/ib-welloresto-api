package tasks

import (
	"context"
	"time"

	"welloresto-api/internal/fiscal"

	"go.uber.org/zap"
)

// Empreinte bancaire des réservations (docs/reservation-empreinte.md §5.4,
// §9) : abandon de la carte, rattrapage des prélèvements, échéances.

const (
	bookingGuaranteesRunBudget = 4 * time.Minute
	// bookingGuaranteesTaskLock : une seule instance traite les empreintes à
	// la fois (plusieurs instances relanceraient les mêmes appels Stripe).
	bookingGuaranteesTaskLock = "booking-guarantees-task"
	// bookingGuaranteesAutoChargeLock : verrou à part pour les prélèvements
	// automatiques, lancés à la même cadence que le rattrapage (un verrou
	// commun ferait sauter l'une des deux tâches à chaque passage).
	bookingGuaranteesAutoChargeLock = "booking-guarantees-auto-charge"
)

// BookingGuaranteesRunner : tâches du module bookingguarantee.
type BookingGuaranteesRunner interface {
	ExpireAwaiting(ctx context.Context)
	Reconcile(ctx context.Context)
	ExpireDaily(ctx context.Context)
	AutoCharge(ctx context.Context)
}

// ExpireAwaitingGuarantees : toutes les 5 min. Réservations dont la carte n'a
// pas été enregistrée 15 min après la dernière session : annulées.
func (tm *TasksManager) ExpireAwaitingGuarantees() {
	tm.runBookingGuarantees("ExpireAwaitingGuarantees", func(ctx context.Context) {
		tm.BookingGuarantees.ExpireAwaiting(ctx)
	})
}

// ReconcileBookingGuarantees : toutes les 10 min. Prélèvements sans réponse
// relus chez Stripe, commandes de frais manquantes recréées.
func (tm *TasksManager) ReconcileBookingGuarantees() {
	tm.runBookingGuarantees("ReconcileBookingGuarantees", func(ctx context.Context) {
		tm.BookingGuarantees.Reconcile(ctx)
	})
}

// AutoChargeBookingGuarantees : toutes les 10 min. Frais prélevés
// automatiquement à l'heure prévue (§19), annonces en retard rattrapées.
func (tm *TasksManager) AutoChargeBookingGuarantees() {
	tm.runBookingGuaranteesLocked("AutoChargeBookingGuarantees", bookingGuaranteesAutoChargeLock, func(ctx context.Context) {
		tm.BookingGuarantees.AutoCharge(ctx)
	})
}

// ExpireBookingGuarantees : chaque jour à 4 h 30. Cartes dont l'échéance est
// passée, ou dont la réservation n'en a plus besoin, supprimées.
func (tm *TasksManager) ExpireBookingGuarantees() {
	tm.runBookingGuarantees("ExpireBookingGuarantees", func(ctx context.Context) {
		tm.BookingGuarantees.ExpireDaily(ctx)
	})
}

func (tm *TasksManager) runBookingGuarantees(name string, run func(ctx context.Context)) {
	tm.runBookingGuaranteesLocked(name, bookingGuaranteesTaskLock, run)
}

func (tm *TasksManager) runBookingGuaranteesLocked(name, lock string, run func(ctx context.Context)) {
	if tm.BookingGuarantees == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), bookingGuaranteesRunBudget)
	defer cancel()

	release, ok, err := fiscal.TryLock(ctx, tm.DB, lock)
	if err != nil {
		tm.logError("[CRON] "+name+": verrou de tâche échoué", zap.Error(err))
		return
	}
	if !ok {
		tm.logDebug("[CRON] " + name + ": une autre tâche d'empreinte est en cours")
		return
	}
	defer release()
	run(ctx)
}
