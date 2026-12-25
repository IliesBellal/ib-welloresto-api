//go:build postgres_integration

package bookings

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/auth"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/modules/customers"

	"go.uber.org/zap"
)

// Gestion depuis le back-office (docs/reservation-backoffice.md) : journée,
// calendrier, échange de tables, placement d'un service et créneau complet.
// Salle en mode « couverts » : T1 et T2 (2 places, réunissables) et T4 (4).
func TestServicePlan_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	const userID = "itest_plan_user"
	const siret = "siret-itest-plan"
	cleanup := func(merchantID string) {
		for _, q := range []string{
			`DELETE FROM booking_events WHERE merchant_id = $1`,
			`DELETE FROM booked_location WHERE booking_id IN (SELECT booking_id FROM bookings WHERE merchant_id = $1)`,
			`DELETE FROM bookings WHERE merchant_id = $1`,
			`DELETE FROM customer WHERE merchant_id = $1`,
			`DELETE FROM table_combinations WHERE merchant_id = $1`,
			`DELETE FROM bookings_settings WHERE merchant_id = $1`,
			`DELETE FROM hours_of_operation WHERE merchant_id = $1`,
			`DELETE FROM locations WHERE merchant_id = $1`,
			`DELETE FROM floors WHERE merchant_id = $1`,
			`DELETE FROM merchant WHERE id::text = $1`,
		} {
			_, _ = db.ExecContext(ctx, q, merchantID)
		}
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE user_id = $1`, userID)
	}
	var old int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM merchant WHERE siret = $1 LIMIT 1`, siret).Scan(&old); err == nil {
		cleanup(strconv.FormatInt(old, 10))
	}
	var mid int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
		VALUES ('ITest Plan', 'a', '1', 's', '75001', 'Paris', $1, 'https://x', '06', 'mt-plan', 'Europe/Paris')
		RETURNING id`, siret).Scan(&mid); err != nil {
		t.Fatalf("seed merchant: %v", err)
	}
	merchantID := strconv.FormatInt(mid, 10)
	t.Cleanup(func() { cleanup(merchantID) })
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO bookings_settings (merchant_id, code, enabled, table_mode) VALUES ($1, 'itest-plan', true, 'covers')`, merchantID)
	exec(`INSERT INTO hours_of_operation (id, merchant_id, day_of_week_from, day_of_week_to, hour_from, hour_to, booking_capacity, first_booking_time, last_booking_time, enabled)
		VALUES (gen_random_uuid()::text, $1, 1, 7, '19:00', '23:00', 10, '19:00', '22:00', true), (gen_random_uuid()::text, $1, 1, 7, '12:00', '14:30', 6, '12:00', '14:00', true)`, merchantID)
	var floorID string
	if err := db.QueryRowContext(ctx, `INSERT INTO floors (merchant_id, name) VALUES ($1, 'Salle') RETURNING id::text`, merchantID).Scan(&floorID); err != nil {
		t.Fatal(err)
	}
	table := func(name string, seats int) string {
		var id string
		if err := db.QueryRowContext(ctx, `INSERT INTO locations (merchant_id, location_name, seats, floor_id) VALUES ($1, $2, $3, $4) RETURNING location_id::text`,
			merchantID, name, seats, floorID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	t1, t2, t4 := table("T1", 2), table("T2", 2), table("T4", 4)
	exec(`INSERT INTO table_combinations (merchant_id, floor_id, location_ids, seats, source)
		VALUES ($1, $2::int, ARRAY[$3::int, $4::int], 4, 'auto')`, merchantID, floorID, t1, t2)
	exec(`INSERT INTO users (user_id, name, first_name, last_name, password, email, token)
		VALUES ($1, 'Lea Petit', 'Lea', 'Petit', 'x', 'itest-plan@example.invalid', 'tok_itest_plan')`, userID)

	staffCtx := middleware.WithUser(ctx, &auth.UserLoginRow{UserID: userID, MerchantID: merchantID})
	staffCtx = context.WithValue(staffCtx, models.ContextAppSource, "backoffice")
	svc := NewBookingsService(NewBookingsRepository(db, zap.NewNop()), db, nil, nil, bookingevents.NewRepository(db), nil, nil, zap.NewNop())

	paris, _ := time.LoadLocation("Europe/Paris")
	d := time.Now().In(paris).AddDate(0, 0, 3)
	date := d.Format("2006-01-02")
	dinner := time.Date(d.Year(), d.Month(), d.Day(), 20, 0, 0, 0, time.UTC)
	book := func(name string, party int, at time.Time) string {
		t.Helper()
		id, _, err := bookingcore.CreateBooking(staffCtx, db, customers.NewCustomerRepository(db), bookingcore.CreateBookingParams{
			MerchantID: merchantID, Source: "staff", CreatedBy: userID, Status: bookingcore.StatusConfirmed,
			PartySize: party, StartLocal: at, EndLocal: at.Add(90 * time.Minute),
			Customer: bookingcore.CustomerUpsert{CustomerName: &name},
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	tables := func() map[string]string {
		t.Helper()
		day, err := svc.GetBookingDay(staffCtx, date)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, b := range day.Bookings {
			var ids []string
			for _, l := range b.Tables {
				ids = append(ids, l.LocationID)
			}
			sort.Strings(ids)
			out[b.BookingID] = strings.Join(ids, ",")
		}
		return out
	}

	// Journée et calendrier.
	couple, group := book("Client Couple", 2, dinner), book("Client Groupe", 4, dinner)
	lunch := book("Client Midi", 2, dinner.Add(-8*time.Hour))
	day, err := svc.GetBookingDay(staffCtx, date)
	if err != nil {
		t.Fatal(err)
	}
	if len(day.Services) != 2 || !strings.HasPrefix(day.Services[0].HourFrom, "12:00") || len(day.Bookings) != 3 ||
		day.Bookings[0].BookingID != lunch || day.Bookings[0].Customer.Name != "Client Midi" || day.TableMode != "covers" {
		t.Fatalf("journée = %+v", day)
	}
	days, err := svc.GetBookingCalendar(staffCtx, d.AddDate(0, 0, -1).Format("2006-01-02"), date)
	if err != nil || len(days) != 2 {
		t.Fatalf("calendrier = %+v (%v)", days, err)
	}
	if c := days[1]; c.Date != date || c.Services != 2 || c.Capacity != 16 || c.Bookings != 3 || c.Covers != 8 || days[0].Bookings != 0 {
		t.Fatalf("calendrier = %+v", days)
	}
	if _, err := svc.GetBookingCalendar(staffCtx, date, d.AddDate(1, 0, 0).Format("2006-01-02")); !errors.Is(err, models.ErrInvalidInput) {
		t.Fatalf("un an de calendrier : %v", err)
	}

	// Placement automatique du dîner seul : le midi ne bouge pas.
	res, err := svc.AutoPlaceService(staffCtx, AutoPlaceServiceRequest{Date: date, From: "18:00"})
	if err != nil || res.Placed != 2 || res.Moved != 0 || len(res.Unplaced) != 0 {
		t.Fatalf("placement = %+v (%v)", res, err)
	}
	got := tables()
	if got[group] != t4 || (got[couple] != t1 && got[couple] != t2) || got[lunch] != "" {
		t.Fatalf("tables = %+v", got)
	}

	// Un deuxième groupe de 4 : pas de place sans déplacer… personne ne gagne
	// à bouger, rien n'est proposé.
	group2 := book("Client Groupe 2", 4, dinner)
	res, err = svc.AutoPlaceService(staffCtx, AutoPlaceServiceRequest{Date: date})
	if err != nil || res.Placed != 1 || len(res.Unplaced) != 1 || res.Unplaced[0] != group2 || res.Reorganize != nil {
		t.Fatalf("placement complet = %+v (%v)", res, err)
	}

	// Couple sur T4, groupe sans table : proposition, puis réorganisation.
	auto := func(ids ...string) []string { return ids }
	if err := svc.SetServiceTables(staffCtx, []TableChange{
		{BookingID: couple, LocationIDs: auto(t4), Auto: true}, {BookingID: group, LocationIDs: nil},
		{BookingID: group2, LocationIDs: auto(t1, t2), Auto: true},
	}); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE bookings SET status = 'cancelled' WHERE booking_id = $1::int`, group2)
	exec(`INSERT INTO booked_location (booking_id, location_id, assigned_by) VALUES ($1::int, $2::int, 'staff')`, book("Client Fixe", 1, dinner), t1)
	res, err = svc.AutoPlaceService(staffCtx, AutoPlaceServiceRequest{Date: date, From: "18:00"})
	if err != nil || res.Placed != 0 || res.Reorganize == nil || res.Reorganize.Placed != 1 || res.Reorganize.Moved != 1 {
		t.Fatalf("proposition = %+v (%v)", res, err)
	}
	res, err = svc.AutoPlaceService(staffCtx, AutoPlaceServiceRequest{Date: date, From: "18:00", Reorganize: true})
	if err != nil || res.Placed != 1 || res.Moved != 1 || len(res.Changes) != 2 {
		t.Fatalf("réorganisation = %+v (%v)", res, err)
	}
	if got = tables(); got[group] != t4 || got[couple] != t2 {
		t.Fatalf("tables = %+v", got)
	}

	// « Annuler » : retour à l'état d'avant, en un seul appel.
	var undo []TableChange
	for _, c := range res.Changes {
		undo = append(undo, TableChange{BookingID: c.BookingID, LocationIDs: c.FromLocationIDs, Auto: true})
	}
	if err := svc.SetServiceTables(staffCtx, undo); err != nil {
		t.Fatal(err)
	}
	if got = tables(); got[group] != "" || got[couple] != t4 {
		t.Fatalf("annulation = %+v", got)
	}

	// Table prise : refusé, et rien n'est écrit, même la partie valable.
	var conflict *TableConflictError
	err = svc.SetServiceTables(staffCtx, []TableChange{{BookingID: lunch, LocationIDs: auto(t2)}, {BookingID: group, LocationIDs: auto(t4)}})
	if !errors.As(err, &conflict) || len(conflict.Conflicts) != 1 || conflict.Conflicts[0].BookingID != couple {
		t.Fatalf("table prise : %v", err)
	}
	if got = tables(); got[lunch] != t1 || got[group] != "" {
		t.Fatalf("écriture partielle : %+v", got)
	}
	// Échange, et table inconnue.
	if err := svc.SetServiceTables(staffCtx, []TableChange{{BookingID: couple, LocationIDs: auto(t2)}, {BookingID: group, LocationIDs: auto(t4)}}); err != nil {
		t.Fatal(err)
	}
	var tme *TableModeError
	if err := svc.SetServiceTables(staffCtx, []TableChange{{BookingID: couple, LocationIDs: auto("1")}}); !errors.As(err, &tme) || tme.Code != "unknown_table" {
		t.Fatalf("table d'un autre établissement : %v", err)
	}

	// Créneau complet (10 couverts le soir) : refus, puis accepté si
	// l'établissement insiste (B2).
	size := 9
	at := RescheduleBookingRequest{BookingDateFrom: dinner.Format("2006-01-02 15:04:05"), BookingDateTo: dinner.Add(90 * time.Minute).Format("2006-01-02 15:04:05"), PartySize: &size}
	if _, err := svc.RescheduleBooking(staffCtx, "", group, &at); !errors.Is(err, models.ErrSlotUnavailable) {
		t.Fatalf("créneau complet : %v", err)
	}
	at.Force = true
	if _, err := svc.RescheduleBooking(staffCtx, "", group, &at); err != nil {
		t.Fatalf("créneau complet forcé : %v", err)
	}
	// Changement d'heure et de table ensemble (planning).
	two, move := 2, []string{t2}
	at = RescheduleBookingRequest{BookingDateFrom: dinner.Add(-8 * time.Hour).Format("2006-01-02 15:04:05"), BookingDateTo: dinner.Add(-7 * time.Hour).Format("2006-01-02 15:04:05"), PartySize: &two, LocationIDs: &move}
	if _, err := svc.RescheduleBooking(staffCtx, "", couple, &at); err != nil {
		t.Fatalf("heure et table : %v", err)
	}
	if got = tables(); got[couple] != t2 {
		t.Fatalf("table après déplacement = %+v", got)
	}

	// Note de l'équipe et VIP, selon que la migration 257 est appliquée. La
	// caisse réécrit customer_additional_info à chaque commande : la note n'y
	// est jamais.
	note, vip := "Préfère la terrasse", true
	err = svc.UpdateBookingCustomerProfile(staffCtx, couple, CustomerProfileRequest{Note: &note, VIP: &vip})
	if day.CustomerProfile && err != nil {
		t.Fatalf("note et VIP : %v", err)
	}
	if !day.CustomerProfile && !(errors.As(err, &tme) && tme.Code == "profile_unavailable") {
		t.Fatalf("sans la migration 257 : %v", err)
	}
	t.Logf("migration 257 appliquée : %v", day.CustomerProfile)
	if day, err = svc.GetBookingDay(staffCtx, date); err != nil {
		t.Fatal(err)
	}
	for _, b := range day.Bookings {
		if b.BookingID == couple && day.CustomerProfile && (b.Customer.Note != note || !b.Customer.VIP) {
			t.Fatalf("client = %+v", b.Customer)
		}
	}
}
