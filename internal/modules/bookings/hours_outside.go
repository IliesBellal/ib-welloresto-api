package bookings

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/openinghours"
)

// Réservations à venir hors des horaires d'ouverture
// (docs/reservation-tables-v2.md §1) : affichées par l'écran des horaires
// d'ouverture après un enregistrement. Rien n'est annulé ni déplacé : le
// restaurateur décide (rappeler le client, garder la réservation…).

// outsideHoursLimit : au-delà, la liste est tronquée (Truncated = true).
const outsideHoursLimit = 200

// outsideHoursHorizon : réservations regardées à partir de maintenant.
const outsideHoursHorizon = 400 * 24 * time.Hour

// OutsideHoursBooking : une réservation dont l'heure d'arrivée ne tombe dans
// aucune plage d'ouverture.
type OutsideHoursBooking struct {
	BookingID     string `json:"booking_id"`
	BookingNumber string `json:"booking_number"`
	// Start : heure d'arrivée, heure locale de l'établissement
	// ("2006-01-02 15:04").
	Start        string `json:"start"`
	PartySize    int    `json:"party_size"`
	CustomerName string `json:"customer_name"`
	Status       string `json:"status"`
}

type OutsideHoursResult struct {
	Bookings  []OutsideHoursBooking `json:"bookings"`
	Truncated bool                  `json:"truncated"`
}

type hoursSlot struct {
	slot      openinghours.Slot
	validFrom *time.Time
	validTo   *time.Time
}

// slotsValidAt : plages dont la période de validité (valid_from / valid_to,
// timestamptz) contient l'instant t.
func slotsValidAt(slots []hoursSlot, t time.Time) []openinghours.Slot {
	out := make([]openinghours.Slot, 0, len(slots))
	for _, s := range slots {
		if s.validFrom != nil && s.validFrom.After(t) {
			continue
		}
		if s.validTo != nil && s.validTo.Before(t) {
			continue
		}
		out = append(out, s.slot)
	}
	return out
}

// startsInsideOpening : l'arrivée start tombe-t-elle dans une plage
// d'ouverture (plages qui passent minuit comprises) ?
func startsInsideOpening(slots []hoursSlot, start time.Time, loc *time.Location) bool {
	valid := slotsValidAt(slots, start)
	return len(openinghours.OpenRanges(valid, start, start.Add(time.Second), loc)) > 0
}

func (r *BookingsRepository) ListBookingsOutsideOpening(ctx context.Context, merchantID string, now time.Time) (*OutsideHoursResult, error) {
	db := dbx.GetDB(ctx, r.database)

	loc, err := r.loadMerchantLocation(ctx, merchantID)
	if err != nil {
		return nil, err
	}

	rows, err := db.QueryContext(ctx, `
		SELECT day_of_week_from, day_of_week_to,
			CAST(hour_from AS CHAR(8)), CAST(hour_to AS CHAR(8)),
			valid_from, valid_to
		FROM hours_of_operation
		WHERE merchant_id = ? AND enabled = TRUE`, merchantID)
	if err != nil {
		return nil, err
	}
	var slots []hoursSlot
	for rows.Next() {
		var s hoursSlot
		var vf, vt sql.NullTime
		if err := rows.Scan(&s.slot.DayOfWeekFrom, &s.slot.DayOfWeekTo, &s.slot.HourFrom, &s.slot.HourTo, &vf, &vt); err != nil {
			rows.Close()
			return nil, err
		}
		if vf.Valid {
			v := vf.Time
			s.validFrom = &v
		}
		if vt.Valid {
			v := vt.Time
			s.validTo = &v
		}
		slots = append(slots, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	bkRows, err := db.QueryContext(ctx, `
		SELECT b.booking_id::text, COALESCE(b.booking_number, ''), b.booking_date_from, b.party_size,
			COALESCE(c.customer_name, ''), b.status
		FROM bookings b
		LEFT JOIN customer c ON c.customer_id = b.customer_id
		WHERE b.merchant_id = ?
		  AND b.status IN (`+bookingcore.ActiveStatusesSQL+`)
		  AND b.booking_date_from >= ? AND b.booking_date_from < ?
		ORDER BY b.booking_date_from, b.booking_id`,
		merchantID, now.UTC(), now.Add(outsideHoursHorizon).UTC())
	if err != nil {
		return nil, err
	}
	defer bkRows.Close()

	result := &OutsideHoursResult{Bookings: []OutsideHoursBooking{}}
	for bkRows.Next() {
		var b OutsideHoursBooking
		var start time.Time
		if err := bkRows.Scan(&b.BookingID, &b.BookingNumber, &start, &b.PartySize, &b.CustomerName, &b.Status); err != nil {
			return nil, err
		}
		if startsInsideOpening(slots, start, loc) {
			continue
		}
		if len(result.Bookings) >= outsideHoursLimit {
			result.Truncated = true
			break
		}
		b.Start = start.In(loc).Format("2006-01-02 15:04")
		result.Bookings = append(result.Bookings, b)
	}
	return result, bkRows.Err()
}

func (s *BookingsService) ListBookingsOutsideOpening(ctx context.Context) (*OutsideHoursResult, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	return s.repo.ListBookingsOutsideOpening(ctx, user.MerchantID, time.Now())
}

// GetBookingsOutsideOpening : GET /bookings/settings/hours/outside.
func (h *BookingsHandler) GetBookingsOutsideOpening(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(helpers.ExtractToken(r)) == "" {
		models.SendJSON(w, http.StatusUnauthorized, "bookings", "get_outside_hours", map[string]string{"error": "missing_token"})
		return
	}
	result, err := h.svc.ListBookingsOutsideOpening(r.Context())
	if err != nil {
		models.SendErrorJSON(w, "bookings", "get_outside_hours", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "bookings", "get_outside_hours", map[string]interface{}{
		"status":    "1",
		"bookings":  result.Bookings,
		"truncated": result.Truncated,
	})
}
