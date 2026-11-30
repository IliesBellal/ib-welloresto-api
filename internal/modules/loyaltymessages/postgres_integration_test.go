//go:build postgres_integration

package loyaltymessages

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx/pgtest"
)

// Sélection des récompenses à annoncer et à rappeler, produits, marquage,
// plafond et lien « ne plus recevoir » contre le vrai schéma (migrations 229
// et 230 requises).
func TestLoyaltyMessages_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	var ready bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('loyalty_messages') IS NOT NULL`).Scan(&ready); err != nil || !ready {
		t.Skip("migration 230 non appliquée sur cette base")
	}

	const programID = "itest-lm-journey"
	cleanup := func(mid string) {
		_, _ = db.ExecContext(ctx, `DELETE FROM loyalty_messages WHERE merchant_id = $1`, mid)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_reward_products WHERE reward_id IN (SELECT reward_id FROM customer_rewards WHERE merchant_id = $1)`, mid)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_rewards WHERE merchant_id = $1`, mid)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_program_steps WHERE loyalty_program_id = $1`, programID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_programs WHERE id = $1`, programID)
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant_loyalty_settings WHERE merchant_id = $1`, mid)
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant_marketing_settings WHERE merchant_id = $1`, mid)
		_, _ = db.ExecContext(ctx, `DELETE FROM products WHERE merchant_Id = $1`, mid)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer WHERE merchant_id = $1`, mid)
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant WHERE id = CAST($1 AS integer)`, mid)
	}
	var oldID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM merchant WHERE siret = 'siret-loyalty-msg' LIMIT 1`).Scan(&oldID); err == nil {
		cleanup(strconv.FormatInt(oldID, 10))
	}
	var intID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
		VALUES ('Bistro Martin', '3 rue Serpenoise', '3', 'rue Serpenoise', '57000', 'Metz', 'siret-loyalty-msg', '', '06', 'mtok-loyalty-msg', 'Europe/Paris')
		RETURNING id`).Scan(&intID); err != nil {
		t.Fatalf("seed merchant: %v", err)
	}
	mid := strconv.FormatInt(intID, 10)
	t.Cleanup(func() { cleanup(mid) })

	mustID := func(desc, q string, args ...interface{}) string {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, q, args...).Scan(&id); err != nil {
			t.Fatalf("seed %s: %v", desc, err)
		}
		return strconv.FormatInt(id, 10)
	}
	exec := func(desc, q string, args ...interface{}) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("seed %s: %v", desc, err)
		}
	}
	customer := func(name string, consent bool) string {
		return mustID("customer "+name, `
			INSERT INTO customer (merchant_id, customer_name, customer_first_name, customer_email, customer_tel, customer_brand, advertising_consent)
			VALUES ($1, $2, $3, $4, '06 12 34 56 78', 'WELLO_RESTO', $5) RETURNING customer_id`, mid, name, name, strings.ToLower(name)+"@example.fr", consent)
	}
	camille := customer("Camille", true)
	refus := customer("Refus", false)
	tiramisu := mustID("tiramisu", `INSERT INTO products (merchant_Id, name, price, category, status) VALUES ($1, 'Tiramisu', 600, 'c', '1') RETURNING product_id`, mid)

	exec("program", `
		INSERT INTO customer_loyalty_programs (id, merchant_id, name, description, type, target_value, reward_type, reward_value)
		VALUES ($1, $2, 'Parcours', '', 'journey', 0, 'free_product', 0)`, programID, mid)
	exec("step", `
		INSERT INTO customer_loyalty_program_steps (loyalty_program_id, position, label, orders_required, reward_type)
		VALUES ($1, 2, 'Dessert offert', 1, 'free_product')`, programID)

	now := time.Date(2026, 3, 10, 13, 0, 0, 0, time.UTC)
	reward := func(customerID string, created, expires time.Time, extra string) string {
		q := `INSERT INTO customer_rewards (customer_id, merchant_id, source, reward_type, reward_value, creation_date, expires_at)
		      VALUES ($1, $2, 'manual', 'free_product', 0, $3, $4) RETURNING reward_id`
		if extra == "journey" {
			q = `INSERT INTO customer_rewards (customer_id, merchant_id, loyalty_program_id, journey_step, reward_type, reward_value, creation_date, expires_at)
			     VALUES ($1, $2, '` + programID + `', 2, 'free_product', 0, $3, $4) RETURNING reward_id`
		}
		return mustID("reward", q, customerID, mid, created, expires)
	}
	fresh := reward(camille, now.Add(-time.Hour), now.AddDate(0, 0, 90), "")
	exec("reward products", `INSERT INTO customer_reward_products (reward_id, product_id) VALUES (CAST($1 AS integer), $2)`, fresh, tiramisu)
	journey := reward(camille, now.Add(-2*time.Hour), now.AddDate(0, 0, 90), "journey")
	old := reward(camille, now.Add(-72*time.Hour), now.AddDate(0, 0, 60), "")     // trop ancienne pour l'annonce
	expiring := reward(camille, now.AddDate(0, 0, -80), now.AddDate(0, 0, 5), "") // rappel dû (7 jours)
	tooFar := reward(camille, now.AddDate(0, 0, -30), now.AddDate(0, 0, 20), "")  // fin trop lointaine
	newExpiring := reward(camille, now.Add(-time.Hour), now.AddDate(0, 0, 3), "") // trop récente pour un rappel
	refused := reward(refus, now.Add(-time.Hour), now.AddDate(0, 0, 90), "")
	used := reward(camille, now.Add(-time.Hour), now.AddDate(0, 0, 90), "")
	exec("used", `UPDATE customer_rewards SET is_used = TRUE, usage_date = $2 WHERE reward_id = CAST($1 AS integer)`, used, now)
	_, _ = old, tooFar

	repo := NewRepository(db)
	ids := func(kind string) []string {
		t.Helper()
		due, err := repo.ListDue(ctx, kind, now, 100)
		if err != nil {
			t.Fatalf("ListDue(%s): %v", kind, err)
		}
		var out []string
		for _, d := range due {
			if d.MerchantID != mid {
				continue
			}
			out = append(out, d.RewardID)
			if d.RewardID == fresh && (len(d.ProductNames) != 1 || d.ProductNames[0] != "Tiramisu" || d.MerchantName != "Bistro Martin" || d.FirstName != "Camille" || !d.Consent) {
				t.Fatalf("récompense fraîche = %+v", d)
			}
			if d.RewardID == journey && d.StepLabel != "Dessert offert" {
				t.Fatalf("libellé d'étape = %q", d.StepLabel)
			}
		}
		sort.Strings(out)
		return out
	}
	sorted := func(v ...string) []string { sort.Strings(v); return v }

	// Sans réglages : rien.
	if got := ids(KindAnnouncement); len(got) != 0 {
		t.Fatalf("sans réglages, aucune annonce attendue : %v", got)
	}
	if err := repo.SaveSettings(ctx, mid, Settings{AnnouncementEnabled: true, ReminderEnabled: true, ReminderDaysBefore: 7}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	settings, smsAvailable, _, err := repo.GetSettings(ctx, mid)
	if err != nil || !settings.AnnouncementEnabled || settings.ReminderDaysBefore != 7 || smsAvailable {
		t.Fatalf("GetSettings = %+v, sms = %v, err = %v", settings, smsAvailable, err)
	}

	wantAnnounce := sorted(fresh, journey, newExpiring, refused)
	if got := ids(KindAnnouncement); strings.Join(got, ",") != strings.Join(wantAnnounce, ",") {
		t.Fatalf("annonces = %v, want %v", got, wantAnnounce)
	}
	if got := ids(KindReminder); strings.Join(got, ",") != expiring {
		t.Fatalf("rappels = %v, want [%s]", got, expiring)
	}

	// Passage complet à 14 h (mardi) : un e-mail à Camille pour ses trois
	// récompenses, Refus écarté (non consentante).
	m := &fakeMail{}
	svc := NewService(repo, m, nil, nil, "https://scannorder.welloresto.fr", nil)
	svc.now = func() time.Time { return now }
	res, err := svc.Run(ctx)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	// Annonce de Camille et refus ; le rappel attend le plafond de fréquence
	// (l'annonce vient de partir).
	if res.Sent != 1 || res.Skipped != 1 || len(m.to) != 1 || m.to[0] != "camille@example.fr" || len(m.data[0].Rewards) != 3 {
		t.Fatalf("Run = %+v, mails = %v, data = %+v", res, m.to, m.data)
	}
	if got := ids(KindAnnouncement); len(got) != 0 {
		t.Fatalf("les annonces sont marquées : %v", got)
	}
	if got := ids(KindReminder); strings.Join(got, ",") != expiring {
		t.Fatalf("le rappel reste dû (plafond) : %v", got)
	}
	recent, err := repo.SentSince(ctx, mid, camille, now.Add(-FrequencyCap))
	if err != nil || !recent {
		t.Fatalf("SentSince = %v, %v", recent, err)
	}
	var status, channel, token string
	if err := db.QueryRowContext(ctx, `SELECT status, COALESCE(channel, ''), token FROM loyalty_messages WHERE merchant_id = $1 AND customer_id = $2`, mid, camille).
		Scan(&status, &channel, &token); err != nil || status != StatusSent || channel != ChannelEmail {
		t.Fatalf("ligne du message : %s %s %v", status, channel, err)
	}
	var refusStatus string
	if err := db.QueryRowContext(ctx, `SELECT status FROM loyalty_messages WHERE merchant_id = $1 AND customer_id = $2`, mid, refus).
		Scan(&refusStatus); err != nil || refusStatus != StatusSkippedNoConsent {
		t.Fatalf("Refus : %s %v", refusStatus, err)
	}

	// Huit jours plus tard, le rappel part (la récompense finit dans 5 jours
	// à partir de now : on garde la même date de référence et on vieillit le
	// message précédent).
	exec("age", `UPDATE loyalty_messages SET created_at = created_at - INTERVAL '8 days' WHERE merchant_id = $1`, mid)
	res, err = svc.Run(ctx)
	if err != nil || res.Sent != 1 || m.data[1].Subject != "Votre récompense chez Bistro Martin arrive à sa fin" {
		t.Fatalf("rappel : %+v, %v, %+v", res, err, m.data)
	}
	if got := ids(KindReminder); len(got) != 0 {
		t.Fatalf("le rappel est marqué : %v", got)
	}

	// Lien « ne plus recevoir » : retire puis rend le consentement.
	info, err := svc.SetOptOut(ctx, token, true)
	if err != nil || !info.OptedOut || info.MerchantName != "Bistro Martin" {
		t.Fatalf("désinscription : %+v, %v", info, err)
	}
	var consent bool
	_ = db.QueryRowContext(ctx, `SELECT advertising_consent FROM customer WHERE customer_id = CAST($1 AS integer)`, camille).Scan(&consent)
	if consent {
		t.Fatal("le consentement doit être retiré")
	}
	if info, err = svc.SetOptOut(ctx, token, false); err != nil || info.OptedOut {
		t.Fatalf("annulation : %+v, %v", info, err)
	}
}
