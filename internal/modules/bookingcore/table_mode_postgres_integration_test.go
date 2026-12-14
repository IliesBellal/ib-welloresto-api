//go:build postgres_integration

package bookingcore

import (
	"context"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/utils/dbutils"
)

// TestTableModeWithoutSchema_Postgres : sans la migration 242, le mode
// « tables » reste en couverts et aucune fonction ne rend inutilisable la
// transaction de l'appelant (création, acceptation…), même quand une requête
// échoue (docs/reservation-tables.md §7).
func TestTableModeWithoutSchema_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	var present bool
	if err := db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM information_schema.columns
		               WHERE table_name = 'bookings' AND column_name = 'needs_placement')`).Scan(&present); err != nil {
		t.Fatal(err)
	}
	if present {
		t.Skip("migration 242 appliquée")
	}

	const merchantID = "999905"
	now := time.Now().UTC()
	err := dbutils.RunInTx(ctx, db, func(txCtx context.Context) error {
		if mode := ReadTableMode(txCtx, db, merchantID); mode != TableModeCovers {
			t.Errorf("mode %q, want covers", mode)
		}
		// Colonne absente : la requête échoue, le point de sauvegarde la rattrape.
		SetNeedsPlacement(txCtx, db, merchantID, "1", true)
		if out := PlaceBooking(txCtx, db, merchantID, "1"); out.Active {
			t.Errorf("placement actif sans migration : %+v", out)
		}
		if snap := TablesForAvailability(txCtx, db, merchantID, now, now.Add(time.Hour), ""); snap != nil {
			t.Error("jeu de données sans migration")
		}
		if got := NeedsPlacementSet(txCtx, db, merchantID, []string{"1"}); len(got) != 0 {
			t.Errorf("à placer sans migration : %v", got)
		}
		if got := AutoAssignedTables(txCtx, db, "1"); len(got) != 0 {
			t.Errorf("tables auto sans migration : %v", got)
		}
		if r := ReadTableModeReadiness(txCtx, db, merchantID); r.Ready || len(r.Reasons) != 1 || r.Reasons[0] != "unavailable" {
			t.Errorf("préparation %+v", r)
		}
		if _, err := LoadTableSnapshot(txCtx, db, merchantID, now, now.Add(time.Hour), "", 90, now); err == nil {
			t.Error("table_combinations absente : erreur attendue")
		}
		// La transaction doit rester utilisable.
		var one int
		return dbx.GetDB(txCtx, db).QueryRowContext(txCtx, `SELECT 1`).Scan(&one)
	})
	if err != nil {
		t.Fatalf("transaction de l'appelant rendue inutilisable : %v", err)
	}
}
