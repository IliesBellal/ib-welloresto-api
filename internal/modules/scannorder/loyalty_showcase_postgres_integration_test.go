//go:build postgres_integration

package scannorder

import (
	"context"
	"strconv"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
)

// Programmes affichés sur la carte et progression du client reconnu par son
// téléphone (docs/fidelite-parcours-et-cadeaux.md §12). Migrations 229 et
// suivantes requises.
func TestLoyaltyShowcase_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	const siret = "siret-sno-loyalty"
	const qr = "itest-sno-loyalty-qr"
	const ordersProgram, journeyProgram, hiddenProgram = "itest-sno-lp-orders", "itest-sno-lp-journey", "itest-sno-lp-hidden"
	var merchantID string

	cleanupFor := func(mid string) {
		if mid == "" {
			return
		}
		for _, q := range []string{
			`DELETE FROM customer_loyalty_program_step_products WHERE step_id IN (SELECT id FROM customer_loyalty_program_steps WHERE loyalty_program_id IN (SELECT id FROM customer_loyalty_programs WHERE merchant_id = $1))`,
			`DELETE FROM customer_loyalty_program_steps WHERE loyalty_program_id IN (SELECT id FROM customer_loyalty_programs WHERE merchant_id = $1)`,
			`DELETE FROM customer_loyalty_program_reward_products WHERE loyalty_program_id IN (SELECT id FROM customer_loyalty_programs WHERE merchant_id = $1)`,
			`DELETE FROM customer_loyalty_progress WHERE loyalty_program_id IN (SELECT id FROM customer_loyalty_programs WHERE merchant_id = $1)`,
			`DELETE FROM customer_rewards WHERE merchant_id = $1`,
			`DELETE FROM customer_loyalty_programs WHERE merchant_id = $1`,
			`DELETE FROM products WHERE merchant_id = $1`,
			`DELETE FROM customer WHERE merchant_id = $1`,
			`DELETE FROM qrcodes WHERE merchant_id = $1`,
			`DELETE FROM merchant WHERE id = CAST($1 AS integer)`,
		} {
			_, _ = db.ExecContext(ctx, q, mid)
		}
	}
	var oldID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM merchant WHERE siret = $1 LIMIT 1`, siret).Scan(&oldID); err == nil {
		cleanupFor(strconv.FormatInt(oldID, 10))
	}
	t.Cleanup(func() { cleanupFor(merchantID) })

	mustID := func(desc, q string, args ...interface{}) string {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, q, args...).Scan(&id); err != nil {
			t.Fatalf("seed %s: %v", desc, err)
		}
		return strconv.FormatInt(id, 10)
	}
	mustExec := func(desc, q string, args ...interface{}) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("seed %s: %v", desc, err)
		}
	}

	merchantID = mustID("merchant", `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone, lat, lng)
		VALUES ('ITest SNO Loyalty', 'a', '1', 's', '75001', 'Paris', $1, 'https://x', '06', $1, 'Europe/Paris', 48.85, 2.35)
		RETURNING id`, siret)
	mustExec("qr", `INSERT INTO qrcodes (merchant_id, code, creation_date) VALUES ($1, $2, NULL)`, merchantID, qr)
	tiramisu := mustID("tiramisu", `INSERT INTO products (merchant_id, name, price, category, status) VALUES ($1, 'Tiramisu', 600, 'c', '1') RETURNING product_id`, merchantID)
	entree := mustID("entree", `INSERT INTO products (merchant_id, name, price, category, status) VALUES ($1, 'Burrata', 800, 'c', '1') RETURNING product_id`, merchantID)

	mustExec("orders program", `
		INSERT INTO customer_loyalty_programs (id, merchant_id, name, description, type, target_value, target_order_type, reward_type, reward_value)
		VALUES ($1, $2, 'Café fidèle', 'Le 5e dessert est offert', 'orders_count', 5, 'IN TAKE_AWAY', 'free_product', 0)`, ordersProgram, merchantID)
	mustExec("reward product", `INSERT INTO customer_loyalty_program_reward_products (id, loyalty_program_id, product_id) VALUES ('itest-sno-lprp-1', $1, $2)`, ordersProgram, tiramisu)
	mustExec("journey program", `
		INSERT INTO customer_loyalty_programs (id, merchant_id, name, description, type, target_value, target_order_type, reward_type, reward_value, journey_end)
		VALUES ($1, $2, 'Parcours', '', 'journey', 0, 'IN TAKE_AWAY DELIVERY', 'free_product', 0, 'loop')`, journeyProgram, merchantID)
	step1 := mustID("step 1", `
		INSERT INTO customer_loyalty_program_steps (loyalty_program_id, position, label, orders_required, reward_type)
		VALUES ($1, 1, 'Entrée offerte', 1, 'free_product') RETURNING id`, journeyProgram)
	mustExec("step 1 product", `INSERT INTO customer_loyalty_program_step_products (step_id, product_id) VALUES ($1, $2)`, step1, entree)
	mustExec("step 2", `
		INSERT INTO customer_loyalty_program_steps (loyalty_program_id, position, label, orders_required, reward_type, reward_value)
		VALUES ($1, 2, '-10 %', 2, 'percent_discount', 10)`, journeyProgram)
	mustExec("hidden program", `
		INSERT INTO customer_loyalty_programs (id, merchant_id, name, description, type, target_value, reward_type, reward_value, available)
		VALUES ($1, $2, 'Inactif', '', 'orders_count', 3, 'fixed_discount', 500, FALSE)`, hiddenProgram, merchantID)

	repo := NewRepository(db)
	svc := &Service{repo: repo}

	// Carte à emporter : les deux programmes actifs, avec produits et étapes.
	programs, err := repo.GetLoyaltyPrograms(ctx, merchantID, "TAKE_AWAY")
	if err != nil {
		t.Fatalf("GetLoyaltyPrograms: %v", err)
	}
	if len(programs) != 2 {
		t.Fatalf("programmes = %+v", programs)
	}
	byID := map[string]LoyaltyProgram{}
	for _, p := range programs {
		byID[p.ID] = p
	}
	o := byID[ordersProgram]
	if o.Type != "orders_count" || o.TargetValue != 5 || o.Reward.Type != "free_product" || len(o.Reward.Products) != 1 || o.Reward.Products[0].Name != "Tiramisu" {
		t.Fatalf("programme commandes = %+v", o)
	}
	j := byID[journeyProgram]
	if !j.Loop || len(j.Steps) != 2 || j.Steps[0].Label != "Entrée offerte" || len(j.Steps[0].Reward.Products) != 1 ||
		j.Steps[0].Reward.Products[0].Name != "Burrata" || j.Steps[1].OrdersRequired != 2 || j.Steps[1].Reward.Value != 10 {
		t.Fatalf("parcours = %+v", j)
	}
	// En livraison, le programme « sur place et à emporter » n'apparaît pas.
	delivery, _ := repo.GetLoyaltyPrograms(ctx, merchantID, "DELIVERY")
	if len(delivery) != 1 || delivery[0].ID != journeyProgram {
		t.Fatalf("livraison = %+v", delivery)
	}

	// Numéro inconnu : rien.
	resp, err := svc.GetLoyaltyProgress(ctx, qr, "+33600009999")
	if err != nil || resp.Recognized || len(resp.Programs) != 0 {
		t.Fatalf("inconnu = %+v, %v", resp, err)
	}

	// Client connu : 7 commandes au programme (2/5), 2 au parcours (étape 2,
	// 1/2), une récompense disponible, une utilisée.
	customer := mustID("customer", `
		INSERT INTO customer (customer_name, merchant_id, customer_tel, customer_brand) VALUES ('Sarah', $1, '+33612345678', 'WELLO_RESTO') RETURNING customer_id`, merchantID)
	mustExec("progress orders", `INSERT INTO customer_loyalty_progress (id, customer_id, loyalty_program_id, current_value) VALUES ('itest-sno-lp-1', $1, $2, 7)`, customer, ordersProgram)
	mustExec("progress journey", `INSERT INTO customer_loyalty_progress (id, customer_id, loyalty_program_id, current_value) VALUES ('itest-sno-lp-2', $1, $2, 2)`, customer, journeyProgram)
	mustExec("reward", `
		INSERT INTO customer_rewards (customer_id, merchant_id, loyalty_program_id, reward_type, reward_value, creation_date, expires_at)
		VALUES ($1, $2, $3, 'free_product', 0, now(), now() + interval '90 days')`, customer, merchantID, ordersProgram)
	mustExec("used reward", `
		INSERT INTO customer_rewards (customer_id, merchant_id, reward_type, reward_value, creation_date, is_used, usage_date)
		VALUES ($1, $2, 'fixed_discount', 500, now(), TRUE, now())`, customer, merchantID)

	resp, err = svc.GetLoyaltyProgress(ctx, qr, "06 12 34 56 78")
	if err != nil || !resp.Recognized {
		t.Fatalf("connu = %+v, %v", resp, err)
	}
	progress := map[string]LoyaltyProgramProgress{}
	for _, p := range resp.Programs {
		progress[p.ProgramID] = p
	}
	if p := progress[ordersProgram]; p.Done != 2 || p.Target != 5 {
		t.Fatalf("progression commandes = %+v", p)
	}
	if p := progress[journeyProgram]; p.NextStep != 2 || p.Done != 1 || p.Target != 2 {
		t.Fatalf("progression parcours = %+v", p)
	}
	if _, ok := progress[hiddenProgram]; ok {
		t.Fatal("un programme inactif ne doit pas apparaître")
	}
	if len(resp.Rewards) != 1 || resp.Rewards[0].RewardType != "free_product" || len(resp.Rewards[0].ProductIDs) != 1 ||
		resp.Rewards[0].ProductIDs[0] != tiramisu || resp.Rewards[0].ExpiresAt == nil || resp.Rewards[0].OrderTypes != "IN TAKE_AWAY DELIVERY" {
		t.Fatalf("récompenses = %+v", resp.Rewards)
	}
}
