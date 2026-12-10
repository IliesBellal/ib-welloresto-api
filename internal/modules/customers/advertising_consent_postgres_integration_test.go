//go:build postgres_integration

package customers

import (
	"context"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/models"
)

// Le consentement marketing n'est écrit que s'il est fourni : une mise à
// jour partielle (commande en caisse, réservation…) ne l'efface plus, et une
// création sans information donne false, jamais le DEFAULT SQL.
func TestUpdateOrCreateCustomer_AdvertisingConsent_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()
	const merchantID = "999931"
	cleanup := func() { _, _ = db.ExecContext(ctx, `DELETE FROM customer WHERE merchant_id = $1`, merchantID) }
	cleanup()
	t.Cleanup(cleanup)

	repo := NewCustomerRepository(db)
	consent := func(id string) bool {
		t.Helper()
		var v bool
		if err := db.QueryRowContext(ctx, `SELECT advertising_consent FROM customer WHERE customer_id = $1::int`, id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	yes, no := true, false

	// Création sans information : non contactable.
	id, err := repo.UpdateOrCreateCustomer(ctx, &models.Customer{MerchantID: merchantID, CustomerName: strPtrC("a"), CustomerBrand: strPtrC(models.BrandWelloResto)})
	if err != nil {
		t.Fatal(err)
	}
	if consent(*id) {
		t.Fatal("création sans consentement : attendu false")
	}

	// Opt-in explicite, puis mise à jour sans information : conservé.
	if _, err := repo.UpdateOrCreateCustomer(ctx, &models.Customer{MerchantID: merchantID, CustomerID: id, AdvertisingConsent: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpdateOrCreateCustomer(ctx, &models.Customer{MerchantID: merchantID, CustomerID: id, CustomerTel: strPtrC("0611111111")}); err != nil {
		t.Fatal(err)
	}
	if !consent(*id) {
		t.Fatal("mise à jour sans information : le consentement doit rester true")
	}
	if got, err := repo.GetAdvertisingConsent(ctx, *id, merchantID); err != nil || !got {
		t.Fatalf("GetAdvertisingConsent = %v, %v ; attendu true", got, err)
	}
	if _, err := repo.GetAdvertisingConsent(ctx, *id, "autre-etablissement"); err == nil {
		t.Fatal("GetAdvertisingConsent ne doit pas lire la fiche d'un autre établissement")
	}

	// Retrait explicite.
	if _, err := repo.UpdateOrCreateCustomer(ctx, &models.Customer{MerchantID: merchantID, CustomerID: id, AdvertisingConsent: &no}); err != nil {
		t.Fatal(err)
	}
	if consent(*id) {
		t.Fatal("retrait explicite : attendu false")
	}
}
