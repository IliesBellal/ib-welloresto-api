package reservation

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/modules/bookingwidget"
	"welloresto-api/internal/modules/customers"
	"welloresto-api/internal/modules/openinghours"
	settingspkg "welloresto-api/internal/modules/planning/settings"
	"welloresto-api/internal/utils/dbutils"

	"go.uber.org/zap"
)

// ReservationRepository définit le contrat pour l'accès aux données
type ReservationRepository interface {
	GetMerchantByQR(ctx context.Context, qr string) (*Merchant, error)
	GetOperationHoursByQR(ctx context.Context, qr string) ([]OperationHour, error)
	GetOperationRanges(ctx context.Context, merchantID string, dayOfWeek int, requestedDate string) ([]OperationRange, error)
	HasVacationOverlap(ctx context.Context, merchantID string, rangeStart, rangeEnd time.Time) (bool, error)
	GetBookedCapacity(ctx context.Context, merchantID string, requestedDate string) ([]bookingcore.IntervalBooking, error)
	GetBookedCapacityExcludingBooking(ctx context.Context, merchantID string, requestedDate string, excludeBookingNumber string) ([]bookingcore.IntervalBooking, error)
	GetBookingDurationRules(ctx context.Context, merchantID string) ([]bookingcore.DurationRule, error)
	FindExistingActiveBookingWarning(ctx context.Context, merchantID, phone, startDate string) (bool, error)
	GetCustomerByPhone(ctx context.Context, phone string, merchantID string) (*CustomerData, error)
	GetRewards(ctx context.Context, customerID string) ([]Reward, error)
	CreateBooking(ctx context.Context, b *BookingRequest) (int64, error)
	GetBookingByNumber(ctx context.Context, bookingNumber string, merchantID string) (*BookingData, error)
	UpdateBooking(ctx context.Context, b *BookingData) error
	CancelBookingDB(ctx context.Context, bookingNumber string) error
	CancelBookingPublic(ctx context.Context, merchantID, bookingNumber string) error
	CreateBookingTransaction(ctx context.Context, req *BookingRequest) (string, error)
	GetBookingCustomerContact(ctx context.Context, bookingNumber, merchantID string) (name, email, phone string, err error)
	// WithCapacityLock : bookingcore.WithCapacityLock sur la base du
	// repository (docs/robustesse-alertes.md, A4).
	WithCapacityLock(ctx context.Context, merchantID string, fn func(txCtx context.Context) error) error
	// Mode « tables » (docs/reservation-tables.md §5, §6) : jeu de données
	// des créneaux (nil = mode couverts) et placement à la confirmation.
	TablesForAvailability(ctx context.Context, merchantID string, from, to time.Time, exclude string) *bookingcore.TableSnapshot
	PlaceBooking(ctx context.Context, merchantID, bookingID string) bookingcore.PlacementOutcome
	// LoadBlocks : blocages ponctuels d'un jour local (AAAA-MM-JJ),
	// docs/reservation-tables-v2.md §6.
	LoadBlocks(ctx context.Context, merchantID, day string) []bookingcore.Block
	// RecordAttribution : origine de la réservation (canal, source, site ;
	// docs/reservation-widget.md §7.2), dans la transaction de sa création ;
	// jamais d'échec.
	RecordAttribution(ctx context.Context, a bookingwidget.Attribution)
	// LogEvent : journal de la réservation (booking_events), best-effort.
	LogEvent(ctx context.Context, e bookingevents.Event)
}

type reservationRepository struct {
	database        *sql.DB
	customerUpdater *customers.CustomersRepository
}

// NewReservationRepository instancie le repository
func NewReservationRepository(db *sql.DB) ReservationRepository {
	return &reservationRepository{
		database:        db,
		customerUpdater: customers.NewCustomerRepository(db),
	}
}

