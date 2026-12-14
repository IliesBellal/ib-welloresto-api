//go:build postgres_integration

package reservation

import (
	"context"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx/pgtest"
)

// TestWidgetBookingSource_Postgres : une réservation faite dans le widget a
// bookings.source = 'widget', et son origine (canal, source, site) est
// écrite avec elle ; sans la migration 244 la réservation se fait quand même
// (docs/reservation-widget.md §4, §7.2).
func TestWidgetBookingSource_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	var hasAttributions bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('rsv_booking_attributions') IS NOT NULL`).Scan(&hasAttributions); err != nil {
		t.Fatal(err)
	}

	const code = "itest-widget-booking"
	var merchantIntID int64
	t.Cleanup(func() {
		if merchantIntID == 0 {
			return
		}
		id := itoa(merchantIntID)
		if hasAttributions {
			_, _ = db.ExecContext(ctx, `DELETE FROM rsv_booking_attributions WHERE merchant_id = $1`, id)
		}
		_, _ = db.ExecContext(ctx, `DELETE FROM booking_events WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM bookings WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM booking_duration_rules WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM hours_of_operation WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM bookings_settings WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant_parameters WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant WHERE id = $1`, merchantIntID)
	})

	if err := db.QueryRowContext(ctx, `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
		VALUES ('ITest Widget Booking', 'addr', '1', 'street', '57000', 'Metz', 'siret-wbook', 'https://example.com', '0600000000', 'tok-wbook', 'Europe/Paris')
		RETURNING id`).Scan(&merchantIntID); err != nil {
		t.Fatalf("seed merchant: %v", err)
	}
	merchantID := itoa(merchantIntID)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec(`INSERT INTO merchant_parameters (merchant_id, last_menu_update) VALUES ($1, now())`, merchantID)
	exec(`INSERT INTO bookings_settings (merchant_id, code, auto_accept_reserve_bookings, enabled) VALUES ($1, $2, true, true)`, merchantID, code)
	exec(`INSERT INTO booking_duration_rules (rule_id, merchant_id, min_party_size, max_party_size, duration_minutes)
		VALUES ($1, $2, 1, 8, 90)`, "itest-wbook-rule-"+merchantID, merchantID)
	for day := 1; day <= 7; day++ {
		exec(`INSERT INTO hours_of_operation (id, merchant_id, day_of_week_from, hour_from, day_of_week_to, hour_to, booking_capacity, enabled)
			VALUES ($1, $2, $3, '09:00:00', $3, '22:00:00', 40, true)`, "itest-wbook-hoo-"+merchantID+"-"+itoa(int64(day)), merchantID, day)
	}

	paris, _ := time.LoadLocation("Europe/Paris")
	day := time.Now().In(paris).AddDate(0, 0, 3)
	at := func(hour int) string {
		return time.Date(day.Year(), day.Month(), day.Day(), hour, 0, 0, 0, paris).Format("2006-01-02 15:04:05")
	}
	svc := NewReservationService(NewReservationRepository(db), nil, nil, nil, nil)

	book := func(hour int, phone, channel, source, host string) string {
		t.Helper()
		r := svc.CreateReservation(ctx, code, "", BookingRequest{
			Booking:     &BookingData{StartDate: at(hour), PartySize: 2},
			Customer:    &CustomerData{CustomerFirstName: "Test", CustomerLastName: phone, CustomerTel: phone},
			Channel:     channel,
			VisitSource: source,
			Host:        host,
		})
		if r.Status != "1" || r.Booking == nil {
			t.Fatalf("création : %+v", r)
		}
		return r.Booking.BookingNumber
	}
	sourceOf := func(number string) (source string, bookingID int64) {
		t.Helper()
		if err := db.QueryRowContext(ctx, `SELECT COALESCE(source, ''), booking_id FROM bookings WHERE merchant_id = $1 AND booking_number = $2`,
			merchantID, number).Scan(&source, &bookingID); err != nil {
			t.Fatal(err)
		}
		return source, bookingID
	}

	widget := book(12, "+33611114401", "widget", "Instagram", "https://www.le-bistrot.fr/reserver?utm=x")
	web := book(13, "+33611114402", "", "", "")

	src, widgetID := sourceOf(widget)
	if src != "widget" {
		t.Fatalf("widget booking source = %q, want widget", src)
	}
	src, webID := sourceOf(web)
	if src != "web" {
		t.Fatalf("site booking source = %q, want web", src)
	}

	if !hasAttributions {
		t.Log("migration 244 absente : réservations créées sans origine, comme prévu")
		return
	}
	var channel, source, host string
	if err := db.QueryRowContext(ctx, `
		SELECT channel, COALESCE(source, ''), COALESCE(host, '') FROM rsv_booking_attributions WHERE booking_id = $1`, widgetID).
		Scan(&channel, &source, &host); err != nil {
		t.Fatalf("widget attribution: %v", err)
	}
	if channel != "widget" || source != "instagram" || host != "www.le-bistrot.fr" {
		t.Fatalf("widget attribution = %s/%s/%s", channel, source, host)
	}
	if err := db.QueryRowContext(ctx, `
		SELECT channel, COALESCE(source, ''), COALESCE(host, '') FROM rsv_booking_attributions WHERE booking_id = $1`, webID).
		Scan(&channel, &source, &host); err != nil {
		t.Fatalf("web attribution: %v", err)
	}
	if channel != "web" || source != "" || host != "" {
		t.Fatalf("web attribution = %s/%s/%s", channel, source, host)
	}
}
