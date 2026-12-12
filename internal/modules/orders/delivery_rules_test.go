package orders

import (
	"testing"

	"welloresto-api/internal/models"
)

// Paramètres du marchand 226 (commande 40494) : minimum 15 €, livraison
// offerte dès 25 €, frais 3 €.
func TestApplyDeliveryRules_MinimumCart(t *testing.T) {
	merchant := &models.MerchantPricingInfo{
		DeliveryFees:                300,
		DeliveryFeesLimit:           2500,
		MinimumCartForDeliveryOrder: 1500,
	}

	cases := []struct {
		name          string
		orderType     string
		isSNO         bool
		ttc           int
		wantOrderable bool
		wantFees      int
	}{
		{"SNO livraison sous le minimum (40494)", "DELIVERY", true, 1200, false, 300},
		{"SNO livraison au minimum exact", "DELIVERY", true, 1500, true, 300},
		{"SNO livraison offerte au-delà du seuil", "DELIVERY", true, 2500, true, 0},
		{"minimum ignoré hors SNO", "DELIVERY", false, 1200, true, 300},
		{"minimum ignoré à emporter", "TAKE_AWAY", true, 1200, true, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := &models.PricingRequest{
				IsSNO: tc.isSNO,
				Order: &models.OrderRequest{OrderType: tc.orderType, TTC: tc.ttc},
			}
			(&OrdersService{}).applyDeliveryRules(req, merchant, 10)

			if req.IsOrderable != tc.wantOrderable {
				t.Fatalf("IsOrderable = %v, want %v", req.IsOrderable, tc.wantOrderable)
			}
			if !tc.wantOrderable && req.NotOrderableReason != "minimum_cart_for_delivery_not_reached" {
				t.Fatalf("NotOrderableReason = %q", req.NotOrderableReason)
			}
			if req.Order.DeliveryFees != tc.wantFees {
				t.Fatalf("DeliveryFees = %d, want %d", req.Order.DeliveryFees, tc.wantFees)
			}
		})
	}
}

// Test 9 de docs/lignes-de-frais.md (repris au lot D) : HT/TVA des frais de
// livraison au taux de la catégorie -1, celui du ticket ; TTC inchangé. Sans
// la catégorie, ancien calcul au taux le plus élevé du panier.
func TestApplyDeliveryRules_VATFromDeliveryCategory(t *testing.T) {
	ten := 10.0
	cases := []struct {
		name      string
		rate      *float64
		wantHT    int
		wantTVA   int
		maxBasket float64
	}{
		{"catégorie -1 à 10 %, panier à 20 %", &ten, 1000 + 273, 200 + 27, 20},
		{"catégorie -1 absente : taux du panier", nil, 1000 + 250, 200 + 50, 20},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			merchant := &models.MerchantPricingInfo{DeliveryFees: 300, DeliveryFeesLimit: 5000, DeliveryFeesTVARate: tc.rate}
			req := &models.PricingRequest{Order: &models.OrderRequest{OrderType: "DELIVERY", TTC: 1200, HT: 1000, TVA: 200}}
			(&OrdersService{}).applyDeliveryRules(req, merchant, tc.maxBasket)
			if req.Order.TTC != 1500 || req.Order.DeliveryFees != 300 {
				t.Fatalf("TTC %d, frais %d ; want 1500, 300", req.Order.TTC, req.Order.DeliveryFees)
			}
			if req.Order.HT != tc.wantHT || req.Order.TVA != tc.wantTVA {
				t.Fatalf("HT %d, TVA %d ; want %d, %d", req.Order.HT, req.Order.TVA, tc.wantHT, tc.wantTVA)
			}
		})
	}
}
