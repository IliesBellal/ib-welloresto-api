//go:build postgres_integration

package order_life_cycle

import (
	"testing"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/models"
)

// H2 de docs/DIAGNOSTIC_EVENTS.md, rejoué au niveau du service (route
// POST /orders/{id}/update de la caisse) : commande 42912, deux pizzas sur une
// ligne, l'une reçoit un supplément ; la caisse envoie les deux moitiés avec le
// même order_item_id. Avant detachDuplicateOrderItemIDs, une seule pizza
// restait enregistrée (prix 32,00 €, lignes 20,00 €).
//
//	DB_DIALECT=postgres POSTGRES_URL=... go test -tags postgres_integration \
//	  ./internal/modules/order_life_cycle/ -run TestUpdateOrder_DuplicateLineID -v
func TestUpdateOrder_DuplicateLineID(t *testing.T) {
	db := pgtest.Open(t)
	e := newScenEnv(t, db, "siret-olc-dupl")

	o := e.create(t, e.request(line(e.prodA, 2, 1000)))
	before := e.items(t, o)
	if len(before) != 1 || before[0].Quantity != 2 {
		t.Fatalf("après création : %+v, want une ligne ×2", before)
	}

	unchanged := keep(before[0])
	unchanged.Quantity = 1
	edited := keep(before[0]) // même order_item_id, comme la caisse < correctif
	edited.Quantity = 1
	edited.Extra = []*models.OrderExtraPayload{{ComponentID: "1", Price: 100}}
	req := e.request(unchanged, edited)
	if req.Order.TTC != 2100 {
		t.Fatalf("TTC envoyé = %d, want 2100", req.Order.TTC)
	}
	e.mustUpdate(t, o, req)

	after := e.items(t, o)
	if len(after) != 2 {
		t.Fatalf("%d ligne(s) après modification, want 2 : %+v", len(after), after)
	}
	if after[0].ID != before[0].ID || after[0].Quantity != 1 {
		t.Errorf("la ligne d'origine doit rester, ×1 : %+v", after[0])
	}
	if after[1].ID == before[0].ID || after[1].Quantity != 1 {
		t.Errorf("l'unité modifiée doit être une ligne nouvelle ×1 : %+v", after[1])
	}
	if n := e.count(t, `SELECT count(*) FROM extra WHERE order_item_id = $1`, after[0].ID); n != 0 {
		t.Errorf("la ligne d'origine porte %d supplément(s), want 0", n)
	}
	if n := e.count(t, `SELECT count(*) FROM extra WHERE order_item_id = $1`, after[1].ID); n != 1 {
		t.Errorf("la ligne nouvelle porte %d supplément(s), want 1", n)
	}

	c, err := loadOrderConsistency(e.ctx, dbx.GetDB(e.ctx, db), o)
	if err != nil {
		t.Fatalf("loadOrderConsistency: %v", err)
	}
	if c.priceMismatch() {
		t.Fatalf("prix %d ≠ lignes %d (+ frais %d) : écart H2 non corrigé", c.Price, c.Lines, c.DeliveryFees+c.OtherFees)
	}
	if c.Price != 2100 {
		t.Fatalf("prix enregistré = %d, want 2100", c.Price)
	}
}
