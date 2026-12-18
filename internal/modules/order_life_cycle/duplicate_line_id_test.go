package order_life_cycle

import (
	"reflect"
	"testing"

	"welloresto-api/internal/models"
)

func payloadLine(id string, qty int) models.OrderProductPayload {
	p := models.OrderProductPayload{ProductID: "722", Quantity: qty, Price: 1200}
	if id != "" {
		p.OrderItemID = &id
	}
	return p
}

func lineIDs(products []models.OrderProductPayload) []string {
	out := make([]string, len(products))
	for i, p := range products {
		if p.OrderItemID != nil {
			out[i] = *p.OrderItemID
		}
	}
	return out
}

// H2 de docs/DIAGNOSTIC_EVENTS.md : commande 45696, la caisse envoie
// 110231 ×4 puis 110231 ×1 ; seule la seconde restait enregistrée.
func TestDetachDuplicateOrderItemIDs(t *testing.T) {
	cases := []struct {
		name     string
		products []models.OrderProductPayload
		wantIDs  []string
		wantDups []string
	}{
		{
			name:     "commande 45696 : la seconde moitié devient une ligne nouvelle",
			products: []models.OrderProductPayload{payloadLine("110231", 4), payloadLine("110231", 1)},
			wantIDs:  []string{"110231", ""},
			wantDups: []string{"110231"},
		},
		{
			name:     "sans doublon : rien ne change",
			products: []models.OrderProductPayload{payloadLine("1", 1), payloadLine("2", 2), payloadLine("", 1)},
			wantIDs:  []string{"1", "2", ""},
		},
		{
			name: "trois occurrences et lignes nouvelles mêlées : un seul signalement",
			products: []models.OrderProductPayload{
				payloadLine("", 1), payloadLine("7", 1), payloadLine("7", 1), payloadLine("8", 1), payloadLine("7", 2),
			},
			wantIDs:  []string{"", "7", "", "8", ""},
			wantDups: []string{"7"},
		},
		{
			name:     "identifiant vide : ignoré",
			products: []models.OrderProductPayload{payloadLine(" ", 1), payloadLine(" ", 1)},
			wantIDs:  []string{" ", " "},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dups := detachDuplicateOrderItemIDs(tc.products)
			if !reflect.DeepEqual(dups, tc.wantDups) {
				t.Fatalf("doublons = %v, want %v", dups, tc.wantDups)
			}
			if got := lineIDs(tc.products); !reflect.DeepEqual(got, tc.wantIDs) {
				t.Fatalf("order_item_id = %q, want %q", got, tc.wantIDs)
			}
		})
	}
}
