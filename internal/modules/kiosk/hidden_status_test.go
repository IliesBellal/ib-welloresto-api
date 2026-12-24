package kiosk

import (
	"testing"

	"welloresto-api/internal/models"
)

// Sur la borne, un produit indisponible (not_available), épuisé (out_of_stock)
// ou dont un composant est en rupture reste affiché, avec available=false ;
// sous-produits d'un groupe compris.
func TestFlattenKioskProducts_ListsUnavailableAsNotOrderable(t *testing.T) {
	yes := true
	mk := func(id, status string, componentStatuses ...string) models.ProductEntry {
		p := models.ProductEntry{ProductID: id, Name: id, Status: status}
		for _, s := range componentStatuses {
			p.Components = append(p.Components, models.ComponentUsage{ComponentID: "c", Status: s})
		}
		return p
	}
	group := mk("g", "available")
	group.IsProductGroup = &yes
	group.SubProducts = []models.ProductEntry{mk("sub-ok", "available"), mk("sub-na", "not_available")}

	products := []models.ProductEntry{
		mk("ok", "available", "available", "1", ""),
		mk("legacy", "1"),
		mk("na", "not_available"),
		mk("legacy-off", "0"),
		mk("sold", "out_of_stock"),
		mk("missing-component", "available", "available", "out_of_stock"),
		mk("off-kiosk", "available"),
		group,
	}
	onKiosk := map[string]bool{}
	for _, id := range []string{"ok", "legacy", "na", "legacy-off", "sold", "missing-component", "g", "sub-ok", "sub-na"} {
		onKiosk[id] = true
	}

	want := []struct {
		id        string
		available bool
	}{
		{"ok", true}, {"legacy", true}, {"na", false}, {"legacy-off", false},
		{"sold", false}, {"missing-component", false}, {"sub-ok", true}, {"sub-na", false},
	}
	got := flattenKioskProducts(products, onKiosk, nil, models.OrderTypeTakeAway)
	if len(got) != len(want) {
		t.Fatalf("produits = %v, attendu %v", kioskProductIDs(got), want)
	}
	for i, w := range want {
		if got[i].ID != w.id || got[i].Available != w.available {
			t.Errorf("produit %d = (%s, available=%v), attendu (%s, available=%v)", i, got[i].ID, got[i].Available, w.id, w.available)
		}
	}
}
