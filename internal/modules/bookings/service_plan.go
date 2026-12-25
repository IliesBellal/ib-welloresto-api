package bookings

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/bookingcore/tables"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/modules/openinghours"
)

// Gestion des réservations depuis le back-office
// (docs/reservation-backoffice.md) : journée complète en un appel, calendrier,
// plan de table d'un service (attribution en lot et placement automatique) et
// habitudes du client.

// DayBooking : une réservation de la journée, tout statut sauf celles qui
// attendent la carte de leur client.
type DayBooking struct {
	BookingID       string            `json:"booking_id"`
	BookingNumber   string            `json:"booking_number"`
	Status          string            `json:"status"`
	Source          string            `json:"source"`
	BookingDateFrom int64             `json:"booking_date_from"`
	BookingDateTo   int64             `json:"booking_date_to"`
	PartySize       int               `json:"party_size"`
	Comment         string            `json:"comment"`
	Customer        DayCustomer       `json:"customer"`
	Tables          []BookingLocation `json:"tables"`
	NeedsPlacement  bool              `json:"needs_placement"`
	GuaranteeStatus string            `json:"guarantee_status,omitempty"`
}

// DayCustomer : le client et ses habitudes dans cet établissement. Visits :
// réservations honorées (installées, terminées, ou confirmées et passées sans
// être notées absentes).
type DayCustomer struct {
	CustomerID    string `json:"customer_id"`
	Name          string `json:"name"`
	Tel           string `json:"tel"`
	Email         string `json:"email"`
	Note          string `json:"note"`
	VIP           bool   `json:"vip"`
	Visits        int    `json:"visits"`
	NoShows       int    `json:"no_shows"`
	Cancellations int    `json:"cancellations"`
	LastVisit     int64  `json:"last_visit,omitempty"`
}

// BookingDay : GET /bookings/day.
type BookingDay struct {
	Status            string       `json:"status"`
	Date              string       `json:"date"`
	Timezone          string       `json:"timezone"`
	TableMode         string       `json:"table_mode"`
	Services          []TimeRange  `json:"services"`
	ClosedLocationIDs []string     `json:"closed_location_ids"`
	// CustomerProfile : note de l'équipe et repère VIP enregistrables
	// (migration 257) ; sinon l'écran ne les propose pas.
	CustomerProfile bool         `json:"customer_profile"`
	Bookings        []DayBooking `json:"bookings"`
}

// CalendarDay : un jour de GET /bookings/calendar. Capacity : couverts de tous
// les services du jour (0 = fermé à la réservation).
type CalendarDay struct {
	Date           string `json:"date"`
	Services       int    `json:"services"`
	Capacity       int    `json:"capacity"`
	Bookings       int    `json:"bookings"`
	Covers         int    `json:"covers"`
	Pending        int    `json:"pending"`
	NeedsPlacement int    `json:"needs_placement"`
}

const (
	calendarMaxDays  = 62
	planMaxChanges   = 200
	planMaxTables    = 12
	customerNoteMax  = 255
	servicePlanLimit = 1500 * time.Millisecond
)

var (
	errPlanBooking = &TableModeError{http.StatusConflict, "booking_not_editable",
		"Une de ces réservations n'est plus en cours. Actualisez la page."}
	errPlanTable = &TableModeError{http.StatusBadRequest, "unknown_table",
		"Une de ces tables n'existe plus dans le plan de salle. Actualisez la page."}
	errPlanNoTables = &TableModeError{http.StatusConflict, "no_tables",
		"Dessinez vos tables et leurs places dans le plan de salle pour utiliser le placement automatique."}
	errPlanUnavailable = &TableModeError{http.StatusConflict, "placement_unavailable",
		"Le placement automatique n'est pas encore disponible pour votre établissement."}
	errProfileUnavailable = &TableModeError{http.StatusConflict, "profile_unavailable",
		"La note et le repère VIP ne sont pas encore disponibles pour votre établissement."}
)

