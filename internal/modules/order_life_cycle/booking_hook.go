package order_life_cycle

import (
	"context"
	"fmt"
	"strings"

	"welloresto-api/internal/diagnostics"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"

	"go.uber.org/zap"
)

// Étapes du crochet réservation (diagnostic booking_hook_failed).
const (
	bookingHookStageCreate = "create"
	bookingHookStageUpdate = "update"

	// KindBookingHookFailed : la commande est enregistrée, mais son lien avec
	// la réservation de la table (et le client de celle-ci) n'a pas pu être posé.
	KindBookingHookFailed = "booking_hook_failed"
)

// attachOrderToBooking lie la commande à la réservation de sa table
// (docs/reservation-client-commande.md §4). Appelé après l'enregistrement de
// la commande : une erreur, même une panique, n'est que journalisée et
// enregistrée (alerte équipe), jamais renvoyée à la caisse.
func (s *OrdersLifeCycleService) attachOrderToBooking(ctx context.Context, stage, merchantID, orderID string, locationIDs []string) {
	if s.bookingsSvc == nil || len(locationIDs) == 0 || orderID == "" {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			recordBookingHookFailure(ctx, stage, orderID, fmt.Errorf("panic: %v", r))
		}
	}()
	if err := s.bookingsSvc.AttachOrderToBooking(ctx, merchantID, orderID, locationIDs); err != nil {
		recordBookingHookFailure(ctx, stage, orderID, err)
	}
}

func recordBookingHookFailure(ctx context.Context, stage, orderID string, err error) {
	logger.FromContext(ctx).Error("booking hook failed",
		zap.String("stage", stage), zap.String("order_id", orderID), zap.Error(err))
	diagnostics.Record(ctx, diagnostics.Event{
		Kind:        KindBookingHookFailed,
		Severity:    diagnostics.SeverityError,
		SubjectType: "order",
		SubjectID:   orderID,
		Data:        map[string]any{"stage": stage, "error": diagnostics.SafeError(err)},
	})
}

// orderRequestLocationIDs : tables d'une commande reçue de la caisse.
func orderRequestLocationIDs(locations []models.OrderLocation) []string {
	ids := make([]string, 0, len(locations))
	for _, l := range locations {
		if id := strings.TrimSpace(l.LocationID); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// orderLocationIDs : tables d'une commande lue en base.
func orderLocationIDs(locations []models.Location) []string {
	ids := make([]string, 0, len(locations))
	for _, l := range locations {
		if id := strings.TrimSpace(l.LocationID); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// sameIDSet : mêmes identifiants, ordre et doublons ignorés.
func sameIDSet(a, b []string) bool {
	set := make(map[string]bool, len(a))
	for _, id := range a {
		set[id] = true
	}
	other := make(map[string]bool, len(b))
	for _, id := range b {
		if !set[id] {
			return false
		}
		other[id] = true
	}
	return len(set) == len(other)
}
