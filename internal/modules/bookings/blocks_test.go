package bookings

import (
	"errors"
	"testing"
	"time"

	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore"
)

func TestNormalizeBlock(t *testing.T) {
	today := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name string
		req  CreateBlockRequest
		want bookingcore.Block
		err  error
	}{
		{"un jour, toute la journée", CreateBlockRequest{StartsOn: "2026-12-31", Kind: "full", MaxCovers: 12},
			bookingcore.Block{From: "2026-12-31", To: "2026-12-31", Kind: "full"}, nil},
		{"période, plage horaire, plafond", CreateBlockRequest{StartsOn: "2026-12-24", EndsOn: "2026-12-26", TimeFrom: "19:00", TimeTo: "22:30", Kind: "limit", MaxCovers: 20},
			bookingcore.Block{From: "2026-12-24", To: "2026-12-26", TimeFrom: "19:00", TimeTo: "22:30", Kind: "limit", MaxCovers: 20}, nil},
		{"date absente", CreateBlockRequest{Kind: "full"}, bookingcore.Block{}, errBlockDates},
		{"fin avant le début", CreateBlockRequest{StartsOn: "2026-12-31", EndsOn: "2026-12-30", Kind: "full"}, bookingcore.Block{}, errBlockDates},
		{"date passée", CreateBlockRequest{StartsOn: "2026-12-24", Kind: "full"}, bookingcore.Block{}, errBlockPast},
		{"heures inversées", CreateBlockRequest{StartsOn: "2026-12-31", TimeFrom: "21:00", TimeTo: "20:00", Kind: "full"}, bookingcore.Block{}, errBlockTimes},
		{"une seule heure", CreateBlockRequest{StartsOn: "2026-12-31", TimeFrom: "21:00", Kind: "full"}, bookingcore.Block{}, errBlockTimes},
		{"plafond absent", CreateBlockRequest{StartsOn: "2026-12-31", Kind: "limit"}, bookingcore.Block{}, errBlockCovers},
		{"type inconnu", CreateBlockRequest{StartsOn: "2026-12-31", Kind: "x"}, bookingcore.Block{}, models.ErrInvalidInput},
	} {
		got, err := normalizeBlock(&c.req, today)
		if !errors.Is(err, c.err) {
			t.Errorf("%s : erreur %v, attendu %v", c.name, err, c.err)
			continue
		}
		if err == nil && got != c.want {
			t.Errorf("%s : %+v, attendu %+v", c.name, got, c.want)
		}
	}
}
