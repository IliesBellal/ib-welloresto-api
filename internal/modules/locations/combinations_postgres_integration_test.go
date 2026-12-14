//go:build postgres_integration

package locations

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/modules/auth"
)

// TestTableCombinations_Postgres : calcul et réconciliation des combinaisons
// (lot E, docs/reservation-tables.md §4.2, §10). Prérequis : migration 242.
func TestTableCombinations_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	var present bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('table_combinations') IS NOT NULL`).Scan(&present); err != nil {
		t.Fatal(err)
	}
	if !present {
		t.Skip("migration 242 non appliquée")
	}

	const merchantID = "itest-tables-m1"
	cleanup := func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM table_combinations WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM floor_obstacles WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM locations WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM floors WHERE merchant_id = $1`, merchantID)
	}
	cleanup()
	t.Cleanup(cleanup)

	repo := NewLocationsRepository(db)
	svc := NewLocationsService(repo)
	userCtx := middleware.WithUser(ctx, &auth.UserLoginRow{UserID: "itest", MerchantID: merchantID})

	var floor int64
	if err := db.QueryRowContext(ctx, `INSERT INTO floors (merchant_id, name) VALUES ($1, 'Salle') RETURNING id`, merchantID).Scan(&floor); err != nil {
		t.Fatal(err)
	}
	addTable := func(name string, seats int, x, y float64) string {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO locations (merchant_id, location_name, seats, floor_id, shape, current_x, current_y, current_width, current_height, angle, enabled)
			VALUES ($1, $2, $3, $4, 'square', $5, $6, 60, 60, 0, TRUE) RETURNING location_id`,
			merchantID, name, seats, floor, x, y).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return strconv.FormatInt(id, 10)
	}
	// T1 – T2 – T3 côte à côte, T4 au loin.
	t1, t2, t3, t4 := addTable("T1", 2, 100, 100), addTable("T2", 4, 170, 100), addTable("T3", 2, 240, 100), addTable("T4", 4, 700, 700)
	key := func(ids ...string) string { return strings.Join(ids, ",") }

	recompute := func(t *testing.T) map[string]TableCombination {
		t.Helper()
		if _, err := svc.recomputeCombinations(ctx, merchantID); err != nil {
			t.Fatalf("recompute: %v", err)
		}
		list, err := repo.ListCombinations(ctx, merchantID)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]TableCombination{}
		for _, c := range list {
			out[key(c.LocationIDs...)] = c
		}
		return out
	}

	t.Run("calcul", func(t *testing.T) {
		got := recompute(t)
		if len(got) != 3 {
			t.Fatalf("got %v", got)
		}
		if c := got[key(t1, t2)]; c.Seats != 6 || c.Source != "auto" || !c.Enabled {
			t.Fatalf("T1+T2 %+v", c)
		}
		if c := got[key(t1, t2, t3)]; c.Seats != 8 {
			t.Fatalf("T1+T2+T3 %+v", c)
		}
	})

	t.Run("corrections conservées", func(t *testing.T) {
		before := recompute(t)
		off, seats := false, 7
		if _, err := svc.UpdateCombination(userCtx, before[key(t1, t2)].ID, UpdateCombinationRequest{Enabled: &off}); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.UpdateCombination(userCtx, before[key(t2, t3)].ID, UpdateCombinationRequest{Seats: &seats}); err != nil {
			t.Fatal(err)
		}
		// T2 passe à 6 places : recalculées sauf là où elles ont été saisies.
		if _, err := db.ExecContext(ctx, `UPDATE locations SET seats = 6 WHERE location_id = $1`, t2); err != nil {
			t.Fatal(err)
		}
		got := recompute(t)
		if c := got[key(t1, t2)]; c.Enabled || c.Seats != 8 {
			t.Fatalf("désactivation perdue ou places non recalculées : %+v", c)
		}
		if c := got[key(t2, t3)]; c.Seats != 7 || !c.SeatsOverridden {
			t.Fatalf("places saisies perdues : %+v", c)
		}
	})

	t.Run("combinaison manuelle", func(t *testing.T) {
		c, err := svc.CreateCombination(userCtx, CreateCombinationRequest{LocationIDs: []string{t4, t1}})
		if err != nil {
			t.Fatal(err)
		}
		if c.Source != "manual" || c.Seats != 6 || key(c.LocationIDs...) != key(t1, t4) {
			t.Fatalf("got %+v", c)
		}
		if _, err := svc.CreateCombination(userCtx, CreateCombinationRequest{LocationIDs: []string{t1, t4}}); !errors.Is(err, errCombinationExists) {
			t.Fatalf("doublon : %v", err)
		}
		if _, err := svc.CreateCombination(userCtx, CreateCombinationRequest{LocationIDs: []string{t1}}); !errors.Is(err, errInvalidCombination) {
			t.Fatalf("une seule table : %v", err)
		}
		if got := recompute(t); got[key(t1, t4)].Source != "manual" {
			t.Fatal("combinaison manuelle supprimée par le recalcul")
		}
		// Une de ses tables disparaît : supprimée.
		if _, err := db.ExecContext(ctx, `UPDATE locations SET enabled = FALSE WHERE location_id = $1`, t4); err != nil {
			t.Fatal(err)
		}
		if _, ok := recompute(t)[key(t1, t4)]; ok {
			t.Fatal("combinaison manuelle gardée sans sa table")
		}
	})

	t.Run("suppression", func(t *testing.T) {
		got := recompute(t)
		if err := svc.DeleteCombination(userCtx, got[key(t1, t2)].ID); !errors.Is(err, errCombinationAuto) {
			t.Fatalf("combinaison calculée supprimée : %v", err)
		}
		c, err := svc.CreateCombination(userCtx, CreateCombinationRequest{LocationIDs: []string{t1, t3}, Seats: intPtr(5)})
		if err != nil {
			t.Fatal(err)
		}
		if !c.SeatsOverridden || c.Seats != 5 {
			t.Fatalf("places saisies : %+v", c)
		}
		if err := svc.DeleteCombination(userCtx, c.ID); err != nil {
			t.Fatal(err)
		}
		if err := svc.DeleteCombination(userCtx, c.ID); !errors.Is(err, errCombinationNotFound) {
			t.Fatalf("deuxième suppression : %v", err)
		}
	})

	t.Run("mur entre deux tables", func(t *testing.T) {
		if _, err := db.ExecContext(ctx, `
			INSERT INTO floor_obstacles (id, floor_id, merchant_id, type, x, y, width, height, angle)
			VALUES ('itest-tables-wall', $1, $2, 'wall', 165, 130, 4, 120, 0)`, strconv.FormatInt(floor, 10), merchantID); err != nil {
			t.Fatal(err)
		}
		got := recompute(t)
		for _, k := range []string{key(t1, t2), key(t1, t2, t3)} {
			if _, ok := got[k]; ok {
				t.Fatalf("%s gardée malgré le mur", k)
			}
		}
		if _, ok := got[key(t2, t3)]; !ok {
			t.Fatal("T2+T3 perdue")
		}
	})
}

func intPtr(v int) *int { return &v }

// TestTableCombinationsWithoutSchema_Postgres : sans la migration 242, les
// routes refusent proprement (503 combinations_unavailable), sans erreur SQL.
func TestTableCombinationsWithoutSchema_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	var present bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('table_combinations') IS NOT NULL`).Scan(&present); err != nil {
		t.Fatal(err)
	}
	if present {
		t.Skip("migration 242 appliquée")
	}

	const merchantID = "itest-tables-m2"
	cleanup := func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM locations WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM floors WHERE merchant_id = $1`, merchantID)
	}
	cleanup()
	t.Cleanup(cleanup)

	var floor int64
	if err := db.QueryRowContext(ctx, `INSERT INTO floors (merchant_id, name) VALUES ($1, 'Salle') RETURNING id`, merchantID).Scan(&floor); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, x := range []float64{100, 170} {
		var id int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO locations (merchant_id, location_name, seats, floor_id, shape, current_x, current_y, current_width, current_height, angle, enabled)
			VALUES ($1, 'T', 2, $2, 'square', $3, 100, 60, 60, 0, TRUE) RETURNING location_id`, merchantID, floor, x).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, strconv.FormatInt(id, 10))
	}

	svc := NewLocationsService(NewLocationsRepository(db))
	userCtx := middleware.WithUser(ctx, &auth.UserLoginRow{UserID: "itest", MerchantID: merchantID})
	if _, err := svc.RecomputeCombinations(userCtx); !errors.Is(err, errCombinationsUnavailable) {
		t.Fatalf("recompute : %v", err)
	}
	if _, err := svc.ListCombinations(userCtx); !errors.Is(err, errCombinationsUnavailable) {
		t.Fatalf("list : %v", err)
	}
	if _, err := svc.CreateCombination(userCtx, CreateCombinationRequest{LocationIDs: ids}); !errors.Is(err, errCombinationsUnavailable) {
		t.Fatalf("create : %v", err)
	}
	if err := svc.DeleteCombination(userCtx, 1); !errors.Is(err, errCombinationsUnavailable) {
		t.Fatalf("delete : %v", err)
	}
}
