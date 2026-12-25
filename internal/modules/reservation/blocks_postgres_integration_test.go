//go:build postgres_integration

package reservation

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/auth"
	"welloresto-api/internal/modules/bookings"
)

// TestBookingBlocks_Postgres : blocage ponctuel (docs/reservation-tables-v2.md
// §6), de la route de la caisse aux créneaux et à la création en ligne, et
// préavis minimum du restaurant (§6.5). Prérequis : migration 256.
func TestBookingBlocks_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	var present bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('booking_blocks') IS NOT NULL`).Scan(&present); err != nil {
		t.Fatal(err)
	}
	if !present {
		t.Skip("migration 256 non appliquée")
	}

	const code = "itest-blocks"
	var mid int64
	t.Cleanup(func() {
		if mid == 0 {
			return
		}
		id := itoa(mid)
		for _, q := range []string{
			`DELETE FROM booking_events WHERE merchant_id = $1`,
			`DELETE FROM booking_blocks WHERE merchant_id = $1`,
			`DELETE FROM bookings WHERE merchant_id = $1`,
			`DELETE FROM customer WHERE merchant_id = $1`,
			`DELETE FROM hours_of_operation WHERE merchant_id = $1`,
			`DELETE FROM bookings_settings WHERE merchant_id = $1`,
			`DELETE FROM merchant_parameters WHERE merchant_id = $1`,
			`DELETE FROM merchant WHERE id::text = $1`,
		} {
			_, _ = db.ExecContext(ctx, q, id)
		}
	})
	if err := db.QueryRowContext(ctx, `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
		VALUES ('ITest Blocks', 'addr', '1', 'street', '75001', 'Paris', 'siret-blocks', 'https://example.com', '0600000000', 'tok-blocks', 'Europe/Paris')
		RETURNING id`).Scan(&mid); err != nil {
		t.Fatalf("seed merchant: %v", err)
	}
	merchantID := itoa(mid)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec(`INSERT INTO merchant_parameters (merchant_id, last_menu_update) VALUES ($1, now())`, merchantID)
	exec(`INSERT INTO bookings_settings (merchant_id, code, auto_accept_reserve_bookings, enabled, slot_interval_minutes, cancelable_by_customer, cancel_booking_limit_offset_hours)
		VALUES ($1, $2, true, true, 60, true, 1)`, merchantID, code)
	for day := 1; day <= 7; day++ {
		exec(`INSERT INTO hours_of_operation (id, merchant_id, day_of_week_from, hour_from, day_of_week_to, hour_to, booking_capacity, enabled)
			VALUES ($1, $2, $3, '18:00:00', $3, '23:00:00', 40, true)`, "itest-blocks-hoo-"+merchantID+"-"+itoa(int64(day)), merchantID, day)
	}

	staff := middleware.WithUser(ctx, &auth.UserLoginRow{UserID: "itest", MerchantID: merchantID})
	pos := bookings.NewBookingsService(bookings.NewBookingsRepository(db, zap.NewNop()), db, nil, nil, nil, nil, nil, zap.NewNop())
	svc := NewReservationService(NewReservationRepository(db), nil, nil, nil, nil)
	paris, _ := time.LoadLocation("Europe/Paris")
	day := time.Now().In(paris).AddDate(0, 0, 3).Format("2006-01-02")

	slots := func(party int) string {
		t.Helper()
		var out []string
		for _, s := range svc.GetBookingAvailability(ctx, code, day, party).Slots {
			label := s.Time
			if !s.Available {
				label += "x"
			}
			out = append(out, label)
		}
		return strings.Join(out, " ")
	}
	check := func(step string, party int, want string) {
		t.Helper()
		if got := slots(party); got != want {
			t.Errorf("%s : %q, attendu %q", step, got, want)
		}
	}
	block := func(req bookings.CreateBlockRequest) string {
		t.Helper()
		req.StartsOn = day
		b, err := pos.CreateBlock(staff, &req)
		if err != nil {
			t.Fatalf("CreateBlock %+v: %v", req, err)
		}
		return b.ID
	}
	unblock := func(id string) {
		t.Helper()
		if err := pos.DeleteBlock(staff, id); err != nil {
			t.Fatalf("DeleteBlock: %v", err)
		}
	}
	const open = "18:00 19:00 20:00 21:00"
	check("sans blocage", 4, open)

	booked := svc.CreateReservation(ctx, code, "", BookingRequest{
		Booking:  &BookingData{StartDate: day + " 20:00:00", PartySize: 4},
		Customer: &CustomerData{CustomerFirstName: "Test", CustomerLastName: "Un", CustomerTel: "0611111111"},
	})
	if booked.Booking == nil {
		t.Fatalf("réservation avant blocage refusée : %+v", booked)
	}

	id := block(bookings.CreateBlockRequest{Kind: "full", TimeFrom: "20:00", TimeTo: "21:00"})
	check("complet de 20 h à 21 h", 4, "18:00 19:00 20:00x 21:00")
	refused := svc.CreateReservation(ctx, code, "", BookingRequest{
		Booking:  &BookingData{StartDate: day + " 20:00:00", PartySize: 2},
		Customer: &CustomerData{CustomerFirstName: "Test", CustomerLastName: "Deux", CustomerTel: "0622222222"},
	})
	if refused.Status != "slot_unavailable" {
		t.Errorf("créneau bloqué accepté : %+v", refused)
	}
	list, err := pos.ListBlocks(staff)
	if err != nil || len(list) != 1 || list[0].TimeFrom != "20:00" || list[0].TimeTo != "21:00" || list[0].EndsOn != day {
		t.Errorf("ListBlocks : %+v, %v", list, err)
	}
	// Le personnel voit ses créneaux inchangés.
	avail, err := bookings.NewBookingsRepository(db, zap.NewNop()).GetBookingAvailability(ctx, merchantID, day)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range avail.Slots {
		if !s.Available {
			t.Errorf("créneau du personnel bloqué : %+v", s)
		}
	}
	unblock(id)
	check("rouvert", 4, open)
	if err := pos.DeleteBlock(staff, id); err != models.ErrNotFound {
		t.Errorf("deuxième réouverture : %v", err)
	}

	id = block(bookings.CreateBlockRequest{Kind: "closed"})
	check("fermé toute la journée", 4, "")
	unblock(id)

	// 4 couverts présents de 20:00 à 21:30, plafond de 7.
	id = block(bookings.CreateBlockRequest{Kind: "limit", MaxCovers: 7})
	check("plafond, 3 personnes", 3, open)
	check("plafond, 4 personnes", 4, "18:00 19:00x 20:00x 21:00x")
	unblock(id)

	// Créneaux choisis en caisse (PUT /bookings/blocks/slots) : le dernier
	// geste l'emporte, le reste de la journée ne bouge pas.
	set := func(state string, covers int, hours ...string) []bookings.BookingBlock {
		t.Helper()
		req := bookings.SetBlockSlotsRequest{Date: day, State: state, MaxCovers: covers}
		for i := 0; i < len(hours); i += 2 {
			req.Slots = append(req.Slots, bookings.TimeRangeHM{TimeFrom: hours[i], TimeTo: hours[i+1]})
		}
		list, err := pos.SetBlockSlots(staff, &req)
		if err != nil {
			t.Fatalf("SetBlockSlots %+v: %v", req, err)
		}
		return list
	}
	if list := set("full", 0, "18:00", "19:00", "19:00", "20:00", "21:00", "22:00"); len(list) != 2 {
		t.Errorf("créneaux voisins non réunis : %+v", list)
	}
	check("18 h, 19 h et 21 h fermés", 4, "18:00x 19:00x 20:00 21:00x")
	set("open", 0, "19:00", "20:00")
	check("19 h rouvert", 4, "18:00x 19:00 20:00 21:00x")
	// 4 couverts présents à 20 h et 21 h : 7 au plus à 21 h refuse 4 personnes
	// dès 20 h (encore là à 21 h), pas 3.
	set("limit", 7, "21:00", "22:00")
	check("21 h réduit, 4 personnes", 4, "18:00x 19:00 20:00x 21:00x")
	check("21 h réduit, 3 personnes", 3, "18:00x 19:00 20:00 21:00")
	if list := set("open", 0, "18:00", "22:00"); len(list) != 0 {
		t.Errorf("tout rouvert : %+v", list)
	}
	check("tout rouvert", 4, open)

	// Un blocage de plusieurs jours est découpé.
	from, _ := time.Parse("2006-01-02", day)
	next := from.AddDate(0, 0, 2).Format("2006-01-02")
	if _, err := pos.CreateBlock(staff, &bookings.CreateBlockRequest{StartsOn: day, EndsOn: next, Kind: "closed"}); err != nil {
		t.Fatal(err)
	}
	list = set("open", 0, "20:00", "21:00")
	check("période, 20 h rouvert ce jour-là", 4, "20:00")
	if len(list) != 3 || list[2].StartsOn != from.AddDate(0, 0, 1).Format("2006-01-02") || list[2].EndsOn != next {
		t.Errorf("période découpée : %+v", list)
	}
	for _, b := range list {
		unblock(b.ID)
	}

	// Préavis de 7 jours : le jour J+3 n'est plus réservable en ligne.
	exec(`UPDATE bookings_settings SET min_booking_notice_minutes = 10080 WHERE merchant_id = $1`, merchantID)
	check("préavis de 7 jours", 4, "18:00x 19:00x 20:00x 21:00x")
}
