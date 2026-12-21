package bookings

import (
	"context"
	"database/sql"
	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/customerbookings"
	"welloresto-api/internal/modules/bookingcore"

	"go.uber.org/zap"
)

type BookingFetcher struct {
	database *sql.DB
	log      *zap.Logger
}

func NewBookingFetcher(db *sql.DB, log *zap.Logger) *BookingFetcher {
	return &BookingFetcher{database: db, log: log}
}

func (f *BookingFetcher) FetchAndBuildBookings(ctx context.Context, req *BookingObjectRequest) ([]Booking, error) {
	db := dbx.GetDB(ctx, f.database)

	//-----------------------------------------------------
	// MAIN BOOKING QUERY
	//-----------------------------------------------------
	rows, err := db.QueryContext(ctx, `
        SELECT
            b.booking_id, b.order_id, b.booking_number, b.status, b.party_size,
            c.customer_id, b.sequence_number,
            c.customer_name, c.customer_tel, c.customer_email, b.comment,
            b.booking_date_from, b.booking_date_to, b.creation_date,
            c.customer_nb_orders, ` + customerbookings.CountSQL("c.customer_id") + `, bs.code,
            m.fullName AS business_name, m.address, m.timezone,
            bs.default_booking_duration, COALESCE(m.logo_url, ''),
            CASE
                WHEN u.user_id IS NOT NULL THEN u.name
                ELSE b.created_by
            END AS created_by,
            COALESCE((to_jsonb(b)->>'needs_placement')::boolean, FALSE)
        FROM bookings b
        INNER JOIN merchant m ON b.merchant_id = ` + bkgCastChar("m.id") + `
        INNER JOIN bookings_settings bs ON bs.merchant_id = b.merchant_id
        INNER JOIN customer c ON c.customer_id = b.customer_id
        LEFT JOIN users u ON u.user_id = b.created_by
        WHERE b.merchant_id = ?
          AND (` + bkgCastChar("?") + ` IS NULL OR b.booking_id = ?)
          AND (` + bkgCastChar("?") + ` IS NULL OR b.booking_number = ?)
          AND (
                (` + bkgCastChar("?") + ` IS NULL OR ` + bkgCastChar("?") + ` IS NULL)
                OR b.booking_date_from BETWEEN ? AND ?
              )
          AND (b.status <> '` + bookingcore.StatusAwaitingGuarantee + `'
               OR ` + bkgCastChar("?") + ` IS NOT NULL OR ` + bkgCastChar("?") + ` IS NOT NULL)
        ORDER BY b.booking_date_from
    `,
		req.MerchantID,
		req.BookingID, req.BookingID,
		req.BookingNumber, req.BookingNumber,
		req.BookingDateFrom, req.BookingDateTo,
		req.BookingDateFrom, req.BookingDateTo,
		// Liste du personnel : sans les réservations qui attendent la carte de
		// leur client (docs/reservation-empreinte.md §3.2) ; une réservation
		// demandée par son identifiant ou son numéro est toujours rendue.
		req.BookingID, req.BookingNumber,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type RawBooking struct {
		Booking Booking
		Code    string
	}

	var rawBookings []RawBooking

	for rows.Next() {
		var r RawBooking
		var date_from, date_to, creation_date sql.NullTime

		err := rows.Scan(
			&r.Booking.BookingID,
			new(interface{}), // order_id unused
			&r.Booking.BookingNumber,
			&r.Booking.Status,
			&r.Booking.PartySize,
			&r.Booking.Customer.CustomerID,
			&r.Booking.SequenceNumber,
			&r.Booking.Customer.CustomerName,
			&r.Booking.Customer.CustomerTel,
			&r.Booking.Customer.CustomerEmail,
			&r.Booking.Comment,

			&date_from,
			&date_to,
			&creation_date,

			&r.Booking.Customer.CustomerNbOrders,
			&r.Booking.Customer.CustomerNbBookings,
			&r.Code,
			&r.Booking.Merchant.BusinessName,
			&r.Booking.Merchant.Address.Address,
			&r.Booking.Merchant.Timezone,
			&r.Booking.Merchant.DefaultBookingDuration,
			&r.Booking.Merchant.LogoURL,
			&r.Booking.CreatedBy,
			&r.Booking.NeedsPlacement,
		)
		// Erreur lue avant les dates : un Scan en échec les laisse nulles.
		if err != nil {
			return nil, err
		}

		// NULL (booking_date_to du flux public legacy) = 0, au lieu d'un
		// panic nil-pointer sur NullTimePtr(...).UTC().
		r.Booking.BookingDateFrom = nullTimeUnix(date_from)
		r.Booking.BookingDateTo = nullTimeUnix(date_to)
		r.Booking.CreationDate = nullTimeUnix(creation_date)

		// build access link (like PHP)
		r.Booking.AccessLink = "https://reserve.welloresto.fr/restaurant/" + r.Code + "/" + r.Booking.BookingNumber

		rawBookings = append(rawBookings, r)
	}

	//-----------------------------------------------------
	// LOCATIONS QUERY
	//-----------------------------------------------------
	locRows, err := db.QueryContext(ctx, `
        SELECT
            b.booking_id,
            l.location_id,
            l.location_name,
            l.location_desc,
            COALESCE(to_jsonb(bl)->>'assigned_by', 'staff')
        FROM bookings b
        INNER JOIN booked_location bl ON bl.booking_id = b.booking_id
        INNER JOIN locations l ON l.location_id = bl.location_id
        WHERE b.merchant_id = ?
          AND (` + bkgCastChar("?") + ` IS NULL OR b.booking_id = ?)
          AND (` + bkgCastChar("?") + ` IS NULL OR b.booking_number = ?)
          AND (
                (` + bkgCastChar("?") + ` IS NULL OR ` + bkgCastChar("?") + ` IS NULL)
                OR b.booking_date_from BETWEEN ? AND ?
              )
    `,
		req.MerchantID,
		req.BookingID, req.BookingID,
		req.BookingNumber, req.BookingNumber,
		req.BookingDateFrom, req.BookingDateTo,
		req.BookingDateFrom, req.BookingDateTo,
	)
	if err != nil {
		return nil, err
	}
	defer locRows.Close()

	// group by booking_id
	locationsByBooking := make(map[string][]BookingLocation)

	for locRows.Next() {
		var l BookingLocation
		// locations.location_desc est nullable (les tables créées depuis
		// l'éditeur de plan n'ont pas de description) : un NULL ne se lit pas
		// dans un string et faisait échouer toute réservation placée dessus.
		var desc sql.NullString

		err := locRows.Scan(
			&l.BookingID,
			&l.LocationID,
			&l.LocationName,
			&desc,
			&l.AssignedBy,
		)
		if err != nil {
			return nil, err
		}
		l.LocationDesc = desc.String

		locationsByBooking[l.BookingID] = append(locationsByBooking[l.BookingID], l)
	}

	//-----------------------------------------------------
	// FINAL BUILD
	//-----------------------------------------------------

	bookings := make([]Booking, 0, len(rawBookings))
	for _, r := range rawBookings {
		r.Booking.Locations = locationsByBooking[r.Booking.BookingID]
		bookings = append(bookings, r.Booking)
	}

	f.log.Info("FetchAndBuildBookings END",
		zap.Int("count", len(bookings)),
	)

	return bookings, nil
}

func nullTimeUnix(t sql.NullTime) int64 {
	if !t.Valid {
		return 0
	}
	return t.Time.UTC().Unix()
}
