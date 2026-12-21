package bookings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/bookingevents"
)

// Fermetures à la réservation d'une salle ou d'une table
// (docs/reservation-tables-v2.md §3.3). Distinctes de la suppression du plan
// (enabled) : la salle ou la table reste au plan, n'est plus proposée en
// ligne ni placée automatiquement ; le personnel peut y placer quelqu'un à la
// main, avec un avertissement.

// closureHorizonDays : réservations à venir revues à la fermeture.
const closureHorizonDays = 400

var (
	errClosureTarget = &TableModeError{http.StatusBadRequest, "closure_target",
		"Choisissez une salle ou une table."}
	errClosureDates = &TableModeError{http.StatusBadRequest, "closure_dates",
		"La date de fin doit suivre la date de début."}
	errClosureYearly = &TableModeError{http.StatusBadRequest, "closure_yearly",
		"Une fermeture « chaque année » demande une date de fin, moins d'un an après le début."}
)

// BookingClosure : une fermeture, telle que lue par la caisse et le
// back-office. Dates locales de l'établissement (AAAA-MM-JJ), bornes
// comprises ; ends_on absent = sans limite.
type BookingClosure struct {
	ID            string    `json:"id"`
	FloorID       string    `json:"floor_id,omitempty"`
	LocationID    string    `json:"location_id,omitempty"`
	Name          string    `json:"name"`
	StartsOn      string    `json:"starts_on"`
	EndsOn        *string   `json:"ends_on,omitempty"`
	Yearly        bool      `json:"yearly"`
	Label         string    `json:"label,omitempty"`
	Source        string    `json:"source"`
	CreatedBy     string    `json:"created_by,omitempty"`
	CreatedByName string    `json:"created_by_name,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

// CreateClosureRequest : POST /bookings/closures. Scope (caisse) :
// "today" = pour aujourd'hui, "open_ended" = à partir d'aujourd'hui sans
// limite ; sinon StartsOn (et EndsOn, Yearly) du back-office.
type CreateClosureRequest struct {
	FloorID    string  `json:"floor_id"`
	LocationID string  `json:"location_id"`
	Scope      string  `json:"scope"`
	StartsOn   string  `json:"starts_on"`
	EndsOn     *string `json:"ends_on"`
	Yearly     bool    `json:"yearly"`
	Label      string  `json:"label"`
}

// ClosureEffects : réservations à venir concernées (identifiants).
// Replaced : placées automatiquement, replacées ailleurs ; NeedsPlacement :
// plus de place, « à placer » ; StaffKept : placées à la main, gardées sur la
// table fermée (alerte « Table fermée »).
type ClosureEffects struct {
	Replaced       []string `json:"replaced"`
	NeedsPlacement []string `json:"needs_placement"`
	StaffKept      []string `json:"staff_kept"`
}

type ClosureResult struct {
	Closure *BookingClosure `json:"closure"`
	Effects ClosureEffects  `json:"effects"`
}

const dateLayout = "2006-01-02"

// resolveClosureDates : dates de la demande, contrôlées.
func resolveClosureDates(req *CreateClosureRequest, today time.Time) (from time.Time, to *time.Time, err error) {
	switch req.Scope {
	case "today":
		return today, &today, nil
	case "open_ended":
		return today, nil, nil
	case "":
	default:
		return time.Time{}, nil, models.ErrInvalidInput
	}
	from, err = time.Parse(dateLayout, strings.TrimSpace(req.StartsOn))
	if err != nil {
		return time.Time{}, nil, errClosureDates
	}
	if req.EndsOn != nil && strings.TrimSpace(*req.EndsOn) != "" {
		end, err := time.Parse(dateLayout, strings.TrimSpace(*req.EndsOn))
		if err != nil || end.Before(from) {
			return time.Time{}, nil, errClosureDates
		}
		to = &end
	}
	if req.Yearly && (to == nil || !to.Before(from.AddDate(1, 0, 0))) {
		return time.Time{}, nil, errClosureYearly
	}
	return from, to, nil
}

func (s *BookingsService) merchantToday(ctx context.Context, merchantID string) (time.Time, *time.Location, error) {
	loc, err := s.repo.loadMerchantLocation(ctx, merchantID)
	if err != nil {
		return time.Time{}, nil, err
	}
	return bookingcore.CivilDate(time.Now(), loc), loc, nil
}

// CreateClosure ferme une salle ou une table à la réservation, puis revoit
// les réservations à venir qui y sont placées, sous le verrou de capacité :
// replacées si le placement automatique les y avait mises, gardées (avec une
// alerte) si c'est le personnel.
func (s *BookingsService) CreateClosure(ctx context.Context, req *CreateClosureRequest) (*ClosureResult, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, models.ErrInvalidInput
	}
	floorID, tableID := strings.TrimSpace(req.FloorID), strings.TrimSpace(req.LocationID)
	if (floorID == "") == (tableID == "") {
		return nil, errClosureTarget
	}
	today, loc, err := s.merchantToday(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}
	from, to, err := resolveClosureDates(req, today)
	if err != nil {
		return nil, err
	}
	yearly := req.Yearly && req.Scope == ""
	label := strings.TrimSpace(req.Label)
	if len([]rune(label)) > 100 {
		label = string([]rune(label)[:100])
	}

	result := &ClosureResult{Effects: ClosureEffects{Replaced: []string{}, NeedsPlacement: []string{}, StaffKept: []string{}}}
	err = bookingcore.WithCapacityLock(ctx, s.db, user.MerchantID, func(txCtx context.Context) error {
		tableIDs, err := s.repo.closureTables(txCtx, user.MerchantID, floorID, tableID)
		if err != nil {
			return err
		}
		id, err := s.repo.insertClosure(txCtx, user.MerchantID, floorID, tableID, from, to, yearly, label,
			bookingevents.StaffSource(ctx), user.UserID)
		if err != nil {
			return err
		}
		c := bookingcore.Closure{FloorID: floorID, TableID: tableID, From: from, To: to, Yearly: yearly}
		effects, err := s.replaceOnClosedTables(bookingcore.WithPlacementTrigger(txCtx, fmt.Sprintf("closure:%d", id)),
			user.MerchantID, c, tableIDs, loc)
		if err != nil {
			return err
		}
		result.Effects = effects
		result.Closure, err = s.repo.getClosure(txCtx, user.MerchantID, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.broadcastBookingsUpdated(user.MerchantID)
	return result, nil
}

// replaceOnClosedTables : réservations confirmées à venir placées sur
// tableIDs un jour où c fermée.
func (s *BookingsService) replaceOnClosedTables(ctx context.Context, merchantID string, c bookingcore.Closure, tableIDs []string, loc *time.Location) (ClosureEffects, error) {
	effects := ClosureEffects{Replaced: []string{}, NeedsPlacement: []string{}, StaffKept: []string{}}
	affected, err := s.repo.bookingsOnTables(ctx, merchantID, tableIDs, closureHorizonDays)
	if err != nil {
		return effects, err
	}
	for _, b := range affected {
		if !c.ActiveOn(bookingcore.CivilDate(b.start, loc)) {
			continue
		}
		if b.staff {
			effects.StaffKept = append(effects.StaffKept, b.id)
			continue
		}
		out := bookingcore.PlaceBooking(ctx, s.db, merchantID, b.id)
		if out.NeedsPlacement {
			effects.NeedsPlacement = append(effects.NeedsPlacement, b.id)
		} else if len(out.Placed) > 0 {
			effects.Replaced = append(effects.Replaced, b.id)
		}
	}
	return effects, nil
}

// DeleteClosure rouvre (la fermeture reste tracée : supprimée par, le), puis
// retente le placement des réservations « à placer » de la période.
func (s *BookingsService) DeleteClosure(ctx context.Context, closureID string) (*ClosureResult, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	id, err := strconv.ParseInt(strings.TrimSpace(closureID), 10, 64)
	if err != nil {
		return nil, models.ErrNotFound
	}
	_, loc, err := s.merchantToday(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}
	result := &ClosureResult{Effects: ClosureEffects{Replaced: []string{}, NeedsPlacement: []string{}, StaffKept: []string{}}}
	err = bookingcore.WithCapacityLock(ctx, s.db, user.MerchantID, func(txCtx context.Context) error {
		c, err := s.repo.getClosure(txCtx, user.MerchantID, id)
		if err != nil {
			return err
		}
		if err := s.repo.deleteClosure(txCtx, user.MerchantID, id, user.UserID); err != nil {
			return err
		}
		result.Closure = c
		core, err := c.core()
		if err != nil {
			return nil
		}
		waiting, err := s.repo.unplacedBookings(txCtx, user.MerchantID, closureHorizonDays)
		if err != nil {
			return err
		}
		rctx := bookingcore.WithPlacementTrigger(txCtx, fmt.Sprintf("reopen:%d", id))
		for _, b := range waiting {
			if !core.ActiveOn(bookingcore.CivilDate(b.start, loc)) {
				continue
			}
			if out := bookingcore.PlaceBooking(rctx, s.db, user.MerchantID, b.id); len(out.Placed) > 0 {
				result.Effects.Replaced = append(result.Effects.Replaced, b.id)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.broadcastBookingsUpdated(user.MerchantID)
	return result, nil
}

func (c *BookingClosure) core() (bookingcore.Closure, error) {
	from, err := time.Parse(dateLayout, c.StartsOn)
	if err != nil {
		return bookingcore.Closure{}, err
	}
	out := bookingcore.Closure{FloorID: c.FloorID, TableID: c.LocationID, From: from, Yearly: c.Yearly}
	if c.EndsOn != nil {
		to, err := time.Parse(dateLayout, *c.EndsOn)
		if err != nil {
			return bookingcore.Closure{}, err
		}
		out.To = &to
	}
	return out, nil
}

// ListClosures : fermetures en cours ou à venir.
func (s *BookingsService) ListClosures(ctx context.Context) ([]BookingClosure, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	today, _, err := s.merchantToday(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}
	return s.repo.listClosures(ctx, user.MerchantID, today)
}

// attachClosedTables : tables de la réservation fermées à la réservation ce
// jour-là (alerte « Table fermée » ; placement du personnel gardé).
func (s *BookingsService) attachClosedTables(ctx context.Context, merchantID string, b *Booking) {
	if b == nil || len(b.Locations) == 0 {
		return
	}
	ids := make([]string, 0, len(b.Locations))
	for _, l := range b.Locations {
		ids = append(ids, l.LocationID)
	}
	b.ClosedLocationIDs = bookingcore.ClosedTablesAt(ctx, s.db, merchantID, time.Unix(b.BookingDateFrom, 0).UTC(), ids)
}

// ---------------------------------------------------------------- base

const closureColumns = `c.id::text, COALESCE(c.floor_id::text, ''), COALESCE(c.location_id::text, ''),
	COALESCE(l.location_name, f.name, ''), to_char(c.starts_on, 'YYYY-MM-DD'), to_char(c.ends_on, 'YYYY-MM-DD'),
	c.yearly, COALESCE(c.label, ''), c.source, COALESCE(c.created_by, ''),
	COALESCE(NULLIF(TRIM(CONCAT(u.first_name, ' ', u.last_name)), ''), u.name, ''), c.created_at`

const closureJoins = `FROM booking_closures c
	LEFT JOIN floors f ON f.id = c.floor_id
	LEFT JOIN locations l ON l.location_id = c.location_id
	LEFT JOIN users u ON u.user_id = c.created_by`

func scanClosure(row interface{ Scan(...any) error }) (*BookingClosure, error) {
	var c BookingClosure
	var ends sql.NullString
	if err := row.Scan(&c.ID, &c.FloorID, &c.LocationID, &c.Name, &c.StartsOn, &ends, &c.Yearly, &c.Label,
		&c.Source, &c.CreatedBy, &c.CreatedByName, &c.CreatedAt); err != nil {
		return nil, err
	}
	if ends.Valid {
		c.EndsOn = &ends.String
	}
	return &c, nil
}

func closureErr(err error) error {
	if dbx.IsMissingSchema(err) {
		return errPlacementMigration
	}
	return err
}

// closureTables : tables visées (celles de la salle, ou la table), contrôlées
// pour l'établissement.
func (r *BookingsRepository) closureTables(ctx context.Context, merchantID, floorID, tableID string) ([]string, error) {
	db := dbx.GetDB(ctx, r.database)
	var rows *sql.Rows
	var err error
	if floorID != "" {
		id, perr := strconv.ParseInt(floorID, 10, 64)
		if perr != nil {
			return nil, errPriorityUnknownTable
		}
		var exists bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM floors WHERE id = ? AND merchant_id = ? AND enabled IS TRUE)`, id, merchantID).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			return nil, errPriorityUnknownTable
		}
		rows, err = db.QueryContext(ctx, `SELECT location_id::text FROM locations WHERE merchant_id = ? AND floor_id = ? AND enabled IS TRUE`, merchantID, id)
	} else {
		id, perr := strconv.ParseInt(tableID, 10, 64)
		if perr != nil {
			return nil, errPriorityUnknownTable
		}
		rows, err = db.QueryContext(ctx, `SELECT location_id::text FROM locations WHERE merchant_id = ? AND location_id = ? AND enabled IS TRUE`, merchantID, id)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if tableID != "" && len(out) == 0 {
		return nil, errPriorityUnknownTable
	}
	return out, nil
}

