package scannorder

import (
	"testing"

	"welloresto-api/internal/models"
)

func TestTablePayable(t *testing.T) {
	cases := []struct {
		name                 string
		price, paid, pending int64
		want                 int64
	}{
		{"note entière", 5000, 0, 0, 5000},
		{"après un paiement", 5000, 2000, 0, 3000},
		{"part en cours réservée", 5000, 2000, 1500, 1500},
		{"tout est réservé", 5000, 2000, 3000, 0},
		{"soldée", 5000, 5000, 0, 0},
		{"trop payé", 5000, 6000, 0, 0},
		{"reste sous le minimum Stripe", 5000, 4960, 0, 0},
		{"reste exactement au minimum", 5000, 4950, 0, 50},
	}
	for _, c := range cases {
		if got := tablePayable(c.price, c.paid, c.pending); got != c.want {
			t.Errorf("%s : tablePayable(%d, %d, %d) = %d, want %d", c.name, c.price, c.paid, c.pending, got, c.want)
		}
	}
}

func TestTableLineUnitPrice(t *testing.T) {
	discounted := int64(900)
	extras := []models.OrderProductExtra{{Price: 150}, {Price: 50}}
	p := models.ProductEntry{Price: 1200}
	if got := tableLineUnitPrice(&p); got != 1200 {
		t.Errorf("prix simple = %d, want 1200", got)
	}
	p.DiscountedPrice = &discounted
	if got := tableLineUnitPrice(&p); got != 900 {
		t.Errorf("prix remisé = %d, want 900", got)
	}
	p.Extra = &extras
	p.Configuration.Attributes = []models.ConfigurableAttribute{{Options: []models.ConfigurableOption{
		{Selected: true, ExtraPrice: 100},
		{Quantity: 2, ExtraPrice: 30},
		{ExtraPrice: 999}, // non choisie
	}}}
	// 900 + 150 + 50 + 100 + 2×30
	if got := tableLineUnitPrice(&p); got != 1260 {
		t.Errorf("avec suppléments et options = %d, want 1260", got)
	}
}
