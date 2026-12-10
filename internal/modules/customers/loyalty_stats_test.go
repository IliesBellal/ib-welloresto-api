package customers

import (
	"errors"
	"testing"
	"time"

	"welloresto-api/internal/models"
)

func TestParseLoyaltyStatsPeriod(t *testing.T) {
	paris, _ := time.LoadLocation("Europe/Paris")
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

	from, to, err := parseLoyaltyStatsPeriod("", "", now, paris)
	if err != nil {
		t.Fatal(err)
	}
	if from.Format("2006-01-02") != "2026-09-02" || to.Format("2006-01-02") != "2026-12-01" {
		t.Fatalf("par défaut : %s → %s", from, to)
	}

	from, to, err = parseLoyaltyStatsPeriod("2026-11-01", "2026-11-30", now, paris)
	if err != nil || from.Format("2006-01-02") != "2026-11-01" || to.Format("2006-01-02") != "2026-12-01" {
		t.Fatalf("novembre : %s → %s, %v", from, to, err)
	}

	for _, c := range [][2]string{{"2026-11-30", "2026-11-01"}, {"2025-01-01", "2026-11-30"}, {"30/11/2026", ""}, {"", "hier"}} {
		if _, _, err := parseLoyaltyStatsPeriod(c[0], c[1], now, paris); !errors.Is(err, models.ErrInvalidRequestBody) {
			t.Errorf("%v : err = %v", c, err)
		}
	}
}

func TestSortProgramStats(t *testing.T) {
	p := []LoyaltyProgramStats{
		{ProgramID: "", Name: "Offertes par l'équipe", LoyaltyStatsCounts: LoyaltyStatsCounts{Issued: 50}},
		{ProgramID: "a", Name: "Café", LoyaltyStatsCounts: LoyaltyStatsCounts{Issued: 3}},
		{ProgramID: "b", Name: "Parcours", LoyaltyStatsCounts: LoyaltyStatsCounts{Issued: 9}},
	}
	sortProgramStats(p)
	if p[0].ProgramID != "b" || p[1].ProgramID != "a" || p[2].ProgramID != "" {
		t.Fatalf("ordre = %v", []string{p[0].ProgramID, p[1].ProgramID, p[2].ProgramID})
	}
}
