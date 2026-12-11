package locations

import (
	"context"
	"database/sql"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore"

	"go.uber.org/zap"
)

// loadCurrentBookings renseigne Location.CurrentBooking : la réservation qui
// occupe la table maintenant, avec son client (docs/reservation-client-commande.md
// §1 et §3). Même règle que bookings.FindBookingForOrderTables, qui lie la
// commande côté serveur : confirmed, ou seated sans commande liée, de 30 min
// avant le début à 30 min après la fin prévue ; entre deux, le début le plus
// proche.
//
// GET /locations est la route du plan de salle de la caisse : une erreur ici
// laisse current_booking vide, elle ne fait jamais échouer la réponse.
func (r *LocationsRepository) loadCurrentBookings(ctx context.Context, merchantID string, locMap map[string]*models.Location) {
	if len(locMap) == 0 {
		return
	}
	endExpr := locEndOfBooking("b")
	rows, err := dbx.GetDB(ctx, r.db).QueryContext(ctx, `
		SELECT DISTINCT ON (bl.location_id)
			CAST(bl.location_id AS TEXT), CAST(b.booking_id AS TEXT), b.booking_number, b.status, b.party_size,
			b.booking_date_from, `+endExpr+`,
			CAST(c.customer_id AS TEXT), COALESCE(c.customer_name, ''),
			COALESCE(c.customer_first_name, ''), COALESCE(c.customer_last_name, ''),
			COALESCE(c.customer_tel, ''), COALESCE(c.customer_email, '')
		FROM booked_location bl
		JOIN bookings b ON b.booking_id = bl.booking_id
		LEFT JOIN customer c ON c.customer_id = b.customer_id AND c.merchant_id = b.merchant_id
		WHERE b.merchant_id = ?
		  AND (b.status = ? OR (b.status = ? AND b.order_id IS NULL))
		  AND b.booking_date_from - INTERVAL '30 minutes' <= now()
		  AND `+endExpr+` + INTERVAL '30 minutes' >= now()
		ORDER BY bl.location_id, ABS(EXTRACT(EPOCH FROM (now() - b.booking_date_from)))`,
		merchantID, bookingcore.StatusConfirmed, bookingcore.StatusSeated)
	if err != nil {
		logger.FromContext(ctx).Warn("current_booking non chargé", zap.Error(err))
		return
	}
	defer rows.Close()

	for rows.Next() {
		var (
			locID, bookingID, number, status, name, first, last, phone, email string
			partySize                                                         int
			from, to                                                          time.Time
			customerID                                                        sql.NullString
		)
		if err := rows.Scan(&locID, &bookingID, &number, &status, &partySize, &from, &to,
			&customerID, &name, &first, &last, &phone, &email); err != nil {
			logger.FromContext(ctx).Warn("current_booking illisible", zap.Error(err))
			return
		}
		loc, ok := locMap[locID]
		if !ok {
			continue
		}
		current := &models.LocationBooking{
			BookingID:         bookingID,
			BookingNumber:     number,
			PartySize:         partySize,
			StartsAt:          from.UTC().Format(time.RFC3339),
			EndsAt:            to.UTC().Format(time.RFC3339),
			CustomerName:      name,
			Status:            status,
			CustomerFirstName: first,
			CustomerLastName:  last,
			CustomerPhone:     phone,
			CustomerEmail:     email,
		}
		if customerID.Valid && customerID.String != "" {
			id := customerID.String
			current.CustomerID = &id
		}
		loc.CurrentBooking = current
	}
	if err := rows.Err(); err != nil {
		logger.FromContext(ctx).Warn("current_booking interrompu", zap.Error(err))
	}
}
