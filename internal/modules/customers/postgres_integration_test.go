//go:build postgres_integration

package customers

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/models"
)

func strPtrC(s string) *string  { return &s }
func f64PtrC(f float64) *float64 { return &f }

func TestCustomersRepository_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	const merchantID = "999928"
	const programID = "itest-cust-lp"

	cleanup := func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_progress_order WHERE loyalty_program_id = $1`, programID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_progress WHERE loyalty_program_id = $1`, programID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_rewards WHERE loyalty_program_id = $1`, programID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_program_target_products WHERE loyalty_program_id = $1`, programID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_program_reward_products WHERE loyalty_program_id = $1`, programID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_programs WHERE id = $1`, programID)
		_, _ = db.ExecContext(ctx, `DELETE FROM orderitems WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM orders WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM products WHERE merchant_Id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer WHERE merchant_id = $1`, merchantID)
	}
	cleanup()
	t.Cleanup(cleanup)

	repo := NewCustomerRepository(db)

	// --- UpdateOrCreateCustomer : INSERT (InsertReturningID) puis UPDATE (SET dynamique) ---
	created, err := repo.UpdateOrCreateCustomer(ctx, &models.Customer{
		MerchantID:        merchantID,
		CustomerName:      strPtrC("dupont"),
		CustomerBrand:     strPtrC("WELLO_RESTO"),
		CustomerFirstName: strPtrC("jean"),
		CustomerLastName:  strPtrC("dupont"),
		CustomerTel:       strPtrC("0612345678"),
		CustomerEmail:     strPtrC("jean.dupont@example.com"),
		CustomerLat:       f64PtrC(48.85),
		CustomerLng:       f64PtrC(2.35),
	})
	if err != nil {
		t.Fatalf("UpdateOrCreateCustomer (insert) failed against postgres: %v", err)
	}
	if created == nil || *created == "" || *created == "0" {
		t.Fatalf("expected generated customer id, got %v", created)
	}
	customerID := *created

	updated, err := repo.UpdateOrCreateCustomer(ctx, &models.Customer{
		CustomerID:    &customerID,
		MerchantID:    merchantID,
		CustomerEmail: strPtrC("jean.dupont+new@example.com"),
	})
	if err != nil || *updated != customerID {
		t.Fatalf("UpdateOrCreateCustomer (update) = (%v, %v)", updated, err)
	}

	// --- lookups ---
	got, err := repo.GetCustomerByID(ctx, customerID, merchantID)
	if err != nil || got.CustomerEmail == nil || *got.CustomerEmail != "jean.dupont+new@example.com" {
		t.Fatalf("GetCustomerByID = (%+v, %v)", got, err)
	}
	byEmail, err := repo.FindCustomerByEmail(ctx, "JEAN.DUPONT+NEW@EXAMPLE.COM", merchantID)
	if err != nil || byEmail == nil || *byEmail.CustomerID != customerID {
		t.Fatalf("FindCustomerByEmail = (%+v, %v)", byEmail, err)
	}
	byPhone, err := repo.FindCustomerByPhone(ctx, "06 12 34 56 78", merchantID)
	if err != nil || byPhone == nil || *byPhone.CustomerID != customerID {
		t.Fatalf("FindCustomerByPhone = (%+v, %v)", byPhone, err)
	}

	// --- programme de fidélité ---
	var prodID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO products (merchant_Id, name, price, category, tva_in_id, tva_take_away_id, tva_delivery_id)
		VALUES ($1, 'itest-cust-prod', 1200, 'itest', 0, 0, 0) RETURNING product_id`, merchantID).Scan(&prodID); err != nil {
		t.Fatalf("seed product: %v", err)
	}
	prodStr := strconv.FormatInt(prodID, 10)

	program, err := repo.CreateLoyaltyProgram(ctx, merchantID, programID, &CreateLoyaltyProgramRequest{
		Name:        "Carte fidelite",
		Description: "1 gratuit tous les 3",
		Target: LoyaltyProgramTargetPayload{
			Type:       "orders_count",
			Value:      3,
			OrderTypes: "IN TAKE_AWAY DELIVERY",
			ProductIDs: []string{prodStr},
		},
		Reward: LoyaltyProgramRewardPayload{
			Type:               "DISCOUNT",
			Value:              500,
			OrderTypes:         "IN TAKE_AWAY DELIVERY",
			MinOrderValue:      1000,
			MaxRewardsPerOrder: 1,
			ProductIDs:         []string{prodStr},
		},
	})
	if err != nil {
		t.Fatalf("CreateLoyaltyProgram failed against postgres: %v", err)
	}
	if program.ID != programID || len(program.Target.Products) != 1 || len(program.Reward.Products) != 1 {
		t.Fatalf("unexpected program: %+v", program)
	}

	programs, err := repo.GetLoyaltyPrograms(ctx, merchantID)
	if err != nil || len(programs) != 1 || len(programs[0].Target.Products) != 1 {
		t.Fatalf("GetLoyaltyPrograms = (%+v, %v)", programs, err)
	}

	program, err = repo.UpdateLoyaltyProgram(ctx, merchantID, programID, &UpdateLoyaltyProgramRequest{
		Name: strPtrC("Carte fidelite v2"),
	})
	if err != nil || program.Name != "Carte fidelite v2" {
		t.Fatalf("UpdateLoyaltyProgram = (%+v, %v)", program, err)
	}

	// --- progression manuelle + récompense ---
	rewards, err := repo.UpdateLoyaltyProgress(ctx, &LoyaltyProgressUpdateRequest{
		CustomerID:       customerID,
		LoyaltyProgramID: programID,
		CurrentValue:     3,
	}, merchantID)
	if err != nil {
		t.Fatalf("UpdateLoyaltyProgress failed against postgres: %v", err)
	}
	if rewards != 1 {
		t.Fatalf("expected 1 reward created at target, got %d", rewards)
	}

	loyalty, err := repo.GetCustomerLoyalty(ctx, customerID, merchantID)
	if err != nil {
		t.Fatalf("GetCustomerLoyalty failed against postgres: %v", err)
	}
	if len(loyalty.LoyaltyProgress) != 1 || loyalty.LoyaltyProgress[0].CurrentValue != 3 {
		t.Fatalf("unexpected loyalty progress: %+v", loyalty.LoyaltyProgress)
	}
	if len(loyalty.AvailableRewards) != 1 {
		t.Fatalf("expected 1 reward, got %+v", loyalty.AvailableRewards)
	}
	rewardID := loyalty.AvailableRewards[0].RewardID
	// Émise maintenant : valable 90 jours (models.RewardValidity, D6).
	if exp := loyalty.AvailableRewards[0].ExpiresAt; exp == nil || time.Until(*exp) < 89*24*time.Hour || time.Until(*exp) > 91*24*time.Hour {
		t.Fatalf("a reward issued now must expire in 90 days, got %v", exp)
	}

	// --- usage / réactivation de la récompense ---
	if err := repo.UpdateLoyaltyReward(ctx, &LoyaltyRewardUpdateRequest{
		CustomerID: customerID,
		RewardID:   rewardID,
		IsUsed:     true,
	}, merchantID); err != nil {
		t.Fatalf("UpdateLoyaltyReward failed against postgres: %v", err)
	}
	var isUsed bool
	if err := db.QueryRowContext(ctx, `SELECT is_used FROM customer_rewards WHERE reward_id = $1`, rewardID).Scan(&isUsed); err != nil {
		t.Fatalf("read back reward: %v", err)
	}
	if !isUsed {
		t.Fatal("expected reward marked used")
	}
	// Remise à « non utilisée » : la récompense est aussi détachée de sa
	// commande, sinon le recalcul de celle-ci la croirait encore consommée.
	if _, err := db.ExecContext(ctx, `UPDATE customer_rewards SET used_on_order_id = 424242 WHERE reward_id = $1`, rewardID); err != nil {
		t.Fatalf("attach reward to an order: %v", err)
	}
	if err := repo.UpdateLoyaltyReward(ctx, &LoyaltyRewardUpdateRequest{CustomerID: customerID, RewardID: rewardID, IsUsed: false}, merchantID); err != nil {
		t.Fatalf("UpdateLoyaltyReward (unused) failed: %v", err)
	}
	var usedOn *int64
	if err := db.QueryRowContext(ctx, `SELECT is_used, used_on_order_id FROM customer_rewards WHERE reward_id = $1`, rewardID).Scan(&isUsed, &usedOn); err != nil {
		t.Fatalf("read back reward (unused): %v", err)
	}
	if isUsed || usedOn != nil {
		t.Fatalf("reward set unused must be detached from its order, got is_used=%v used_on_order_id=%v", isUsed, usedOn)
	}
	// Un autre établissement ne peut pas la modifier.
	if err := repo.UpdateLoyaltyReward(ctx, &LoyaltyRewardUpdateRequest{CustomerID: customerID, RewardID: rewardID, IsUsed: true}, "999999999"); err != nil {
		t.Fatalf("UpdateLoyaltyReward (other merchant) failed: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT is_used FROM customer_rewards WHERE reward_id = $1`, rewardID).Scan(&isUsed); err != nil || isUsed {
		t.Fatalf("another merchant must not change the reward, got is_used=%v (%v)", isUsed, err)
	}
	if err := repo.UpdateLoyaltyReward(ctx, &LoyaltyRewardUpdateRequest{CustomerID: customerID, RewardID: rewardID, IsUsed: true}, merchantID); err != nil {
		t.Fatalf("UpdateLoyaltyReward (used again) failed: %v", err)
	}

	// --- UpdateLoyaltyFromOrder (stats client + progression + palier) ---
	var orderIntID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO orders (merchant_id, customer_id, order_num, brand, brand_status, order_type, state, price, TVA, HT, created_by)
		VALUES ($1, $2, 1, 'WELLO_RESTO', 'ACCEPTED', 'IN', 'CLOSED', 2400, 240, 2160, 'itest')
		RETURNING order_id`, merchantID, customerID).Scan(&orderIntID); err != nil {
		t.Fatalf("seed order: %v", err)
	}
	orderID := strconv.FormatInt(orderIntID, 10)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO orderitems (order_id, product_id, merchant_id, quantity, price)
		VALUES ($1, $2, $3, 2, 1200)`, orderIntID, prodID, merchantID); err != nil {
		t.Fatalf("seed orderitems: %v", err)
	}

	if err := repo.UpdateLoyaltyFromOrder(ctx, orderID); err != nil {
		t.Fatalf("UpdateLoyaltyFromOrder failed against postgres: %v", err)
	}
	var nbOrders, totalSpent int
	if err := db.QueryRowContext(ctx, `SELECT customer_nb_orders, customer_total_spent FROM customer WHERE customer_id = $1`, customerID).Scan(&nbOrders, &totalSpent); err != nil {
		t.Fatalf("read back customer stats: %v", err)
	}
	if nbOrders != 1 || totalSpent != 2400 {
		t.Fatalf("expected stats 1 order / 2400 spent, got %d / %d", nbOrders, totalSpent)
	}
	var progressValue int
	if err := db.QueryRowContext(ctx, `SELECT current_value FROM customer_loyalty_progress WHERE customer_id = $1 AND loyalty_program_id = $2`, customerID, programID).Scan(&progressValue); err != nil {
		t.Fatalf("read back progress: %v", err)
	}
	if progressValue != 4 {
		t.Fatalf("expected progress 3+1=4 after order, got %d", progressValue)
	}
	// Idempotence : la même commande n'est pas comptée deux fois
	if err := repo.UpdateLoyaltyFromOrder(ctx, orderID); err != nil {
		t.Fatalf("UpdateLoyaltyFromOrder (repeat) failed: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT current_value FROM customer_loyalty_progress WHERE customer_id = $1 AND loyalty_program_id = $2`, customerID, programID).Scan(&progressValue); err != nil {
		t.Fatalf("read back progress (repeat): %v", err)
	}
	if progressValue != 4 {
		t.Fatalf("expected progress unchanged on repeat, got %d", progressValue)
	}
	// PROMPT 26 : les compteurs customer_nb_orders/customer_total_spent sont
	// désormais idempotents au même titre que la progression fidélité
	// ci-dessus (orders.customer_stats_counted_at) — avant ce lot, un
	// deuxième appel les incrémentait une seconde fois.
	if err := db.QueryRowContext(ctx, `SELECT customer_nb_orders, customer_total_spent FROM customer WHERE customer_id = $1`, customerID).Scan(&nbOrders, &totalSpent); err != nil {
		t.Fatalf("read back customer stats (repeat): %v", err)
	}
	if nbOrders != 1 || totalSpent != 2400 {
		t.Fatalf("expected stats unchanged on repeat, got %d / %d", nbOrders, totalSpent)
	}

	// --- ReactivateRewards ---
	if _, err := db.ExecContext(ctx, `UPDATE customer_rewards SET used_on_order_id = $1 WHERE reward_id = $2`, orderIntID, rewardID); err != nil {
		t.Fatalf("attach reward to order: %v", err)
	}
	if err := repo.ReactivateRewards(ctx, orderID); err != nil {
		t.Fatalf("ReactivateRewards failed against postgres: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT is_used FROM customer_rewards WHERE reward_id = $1`, rewardID).Scan(&isUsed); err != nil {
		t.Fatalf("read back reactivated reward: %v", err)
	}
	if isUsed {
		t.Fatal("expected reward reactivated")
	}

	// --- listing (la recherche est couverte par search_postgres_integration_test.go :
	// elle dépend de la migration 198) ---
	listed, total, err := repo.ListCustomers(ctx, merchantID, "creation_date", "DESC", 1, 10)
	if err != nil || total != 1 || len(listed) != 1 {
		t.Fatalf("ListCustomers = (total=%d, %+v, %v)", total, listed, err)
	}

	// --- GetLoyaltyProgramByID + suppression douce ---
	byID, err := repo.GetLoyaltyProgramByID(ctx, merchantID, programID)
	if err != nil || byID.ID != programID {
		t.Fatalf("GetLoyaltyProgramByID = (%+v, %v)", byID, err)
	}
	if err := repo.DeleteLoyaltyProgram(ctx, merchantID, programID); err != nil {
		t.Fatalf("DeleteLoyaltyProgram failed against postgres: %v", err)
	}
	programs, err = repo.GetLoyaltyPrograms(ctx, merchantID)
	if err != nil || len(programs) != 0 {
		t.Fatalf("expected no programs after soft delete, got (%d, %v)", len(programs), err)
	}
}

// TestUpdateLoyaltyFromOrder_ConcurrentCalls_Postgres couvre la correction de
// la race condition (migration 177_loyalty_progress_unique_constraints) :
// avant elle, UpdateLoyaltyFromOrder vérifiait l'idempotence par un simple
// SELECT avant INSERT, sans verrou — N exécutions concurrentes pour la même
// commande pouvaient toutes passer ce test et créditer la progression
// plusieurs fois. Les deux index uniques posés par la migration, combinés à
// INSERT ... ON CONFLICT côté code, rendent ça impossible : ce test lance 20
// appels réellement concurrents (goroutines + connexions séparées) sur la
// même commande et vérifie qu'elle n'est créditée qu'une seule fois.
//
// Nécessite la migration 177 appliquée — échoue avec "there is no unique or
// exclusion constraint matching the ON CONFLICT specification" sinon
// (vérifié manuellement sur staging avant l'écriture de ce test).
func TestUpdateLoyaltyFromOrder_ConcurrentCalls_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	const merchantID = "999930"
	const programID = "itest-race-lp"

	cleanup := func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_progress_order WHERE loyalty_program_id = $1`, programID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_progress WHERE loyalty_program_id = $1`, programID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_rewards WHERE loyalty_program_id = $1`, programID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_programs WHERE id = $1`, programID)
		_, _ = db.ExecContext(ctx, `DELETE FROM orders WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer WHERE merchant_id = $1`, merchantID)
	}
	cleanup()
	t.Cleanup(cleanup)

	var customerIntID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO customer (merchant_id, customer_name, customer_tel, customer_brand)
		VALUES ($1, 'race-test', '+33000000000', 'WELLO_RESTO') RETURNING customer_id`, merchantID).Scan(&customerIntID); err != nil {
		t.Fatalf("seed customer: %v", err)
	}
	customerID := strconv.FormatInt(customerIntID, 10)

	if _, err := db.ExecContext(ctx, `
		INSERT INTO customer_loyalty_programs
			(id, merchant_id, name, description, type, target_value, target_order_type, reward_type, reward_value, rewards_order_type, enabled, available)
		VALUES ($1, $2, 'race test', 'race test', 'orders_count', 2, 'IN TAKE_AWAY DELIVERY', 'fixed_discount', 100, 'IN TAKE_AWAY DELIVERY', true, true)
	`, programID, merchantID); err != nil {
		t.Fatalf("seed program: %v", err)
	}

	var orderIntID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO orders (merchant_id, customer_id, order_num, brand, brand_status, order_type, state, price, TVA, HT, created_by)
		VALUES ($1, $2, 1, 'WELLO_RESTO', 'ACCEPTED', 'IN', 'CLOSED', 1000, 100, 900, 'itest-race')
		RETURNING order_id`, merchantID, customerID).Scan(&orderIntID); err != nil {
		t.Fatalf("seed order: %v", err)
	}
	orderID := strconv.FormatInt(orderIntID, 10)

	repo := NewCustomerRepository(db)
	const concurrency = 20
	var wg sync.WaitGroup
	errs := make([]error, concurrency)
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = repo.UpdateLoyaltyFromOrder(ctx, orderID)
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("call %d: UpdateLoyaltyFromOrder failed: %v", i, err)
		}
	}

	var ledgerCount int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM customer_loyalty_progress_order WHERE order_id = $1 AND loyalty_program_id = $2
	`, orderIntID, programID).Scan(&ledgerCount); err != nil {
		t.Fatalf("count ledger rows: %v", err)
	}
	if ledgerCount != 1 {
		t.Fatalf("expected exactly 1 ledger row after %d concurrent calls, got %d", concurrency, ledgerCount)
	}

	var progressRowCount, currentValue int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*), MAX(current_value) FROM customer_loyalty_progress WHERE customer_id = $1 AND loyalty_program_id = $2
	`, customerID, programID).Scan(&progressRowCount, &currentValue); err != nil {
		t.Fatalf("count progress rows: %v", err)
	}
	if progressRowCount != 1 {
		t.Fatalf("expected exactly 1 progress row, got %d", progressRowCount)
	}
	if currentValue != 1 {
		t.Fatalf("expected current_value=1 (credited once, not %d times), got %d", concurrency, currentValue)
	}
}