func (r *reservationRepository) GetMerchantByQR(ctx context.Context, qr string) (*Merchant, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	// merchant.id is an integer identity while bookings_settings.merchant_id /
	// merchant_parameters.merchant_id are varchar (merchant_id is carried as a
	// string everywhere else in the Go code, see 12-merchant-id-unification.md)
	// — MySQL implicitly casts across the join, Postgres requires an explicit
	// one, and CAST syntax itself differs per dialect (CHAR vs TEXT).
	joinCast := "CAST(m.id AS CHAR)"
	if dbx.ActiveDialect() == dbx.Postgres {
		joinCast = "CAST(m.id AS TEXT)"
	}
	// COALESCE requires matching types: auto_accept_reserve_bookings,
	// cancelable_by_customer and sms_enabled are boolean columns, so the
	// fallback literal must be boolean too (0/1 would error on Postgres).
	query := fmt.Sprintf(`
		SELECT
			m.id, m.timezone, m.merchantTel, m.street_number, m.street, m.zip_code, m.city, m.handicap_access, m.logo_url, m.fullName as business_name,
			COALESCE(bs.default_booking_duration, 90), COALESCE(bs.slot_interval_minutes, 15), COALESCE(bs.auto_accept_reserve_bookings, false),
			COALESCE(bs.reserve_maximum_party_size, 8), COALESCE(bs.reserve_minimum_party_size, 1),
			COALESCE(bs.last_booking_offset_minutes, 60), COALESCE(bs.overbooking_percent, 0), COALESCE(bs.max_booking_horizon_days, 90),
			COALESCE(bs.pending_expiration_hours, 24), COALESCE(bs.min_booking_notice_minutes, 60),
			COALESCE(bs.cancelable_by_customer, true), COALESCE(bs.cancel_booking_limit_offset_hours, 48), COALESCE(bs.first_booking_offset_minutes, 0),
			COALESCE(bs.sms_enabled, false),
			mp.primary_color, mp.text_color_on_primary_color
		FROM bookings_settings bs
		INNER JOIN merchant m ON bs.merchant_id = %[1]s
		INNER JOIN merchant_parameters mp ON mp.merchant_id = %[1]s
		WHERE bs.code = ?`, joinCast)

	var m Merchant

	err := db.QueryRowContext(ctx, query, qr).Scan(
		&m.MerchantID, &m.Timezone, &m.Phone, &m.Address.StreetNumber, &m.Address.Street, &m.Address.ZipCode, &m.Address.City,
		&m.HandicapAccess, &m.LogoURL, &m.BusinessName,
		&m.DefaultBookingDuration, &m.SlotIntervalMinutes, &m.AutoAcceptReserveBookings, &m.ReserveMaximumPartySize, &m.ReserveMinimumPartySize, &m.LastBookingOffsetMinutes, &m.OverbookingPercent, &m.MaxBookingHorizonDays,
		&m.PendingExpirationHours, &m.MinBookingNoticeMinutes,
		&m.CancelableByCustomer, &m.CancelBookingLimitOffsetHours, &m.FirstBookingOffsetMinutes,
		&m.SMSEnabled,
		&m.Design.PrimaryColor, &m.Design.TextColorOnPrimaryColor,
	)

	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil // Retourne nil si non trouvé
		}
		log.Error(err.Error())
		return nil, err
	}

	return &m, nil
}

// GetBookingCustomerContact retourne les coordonnées client (nom, email,
// téléphone) associées à une réservation, indépendamment de ce que le corps
// de la requête publique contient — utilisé pour notifier modification et
// annulation même quand le client n'a pas renvoyé ses coordonnées.
func (r *reservationRepository) GetBookingCustomerContact(ctx context.Context, bookingNumber, merchantID string) (name, email, phone string, err error) {
	db := dbx.GetDB(ctx, r.database)

	var n, e, p sql.NullString
	err = db.QueryRowContext(ctx, `
		SELECT c.customer_name, c.customer_email, c.customer_tel
		FROM bookings b
		INNER JOIN customer c ON c.customer_id = b.customer_id
		WHERE b.booking_number = ? AND b.merchant_id = ?
		LIMIT 1
	`, bookingNumber, merchantID).Scan(&n, &e, &p)
	if err != nil {
		return "", "", "", err
	}
	return n.String, e.String, p.String, nil
}

