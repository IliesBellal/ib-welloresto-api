//go:build postgres_integration

package order_life_cycle

import (
	"context"
	"strconv"
	"testing"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/orderfees"
)

// Lot C1 : le contrôle de cohérence compte les frais autres que la livraison
// (une commande de non-présentation sans ligne n'est pas « en écart »).
// Sauté sans la table order_fees (migration 238).
func TestOrderConsistencyOrderFees_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()
	if !orderfees.Available(ctx, db) {
		t.Skip("table order_fees absente (migration 238)")
	}

	const merchantID = "999954"
	cleanup := func() { _, _ = db.ExecContext(ctx, `DELETE FROM orders WHERE merchant_id = $1`, merchantID) }
	cleanup()
	t.Cleanup(cleanup)

	var orderID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO orders (merchant_id, order_num, brand, brand_status, state, order_type, price, TVA, HT, delivery_fees, created_by)
		VALUES ($1, 1, 'WELLO_RESTO', 'ACCEPTED', 'OPEN', 'IN', 3000, 273, 2727, 0, 'RESERVATION') RETURNING order_id`,
		merchantID).Scan(&orderID); err != nil {
		t.Fatalf("seed order: %v", err)
	}
	id := strconv.FormatInt(orderID, 10)

	c, err := loadOrderConsistency(ctx, dbx.Wrap(db), id)
	if err != nil {
		t.Fatal(err)
	}
	if !c.priceMismatch() || c.OtherFees != 0 {
		t.Fatalf("sans frais : %+v, want a mismatch (3000 vs 0)", c)
	}

	if _, err := NewOrdersLifeCycleRepository(db, nil).InsertOrderFee(ctx, id, merchantID, noShowFee()); err != nil {
		t.Fatalf("InsertOrderFee: %v", err)
	}
	if c, err = loadOrderConsistency(ctx, dbx.Wrap(db), id); err != nil {
		t.Fatal(err)
	}
	if c.OtherFees != 3000 || c.priceMismatch() {
		t.Fatalf("avec frais : %+v, want other fees 3000 and no mismatch", c)
	}
}
