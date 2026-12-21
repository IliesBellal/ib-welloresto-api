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

// Réorganisation (docs/reservation-tables-v2.md §4), sur une rangée
// T1 – T2 – T3 de tables de 2 (combinaisons T1+T2 et T2+T3) : un couple
// placé automatiquement sur T2 empêche tout groupe de 4 ; il est déplacé,
// sauf s'il a été placé par le personnel ou si c'est le jour même.
func TestBookingReorganize_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	const userID = "itest_reorg_user"
	const siret = "siret-itest-reorg"
	cleanup := func(merchantID string) {
		for _, q := range []string{
			`DELETE FROM booking_events WHERE merchant_id = $1`,
			`DELETE FROM booked_location WHERE booking_id IN (SELECT booking_id FROM bookings WHERE merchant_id = $1)`,
			`DELETE FROM bookings WHERE merchant_id = $1`,
			`DELETE FROM customer WHERE merchant_id = $1`,
			`DELETE FROM table_combinations WHERE merchant_id = $1`,
			`DELETE FROM bookings_settings WHERE merchant_id = $1`,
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
	_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE user_id = $1`, userID)
	var mid int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
		VALUES ('ITest Reorg', 'a', '1', 's', '75001', 'Paris', $1, 'https://x', '06', 'mt-reorg', 'Europe/Paris')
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
	exec(`INSERT INTO bookings_settings (merchant_id, code, enabled, table_mode) VALUES ($1, 'itest-reorg', true, 'tables')`, merchantID)
	var floorID string
	if err := db.QueryRowContext(ctx, `INSERT INTO floors (merchant_id, name) VALUES ($1, 'Salle') RETURNING id::text`, merchantID).Scan(&floorID); err != nil {
		t.Fatal(err)
	}
	table := func(name string) string {
		var id string
		if err := db.QueryRowContext(ctx, `INSERT INTO locations (merchant_id, location_name, seats, floor_id) VALUES ($1, $2, 2, $3) RETURNING location_id::text`,
			merchantID, name, floorID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	t1, t2, t3 := table("T1"), table("T2"), table("T3")
	exec(`INSERT INTO table_combinations (merchant_id, floor_id, location_ids, seats, source) VALUES
		($1, $2::int, ARRAY[$3::int, $4::int], 4, 'auto'), ($1, $2::int, ARRAY[$4::int, $5::int], 4, 'auto')`,
		merchantID, floorID, t1, t2, t3)
	exec(`INSERT INTO users (user_id, name, first_name, last_name, password, email, token)
		VALUES ($1, 'Lea Petit', 'Lea', 'Petit', 'x', 'itest-reorg@example.invalid', 'tok_itest_reorg')`, userID)

	staffCtx := middleware.WithUser(ctx, &auth.UserLoginRow{UserID: userID, MerchantID: merchantID})
	staffCtx = context.WithValue(staffCtx, models.ContextAppSource, "pos")
	svc := NewBookingsService(NewBookingsRepository(db, zap.NewNop()), db, nil, nil, bookingevents.NewRepository(db), nil, nil, zap.NewNop())

	paris, _ := time.LoadLocation("Europe/Paris")
	d := time.Now().In(paris).AddDate(0, 0, 3)
	start := time.Date(d.Year(), d.Month(), d.Day(), 12, 0, 0, 0, time.UTC)
	book := func(party int, at time.Time) string {
		t.Helper()
		name := "Client Itest"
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
	tablesOf := func(id string) string {
		rows, err := db.QueryContext(ctx, `SELECT location_id::text FROM booked_location WHERE booking_id = $1::int`, id)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var x string
			_ = rows.Scan(&x)
			ids = append(ids, x)
		}
		sort.Strings(ids)
		return strings.Join(ids, ",")
	}
	pair := func(a, b string) string {
		ids := []string{a, b}
		sort.Strings(ids)
		return strings.Join(ids, ",")
	}

	// Couple placé automatiquement au milieu de la rangée.
	couple := book(2, start)
	exec(`INSERT INTO booked_location (booking_id, location_id, assigned_by) VALUES ($1::int, $2::int, 'auto')`, couple, t2)

	// Le créneau de 4 est proposé en ligne (réorganisation possible).
	snap := bookingcore.TablesForAvailability(ctx, db, merchantID, start.Add(-12*time.Hour), start.Add(12*time.Hour), "")
	slot := bookingcore.ComputedSlot{DateFrom: start.Format("2006-01-02 15:04:05"), DateTo: start.Add(90 * time.Minute).Format("2006-01-02 15:04:05"), Available: true}
	if out, fell := bookingcore.FilterSlotsByTables([]bookingcore.ComputedSlot{slot}, snap, 4, true); fell || !out[0].Available {
		t.Fatalf("créneau de 4 non proposé (fellBack=%v)", fell)
	}

	group := book(4, start)
	out := bookingcore.PlaceBooking(ctx, db, merchantID, group)
	if out.Moved != 1 || out.NeedsPlacement {
		t.Fatalf("placement = %+v", out)
	}
	if got := tablesOf(group); got != pair(t1, t2) {
		t.Fatalf("groupe sur %s, want %s", got, pair(t1, t2))
	}
	if got := tablesOf(couple); got != t3 {
		t.Fatalf("couple sur %s, want %s", got, t3)
	}
	var by, forID, from, to string
	if err := db.QueryRowContext(ctx, `
		SELECT (SELECT assigned_by FROM booked_location WHERE booking_id = $1::int LIMIT 1),
		       e.metadata->>'for_booking_id', e.metadata->>'from_location_ids', e.metadata->>'to_location_ids'
		FROM booking_events e WHERE e.booking_id = $1::int AND e.event_type = $2`,
		couple, bookingevents.TypeBookingMoved).Scan(&by, &forID, &from, &to); err != nil {
		t.Fatalf("événement booking_moved: %v", err)
	}
	if by != "auto" || forID != group || from != `["`+t2+`"]` || to != `["`+t3+`"]` {
		t.Fatalf("booking_moved = by=%s for=%s from=%s to=%s", by, forID, from, to)
	}
	var movedIDs string
	_ = db.QueryRowContext(ctx, `SELECT metadata->>'moved_booking_ids' FROM booking_events WHERE booking_id = $1::int AND event_type = $2`,
		group, bookingevents.TypeBookingAutoPlaced).Scan(&movedIDs)
	if movedIDs != `["`+couple+`"]` {
		t.Fatalf("moved_booking_ids = %s", movedIDs)
	}

	// Placé par le personnel : jamais déplacé → « à placer ».
	exec(`UPDATE bookings SET status = 'cancelled' WHERE merchant_id = $1`, merchantID)
	later := start.Add(4 * time.Hour)
	staffCouple := book(2, later)
	exec(`INSERT INTO booked_location (booking_id, location_id, assigned_by) VALUES ($1::int, $2::int, 'staff')`, staffCouple, t2)
	group2 := book(4, later)
	if out := bookingcore.PlaceBooking(ctx, db, merchantID, group2); !out.NeedsPlacement || out.Moved != 0 {
		t.Fatalf("choix du personnel déplacé : %+v", out)
	}
	if tablesOf(staffCouple) != t2 {
		t.Fatal("table du personnel modifiée")
	}

	// Bouton « Placement automatique » : refusé tant que le personnel
	// tient T2 ; une fois le couple passé en automatique, il place.
	var tme *TableModeError
	if _, err := svc.AutoPlaceBooking(staffCtx, "", staffCouple); !errors.As(err, &tme) || tme.Code != "staff_tables" {
		t.Fatalf("bouton sur des tables du personnel : %v", err)
	}
	exec(`UPDATE booked_location SET assigned_by = 'auto' WHERE booking_id = $1::int`, staffCouple)
	res, err := svc.AutoPlaceBooking(staffCtx, "", group2)
	if err != nil || !res.Placed || res.Moved != 1 || res.NeedsPlacement {
		t.Fatalf("bouton = %+v (%v)", res, err)
	}
	var trigger string
	_ = db.QueryRowContext(ctx, `SELECT metadata->>'trigger' FROM booking_events WHERE booking_id = $1::int AND event_type = $2`,
		staffCouple, bookingevents.TypeBookingMoved).Scan(&trigger)
	if trigger != "manual" {
		t.Fatalf("trigger = %q", trigger)
	}

	// Jour même : rien ne bouge.
	now := time.Now().In(paris)
	soon := now.Add(time.Hour)
	if soon.Day() != now.Day() {
		t.Log("trop tard dans la journée pour le cas « jour même »")
		return
	}
	exec(`UPDATE bookings SET status = 'cancelled' WHERE merchant_id = $1`, merchantID)
	local := time.Date(soon.Year(), soon.Month(), soon.Day(), soon.Hour(), 0, 0, 0, time.UTC)
	todayCouple := book(2, local)
	exec(`INSERT INTO booked_location (booking_id, location_id, assigned_by) VALUES ($1::int, $2::int, 'auto')`, todayCouple, t2)
	todayGroup := book(4, local)
	if out := bookingcore.PlaceBooking(ctx, db, merchantID, todayGroup); !out.NeedsPlacement || out.Moved != 0 {
		t.Fatalf("déplacement le jour même : %+v", out)
	}
}
