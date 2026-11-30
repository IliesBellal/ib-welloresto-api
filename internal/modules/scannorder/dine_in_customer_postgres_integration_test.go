//go:build postgres_integration

package scannorder

import (
	"context"
	"strconv"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/models"
)

// Client d'une commande ScanNOrder (resolveOrderCustomer), même règle au calcul
// en direct et à la création : sur place, la réservation en cours sur la table
// passe en premier, sinon le téléphone saisi, comme à emporter
// (docs/fidelite-parcours-et-cadeaux.md, C2). Avant, une commande sur place
// sans réservation n'avait pas de client.
func TestResolveOrderCustomer_DineIn_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	const siret = "siret-sno-dinein"
	const tableQR, freeTableQR = "itest-sno-dinein-t1", "itest-sno-dinein-t2"
	var merchantID string

	cleanupFor := func(mid string) {
		if mid == "" {
			return
		}
		for _, q := range []string{
			`DELETE FROM booked_location WHERE booking_id IN (SELECT booking_id FROM bookings WHERE merchant_id = $1)`,
			`DELETE FROM bookings WHERE merchant_id = $1`,
			`DELETE FROM customer WHERE merchant_id = $1`,
			`DELETE FROM qrcodes WHERE merchant_id = $1`,
			`DELETE FROM locations WHERE merchant_id = $1`,
			`DELETE FROM merchant WHERE id = $1`,
		} {
			_, _ = db.ExecContext(ctx, q, mid)
		}
	}
	var oldID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM merchant WHERE siret = $1 LIMIT 1`, siret).Scan(&oldID); err == nil {
		cleanupFor(strconv.FormatInt(oldID, 10))
	}
	t.Cleanup(func() { cleanupFor(merchantID) })

	mustID := func(desc, q string, args ...interface{}) int64 {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, q, args...).Scan(&id); err != nil {
			t.Fatalf("seed %s: %v", desc, err)
		}
		return id
	}
	mustExec := func(desc, q string, args ...interface{}) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("seed %s: %v", desc, err)
		}
	}

	merchantID = strconv.FormatInt(mustID("merchant", `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone, lat, lng)
		VALUES ('ITest SNO DineIn', 'a', '1', 's', '75001', 'Paris', $1, 'https://x', '06', $1, 'Europe/Paris', 48.85, 2.35)
		RETURNING id`, siret), 10)

	bookedTable := mustID("location T1", `INSERT INTO locations (merchant_id, location_name, seats) VALUES ($1, 'T1', 2) RETURNING location_id`, merchantID)
	freeTable := mustID("location T2", `INSERT INTO locations (merchant_id, location_name, seats) VALUES ($1, 'T2', 2) RETURNING location_id`, merchantID)
	mustExec("qr T1", `INSERT INTO qrcodes (merchant_id, code, location_id, creation_date) VALUES ($1, $2, $3, NULL)`, merchantID, tableQR, bookedTable)
	mustExec("qr T2", `INSERT INTO qrcodes (merchant_id, code, location_id, creation_date) VALUES ($1, $2, $3, NULL)`, merchantID, freeTableQR, freeTable)

	booker := strconv.FormatInt(mustID("booker", `
		INSERT INTO customer (customer_name, merchant_id, customer_tel) VALUES ('ITest Booker', $1, '+33611100001') RETURNING customer_id`, merchantID), 10)
	walkIn := strconv.FormatInt(mustID("walk-in", `
		INSERT INTO customer (customer_name, merchant_id, customer_tel) VALUES ('ITest WalkIn', $1, '+33611100002') RETURNING customer_id`, merchantID), 10)
	booking := mustID("booking", `
		INSERT INTO bookings (booking_number, merchant_id, party_size, customer_id, booking_date_from, booking_date_to, booking_duration, created_by, status)
		VALUES ('ITSDI1', $1, 2, $2, now() - interval '30 minutes', now() + interval '90 minutes', 120, 'itest', 'CONFIRMED')
		RETURNING booking_id`, merchantID, booker)
	mustExec("booked_location", `INSERT INTO booked_location (booking_id, location_id) VALUES ($1, $2)`, booking, bookedTable)

	svc := &Service{repo: NewRepository(db)}
	typed := func(tel string) *models.CustomerRequest {
		first := "Typed"
		return &models.CustomerRequest{Tel: &tel, FirstName: &first}
	}
	resolve := func(orderType, qr string, customer *models.CustomerRequest) *models.CustomerRequest {
		t.Helper()
		req := &models.PricingRequest{QRCode: qr, Order: &models.OrderRequest{OrderType: orderType, Customer: customer}}
		if err := svc.resolveOrderCustomer(ctx, req, merchantID); err != nil {
			t.Fatalf("resolveOrderCustomer: %v", err)
		}
		return req.Order.Customer
	}
	idOf := func(c *models.CustomerRequest) string {
		if c == nil || c.CustomerID == nil {
			return ""
		}
		return *c.CustomerID
	}

	t.Run("sur place, table réservée : le client de la réservation", func(t *testing.T) {
		if got := idOf(resolve("IN", tableQR, typed("06 11 10 00 02"))); got != booker {
			t.Fatalf("customer = %q, want the booker %q", got, booker)
		}
	})
	t.Run("sur place, sans réservation : le client retrouvé par son téléphone", func(t *testing.T) {
		got := resolve("IN", freeTableQR, typed("06 11 10 00 02"))
		if idOf(got) != walkIn {
			t.Fatalf("customer = %q, want the walk-in customer %q (before: no customer at all)", idOf(got), walkIn)
		}
		if got.FirstName == nil || *got.FirstName != "Typed" {
			t.Fatalf("typed details must be kept, got %+v", got)
		}
	})
	t.Run("sur place, sans réservation, numéro inconnu : client saisi gardé, sans fiche", func(t *testing.T) {
		got := resolve("IN", freeTableQR, typed("06 11 10 00 09"))
		if got == nil || idOf(got) != "" || got.Tel == nil {
			t.Fatalf("an unknown phone must keep the typed customer without id (created with the order), got %+v", got)
		}
	})
	t.Run("à emporter : la réservation n'est jamais consultée", func(t *testing.T) {
		if got := idOf(resolve("TAKE_AWAY", tableQR, typed("06 11 10 00 02"))); got != walkIn {
			t.Fatalf("customer = %q, want the typed customer %q", got, walkIn)
		}
	})
	t.Run("sur place, sans réservation ni client saisi : aucun client", func(t *testing.T) {
		if got := resolve("IN", freeTableQR, nil); got != nil {
			t.Fatalf("no customer expected, got %+v", got)
		}
	})
}
