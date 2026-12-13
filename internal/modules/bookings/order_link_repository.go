package bookings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore"
)

// Lien entre une commande ouverte sur des tables et la réservation (ou
// l'entrée de liste d'attente) installée sur l'une d'elles
// (docs/reservation-client-commande.md, §1 et §4).

// orderLinkMarginMinutes : tolérance autour de la réservation, avant son début
// (arrivée en avance) et après sa fin prévue (repas qui se prolonge).
const orderLinkMarginMinutes = 30

func inPlaceholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// FindBookingForOrderTables cherche la réservation qui occupe l'une des tables
// maintenant : confirmed, ou seated sans commande liée, dont la plage
// [début − 30 min ; fin prévue + 30 min] contient l'heure actuelle. Entre deux
// candidates, celle dont le début est le plus proche. ("", "", nil) si aucune.
func (r *BookingsRepository) FindBookingForOrderTables(ctx context.Context, merchantID string, locationIDs []string) (bookingID, status string, err error) {
	if len(locationIDs) == 0 {
		return "", "", nil
	}
	args := make([]interface{}, 0, len(locationIDs)+3)
	for _, id := range locationIDs {
		args = append(args, id)
	}
	args = append(args, merchantID, bookingcore.StatusConfirmed, bookingcore.StatusSeated)

	margin := fmt.Sprintf("INTERVAL '%d' MINUTE", orderLinkMarginMinutes)
	query := `
        SELECT b.booking_id, b.status
        FROM bookings b
        INNER JOIN booked_location bl ON bl.booking_id = b.booking_id
        WHERE bl.location_id IN (` + inPlaceholders(len(locationIDs)) + `)
          AND b.merchant_id = ?
          AND (b.status = ? OR (b.status = ? AND b.order_id IS NULL))
          AND b.booking_date_from - ` + margin + ` <= ` + dbx.UTCNow() + `
          AND ` + bkgEndOfBooking("b") + ` + ` + margin + ` >= ` + dbx.UTCNow() + `
        GROUP BY b.booking_id, b.status, b.booking_date_from
        ORDER BY ` + bkgAbsSecondsFromNow("b.booking_date_from") + ` ASC
        LIMIT 1`

	err = dbx.GetDB(ctx, r.database).QueryRowContext(ctx, query, args...).Scan(&bookingID, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	return bookingID, status, err
}

// OrderHasBooking : une réservation est déjà liée à la commande.
func (r *BookingsRepository) OrderHasBooking(ctx context.Context, merchantID, orderID string) (bool, error) {
	var exists bool
	err := dbx.GetDB(ctx, r.database).QueryRowContext(ctx, `
        SELECT EXISTS (SELECT 1 FROM bookings WHERE merchant_id = ? AND order_id = ?)
    `, merchantID, orderID).Scan(&exists)
	return exists, err
}

// SetBookingOrder lie la commande à une réservation déjà installée (seated)
// sans changer son statut. Faux si une autre commande l'a prise entre-temps.
func (r *BookingsRepository) SetBookingOrder(ctx context.Context, merchantID, bookingID, orderID string) (bool, error) {
	res, err := dbx.GetDB(ctx, r.database).ExecContext(ctx, `
        UPDATE bookings
        SET order_id = ?
        WHERE booking_id = ? AND merchant_id = ? AND order_id IS NULL
    `, orderID, bookingID, merchantID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetBookingNoShow marque la réservation absente et la détache de sa commande :
// une réservation notée installée à tort (commande d'un autre groupe sur sa
// table) rend la commande, qui ne la terminera pas à sa clôture.
func (r *BookingsRepository) SetBookingNoShow(ctx context.Context, merchantID, bookingID string) error {
	_, err := dbx.GetDB(ctx, r.database).ExecContext(ctx, `
        UPDATE bookings
        SET status = ?, order_id = NULL
        WHERE booking_id = ? AND merchant_id = ?
    `, bookingcore.StatusNoShow, bookingID, merchantID)
	return err
}

// GetOrderCustomerID : client de la commande ("" si aucun).
func (r *BookingsRepository) GetOrderCustomerID(ctx context.Context, merchantID, orderID string) (string, error) {
	var customerID sql.NullString
	err := dbx.GetDB(ctx, r.database).QueryRowContext(ctx, `
        SELECT CAST(customer_id AS TEXT) FROM orders WHERE order_id = ? AND merchant_id = ?
    `, orderID, merchantID).Scan(&customerID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return customerID.String, err
}

// GetBookingCustomerID : client de la réservation ("" si absente).
func (r *BookingsRepository) GetBookingCustomerID(ctx context.Context, merchantID, bookingID string) (string, error) {
	var customerID sql.NullString
	err := dbx.GetDB(ctx, r.database).QueryRowContext(ctx, `
        SELECT CAST(customer_id AS TEXT) FROM bookings WHERE booking_id = ? AND merchant_id = ?
    `, bookingID, merchantID).Scan(&customerID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return customerID.String, err
}

// FindSeatedWaitlistForOrderTables cherche une entrée de liste d'attente
// installée sur l'une des tables depuis moins de 30 minutes, avec un client,
// pas encore donnée à une commande. ("", "", nil) si aucune.
// Colonnes de la migration 237 : erreur dbx.IsMissingSchema tant qu'elle
// n'est pas jouée (l'appelant saute alors la liste d'attente).
func (r *BookingsRepository) FindSeatedWaitlistForOrderTables(ctx context.Context, merchantID string, locationIDs []string) (waitlistID, customerID string, err error) {
	if len(locationIDs) == 0 {
		return "", "", nil
	}
	args := make([]interface{}, 0, len(locationIDs)+2)
	args = append(args, merchantID, bookingcore.WaitlistSeated)
	for _, id := range locationIDs {
		args = append(args, id)
	}
	err = dbx.GetDB(ctx, r.database).QueryRowContext(ctx, `
        SELECT id, customer_id
        FROM booking_waitlist
        WHERE merchant_id = ? AND status = ?
          AND location_id IN (`+inPlaceholders(len(locationIDs))+`)
          AND order_id IS NULL
          AND customer_id IS NOT NULL AND customer_id <> ''
          AND seated_at >= now() - INTERVAL '30 minutes'
        ORDER BY seated_at DESC
        LIMIT 1
    `, args...).Scan(&waitlistID, &customerID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	return waitlistID, customerID, err
}

// LinkWaitlistToOrder retient la commande sur l'entrée de liste d'attente
// (une seule fois). Faux si une autre commande l'a prise entre-temps.
func (r *BookingsRepository) LinkWaitlistToOrder(ctx context.Context, merchantID, waitlistID, orderID string) (bool, error) {
	res, err := dbx.GetDB(ctx, r.database).ExecContext(ctx, `
        UPDATE booking_waitlist SET order_id = ?
        WHERE merchant_id = ? AND id = ? AND order_id IS NULL
    `, orderID, merchantID, waitlistID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// AttachCustomerToOrder pose le client sur la commande si elle n'en a pas.
// customerID doit être numérique (orders.customer_id est un entier).
func (r *BookingsRepository) AttachCustomerToOrder(ctx context.Context, merchantID, orderID string, customerID int64) (bool, error) {
	res, err := dbx.GetDB(ctx, r.database).ExecContext(ctx, `
        UPDATE orders SET customer_id = ?
        WHERE order_id = ? AND merchant_id = ? AND customer_id IS NULL
          AND EXISTS (SELECT 1 FROM customer c WHERE c.customer_id = ? AND c.merchant_id = ?)
    `, customerID, orderID, merchantID, customerID, merchantID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SeatWaitlistEntryAt passe l'entrée à seated en retenant l'heure et, si elle
// est donnée, la table. Erreur dbx.IsMissingSchema tant que la migration 237
// n'est pas jouée (l'appelant retombe sur SetWaitlistStatus).
func (r *BookingsRepository) SeatWaitlistEntryAt(ctx context.Context, merchantID, id string, locationID *string) error {
	var loc interface{}
	if locationID != nil {
		loc = *locationID
	}
	res, err := dbx.GetDB(ctx, r.database).ExecContext(ctx, `
        UPDATE booking_waitlist
        SET status = ?, seated_at = now(),
            location_id = COALESCE(CAST(? AS integer), location_id)
        WHERE merchant_id = ? AND id = ?
    `, bookingcore.WaitlistSeated, loc, merchantID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return models.ErrNotFound
	}
	return nil
}
