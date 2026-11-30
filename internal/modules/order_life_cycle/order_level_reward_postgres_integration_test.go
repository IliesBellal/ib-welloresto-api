//go:build postgres_integration

package order_life_cycle

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/customers"
)

// Réduction de fidélité en montant répartie dans le prix des lignes (C7,
// docs/fidelite-parcours-et-cadeaux.md §9) : portée par plusieurs lignes,
// consommée une fois, la promotion d'une ligne reste la sienne
// (discount_redemptions sans la part fidélité), rendue quand une modification
// retire la réduction de toutes les lignes.
//
// Prérequis : migrations 189 (orderitems.reward_id), 226 et 228
// (orderitems.reward_discount).
func TestOrderLevelRewardOnLines_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	var hasColumn bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'orderitems' AND column_name = 'reward_discount')`).Scan(&hasColumn); err != nil {
		t.Fatalf("check migration 228: %v", err)
	}
	if !hasColumn {
		t.Skip("migration 228 (orderitems.reward_discount) non appliquée sur cette base")
	}

	const siret = "siret-olr-itest"
	const programID = "itest-olr-lp"
	const discountID = 987210
	var merchantID string
	cleanupFor := func(mid string) {
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_rewards WHERE loyalty_program_id = $1`, programID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_programs WHERE id = $1`, programID)
		if mid == "" {
			return
		}
		for _, q := range []string{
			`DELETE FROM discount_redemptions WHERE merchant_id = $1`,
			`DELETE FROM payments WHERE merchant_id = $1`,
			`DELETE FROM orderitems WHERE merchant_id = $1`,
			`DELETE FROM order_location WHERE order_id IN (SELECT order_id FROM orders WHERE merchant_id = $1)`,
			`DELETE FROM orders WHERE merchant_id = $1`,
			`DELETE FROM discounts WHERE merchant_id = $1`,
			`DELETE FROM customer WHERE merchant_id = $1`,
			`DELETE FROM products WHERE merchant_Id = $1`,
			`DELETE FROM cash_registers WHERE merchant_id = $1`,
			`DELETE FROM merchant_parameters WHERE merchant_id = $1`,
			`DELETE FROM merchant WHERE id = $1`,
		} {
			_, _ = db.ExecContext(ctx, q, mid)
		}
	}
	var oldID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM merchant WHERE siret = $1 LIMIT 1`, siret).Scan(&oldID); err == nil {
		cleanupFor(strconv.FormatInt(oldID, 10))
	} else {
		cleanupFor("")
	}
	t.Cleanup(func() { cleanupFor(merchantID) })

	mustID := func(desc, q string, args ...interface{}) int64 {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, q, args...).Scan(&id); err != nil {
			t.Fatalf("seed %s: %v", desc, err)
		}
		return id
	}
	mustExec := func(desc, q string, args ...interface{}) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("seed %s: %v", desc, err)
		}
	}

	merchantID = strconv.FormatInt(mustID("merchant", `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
		VALUES ('ITest OLR', 'a', '1', 's', '75001', 'Paris', $1, 'https://x', '06', 'mtok-olr', 'UTC')
		RETURNING id`, siret), 10)
	mustExec("params", `INSERT INTO merchant_parameters (merchant_id, last_menu_update, cash_register_required_for_ordering) VALUES ($1, now(), true)`, merchantID)
	mustExec("cash register", `
		INSERT INTO cash_registers (merchant_id, cash_desk_id, device_id, user_id, cash_fund, start_date, closure_comment)
		VALUES ($1, 1, 'itest-olr-device', 'itest-olr-user', 10000, now(), '')`, merchantID)
	pizza := strconv.FormatInt(mustID("pizza", `INSERT INTO products (merchant_Id, name, price, category, status) VALUES ($1, 'itest-olr-pizza', 1000, 'c', '1') RETURNING product_id`, merchantID), 10)
	vin := strconv.FormatInt(mustID("vin", `INSERT INTO products (merchant_Id, name, price, category, status) VALUES ($1, 'itest-olr-vin', 2200, 'c', '1') RETURNING product_id`, merchantID), 10)
	customerID := strconv.FormatInt(mustID("customer", `
		INSERT INTO customer (merchant_id, customer_name, customer_tel, customer_brand)
		VALUES ($1, 'olr-consumer', '+33000000071', 'WELLO_RESTO') RETURNING customer_id`, merchantID), 10)
	mustExec("discount", `
		INSERT INTO discounts (discount_id, discount_id_new, merchant_id, discount_name, discount_desc, discount_value, discount_unit, valid_from, discounted_quantity, is_cumulative, is_time_limited, available, enabled)
		VALUES ($1, $2, $3, 'ITest OLR promo', 'd', 20, 'PERCENTAGE', now(), 1, false, false, true, true)`,
		strconv.Itoa(discountID), discountID, merchantID)
	mustExec("program", `
		INSERT INTO customer_loyalty_programs (id, merchant_id, name, description, type, target_value, reward_type, reward_value)
		VALUES ($1, $2, 'itest', 'itest', 'orders_count', 5, 'fixed_discount', 300)`, programID, merchantID)
	reward := strconv.FormatInt(mustID("reward", `
		INSERT INTO customer_rewards (customer_id, loyalty_program_id, reward_type, reward_value, creation_date)
		VALUES ($1, $2, 'fixed_discount', 300, now()) RETURNING reward_id`, customerID, programID), 10)

	repo := NewOrdersLifeCycleRepository(db, customers.NewCustomerRepository(db))
	device, createdBy := "itest-olr-device", "itest-olr-user"
	ptr := func(n int) *int { return &n }
	str := func(s string) *string { return &s }

	// Lignes telles que le calcul du prix les rend : pizza 10 € en promotion
	// à 8 €, vin 22 € ; 3 € de réduction au prorata (0,80 € et 2,20 €).
	rewardLines := func() []models.OrderProductPayload {
		return []models.OrderProductPayload{
			{ProductID: pizza, Quantity: 1, Price: 1000, DiscountedPrice: ptr(720), DiscountID: str(strconv.Itoa(discountID)), RewardID: str(reward), RewardDiscount: ptr(80)},
			{ProductID: vin, Quantity: 1, Price: 2200, DiscountedPrice: ptr(1980), RewardID: str(reward), DiscountID: str(reward), RewardDiscount: ptr(220)},
		}
	}
	newReq := func(products []models.OrderProductPayload) *models.RequestObject {
		return &models.RequestObject{
			MerchantID: merchantID, DeviceID: &device,
			Order: models.OrderRequest{
				TTC: 2700, TVA: 300, HT: 2400, OrderType: "IN", CreatedBy: &createdBy,
				Customer: &models.CustomerRequest{CustomerID: &customerID},
				Products: products,
			},
		}
	}

	res, err := repo.CreateOrder(ctx, newReq(rewardLines()))
	if err != nil || res.Status != "success" {
		t.Fatalf("CreateOrder = (%+v, %v)", res, err)
	}
	orderID, _ := strconv.ParseInt(res.OrderID, 10, 64)

	var isUsed bool
	var usedOn int64
	if err := db.QueryRowContext(ctx, `SELECT is_used, COALESCE(used_on_order_id, 0) FROM customer_rewards WHERE reward_id = $1`, reward).Scan(&isUsed, &usedOn); err != nil {
		t.Fatalf("read reward: %v", err)
	}
	if !isUsed || usedOn != orderID {
		t.Fatalf("the reduction must be consumed once by the order, got is_used=%v used_on=%d", isUsed, usedOn)
	}

	type line struct {
		product               string
		price, rewardDiscount int
		rewardID, discountID  *int64
	}
	rows, err := db.QueryContext(ctx, `SELECT product_id::text, price, reward_discount, reward_id, discount_id FROM orderitems WHERE order_id = $1 ORDER BY price`, orderID)
	if err != nil {
		t.Fatalf("read orderitems: %v", err)
	}
	var got []line
	for rows.Next() {
		var l line
		if err := rows.Scan(&l.product, &l.price, &l.rewardDiscount, &l.rewardID, &l.discountID); err != nil {
			t.Fatalf("scan orderitems: %v", err)
		}
		got = append(got, l)
	}
	rows.Close()
	rid, _ := strconv.ParseInt(reward, 10, 64)
	if len(got) != 2 ||
		got[0].product != pizza || got[0].price != 720 || got[0].rewardDiscount != 80 || got[0].rewardID == nil || *got[0].rewardID != rid || got[0].discountID == nil || *got[0].discountID != discountID ||
		got[1].product != vin || got[1].price != 1980 || got[1].rewardDiscount != 220 || got[1].rewardID == nil || *got[1].rewardID != rid || got[1].discountID != nil {
		t.Fatalf("orderitems = %+v: both lines must carry the reduction, the pizza keeps its promotion", got)
	}

	var promo int
	if err := db.QueryRowContext(ctx, `SELECT amount_applied_cents FROM discount_redemptions WHERE order_id = $1 AND scope = 'PRODUCT_LINE'`, orderID).Scan(&promo); err != nil {
		t.Fatalf("read discount_redemptions: %v", err)
	}
	if promo != 200 {
		t.Fatalf("the promotion must count 2 € (10 € → 8 €), not the loyalty share: got %d", promo)
	}

	// Même réduction sur une autre commande : refusée avant toute écriture.
	if res2, err := repo.CreateOrder(ctx, newReq(rewardLines())); !errors.Is(err, models.ErrRewardUnavailable) {
		t.Fatalf("second use must fail with ErrRewardUnavailable, got (%+v, %v)", res2, err)
	}
	var orders int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM orders WHERE merchant_id = $1`, merchantID).Scan(&orders); err != nil || orders != 1 {
		t.Fatalf("the refused order must not be written, got %d order(s) (%v)", orders, err)
	}

	// Modification : la réduction est retirée de toutes les lignes -> rendue.
	var items []string
	itemRows, err := db.QueryContext(ctx, `SELECT order_item_id::text FROM orderitems WHERE order_id = $1 ORDER BY price`, orderID)
	if err != nil {
		t.Fatalf("read items: %v", err)
	}
	for itemRows.Next() {
		var id string
		_ = itemRows.Scan(&id)
		items = append(items, id)
	}
	itemRows.Close()
	oid := res.OrderID
	edit := newReq([]models.OrderProductPayload{
		{ProductID: pizza, Quantity: 1, Price: 1000, DiscountedPrice: ptr(800), DiscountID: str(strconv.Itoa(discountID)), OrderItemID: &items[0]},
		{ProductID: vin, Quantity: 1, Price: 2200, OrderItemID: &items[1]},
	})
	edit.Order.OrderID = &oid
	if err := repo.UpdateOrder(ctx, edit); err != nil {
		t.Fatalf("UpdateOrder: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT is_used, COALESCE(used_on_order_id, 0) FROM customer_rewards WHERE reward_id = $1`, reward).Scan(&isUsed, &usedOn); err != nil {
		t.Fatalf("read reward after edit: %v", err)
	}
	if isUsed || usedOn != 0 {
		t.Fatalf("removing the reduction from every line must give it back, got is_used=%v used_on=%d", isUsed, usedOn)
	}
	var shares int
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(SUM(reward_discount), 0) FROM orderitems WHERE order_id = $1`, orderID).Scan(&shares); err != nil || shares != 0 {
		t.Fatalf("no line may keep a share after the edit, got %d (%v)", shares, err)
	}
}
