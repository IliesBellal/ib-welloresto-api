package order_life_cycle

import (
	"context"
	"database/sql"
	"testing"

	"welloresto-api/internal/models"
)

// Mesure de H4 : seule une option sans prix dans la commande, payante au
// catalogue, hors plateforme, est signalée, et ce que freezeOptionPrice
// enregistre est bien le prix du catalogue.
func TestOptionPriceDefaulted(t *testing.T) {
	costs := map[string]optionCostEntry{
		"opt-paid": {ok: true, catalogPrice: sql.NullInt64{Int64: 150, Valid: true}},
		"opt-free": {ok: true, catalogPrice: sql.NullInt64{Int64: 0, Valid: true}},
		"opt-null": {ok: true},
	}
	for _, tc := range []struct {
		name, brand, option string
		payload             int
		want                bool
	}{
		{"offerte par une promotion : prix 0 envoyé, payante au catalogue", models.BrandWelloResto, "opt-paid", 0, true},
		{"prix envoyé", models.BrandWelloResto, "opt-paid", 150, false},
		{"gratuite au catalogue", models.BrandWelloResto, "opt-free", 0, false},
		{"catalogue sans prix", models.BrandWelloResto, "opt-null", 0, false},
		{"option inconnue", models.BrandWelloResto, "opt-unknown", 0, false},
		{"Uber Eats : prix de la plateforme conservé", models.BrandUberEats, "opt-paid", 0, false},
		{"Deliveroo : prix de la plateforme conservé", models.BrandDeliveroo, "opt-paid", 0, false},
	} {
		got, ok := optionPriceDefaulted(costs, tc.brand, tc.option, tc.payload)
		if ok != tc.want {
			t.Errorf("%s: signalée = %v, want %v", tc.name, ok, tc.want)
			continue
		}
		if ok {
			if got.OptionID != tc.option || got.CatalogPrice != 150 {
				t.Errorf("%s: got %+v", tc.name, got)
			}
			// Cohérence avec ce qui est réellement enregistré.
			if frozen := freezeOptionPrice(costs, tc.brand, tc.option, tc.payload); frozen == nil || *frozen != got.CatalogPrice {
				t.Errorf("%s: freezeOptionPrice = %v, want %d", tc.name, frozen, got.CatalogPrice)
			}
		}
	}
}

// Sans option signalée ou sans identifiant de commande, rien n'est écrit et
// rien ne plante (appel direct, sans journal de diagnostic initialisé).
func TestRecordDefaultedOptionPrices_NoOp(t *testing.T) {
	req := &models.RequestObject{MerchantID: "1"}
	recordDefaultedOptionPrices(context.Background(), req, consistencyStageCreate, nil)
	recordDefaultedOptionPrices(context.Background(), req, consistencyStageCreate, []defaultedOptionPrice{{OptionID: "9", CatalogPrice: 100}})
}
