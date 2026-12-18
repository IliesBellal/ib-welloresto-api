//go:build postgres_integration

package order_life_cycle

import (
	"context"
	"strconv"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/models"
)

// Retirer d'une commande ouverte une ligne qui porte une promotion échouait en
// 23503 (fk_discount_redemptions_order_item_id, sans cascade) : toute la
// modification était annulée. deleteRemovedOrderItems doit purger la liaison
// commande×remise des lignes retirées, et ne toucher à celle des lignes gardées.
func TestDeleteRemovedOrderItems_PurgesDiscountRedemptions_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	cleanupFor := func(mid string) {
		if mid == "" {
			return
		}
		for _, q := range []string{
			`DELETE FROM discount_redemptions WHERE merchant_id = $1`,
			`DELETE FROM orderitems WHERE merchant_id = $1`,
			`DELETE FROM orders WHERE merchant_id = $1`,
			`DELETE FROM discounts_products WHERE discount_id_new IN (SELECT discount_id_new FROM discounts WHERE merchant_id = $1)`,
			`DELETE FROM discounts WHERE merchant_id = $1`,
			`DELETE FROM merchant WHERE id = $1`,
		} {
			_, _ = db.ExecContext(ctx, q, mid)
		}
	}

	var oldID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM merchant WHERE siret = 'siret-delremoved' LIMIT 1`).Scan(&oldID); err == nil {
		cleanupFor(strconv.FormatInt(oldID, 10))
	}

	var merchantIntID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
		VALUES ('ITest DelRemoved', 'a', '1', 's', '75001', 'Paris', 'siret-delremoved', 'https://x', '06', 'mtok-delremoved', 'UTC')
		RETURNING id`).Scan(&merchantIntID); err != nil {
		t.Fatalf("seed merchant: %v", err)
	}
	merchantID := strconv.FormatInt(merchantIntID, 10)
	t.Cleanup(func() { cleanupFor(merchantID) })

	var discountIDNew int
	if err := db.QueryRowContext(ctx, `
		INSERT INTO discounts (discount_id, merchant_id, discount_name, discount_desc, discount_value, discount_unit, valid_from, discounted_quantity, is_cumulative, is_time_limited, available, enabled)
		VALUES ('itest-delremoved-1', $1, 'ITest Discount', 'd', 20, 'PERCENTAGE', now(), 1, false, false, true, true)
		RETURNING discount_id_new`, merchantID).Scan(&discountIDNew); err != nil {
		t.Fatalf("seed discount: %v", err)
	}
	discountIDStr := strconv.Itoa(discountIDNew)

	var orderIntID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO orders (merchant_id, order_num, brand_status, tva, ht, price, created_by)
		VALUES ($1, 1, 'ACCEPTED', 0, 1600, 1600, 'itest-delremoved-user')
		RETURNING order_id`, merchantID).Scan(&orderIntID); err != nil {
		t.Fatalf("seed order: %v", err)
	}
	orderID := strconv.FormatInt(orderIntID, 10)

	repo := NewOrdersLifeCycleRepository(db, nil)

	seedDiscountedLine := func() string {
		var id int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO orderitems (order_id, product_id, merchant_id, quantity, base_price, price)
			VALUES ($1, 1, $2, 1, 1000, 800)
			RETURNING order_item_id`, orderID, merchantID).Scan(&id); err != nil {
			t.Fatalf("seed orderitem: %v", err)
		}
		itemID := strconv.FormatInt(id, 10)
		repo.upsertOrderItemDiscountRedemption(ctx, orderID, itemID, merchantID, &discountIDStr, 1000, 800)
		var n int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM discount_redemptions WHERE order_item_id = $1`, itemID).Scan(&n); err != nil || n != 1 {
			t.Fatalf("seed redemption for order_item_id=%s: count=%d err=%v", itemID, n, err)
		}
		return itemID
	}
	keptID := seedDiscountedLine()
	removedID := seedDiscountedLine()

	// Le payload ne renvoie que la première ligne : la seconde est retirée.
	req := &models.RequestObject{
		MerchantID: merchantID,
		Order: models.OrderRequest{
			OrderID:  &orderID,
			Products: []models.OrderProductPayload{{OrderItemID: &keptID, ProductID: "1"}},
		},
	}
	if err := repo.deleteRemovedOrderItems(ctx, req); err != nil {
		t.Fatalf("deleteRemovedOrderItems on a discounted line: %v", err)
	}

	count := func(q, id string) int {
		var n int
		if err := db.QueryRowContext(ctx, q, id).Scan(&n); err != nil {
			t.Fatalf("count (%s): %v", q, err)
		}
		return n
	}
	if n := count(`SELECT count(*) FROM orderitems WHERE order_item_id = $1`, removedID); n != 0 {
		t.Fatalf("removed line still present in orderitems")
	}
	if n := count(`SELECT count(*) FROM discount_redemptions WHERE order_item_id = $1`, removedID); n != 0 {
		t.Fatalf("removed line still has %d discount_redemptions row(s)", n)
	}
	if n := count(`SELECT count(*) FROM orderitems WHERE order_item_id = $1`, keptID); n != 1 {
		t.Fatalf("kept line was deleted")
	}
	if n := count(`SELECT count(*) FROM discount_redemptions WHERE order_item_id = $1`, keptID); n != 1 {
		t.Fatalf("kept line lost its discount_redemptions row (count=%d)", n)
	}
}
