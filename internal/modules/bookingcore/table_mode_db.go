package bookingcore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/diagnostics"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/modules/bookingcore/tables"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/utils/dbutils"
)

// Accès base du mode « tables » (docs/reservation-tables.md §5 à §8). Chaque
// lecture tourne dans un point de sauvegarde quand une transaction est
// ouverte : une erreur (migration 242 absente, requête en échec) ne rend
// jamais inutilisable la transaction de l'appelant (création, acceptation…).

// isolated exécute fn de façon qu'une erreur SQL laisse la transaction
// englobante utilisable.
func isolated(ctx context.Context, fn func(ctx context.Context) error) error {
	sctx := dbutils.WithSavepoints(ctx)
	return dbutils.Isolated(sctx, func() error { return fn(sctx) })
}

// readTableSettings : mode de l'établissement ('covers' sans migration 242,
// sans réglage ou en cas d'erreur) et durée par défaut d'une réservation.
func readTableSettings(ctx context.Context, db *sql.DB, merchantID string) (mode string, defaultDuration int) {
	var raw sql.NullString
	duration := 90
	_ = isolated(ctx, func(ctx context.Context) error {
		return dbx.GetDB(ctx, db).QueryRowContext(ctx, `
			SELECT to_jsonb(bs)->>'table_mode', COALESCE(bs.default_booking_duration, 90)
			FROM bookings_settings bs
			WHERE bs.merchant_id = ?
			ORDER BY bs.id
			LIMIT 1`, merchantID).Scan(&raw, &duration)
	})
	if duration <= 0 {
		duration = 90
	}
	if raw.String == TableModeTables {
		return TableModeTables, duration
	}
	return TableModeCovers, duration
}

// ReadTableMode : 'tables' ou 'covers' (défaut, et repli au moindre doute).
func ReadTableMode(ctx context.Context, db *sql.DB, merchantID string) string {
	mode, _ := readTableSettings(ctx, db, merchantID)
	return mode
}

// openOrderMinutes : une table avec une commande ouverte est occupée au
// moins jusqu'à maintenant + 15 min (§5.2).
const openOrderMinutes = 15

// snapshotMargin : occupations chargées autour d'une réservation à placer.
// Seules celles qui la chevauchent bloquent une table ; les voisines
// départagent deux tables équivalentes (moins de trous dans le service).
const snapshotMargin = 12 * time.Hour

