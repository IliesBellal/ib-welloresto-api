//go:build postgres_integration

package cash_registers

import (
	"context"
	"reflect"
	"strconv"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/orderfees"
)

// Lot C1 (docs/lignes-de-frais.md §8, test 6) : la ventilation TVA du Z compte
// les frais autres que la livraison, à leur catégorie et à leur taux, et ne
// change pas sans eux. Sauté sans la table order_fees (migration 238).
func TestRegisterVATOrderFees_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()
	if !orderfees.Available(ctx, db) {
		t.Skip("table order_fees absente (migration 238)")
	}

	// Identifiant de registre numérique, comme en vrai (RegisterOrdersSQL le
	// convertit en entier), hors de la plage des registres de staging.
	const siret, register = "siret-itest-reg-fees", "99999951"
	cleanupFor := func(mid string) {
		for _, q := range []string{
			`DELETE FROM orders WHERE merchant_id = $1`,
			`DELETE FROM merchant WHERE id::text = $1`,
		} {
			_, _ = db.ExecContext(ctx, q, mid)
		}
	}
	var oldID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM merchant WHERE siret = $1 LIMIT 1`, siret).Scan(&oldID); err == nil {
		cleanupFor(strconv.FormatInt(oldID, 10))
	}
	var mid int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
		VALUES ('ITest Register Fees', 'a', '1', 's', '75001', 'Paris', $1, 'https://x', '06', 'mtok-reg-fees', 'UTC')
		RETURNING id`, siret).Scan(&mid); err != nil {
		t.Fatalf("seed merchant: %v", err)
	}
	merchantID := strconv.FormatInt(mid, 10)
	t.Cleanup(func() { cleanupFor(merchantID) })

	// Catégorie affichée au rapport : le frais y est rangé.
	var tvaID int64
	var rate float64
	if err := db.QueryRowContext(ctx, `
		SELECT tva_id, tva_rate FROM tva_categories WHERE show_in_report IS TRUE AND tva_id > 0 ORDER BY tva_id LIMIT 1`).Scan(&tvaID, &rate); err != nil {
		t.Fatalf("pick displayed category: %v", err)
	}
	var orderID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO orders (merchant_id, order_num, brand, brand_status, state, order_type, price, TVA, HT, delivery_fees, created_by, cash_register_id)
		VALUES ($1, 1, 'WELLO_RESTO', 'CLOSED', 'CLOSED', 'IN', 3000, 0, 3000, 0, 'RESERVATION', $2) RETURNING order_id`,
		merchantID, register).Scan(&orderID); err != nil {
		t.Fatalf("seed order: %v", err)
	}

	repo := NewCashRegisterRepository(db)
	restore := orderfees.SetForTest(false)
	old, err := repo.computeRegisterVAT(ctx, register)
	restore()
	if err != nil {
		t.Fatal(err)
	}
	same, err := repo.computeRegisterVAT(ctx, register)
	if err != nil {
		t.Fatal(err)
	}
	// Lignes vides écartées : les tests d'analyses, joués en même temps sur la
	// même base, créent et suppriment des catégories affichées au rapport.
	if !reflect.DeepEqual(soldRegisterVAT(old), soldRegisterVAT(same)) {
		t.Fatalf("sans frais, le Z change :\n%+v\n%+v", old, same)
	}

	if _, err := db.ExecContext(ctx, `
		INSERT INTO order_fees (order_id, merchant_id, fee_type, label, amount, tva_id, tva_rate)
		VALUES ($1, $2, 'no_show', 'Frais de non-présentation', 3000, $3, $4)`, orderID, merchantID, tvaID, rate); err != nil {
		t.Fatalf("seed fee: %v", err)
	}
	withFee, err := repo.computeRegisterVAT(ctx, register)
	if err != nil {
		t.Fatal(err)
	}
	if withFee.GrossTTC != old.GrossTTC+3000 {
		t.Fatalf("GrossTTC %d, want %d", withFee.GrossTTC, old.GrossTTC+3000)
	}
	var sum int
	for _, l := range withFee.Lines {
		sum += l.TTC
	}
	if sum != 3000 {
		t.Fatalf("lines TTC %d, want 3000: %+v", sum, withFee.Lines)
	}
}

// soldRegisterVAT : la ventilation sans les catégories sans vente.
func soldRegisterVAT(r *registerVATReport) registerVATReport {
	out := registerVATReport{GrossTTC: r.GrossTTC, Discounts: r.Discounts}
	for _, l := range r.Lines {
		if l.TTC != 0 || l.HT != 0 || l.TVA != 0 {
			out.Lines = append(out.Lines, l)
		}
	}
	return out
}
