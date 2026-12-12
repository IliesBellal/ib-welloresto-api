//go:build postgres_integration

package accounting

import (
	"context"
	"reflect"
	"strconv"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/orderfees"
)

// Lot C1 (docs/lignes-de-frais.md §8, test 6) : l'export comptable compte les
// frais autres que la livraison, chacun à son taux, et ne change pas sans
// eux. Sauté sans la table order_fees (migration 238).
func TestOrderVATLinesOrderFees_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()
	if !orderfees.Available(ctx, db) {
		t.Skip("table order_fees absente (migration 238)")
	}

	const siret = "siret-itest-acct-fees"
	cleanupFor := func(mid string) {
		for _, q := range []string{
			`DELETE FROM orders WHERE merchant_id = $1`,
			`DELETE FROM merchant WHERE id::text = $1`,
		} {
			_, _ = db.ExecContext(ctx, q, mid)
		}
	}
	var oldID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM merchant WHERE siret = $1 LIMIT 1`, siret).Scan(&oldID); err == nil {
		cleanupFor(strconv.FormatInt(oldID, 10))
	}
	var mid int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
		VALUES ('ITest Accounting Fees', 'a', '1', 's', '75001', 'Paris', $1, 'https://x', '06', 'mtok-acct-fees', 'UTC')
		RETURNING id`, siret).Scan(&mid); err != nil {
		t.Fatalf("seed merchant: %v", err)
	}
	merchantID := strconv.FormatInt(mid, 10)
	t.Cleanup(func() { cleanupFor(merchantID) })

	day := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	var orderID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO orders (merchant_id, order_num, brand, brand_status, state, order_type, price, TVA, HT, delivery_fees, created_by, creation_date)
		VALUES ($1, 1, 'WELLO_RESTO', 'CLOSED', 'CLOSED', 'IN', 3000, 273, 2727, 0, 'RESERVATION', $2) RETURNING order_id`,
		merchantID, day).Scan(&orderID); err != nil {
		t.Fatalf("seed order: %v", err)
	}

	repo := NewAccountingRepository(db)
	from, to := day.Truncate(24*time.Hour), day.Truncate(24*time.Hour).Add(24*time.Hour)
	for _, scope := range []orderScope{{}, {manual: true}} {
		restore := orderfees.SetForTest(false)
		old, err := repo.GetOrderVATLines(ctx, merchantID, from, to, scope)
		restore()
		if err != nil {
			t.Fatal(err)
		}
		same, err := repo.GetOrderVATLines(ctx, merchantID, from, to, scope)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(old, same) {
			t.Fatalf("scope %+v : sans frais, l'export change", scope)
		}
	}

	if _, err := db.ExecContext(ctx, `
		INSERT INTO order_fees (order_id, merchant_id, fee_type, label, amount, tva_rate)
		VALUES ($1, $2, 'no_show', 'Frais de non-présentation', 3000, 10)`, orderID, merchantID); err != nil {
		t.Fatalf("seed fee: %v", err)
	}
	lines, err := repo.GetOrderVATLines(ctx, merchantID, from, to, orderScope{})
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0].OrderID != orderID || lines[0].TTC != 3000 || lines[0].Rate != 10 ||
		!lines[0].Reported || lines[0].Title != "Frais de non-présentation" {
		t.Fatalf("lines = %+v", lines)
	}
	// Clôture manuelle : périmètre « saisie en magasin », commandes RESERVATION
	// exclues comme ScanNOrder (leurs paiements BOOKING le sont du réel, la
	// TVA doit égaler les encaissements ; docs/reservation-empreinte.md §16.2).
	lines, err = repo.GetOrderVATLines(ctx, merchantID, from, to, orderScope{manual: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 0 {
		t.Fatalf("clôture manuelle : lines = %+v, want aucune (commande RESERVATION hors périmètre)", lines)
	}
}
