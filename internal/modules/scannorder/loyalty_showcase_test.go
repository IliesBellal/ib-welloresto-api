package scannorder

import "testing"

func TestLoyaltyProgress(t *testing.T) {
	orders := LoyaltyProgram{ID: "p1", Type: "orders_count", TargetValue: 5}
	if got := loyaltyProgress(orders, 7); got.Done != 2 || got.Target != 5 || got.NextStep != 0 {
		t.Fatalf("commandes : %+v", got)
	}
	if got := loyaltyProgress(orders, 0); got.Done != 0 || got.Target != 5 {
		t.Fatalf("nouveau client : %+v", got)
	}
	spent := LoyaltyProgram{ID: "p2", Type: "total_spent", TargetValue: 5000}
	if got := loyaltyProgress(spent, 12340); got.Done != 2340 || got.Target != 5000 {
		t.Fatalf("montant : %+v", got)
	}

	journey := LoyaltyProgram{ID: "p3", Type: "journey", Loop: true, Steps: []LoyaltyStepSummary{
		{Label: "Entrée offerte", OrdersRequired: 1},
		{Label: "Dessert offert", OrdersRequired: 2},
	}}
	if got := loyaltyProgress(journey, 0); got.NextStep != 1 || got.Done != 0 || got.Target != 1 {
		t.Fatalf("parcours, départ : %+v", got)
	}
	if got := loyaltyProgress(journey, 2); got.NextStep != 2 || got.Done != 1 || got.Target != 2 {
		t.Fatalf("parcours, étape 2 à moitié : %+v", got)
	}
	if got := loyaltyProgress(journey, 3); got.NextStep != 1 || got.Done != 0 {
		t.Fatalf("parcours en boucle : %+v", got)
	}
	journey.Loop = false
	if got := loyaltyProgress(journey, 3); !got.Completed {
		t.Fatalf("parcours terminé : %+v", got)
	}
}
