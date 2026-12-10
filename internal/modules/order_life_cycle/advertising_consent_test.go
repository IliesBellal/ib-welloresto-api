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
		{"false = aucune information", models.CustomerRequest{AdvertisingConsent: &no}, models.BrandWelloResto, nil},
		{"opt-in explicite", models.CustomerRequest{AdvertisingConsent: &yes}, models.BrandWelloResto, &yes},
		{"retrait explicite", models.CustomerRequest{MarketingOptOut: &yes}, models.BrandWelloResto, &no},
		{"retrait l'emporte sur l'opt-in", models.CustomerRequest{AdvertisingConsent: &yes, MarketingOptOut: &yes}, models.BrandWelloResto, &no},
		{"marketing_opt_out false = aucune information", models.CustomerRequest{MarketingOptOut: &no}, models.BrandWelloResto, nil},
		{"Uber Eats jamais contactable", models.CustomerRequest{AdvertisingConsent: &yes}, models.BrandUberEats, &no},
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
