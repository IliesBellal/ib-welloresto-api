package bookingcore

import (
	"context"
	"database/sql"
	"time"
)

// Closure : fermeture à la réservation d'une salle ou d'une table
// (booking_closures, docs/reservation-tables-v2.md §3). Dates locales de
// l'établissement, bornes comprises ; To nul = sans limite. Yearly : la même
// période chaque année (du 1er novembre au 31 mars, par exemple), à partir de
// From.
type Closure struct {
	ID      int64
	FloorID string
	TableID string
	From    time.Time // date, minuit UTC
	To      *time.Time
	Yearly  bool
}

// civilDate : la date locale de t dans loc, à minuit UTC.
func civilDate(t time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// ActiveOn : la fermeture s'applique-t-elle à la date day (minuit UTC) ?
func (c Closure) ActiveOn(day time.Time) bool {
	if day.Before(c.From) {
		return false
	}
	if !c.Yearly {
		return c.To == nil || !day.After(*c.To)
	}
	if c.To == nil {
		return false // période annuelle sans fin : refusée à l'écriture
	}
	md := func(t time.Time) int { return int(t.Month())*100 + t.Day() }
	from, to, d := md(c.From), md(*c.To), md(day)
	if from <= to {
		return d >= from && d <= to
	}
	return d >= from || d <= to // à cheval sur le 1er janvier
}

// ClosedOn : tables fermées à la réservation le jour (local) de start ; nil
// s'il n'y en a aucune.
func (s *TableSnapshot) ClosedOn(start time.Time) map[string]bool {
	if s == nil || len(s.Closures) == 0 {
		return nil
	}
	day := civilDate(start, s.Loc)
	var out map[string]bool
	for _, c := range s.Closures {
		if !c.ActiveOn(day) {
			continue
		}
		if out == nil {
			out = map[string]bool{}
		}
		if c.TableID != "" {
			out[c.TableID] = true
			continue
		}
		for _, t := range s.Tables {
			if s.Floors[t.ID] == c.FloorID {
				out[t.ID] = true
			}
		}
	}
	return out
}

// OpenSeats : places des tables ouvertes à la réservation le jour de start
// (capacité du mode « tables », docs/reservation-tables-v2.md §3). Les tables
// réservées au passage comptent : le personnel peut y placer une réservation.
func (s *TableSnapshot) OpenSeats(start time.Time) int {
	if s == nil {
		return 0
	}
	closed := s.ClosedOn(start)
	n := 0
	for _, t := range s.Tables {
		if !closed[t.ID] {
			n += t.Seats
		}
	}
	return n
}

// TableModeCapacity : en mode « tables », places des tables ouvertes à la
// réservation le jour (local) de at ; ok = false en mode couverts ou si le
// plan est illisible (la capacité saisie par plage s'applique alors).
func TableModeCapacity(ctx context.Context, db *sql.DB, merchantID string, at time.Time) (int, bool) {
	snap := TablesForAvailability(ctx, db, merchantID, at, at.Add(time.Minute), "")
	if snap == nil {
		return 0, false
	}
	return snap.OpenSeats(at), true
}

// ClosedTablesAt : tables fermées à la réservation le jour (local) de at,
// parmi ids ; vide en mode couverts ou en cas d'erreur. Pour l'alerte
// « Table fermée » d'une réservation placée à la main.
func ClosedTablesAt(ctx context.Context, db *sql.DB, merchantID string, at time.Time, ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	snap := TablesForAvailability(ctx, db, merchantID, at, at.Add(time.Minute), "")
	closed := snap.ClosedOn(at)
	var out []string
	for _, id := range ids {
		if closed[id] {
			out = append(out, id)
		}
	}
	return out
}

// CivilDate : date locale de t dans loc, à minuit UTC (pour Closure.ActiveOn).
func CivilDate(t time.Time, loc *time.Location) time.Time { return civilDate(t, loc) }
