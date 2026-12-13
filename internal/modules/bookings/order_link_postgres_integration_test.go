//go:build postgres_integration

package bookings

import (
	"context"
	"database/sql"
	"strconv"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/modules/bookingevents"

	"go.uber.org/zap"
)

// Commande ouverte sur la table d'une réservation (docs/reservation-client-commande.md
// §4 et §7) : la réservation reçoit la commande, la commande le client.
func TestAttachOrderToBooking_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	const merchantID = "999953"
	cleanup := func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM booking_events WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM booked_location WHERE booking_id IN (SELECT booking_id FROM bookings WHERE merchant_id = $1)`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM bookings WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM booking_waitlist WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM orders WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer WHERE merchant_id = $1`, merchantID)
	}
	cleanup()
	t.Cleanup(cleanup)

	mustID := func(desc, q string, args ...interface{}) string {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, q, args...).Scan(&id); err != nil {
			t.Fatalf("seed %s: %v", desc, err)
		}
		return strconv.FormatInt(id, 10)
	}
	newCustomer := func(name, tel string) string {
		return mustID("customer", `INSERT INTO customer (customer_name, merchant_id, customer_tel) VALUES ($1, $2, $3) RETURNING customer_id`, name, merchantID, tel)
	}
	// Réservation sur une table (identifiants de table fictifs : pas de clé étrangère).
	newBooking := func(number, customer, status, startOffset, table string) string {
		id := mustID("booking", `
			INSERT INTO bookings (booking_number, merchant_id, party_size, customer_id, booking_date_from, booking_date_to, booking_duration, created_by, status)
			VALUES ($1, $2, 2, $3, now() + $4::interval, now() + $4::interval + interval '90 minutes', 90, 'itest', $5) RETURNING booking_id`,
			number, merchantID, customer, startOffset, status)
		if _, err := db.ExecContext(ctx, `INSERT INTO booked_location (booking_id, location_id) VALUES ($1, $2)`, id, table); err != nil {
			t.Fatalf("seed booked_location: %v", err)
		}
		return id
	}
	newOrder := func(customer interface{}) string {
		return mustID("order", `
			INSERT INTO orders (merchant_id, customer_id, order_num, brand_status, tva, ht, price, created_by)
			VALUES ($1, $2, 1, 'ACCEPTED', 0, 0, 0, 'itest') RETURNING order_id`, merchantID, customer)
	}
	orderCustomer := func(order string) string {
		var c sql.NullString
		if err := db.QueryRowContext(ctx, `SELECT CAST(customer_id AS TEXT) FROM orders WHERE order_id = $1`, order).Scan(&c); err != nil {
			t.Fatalf("read order %s: %v", order, err)
		}
		return c.String
	}
	booking := func(id string) (status, order string) {
		var o sql.NullString
		if err := db.QueryRowContext(ctx, `SELECT status, CAST(order_id AS TEXT) FROM bookings WHERE booking_id = $1`, id).Scan(&status, &o); err != nil {
			t.Fatalf("read booking %s: %v", id, err)
		}
		return status, o.String
	}

	repo := NewBookingsRepository(db, zap.NewNop())
	svc := NewBookingsService(repo, db, nil, nil, bookingevents.NewRepository(db), nil, nil, zap.NewNop())
	attach := func(order string, tables ...string) {
		t.Helper()
		if err := svc.AttachOrderToBooking(ctx, merchantID, order, tables); err != nil {
			t.Fatalf("AttachOrderToBooking(%s, %v): %v", order, tables, err)
		}
	}

	t.Run("réservation installée à la main", func(t *testing.T) {
		client := newCustomer("ITest Seated", "+33611100061")
		b := newBooking("ITOL01", client, "seated", "-10 minutes", "99995301")
		order := newOrder(nil)
		attach(order, "99995301")
		if status, linked := booking(b); status != "seated" || linked != order {
			t.Fatalf("réservation = %s / commande %q, attendu seated / %s", status, linked, order)
		}
		if got := orderCustomer(order); got != client {
			t.Fatalf("client de la commande = %q, attendu %s", got, client)
		}
		// Une seconde commande sur la même table ne prend pas la réservation.
		second := newOrder(nil)
		attach(second, "99995301")
		if got := orderCustomer(second); got != "" {
			t.Fatalf("seconde commande : client %q, attendu aucun", got)
		}
	})

	t.Run("réservation confirmée", func(t *testing.T) {
		client := newCustomer("ITest Confirmed", "+33611100062")
		b := newBooking("ITOL02", client, "confirmed", "-5 minutes", "99995302")
		order := newOrder(nil)
		attach(order, "99995302")
		if status, linked := booking(b); status != "seated" || linked != order {
			t.Fatalf("réservation = %s / commande %q, attendu seated / %s", status, linked, order)
		}
		if got := orderCustomer(order); got != client {
			t.Fatalf("client de la commande = %q, attendu %s", got, client)
		}
	})

	t.Run("commande avec un autre client", func(t *testing.T) {
		client := newCustomer("ITest Booker", "+33611100063")
		other := newCustomer("ITest Other", "+33611100064")
		b := newBooking("ITOL03", client, "confirmed", "-5 minutes", "99995303")
		order := newOrder(other)
		attach(order, "99995303")
		if got := orderCustomer(order); got != other {
			t.Fatalf("client de la commande = %q, attendu %s (gardé)", got, other)
		}
		var kept int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM booking_events WHERE booking_id = $1 AND event_type = $2`,
			b, bookingevents.TypeOrderCustomerKept).Scan(&kept); err != nil || kept != 1 {
			t.Fatalf("événement order_customer_kept = %d (%v), attendu 1", kept, err)
		}
	})

	// Nouvelle caisse : la commande arrive déjà avec le client de la réservation
	// (current_booking) ; rien à signaler.
	t.Run("commande déjà au client de la réservation", func(t *testing.T) {
		client := newCustomer("ITest Same", "+33611100066")
		b := newBooking("ITOL06", client, "confirmed", "-5 minutes", "99995306")
		order := newOrder(client)
		attach(order, "99995306")
		if status, linked := booking(b); status != "seated" || linked != order {
			t.Fatalf("réservation = %s / commande %q, attendu seated / %s", status, linked, order)
		}
		var kept int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM booking_events WHERE booking_id = $1 AND event_type = $2`,
			b, bookingevents.TypeOrderCustomerKept).Scan(&kept); err != nil || kept != 0 {
			t.Fatalf("événement order_customer_kept = %d (%v), attendu 0", kept, err)
		}
	})

	// Absence notée sur une réservation installée (correction) : la commande
	// ouverte sur la table n'est plus celle de la réservation.
	t.Run("absence après installation", func(t *testing.T) {
		client := newCustomer("ITest NoShow", "+33611100067")
		b := newBooking("ITOL07", client, "seated", "-10 minutes", "99995307")
		order := newOrder(nil)
		attach(order, "99995307")
		if _, linked := booking(b); linked != order {
			t.Fatalf("commande %q, attendu %s", linked, order)
		}
		if err := repo.SetBookingNoShow(ctx, merchantID, b); err != nil {
			t.Fatalf("SetBookingNoShow: %v", err)
		}
		if status, linked := booking(b); status != "no_show" || linked != "" {
			t.Fatalf("réservation = %s / commande %q, attendu no_show / aucune", status, linked)
		}
	})

	t.Run("réservation dans 2 h", func(t *testing.T) {
		client := newCustomer("ITest Later", "+33611100065")
		b := newBooking("ITOL04", client, "confirmed", "2 hours", "99995304")
		order := newOrder(nil)
		attach(order, "99995304")
		if status, linked := booking(b); status != "confirmed" || linked != "" {
			t.Fatalf("réservation = %s / commande %q, attendu inchangée", status, linked)
		}
		if got := orderCustomer(order); got != "" {
			t.Fatalf("client de la commande = %q, attendu aucun", got)
		}
	})

	t.Run("liste d'attente", func(t *testing.T) {
		var migrated bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns
			WHERE table_name = 'booking_waitlist' AND column_name = 'seated_at')`).Scan(&migrated); err != nil {
			t.Fatalf("schema: %v", err)
		}
		if !migrated {
			// Sans la migration 237, la liste d'attente est ignorée sans erreur.
			attach(newOrder(nil), "99995305")
			t.Skip("migration 237_booking_customer_on_order non jouée")
		}
		client := newCustomer("ITest Waitlist", "+33611100066")
		if _, err := db.ExecContext(ctx, `
			INSERT INTO booking_waitlist (id, merchant_id, customer_id, party_size, customer_name, customer_phone, status, location_id, seated_at)
			VALUES ('itest-wl-999953', $1, $2, 2, 'ITest Waitlist', '+33611100066', 'seated', 99995305, now() - interval '10 minutes')`,
			merchantID, client); err != nil {
			t.Fatalf("seed waitlist: %v", err)
		}
		order := newOrder(nil)
		attach(order, "99995305")
		if got := orderCustomer(order); got != client {
			t.Fatalf("client de la commande = %q, attendu %s", got, client)
		}
		second := newOrder(nil)
		attach(second, "99995305")
		if got := orderCustomer(second); got != "" {
			t.Fatalf("seconde commande : client %q, attendu aucun (entrée liée une seule fois)", got)
		}
	})
}