// GetBookingDay : la journée locale date (AAAA-MM-JJ).
func (s *BookingsService) GetBookingDay(ctx context.Context, date string) (*BookingDay, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	loc, err := s.repo.loadMerchantLocation(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}
	day, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(date), loc)
	if err != nil {
		return nil, models.ErrInvalidInput
	}
	out := &BookingDay{
		Status: "1", Date: day.Format("2006-01-02"), Timezone: loc.String(),
		TableMode:         bookingcore.ReadTableMode(ctx, s.db, user.MerchantID),
		ClosedLocationIDs: []string{},
	}
	if out.Services, _, err = s.repo.loadHoursOfOperation(ctx, user.MerchantID, out.Date, loc); err != nil {
		return nil, err
	}
	sort.Slice(out.Services, func(i, j int) bool { return out.Services[i].HourFrom < out.Services[j].HourFrom })
	if snap := bookingcore.TablesForAvailability(ctx, s.db, user.MerchantID, day, day.Add(time.Minute), ""); snap != nil {
		seats := snap.OpenSeats(day)
		for i := range out.Services {
			out.Services[i].BookingCapacity = seats
		}
		for id := range snap.ClosedOn(day) {
			out.ClosedLocationIDs = append(out.ClosedLocationIDs, id)
		}
		sort.Strings(out.ClosedLocationIDs)
	}
	if out.Bookings, err = s.repo.listDayBookings(ctx, user.MerchantID, day.UTC(), day.AddDate(0, 0, 1).UTC()); err != nil {
		return nil, err
	}
	s.attachDayGuarantees(ctx, user.MerchantID, out.Bookings)
	if err := dbx.GetDB(ctx, s.db).QueryRowContext(ctx, `
		SELECT COUNT(*) = 2 FROM pg_attribute
		WHERE attrelid = to_regclass('customer') AND attname IN ('vip', 'team_note') AND NOT attisdropped`).Scan(&out.CustomerProfile); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *BookingsService) attachDayGuarantees(ctx context.Context, merchantID string, items []DayBooking) {
	list := make([]BookingListItem, len(items))
	for i := range items {
		list[i].BookingID = items[i].BookingID
	}
	s.attachGuaranteeStatuses(ctx, merchantID, list)
	for i := range items {
		items[i].GuaranteeStatus = list[i].GuaranteeStatus
	}
}

