//go:build postgres_integration

package order_life_cycle

import (
	"context"
	"database/sql"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/customers"
)

// Un client Uber Eats qui recommande retrouve sa fiche (docs/ubereats-clients.md) :
// avant, chaque commande créait une nouvelle fiche, donc aucun historique ni suivi
// de fidélité. Ne demande aucune migration (customer_brand_id existe déjà ; l'index
// 245 n'est qu'un gain de vitesse).
func TestUpsertCustomer_ReusesUberEatsCustomerByEaterID_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	const merchantA = "999951"
	const merchantB = "999952"

	cleanup := func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM customer WHERE merchant_id IN ($1, $2)`, merchantA, merchantB)
	}
	cleanup()
	t.Cleanup(cleanup)

	repo := NewOrdersLifeCycleRepository(db, customers.NewCustomerRepository(db))

	uberOrder := func(merchantID, eaterID, firstName, phone string) *models.RequestObject {
		last := "D"
		name := firstName + " " + last
		customer := &models.CustomerRequest{
			CustomerBrand:  models.BrandUberEats,
			FirstName:      &firstName,
			LastName:       &last,
			Name:           &name,
			MerchantID:     &merchantID,
			TemporaryPhone: &phone,
		}
		if eaterID != "" {
			customer.BrandCustomerID = &eaterID
		}
		return &models.RequestObject{
			MerchantID: merchantID,
			Order:      models.OrderRequest{Brand: models.BrandUberEats, Customer: customer},
		}
	}
	upsert := func(t *testing.T, req *models.RequestObject) string {
		t.Helper()
		id, err := repo.upsertCustomer(ctx, req)
		if err != nil || id == nil {
			t.Fatalf("upsertCustomer: id=%v err=%v", id, err)
		}
		return *id
	}
	count := func(t *testing.T, where string, args ...any) int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM customer WHERE `+where, args...).Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}

	// 1. Première commande : une fiche, qui garde l'identifiant de la plateforme.
	first := upsert(t, uberOrder(merchantA, "eater-1", "Sophie", "+33100000001"))
	var brandID sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT customer_brand_id FROM customer WHERE customer_id = $1`, first).Scan(&brandID); err != nil {
		t.Fatalf("read brand id: %v", err)
	}
	if !brandID.Valid || brandID.String != "eater-1" {
		t.Fatalf("customer_brand_id = %v, want eater-1", brandID)
	}

	// 2. Même convive, nouvelle commande (autre numéro temporaire) : MÊME fiche,
	// coordonnées mises à jour — le numéro temporaire d'Uber expire.
	second := upsert(t, uberOrder(merchantA, "eater-1", "Sophie", "+33100000002"))
	if second != first {
		t.Fatalf("même convive : fiche %s, attendu la fiche %s", second, first)
	}
	var tmpPhone string
	if err := db.QueryRowContext(ctx, `SELECT customer_temporary_phone FROM customer WHERE customer_id = $1`, first).Scan(&tmpPhone); err != nil {
		t.Fatalf("read temporary phone: %v", err)
	}
	if tmpPhone != "+33100000002" {
		t.Fatalf("customer_temporary_phone = %q, want the latest number", tmpPhone)
	}
	if n := count(t, `merchant_id = $1`, merchantA); n != 1 {
		t.Fatalf("%d fiches pour un seul convive, attendu 1", n)
	}

	// 3. Autre convive, même établissement : autre fiche.
	if other := upsert(t, uberOrder(merchantA, "eater-2", "Marc", "+33100000003")); other == first {
		t.Fatal("un autre convive ne doit pas reprendre la fiche")
	}

	// 4. Même convive chez un AUTRE établissement : fiche distincte (jamais de
	// client partagé entre établissements).
	if elsewhere := upsert(t, uberOrder(merchantB, "eater-1", "Sophie", "+33100000004")); elsewhere == first {
		t.Fatal("un client ne doit pas être partagé entre deux établissements")
	}

	// 5. Sans identifiant (payload sans convive) : comportement d'avant, une fiche
	// par commande, sans erreur.
	a := upsert(t, uberOrder(merchantA, "", "Anonyme", "+33100000005"))
	b := upsert(t, uberOrder(merchantA, "", "Anonyme", "+33100000006"))
	if a == b {
		t.Fatal("sans identifiant, deux commandes ne peuvent pas être rapprochées")
	}

	// 6. Une fiche désactivée (fusionnée ou supprimée) n'est jamais réutilisée.
	if _, err := db.ExecContext(ctx, `UPDATE customer SET enabled = false WHERE customer_id = $1`, first); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if revived := upsert(t, uberOrder(merchantA, "eater-1", "Sophie", "+33100000007")); revived == first {
		t.Fatal("une fiche désactivée ne doit pas être réutilisée")
	}

	// 7. Un client WELLO_RESTO n'est jamais pris pour un client de plateforme, même
	// avec le même customer_brand_id.
	if _, err := db.ExecContext(ctx, `
		INSERT INTO customer (merchant_id, customer_name, customer_brand, customer_brand_id)
		VALUES ($1, 'Direct', 'WELLO_RESTO', 'eater-9')`, merchantA); err != nil {
		t.Fatalf("seed direct customer: %v", err)
	}
	direct, err := customers.NewCustomerRepository(db).FindCustomerIDByBrandID(ctx, merchantA, models.BrandUberEats, "eater-9")
	if err != nil || direct != nil {
		t.Fatalf("FindCustomerIDByBrandID(UBER_EATS) a trouvé une fiche WELLO_RESTO : %v (err %v)", direct, err)
	}
}
