package orders

import (
	"testing"

	"welloresto-api/internal/models"
)

// H3 de docs/DIAGNOSTIC_EVENTS.md : une option payante prise plusieurs fois
// (attribut QUANTITY) est enregistrée avec sa quantité et comptée ainsi par les
// lignes, le ticket et la TVA. Le tarif ne la comptait qu'une fois.

func unitWithQuantityOption(price, optionPrice, optionQty int) models.OrderProductPayload {
	p := taxedUnit("assiette", price, 10)
	p.Config = &models.ProductConfiguration{Attributes: []models.ConfigurationAttribute{{
		ID: "supp",
		Options: []models.ConfigurationOption{
			{ID: "kefta", ExtraPrice: optionPrice, Selected: true, Quantity: optionQty},
			{ID: "poulet", ExtraPrice: 0, Selected: true, Quantity: 1},
		},
	}}}
	return p
}

func TestComputeTotals_OptionQuantity(t *testing.T) {
	cases := []struct {
		name        string
		optionQty   bool
		productQty  int
		optionCount int
		want        int
	}{
		// Commande 41948 : assiette 12,00 € + « Supp Kefta » ×7 à 3,00 €.
		{"caisse qui demande la quantité : 7 suppléments facturés", true, 1, 7, 1200 + 7*300},
		{"sans la demande (borne, ScanNOrder, caisse antérieure) : une fois, comme avant", false, 1, 7, 1200 + 300},
		{"quantité 1 : identique avec ou sans la demande", true, 1, 1, 1500},
		{"quantité absente (0) : comptée une fois", true, 1, 0, 1500},
		{"multiplié aussi par la quantité de la ligne", true, 2, 3, 2 * (1200 + 3*300)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &OrdersService{}
			req := newPricingReq("IN")
			req.PriceOptionQuantity = tc.optionQty
			line := unitWithQuantityOption(1200, 300, tc.optionCount)
			line.Quantity = tc.productQty
			s.computeTotals(req, []models.OrderProductPayload{line})
			if req.Order.TTC != tc.want {
				t.Fatalf("TTC = %d, want %d", req.Order.TTC, tc.want)
			}
			if req.Order.HT+req.Order.TVA != req.Order.TTC {
				t.Fatalf("HT %d + TVA %d != TTC %d", req.Order.HT, req.Order.TVA, req.Order.TTC)
			}
		})
	}
}