func (r *BookingsRepository) listDayBookings(ctx context.Context, merchantID string, from, before time.Time) ([]DayBooking, error) {
	db := dbx.GetDB(ctx, r.database)
	rows, err := db.QueryContext(ctx, `
		SELECT b.booking_id::text, b.booking_number, `+bookingcore.NormalizedStatusSQL("b.status")+`,
		       COALESCE(b.source, 'staff'), b.booking_date_from, `+bkgEndOfBooking("b")+`, b.party_size, COALESCE(b.comment, ''),
		       COALESCE((to_jsonb(b)->>'needs_placement')::boolean, FALSE),
		       c.customer_id::text, COALESCE(c.customer_name, ''), COALESCE(c.customer_tel, ''), COALESCE(c.customer_email, ''),
		       COALESCE(to_jsonb(c)->>'team_note', ''), COALESCE((to_jsonb(c)->>'vip')::boolean, FALSE)
		FROM bookings b
		INNER JOIN customer c ON c.customer_id = b.customer_id
		WHERE b.merchant_id = ? AND b.booking_date_from >= ? AND b.booking_date_from < ?
		  AND b.status <> '`+bookingcore.StatusAwaitingGuarantee+`'
		ORDER BY b.booking_date_from, b.booking_id`, merchantID, from, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DayBooking{}
	index := map[string]int{}
	var ids, customerIDs []int64
	for rows.Next() {
		b := DayBooking{Tables: []BookingLocation{}}
		var start, end time.Time
		if err := rows.Scan(&b.BookingID, &b.BookingNumber, &b.Status, &b.Source, &start, &end, &b.PartySize, &b.Comment,
			&b.NeedsPlacement, &b.Customer.CustomerID, &b.Customer.Name, &b.Customer.Tel, &b.Customer.Email,
			&b.Customer.Note, &b.Customer.VIP); err != nil {
			return nil, err
		}
		b.BookingDateFrom, b.BookingDateTo = start.Unix(), end.Unix()
		index[b.BookingID] = len(out)
		if n, err := strconv.ParseInt(b.BookingID, 10, 64); err == nil {
			ids = append(ids, n)
		}
		if n, err := strconv.ParseInt(b.Customer.CustomerID, 10, 64); err == nil {
			customerIDs = append(customerIDs, n)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	rows.Close()

	tableRows, err := db.QueryContext(ctx, `
		SELECT bl.booking_id::text, l.location_id::text, l.location_name, COALESCE(to_jsonb(bl)->>'assigned_by', 'staff')
		FROM booked_location bl
		INNER JOIN locations l ON l.location_id = bl.location_id
		WHERE bl.booking_id = ANY(?)
		ORDER BY l.location_order, l.location_id`, ids)
	if err != nil {
		return nil, err
	}
	defer tableRows.Close()
	for tableRows.Next() {
		var t BookingLocation
		if err := tableRows.Scan(&t.BookingID, &t.LocationID, &t.LocationName, &t.AssignedBy); err != nil {
			return nil, err
		}
		if i, ok := index[t.BookingID]; ok {
			out[i].Tables = append(out[i].Tables, t)
		}
	}
	if err := tableRows.Err(); err != nil {
		return nil, err
	}
	tableRows.Close()

	habits, err := r.customerHabits(ctx, merchantID, customerIDs)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if h, ok := habits[out[i].Customer.CustomerID]; ok {
			c := &out[i].Customer
			c.Visits, c.NoShows, c.Cancellations, c.LastVisit = h.Visits, h.NoShows, h.Cancellations, h.LastVisit
		}
	}
	return out, nil
}

// customerHabits : venues, absences et annulations passées de chaque client
// dans l'établissement.
func (r *BookingsRepository) customerHabits(ctx context.Context, merchantID string, customerIDs []int64) (map[string]DayCustomer, error) {
	out := map[string]DayCustomer{}
	if len(customerIDs) == 0 {
		return out, nil
	}
	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, `
		WITH past AS (
			SELECT b.customer_id, b.booking_date_from, `+bookingcore.NormalizedStatusSQL("b.status")+` AS status,
			       `+bkgEndOfBooking("b")+` < now() AS finished
			FROM bookings b
			WHERE b.merchant_id = ? AND b.customer_id = ANY(?))
		SELECT customer_id::text,
		       COUNT(*) FILTER (WHERE finished AND status IN ('seated', 'completed', 'confirmed')),
		       COUNT(*) FILTER (WHERE status = 'no_show'),
		       COUNT(*) FILTER (WHERE status = 'cancelled'),
		       MAX(booking_date_from) FILTER (WHERE finished AND status IN ('seated', 'completed', 'confirmed'))
		FROM past GROUP BY customer_id`, merchantID, customerIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var h DayCustomer
		var last sql.NullTime
		if err := rows.Scan(&h.CustomerID, &h.Visits, &h.NoShows, &h.Cancellations, &last); err != nil {
			return nil, err
		}
		if last.Valid {
			h.LastVisit = last.Time.Unix()
		}
		out[h.CustomerID] = h
	}
	return out, rows.Err()
}

// GetBookingCalendar : un résumé par jour local, bornes comprises.
func (s *BookingsService) GetBookingCalendar(ctx context.Context, from, to string) ([]CalendarDay, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	loc, err := s.repo.loadMerchantLocation(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}
	first, errFrom := time.ParseInLocation("2006-01-02", strings.TrimSpace(from), loc)
	last, errTo := time.ParseInLocation("2006-01-02", strings.TrimSpace(to), loc)
	if errFrom != nil || errTo != nil || last.Before(first) || last.After(first.AddDate(0, 0, calendarMaxDays-1)) {
		return nil, models.ErrInvalidInput
	}
	days, err := s.repo.bookingCalendar(ctx, user.MerchantID, first, last, loc)
	if err != nil {
		return nil, err
	}
	// Mode « tables » : chaque service dispose de toutes les tables ouvertes
	// ce jour-là.
	if snap := bookingcore.TablesForAvailability(ctx, s.db, user.MerchantID, first, last.AddDate(0, 0, 1), ""); snap != nil {
		for i := range days {
			days[i].Capacity = days[i].Services * snap.OpenSeats(first.AddDate(0, 0, i))
		}
	}
	return days, nil
}

func (r *BookingsRepository) bookingCalendar(ctx context.Context, merchantID string, first, last time.Time, loc *time.Location) ([]CalendarDay, error) {
	db := dbx.GetDB(ctx, r.database)
	days := []CalendarDay{}
	index := map[string]int{}
	for d := first; !d.After(last); d = d.AddDate(0, 0, 1) {
		date := d.Format("2006-01-02")
		index[date] = len(days)
		days = append(days, CalendarDay{Date: date})
	}
	// Mêmes règles que loadHoursOfOperation, pour tous les jours à la fois.
	hours, err := db.QueryContext(ctx, `
		SELECT to_char(d.day, 'YYYY-MM-DD'), COUNT(*), COALESCE(SUM(hoo.booking_capacity), 0)
		FROM generate_series(CAST(? AS timestamp), CAST(? AS timestamp), interval '1 day') AS d(day)
		INNER JOIN hours_of_operation hoo ON hoo.merchant_id = ? AND hoo.enabled = TRUE
		  AND `+openinghours.BookingsEnabledSQL("hoo")+`
		  AND ((hoo.day_of_week_from <= hoo.day_of_week_to
		        AND EXTRACT(ISODOW FROM d.day) BETWEEN hoo.day_of_week_from AND hoo.day_of_week_to)
		    OR (hoo.day_of_week_from > hoo.day_of_week_to
		        AND (EXTRACT(ISODOW FROM d.day) >= hoo.day_of_week_from OR EXTRACT(ISODOW FROM d.day) <= hoo.day_of_week_to)))
		  AND (hoo.valid_from IS NULL OR hoo.valid_from <= d.day)
		  AND (hoo.valid_to IS NULL OR hoo.valid_to >= d.day)
		GROUP BY 1`, first.Format("2006-01-02"), last.Format("2006-01-02"), merchantID)
	if err != nil {
		return nil, err
	}
	defer hours.Close()
	for hours.Next() {
		var c CalendarDay
		if err := hours.Scan(&c.Date, &c.Services, &c.Capacity); err != nil {
			return nil, err
		}
		if i, ok := index[c.Date]; ok {
			days[i].Services, days[i].Capacity = c.Services, c.Capacity
		}
	}
	if err := hours.Err(); err != nil {
		return nil, err
	}
	hours.Close()

	rows, err := db.QueryContext(ctx, `
		WITH day AS (
			SELECT to_char(b.booking_date_from AT TIME ZONE CAST(? AS text), 'YYYY-MM-DD') AS date, b.party_size,
			       `+bookingcore.NormalizedStatusSQL("b.status")+` AS status,
			       COALESCE((to_jsonb(b)->>'needs_placement')::boolean, FALSE) AS unplaced
			FROM bookings b
			WHERE b.merchant_id = ? AND b.booking_date_from >= ? AND b.booking_date_from < ?)
		SELECT date, COUNT(*), SUM(party_size), COUNT(*) FILTER (WHERE status = 'pending'),
		       COUNT(*) FILTER (WHERE status = 'confirmed' AND unplaced)
		FROM day WHERE status IN ('pending', 'confirmed', 'seated', 'completed')
		GROUP BY date`, loc.String(), merchantID, first.UTC(), last.AddDate(0, 0, 1).UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c CalendarDay
		if err := rows.Scan(&c.Date, &c.Bookings, &c.Covers, &c.Pending, &c.NeedsPlacement); err != nil {
			return nil, err
		}
		if i, ok := index[c.Date]; ok {
			days[i].Bookings, days[i].Covers, days[i].Pending, days[i].NeedsPlacement = c.Bookings, c.Covers, c.Pending, c.NeedsPlacement
		}
	}
	return days, rows.Err()
}

// TableChange : nouvelles tables d'une réservation (vide = aucune). Auto :
// attribution automatique remise en place par « Annuler ».
type TableChange struct {
	BookingID   string   `json:"booking_id"`
	LocationIDs []string `json:"location_ids"`
	Auto        bool     `json:"auto"`
}

// SetServiceTables attribue des tables à plusieurs réservations d'un coup, tout
// ou rien : échange de deux tables, « Annuler ». Le contrôle porte sur l'état
// final. Aucun message n'est envoyé au client, qui ne connaît pas sa table.
func (s *BookingsService) SetServiceTables(ctx context.Context, changes []TableChange) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}
	if len(changes) == 0 || len(changes) > planMaxChanges {
		return models.ErrInvalidInput
	}
	ids := make([]int64, 0, len(changes))
	seen := map[string]bool{}
	var tableIDs []string
	for i := range changes {
		c := &changes[i]
		n, err := strconv.ParseInt(strings.TrimSpace(c.BookingID), 10, 32)
		if err != nil || seen[strconv.FormatInt(n, 10)] {
			return models.ErrInvalidInput
		}
		c.BookingID = strconv.FormatInt(n, 10)
		seen[c.BookingID] = true
		ids = append(ids, n)
		if c.LocationIDs, err = cleanTableIDs(c.LocationIDs); err != nil {
			return err
		}
		tableIDs = append(tableIDs, c.LocationIDs...)
	}
	err = bookingcore.WithCapacityLock(ctx, s.db, user.MerchantID, func(txCtx context.Context) error {
		current, err := s.repo.planBookings(txCtx, user.MerchantID, ids)
		if err != nil {
			return err
		}
		if len(current) != len(changes) {
			return errPlanBooking
		}
		if err := s.repo.requireTables(txCtx, user.MerchantID, tableIDs); err != nil {
			return err
		}
		tableMode := bookingcore.ReadTableMode(txCtx, s.db, user.MerchantID) == bookingcore.TableModeTables
		for _, c := range changes {
			b := current[c.BookingID]
			if !b.active() {
				return errPlanBooking
			}
			if err := s.repo.writeTables(txCtx, user.MerchantID, c.BookingID, c.LocationIDs, c.Auto); err != nil {
				return err
			}
			bookingcore.SetNeedsPlacement(txCtx, s.db, user.MerchantID, c.BookingID,
				tableMode && len(c.LocationIDs) == 0 && b.Status == bookingcore.StatusConfirmed)
			to := append([]string(nil), c.LocationIDs...)
			sort.Strings(to)
			if !sameIDs(b.TableIDs, to) {
				s.logStaffEvent(txCtx, user.MerchantID, c.BookingID, user.UserID, bookingevents.TypeBookingTablesChanged,
					map[string]interface{}{"from_location_ids": b.TableIDs, "to_location_ids": to})
			}
		}
		conflicts, err := s.repo.conflictsAmong(txCtx, user.MerchantID, ids)
		if err != nil {
			return err
		}
		if len(conflicts) > 0 {
			return &TableConflictError{Conflicts: conflicts}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.broadcastBookingsUpdated(user.MerchantID)
	return nil
}

func cleanTableIDs(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, id := range raw {
		n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 32)
		if err != nil {
			return nil, models.ErrInvalidInput
		}
		if v := strconv.FormatInt(n, 10); !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	if len(out) > planMaxTables {
		return nil, models.ErrInvalidInput
	}
	return out, nil
}

// planBooking : ce qu'il faut savoir d'une réservation pour la placer.
type planBooking struct {
	ID       string
	Status   string
	Start    time.Time
	End      time.Time
	Party    int
	TableIDs []string // triées
	Auto     bool     // toutes ses tables attribuées automatiquement
}

func (b planBooking) active() bool {
	return b.Status == bookingcore.StatusPending || b.Status == bookingcore.StatusConfirmed || b.Status == bookingcore.StatusSeated
}

const planBookingColumns = `
	SELECT b.booking_id::text, b.status, b.booking_date_from, b.booking_date_to, b.party_size,
	       COALESCE((SELECT string_agg(bl.location_id::text, ',') FROM booked_location bl WHERE bl.booking_id = b.booking_id), ''),
	       COALESCE((SELECT bool_and(COALESCE(to_jsonb(bl)->>'assigned_by', 'staff') = 'auto')
	                 FROM booked_location bl WHERE bl.booking_id = b.booking_id), FALSE)
	FROM bookings b `

func scanPlanBookings(rows *sql.Rows) (map[string]planBooking, error) {
	defer rows.Close()
	out := map[string]planBooking{}
	for rows.Next() {
		var b planBooking
		var ids string
		if err := rows.Scan(&b.ID, &b.Status, &b.Start, &b.End, &b.Party, &ids, &b.Auto); err != nil {
			return nil, err
		}
		b.Status = bookingcore.NormalizeLegacyStatus(b.Status)
		b.Start, b.End = b.Start.UTC(), b.End.UTC()
		b.TableIDs = []string{}
		if ids != "" {
			b.TableIDs = strings.Split(ids, ",")
			sort.Strings(b.TableIDs)
		}
		out[b.ID] = b
	}
	return out, rows.Err()
}

func (r *BookingsRepository) planBookings(ctx context.Context, merchantID string, ids []int64) (map[string]planBooking, error) {
	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx,
		planBookingColumns+`WHERE b.merchant_id = ? AND b.booking_id = ANY(?) FOR UPDATE OF b`, merchantID, ids)
	if err != nil {
		return nil, err
	}
	return scanPlanBookings(rows)
}

func (r *BookingsRepository) servicePlanBookings(ctx context.Context, merchantID string, from, before time.Time) (map[string]planBooking, error) {
	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx,
		planBookingColumns+`WHERE b.merchant_id = ? AND b.booking_date_from >= ? AND b.booking_date_from < ? FOR UPDATE OF b`,
		merchantID, from, before)
	if err != nil {
		return nil, err
	}
	return scanPlanBookings(rows)
}