func (r *reservationRepository) GetOperationHoursByQR(ctx context.Context, qr string) ([]OperationHour, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	query := fmt.Sprintf(`
		SELECT
			hoo.day_of_week_from,
			hoo.day_of_week_to,
			hoo.hour_from,
			hoo.hour_to,
			`+openinghours.BookingsEnabledSQL("hoo")+`
		FROM hours_of_operation hoo
		INNER JOIN bookings_settings bs ON bs.merchant_id = hoo.merchant_id
		WHERE bs.code = ?
		  AND bs.enabled = true
		  AND hoo.enabled = true
		  AND (hoo.valid_from IS NULL OR hoo.valid_from <= %[1]s)
		  AND (hoo.valid_to IS NULL OR hoo.valid_to >= %[1]s)
		ORDER BY hoo.day_of_week_from, hoo.hour_from;`, dbx.UTCNow())

	rows, err := db.QueryContext(ctx, query, qr)
	if err != nil {
		log.Error(err.Error())
		return nil, err
	}
	defer rows.Close()

	var hours []OperationHour
	for rows.Next() {
		var h OperationHour
		if err := rows.Scan(&h.DayOfWeek, &h.DayOfWeekTo, &h.HourFrom, &h.HourTo, &h.BookingsEnabled); err != nil {
			log.Error(err.Error())
			return nil, err
		}
		hours = append(hours, h)
	}

	return hours, rows.Err()
}

func (r *reservationRepository) GetOperationRanges(ctx context.Context, merchantID string, dayOfWeek int, requestedDate string) ([]OperationRange, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	query := `
		SELECT id, hour_from, hour_to, booking_capacity, first_booking_time, last_booking_time
		FROM hours_of_operation hoo
		WHERE merchant_id = ?
		  AND enabled = true
		  AND ` + openinghours.BookingsEnabledSQL("hoo") + `
		  AND (
				(day_of_week_from <= day_of_week_to AND ? BETWEEN day_of_week_from AND day_of_week_to)
				OR
				(day_of_week_from > day_of_week_to AND (? >= day_of_week_from OR ? <= day_of_week_to))
			  )
		  AND (valid_from IS NULL OR valid_from <= ?)
		  AND (valid_to IS NULL OR valid_to >= ?)`

	rows, err := db.QueryContext(ctx, query, merchantID, dayOfWeek, dayOfWeek, dayOfWeek, requestedDate, requestedDate)
	if err != nil {
		log.Error(err.Error())
		return nil, err
	}
	defer rows.Close()

	var ranges []OperationRange
	for rows.Next() {
		var o OperationRange
		err := rows.Scan(&o.ID, &o.HourFrom, &o.HourTo, &o.BookingCapacity, &o.FirstBookingTime, &o.LastBookingTime)
		if err != nil {
			log.Error(err.Error())
			return nil, err
		}
		ranges = append(ranges, o)
	}
	return ranges, nil
}

// HasVacationOverlap indique si [rangeStart, rangeEnd) (heure locale du
// marchand) chevauche une periode de vacances active — utilisee pour bloquer
// les disponibilites de reservation en ligne, meme mecanisme que
// pos.GetPOSStatus/scannorder.GetMerchantStatus pour le statut temps reel.
func (r *reservationRepository) HasVacationOverlap(ctx context.Context, merchantID string, rangeStart, rangeEnd time.Time) (bool, error) {
	return settingspkg.NewRepository(r.database).ResolveVacationRangeOverlap(ctx, merchantID, rangeStart, rangeEnd)
}

func (r *reservationRepository) LoadBlocks(ctx context.Context, merchantID, day string) []bookingcore.Block {
	return bookingcore.LoadBlocks(ctx, r.database, merchantID, day)
}

func (r *reservationRepository) GetBookedCapacity(ctx context.Context, merchantID string, requestedDate string) ([]bookingcore.IntervalBooking, error) {
	return r.getBookedCapacity(ctx, merchantID, requestedDate, "")
}

func (r *reservationRepository) GetBookedCapacityExcludingBooking(ctx context.Context, merchantID string, requestedDate string, excludeBookingNumber string) ([]bookingcore.IntervalBooking, error) {
	return r.getBookedCapacity(ctx, merchantID, requestedDate, excludeBookingNumber)
}

