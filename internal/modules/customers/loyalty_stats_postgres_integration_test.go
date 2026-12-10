//go:build postgres_integration

package customers

import (
	"context"
	"strconv"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx/pgtest"
)

// Statistiques de la fidélité contre le vrai schéma (migrations 228 à 231).
func TestLoyaltyStats_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	var ready bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('loyalty_messages') IS NOT NULL`).Scan(&ready); err != nil || !ready {
		t.Skip("migration 231 non appliquée sur cette base")
	}

	const merchantID = "999951"
	const programID = "itest-stats-program"
	cleanup := func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM loyalty_messages WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM orderitems WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM orders WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_rewards WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_programs WHERE id = $1`, programID)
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
	exec := func(desc, q string, args ...interface{}) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("seed %s: %v", desc, err)
		}
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO customer_loyalty_programs (id, merchant_id, name, description, type, target_value, reward_type, reward_value)
		VALUES ($1, $2, 'Café fidèle', '', 'orders_count', 5, 'free_product', 0)`, programID, merchantID); err != nil {
		t.Fatalf("seed program: %v", err)
	}
	newCustomer := func(name string) int64 {
		return mustID("customer", `INSERT INTO customer (merchant_id, customer_name, customer_brand) VALUES ($1, $2, 'WELLO_RESTO') RETURNING customer_id`, merchantID, name)
	}
	ana, bob, cleo := newCustomer("ana"), newCustomer("bob"), newCustomer("cleo")

	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	reward := func(customer int64, program bool, created time.Time) int64 {
		var prog interface{}
		source := "manual"
		if program {
			prog, source = programID, "program"
		}
		return mustID("reward", `
			INSERT INTO customer_rewards (customer_id, merchant_id, loyalty_program_id, source, reward_type, reward_value, creation_date, expires_at)
			VALUES ($1, $2, $3, $4, 'free_product', 0, $5, $6) RETURNING reward_id`,
			strconv.FormatInt(customer, 10), merchantID, prog, source, created, created.AddDate(0, 0, 90))
	}
	order := func(customer int64, created time.Time, state string) int64 {
		return mustID("order", `
			INSERT INTO orders (merchant_id, order_num, brand, brand_status, state, order_type, price, TVA, HT, created_by, customer_id, creation_date)
			VALUES ($1, 1, 'WELLO_RESTO', $2, $2, 'IN', 1000, 100, 900, 'itest', $3, $4) RETURNING order_id`,
			merchantID, state, customer, created)
	}

	// Ana : récompense du programme le 25 septembre (66 jours avant now),
	// utilisée le 10 octobre sur une commande close (produit offert à 5 €,
	// deux unités d'une réduction à 0,40 €) : elle revient dans les 30 jours.
	usedReward := reward(ana, true, time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC))
	o1 := order(ana, time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC), "CLOSED")
	exec("used", `UPDATE customer_rewards SET is_used = TRUE, usage_date = $2, used_on_order_id = $3 WHERE reward_id = $1`,
		usedReward, time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC), o1)
	exec("free line", `INSERT INTO orderitems (order_id, product_id, merchant_id, quantity, price, base_price, reward_id, reward_discount)
		VALUES ($1, 1, $2, 1, 0, 500, $3, 0)`, o1, merchantID, usedReward)
	exec("share line", `INSERT INTO orderitems (order_id, product_id, merchant_id, quantity, price, base_price, reward_id, reward_discount)
		VALUES ($1, 2, $2, 2, 260, 300, $3, 40)`, o1, merchantID, usedReward)
	// Commande annulée avec une ligne offerte : pas de coût.
	o2 := order(ana, time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC), "CANCELED")
	exec("cancelled line", `INSERT INTO orderitems (order_id, product_id, merchant_id, quantity, price, base_price, reward_id, reward_discount)
		VALUES ($1, 1, $2, 1, 0, 500, $3, 0)`, o2, merchantID, usedReward)

	// Bob : cadeau de l'équipe le 25 septembre, pas revenu ; il expire le
	// 24 décembre (hors période).
	reward(bob, false, time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC))
	// Cléo : récompense du programme le 1er juillet (hors période), expirée le
	// 29 septembre (dans la période) ; une autre supprimée le 5 novembre.
	reward(cleo, true, time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC))
	revoked := reward(cleo, true, time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC))
	exec("revoke", `UPDATE customer_rewards SET revoked_at = $2 WHERE reward_id = $1`, revoked, time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC))
	// Messages : une annonce par e-mail, un rappel par SMS, un écarté.
	for _, m := range [][3]string{{"announcement", "email", "sent"}, {"reminder", "sms", "sent"}, {"announcement", "", "skipped_no_consent"}} {
		var channel interface{}
		if m[1] != "" {
			channel = m[1]
		}
		exec("message", `INSERT INTO loyalty_messages (merchant_id, customer_id, kind, channel, status, token, created_at)
			VALUES ($1, 'x', $2, $3, $4, md5(random()::text), $5)`, merchantID, m[0], channel, m[2], time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC))
	}

	stats, err := NewCustomerRepository(db).GetLoyaltyStats(ctx, merchantID, from, to, now)
	if err != nil {
		t.Fatalf("GetLoyaltyStats: %v", err)
	}
	tot := stats.Totals
	// Émises : Ana, Bob, la supprimée de Cléo (celle de juillet est hors période).
	if tot.Issued != 3 || tot.Used != 1 || tot.Expired != 1 || tot.Revoked != 1 {
		t.Fatalf("totaux = %+v", tot)
	}
	// 5,00 € offerts + 2 × 0,40 €, la commande annulée ne compte pas.
	if tot.CostOffered != 580 {
		t.Fatalf("coût offert = %d, want 580", tot.CostOffered)
	}
	// Disponible aujourd'hui : celle de Bob.
	if stats.Available != 1 {
		t.Fatalf("disponibles = %d, want 1", stats.Available)
	}
	// Retour à 30 et 60 jours : Ana et Bob éligibles (émises il y a 66 jours), Ana
	// revenue ; la supprimée de Cléo (29 jours) n'est pas encore éligible.
	if stats.Return30.Eligible != 2 || stats.Return30.Returned != 1 || stats.Return30.Rate != 0.5 {
		t.Fatalf("retour 30 = %+v", stats.Return30)
	}
	if stats.Return60.Eligible != 2 || stats.Return60.Returned != 1 {
		t.Fatalf("retour 60 = %+v", stats.Return60)
	}
	if len(stats.Programs) != 2 || stats.Programs[0].ProgramID != programID || stats.Programs[0].Name != "Café fidèle" ||
		stats.Programs[1].ProgramID != "" || stats.Programs[1].Issued != 1 {
		t.Fatalf("programmes = %+v", stats.Programs)
	}
	m := stats.Messages
	if m.AnnouncementsSent != 1 || m.RemindersSent != 1 || m.SMSSent != 1 || m.EmailsSent != 1 || m.SkippedNoConsent != 1 {
		t.Fatalf("messages = %+v", m)
	}
}