// requireTables : toutes ces tables sont actives et à l'établissement.
func (r *BookingsRepository) requireTables(ctx context.Context, merchantID string, ids []string) error {
	distinct := map[string]bool{}
	var list []int64
	for _, id := range ids {
		if n, err := strconv.ParseInt(id, 10, 64); err == nil && !distinct[id] {
			distinct[id] = true
			list = append(list, n)
		}
	}
	if len(list) == 0 {
		return nil
	}
	var n int
	if err := dbx.GetDB(ctx, r.database).QueryRowContext(ctx, `
		SELECT COUNT(*) FROM locations WHERE merchant_id = ? AND enabled IS TRUE AND location_id = ANY(?)`,
		merchantID, list).Scan(&n); err != nil {
		return err
	}
	if n != len(list) {
		return errPlanTable
	}
	return nil
}

// writeTables remplace les tables d'une réservation de l'établissement.
func (r *BookingsRepository) writeTables(ctx context.Context, merchantID, bookingID string, ids []string, auto bool) error {
	if !auto {
		return r.ReplaceBookingLocations(ctx, merchantID, bookingID, ids)
	}
	if err := r.ReplaceBookingLocations(ctx, merchantID, bookingID, nil); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := dbx.GetDB(ctx, r.database).ExecContext(ctx, `
			INSERT INTO booked_location (booking_id, location_id, assigned_by)
			VALUES (CAST(? AS INTEGER), CAST(? AS INTEGER), 'auto')`, bookingID, id); err != nil {
			return err
		}
	}
	return nil
}

