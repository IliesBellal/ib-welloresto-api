package accountingsync

import (
	"testing"

	"welloresto-api/internal/fiscal"
)

// Frais de réservation (docs/reservation-empreinte.md §16) : moyen BOOKING,
// payé par Stripe. Sans compte propre, il prend celui des paiements en ligne ;
// avec un compte propre, celui-ci.
func TestBuildEntry_BookingFeeUsesStripeAccount(t *testing.T) {
	sales := DailySales{
		MerchantID: "2", Date: "2026-12-12",
		VATByRate: []fiscal.VATTotal{{Rate: 10, TTC: 4000, HT: 3636, TVA: 364}},
		PaymentsByOp: []fiscal.PaymentTotal{
			{MOP: "BOOKING", OperationType: "SALE", Enabled: true, Amount: 4000},
		},
	}

	m := testMapping()
	m.PaymentAccounts["STRIPE"] = "511200"
	e, err := BuildEntry(sales, m)
	if err != nil {
		t.Fatal(err)
	}
	if l, ok := lineFor(e, "511200"); !ok || l.Debit != 4000 {
		t.Errorf("sans compte BOOKING : %+v, want 40 € au débit du compte STRIPE", l)
	}

	m.PaymentAccounts["BOOKING"] = "511300"
	e, err = BuildEntry(sales, m)
	if err != nil {
		t.Fatal(err)
	}
	if l, ok := lineFor(e, "511300"); !ok || l.Debit != 4000 {
		t.Errorf("avec compte BOOKING : %+v, want 40 € au débit de ce compte", l)
	}
	if _, ok := lineFor(e, "511200"); ok {
		t.Error("le compte STRIPE ne doit plus être utilisé quand BOOKING a le sien")
	}
}
