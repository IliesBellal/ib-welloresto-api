package bookingcore

import (
	"context"
	"database/sql"
	"time"

	"go.uber.org/zap"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/logger"
)

// Blocage ponctuel des réservations en ligne (booking_blocks,
// docs/reservation-tables-v2.md §6) : une date ou une période, toute la
// journée ou une plage horaire, en mode couverts comme en mode tables. Ne
// s'applique qu'aux créneaux proposés aux clients, jamais au personnel.
const (
	// BlockFull : créneaux affichés complets.
	BlockFull = "full"
	// BlockClosed : créneaux retirés.
	BlockClosed = "closed"
	// BlockLimit : pas plus de MaxCovers couverts présents en même temps.
	BlockLimit = "limit"
)

// Block : un blocage. Dates locales de l'établissement, bornes comprises ;
// heures locales « HH:MM », fin non comprise, vides = toute la journée.
type Block struct {
	From, To         string // AAAA-MM-JJ
	TimeFrom, TimeTo string
	Kind             string
	MaxCovers        int
}

// SlotBlock : un blocage ramené à un jour, en UTC ([Start, End)).
type SlotBlock struct {
	Start, End time.Time
	Kind       string
	MaxCovers  int
}

func (b SlotBlock) covers(at time.Time) bool {
	return !at.Before(b.Start) && at.Before(b.End)
}

// BlocksOn : les blocages du jour local day (AAAA-MM-JJ), en UTC.
func BlocksOn(blocks []Block, day string, loc *time.Location) []SlotBlock {
	if loc == nil {
		loc = time.UTC
	}
	date, err := time.ParseInLocation("2006-01-02", day, loc)
	if err != nil {
		return nil
	}
	var out []SlotBlock
	for _, b := range blocks {
		if day < b.From || day > b.To {
			continue
		}
		start, end := date, date.AddDate(0, 0, 1)
		if b.TimeFrom != "" && b.TimeTo != "" {
			from, errFrom := time.ParseInLocation("2006-01-02 15:04", day+" "+b.TimeFrom, loc)
			to, errTo := time.ParseInLocation("2006-01-02 15:04", day+" "+b.TimeTo, loc)
			if errFrom != nil || errTo != nil {
				continue
			}
			start, end = from, to
		}
		out = append(out, SlotBlock{Start: start.UTC(), End: end.UTC(), Kind: b.Kind, MaxCovers: b.MaxCovers})
	}
	return out
}

// arrivalBlock : le blocage « complet » ou « fermé » qui couvre une arrivée à
// at ; « fermé » l'emporte. Vide s'il n'y en a pas.
func arrivalBlock(blocks []SlotBlock, at time.Time) string {
	kind := ""
	for _, b := range blocks {
		if !b.covers(at) {
			continue
		}
		switch b.Kind {
		case BlockClosed:
			return BlockClosed
		case BlockFull:
			kind = BlockFull
		}
	}
	return kind
}

// coversLimit : le plus petit plafond de couverts à l'instant at.
func coversLimit(blocks []SlotBlock, at time.Time) (int, bool) {
	limit, found := 0, false
	for _, b := range blocks {
		if b.Kind == BlockLimit && b.covers(at) && (!found || b.MaxCovers < limit) {
			limit, found = b.MaxCovers, true
		}
	}
	return limit, found
}

// LoadBlocks : blocages du jour local day (AAAA-MM-JJ). Vide sans migration
// 256 ou en cas d'erreur, signalée (rien n'est bloqué).
func LoadBlocks(ctx context.Context, db *sql.DB, merchantID, day string) []Block {
	var out []Block
	err := isolated(ctx, func(ctx context.Context) error {
		rows, err := dbx.GetDB(ctx, db).QueryContext(ctx, `
			SELECT to_char(starts_on, 'YYYY-MM-DD'), to_char(ends_on, 'YYYY-MM-DD'),
			       COALESCE(to_char(time_from, 'HH24:MI'), ''), COALESCE(to_char(time_to, 'HH24:MI'), ''),
			       kind, COALESCE(max_covers, 0)
			FROM booking_blocks
			WHERE merchant_id = ? AND deleted_at IS NULL
			  AND starts_on <= CAST(? AS date) AND ends_on >= CAST(? AS date)`, merchantID, day, day)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var b Block
			if err := rows.Scan(&b.From, &b.To, &b.TimeFrom, &b.TimeTo, &b.Kind, &b.MaxCovers); err != nil {
				return err
			}
			out = append(out, b)
		}
		return rows.Err()
	})
	if err != nil && !dbx.IsMissingSchema(err) {
		logger.FromContext(ctx).Error("booking blocks not loaded", zap.String("merchant_id", merchantID), zap.Error(err))
	}
	return out
}
