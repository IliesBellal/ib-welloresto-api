//go:build postgres_integration

package smsbilling

import (
	"context"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx/pgtest"
)

// Nécessite les migrations 252 et 253.
func TestRepository_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	merchants := []string{"itest-smsb-paying", "itest-smsb-setup", "itest-smsb-annual", "itest-smsb-nocustomer"}
	cleanup := func() {
		for _, m := range merchants {
			for _, table := range []string{"merchant_sms_monthly", "merchant_sms_invoice_items", "subscriptions", "platform_billing_customers"} {
				_, _ = db.ExecContext(ctx, `DELETE FROM `+table+` WHERE merchant_id = $1`, m)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	for _, m := range merchants {
		exec(`INSERT INTO merchant_sms_monthly (merchant_id, month, sms_count, segment_count, total_cost) VALUES
			($1, '2026-12-01', 10, 12, 84), ($1, '2027-01-01', 20, 30, 210), ($1, '2027-02-01', 1, 1, 7)`, m)
	}
	// Un mois à 0 : jamais facturé.
	exec(`INSERT INTO merchant_sms_monthly (merchant_id, month, sms_count, segment_count, total_cost) VALUES ('itest-smsb-paying', '2027-03-01', 0, 0, 0)`)
	// Ancienne ligne sans abonnement Stripe, puis l'abonnement réel.
	exec(`INSERT INTO subscriptions (merchant_id, package_id, stripe_subscription_id, status) VALUES ('itest-smsb-paying', 1, '', 'setup')`)
	exec(`INSERT INTO subscriptions (merchant_id, package_id, stripe_subscription_id, status) VALUES ('itest-smsb-paying', 1, 'sub_paying', 'past_due')`)
	exec(`INSERT INTO subscriptions (merchant_id, package_id, stripe_subscription_id, status) VALUES ('itest-smsb-setup', 1, '', 'active')`)
	exec(`INSERT INTO subscriptions (merchant_id, package_id, stripe_subscription_id, status, billing_cycle) VALUES ('itest-smsb-annual', 1, 'sub_annual', 'active', 'annual')`)
	exec(`INSERT INTO subscriptions (merchant_id, package_id, stripe_subscription_id, status) VALUES ('itest-smsb-nocustomer', 1, 'sub_nocustomer', 'active')`)
	for _, m := range []string{"itest-smsb-paying", "itest-smsb-setup", "itest-smsb-annual"} {
		exec(`INSERT INTO platform_billing_customers (id, merchant_id, stripe_customer_id) VALUES ($1, $1, 'cus_shared')`, m)
	}

	repo := NewRepository(db)
	from := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)
	before := time.Date(2027, time.March, 1, 0, 0, 0, 0, time.UTC)

	months, err := repo.ListUnbilled(ctx, from, before)
	if err != nil {
		t.Fatalf("ListUnbilled: %v", err)
	}
	got := map[string]Month{}
	for _, m := range months {
		if len(m.MerchantID) > 11 && m.MerchantID[:11] == "itest-smsb-" {
			got[m.MerchantID+"/"+m.Month.Format("2006-01")] = m
		}
	}
	if len(got) != 8 {
		t.Fatalf("ListUnbilled = %+v, want Jan + Feb 2027 of the 4 merchants", got)
	}
	jan := got["itest-smsb-paying/2027-01"]
	if !jan.Billable || jan.StripeSubscriptionID != "sub_paying" || jan.StripeCustomerID != "cus_shared" || jan.Segments != 30 || jan.AmountCents != 210 {
		t.Fatalf("paying merchant, January = %+v", jan)
	}
	for _, key := range []string{"itest-smsb-setup/2027-01", "itest-smsb-annual/2027-01", "itest-smsb-nocustomer/2027-01"} {
		if got[key].Billable {
			t.Fatalf("%s = %+v, want not billable", key, got[key])
		}
	}

	if err := repo.RecordBilled(ctx, jan, "ii_1"); err != nil {
		t.Fatalf("RecordBilled: %v", err)
	}
	if err := repo.RecordBilled(ctx, jan, "ii_2"); err != nil {
		t.Fatalf("RecordBilled (again): %v", err)
	}
	var itemID string
	if err := db.QueryRowContext(ctx, `SELECT stripe_invoice_item_id FROM merchant_sms_invoice_items WHERE merchant_id = 'itest-smsb-paying' AND month = '2027-01-01'`).Scan(&itemID); err != nil || itemID != "ii_1" {
		t.Fatalf("recorded line = (%q, %v), want the first one kept", itemID, err)
	}
	months, err = repo.ListUnbilled(ctx, from, before)
	if err != nil {
		t.Fatalf("ListUnbilled (after): %v", err)
	}
	for _, m := range months {
		if m.MerchantID == "itest-smsb-paying" && m.Month.Equal(from) {
			t.Fatalf("January still listed after being billed")
		}
	}
}
