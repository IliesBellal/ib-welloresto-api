package orders

import "testing"

// Annonce « la prochaine fois » (docs/fidelite-parcours-et-cadeaux.md §10).
func TestComputeNextRewards(t *testing.T) {
	journey := loyaltyOutlook{
		ID: "j", Name: "Parcours", Type: "journey", Loop: true,
		Steps: []loyaltyOutlookStep{
			{Label: "Entrée offerte", OrdersRequired: 1, RewardType: "free_product", ValidityDays: 30, ProductIDs: []string{"e1"}},
			{Label: "Dessert offert", OrdersRequired: 1, RewardType: "free_product", ValidityDays: 60, ProductIDs: []string{"d1"}},
			{Label: "–10 %", OrdersRequired: 2, RewardType: "percent_discount", RewardValue: 10, ValidityDays: 90},
		},
	}
	t.Run("première commande : l'entrée est gagnée", func(t *testing.T) {
		got := computeNextRewards([]loyaltyOutlook{journey}, "IN", 2000)
		if len(got) != 1 || !got[0].Earned || got[0].Step != 1 || got[0].Label != "Entrée offerte" || got[0].ValidityDays != 30 || got[0].Steps != 3 {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("entre deux étapes : il restera une commande avant –10 %", func(t *testing.T) {
		j := journey
		j.Current = 2
		got := computeNextRewards([]loyaltyOutlook{j}, "IN", 2000)
		if len(got) != 1 || got[0].Earned || got[0].Step != 3 || got[0].Remaining != 1 || got[0].RemainingUnit != "orders" ||
			got[0].RewardValue == nil || *got[0].RewardValue != 10 {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("parcours terminé sans boucle : rien", func(t *testing.T) {
		j := journey
		j.Loop, j.Current = false, 4
		if got := computeNextRewards([]loyaltyOutlook{j}, "IN", 2000); len(got) != 0 {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("programme classique : 10 commandes, 9e puis 10e", func(t *testing.T) {
		p := loyaltyOutlook{ID: "c", Name: "Carte", Type: "orders_count", TargetValue: 10, RewardType: "fixed_discount", RewardValue: 500, Current: 8}
		got := computeNextRewards([]loyaltyOutlook{p}, "TAKE_AWAY", 1500)
		if len(got) != 1 || got[0].Earned || got[0].Remaining != 1 {
			t.Fatalf("9th order: got %+v", got)
		}
		p.Current = 9
		got = computeNextRewards([]loyaltyOutlook{p}, "TAKE_AWAY", 1500)
		if len(got) != 1 || !got[0].Earned || *got[0].RewardValue != 500 {
			t.Fatalf("10th order: got %+v", got)
		}
	})
	t.Run("montant dépensé et type de commande non compté", func(t *testing.T) {
		p := loyaltyOutlook{ID: "s", Name: "100 €", Type: "total_spent", TargetValue: 10000, OrderTypes: "TAKE_AWAY", RewardType: "free_product", Current: 9000}
		if got := computeNextRewards([]loyaltyOutlook{p}, "IN", 1500); len(got) != 0 {
			t.Fatalf("IN order not counted: got %+v", got)
		}
		got := computeNextRewards([]loyaltyOutlook{p}, "TAKE_AWAY", 600)
		if len(got) != 1 || got[0].Earned || got[0].Remaining != 400 || got[0].RemainingUnit != "cents" {
			t.Fatalf("got %+v", got)
		}
	})
}
