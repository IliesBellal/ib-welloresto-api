package bookings

import (
	"context"
	"net/http"
	"strings"
	"time"

	"go.uber.org/zap"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore"
)

// Mode « tables » côté personnel (docs/reservation-tables.md §6.3, §8, §9) :
// suggestion de tables, pastille « à placer », interrupteur et passe
// d'activation.

// TableModeError : refus de l'interrupteur, présenté tel quel (Message).
type TableModeError struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *TableModeError) Error() string { return e.Code }

var errTableModeNotReady = &TableModeError{http.StatusUnprocessableEntity, "table_mode_not_ready",
	"Dessinez vos tables et leurs places dans le plan de salle avant d'activer le placement automatique."}

// attachSuggestedTables : pour une réservation sans table ou « à placer »,
// les tables que proposerait le moteur (personnel : tables réservées au
// passage comprises). Rien en mode couverts ou en cas d'erreur.
func (s *BookingsService) attachSuggestedTables(ctx context.Context, merchantID string, b *Booking) {
	if b == nil || (len(b.Locations) > 0 && !b.NeedsPlacement) {
		return
	}
	status := bookingcore.NormalizeLegacyStatus(b.Status)
	if status != bookingcore.StatusConfirmed && status != bookingcore.StatusPending {
		return
	}
	start, end := time.Unix(b.BookingDateFrom, 0).UTC(), time.Unix(b.BookingDateTo, 0).UTC()
	if !end.After(start) {
		return
	}
	b.SuggestedLocationIDs = bookingcore.SuggestTables(ctx, s.db, merchantID, b.BookingID, start, end, b.PartySize)
}

// attachNeedsPlacement : pastille « À placer » des réservations listées.
// Requête à part, sans effet sur la liste si elle échoue.
func (s *BookingsService) attachNeedsPlacement(ctx context.Context, merchantID string, items []BookingListItem) {
	if len(items) == 0 {
		return
	}
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.BookingID)
	}
	flags := bookingcore.NeedsPlacementSet(ctx, s.db, merchantID, ids)
	for i := range items {
		items[i].NeedsPlacement = flags[items[i].BookingID]
	}
}

// attachTableMode : mode et contrôle de préparation dans les réglages.
func (s *BookingsService) attachTableMode(ctx context.Context, merchantID string, settings *BookingSettings) {
	if settings == nil {
		return
	}
	settings.TableMode = bookingcore.ReadTableMode(ctx, s.db, merchantID)
	readiness := bookingcore.ReadTableModeReadiness(ctx, s.db, merchantID)
	settings.TableModeReadiness = &readiness
	settings.TableFillMode = s.repo.ReadFillMode(ctx, merchantID)
	// Plus de surréservation (docs/reservation-tables-v2.md §3).
	settings.OverbookingPercent = 0
	if settings.TableMode == bookingcore.TableModeTables {
		// Capacité calculée à partir des tables : l'avertissement « capacité
		// supérieure aux places » ne s'applique pas.
		settings.CapacityWarning = false
		settings.TableSeats = settings.PhysicalCapacity
	}
}

// applyTableMode écrit l'interrupteur (§8). Activation : plan utilisable
// exigé, puis passe unique qui marque « à placer » les réservations
// confirmées à venir sans table (aucune n'est déplacée).
func (s *BookingsService) applyTableMode(ctx context.Context, merchantID, mode string) (*TableModeActivation, error) {
	current := bookingcore.ReadTableMode(ctx, s.db, merchantID)
	if mode == current {
		return nil, nil
	}
	if mode == bookingcore.TableModeTables && !bookingcore.ReadTableModeReadiness(ctx, s.db, merchantID).Ready {
		return nil, errTableModeNotReady
	}
	if err := s.repo.SetTableMode(ctx, merchantID, mode); err != nil {
		if mode == bookingcore.TableModeCovers && dbx.IsMissingSchema(err) {
			return nil, nil // déjà en couverts, faute de migration
		}
		return nil, err
	}
	if mode != bookingcore.TableModeTables {
		return nil, nil
	}
	n, err := bookingcore.MarkUnplacedBookings(ctx, s.db, merchantID)
	if err != nil && s.log != nil {
		s.log.Warn("table mode activation pass failed", zap.String("merchant_id", merchantID), zap.Error(err))
	}
	return &TableModeActivation{NeedsPlacement: n}, nil
}

// validTableMode : "covers" ou "tables" (nil = inchangé).
func validTableMode(mode *string) (string, error) {
	if mode == nil {
		return "", nil
	}
	m := strings.TrimSpace(*mode)
	if m != bookingcore.TableModeCovers && m != bookingcore.TableModeTables {
		return "", models.ErrInvalidInput
	}
	return m, nil
}

// SetTableMode écrit le mode sur la ligne de réglages lue partout (la plus
// ancienne).
func (r *BookingsRepository) SetTableMode(ctx context.Context, merchantID, mode string) error {
	_, err := dbx.GetDB(ctx, r.database).ExecContext(ctx, `
		UPDATE bookings_settings SET table_mode = ?
		WHERE id = (SELECT id FROM bookings_settings WHERE merchant_id = ? ORDER BY id LIMIT 1)`, mode, merchantID)
	return err
}
