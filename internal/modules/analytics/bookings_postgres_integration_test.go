//go:build postgres_integration

package analytics

import (
	"context"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/timeutil"
)

// TestBookingStats_Postgres : onglet Réservation (GetBookingStats) — totaux
// par date du repas (absences, annulations tardives, empreintes), canaux,
// statuts, série quotidienne ; avec la migration 244, entonnoir par canal,
// sources et sites (docs/reservation-widget.md §7.3).
func TestBookingStats_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()
	const tzName = "Europe/Paris"
	tz, _ := time.LoadLocation(tzName)
	local := func(day, hour int) time.Time { return time.Date(2026, 10, day, hour, 0, 0, 0, tz) }

	var hasAudience bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('rsv_events') IS NOT NULL AND to_regclass('rsv_booking_attributions') IS NOT NULL`).Scan(&hasAudience); err != nil {
		t.Fatal(err)
	}

	var merchantIntID, customerID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
		VALUES ('ITest Booking Stats', 'addr', '1', 'street', '57000', 'Metz', 'siret-bstats', 'https://example.com', '0600000000', 'tok-bstats', $1)
		RETURNING id`, tzName).Scan(&merchantIntID); err != nil {
		t.Fatalf("seed merchant: %v", err)
	}
	merchantID := itoa(merchantIntID)
	t.Cleanup(func() {
		if hasAudience {
			_, _ = db.ExecContext(ctx, `DELETE FROM rsv_events WHERE merchant_id = $1`, merchantID)
			_, _ = db.ExecContext(ctx, `DELETE FROM rsv_booking_attributions WHERE merchant_id = $1`, merchantID)
		}
		_, _ = db.ExecContext(ctx, `DELETE FROM booking_guarantees WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM bookings WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant WHERE id = $1`, merchantIntID)
	})
	if err := db.QueryRowContext(ctx, `
		INSERT INTO customer (merchant_id, customer_name, customer_tel) VALUES ($1, 'ITest', '+33699990001') RETURNING customer_id`, merchantID).Scan(&customerID); err != nil {
		t.Fatalf("seed customer: %v", err)
	}

	seed := func(number, status, source string, party int, at time.Time, late bool) int64 {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO bookings (booking_number, merchant_id, customer_id, booking_date_from, booking_date_to, booking_duration, party_size, status, created_by, source, late_cancellation)
			VALUES ($1, $2, $3, $4, $5, 90, $6, $7, 'itest', $8, $9) RETURNING booking_id`,
			number, merchantID, customerID, at.UTC(), at.Add(90*time.Minute).UTC(), party, status, source, late).Scan(&id); err != nil {
			t.Fatalf("seed booking %s: %v", number, err)
		}
		return id
	}
	// Période : 1er au 3 octobre 2026 (passée).
	w1 := seed("BS0001", "completed", "widget", 4, local(1, 20), false)
	seed("BS0002", "no_show", "web", 2, local(1, 21), false)
	seed("BS0003", "cancelled", "widget", 3, local(2, 12), true)
	seed("BS0004", "CANCELED", "staff", 2, local(2, 13), false) // statut historique
	seed("BS0005", "confirmed", "staff", 5, local(3, 19), false)
	seed("BS0006", "awaiting_guarantee", "web", 2, local(3, 20), false) // pas encore une réservation
	seed("BS0007", "confirmed", "widget", 2, local(9, 20), false)       // hors période

	if _, err := db.ExecContext(ctx, `
		INSERT INTO booking_guarantees (booking_id, merchant_id, status, amount_per_person_cents, party_size, free_cancellation_hours, policy_text, charge_deadline, charged_amount_cents, refunded_amount_cents)
		VALUES ($1, $2, 'charged', 1000, 4, 24, 'itest', now(), 4000, 1000)`, w1, merchantID); err != nil {
		t.Fatalf("seed guarantee: %v", err)
	}

	if hasAudience {
		const v1, v2 = "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
		for _, e := range []struct {
			typ, channel, visit string
			at                  time.Time
		}{
			{"widget_load", "widget", v1, local(1, 10)},
			{"widget_open", "widget", v1, local(1, 10)},
			{"form_view", "widget", v1, local(1, 10)},
			{"slot_selected", "widget", v1, local(1, 10)},
			{"details_view", "widget", v1, local(1, 10)},
			{"widget_load", "widget", v2, local(2, 10)},
			{"form_view", "web", v2, local(2, 11)},
		} {
			if _, err := db.ExecContext(ctx, `
				INSERT INTO rsv_events (merchant_id, event_type, channel, visit_id, created_at) VALUES ($1, $2, $3, CAST($4 AS uuid), $5)`,
				merchantID, e.typ, e.channel, e.visit, e.at.UTC()); err != nil {
				t.Fatalf("seed event: %v", err)
			}
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO rsv_booking_attributions (booking_id, merchant_id, channel, source, host, created_at)
			VALUES ($1, $2, 'widget', 'instagram', 'www.le-bistrot.fr', $3)`, w1, merchantID, local(1, 10).UTC()); err != nil {
			t.Fatalf("seed attribution: %v", err)
		}
	}

	startUTC, endUTC := timeutil.LocalDayRangeBounds(local(1, 0), local(3, 0), tz)
	got, err := NewRepository(db).GetBookingStats(ctx, []string{merchantID}, startUTC, endUTC, tz, time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("GetBookingStats: %v", err)
	}

	tot := got.Totals
	if tot.Bookings != 5 {
		t.Fatalf("bookings = %d, want 5 (awaiting_guarantee and out-of-period excluded)", tot.Bookings)
	}
	if tot.Covers != 11 { // 4 + 2 + 5 ; annulées exclues
		t.Fatalf("covers = %d, want 11", tot.Covers)
	}
	if tot.PastBookings != 3 || tot.NoShows != 1 {
		t.Fatalf("past=%d no_shows=%d, want 3 and 1", tot.PastBookings, tot.NoShows)
	}
	if tot.Cancellations != 2 || tot.LateCancellations != 1 {
		t.Fatalf("cancellations=%d late=%d, want 2 and 1", tot.Cancellations, tot.LateCancellations)
	}
	if tot.GuaranteeChargedCents != 3000 {
		t.Fatalf("guarantee charged = %d, want 3000", tot.GuaranteeChargedCents)
	}

	counts := func(rows []BookingCountRow) map[string]int64 {
		m := map[string]int64{}
		for _, r := range rows {
			m[r.Key] = r.Bookings
		}
		return m
	}
	if c := counts(got.Channels); c["widget"] != 2 || c["web"] != 1 || c["staff"] != 2 {
		t.Fatalf("channels = %+v", got.Channels)
	}
	if s := counts(got.Statuses); s["cancelled"] != 2 || s["completed"] != 1 || s["no_show"] != 1 || s["confirmed"] != 1 {
		t.Fatalf("statuses = %+v (legacy CANCELED must count as cancelled)", got.Statuses)
	}
	if len(got.ByMerchant) != 1 || got.ByMerchant[0].WidgetBookings != 2 {
		t.Fatalf("by merchant = %+v", got.ByMerchant)
	}

	if !hasAudience {
		if len(got.Funnel) != 0 || got.AudienceSince != nil {
			t.Fatalf("without migration 244 the audience part must stay empty: %+v", got.Funnel)
		}
		return
	}
	if len(got.Funnel) != 2 || got.Funnel[0].Channel != "widget" {
		t.Fatalf("funnel = %+v", got.Funnel)
	}
	wf := got.Funnel[0]
	if wf.WidgetLoads != 2 || wf.WidgetOpens != 1 || wf.FormViews != 1 || wf.SlotSelected != 1 || wf.DetailsViews != 1 || wf.Bookings != 1 {
		t.Fatalf("widget funnel = %+v", wf)
	}
	if got.Funnel[1].FormViews != 1 || got.Funnel[1].Bookings != 0 {
		t.Fatalf("web funnel = %+v", got.Funnel[1])
	}
	if s := counts(got.Sources); s["instagram"] != 1 {
		t.Fatalf("sources = %+v", got.Sources)
	}
	if h := counts(got.Hosts); h["www.le-bistrot.fr"] != 1 {
		t.Fatalf("hosts = %+v", got.Hosts)
	}
	if got.AudienceSince == nil || *got.AudienceSince != "2026-10-01" {
		t.Fatalf("audience since = %v", got.AudienceSince)
	}
}