func (r *reservationRepository) getBookedCapacity(ctx context.Context, merchantID string, requestedDate string, excludeBookingNumber string) ([]bookingcore.IntervalBooking, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)
	dayStart := requestedDate + " 00:00:00"
	dayEndTime, _ := time.Parse("2006-01-02 15:04:05", dayStart)
	dayEnd := dayEndTime.Add(24 * time.Hour).Format("2006-01-02 15:04:05")

	impliedEndExpr := "booking_date_from + INTERVAL COALESCE(booking_duration, 90) MINUTE"
	if dbx.ActiveDialect() == dbx.Postgres {
		impliedEndExpr = "booking_date_from + (COALESCE(booking_duration, 90) * interval '1 minute')"
	}
	query := fmt.Sprintf(`
		SELECT party_size, booking_date_from, booking_date_to, booking_duration, status
		FROM bookings
		WHERE booking_date_from < ?
		  AND COALESCE(booking_date_to, %s) > ?
		  AND merchant_id = ?
		  AND (? = '' OR booking_number <> ?)
	`, impliedEndExpr)

	rows, err := db.QueryContext(ctx, query, dayEnd, dayStart, merchantID, excludeBookingNumber, excludeBookingNumber)
	if err != nil {
		log.Error(err.Error())
		return nil, err
	}
	defer rows.Close()

	bookings := []bookingcore.IntervalBooking{}
	for rows.Next() {
		var booking bookingcore.IntervalBooking
		var status string
		if err := rows.Scan(&booking.PartySize, &booking.StartDate, &booking.EndDate, &booking.DurationMinutes, &status); err != nil {
			log.Error(err.Error())
			return nil, err
		}
		if !bookingcore.IsActiveForConflict(status) {
			continue
		}
		bookings = append(bookings, booking)
	}
	return bookings, nil
}

func (r *reservationRepository) GetBookingDurationRules(ctx context.Context, merchantID string) ([]bookingcore.DurationRule, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	rows, err := db.QueryContext(ctx, `
		SELECT min_party_size, max_party_size, duration_minutes, enabled
		FROM booking_duration_rules
		WHERE merchant_id = ?
		ORDER BY min_party_size, max_party_size
	`, merchantID)
	if err != nil {
		log.Error(err.Error())
		return nil, err
	}
	defer rows.Close()

	rules := []bookingcore.DurationRule{}
	for rows.Next() {
		var rule bookingcore.DurationRule
		if err := rows.Scan(&rule.MinPartySize, &rule.MaxPartySize, &rule.DurationMinutes, &rule.Enabled); err != nil {
			log.Error(err.Error())
			return nil, err
		}
		rules = append(rules, rule)
	}

	return rules, rows.Err()
}

func (r *reservationRepository) FindExistingActiveBookingWarning(ctx context.Context, merchantID, phone, startDate string) (bool, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	row := db.QueryRowContext(ctx, `
		SELECT b.status
		FROM bookings b
		INNER JOIN customer c ON c.customer_id = b.customer_id
		WHERE b.merchant_id = ?
		  AND c.customer_tel = ?
		  AND b.booking_date_from = ?
		ORDER BY b.booking_id DESC
		LIMIT 1
	`, merchantID, phone, startDate)

	var status string
	if err := row.Scan(&status); err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		log.Error(err.Error())
		return false, err
	}

	normalized := bookingcore.NormalizeLegacyStatus(status)
	return normalized == bookingcore.StatusPending || normalized == bookingcore.StatusConfirmed, nil
}

func (r *reservationRepository) GetCustomerByPhone(ctx context.Context, phone string, merchantID string) (*CustomerData, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	query := `
		SELECT c.customer_id
		FROM customer c 
		INNER JOIN merchant_parameters mp on mp.merchant_id = c.merchant_id
		WHERE c.customer_tel = ? AND c.enabled = true AND c.merchant_id = ?`

	var c CustomerData
	err := db.QueryRowContext(ctx, query, phone, merchantID).Scan(&c.CustomerID)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		log.Error(err.Error())
		return nil, err
	}
	return &c, nil
}