// conflictsAmong : tables que se partagent, en même temps, une des
// réservations ids et une autre réservation active.
func (r *BookingsRepository) conflictsAmong(ctx context.Context, merchantID string, ids []int64) ([]BookingLocationConflict, error) {
	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, `
		SELECT DISTINCT o.booking_id::text, ol.location_id::text
		FROM bookings b
		INNER JOIN booked_location bl ON bl.booking_id = b.booking_id
		INNER JOIN booked_location ol ON ol.location_id = bl.location_id AND ol.booking_id <> b.booking_id
		INNER JOIN bookings o ON o.booking_id = ol.booking_id
		WHERE b.merchant_id = ? AND b.booking_id = ANY(?) AND o.merchant_id = b.merchant_id
		  AND b.status IN (`+bookingcore.ActiveStatusesSQL+`) AND o.status IN (`+bookingcore.ActiveStatusesSQL+`)
		  AND o.booking_date_from < b.booking_date_to AND o.booking_date_to > b.booking_date_from`, merchantID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BookingLocationConflict
	for rows.Next() {
		var c BookingLocationConflict
		if err := rows.Scan(&c.BookingID, &c.LocationID); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AutoPlaceServiceRequest : service du jour local Date, réservations qui
// commencent de From (compris) à To (non compris), « HH:MM » ; vides = toute
// la journée. Reorganize : peut déplacer des réservations placées
// automatiquement, le jour même compris, puisque l'équipe le demande.
type AutoPlaceServiceRequest struct {
	Date       string `json:"date"`
	From       string `json:"from"`
	To         string `json:"to"`
	Reorganize bool   `json:"reorganize"`
}

// PlanChange : tables d'une réservation avant et après, pour « Annuler ».
type PlanChange struct {
	BookingID       string   `json:"booking_id"`
	FromLocationIDs []string `json:"from_location_ids"`
	ToLocationIDs   []string `json:"to_location_ids"`
}

// ReorganizeGain : réservations de plus qui auraient une table en en déplaçant
// Moved autres.
type ReorganizeGain struct {
	Placed int `json:"placed"`
	Moved  int `json:"moved"`
}

type AutoPlaceServiceResult struct {
	Status   string       `json:"status"`
	Placed   int          `json:"placed"`
	Moved    int          `json:"moved"`
	Changes  []PlanChange `json:"changes"`
	Unplaced []string     `json:"unplaced"`
	// Reorganize : proposé quand il reste des réservations sans table et
	// qu'en déplacer d'autres leur en donnerait une.
	Reorganize *ReorganizeGain `json:"reorganize,omitempty"`
}

// serviceWindow : [début ; fin[ du service, en UTC.
func serviceWindow(req AutoPlaceServiceRequest, loc *time.Location) (from, before time.Time, err error) {
	day, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(req.Date), loc)
	if err != nil {
		return from, before, models.ErrInvalidInput
	}
	from, before = day, day.AddDate(0, 0, 1)
	clock := func(raw string, fallback time.Time) (time.Time, error) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return fallback, nil
		}
		t, err := time.ParseInLocation("2006-01-02 15:04", day.Format("2006-01-02")+" "+raw, loc)
		if err != nil {
			return t, models.ErrInvalidInput
		}
		return t, nil
	}
	if from, err = clock(req.From, from); err != nil {
		return from, before, err
	}
	if before, err = clock(req.To, before); err != nil {
		return from, before, err
	}
	if !before.After(from) {
		return from, before, models.ErrInvalidInput
	}
	return from.UTC(), before.UTC(), nil
}

