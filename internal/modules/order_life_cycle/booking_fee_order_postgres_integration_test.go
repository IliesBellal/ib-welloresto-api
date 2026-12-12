//go:build postgres_integration

package order_life_cycle

import (
	"errors"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/models"
	"welloresto-api/internal/orderfees"
)

// Lot D réservation (docs/reservation-empreinte.md §8, §13) : commande de frais
// d'un prélèvement réussi. Sautée sans la migration 239 (catégorie de TVA -2,
// canal RESERVATION) ou sans la table order_fees (238).
func TestCreateBookingFeeOrder_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	e := newScenEnv(t, db, "itest-bkg-fee")
	if !orderfees.Available(e.ctx, db) {
		t.Skip("table order_fees absente (migration 238)")
	}
	if e.count(t, `SELECT COUNT(*) FROM tva_categories WHERE tva_id = -2 AND enabled`) == 0 {
		t.Skip("catégorie de TVA -2 absente (migration 239)")
	}

	customerID := e.newCustomer(t, "Client absent")
	in := BookingFeeOrderInput{
		MerchantID:      e.merchantID,
		CustomerID:      &customerID,
		BookingID:       "999001",
		FeeLabel:        "Frais de non-présentation",
		AmountCents:     4000,
		PaymentIntentID: "pi_itest_bkg_fee_" + e.merchantID,
		ActorUserID:     scenStaffID,
	}
	orderID, created, err := e.svc.CreateBookingFeeOrder(e.ctx, in)
	if err != nil || !created || orderID == "" {
		t.Fatalf("CreateBookingFeeOrder = %q, %v, %v", orderID, created, err)
	}

	var state, source, register, cust string
	var price, ht, tva int
	var counted bool
	if err := db.QueryRowContext(e.ctx, `
		SELECT state, COALESCE(order_source, ''), COALESCE(cash_register_id, ''), price, ht, tva,
		       COALESCE(customer_id::text, ''), customer_stats_counted_at IS NOT NULL
		FROM orders WHERE order_id = $1::int`, orderID).
		Scan(&state, &source, &register, &price, &ht, &tva, &cust, &counted); err != nil {
		t.Fatalf("read order: %v", err)
	}
	if state != "CLOSED" || source != "RESERVATION" || register != "RESERVATION" {
		t.Fatalf("commande %s / %s / %s, want CLOSED / RESERVATION / RESERVATION", state, source, register)
	}
	if price != 4000 || ht != 3636 || tva != 364 {
		t.Fatalf("TTC %d HT %d TVA %d, want 4000 / 3636 / 364 (10 %%)", price, ht, tva)
	}
	if cust != customerID || counted {
		t.Fatalf("client %q compté %v, want %q non compté", cust, counted, customerID)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM order_fees WHERE order_id = $1::int AND fee_type = 'no_show'
		AND amount = 4000 AND tva_id = -2 AND tva_rate = 10 AND label = 'Frais de non-présentation'`, orderID); n != 1 {
		t.Fatalf("%d ligne(s) de frais, want 1", n)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM payments WHERE order_id = $1::int AND enabled AND mop = 'BOOKING'
		AND amount = 4000 AND operation_type = 'SALE' AND cash_register_id = 'RESERVATION' AND hash IS NOT NULL`, orderID); n != 1 {
		t.Fatalf("%d paiement(s) BOOKING scellé(s), want 1", n)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM receipts WHERE order_id = $1::int`, orderID); n != 1 {
		t.Fatalf("%d ticket(s), want 1", n)
	}
	if nb, spent := e.customerStats(t, customerID); nb != 0 || spent != 0 {
		t.Fatalf("client crédité de %d commande(s) / %d, want 0 / 0", nb, spent)
	}
	// Déjà capturé : le cron CapturePayments ne doit pas le reprendre.
	if n := e.count(t, `SELECT COUNT(*) FROM stripe_payments WHERE payment_intent_id = $1
		AND payment_intent_status = 'CAPTURED' AND payment_id IS NOT NULL`, in.PaymentIntentID); n != 1 {
		t.Fatalf("%d ligne(s) stripe_payments capturée(s), want 1", n)
	}

	// Réponse du prélèvement puis webhook : une seule commande.
	again, created, err := e.svc.CreateBookingFeeOrder(e.ctx, in)
	if err != nil || created || again != orderID {
		t.Fatalf("second appel = %q, %v, %v ; want %q, false, nil", again, created, err, orderID)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM orders WHERE merchant_id = $1 AND order_source = 'RESERVATION'`, e.merchantID); n != 1 {
		t.Fatalf("%d commande(s) de frais, want 1", n)
	}

	// Jamais rouverte (docs/lignes-de-frais.md §9, Q4).
	if err := e.svc.ReopenClosedOrder(e.staff, orderID); !errors.Is(err, models.ErrReopenBookingFeeOrder) {
		t.Fatalf("réouverture = %v, want ErrReopenBookingFeeOrder", err)
	}

	// Remboursement partiel : paiement négatif sur la sentinelle et avoir.
	if err := e.svc.RefundBookingFeeOrder(e.ctx, e.merchantID, orderID, 1500, "re_itest", scenStaffID); err != nil {
		t.Fatalf("RefundBookingFeeOrder: %v", err)
	}
	if n := e.count(t, `SELECT COALESCE(SUM(amount), 0) FROM payments WHERE order_id = $1::int AND enabled`, orderID); n != 2500 {
		t.Fatalf("payé net %d, want 2500", n)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM payments WHERE order_id = $1::int AND operation_type = 'REFUND'
		AND cash_register_id = 'RESERVATION' AND mop = 'BOOKING'`, orderID); n != 1 {
		t.Fatalf("%d remboursement(s) sur la sentinelle, want 1", n)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM receipts WHERE order_id = $1::int`, orderID); n != 2 {
		t.Fatalf("%d ticket(s) après remboursement, want 2 (vente + avoir)", n)
	}
	if err := e.svc.RefundBookingFeeOrder(e.ctx, e.merchantID, orderID, 4001, "re_itest_2", scenStaffID); !errors.Is(err, models.ErrRefoundMustBeLowerThanOriginalReceipt) {
		t.Fatalf("remboursement au-delà du ticket = %v, want refus", err)
	}
}
