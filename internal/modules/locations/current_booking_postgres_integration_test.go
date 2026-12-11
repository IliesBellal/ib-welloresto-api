//go:build postgres_integration

package locations

import (
	"context"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/models"
)

// current_booking de GET /locations (docs/reservation-client-commande.md §3) :
// la réservation qui occupe la table maintenant, avec son client ; une
// réservation installée qui a déjà sa commande, ou trop lointaine, n'en est pas.
func TestCurrentBooking_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	const merchantID = "itest-loc-cb"
	cleanup := func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM booked_location WHERE booking_id IN (SELECT booking_id FROM bookings WHERE merchant_id = $1)`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM bookings WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM locations WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM floors WHERE merchant_id = $1`, merchantID)
	}
	cleanup()
	t.Cleanup(cleanup)

	repo := NewLocationsRepository(db)
	floorID, err := repo.CreateFloor(ctx, merchantID, "ITest CB")
	if err != nil {
		t.Fatalf("CreateFloor: %v", err)
	}
	newTable := func(name string) string {
		t.Helper()
		id, err := repo.CreateTable(ctx, merchantID, floorID, CreateTableRequest{
			LocationName: name, Seats: 4, Shape: "round", X: 10, Y: 10, Width: 40, Height: 40,
		})
		if err != nil {
			t.Fatalf("CreateTable %s: %v", name, err)
		}
		return id
	}
	reserved, seatedWithOrder, seatedFree, later := newTable("CB1"), newTable("CB2"), newTable("CB3"), newTable("CB4")

	var customerID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO customer (merchant_id, customer_name, customer_first_name, customer_last_name, customer_tel, customer_email)
		VALUES ($1, 'Dupont', 'Jean', 'Dupont', '+33699990001', 'jean.dupont@example.com') RETURNING customer_id`,
		merchantID).Scan(&customerID); err != nil {
		t.Fatalf("seed customer: %v", err)
	}
	seed := func(number, status, startOffset, table string, customer, order interface{}) {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO bookings (booking_number, merchant_id, customer_id, booking_date_from, booking_date_to, booking_duration, party_size, status, created_by, order_id)
			VALUES ($1, $2, $3, now() + $4::interval, now() + $4::interval + interval '90 minutes', 90, 4, $5, 'itest', $6)
			RETURNING booking_id`, number, merchantID, customer, startOffset, status, order).Scan(&id); err != nil {
			t.Fatalf("seed booking %s: %v", number, err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO booked_location (booking_id, location_id) VALUES ($1, $2)`, id, parseLocationID(t, table)); err != nil {
			t.Fatalf("seed booked_location %s: %v", number, err)
		}
	}
	seed("CBNOW", "confirmed", "-10 minutes", reserved, customerID, nil)
	seed("CBNXT", "confirmed", "3 hours", reserved, customerID, nil)
	seed("CBORD", "seated", "-20 minutes", seatedWithOrder, customerID, 123456789)
	// customer_id est NOT NULL : 0 = aucune fiche (pas de clé étrangère).
	seed("CBSEA", "seated", "-1 hour", seatedFree, 0, nil)
	seed("CBLAT", "confirmed", "2 hours", later, customerID, nil)

	res, err := repo.GetLocations(ctx, merchantID, nil)
	if err != nil {
		t.Fatalf("GetLocations: %v", err)
	}
	byID := map[string]models.Location{}
	for _, l := range res.Locations {
		byID[l.LocationID] = l
	}

	current := byID[reserved].CurrentBooking
	if current == nil || current.BookingNumber != "CBNOW" {
		t.Fatalf("table réservée : current_booking CBNOW attendu, reçu %+v", current)
	}
	if current.Status != "confirmed" || current.PartySize != 4 ||
		current.CustomerID == nil || *current.CustomerID != int64ToString(customerID) ||
		current.CustomerFirstName != "Jean" || current.CustomerLastName != "Dupont" ||
		current.CustomerPhone != "+33699990001" || current.CustomerEmail != "jean.dupont@example.com" {
		t.Fatalf("client de la réservation incomplet : %+v", current)
	}
	if len(current.StartsAt) == 0 || current.StartsAt[len(current.StartsAt)-1] != 'Z' {
		t.Fatalf("starts_at attendu en UTC (…Z), reçu %q", current.StartsAt)
	}
	if got := byID[seatedWithOrder].CurrentBooking; got != nil {
		t.Fatalf("réservation installée avec commande : pas de current_booking, reçu %+v", got)
	}
	seated := byID[seatedFree].CurrentBooking
	if seated == nil || seated.BookingNumber != "CBSEA" || seated.CustomerID != nil {
		t.Fatalf("réservation installée sans commande ni fiche : current_booking sans client attendu, reçu %+v", seated)
	}
	if got := byID[later].CurrentBooking; got != nil {
		t.Fatalf("réservation dans 2 h : pas de current_booking, reçu %+v", got)
	}
}