// AutoPlaceService donne une table à toutes les réservations confirmées du
// service qui n'en ont pas. Marche dans les deux modes (couverts et tables) :
// c'est l'équipe qui le demande. Les tables choisies par l'équipe, les clients
// installés et les autres services ne bougent jamais.
func (s *BookingsService) AutoPlaceService(ctx context.Context, req AutoPlaceServiceRequest) (*AutoPlaceServiceResult, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	loc, err := s.repo.loadMerchantLocation(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}
	from, before, err := serviceWindow(req, loc)
	if err != nil {
		return nil, err
	}
	duration := 90
	if settings, err := s.repo.GetBookingSettings(ctx, user.MerchantID); err == nil && settings != nil && settings.DefaultBookingDuration > 0 {
		duration = settings.DefaultBookingDuration
	}
	res := &AutoPlaceServiceResult{Status: "1", Changes: []PlanChange{}, Unplaced: []string{}}
	err = bookingcore.WithCapacityLock(ctx, s.db, user.MerchantID, func(txCtx context.Context) error {
		now := time.Now()
		bookings, err := s.repo.servicePlanBookings(txCtx, user.MerchantID, from, before)
		if err != nil {
			return err
		}
		snap, err := bookingcore.LoadTableSnapshot(txCtx, s.db, user.MerchantID, from.Add(-12*time.Hour), before.Add(12*time.Hour), "", duration, now)
		if dbx.IsMissingSchema(err) {
			return errPlanUnavailable
		}
		if err != nil {
			return err
		}
		if len(snap.Tables) == 0 {
			return errPlanNoTables
		}
		var items []tables.ServiceItem
		for _, b := range bookings {
			if b.Status == bookingcore.StatusConfirmed && len(b.TableIDs) == 0 && b.End.After(now) && b.End.After(b.Start) {
				items = append(items, tables.ServiceItem{Ref: b.ID, Party: b.Party, Start: b.Start, End: b.End, Closed: snap.ClosedOn(b.Start)})
			}
		}
		for i := range snap.Busy {
			b, inService := bookings[snap.Busy[i].Ref]
			snap.Busy[i].Movable = inService && b.Auto && b.Status == bookingcore.StatusConfirmed && b.End.After(now)
			snap.Busy[i].Closed = snap.ClosedOn(snap.Busy[i].Start)
		}
		limits := tables.ReorgLimits{Deadline: now.Add(servicePlanLimit)}
		plan := tables.PlanService(snap.Tables, snap.Combos, snap.Busy, items, snap.Fill, req.Reorganize, limits)
		if !req.Reorganize && len(plan.Unplaced) > 0 {
			better := tables.PlanService(snap.Tables, snap.Combos, snap.Busy, items, snap.Fill, true, limits)
			if gain := len(plan.Unplaced) - len(better.Unplaced); gain > 0 {
				res.Reorganize = &ReorganizeGain{Placed: gain, Moved: len(better.Moved)}
			}
		}
		return s.applyServicePlan(txCtx, user.MerchantID, user.UserID, plan, res)
	})
	if err != nil {
		return nil, err
	}
	s.broadcastBookingsUpdated(user.MerchantID)
	return res, nil
}

