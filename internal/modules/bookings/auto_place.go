package bookings

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"welloresto-api/internal/helpers"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore"
)

// Bouton « Placement automatique » de la caisse et du back-office
// (docs/reservation-tables-v2.md §4.4) : place une réservation comme le
// ferait la réservation en ligne, réorganisation comprise (jamais de
// déplacement le jour même). Les tables choisies par le personnel ne sont
// jamais retirées : il faut d'abord les enlever.

var (
	errAutoPlaceCovers = &TableModeError{http.StatusConflict, "table_mode_off",
		"Le placement automatique demande le mode « tables »."}
	errAutoPlaceStaff = &TableModeError{http.StatusConflict, "staff_tables",
		"Cette réservation a des tables choisies par l'équipe : retirez-les d'abord."}
	errAutoPlaceStatus = &TableModeError{http.StatusConflict, "not_confirmed",
		"Seule une réservation confirmée peut être placée automatiquement."}
)

// AutoPlaceResult : réservation relue et résultat du placement.
type AutoPlaceResult struct {
	Booking        *Booking `json:"booking"`
	Placed         bool     `json:"placed"`
	NeedsPlacement bool     `json:"needs_placement"`
	Moved          int      `json:"moved"`
}

func (s *BookingsService) AutoPlaceBooking(ctx context.Context, token, bookingID string) (*AutoPlaceResult, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if bookingcore.ReadTableMode(ctx, s.db, user.MerchantID) != bookingcore.TableModeTables {
		return nil, errAutoPlaceCovers
	}
	booking, err := s.repo.GetBookingByID(ctx, user.MerchantID, bookingID)
	if err != nil {
		return nil, err
	}
	if bookingcore.NormalizeLegacyStatus(booking.Status) != bookingcore.StatusConfirmed {
		return nil, errAutoPlaceStatus
	}
	auto := bookingcore.AutoAssignedTables(ctx, s.db, booking.BookingID)
	for _, l := range booking.Locations {
		if !auto[l.LocationID] {
			return nil, errAutoPlaceStaff
		}
	}
	out := bookingcore.PlaceBooking(bookingcore.WithPlacementTrigger(ctx, "manual"), s.db, user.MerchantID, booking.BookingID)
	s.broadcastBookingsUpdated(user.MerchantID)
	reloaded, err := s.GetBookingByID(ctx, token, booking.BookingID)
	if err != nil {
		return nil, err
	}
	return &AutoPlaceResult{
		Booking:        reloaded,
		Placed:         len(out.Placed) > 0 || out.Kept,
		NeedsPlacement: out.NeedsPlacement,
		Moved:          out.Moved,
	}, nil
}

// AutoPlaceBooking : POST /bookings/{booking_id}/auto-place.
func (h *BookingsHandler) AutoPlaceBooking(w http.ResponseWriter, r *http.Request) {
	token := helpers.ExtractToken(r)
	if strings.TrimSpace(token) == "" {
		models.SendJSON(w, http.StatusUnauthorized, "bookings", "auto_place", map[string]string{"error": "missing_token"})
		return
	}
	res, err := h.svc.AutoPlaceBooking(r.Context(), token, chi.URLParam(r, "booking_id"))
	if err != nil {
		if sendTableModeError(w, "auto_place", err) {
			return
		}
		models.SendErrorJSON(w, "bookings", "auto_place", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "bookings", "auto_place", res)
}
