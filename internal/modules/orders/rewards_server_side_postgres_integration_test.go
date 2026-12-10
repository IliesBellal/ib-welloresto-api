//go:build postgres_integration

package orders

import (
	"context"
	"strconv"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/models"
)

// Le calcul du prix charge lui-même les récompenses du client de la commande
// (D3 de docs/fidelite-parcours-et-cadeaux.md : plus de réglage
// automatically_add_customer_rewards, plus de liste venue du client) :
// non utilisées, non expirées, d'un programme de l'établissement.
//
// Prérequis : migrations 189 (orderitems.reward_id), 226
// (customer_rewards.expires_at) et 228 (orderitems.reward_discount).
func TestPricingLoadsCustomerRewardsServerSide_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	var hasColumn bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'customer_rewards' AND column_name = 'expires_at')`).Scan(&hasColumn); err != nil {
		t.Fatalf("check migration 226: %v", err)
	}
	if !hasColumn {
		t.Skip("migration 226 (customer_rewards.expires_at) non appliquée sur cette base")
	}

	const programA, programB = "itest-rwdsrv-prog-a", "itest-rwdsrv-prog-b"
	sirets := []string{"siret-rwdsrv-a", "siret-rwdsrv-b"}

	cleanup := func() {
		for _, prog := range []string{programA, programB} {
			for _, q := range []string{
				`DELETE FROM customer_rewards WHERE loyalty_program_id = $1`,
				`DELETE FROM customer_loyalty_program_reward_products WHERE loyalty_program_id = $1`,
				`DELETE FROM customer_loyalty_programs WHERE id = $1`,
			} {
				_, _ = db.ExecContext(ctx, q, prog)
			}
		}
		for _, siret := range sirets {
			var id int64
			if err := db.QueryRowContext(ctx, `SELECT id FROM merchant WHERE siret = $1 LIMIT 1`, siret).Scan(&id); err != nil {
				continue
			}
			mid := strconv.FormatInt(id, 10)
			for _, q := range []string{
				`DELETE FROM customer WHERE merchant_id = $1`,
				`DELETE FROM products WHERE merchant_Id = $1`,
				`DELETE FROM merchant_parameters WHERE merchant_id = $1`,
				`DELETE FROM merchant WHERE id = $1`,
			} {
				_, _ = db.ExecContext(ctx, q, mid)
			}
		}
		_, _ = db.ExecContext(ctx, `DELETE FROM tva_categories WHERE tva_id IN (9331, 9332, 9333)`)
	}
	cleanup()
	t.Cleanup(cleanup)

	mustExec := func(desc, q string, args ...interface{}) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("seed %s: %v", desc, err)
		}
	}
	mustID := func(desc, q string, args ...interface{}) int64 {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, q, args...).Scan(&id); err != nil {
			t.Fatalf("seed %s: %v", desc, err)
		}
		return id
	}

	mustExec("tva_categories", `
		INSERT INTO tva_categories (tva_id, delivery_type, tva_title, tva_desc, tva_rate, show_in_report)
		OVERRIDING SYSTEM VALUE VALUES
		(9331, 'IN', 'ITest TVA 10', 'itest', 10, TRUE),
		(9332, 'TAKE_AWAY', 'ITest TVA 5.5', 'itest', 5.5, TRUE),
		(9333, 'DELIVERY', 'ITest TVA 20', 'itest', 20, TRUE)`)

	newMerchant := func(siret string) string {
		t.Helper()
		id := mustID("merchant "+siret, `
			INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone, lat, lng)
			VALUES ('ITest RewardsServer', 'a', '1', 's', '75001', 'Paris', $1, 'https://x', '06', $1, 'Europe/Paris', 1, 2)
			RETURNING id`, siret)
		mid := strconv.FormatInt(id, 10)
		mustExec("merchant_parameters", `
			INSERT INTO merchant_parameters (merchant_id, last_menu_update, currency, is_open, delivery_fees, delivery_fees_limit, minimum_cart_for_delivery_order)
			VALUES ($1, now(), 'EUR', true, 250, 2000, 0)`, mid)
		return mid
	}
	merchantA, merchantB := newMerchant(sirets[0]), newMerchant(sirets[1])

	newProduct := func(name string, price int) string {
		return strconv.FormatInt(mustID("product "+name, `
			INSERT INTO products (merchant_Id, name, price, price_take_away, price_delivery, category, status, tva_in_id, tva_delivery_id, tva_take_away_id)
			VALUES ($1, $2, $3, $3, $3, 'itest', '1', 9331, 9333, 9332)
			RETURNING product_id`, merchantA, name, price), 10)
	}
	cheap, dear := newProduct("itest-rwdsrv-tarte", 450), newProduct("itest-rwdsrv-fondant", 650)

	newCustomer := func(tel string) string {
		return strconv.FormatInt(mustID("customer", `
			INSERT INTO customer (merchant_id, customer_first_name, customer_last_name, customer_name, customer_tel, enabled)
			VALUES ($1, 'Rwd', 'Srv', 'Rwd Srv', $2, true) RETURNING customer_id`, merchantA, tel), 10)
	}
	customer, otherCustomer := newCustomer("+33612000081"), newCustomer("+33612000082")

	for _, p := range []struct{ id, merchant string }{{programA, merchantA}, {programB, merchantB}} {
		mustExec("program "+p.id, `
			INSERT INTO customer_loyalty_programs (id, merchant_id, name, description, type, target_value, reward_type, reward_value, min_order_value, max_rewards_per_order, available, enabled)
			VALUES ($1, $2, 'itest', 'itest', 'orders_count', 5, 'free_product', 10, 0, 1, true, true)`, p.id, p.merchant)
		for i, prod := range []string{cheap, dear} {
			mustExec("program product", `
				INSERT INTO customer_loyalty_program_reward_products (id, product_id, loyalty_program_id) VALUES ($1, $2, $3)`,
				p.id+"-"+strconv.Itoa(i), prod, p.id)
		}
	}

	// expires : expression SQL de expires_at.
	newReward := func(cid, program, rewardType, expires string, used bool) string {
		return strconv.FormatInt(mustID("reward", `
			INSERT INTO customer_rewards (customer_id, loyalty_program_id, reward_type, reward_value, is_used, usage_date, expires_at, creation_date)
			VALUES ($1, $2, $3, 300, $4, CASE WHEN $4 THEN now() END, `+expires+`, now()) RETURNING reward_id`,
			cid, program, rewardType, used), 10)
	}
	usable := newReward(customer, programA, "free_product", "NULL", false)
	_ = newReward(customer, programA, "free_product", "now() - interval '1 day'", false) // expirée
	_ = newReward(customer, programA, "free_product", "NULL", true)                      // déjà utilisée
	fixed := newReward(customer, programA, "fixed_discount", "NULL", false)              // 3 € répartis sur les lignes (C7)
	_ = newReward(customer, programB, "free_product", "NULL", false)                     // programme d'un autre établissement
	foreign := newReward(otherCustomer, programA, "free_product", "NULL", false)

	repo := NewOrdersRepository(db, nil)
	svc := &OrdersService{ordersRepo: repo}
	price := func(order *models.OrderRequest) *models.PricingResponse {
		t.Helper()
		resp, err := svc.ComputePricing(ctx, &models.PricingRequest{MerchantID: merchantA, Order: order})
		if err != nil {
			t.Fatalf("ComputePricing: %v", err)
		}
		if resp == nil || resp.Status != "success" {
			t.Fatalf("unexpected pricing response: %+v", resp)
		}
		return resp
	}
	cart := func() []models.OrderProductPayload {
		return []models.OrderProductPayload{{ProductID: dear, Quantity: 1}, {ProductID: cheap, Quantity: 1}}
	}
	offeredLines := func(resp *models.PricingResponse) []models.OrderProductPayload {
		var out []models.OrderProductPayload
		for _, p := range resp.OrderRequest.Order.Products {
			if p.RewardID != nil {
				out = append(out, p)
			}
		}
		return out
	}
	cid := func(id string) *string { return &id }

	t.Run("sans liste du client : la récompense utilisable est appliquée, à la moins chère", func(t *testing.T) {
		resp := price(&models.OrderRequest{OrderType: "IN", Products: cart(), Customer: &models.CustomerRequest{CustomerID: cid(customer)}})
		lines := offeredLines(resp)
		if len(lines) != 1 || lines[0].ProductID != cheap || *lines[0].RewardID != usable || *lines[0].DiscountedPrice != 0 {
			t.Fatalf("the usable reward must free the cheapest unit, got %+v", lines)
		}
		if resp.OrderRequest.Order.TTC != 650 {
			t.Fatalf("TTC = %d, want 650 (fondant paid, tarte free)", resp.OrderRequest.Order.TTC)
		}
		if got := resp.OrderRequest.Order.UsedRewards; len(got) != 1 || got[0].RewardID != usable {
			t.Fatalf("used_rewards = %+v, want only %s", got, usable)
		}
		// Le programme limite à une récompense par commande : la réduction
		// reste disponible, proposée non appliquée.
		if len(resp.CustomerRewards) != 2 || resp.CustomerRewards[0].RewardID != usable || !resp.CustomerRewards[0].Applied ||
			resp.CustomerRewards[1].RewardID != fixed || resp.CustomerRewards[1].Applied {
			t.Fatalf("customer_rewards = %+v, want %s applied then %s available", resp.CustomerRewards, usable, fixed)
		}
		if len(resp.OrderRequest.Order.Payments) != 0 {
			t.Fatalf("no REWARD payment any more, got %+v", resp.OrderRequest.Order.Payments)
		}
	})

	t.Run("liste envoyée par le client : ignorée", func(t *testing.T) {
		resp := price(&models.OrderRequest{OrderType: "IN", Products: cart(), Customer: &models.CustomerRequest{
			CustomerID:       cid(customer),
			AvailableRewards: []models.DBReward{{RewardID: foreign, RewardType: "free_product"}},
		}})
		if got := resp.OrderRequest.Order.UsedRewards; len(got) != 1 || got[0].RewardID != usable {
			t.Fatalf("a reward of another customer must never apply, used_rewards = %+v", got)
		}
	})

	t.Run("sans produit éligible : proposée, rien n'est ajouté", func(t *testing.T) {
		other := strconv.FormatInt(mustID("product other", `
			INSERT INTO products (merchant_Id, name, price, price_take_away, price_delivery, category, status, tva_in_id, tva_delivery_id, tva_take_away_id)
			VALUES ($1, 'itest-rwdsrv-cafe', 200, 200, 200, 'itest', '1', 9331, 9333, 9332) RETURNING product_id`, merchantA), 10)
		resp := price(&models.OrderRequest{OrderType: "IN", Products: []models.OrderProductPayload{{ProductID: other, Quantity: 1}}, Customer: &models.CustomerRequest{CustomerID: cid(customer)}})
		// Le produit offert est proposé sans rien ajouter ; la réduction de
		// 3 €, elle, s'applique (plafonnée au café, commande de caisse).
		if resp.OrderRequest.Order.TTC != 0 {
			t.Fatalf("TTC = %d, want 0 (3 € reduction on a 2 € coffee)", resp.OrderRequest.Order.TTC)
		}
		var proposed, reduction bool
		for _, r := range resp.CustomerRewards {
			if r.RewardID == usable && !r.Applied && len(r.ProductIDs) == 2 {
				proposed = true
			}
			if r.RewardID == fixed && r.Applied {
				reduction = true
			}
		}
		if !proposed || !reduction {
			t.Fatalf("free product proposed and reduction applied expected, got %+v", resp.CustomerRewards)
		}
	})

	t.Run("commande Uber Eats : aucune récompense", func(t *testing.T) {
		resp := price(&models.OrderRequest{OrderType: "DELIVERY", Brand: models.BrandUberEats, Products: cart(), Customer: &models.CustomerRequest{CustomerID: cid(customer)}})
		if len(offeredLines(resp)) != 0 || len(resp.CustomerRewards) != 0 {
			t.Fatalf("marketplace orders never get rewards, got %+v", resp.CustomerRewards)
		}
	})

	t.Run("récompense offerte à la main (sans programme) et « garder pour plus tard »", func(t *testing.T) {
		other := newCustomer("+33612000083")
		manual := strconv.FormatInt(mustID("manual reward", `
			INSERT INTO customer_rewards (customer_id, loyalty_program_id, merchant_id, source, reward_type, reward_value, creation_date)
			VALUES ($1, NULL, $2, 'manual', 'free_product', 0, now()) RETURNING reward_id`, other, merchantA), 10)
		mustExec("manual reward product", `INSERT INTO customer_reward_products (reward_id, product_id) VALUES ($1, $2)`, manual, dear)
		defer func() {
			_, _ = db.ExecContext(ctx, `DELETE FROM customer_reward_products WHERE reward_id = $1`, manual)
			_, _ = db.ExecContext(ctx, `DELETE FROM customer_rewards WHERE reward_id = $1`, manual)
		}()

		resp := price(&models.OrderRequest{OrderType: "IN", Products: cart(), Customer: &models.CustomerRequest{CustomerID: cid(other)}})
		lines := offeredLines(resp)
		// Le produit de la récompense (fondant) prime sur ceux d'un programme.
		if len(lines) != 1 || lines[0].ProductID != dear || *lines[0].RewardID != manual {
			t.Fatalf("the manual reward must free its own product, got %+v", lines)
		}

		kept := price(&models.OrderRequest{OrderType: "IN", Products: cart(), Customer: &models.CustomerRequest{CustomerID: cid(other), ExcludedRewardIDs: []string{manual}}})
		if len(offeredLines(kept)) != 0 || kept.OrderRequest.Order.TTC != 1100 {
			t.Fatalf("a reward kept for later must not apply, got TTC %d", kept.OrderRequest.Order.TTC)
		}
		if _, err := db.ExecContext(ctx, `UPDATE customer_rewards SET revoked_at = now() WHERE reward_id = $1`, manual); err != nil {
			t.Fatalf("revoke: %v", err)
		}
		revoked := price(&models.OrderRequest{OrderType: "IN", Products: cart(), Customer: &models.CustomerRequest{CustomerID: cid(other)}})
		if len(offeredLines(revoked)) != 0 {
			t.Fatal("a revoked reward must not apply")
		}
	})

	t.Run("annonce « la prochaine fois » d'un parcours", func(t *testing.T) {
		const journeyID = "itest-rwdsrv-journey"
		mustExec("journey", `
			INSERT INTO customer_loyalty_programs (id, merchant_id, name, description, type, target_value, reward_type, reward_value, journey_end)
			VALUES ($1, $2, 'Parcours', 'd', 'journey', 2, 'free_product', 0, 'loop')`, journeyID, merchantA)
		step1 := mustID("step 1", `
			INSERT INTO customer_loyalty_program_steps (loyalty_program_id, position, label, orders_required, reward_type, reward_value, validity_days)
			VALUES ($1, 1, 'Entrée offerte', 1, 'free_product', 0, 30) RETURNING id`, journeyID)
		mustExec("step 2", `
			INSERT INTO customer_loyalty_program_steps (loyalty_program_id, position, label, orders_required, reward_type, reward_value, validity_days)
			VALUES ($1, 2, 'Dessert offert', 1, 'free_product', 0, 60)`, journeyID)
		mustExec("step 1 product", `INSERT INTO customer_loyalty_program_step_products (step_id, product_id) VALUES ($1, $2)`, step1, cheap)
		defer func() {
			_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_program_step_products WHERE step_id IN (SELECT id FROM customer_loyalty_program_steps WHERE loyalty_program_id = $1)`, journeyID)
			_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_program_steps WHERE loyalty_program_id = $1`, journeyID)
			_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_programs WHERE id = $1`, journeyID)
		}()

		resp := price(&models.OrderRequest{OrderType: "IN", Products: cart(), Customer: &models.CustomerRequest{CustomerID: cid(customer)}})
		var got *models.NextReward
		for i := range resp.NextRewards {
			if resp.NextRewards[i].ProgramID == journeyID {
				got = &resp.NextRewards[i]
			}
		}
		if got == nil || !got.Earned || got.Step != 1 || got.Label != "Entrée offerte" || got.ValidityDays != 30 ||
			len(got.ProductIDs) != 1 || got.ProductIDs[0] != cheap {
			t.Fatalf("first order must announce step 1, got %+v (all: %+v)", got, resp.NextRewards)
		}
		anonymous := price(&models.OrderRequest{OrderType: "IN", Products: cart()})
		if len(anonymous.NextRewards) != 0 {
			t.Fatalf("no announcement without customer, got %+v", anonymous.NextRewards)
		}
	})

	t.Run("la récompense qui expire le plus tôt passe d'abord", func(t *testing.T) {
		soon := newReward(customer, programA, "free_product", "now() + interval '10 days'", false)
		resp := price(&models.OrderRequest{OrderType: "IN", Products: cart(), Customer: &models.CustomerRequest{CustomerID: cid(customer)}})
		if got := resp.OrderRequest.Order.UsedRewards; len(got) != 1 || got[0].RewardID != soon {
			t.Fatalf("the reward expiring first must be used, used_rewards = %+v, want %s", got, soon)
		}
		if len(resp.CustomerRewards) != 3 || resp.CustomerRewards[0].RewardID != soon || resp.CustomerRewards[0].ExpiresAt == nil {
			t.Fatalf("customer_rewards must list the expiring reward first, got %+v", resp.CustomerRewards)
		}
	})
}