func (s *BookingsService) applyServicePlan(ctx context.Context, merchantID, userID string, plan tables.ServicePlan, res *AutoPlaceServiceResult) error {
	refs := make([]string, 0, len(plan.Placed))
	for ref := range plan.Placed {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	for _, ref := range refs {
		p := plan.Placed[ref]
		if err := s.repo.writeTables(ctx, merchantID, ref, p.TableIDs, true); err != nil {
			return err
		}
		bookingcore.SetNeedsPlacement(ctx, s.db, merchantID, ref, false)
		md := map[string]interface{}{"trigger": "service"}
		if p.CombinationID != nil {
			md["combination_id"] = *p.CombinationID
		}
		change := PlanChange{BookingID: ref, FromLocationIDs: []string{}, ToLocationIDs: p.TableIDs}
		eventType := bookingevents.TypeBookingAutoPlaced
		if from, moved := plan.Moved[ref]; moved {
			res.Moved++
			change.FromLocationIDs = from
			eventType = bookingevents.TypeBookingMoved
			md["from_location_ids"], md["to_location_ids"] = from, p.TableIDs
		} else {
			res.Placed++
			md["location_ids"] = p.TableIDs
		}
		res.Changes = append(res.Changes, change)
		s.logStaffEvent(ctx, merchantID, ref, userID, eventType, md)
	}
	if len(plan.Unplaced) > 0 {
		res.Unplaced = plan.Unplaced
	}
	return nil
}

// CustomerProfileRequest : note et repère VIP du client d'une réservation ;
// absent = inchangé. La note a sa propre colonne : la caisse réécrit
// customer_additional_info (complément d'adresse) à chaque commande.
type CustomerProfileRequest struct {
	Note *string `json:"note"`
	VIP  *bool   `json:"vip"`
}

func (s *BookingsService) UpdateBookingCustomerProfile(ctx context.Context, bookingID string, req CustomerProfileRequest) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}
	if req.Note != nil && len([]rune(strings.TrimSpace(*req.Note))) > customerNoteMax {
		return models.ErrInvalidInput
	}
	if _, err := strconv.ParseInt(bookingID, 10, 32); err != nil {
		return models.ErrInvalidInput
	}
	// Tracé sans le texte, qui peut contenir des données personnelles.
	var sets []string
	var args []interface{}
	md := map[string]interface{}{}
	if req.VIP != nil {
		sets, args = append(sets, "vip = ?"), append(args, *req.VIP)
		md["customer_vip"] = *req.VIP
	}
	if req.Note != nil {
		sets, args = append(sets, "team_note = NULLIF(?, '')"), append(args, strings.TrimSpace(*req.Note))
		md["customer_note_changed"] = true
	}
	if len(sets) == 0 {
		return models.ErrInvalidInput
	}
	res, err := dbx.GetDB(ctx, s.db).ExecContext(ctx, `
		UPDATE customer SET `+strings.Join(sets, ", ")+`
		WHERE merchant_id = ? AND customer_id = (
			SELECT customer_id FROM bookings WHERE booking_id = CAST(? AS INTEGER) AND merchant_id = ?)`,
		append(args, user.MerchantID, bookingID, user.MerchantID)...)
	if dbx.IsMissingSchema(err) {
		return errProfileUnavailable
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return models.ErrNotFound
	}
	s.logStaffEvent(ctx, user.MerchantID, bookingID, user.UserID, bookingevents.TypeBookingModified, md)
	return nil
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