func (r *reservationRepository) GetRewards(ctx context.Context, customerID string) ([]Reward, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	query := `
		SELECT cr.reward_id, cr.loyalty_program_id, cr.creation_date, cr.reward_type, cr.reward_value
		FROM customer_rewards cr
		WHERE cr.customer_id = ? AND cr.usage_date IS NULL`

	rows, err := db.QueryContext(ctx, query, customerID)
	if err != nil {
		log.Error(err.Error())
		return nil, err
	}
	defer rows.Close()

	var rewards []Reward
	for rows.Next() {
		var rw Reward
		rows.Scan(&rw.RewardID, &rw.LoyaltyProgramID, &rw.CreationDate, &rw.RewardType, &rw.RewardValue)
		rewards = append(rewards, rw)
	}
	return rewards, nil
}

// Simulation de l'insertion (à adapter selon ta table 'bookings')
func (r *reservationRepository) CreateBooking(ctx context.Context, b *BookingRequest) (int64, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	query := `INSERT INTO bookings (merchant_id, customer_id, booking_date_from, booking_date_to, party_size, status, created_by)
	          VALUES (?, ?, ?, ?, ?, ?, ?)`
	id, err := db.InsertReturningID(ctx, query, "booking_id",
		b.MerchantID, b.Customer.CustomerID, b.Booking.StartDate, b.Booking.EndDate,
		b.Booking.PartySize, b.Booking.Status, b.CreatedBy)
	if err != nil {
		log.Error(err.Error())
		return 0, err
	}
	return id, nil
}

func (r *reservationRepository) GetBookingByNumber(ctx context.Context, bookingNumber string, merchantID string) (*BookingData, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	query := `
		SELECT booking_id, booking_number, merchant_id, booking_date_from, booking_date_to, booking_duration, party_size, comment, status, sequence_number
		FROM bookings
		WHERE booking_number = ? AND merchant_id = ?`

	var b BookingData
	var err error

	row := db.QueryRowContext(ctx, query, bookingNumber, merchantID)
	err = row.Scan(&b.BookingID, &b.BookingNumber, &b.MerchantID, &b.StartDate, &b.EndDate, &b.DurationMinutes, &b.PartySize, &b.Comment, &b.Status, &b.SequenceNumber)

	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		log.Error(err.Error())
		return nil, err
	}
	return &b, nil
}

func (r *reservationRepository) UpdateBooking(ctx context.Context, b *BookingData) error {
	db := dbx.GetDB(ctx, r.database)

	// Couverts et note modifiés par le client : jusqu'ici seuls la date et le
	// statut étaient écrits, le reste était perdu sans message. Couverts à 0
	// ou note absente : inchangés.
	var comment interface{}
	if b.Comment != nil {
		comment = strings.TrimSpace(*b.Comment)
	}
	query := `
		UPDATE bookings
		SET booking_date_from = ?, booking_date_to = ?, status = ?,
		    party_size = CASE WHEN CAST(? AS integer) > 0 THEN CAST(? AS integer) ELSE party_size END,
		    comment = COALESCE(CAST(? AS text), comment),
		    sequence_number = sequence_number + 1
		WHERE booking_id = ?`

	_, err := db.ExecContext(ctx, query, b.StartDate, b.EndDate, b.Status, b.PartySize, b.PartySize, comment, b.BookingID)
	return err
}

func (r *reservationRepository) LogEvent(ctx context.Context, e bookingevents.Event) {
	if err := bookingevents.NewRepository(r.database).Log(ctx, e); err != nil {
		logger.FromContext(ctx).Warn("booking event log failed", zap.String("event_type", e.EventType), zap.Error(err))
	}
}

func (r *reservationRepository) CancelBookingDB(ctx context.Context, bookingNumber string) error {
	db := dbx.GetDB(ctx, r.database)

	query := fmt.Sprintf(`
		UPDATE bookings
		SET status = 'CANCELED', deletion_date = %s, deletion_reason_id = '9'
		WHERE booking_number = ?`, dbx.UTCNow())
	_, err := db.ExecContext(ctx, query, bookingNumber)
	return err
}