// LoadTableSnapshot charge tables, combinaisons actives et occupations qui
// touchent [from ; to[. exclude : identifiant ou numéro d'une réservation à
// ignorer (celle qu'on modifie ou qu'on place).
func LoadTableSnapshot(ctx context.Context, db *sql.DB, merchantID string, from, to time.Time, exclude string, defaultDuration int, now time.Time) (*TableSnapshot, error) {
	snap := &TableSnapshot{}
	err := isolated(ctx, func(ctx context.Context) error {
		q := dbx.GetDB(ctx, db)

		// Type de remplissage et fuseau (dates des fermetures).
		var fill, tz string
		if err := q.QueryRowContext(ctx, `
			SELECT COALESCE((SELECT to_jsonb(bs)->>'table_fill_mode' FROM bookings_settings bs
			                 WHERE bs.merchant_id = ? ORDER BY bs.id LIMIT 1), ''),
			       COALESCE((SELECT m.timezone FROM merchant m WHERE m.id::text = ?), '')`,
			merchantID, merchantID).Scan(&fill, &tz); err != nil {
			return err
		}
		snap.Fill = tables.ParseFillMode(fill)
		snap.Loc = time.UTC
		if loc, err := time.LoadLocation(tz); err == nil && tz != "" {
			snap.Loc = loc
		}

		// Ordre de priorité : salles puis tables (rang = position), sans
		// réglage l'ordre du plan (docs/reservation-tables-v2.md §3).
		rows, err := q.QueryContext(ctx, `
			SELECT l.location_id::text, l.seats, COALESCE(l.attributes->>'walk_in_only', '') = 'true',
			       COALESCE((to_jsonb(l)->>'booking_min_covers')::int, 0), COALESCE(l.floor_id::text, '')
			FROM locations l
			LEFT JOIN floors f ON f.id = l.floor_id
			WHERE l.merchant_id = ? AND l.enabled IS TRUE AND l.seats > 0
			ORDER BY (to_jsonb(f)->>'booking_priority')::int NULLS LAST, l.floor_id NULLS LAST,
			         (to_jsonb(l)->>'booking_priority')::int NULLS LAST, l.location_order, l.location_id`, merchantID)
		if err != nil {
			return err
		}
		snap.Floors = map[string]string{}
		for rows.Next() {
			var t tables.Table
			var floor string
			if err := rows.Scan(&t.ID, &t.Seats, &t.WalkInOnly, &t.MinCovers, &floor); err != nil {
				rows.Close()
				return err
			}
			t.Rank = len(snap.Tables)
			t.Floor = floor
			snap.Floors[t.ID] = floor
			snap.Tables = append(snap.Tables, t)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		rows, err = q.QueryContext(ctx, `
			SELECT id, array_to_string(location_ids, ','), seats
			FROM table_combinations
			WHERE merchant_id = ? AND enabled`, merchantID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var c tables.Combination
			var ids string
			if err := rows.Scan(&c.ID, &ids, &c.Seats); err != nil {
				rows.Close()
				return err
			}
			c.TableIDs = strings.Split(ids, ",")
			snap.Combos = append(snap.Combos, c)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		rows, err = q.QueryContext(ctx, `
			SELECT b.booking_id::text, b.booking_number, b.booking_date_from, b.booking_date_to, b.party_size,
			       COALESCE((SELECT string_agg(bl.location_id::text, ',') FROM booked_location bl
			                 WHERE bl.booking_id = b.booking_id), ''),
			       b.status,
			       COALESCE((SELECT bool_and(COALESCE(to_jsonb(bl)->>'assigned_by', 'staff') = 'auto') FROM booked_location bl
			                 WHERE bl.booking_id = b.booking_id), FALSE)
			FROM bookings b
			WHERE b.merchant_id = ? AND b.status IN (`+ActiveStatusesSQL+`)
			  AND b.booking_date_from < ? AND b.booking_date_to > ?`, merchantID, to.UTC(), from.UTC())
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, number, ids, status string
			var start, end time.Time
			var party int
			var auto bool
			if err := rows.Scan(&id, &number, &start, &end, &party, &ids, &status, &auto); err != nil {
				rows.Close()
				return err
			}
			if exclude != "" && (id == exclude || number == exclude) {
				continue
			}
			busy := tables.Busy{Start: start.UTC(), End: end.UTC(), Party: party, Ref: id}
			if ids != "" {
				busy.TableIDs = strings.Split(ids, ",")
			}
			// Déplaçable (docs/reservation-tables-v2.md §4) : confirmée,
			// placée automatiquement, pas le jour même (date locale fixée
			// plus bas, avec les fermetures).
			busy.Movable = auto && ids != "" && NormalizeLegacyStatus(status) == StatusConfirmed
			snap.Busy = append(snap.Busy, busy)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		// Commandes ouvertes : la table est prise de l'ouverture jusqu'à
		// max(ouverture + durée par défaut, maintenant + 15 min).
		rows, err = q.QueryContext(ctx, `
			SELECT ol.location_id::text, o.order_id::text, o.creation_date
			FROM order_location ol
			INNER JOIN orders o ON o.order_id = ol.order_id
			WHERE o.merchant_id = ? AND o.state NOT IN ('DELETED','DONE','CANCELED','CLOSED')`, merchantID)
		if err != nil {
			return err
		}
		floor := now.UTC().Add(openOrderMinutes * time.Minute)
		for rows.Next() {
			var table, order string
			var opened time.Time
			if err := rows.Scan(&table, &order, &opened); err != nil {
				rows.Close()
				return err
			}
			end := opened.UTC().Add(time.Duration(defaultDuration) * time.Minute)
			if end.Before(floor) {
				end = floor
			}
			snap.Busy = append(snap.Busy, tables.Busy{TableIDs: []string{table}, Start: opened.UTC(), End: end, Ref: "order:" + order})
		}
		rows.Close()
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	snap.Closures = loadClosures(ctx, db, merchantID, from)
	today := civilDate(now, snap.Loc)
	for i := range snap.Busy {
		b := &snap.Busy[i]
		if !b.Movable {
			continue
		}
		if !civilDate(b.Start, snap.Loc).After(today) {
			b.Movable = false // jamais le jour même
			continue
		}
		b.Closed = snap.ClosedOn(b.Start)
	}
	return snap, nil
}

// loadClosures : fermetures à la réservation qui peuvent encore s'appliquer
// après from. Vide sans migration 250 ou en cas d'erreur (rien n'est fermé).
func loadClosures(ctx context.Context, db *sql.DB, merchantID string, from time.Time) []Closure {
	var out []Closure
	err := isolated(ctx, func(ctx context.Context) error {
		rows, err := dbx.GetDB(ctx, db).QueryContext(ctx, `
			SELECT id, COALESCE(floor_id::text, ''), COALESCE(location_id::text, ''), starts_on, ends_on, yearly
			FROM booking_closures
			WHERE merchant_id = ? AND deleted_at IS NULL
			  AND (yearly OR ends_on IS NULL OR ends_on >= CAST(? AS date))`,
			merchantID, from.UTC().AddDate(0, 0, -1).Format("2006-01-02"))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c Closure
			var to sql.NullTime
			if err := rows.Scan(&c.ID, &c.FloorID, &c.TableID, &c.From, &to, &c.Yearly); err != nil {
				return err
			}
			c.From = civilDate(c.From, time.UTC)
			if to.Valid {
				d := civilDate(to.Time, time.UTC)
				c.To = &d
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	if err != nil && !dbx.IsMissingSchema(err) {
		logger.FromContext(ctx).Warn("booking closures not loaded", zap.String("merchant_id", merchantID), zap.Error(err))
	}
	return out
}

// TablesForAvailability : le jeu de données du mode « tables » pour calculer
// des créneaux, ou nil pour rester en mode couverts (réglage, plan sans table,
// erreur signalée).
func TablesForAvailability(ctx context.Context, db *sql.DB, merchantID string, from, to time.Time, exclude string) *TableSnapshot {
	mode, duration := readTableSettings(ctx, db, merchantID)
	if mode != TableModeTables {
		return nil
	}
	snap, err := LoadTableSnapshot(ctx, db, merchantID, from, to, exclude, duration, time.Now())
	if err != nil {
		ReportTableEngineFailure(ctx, merchantID, "", "availability", err)
		return nil
	}
	if len(snap.Tables) == 0 {
		return nil // plan inutilisable : expliqué dans les réglages
	}
	return snap
}

// ReportTableEngineFailure : diagnostic booking_table_engine_failed (§7),
// l'équipe est prévenue ; la demande a été traitée en mode couverts.
func ReportTableEngineFailure(ctx context.Context, merchantID, bookingID, step string, err error) {
	msg := "fallback"
	if err != nil {
		msg = err.Error()
	}
	logger.FromContext(ctx).Error("booking table engine fell back to covers",
		zap.String("merchant_id", merchantID), zap.String("booking_id", bookingID),
		zap.String("step", step), zap.String("error", msg))
	diagnostics.Record(ctx, diagnostics.Event{
		Kind:        "booking_table_engine_failed",
		Severity:    diagnostics.SeverityError,
		MerchantID:  merchantID,
		SubjectType: "booking",
		SubjectID:   bookingID,
		Data:        map[string]any{"step": step, "error": msg},
	})
}

// PlacementOutcome : résultat de PlaceBooking. Active = false : mode couverts,
// rien n'a été fait.
type PlacementOutcome struct {
	Active         bool
	Placed         []string // tables attribuées automatiquement
	Kept           bool     // tables déjà attribuées gardées
	NeedsPlacement bool
	Moved          int // réservations déplacées pour faire de la place (§4)
}

type placementBooking struct {
	Status         string
	Start, End     time.Time
	Party          int
	NeedsPlacement bool
	TableIDs       []string
	Staff          bool // au moins une table choisie par le personnel
}

func loadPlacementBooking(ctx context.Context, db *sql.DB, merchantID, bookingID string) (*placementBooking, error) {
	q := dbx.GetDB(ctx, db)
	b := &placementBooking{}
	err := q.QueryRowContext(ctx, `
		SELECT status, booking_date_from, booking_date_to, party_size,
		       COALESCE((to_jsonb(b)->>'needs_placement')::boolean, FALSE)
		FROM bookings b
		WHERE b.merchant_id = ? AND b.booking_id = CAST(? AS INTEGER)`, merchantID, bookingID).
		Scan(&b.Status, &b.Start, &b.End, &b.Party, &b.NeedsPlacement)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b.Start, b.End = b.Start.UTC(), b.End.UTC()

	rows, err := q.QueryContext(ctx, `
		SELECT location_id::text, COALESCE(to_jsonb(bl)->>'assigned_by', 'staff')
		FROM booked_location bl
		WHERE bl.booking_id = CAST(? AS INTEGER)
		ORDER BY bl.location_id`, bookingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, by string
		if err := rows.Scan(&id, &by); err != nil {
			return nil, err
		}
		b.TableIDs = append(b.TableIDs, id)
		if by != "auto" {
			b.Staff = true
		}
	}
	return b, rows.Err()
}

// errEngineFellBack : calcul abandonné (panique, durée) ; la transaction
// revient à son point de sauvegarde, rien n'est déplacé.
var errEngineFellBack = errors.New("table engine fell back")

// PlaceBooking place une réservation confirmée en mode « tables » (§6), sous
// le verrou de capacité de l'établissement (déjà détenu si ctx est dans la
// transaction de WithCapacityLock). Ne fait jamais échouer l'appelant :
//   - sans table : la plus petite table (ou combinaison) libre, attribuée
//     'auto' ; sinon « à placer » ;
//   - tables 'auto' : gardées si elles conviennent encore, sinon replacée ;
//   - tables choisies par le personnel : jamais touchées ; « à placer » si
//     elles ne conviennent plus.
//
// Mode couverts ou réservation non confirmée : rien.
func PlaceBooking(ctx context.Context, db *sql.DB, merchantID, bookingID string) PlacementOutcome {
	mode, duration := readTableSettings(ctx, db, merchantID)
	if mode != TableModeTables {
		return PlacementOutcome{}
	}
	var out PlacementOutcome
	err := isolated(ctx, func(sctx context.Context) error {
		return WithCapacityLock(sctx, db, merchantID, func(txCtx context.Context) error {
			var err error
			out, err = placeLocked(txCtx, db, merchantID, bookingID, duration)
			return err
		})
	})
	if err != nil {
		ReportTableEngineFailure(ctx, merchantID, bookingID, "place", err)
		_ = isolated(ctx, func(ctx context.Context) error {
			return setNeedsPlacement(ctx, db, merchantID, bookingID, true)
		})
		return PlacementOutcome{Active: true, NeedsPlacement: true}
	}
	return out
}

func placeLocked(ctx context.Context, db *sql.DB, merchantID, bookingID string, defaultDuration int) (PlacementOutcome, error) {
	out := PlacementOutcome{Active: true}
	b, err := loadPlacementBooking(ctx, db, merchantID, bookingID)
	if err != nil || b == nil {
		return out, err
	}
	if NormalizeLegacyStatus(b.Status) != StatusConfirmed || !b.End.After(b.Start) {
		return out, nil
	}
	snap, err := LoadTableSnapshot(ctx, db, merchantID, b.Start.Add(-snapshotMargin), b.End.Add(snapshotMargin), bookingID, defaultDuration, time.Now())
	if err != nil {
		return out, err
	}
	req := snap.Request(b.Party, b.Start, b.End, true)
	events := bookingevents.NewRepository(db)

	if len(b.TableIDs) > 0 {
		// Tables du personnel : gardées même fermées (alerte à l'écran).
		if tablesFit(snap, b.TableIDs, req, !b.Staff) {
			out.Kept = true
			return out, flagPlacement(ctx, db, events, merchantID, bookingID, b, false, "")
		}
		if b.Staff {
			// Choix du personnel : jamais déplacé, seulement signalé.
			out.NeedsPlacement = true
			return out, flagPlacement(ctx, db, events, merchantID, bookingID, b, true, "assigned_tables_unfit")
		}
		if _, err := dbx.GetDB(ctx, db).ExecContext(ctx,
			`DELETE FROM booked_location WHERE booking_id = CAST(? AS INTEGER)`, bookingID); err != nil {
			return out, err
		}
	}

	p, ok, fellBack := SafePlace(snap, req)
	if fellBack {
		return out, errEngineFellBack
	}
	var moves []tables.Move
	if !ok {
		// Réorganisation (docs/reservation-tables-v2.md §4) : déplacer des
		// réservations placées automatiquement, jamais le jour même.
		plan, found := SafeReorganize(snap, req)
		if !found {
			out.NeedsPlacement = true
			return out, flagPlacement(ctx, db, events, merchantID, bookingID, b, true, "no_table")
		}
		if err := applyMoves(ctx, db, events, merchantID, bookingID, plan.Moves); err != nil {
			return out, err
		}
		p, moves = plan.Placement, plan.Moves
	}

	for _, id := range p.TableIDs {
		if _, err := dbx.GetDB(ctx, db).ExecContext(ctx, `
			INSERT INTO booked_location (booking_id, location_id, assigned_by)
			VALUES (CAST(? AS INTEGER), CAST(? AS INTEGER), 'auto')`, bookingID, id); err != nil {
			return out, err
		}
	}
	if err := setNeedsPlacement(ctx, db, merchantID, bookingID, false); err != nil {
		return out, err
	}
	md := map[string]any{"location_ids": p.TableIDs, "party_size": b.Party}
	if p.CombinationID != nil {
		md["combination_id"] = *p.CombinationID
	}
	if t := placementTrigger(ctx); t != "" {
		md["trigger"] = t
	}
	if len(moves) > 0 {
		ids := make([]string, 0, len(moves))
		for _, m := range moves {
			ids = append(ids, m.Ref)
		}
		md["moved_booking_ids"] = ids
	}
	if err := events.Log(ctx, bookingevents.Event{
		MerchantID: merchantID, BookingID: bookingID, EventType: bookingevents.TypeBookingAutoPlaced,
		Source: bookingevents.SourceSystem, Metadata: md,
	}); err != nil {
		return out, err
	}
	out.Placed = p.TableIDs
	out.Moved = len(moves)
	return out, nil
}

// applyMoves écrit les déplacements d'une réorganisation, dans la
// transaction du placement (tout ou rien). Chaque réservation déplacée
// garde des tables 'auto' et reçoit un événement booking_moved.
func applyMoves(ctx context.Context, db *sql.DB, events *bookingevents.Repository, merchantID, forBookingID string, moves []tables.Move) error {
	q := dbx.GetDB(ctx, db)
	for _, m := range moves {
		// Revérifié sous le verrou : uniquement des tables 'auto'.
		res, err := q.ExecContext(ctx, `
			DELETE FROM booked_location bl
			USING bookings b
			WHERE bl.booking_id = b.booking_id AND b.merchant_id = ? AND b.booking_id = CAST(? AS INTEGER)
			  AND to_jsonb(bl)->>'assigned_by' = 'auto'`, merchantID, m.Ref)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != int64(len(m.From)) {
			return fmt.Errorf("reorganize: booking %s changed meanwhile", m.Ref)
		}
		for _, id := range m.To {
			if _, err := q.ExecContext(ctx, `
				INSERT INTO booked_location (booking_id, location_id, assigned_by)
				VALUES (CAST(? AS INTEGER), CAST(? AS INTEGER), 'auto')`, m.Ref, id); err != nil {
				return err
			}
		}
		md := map[string]any{"from_location_ids": m.From, "to_location_ids": m.To, "for_booking_id": forBookingID}
		if m.CombinationID != nil {
			md["combination_id"] = *m.CombinationID
		}
		if t := placementTrigger(ctx); t != "" {
			md["trigger"] = t
		}
		if err := events.Log(ctx, bookingevents.Event{
			MerchantID: merchantID, BookingID: m.Ref, EventType: bookingevents.TypeBookingMoved,
			Source: bookingevents.SourceSystem, Metadata: md,
		}); err != nil {
			return err
		}
	}
	return nil
}

// flagPlacement écrit needs_placement ; l'événement « à placer » n'est
// journalisé qu'au passage de faux à vrai.
func flagPlacement(ctx context.Context, db *sql.DB, events *bookingevents.Repository, merchantID, bookingID string, b *placementBooking, needs bool, reason string) error {
	if needs == b.NeedsPlacement {
		return nil
	}
	if err := setNeedsPlacement(ctx, db, merchantID, bookingID, needs); err != nil {
		return err
	}
	if !needs {
		return nil
	}
	return events.Log(ctx, bookingevents.Event{
		MerchantID: merchantID, BookingID: bookingID, EventType: bookingevents.TypeBookingNeedsPlacement,
		Source:   bookingevents.SourceSystem,
		Metadata: placementMetadata(ctx, map[string]any{"reason": reason, "party_size": b.Party, "location_ids": b.TableIDs}),
	})
}

type placementTriggerKey struct{}

// WithPlacementTrigger : origine d'un replacement, notée dans le journal
// (« closure:12 » : fermeture d'une table ; « reopen:12 » : réouverture).
func WithPlacementTrigger(ctx context.Context, trigger string) context.Context {
	return context.WithValue(ctx, placementTriggerKey{}, trigger)
}

func placementTrigger(ctx context.Context) string {
	t, _ := ctx.Value(placementTriggerKey{}).(string)
	return t
}

func placementMetadata(ctx context.Context, md map[string]any) map[string]any {
	if t := placementTrigger(ctx); t != "" {
		md["trigger"] = t
	}
	return md
}

func setNeedsPlacement(ctx context.Context, db *sql.DB, merchantID, bookingID string, needs bool) error {
	_, err := dbx.GetDB(ctx, db).ExecContext(ctx, `
		UPDATE bookings SET needs_placement = ?
		WHERE merchant_id = ? AND booking_id = CAST(? AS INTEGER)`, needs, merchantID, bookingID)
	return err
}

// SetNeedsPlacement : drapeau « à placer » posé par le personnel (§6.3).
// Sans migration 242, rien (et la transaction de l'appelant reste
// utilisable).
func SetNeedsPlacement(ctx context.Context, db *sql.DB, merchantID, bookingID string, needs bool) {
	_ = isolated(ctx, func(ctx context.Context) error {
		return setNeedsPlacement(ctx, db, merchantID, bookingID, needs)
	})
}

// AutoAssignedTables : tables attribuées automatiquement à une réservation
// (vide sans migration 242 ou en cas d'erreur).
func AutoAssignedTables(ctx context.Context, db *sql.DB, bookingID string) map[string]bool {
	out := map[string]bool{}
	_ = isolated(ctx, func(ctx context.Context) error {
		rows, err := dbx.GetDB(ctx, db).QueryContext(ctx, `
			SELECT location_id::text FROM booked_location
			WHERE booking_id = CAST(? AS INTEGER) AND to_jsonb(booked_location)->>'assigned_by' = 'auto'`, bookingID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			out[id] = true
		}
		return rows.Err()
	})
	return out
}

// SuggestTables : placement proposé au personnel pour une réservation (§6.3,
// tables réservées au passage comprises). nil en mode couverts, sans place
// ou en cas d'erreur.
func SuggestTables(ctx context.Context, db *sql.DB, merchantID, bookingID string, start, end time.Time, party int) []string {
	snap := TablesForAvailability(ctx, db, merchantID, start.Add(-snapshotMargin), end.Add(snapshotMargin), bookingID)
	if snap == nil {
		return nil
	}
	p, ok, fellBack := SafePlace(snap, snap.Request(party, start.UTC(), end.UTC(), false))
	if fellBack {
		ReportTableEngineFailure(ctx, merchantID, bookingID, "suggest", nil)
		return nil
	}
	if !ok {
		return nil
	}
	return p.TableIDs
}

// TableModeReadiness : le mode « tables » peut-il être activé (§8) ? Reasons :
// "unavailable" (migration 242 absente), "no_tables" (aucune table active
// avec des places), "too_many_tables" (plus de tables.MaxTablesPerFloor dans
// une salle).
type TableModeReadiness struct {
	Ready                 bool     `json:"ready"`
	ActiveTablesWithSeats int      `json:"active_tables_with_seats"`
	Combinations          int      `json:"combinations"`
	Reasons               []string `json:"reasons"`
}

func ReadTableModeReadiness(ctx context.Context, db *sql.DB, merchantID string) TableModeReadiness {
	r := TableModeReadiness{Reasons: []string{}}
	var schema bool
	var maxPerFloor int
	err := isolated(ctx, func(ctx context.Context) error {
		q := dbx.GetDB(ctx, db)
		if err := q.QueryRowContext(ctx, `
			SELECT to_regclass('table_combinations') IS NOT NULL
			   AND (SELECT count(*) FROM information_schema.columns
			        WHERE table_schema = current_schema()
			          AND ((table_name = 'bookings_settings' AND column_name = 'table_mode')
			            OR (table_name = 'bookings' AND column_name = 'needs_placement')
			            OR (table_name = 'booked_location' AND column_name = 'assigned_by'))) = 3`).Scan(&schema); err != nil {
			return err
		}
		if err := q.QueryRowContext(ctx, `
			SELECT COALESCE(sum(n), 0), COALESCE(max(n), 0) FROM (
				SELECT floor_id, count(*) AS n FROM locations
				WHERE merchant_id = ? AND enabled IS TRUE AND seats > 0
				GROUP BY floor_id) x`, merchantID).Scan(&r.ActiveTablesWithSeats, &maxPerFloor); err != nil {
			return err
		}
		if !schema {
			return nil
		}
		return q.QueryRowContext(ctx, `SELECT count(*) FROM table_combinations WHERE merchant_id = ? AND enabled`,
			merchantID).Scan(&r.Combinations)
	})
	switch {
	case err != nil || !schema:
		r.Reasons = append(r.Reasons, "unavailable")
	case r.ActiveTablesWithSeats == 0:
		r.Reasons = append(r.Reasons, "no_tables")
	case maxPerFloor > tables.MaxTablesPerFloor:
		r.Reasons = append(r.Reasons, "too_many_tables")
	}
	r.Ready = len(r.Reasons) == 0
	return r
}

// MarkUnplacedBookings : passe unique à l'activation du mode « tables » (§8).
// Aucune réservation n'est déplacée ; les confirmées à venir sans table sont
// marquées « à placer ». Renvoie leur nombre.
func MarkUnplacedBookings(ctx context.Context, db *sql.DB, merchantID string) (int, error) {
	res, err := dbx.GetDB(ctx, db).ExecContext(ctx, `
		UPDATE bookings b SET needs_placement = TRUE
		WHERE b.merchant_id = ?
		  AND b.status IN ('`+StatusConfirmed+`', 'ACCEPTED')
		  AND b.booking_date_from > now()
		  AND NOT b.needs_placement
		  AND NOT EXISTS (SELECT 1 FROM booked_location bl WHERE bl.booking_id = b.booking_id)`, merchantID)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// NeedsPlacementSet : réservations « à placer » parmi ids (vide sans
// migration 242 ou en cas d'erreur : la liste s'affiche sans pastille).
func NeedsPlacementSet(ctx context.Context, db *sql.DB, merchantID string, ids []string) map[string]bool {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out
	}
	args := []any{merchantID}
	marks := make([]string, 0, len(ids))
	for _, id := range ids {
		marks = append(marks, "?")
		args = append(args, id)
	}
	_ = isolated(ctx, func(ctx context.Context) error {
		rows, err := dbx.GetDB(ctx, db).QueryContext(ctx, `
			SELECT booking_id::text FROM bookings
			WHERE merchant_id = ? AND booking_id::text IN (`+strings.Join(marks, ",")+`)
			  AND (to_jsonb(bookings)->>'needs_placement')::boolean`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			out[id] = true
		}
		return rows.Err()
	})
	return out
}
