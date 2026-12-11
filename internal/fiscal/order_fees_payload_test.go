package fiscal

import (
	"encoding/json"
	"strings"
	"testing"
)

// L'empreinte d'une commande sans frais autre que la livraison — toute
// commande d'avant le lot C1 — doit rester identique à l'octet près.
func TestOrderClosurePayload_NoFeesUnchanged(t *testing.T) {
	orderType := "DELIVERY"
	rate := 10.0
	p := OrderClosurePayload{
		MerchantID: "2", OrderID: 42, OrderType: &orderType, Price: 1550, HT: 1409, TVA: 141,
		DeliveryFees: 250, DeliveredOn: "2026-12-11T12:00:00.000000Z",
		Lines: []OrderLinePayload{{OrderItemID: 1, ProductID: 9, Quantity: 1, Price: 1300, TVARate: &rate}},
	}
	// Forme exacte d'avant le lot (champs dans l'ordre, sans « fees »).
	want := `{"merchant_id":"2","order_id":42,"order_type":"DELIVERY","price":1550,"ht":1409,"tva":141,` +
		`"delivery_fees":250,"cart_discount_amount":0,"delivered_on":"2026-12-11T12:00:00.000000Z",` +
		`"lines":[{"order_item_id":1,"product_id":9,"quantity":1,"base_price":null,"price":1300,"tva_rate":10,"discount_id":null}]}`
	for _, fees := range [][]OrderFeePayload{nil, {}} {
		p.Fees = fees
		got, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("payload changed:\n got %s\nwant %s", got, want)
		}
	}
	if HashVersion != 2 {
		t.Fatalf("HashVersion = %d : ne pas l'incrémenter pour les lignes de frais (docs/lignes-de-frais.md §5.1)", HashVersion)
	}
}

func TestOrderClosurePayload_WithFee(t *testing.T) {
	rate := 10.0
	p := OrderClosurePayload{Lines: []OrderLinePayload{},
		Fees: []OrderFeePayload{{ID: 5, Type: "no_show", Label: "Frais de non-présentation", Amount: 3000, TVARate: &rate}}}
	got, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(got), `"lines":[],"fees":[{"id":5,"type":"no_show","label":"Frais de non-présentation","amount":3000,"tva_rate":10}]}`) {
		t.Fatalf("payload = %s", got)
	}
}
