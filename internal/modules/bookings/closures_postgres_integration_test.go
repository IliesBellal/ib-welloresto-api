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

// Fermetures à la réservation (docs/reservation-tables-v2.md §3.3) : une
// réservation placée automatiquement sur une table fermée est replacée (ou
// « à placer »), celle placée par le personnel reste avec l'alerte, la
// réouverture replace les « à placer », la capacité suit les tables ouvertes.
// Puis l'ordre de priorité et le type de remplissage.
func TestBookingClosures_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()
	var probe int
	if err := db.QueryRowContext(ctx, `SELECT 1 FROM information_schema.tables WHERE table_name = 'booking_closures'`).Scan(&probe); err != nil {
		t.Skip("migration 250 non appliquée")
	}

	const userID = "itest_closure_user"
	const siret = "siret-itest-closures"
	cleanup := func(merchantID string) {
		for _, q := range []string{
			`DELETE FROM booking_events WHERE merchant_id = $1`,
			`DELETE FROM booking_closures WHERE merchant_id = $1`,
			`DELETE FROM booked_location WHERE booking_id IN (SELECT booking_id FROM bookings WHERE merchant_id = $1)`,
			`DELETE FROM bookings WHERE merchant_id = $1`,
			`DELETE FROM customer WHERE merchant_id = $1`,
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
		VALUES ('ITest Closures', 'a', '1', 's', '75001', 'Paris', $1, 'https://x', '06', 'mt-closures', 'Europe/Paris')
		RETURNING id`, siret).Scan(&mid); err != nil {
		t.Fatalf("seed merchant: %v", err)
	}
	merchantID := strconv.FormatInt(mid, 10)
	t.Cleanup(func() { cleanup(merchantID) })
	if _, err := db.ExecContext(ctx, `INSERT INTO bookings_settings (merchant_id, code, enabled, table_mode) VALUES ($1, 'itest-closures', true, 'tables')`, merchantID); err != nil {
		t.Fatalf("seed bookings_settings: %v", err)
	}
	var floorID, terrace string
	if err := db.QueryRowContext(ctx, `INSERT INTO floors (merchant_id, name) VALUES ($1, 'Salle') RETURNING id::text`, merchantID).Scan(&floorID); err != nil {
		t.Fatalf("seed floor: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO floors (merchant_id, name) VALUES ($1, 'Terrasse') RETURNING id::text`, merchantID).Scan(&terrace); err != nil {
		t.Fatalf("seed terrace: %v", err)
	}
	table := func(name string, seats int, floor string) string {
		var id string
		if err := db.QueryRowContext(ctx, `INSERT INTO locations (merchant_id, location_name, seats, floor_id) VALUES ($1, $2, $3, $4) RETURNING location_id::text`,
			merchantID, name, seats, floor).Scan(&id); err != nil {
			t.Fatalf("seed table %s: %v", name, err)
		}
		return id
	}
	t1, t2, t3 := table("T1", 4, floorID), table("T2", 4, floorID), table("T3", 2, floorID)
	t4 := table("TT", 6, terrace)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users (user_id, name, first_name, last_name, password, email, token)
		VALUES ($1, 'Paul Durand', 'Paul', 'Durand', 'x', 'itest-closure@example.invalid', 'tok_itest_closure')`, userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	staffCtx := middleware.WithUser(ctx, &auth.UserLoginRow{UserID: userID, MerchantID: merchantID})
	staffCtx = context.WithValue(staffCtx, models.ContextAppSource, "pos")
	repo := NewBookingsRepository(db, zap.NewNop())
	svc := NewBookingsService(repo, db, nil, nil, bookingevents.NewRepository(db), nil, nil, zap.NewNop())

	paris, _ := time.LoadLocation("Europe/Paris")
	day := time.Now().In(paris).AddDate(0, 0, 3)
	start := time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, time.UTC)
	dayStr := start.Format("2006-01-02")
	book := func(party int) string {
		name := "Client Itest"
		id, _, err := bookingcore.CreateBooking(staffCtx, db, customers.NewCustomerRepository(db), bookingcore.CreateBookingParams{
			MerchantID: merchantID, Source: "staff", CreatedBy: userID, Status: bookingcore.StatusConfirmed,
			PartySize: party, StartLocal: start, EndLocal: start.Add(90 * time.Minute),
			Customer: bookingcore.CustomerUpsert{CustomerName: &name},
		})
		if err != nil {
			t.Fatalf("CreateBooking: %v", err)
		}
		return id
	}
	tablesOf := func(bookingID string) string {
		rows, err := db.QueryContext(ctx, `SELECT location_id::text FROM booked_location WHERE booking_id = $1::int`, bookingID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var id string
			_ = rows.Scan(&id)
			ids = append(ids, id)
		}
		sort.Strings(ids)
		return strings.Join(ids, ",")
	}
	needsPlacement := func(bookingID string) bool {
		var v bool
		if err := db.QueryRowContext(ctx, `SELECT needs_placement FROM bookings WHERE booking_id = $1::int`, bookingID).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}

	// Avec la terrasse ouverte : 4 + 4 + 2 + 6 places.
	at := start.In(paris)
	if seats, ok := bookingcore.TableModeCapacity(ctx, db, merchantID, at); !ok || seats != 16 {
		t.Fatalf("capacité = %d (%v), want 16", seats, ok)
	}

	// Terrasse fermée pour l'hiver (chaque année, à cheval sur le Nouvel An).
	winterFrom, winterTo := "2026-11-01", "2027-03-31"
	if _, err := svc.CreateClosure(staffCtx, &CreateClosureRequest{FloorID: terrace, StartsOn: winterFrom, EndsOn: &winterTo, Yearly: true, Label: "Hiver"}); err != nil {
		t.Fatalf("fermeture terrasse: %v", err)
	}
	winter := at.Month() >= time.November || at.Month() <= time.March
	wantSeats := 16
	if winter {
		wantSeats = 10
	}
	if seats, _ := bookingcore.TableModeCapacity(ctx, db, merchantID, at); seats != wantSeats {
		t.Fatalf("capacité terrasse fermée = %d, want %d", seats, wantSeats)
	}

	a := book(4)
	if out := bookingcore.PlaceBooking(ctx, db, merchantID, a); strings.Join(out.Placed, ",") != t1 {
		t.Fatalf("A placée sur %v, want %s", out.Placed, t1)
	}
	b := book(2)
	if _, err := svc.AssignBookingLocations(staffCtx, "", b, &AssignBookingLocationsRequest{Locations: []BookingLocation{{LocationID: t3}}}); err != nil {
		t.Fatalf("AssignBookingLocations: %v", err)
	}

	// T1 fermée ce jour-là : A (placement automatique) passe sur T2.
	res, err := svc.CreateClosure(staffCtx, &CreateClosureRequest{LocationID: t1, StartsOn: dayStr, EndsOn: &dayStr})
	if err != nil {
		t.Fatalf("fermeture T1: %v", err)
	}
	if strings.Join(res.Effects.Replaced, ",") != a || len(res.Effects.NeedsPlacement)+len(res.Effects.StaffKept) != 0 {
		t.Fatalf("effets T1 = %+v", res.Effects)
	}
	if got := tablesOf(a); got != t2 {
		t.Fatalf("A sur %s, want %s", got, t2)
	}
	if res.Closure.Name != "T1" || res.Closure.Source != bookingevents.SourcePOS || res.Closure.CreatedByName != "Paul Durand" {
		t.Fatalf("closure = %+v", res.Closure)
	}
	t1Closure := res.Closure.ID
	var trigger string
	if err := db.QueryRowContext(ctx, `
		SELECT metadata->>'trigger' FROM booking_events
		WHERE booking_id = $1::int AND event_type = $2 ORDER BY created_at DESC LIMIT 1`,
		a, bookingevents.TypeBookingAutoPlaced).Scan(&trigger); err != nil || trigger != "closure:"+t1Closure {
		t.Fatalf("trigger = %q (%v)", trigger, err)
	}

	// T3 fermée : B (placée à la main) reste, avec l'alerte.
	res, err = svc.CreateClosure(staffCtx, &CreateClosureRequest{LocationID: t3, StartsOn: dayStr, EndsOn: &dayStr})
	if err != nil {
		t.Fatalf("fermeture T3: %v", err)
	}
	if strings.Join(res.Effects.StaffKept, ",") != b || len(res.Effects.Replaced) != 0 {
		t.Fatalf("effets T3 = %+v", res.Effects)
	}
	detail, err := svc.GetBookingByID(staffCtx, "", b)
	if err != nil {
		t.Fatalf("GetBookingByID: %v", err)
	}
	if tablesOf(b) != t3 || strings.Join(detail.ClosedLocationIDs, ",") != t3 {
		t.Fatalf("B tables=%s closed=%v", tablesOf(b), detail.ClosedLocationIDs)
	}

	// T2 fermée aussi : plus rien pour A → « à placer ».
	res, err = svc.CreateClosure(staffCtx, &CreateClosureRequest{LocationID: t2, StartsOn: dayStr, EndsOn: &dayStr})
	if err != nil {
		t.Fatalf("fermeture T2: %v", err)
	}
	if strings.Join(res.Effects.NeedsPlacement, ",") != a || !needsPlacement(a) || tablesOf(a) != "" {
		t.Fatalf("effets T2 = %+v, needs=%v tables=%s", res.Effects, needsPlacement(a), tablesOf(a))
	}

	// Réouverture de T1 : A y revient.
	res, err = svc.DeleteClosure(staffCtx, t1Closure)
	if err != nil {
		t.Fatalf("DeleteClosure: %v", err)
	}
	if strings.Join(res.Effects.Replaced, ",") != a || tablesOf(a) != t1 || needsPlacement(a) {
		t.Fatalf("réouverture = %+v, tables=%s", res.Effects, tablesOf(a))
	}
	var deletedBy string
	if err := db.QueryRowContext(ctx, `SELECT deleted_by FROM booking_closures WHERE id = $1::bigint`, t1Closure).Scan(&deletedBy); err != nil || deletedBy != userID {
		t.Fatalf("deleted_by = %q (%v)", deletedBy, err)
	}
	if _, err := svc.DeleteClosure(staffCtx, t1Closure); !errors.Is(err, models.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	list, err := svc.ListClosures(staffCtx)
	if err != nil || len(list) != 3 {
		t.Fatalf("ListClosures = %d (%v)", len(list), err)
	}

	// Caisse « pour aujourd'hui » : du jour au jour.
	res, err = svc.CreateClosure(staffCtx, &CreateClosureRequest{LocationID: t4, Scope: "today"})
	if err != nil || res.Closure.EndsOn == nil || *res.Closure.EndsOn != res.Closure.StartsOn {
		t.Fatalf("today = %+v (%v)", res, err)
	}
	if res.Closure.StartsOn != time.Now().In(paris).Format("2006-01-02") {
		t.Fatalf("today starts_on = %s", res.Closure.StartsOn)
	}
	res, err = svc.CreateClosure(staffCtx, &CreateClosureRequest{LocationID: t4, Scope: "open_ended"})
	if err != nil || res.Closure.EndsOn != nil {
		t.Fatalf("open_ended = %+v (%v)", res, err)
	}

	// Contrôles.
	var tme *TableModeError
	if _, err := svc.CreateClosure(staffCtx, &CreateClosureRequest{FloorID: floorID, LocationID: t1, StartsOn: dayStr}); !errors.As(err, &tme) || tme.Code != "closure_target" {
		t.Fatalf("deux cibles: %v", err)
	}
	if _, err := svc.CreateClosure(staffCtx, &CreateClosureRequest{LocationID: t1, StartsOn: dayStr, Yearly: true}); !errors.As(err, &tme) || tme.Code != "closure_yearly" {
		t.Fatalf("chaque année sans fin: %v", err)
	}
	before := "2020-01-01"
	if _, err := svc.CreateClosure(staffCtx, &CreateClosureRequest{LocationID: t1, StartsOn: dayStr, EndsOn: &before}); !errors.As(err, &tme) || tme.Code != "closure_dates" {
		t.Fatalf("fin avant début: %v", err)
	}
	otherCtx := middleware.WithUser(ctx, &auth.UserLoginRow{UserID: userID, MerchantID: "itest-other-merchant"})
	if _, err := svc.CreateClosure(otherCtx, &CreateClosureRequest{LocationID: t1, StartsOn: dayStr}); err == nil {
		t.Fatal("table d'un autre établissement acceptée")
	}

	// Ordre de priorité et couverts minimum.
	if err := repo.SetFillMode(ctx, merchantID, "priority"); err != nil {
		t.Fatalf("SetFillMode: %v", err)
	}
	pr, err := svc.GetTablePriority(staffCtx)
	if err != nil || pr.FillMode != "priority" || len(pr.Floors) != 2 {
		t.Fatalf("GetTablePriority = %+v (%v)", pr, err)
	}
	put := &TablePriority{Floors: []PriorityFloor{
		{FloorID: terrace, Tables: []PriorityTable{{LocationID: t4, MinCovers: 4}}},
		{FloorID: floorID, Tables: []PriorityTable{{LocationID: t3}, {LocationID: t2}, {LocationID: t1}}},
	}}
	pr, err = svc.PutTablePriority(staffCtx, put)
	if err != nil {
		t.Fatalf("PutTablePriority: %v", err)
	}
	if pr.Floors[0].FloorID != terrace || pr.Floors[0].Tables[0].MinCovers != 4 || pr.Floors[1].Tables[0].LocationID != t3 {
		t.Fatalf("priorité relue = %+v", pr)
	}
	bad := &TablePriority{Floors: []PriorityFloor{{FloorID: floorID, Tables: []PriorityTable{{LocationID: t4}}}}}
	if _, err := svc.PutTablePriority(staffCtx, bad); !errors.As(err, &tme) || tme.Code != "unknown_table" {
		t.Fatalf("table d'une autre salle: %v", err)
	}
}
