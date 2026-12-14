//go:build postgres_integration

package reservation

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/modules/bookingcore"
)

// TestTableMode_Postgres : disponibilité par table et placement automatique
// en ligne (docs/reservation-tables.md §5, §6, §10). Prérequis : migration 242.
func TestTableMode_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	var present bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('table_combinations') IS NOT NULL`).Scan(&present); err != nil {
		t.Fatal(err)
	}
	if !present {
		t.Skip("migration 242 non appliquée")
	}

	const code = "itest-table-mode"
	var merchantIntID int64
	t.Cleanup(func() {
		if merchantIntID == 0 {
			return
		}
		id := itoa(merchantIntID)
		_, _ = db.ExecContext(ctx, `DELETE FROM booking_events WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM booked_location WHERE booking_id IN (SELECT booking_id FROM bookings WHERE merchant_id = $1)`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM bookings WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM table_combinations WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM locations WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM floors WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM booking_duration_rules WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM hours_of_operation WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM bookings_settings WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant_parameters WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant WHERE id = $1`, merchantIntID)
	})

	if err := db.QueryRowContext(ctx, `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
		VALUES ('ITest Table Mode', 'addr', '1', 'street', '75001', 'Paris', 'siret-tables', 'https://example.com', '0600000000', 'tok-tables', 'Europe/Paris')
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
	// Plafond en couverts large : seules les tables limitent.
	exec(`INSERT INTO bookings_settings (merchant_id, code, auto_accept_reserve_bookings, enabled, table_mode)
		VALUES ($1, $2, true, true, 'tables')`, merchantID, code)
	exec(`INSERT INTO booking_duration_rules (rule_id, merchant_id, min_party_size, max_party_size, duration_minutes)
		VALUES ($1, $2, 1, 8, 90)`, "itest-tables-rule-"+merchantID, merchantID)
	for day := 1; day <= 7; day++ {
		exec(`INSERT INTO hours_of_operation (id, merchant_id, day_of_week_from, hour_from, day_of_week_to, hour_to, booking_capacity, enabled)
			VALUES ($1, $2, $3, '09:00:00', $3, '22:00:00', 40, true)`, "itest-tables-hoo-"+merchantID+"-"+itoa(int64(day)), merchantID, day)
	}
	var floor int64
	if err := db.QueryRowContext(ctx, `INSERT INTO floors (merchant_id, name) VALUES ($1, 'Salle') RETURNING id`, merchantID).Scan(&floor); err != nil {
		t.Fatal(err)
	}
	addTable := func(name string, seats int, x float64) string {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO locations (merchant_id, location_name, seats, floor_id, shape, current_x, current_y, current_width, current_height, angle, enabled)
			VALUES ($1, $2, $3, $4, 'square', $5, 100, 60, 60, 0, TRUE) RETURNING location_id`,
			merchantID, name, seats, floor, x).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return itoa(id)
	}
	tableA, tableB := addTable("A", 4, 100), addTable("B", 2, 500)

	paris, _ := time.LoadLocation("Europe/Paris")
	day := time.Now().In(paris).AddDate(0, 0, 3)
	startDate := time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, paris).Format("2006-01-02 15:04:05")

	svc := NewReservationService(NewReservationRepository(db), nil, nil, nil, nil)
	offered := func(party int) bool {
		t.Helper()
		for _, s := range svc.GetBookingAvailability(ctx, code, startDate[:10], party).Slots {
			if s.Time == "12:00" {
				return s.Available
			}
		}
		t.Fatalf("12:00 absent pour %d couverts", party)
		return false
	}
	book := func(phone string, party int) PublicBookingResponse {
		return svc.CreateReservation(ctx, code, "", BookingRequest{
			Booking:  &BookingData{StartDate: startDate, PartySize: party},
			Customer: &CustomerData{CustomerFirstName: "Test", CustomerLastName: phone, CustomerTel: phone},
		})
	}
	placement := func(number string) (tables []string, by string, needs bool) {
		t.Helper()
		var ids, assigned string
		if err := db.QueryRowContext(ctx, `
			SELECT COALESCE(string_agg(bl.location_id::text, ',' ORDER BY bl.location_id), ''),
			       COALESCE(min(bl.assigned_by), ''), b.needs_placement
			FROM bookings b LEFT JOIN booked_location bl ON bl.booking_id = b.booking_id
			WHERE b.merchant_id = $1 AND b.booking_number = $2
			GROUP BY b.booking_id, b.needs_placement`, merchantID, number).Scan(&ids, &assigned, &needs); err != nil {
			t.Fatal(err)
		}
		if ids != "" {
			tables = strings.Split(ids, ",")
		}
		return tables, assigned, needs
	}

	var first string
	t.Run("placée sur la seule table de 4", func(t *testing.T) {
		if !offered(4) {
			t.Fatal("12:00 non proposé pour 4 avec une table de 4 libre")
		}
		r := book("+33611113301", 4)
		if r.Status != "1" {
			t.Fatalf("création : %+v", r)
		}
		first = r.Booking.BookingNumber
		ids, by, needs := placement(first)
		if len(ids) != 1 || ids[0] != tableA || by != "auto" || needs {
			t.Fatalf("placement %v %q %v", ids, by, needs)
		}
	})

	t.Run("créneau retiré en ligne", func(t *testing.T) {
		if offered(4) {
			t.Fatal("12:00 encore proposé pour 4 alors que la table de 4 est prise")
		}
		if !offered(2) {
			t.Fatal("12:00 non proposé pour 2 avec la table B libre")
		}
		if r := book("+33611113302", 4); r.Status != "slot_unavailable" {
			t.Fatalf("création sans table : %+v", r)
		}
	})

	t.Run("combinaison", func(t *testing.T) {
		tableC := addTable("C", 2, 570)
		exec(`INSERT INTO table_combinations (merchant_id, floor_id, location_ids, seats, source)
			VALUES ($1, $2, CAST($3 AS INTEGER[]), 4, 'manual')`, merchantID, floor, "{"+tableB+","+tableC+"}")
		if !offered(4) {
			t.Fatal("12:00 non proposé alors que B+C est libre")
		}
		r := book("+33611113303", 4)
		if r.Status != "1" {
			t.Fatalf("création : %+v", r)
		}
		if ids, by, _ := placement(r.Booking.BookingNumber); len(ids) != 2 || by != "auto" {
			t.Fatalf("placement %v %q", ids, by)
		}
	})

	t.Run("surréservation : à placer", func(t *testing.T) {
		exec(`UPDATE bookings_settings SET overbooking_percent = 50 WHERE merchant_id = $1`, merchantID)
		defer exec(`UPDATE bookings_settings SET overbooking_percent = NULL WHERE merchant_id = $1`, merchantID)
		if !offered(4) {
			t.Fatal("surréservation : créneau non proposé")
		}
		r := book("+33611113304", 4)
		if r.Status != "1" {
			t.Fatalf("création : %+v", r)
		}
		ids, _, needs := placement(r.Booking.BookingNumber)
		if len(ids) != 0 || !needs {
			t.Fatalf("attendu « à placer » : %v %v", ids, needs)
		}
		var events int
		_ = db.QueryRowContext(ctx, `SELECT count(*) FROM booking_events WHERE merchant_id = $1 AND event_type = 'booking_needs_placement'`, merchantID).Scan(&events)
		if events != 1 {
			t.Fatalf("%d événement(s) booking_needs_placement", events)
		}
	})

	t.Run("choix du personnel jamais déplacé", func(t *testing.T) {
		var bookingID string
		if err := db.QueryRowContext(ctx, `SELECT booking_id::text FROM bookings WHERE merchant_id = $1 AND booking_number = $2`, merchantID, first).Scan(&bookingID); err != nil {
			t.Fatal(err)
		}
		exec(`UPDATE booked_location SET assigned_by = 'staff' WHERE booking_id = $1::integer`, bookingID)
		exec(`UPDATE bookings SET party_size = 6 WHERE booking_id = $1::integer`, bookingID)
		out := bookingcore.PlaceBooking(ctx, db, merchantID, bookingID)
		ids, by, needs := placement(first)
		if !out.NeedsPlacement || !needs || len(ids) != 1 || ids[0] != tableA || by != "staff" {
			t.Fatalf("choix du personnel modifié : %+v %v %q %v", out, ids, by, needs)
		}
	})

	t.Run("deux demandes simultanées pour la dernière table", func(t *testing.T) {
		exec(`UPDATE bookings SET status = 'cancelled' WHERE merchant_id = $1`, merchantID)
		exec(`DELETE FROM table_combinations WHERE merchant_id = $1`, merchantID)
		var wg sync.WaitGroup
		results := make([]PublicBookingResponse, 3)
		ready := make(chan struct{})
		for i, phone := range []string{"+33611113311", "+33611113312", "+33611113313"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-ready
				results[i] = book(phone, 4)
			}()
		}
		close(ready)
		wg.Wait()
		ok := 0
		for _, r := range results {
			if r.Status == "1" {
				ok++
			} else if r.Status != "slot_unavailable" {
				t.Errorf("réponse inattendue : %+v", r)
			}
		}
		if ok != 1 {
			t.Fatalf("%d réservations sur la dernière table de 4 : %+v", ok, results)
		}
	})
}
