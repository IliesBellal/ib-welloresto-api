//go:build postgres_integration

package bookings

import (
	"context"
	"strconv"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"

	"go.uber.org/zap"
)

// Commande créée en caisse sur la table d'une réservation : le client de la
// réservation est rattaché à la commande qui n'en a pas (C3 de
// docs/fidelite-parcours-et-cadeaux.md), jamais à une commande qui en a un.
func TestAttachBookingCustomerToOrder_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	const merchantID = "999951"
	cleanup := func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM bookings WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM orders WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer WHERE merchant_id = $1`, merchantID)
	}
	cleanup()
	t.Cleanup(cleanup)

	mustID := func(desc, q string, args ...interface{}) int64 {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, q, args...).Scan(&id); err != nil {
			t.Fatalf("seed %s: %v", desc, err)
		}
		return id
	}
	booker := mustID("booker", `INSERT INTO customer (customer_name, merchant_id, customer_tel) VALUES ('ITest Booker', $1, '+33611100051') RETURNING customer_id`, merchantID)
	other := mustID("other", `INSERT INTO customer (customer_name, merchant_id, customer_tel) VALUES ('ITest Other', $1, '+33611100052') RETURNING customer_id`, merchantID)
	booking := strconv.FormatInt(mustID("booking", `
		INSERT INTO bookings (booking_number, merchant_id, party_size, customer_id, booking_date_from, booking_date_to, booking_duration, created_by, status)
		VALUES ('ITSAC1', $1, 2, $2, now(), now() + interval '2 hours', 120, 'itest', 'seated') RETURNING booking_id`, merchantID, booker), 10)
	newOrder := func(customer interface{}) string {
		return strconv.FormatInt(mustID("order", `
			INSERT INTO orders (merchant_id, customer_id, order_num, brand_status, tva, ht, price, created_by)
			VALUES ($1, $2, 1, 'ACCEPTED', 0, 0, 0, 'itest') RETURNING order_id`, merchantID, customer), 10)
	}
	withoutCustomer, withCustomer := newOrder(nil), newOrder(other)

	repo := NewBookingsRepository(db, zap.NewNop())
	for _, o := range []string{withoutCustomer, withCustomer} {
		if _, err := repo.AttachBookingCustomerToOrder(ctx, merchantID, booking, o); err != nil {
			t.Fatalf("AttachBookingCustomerToOrder(%s): %v", o, err)
		}
	}
	read := func(order string) int64 {
		var c *int64
		if err := db.QueryRowContext(ctx, `SELECT customer_id FROM orders WHERE order_id = $1`, order).Scan(&c); err != nil || c == nil {
			t.Fatalf("read order %s customer: %v (%v)", order, c, err)
		}
		return *c
	}
	if got := read(withoutCustomer); got != booker {
		t.Fatalf("order without customer must get the booker %d, got %d", booker, got)
	}
	if got := read(withCustomer); got != other {
		t.Fatalf("order with a customer must keep it (%d), got %d", other, got)
	}
}
