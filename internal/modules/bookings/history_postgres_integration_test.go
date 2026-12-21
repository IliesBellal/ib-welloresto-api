//go:build postgres_integration

package bookings

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/auth"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/modules/customers"
	"welloresto-api/internal/utils/dbutils"

	"go.uber.org/zap"
)

// Journal complet d'une réservation (docs/reservation-tables-v2.md §2) :
// chaque action du personnel est notée avec sa source (back-office ici),
// l'historique donne le nom de l'auteur, et aucune donnée personnelle du
// client n'est écrite dans les métadonnées.
func TestBookingHistory_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	const userID = "itest_hist_user"
	const siret = "siret-itest-history"
	cleanup := func(merchantID string) {
		_, _ = db.ExecContext(ctx, `DELETE FROM booking_events WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM booked_location WHERE booking_id IN (SELECT booking_id FROM bookings WHERE merchant_id = $1)`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM bookings WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM bookings_settings WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM locations WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant WHERE id::text = $1`, merchantID)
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
		VALUES ('ITest History', 'a', '1', 's', '75001', 'Paris', $1, 'https://x', '06', 'mt-history', 'Europe/Paris')
		RETURNING id`, siret).Scan(&mid); err != nil {
		t.Fatalf("seed merchant: %v", err)
	}
	merchantID := strconv.FormatInt(mid, 10)
	t.Cleanup(func() { cleanup(merchantID) })
	if _, err := db.ExecContext(ctx, `INSERT INTO bookings_settings (merchant_id, code, enabled) VALUES ($1, 'itest-history', true)`, merchantID); err != nil {
		t.Fatalf("seed bookings_settings: %v", err)
	}
	var tableID string
	if err := db.QueryRowContext(ctx, `INSERT INTO locations (merchant_id, location_name, seats) VALUES ($1, 'T-HIST', 4) RETURNING CAST(location_id AS TEXT)`, merchantID).Scan(&tableID); err != nil {
		t.Fatalf("seed table: %v", err)
	}

	if _, err := db.ExecContext(ctx, `
		INSERT INTO users (user_id, name, first_name, last_name, password, email, token)
		VALUES ($1, 'Marie Martin', 'Marie', 'Martin', 'x', 'itest-hist@example.invalid', 'tok_itest_hist')`, userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	staffCtx := middleware.WithUser(ctx, &auth.UserLoginRow{UserID: userID, MerchantID: merchantID})
	staffCtx = context.WithValue(staffCtx, models.ContextAppSource, "backoffice")

	name, phone, email := "Jeanne Itest", "+33699990001", "jeanne.itest@example.invalid"
	start := time.Now().Add(72 * time.Hour).Truncate(time.Minute)
	bookingID, _, err := bookingcore.CreateBooking(staffCtx, db, customers.NewCustomerRepository(db), bookingcore.CreateBookingParams{
		MerchantID: merchantID,
		Source:     "staff",
		CreatedBy:  userID,
		Status:     bookingcore.StatusPending,
		PartySize:  3,
		StartLocal: start,
		EndLocal:   start.Add(90 * time.Minute),
		Customer:   bookingcore.CustomerUpsert{CustomerName: &name, CustomerTel: &phone, CustomerEmail: &email},
	})
	if err != nil {
		t.Fatalf("CreateBooking: %v", err)
	}

	repo := NewBookingsRepository(db, zap.NewNop())
	svc := NewBookingsService(repo, db, nil, nil, bookingevents.NewRepository(db), nil, nil, zap.NewNop())

	if _, err := svc.AcceptBooking(staffCtx, "", bookingID); err != nil {
		t.Fatalf("AcceptBooking: %v", err)
	}
	// Déjà confirmée : pas de second événement.
	if _, err := svc.AcceptBooking(staffCtx, "", bookingID); err != nil {
		t.Fatalf("AcceptBooking (no-op): %v", err)
	}
	if _, err := svc.AssignBookingLocations(staffCtx, "", bookingID, &AssignBookingLocationsRequest{
		Locations: []BookingLocation{{LocationID: tableID}},
	}); err != nil {
		t.Fatalf("AssignBookingLocations: %v", err)
	}
	// Mêmes tables : rien de noté.
	if _, err := svc.AssignBookingLocations(staffCtx, "", bookingID, &AssignBookingLocationsRequest{
		Locations: []BookingLocation{{LocationID: tableID}},
	}); err != nil {
		t.Fatalf("AssignBookingLocations (same): %v", err)
	}
	if _, err := svc.CancelBooking(staffCtx, "", bookingID, &CancelBookingRequest{}); err != nil {
		t.Fatalf("CancelBooking: %v", err)
	}

	events, err := svc.BookingHistory(staffCtx, bookingID)
	if err != nil {
		t.Fatalf("BookingHistory: %v", err)
	}
	var types []string
	for _, e := range events {
		types = append(types, e.EventType)
	}
	want := []string{
		bookingevents.TypeBookingCreated,
		bookingevents.TypeBookingAccepted,
		bookingevents.TypeBookingTablesChanged,
		bookingevents.TypeBookingCancelled,
	}
	if strings.Join(types, ",") != strings.Join(want, ",") {
		t.Fatalf("history = %v, want %v", types, want)
	}
	for _, e := range events {
		if e.Source != bookingevents.SourceBackoffice || e.ActorID != userID || e.ActorName != "Marie Martin" {
			t.Fatalf("%s: source=%q actor=%q name=%q", e.EventType, e.Source, e.ActorID, e.ActorName)
		}
	}
	created := events[0].Metadata
	if created["channel"] != "staff" || created["party_size"] != float64(3) || created["status"] != bookingcore.StatusPending {
		t.Fatalf("booking_created metadata = %v", created)
	}
	if from, _ := created["booking_date_from"].(string); from != start.UTC().Format(time.RFC3339) {
		t.Fatalf("booking_created date = %v, want %s", created["booking_date_from"], start.UTC().Format(time.RFC3339))
	}
	tables := events[2].Metadata
	if to, _ := tables["to_location_ids"].([]interface{}); len(to) != 1 || to[0] != tableID {
		t.Fatalf("booking_tables_changed metadata = %v", tables)
	}
	if events[3].Metadata["previous_status"] != bookingcore.StatusConfirmed {
		t.Fatalf("booking_cancelled metadata = %v", events[3].Metadata)
	}

	// RGPD : ni nom, ni téléphone, ni e-mail du client dans le journal.
	var raw string
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(string_agg(CAST(metadata AS TEXT), ' '), '') FROM booking_events WHERE merchant_id = $1`, merchantID).Scan(&raw); err != nil {
		t.Fatalf("read metadata: %v", err)
	}
	for _, pii := range []string{"Jeanne", "Itest", "99990001", "example.invalid"} {
		if strings.Contains(raw, pii) {
			t.Fatalf("customer data %q found in booking_events metadata: %s", pii, raw)
		}
	}

	// Réservation d'un autre établissement : introuvable.
	otherCtx := middleware.WithUser(ctx, &auth.UserLoginRow{UserID: userID, MerchantID: "999950999"})
	if _, err := svc.BookingHistory(otherCtx, bookingID); err != models.ErrNotFound {
		t.Fatalf("other merchant history err = %v, want ErrNotFound", err)
	}

	// Un échec d'écriture du journal ne rend pas la transaction inutilisable.
	err = dbutils.RunInTx(ctx, db, func(txCtx context.Context) error {
		if err := bookingevents.NewRepository(db).Log(txCtx, bookingevents.Event{
			MerchantID: strings.Repeat("x", 80), EventType: "itest",
		}); err == nil {
			t.Fatal("expected the oversized merchant_id to be refused")
		}
		var one int
		return dbx.GetDB(txCtx, db).QueryRowContext(txCtx, `SELECT 1`).Scan(&one)
	})
	if err != nil {
		t.Fatalf("transaction poisoned by a failed event log: %v", err)
	}
}
