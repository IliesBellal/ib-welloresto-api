package order_life_cycle

import (
	"testing"

	"welloresto-api/internal/models"
)

func TestOrderAdvertisingConsent(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name   string
		req    models.CustomerRequest
		brand  string
		expect *bool
	}{
		{"caisse ou borne sans information", models.CustomerRequest{}, models.BrandWelloResto, nil},
		{"ancien false = aucune information", models.CustomerRequest{AdvertisingConsent: &no}, models.BrandWelloResto, nil},
		{"ancien true = opt-in", models.CustomerRequest{AdvertisingConsent: &yes}, models.BrandWelloResto, &yes},
		{"clic : accepte", models.CustomerRequest{MarketingConsent: &yes}, models.BrandWelloResto, &yes},
		{"clic : refuse", models.CustomerRequest{MarketingConsent: &no}, models.BrandWelloResto, &no},
		{"le clic prime sur l'ancien champ", models.CustomerRequest{AdvertisingConsent: &yes, MarketingConsent: &no}, models.BrandWelloResto, &no},
		{"Uber Eats jamais contactable", models.CustomerRequest{MarketingConsent: &yes}, models.BrandUberEats, &no},
		{"Deliveroo jamais contactable", models.CustomerRequest{}, models.BrandDeliveroo, &no},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := orderAdvertisingConsent(&c.req, c.brand)
			switch {
			case c.expect == nil && got != nil:
				t.Fatalf("attendu nil (fiche inchangée), obtenu %v", *got)
			case c.expect != nil && (got == nil || *got != *c.expect):
				t.Fatalf("attendu %v, obtenu %v", *c.expect, got)
			}
		})
	}
}