func sendPlanError(w http.ResponseWriter, action string, err error) {
	if conflict, ok := err.(*TableConflictError); ok {
		models.SendJSON(w, http.StatusConflict, "bookings", action, map[string]interface{}{
			"status": "table_conflict", "error": "table_conflict", "conflicts": conflict.Conflicts,
			"message": "Une de ces tables est déjà prise à cette heure.",
		})
		return
	}
	if !sendTableModeError(w, action, err) {
		models.SendErrorJSON(w, "bookings", action, err)
	}
}

// GetBookingDay : GET /bookings/day?date=AAAA-MM-JJ.
func (h *BookingsHandler) GetBookingDay(w http.ResponseWriter, r *http.Request) {
	day, err := h.svc.GetBookingDay(r.Context(), r.URL.Query().Get("date"))
	if err != nil {
		sendPlanError(w, "day", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "bookings", "day", day)
}

// GetBookingCalendar : GET /bookings/calendar?from=AAAA-MM-JJ&to=AAAA-MM-JJ.
func (h *BookingsHandler) GetBookingCalendar(w http.ResponseWriter, r *http.Request) {
	days, err := h.svc.GetBookingCalendar(r.Context(), r.URL.Query().Get("from"), r.URL.Query().Get("to"))
	if err != nil {
		sendPlanError(w, "calendar", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "bookings", "calendar", map[string]interface{}{"status": "1", "days": days})
}

// SetServiceTables : PUT /bookings/plan/tables {changes: […]}.
func (h *BookingsHandler) SetServiceTables(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Changes []TableChange `json:"changes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendPlanError(w, "plan_tables", models.ErrInvalidInput)
		return
	}
	if err := h.svc.SetServiceTables(r.Context(), req.Changes); err != nil {
		sendPlanError(w, "plan_tables", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "bookings", "plan_tables", map[string]string{"status": "1"})
}

// AutoPlaceService : POST /bookings/plan/auto-place.
func (h *BookingsHandler) AutoPlaceService(w http.ResponseWriter, r *http.Request) {
	var req AutoPlaceServiceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendPlanError(w, "plan_auto_place", models.ErrInvalidInput)
		return
	}
	res, err := h.svc.AutoPlaceService(r.Context(), req)
	if err != nil {
		sendPlanError(w, "plan_auto_place", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "bookings", "plan_auto_place", res)
}

// UpdateCustomerProfile : PATCH /bookings/{booking_id}/customer-profile.
func (h *BookingsHandler) UpdateCustomerProfile(w http.ResponseWriter, r *http.Request) {
	var req CustomerProfileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendPlanError(w, "customer_profile", models.ErrInvalidInput)
		return
	}
	if err := h.svc.UpdateBookingCustomerProfile(r.Context(), chi.URLParam(r, "booking_id"), req); err != nil {
		sendPlanError(w, "customer_profile", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "bookings", "customer_profile", map[string]string{"status": "1"})
}
