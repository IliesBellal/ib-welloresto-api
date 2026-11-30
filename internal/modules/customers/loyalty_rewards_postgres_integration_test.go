//go:build postgres_integration

package customers

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx/pgtest"
)

// Récompenses autonomes, récompenses offertes depuis la fiche client et
// parcours (docs/fidelite-parcours-et-cadeaux.md §10). Prérequis : migration 229.
func TestManualRewardsAndJourneys_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	var hasTable bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('customer_loyalty_program_steps') IS NOT NULL`).Scan(&hasTable); err != nil || !hasTable {
		t.Skip("migration 229 non appliquée sur cette base")
	}

	const merchantID = "999941"
	var programIDs []string
	cleanup := func() {
		for _, pid := range programIDs {
			_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_program_step_products WHERE step_id IN (SELECT id FROM customer_loyalty_program_steps WHERE loyalty_program_id = $1)`, pid)
			_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_program_steps WHERE loyalty_program_id = $1`, pid)
			_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_progress_order WHERE loyalty_program_id = $1`, pid)
			_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_progress WHERE loyalty_program_id = $1`, pid)
			_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_programs WHERE id = $1`, pid)
		}
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_reward_products WHERE reward_id IN (SELECT reward_id FROM customer_rewards WHERE merchant_id = $1)`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_rewards WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM orders WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM products WHERE merchant_Id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer WHERE merchant_id = $1`, merchantID)
	}
	cleanup()
	t.Cleanup(cleanup)

	mustID := func(desc, q string, args ...interface{}) int64 {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, q, args...).Scan(&id); err != nil {
			t.Fatalf("seed %s: %v", desc, err)
		}
		return id
	}
	entree := strconv.FormatInt(mustID("entree", `INSERT INTO products (merchant_Id, name, price, category, status) VALUES ($1, 'itest-mr-entree', 600, 'c', '1') RETURNING product_id`, merchantID), 10)
	dessert := strconv.FormatInt(mustID("dessert", `INSERT INTO products (merchant_Id, name, price, category, status) VALUES ($1, 'itest-mr-dessert', 500, 'c', '1') RETURNING product_id`, merchantID), 10)
	customer := strconv.FormatInt(mustID("customer", `INSERT INTO customer (merchant_id, customer_name, customer_tel, customer_brand) VALUES ($1, 'mr', '+33600000041', 'WELLO_RESTO') RETURNING customer_id`, merchantID), 10)
	unreachable := strconv.FormatInt(mustID("unreachable", `INSERT INTO customer (merchant_id, customer_name, customer_brand) VALUES ($1, 'mr-none', 'WELLO_RESTO') RETURNING customer_id`, merchantID), 10)

	repo := NewCustomerRepository(db)
	days := func(n int) *int { return &n }

	t.Run("récompense offerte depuis la fiche : produits propres, 90 jours, auteur, motif", func(t *testing.T) {
		id, err := repo.CreateManualReward(ctx, merchantID, "77", customer, &CreateRewardRequest{
			RewardType: "free_product", ProductIDs: []string{dessert, dessert}, Note: "Attente au service",
		})
		if err != nil {
			t.Fatalf("CreateManualReward: %v", err)
		}
		var source, createdBy, note, merchant string
		var program *string
		var expires time.Time
		if err := db.QueryRowContext(ctx, `SELECT source, created_by_user_id, note, merchant_id, loyalty_program_id, expires_at FROM customer_rewards WHERE reward_id = $1`, id).
			Scan(&source, &createdBy, &note, &merchant, &program, &expires); err != nil {
			t.Fatalf("read reward: %v", err)
		}
		if source != "manual" || createdBy != "77" || note != "Attente au service" || merchant != merchantID || program != nil {
			t.Fatalf("unexpected reward row: source=%s by=%s note=%s merchant=%s program=%v", source, createdBy, note, merchant, program)
		}
		if d := time.Until(expires); d < 89*24*time.Hour || d > 91*24*time.Hour {
			t.Fatalf("default validity must be 90 days, got %v", d)
		}
		var products int
		_ = db.QueryRowContext(ctx, `SELECT count(*) FROM customer_reward_products WHERE reward_id = $1`, id).Scan(&products)
		if products != 1 {
			t.Fatalf("products must be de-duplicated, got %d", products)
		}

		loyalty, err := repo.GetCustomerLoyalty(ctx, customer, merchantID)
		if err != nil {
			t.Fatalf("GetCustomerLoyalty: %v", err)
		}
		if len(loyalty.AvailableRewards) != 1 {
			t.Fatalf("history must list the reward, got %+v", loyalty.AvailableRewards)
		}
		r := loyalty.AvailableRewards[0]
		if r.Status != "available" || r.Source != "manual" || r.Note == nil || len(r.ProductIDs) != 1 || r.ProductIDs[0] != dessert {
			t.Fatalf("unexpected history entry %+v", r)
		}

		// Suppression : une fois seulement, puis plus rien à supprimer.
		if err := repo.RevokeReward(ctx, merchantID, "77", customer, id); err != nil {
			t.Fatalf("RevokeReward: %v", err)
		}
		if err := repo.RevokeReward(ctx, merchantID, "77", customer, id); !errors.Is(err, ErrRewardNotRevocable) {
			t.Fatalf("second revoke must fail with ErrRewardNotRevocable, got %v", err)
		}
		loyalty, _ = repo.GetCustomerLoyalty(ctx, customer, merchantID)
		if loyalty.AvailableRewards[0].Status != "revoked" || loyalty.AvailableRewards[0].RevokedAt == nil {
			t.Fatalf("revoked reward must stay in history as revoked, got %+v", loyalty.AvailableRewards[0])
		}
	})

	t.Run("refus : fiche sans téléphone ni e-mail, produit d'un autre établissement, autre établissement", func(t *testing.T) {
		if _, err := repo.CreateManualReward(ctx, merchantID, "77", unreachable, &CreateRewardRequest{RewardType: "fixed_discount", RewardValue: 300}); !errors.Is(err, ErrCustomerNotReachable) {
			t.Fatalf("unreachable customer: want ErrCustomerNotReachable, got %v", err)
		}
		if _, err := repo.CreateManualReward(ctx, merchantID, "77", customer, &CreateRewardRequest{RewardType: "free_product", ProductIDs: []string{"99999999"}}); err == nil {
			t.Fatal("unknown product must be refused")
		}
		if _, err := repo.CreateManualReward(ctx, "999942", "77", customer, &CreateRewardRequest{RewardType: "fixed_discount", RewardValue: 300}); err == nil {
			t.Fatal("a customer of another merchant must be refused")
		}
		id, err := repo.CreateManualReward(ctx, merchantID, "77", customer, &CreateRewardRequest{RewardType: "percent_discount", RewardValue: 10, ValidityDays: days(0)})
		if err != nil {
			t.Fatalf("CreateManualReward (no expiry): %v", err)
		}
		var hasExpiry bool
		_ = db.QueryRowContext(ctx, `SELECT expires_at IS NOT NULL FROM customer_rewards WHERE reward_id = $1`, id).Scan(&hasExpiry)
		if hasExpiry {
			t.Fatal("validity_days = 0 means no expiry")
		}
		if err := repo.RevokeReward(ctx, "999942", "77", customer, id); !errors.Is(err, ErrRewardNotRevocable) {
			t.Fatalf("another merchant must not revoke the reward, got %v", err)
		}
	})

	t.Run("parcours : entrée, dessert, –10 % deux commandes plus tard, en boucle", func(t *testing.T) {
		programID := "itest-mr-journey"
		programIDs = append(programIDs, programID)
		req := &CreateLoyaltyProgramRequest{
			Name: "Parcours", Target: LoyaltyProgramTargetPayload{Type: programTypeJourney, OrderTypes: "IN TAKE_AWAY DELIVERY"},
			Reward: LoyaltyProgramRewardPayload{OrderTypes: "IN TAKE_AWAY DELIVERY"},
			Journey: &LoyaltyJourneyPayload{End: "loop", Steps: []LoyaltyJourneyStepPayload{
				{Label: "Entrée offerte", RewardType: "free_product", ProductIDs: []string{entree}, ValidityDays: 30},
				{Label: "Dessert offert", RewardType: "free_product", ProductIDs: []string{dessert}, MinOrderValue: 1500},
				{Label: "–10 %", OrdersRequired: 2, RewardType: "percent_discount", RewardValue: 10},
			}},
		}
		cycle, err := validateJourneyPayload(req.Journey)
		if err != nil || cycle != 4 {
			t.Fatalf("validateJourneyPayload = (%d, %v), want 4", cycle, err)
		}
		req.Target.Value = cycle
		req.Reward.Type, req.Reward.Value = req.Journey.Steps[0].RewardType, 0
		program, err := repo.CreateLoyaltyProgram(ctx, merchantID, programID, req)
		if err != nil {
			t.Fatalf("CreateLoyaltyProgram (journey): %v", err)
		}
		if program.Journey == nil || len(program.Journey.Steps) != 3 || program.Journey.Steps[0].Products[0].ID != entree || program.Target.Value != 4 {
			t.Fatalf("journey not saved as expected: %+v", program.Journey)
		}

		// Cinq commandes clôturées : étapes 1, 2, (rien), 3, puis 1 de nouveau.
		var steps []int
		for i := 0; i < 5; i++ {
			order := mustID("order", `
				INSERT INTO orders (merchant_id, customer_id, order_num, brand, brand_status, order_type, state, price, TVA, HT, created_by)
				VALUES ($1, $2, $3, 'WELLO_RESTO', 'ACCEPTED', 'IN', 'CLOSED', 2000, 182, 1818, 'itest') RETURNING order_id`, merchantID, customer, i+1)
			if err := repo.UpdateLoyaltyFromOrder(ctx, strconv.FormatInt(order, 10)); err != nil {
				t.Fatalf("UpdateLoyaltyFromOrder #%d: %v", i+1, err)
			}
		}
		rows, err := db.QueryContext(ctx, `SELECT journey_step, reward_type, COALESCE(min_order_value, 0), expires_at FROM customer_rewards WHERE loyalty_program_id = $1 ORDER BY reward_id`, programID)
		if err != nil {
			t.Fatalf("read journey rewards: %v", err)
		}
		var firstExpiry time.Time
		for rows.Next() {
			var step, min int
			var typ string
			var exp time.Time
			if err := rows.Scan(&step, &typ, &min, &exp); err != nil {
				t.Fatalf("scan: %v", err)
			}
			if len(steps) == 0 {
				firstExpiry = exp
			}
			if step == 2 && min != 1500 {
				t.Fatalf("step 2 must keep its own minimum, got %d", min)
			}
			steps = append(steps, step)
		}
		rows.Close()
		if want := []int{1, 2, 3, 1}; len(steps) != len(want) || steps[0] != 1 || steps[1] != 2 || steps[2] != 3 || steps[3] != 1 {
			t.Fatalf("journey steps issued = %v, want %v", steps, want)
		}
		if d := time.Until(firstExpiry); d < 29*24*time.Hour || d > 31*24*time.Hour {
			t.Fatalf("step 1 is valid 30 days, got %v", d)
		}

		loyalty, err := repo.GetCustomerLoyalty(ctx, customer, merchantID)
		if err != nil {
			t.Fatalf("GetCustomerLoyalty: %v", err)
		}
		var found bool
		for _, p := range loyalty.LoyaltyProgress {
			if p.LoyaltyProgramID != programID {
				continue
			}
			found = true
			if p.StepsCount != 3 || p.NextStep == nil || *p.NextStep != 2 || p.NextStepLabel != "Dessert offert" || p.OrdersRemaining == nil || *p.OrdersRemaining != 1 {
				t.Fatalf("after 5 orders the next step is 2 (dessert) in 1 order, got %+v", p)
			}
		}
		if !found {
			t.Fatal("journey progress missing")
		}
	})
}