func (r *BookingsRepository) insertClosure(ctx context.Context, merchantID, floorID, tableID string, from time.Time, to *time.Time, yearly bool, label, source, actor string) (int64, error) {
	var floor, table, ends, lbl interface{}
	if floorID != "" {
		floor = floorID
	}
	if tableID != "" {
		table = tableID
	}
	if to != nil {
		ends = to.Format(dateLayout)
	}
	if label != "" {
		lbl = label
	}
	var id int64
	err := dbx.GetDB(ctx, r.database).QueryRowContext(ctx, `
		INSERT INTO booking_closures (merchant_id, floor_id, location_id, starts_on, ends_on, yearly, label, source, created_by)
		VALUES (?, CAST(? AS integer), CAST(? AS integer), CAST(? AS date), CAST(? AS date), ?, ?, ?, ?)
		RETURNING id`,
		merchantID, floor, table, from.Format(dateLayout), ends, yearly, lbl, source, actor).Scan(&id)
	return id, closureErr(err)
}

func (r *BookingsRepository) getClosure(ctx context.Context, merchantID string, id int64) (*BookingClosure, error) {
	c, err := scanClosure(dbx.GetDB(ctx, r.database).QueryRowContext(ctx, `
		SELECT `+closureColumns+` `+closureJoins+`
		WHERE c.id = ? AND c.merchant_id = ? AND c.deleted_at IS NULL`, id, merchantID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, models.ErrNotFound
	}
	return c, closureErr(err)
}

func (r *BookingsRepository) deleteClosure(ctx context.Context, merchantID string, id int64, actor string) error {
	_, err := dbx.GetDB(ctx, r.database).ExecContext(ctx, `
		UPDATE booking_closures SET deleted_at = now(), deleted_by = ?
		WHERE id = ? AND merchant_id = ? AND deleted_at IS NULL`, actor, id, merchantID)
	return closureErr(err)
}

func (r *BookingsRepository) listClosures(ctx context.Context, merchantID string, today time.Time) ([]BookingClosure, error) {
	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, `
		SELECT `+closureColumns+` `+closureJoins+`
		WHERE c.merchant_id = ? AND c.deleted_at IS NULL
		  AND (c.yearly OR c.ends_on IS NULL OR c.ends_on >= CAST(? AS date))
		ORDER BY c.starts_on, c.id`, merchantID, today.Format(dateLayout))
	if dbx.IsMissingSchema(err) {
		return []BookingClosure{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BookingClosure{}
	for rows.Next() {
		c, err := scanClosure(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

type closureBooking struct {
	id    string
	start time.Time
	staff bool // au moins une table choisie par le personnel
}

// bookingsOnTables : réservations confirmées à venir placées sur une des
// tables.
func (r *BookingsRepository) bookingsOnTables(ctx context.Context, merchantID string, tableIDs []string, horizonDays int) ([]closureBooking, error) {
	if len(tableIDs) == 0 {
		return nil, nil
	}
	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, `
		SELECT b.booking_id::text, b.booking_date_from,
		       EXISTS (SELECT 1 FROM booked_location x WHERE x.booking_id = b.booking_id
		               AND COALESCE(to_jsonb(x)->>'assigned_by', 'staff') <> 'auto')
		FROM bookings b
		WHERE b.merchant_id = ? AND b.status IN ('`+bookingcore.StatusConfirmed+`', 'ACCEPTED')
		  AND b.booking_date_from >= now() AND b.booking_date_from < now() + CAST(? AS integer) * INTERVAL '1 day'
		  AND EXISTS (SELECT 1 FROM booked_location bl WHERE bl.booking_id = b.booking_id
		              AND bl.location_id::text = ANY (string_to_array(?, ',')))
		ORDER BY b.booking_date_from, b.booking_id`, merchantID, horizonDays, strings.Join(tableIDs, ","))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []closureBooking
	for rows.Next() {
		var b closureBooking
		if err := rows.Scan(&b.id, &b.start, &b.staff); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// unplacedBookings : réservations confirmées à venir « à placer ».
func (r *BookingsRepository) unplacedBookings(ctx context.Context, merchantID string, horizonDays int) ([]closureBooking, error) {
	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, `
		SELECT b.booking_id::text, b.booking_date_from
		FROM bookings b
		WHERE b.merchant_id = ? AND b.status IN ('`+bookingcore.StatusConfirmed+`', 'ACCEPTED')
		  AND COALESCE((to_jsonb(b)->>'needs_placement')::boolean, FALSE)
		  AND b.booking_date_from >= now() AND b.booking_date_from < now() + CAST(? AS integer) * INTERVAL '1 day'
		ORDER BY b.booking_date_from, b.booking_id`, merchantID, horizonDays)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []closureBooking
	for rows.Next() {
		var b closureBooking
		if err := rows.Scan(&b.id, &b.start); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- HTTP

// ListClosures : GET /bookings/closures.
func (h *BookingsHandler) ListClosures(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.ListClosures(r.Context())
	if err != nil {
		models.SendErrorJSON(w, "bookings", "list_closures", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "bookings", "list_closures", map[string]interface{}{"status": "1", "closures": list})
}

// CreateClosure : POST /bookings/closures.
func (h *BookingsHandler) CreateClosure(w http.ResponseWriter, r *http.Request) {
	var req CreateClosureRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		models.SendJSON(w, http.StatusBadRequest, "bookings", "create_closure", map[string]string{"error": "invalid_request"})
		return
	}
	res, err := h.svc.CreateClosure(r.Context(), &req)
	if err != nil {
		if sendTableModeError(w, "create_closure", err) {
			return
		}
		models.SendErrorJSON(w, "bookings", "create_closure", err)
		return
	}
	models.SendJSON(w, http.StatusCreated, "bookings", "create_closure", res)
}

// DeleteClosure : DELETE /bookings/closures/{closure_id} (réouverture).
func (h *BookingsHandler) DeleteClosure(w http.ResponseWriter, r *http.Request) {
	res, err := h.svc.DeleteClosure(r.Context(), chi.URLParam(r, "closure_id"))
	if err != nil {
		if sendTableModeError(w, "delete_closure", err) {
			return
		}
		models.SendErrorJSON(w, "bookings", "delete_closure", err)
		return
	}
	if h.svc.log != nil {
		h.svc.log.Info("booking closure deleted", zap.String("closure_id", chi.URLParam(r, "closure_id")))
	}
	models.SendJSON(w, http.StatusOK, "bookings", "delete_closure", res)
}