// CreateBookingTransaction gère la récupération du client et l'insertion de
// la réservation. L'insertion elle-même est déléguée à bookingcore.CreateBooking,
// partagée avec le flux staff (/bookings), et tourne dans une vraie
// transaction SQL (dbutils.RunInTx).
func (r *reservationRepository) CreateBookingTransaction(ctx context.Context, req *BookingRequest) (string, error) {
	// req.Booking.StartDate/EndDate sont déjà convertis en UTC par
	// CreateReservation (service.go) avant l'appel à cette méthode — les
	// reparser avec le fuseau marchand ici les traiterait à tort comme de
	// l'heure locale et appliquerait une deuxième conversion (bug constaté :
	// une résa demandée à 19h heure marchand se retrouvait stockée à 17h
	// UTC au lieu de 17h... UTC était déjà correct, seul le second parse en
	// heure locale la décalait encore de -2h). time.UTC ici est un simple
	// parse sans conversion, symétrique de bookingcore.CreateBooking qui
	// fait le seul UTC() nécessaire sur StartLocal/EndLocal.
	start, err := time.ParseInLocation("2006-01-02 15:04:05", req.Booking.StartDate, time.UTC)
	if err != nil {
		return "", err
	}
	end, err := time.ParseInLocation("2006-01-02 15:04:05", req.Booking.EndDate, time.UTC)
	if err != nil {
		return "", err
	}

	// comment est facultatif (omitempty) : le déréférencer sans contrôle
	// faisait paniquer une réservation envoyée sans commentaire.
	var comment *string
	if req.Booking.Comment != nil {
		comment = stringPtr(*req.Booking.Comment)
	}

	bookingID, bookingNumber, err := bookingcore.CreateBooking(ctx, r.database, r.customerUpdater, bookingcore.CreateBookingParams{
		MerchantID: req.MerchantID,
		// 'widget' pour le parcours affiché dans le widget, 'web' sinon.
		Source:     bookingwidget.NormalizeChannel(req.Channel),
		CreatedBy:  req.CreatedBy,
		Status:     bookingcore.NormalizeLegacyStatus(req.Booking.Status),
		PartySize:  req.Booking.PartySize,
		Comment:    comment,
		StartLocal: start,
		EndLocal:   end,
		Customer: bookingcore.CustomerUpsert{
			CustomerName:      stringPtr(req.Customer.CustomerName),
			CustomerFirstName: stringPtr(req.Customer.CustomerFirstName),
			CustomerLastName:  stringPtr(req.Customer.CustomerLastName),
			CustomerTel:       stringPtr(req.Customer.CustomerTel),
			CustomerEmail:     stringPtr(req.Customer.CustomerEmail),
		},
	})
	if err != nil {
		return "", err
	}

	req.Booking.BookingNumber = bookingNumber
	return bookingID, nil
}

func (r *reservationRepository) WithCapacityLock(ctx context.Context, merchantID string, fn func(txCtx context.Context) error) error {
	return bookingcore.WithCapacityLock(ctx, r.database, merchantID, fn)
}

func (r *reservationRepository) TablesForAvailability(ctx context.Context, merchantID string, from, to time.Time, exclude string) *bookingcore.TableSnapshot {
	return bookingcore.TablesForAvailability(ctx, r.database, merchantID, from, to, exclude)
}

func (r *reservationRepository) PlaceBooking(ctx context.Context, merchantID, bookingID string) bookingcore.PlacementOutcome {
	return bookingcore.PlaceBooking(ctx, r.database, merchantID, bookingID)
}

func (r *reservationRepository) RecordAttribution(ctx context.Context, a bookingwidget.Attribution) {
	sctx := dbutils.WithSavepoints(ctx)
	err := dbutils.Isolated(sctx, func() error { return bookingwidget.InsertAttribution(sctx, r.database, a) })
	if err != nil && !dbx.IsMissingSchema(err) {
		logger.FromContext(ctx).Warn("booking attribution failed", zap.String("booking_id", a.BookingID), zap.Error(err))
	}
}

func (r *reservationRepository) CancelBookingPublic(ctx context.Context, merchantID, bookingNumber string) error {
	db := dbx.GetDB(ctx, r.database)

	_, err := db.ExecContext(ctx, `
		UPDATE bookings
		SET status = ?, cancelled_by = ?, deletion_reason_id = NULL
		WHERE booking_number = ? AND merchant_id = ?`,
		bookingcore.StatusCancelled, bookingcore.ResolveCancellationActor("customer", ""), bookingNumber, merchantID,
	)
	return err
}

func stringPtr(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}
