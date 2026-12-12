//go:build postgres_integration

package orderfees_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/fiscal"
	"welloresto-api/internal/fiscalarchive"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/analytics"
	"welloresto-api/internal/modules/order_life_cycle"
	"welloresto-api/internal/modules/orders"
	"welloresto-api/internal/modules/pos/reports"
	"welloresto-api/internal/modules/receipt"
	"welloresto-api/internal/orderfees"
	"welloresto-api/internal/utils/dbutils"
)

// Lot C1 (docs/lignes-de-frais.md §8, tests 4, 5, 6 et 8) : chaque lecteur
// d'argent ajoute à orders.delivery_fees les lignes de frais d'un autre type,
// à leur taux, et rien ne change pour une commande sans telle ligne.
//
// Sans la table order_fees (migration 238 pas jouée) : seul le test 8 tourne
// (tout fonctionne comme avant le lot), le reste est sauté.
func TestOrderFeesReaders_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	const siret = "siret-itest-order-fees"
	cleanupFor := func(mid string) {
		if mid == "" {
			return
		}
		for _, q := range []string{
			`DELETE FROM fiscal_archives WHERE merchant_id = $1`,
			`DELETE FROM receipts WHERE merchant_id = $1`,
			`DELETE FROM payments WHERE merchant_id = $1`,
			`DELETE FROM orderitems WHERE merchant_id = $1`,
			`DELETE FROM orders WHERE merchant_id = $1`,
			`DELETE FROM products WHERE merchant_id = $1`,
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
		VALUES ('ITest Order Fees', 'a', '1', 's', '75001', 'Paris', $1, 'https://x', '06', 'mtok-order-fees', 'UTC')
		RETURNING id`, siret).Scan(&mid); err != nil {
		t.Fatalf("seed merchant: %v", err)
	}
	merchantID := strconv.FormatInt(mid, 10)
	t.Cleanup(func() { cleanupFor(merchantID) })

	scanID := func(label, q string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, q, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		return id
	}
	var tvaID int64
	if err := db.QueryRowContext(ctx, `SELECT tva_id FROM tva_categories WHERE tva_id > 0 ORDER BY tva_id LIMIT 1`).Scan(&tvaID); err != nil {
		t.Fatalf("pick tva category: %v", err)
	}
	product := scanID("product", `
		INSERT INTO products (merchant_id, name, price, category, tva_in_id, tva_take_away_id, tva_delivery_id)
		VALUES ($1, 'Pizza', 1000, 'itest', $2, $2, $2) RETURNING product_id`, merchantID, tvaID)

	day := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	// A : livraison, une pizza 10,00 à 10 %, frais de livraison 3,00 à 20 %.
	orderA := scanID("order A", `
		INSERT INTO orders (merchant_id, order_num, brand, brand_status, state, order_type, price, TVA, HT,
		                    delivery_fees, delivery_fees_tva_rate, created_by, creation_date, delivered_on)
		VALUES ($1, 1, 'WELLO_RESTO', 'CLOSED', 'CLOSED', 'DELIVERY', 1300, 141, 1159, 300, 20, 'itest', $2, $2)
		RETURNING order_id`, merchantID, day)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO orderitems (order_id, product_id, merchant_id, quantity, base_price, price, tva_id, tva_rate)
		VALUES ($1, $2, $3, 1, 1000, 1000, $4, 10)`, orderA, product, merchantID, tvaID); err != nil {
		t.Fatalf("seed line: %v", err)
	}
	// B : commande de non-présentation (lot D) : aucune ligne, 30,00, ouverte
	// le temps d'y poser le frais.
	orderB := scanID("order B", `
		INSERT INTO orders (merchant_id, order_num, brand, brand_status, state, order_type, price, TVA, HT,
		                    delivery_fees, created_by, creation_date)
		VALUES ($1, 2, 'WELLO_RESTO', 'ACCEPTED', 'OPEN', 'IN', 3000, 273, 2727, 0, 'RESERVATION', $2)
		RETURNING order_id`, merchantID, day)
	idA, idB := strconv.FormatInt(orderA, 10), strconv.FormatInt(orderB, 10)
	closeB := func() {
		t.Helper()
		if _, err := db.ExecContext(ctx, `UPDATE orders SET state = 'CLOSED', brand_status = 'CLOSED', delivered_on = $2 WHERE order_id = $1`, orderB, day); err != nil {
			t.Fatalf("close B: %v", err)
		}
	}

	// readAll lit chaque lecteur, sous une forme comparable.
	type snapshot struct {
		SaleLinesA, SaleLinesB []fiscal.SaleLine
		ClosureA, ClosureB     []byte
		VAT                    analytics.VATTotals
		VATByRate              []analytics.VATRateShare
		Report                 []reports.TVADayReport
		FetchedFees            map[string][]models.OrderFee
	}
	repo := receipt.NewReceiptRepository(db)
	an := analytics.NewRepository(db)
	rp := reports.NewReportsRepository(db)
	fetcher := orders.NewOrdersFetcher(db)
	from, to := day.Truncate(24*time.Hour), day.Truncate(24*time.Hour).Add(24*time.Hour)
	readAll := func() snapshot {
		t.Helper()
		var s snapshot
		var err error
		if s.SaleLinesA, _, err = repo.GetOrderSaleLines(ctx, idA); err != nil {
			t.Fatalf("sale lines A: %v", err)
		}
		if s.SaleLinesB, _, err = repo.GetOrderSaleLines(ctx, idB); err != nil {
			t.Fatalf("sale lines B: %v", err)
		}
		for _, c := range []struct {
			id  string
			out *[]byte
		}{{idA, &s.ClosureA}, {idB, &s.ClosureB}} {
			p, err := fiscal.LoadOrderClosure(ctx, dbx.Wrap(db), c.id, day)
			if err != nil {
				t.Fatalf("closure %s: %v", c.id, err)
			}
			*c.out, _ = json.Marshal(p)
		}
		if s.VAT, err = an.GetVATTotals(ctx, []string{merchantID}, from, to); err != nil {
			t.Fatalf("vat totals: %v", err)
		}
		if s.VATByRate, err = an.GetVATByRate(ctx, []string{merchantID}, from, to); err != nil {
			t.Fatalf("vat by rate: %v", err)
		}
		if s.Report, err = rp.GetTVAReportData(ctx, merchantID, "2026-03-10", "2026-03-10"); err != nil {
			t.Fatalf("tva report: %v", err)
		}
		got, err := fetcher.FetchAndBuildOrders(ctx, merchantID, orders.QueryFilter{SQL: " AND o.order_id IN (?, ?)", Args: []interface{}{orderA, orderB}}, "", "")
		if err != nil {
			t.Fatalf("fetch orders: %v", err)
		}
		s.FetchedFees = map[string][]models.OrderFee{}
		for _, o := range got {
			if o.Fees == nil {
				t.Fatalf("order %s: fees must be an array, never null", o.OrderID)
			}
			s.FetchedFees[o.OrderID] = o.Fees
		}
		return s
	}

	closeB()
	present := orderfees.Available(ctx, db)

	// Test 6 : sans ligne autre que la livraison, résultats identiques avec et
	// sans la lecture des lignes de frais. Test 8 : sans la table, tout
	// fonctionne (la lecture d'avant le lot).
	restore := orderfees.SetForTest(false)
	before := readAll()
	restore()
	if !present {
		t.Skip("table order_fees absente (migration 238) : lecture d'avant le lot vérifiée, lignes de frais non testées")
	}
	if after := readAll(); !reflect.DeepEqual(before, after) {
		t.Fatalf("sans frais, les lecteurs changent :\n avant %+v\n après %+v", before, after)
	}

	// Frais de non-présentation de 30,00 à 10 % (figé) sur B, posé par le
	// serveur sur la commande encore ouverte.
	olc := order_life_cycle.NewOrdersLifeCycleRepository(db, nil)
	if _, err := db.ExecContext(ctx, `UPDATE orders SET state = 'OPEN', delivered_on = NULL WHERE order_id = $1`, orderB); err != nil {
		t.Fatal(err)
	}
	rate := 10.0
	fee := models.OrderFee{Type: models.OrderFeeTypeNoShow, Label: "Frais de non-présentation", Amount: 3000, TVARate: &rate}
	if _, err := olc.InsertOrderFee(ctx, idB, merchantID, fee); err != nil {
		t.Fatalf("InsertOrderFee: %v", err)
	}
	if _, err := olc.InsertOrderFee(ctx, idB, "999999999", fee); err == nil {
		t.Fatal("InsertOrderFee on another merchant's order must fail")
	}
	closeB()
	if _, err := olc.InsertOrderFee(ctx, idB, merchantID, fee); err == nil {
		t.Fatal("InsertOrderFee on a closed order must fail")
	}

	s := readAll()
	// Commande A inchangée partout.
	if !reflect.DeepEqual(s.SaleLinesA, before.SaleLinesA) || !bytes.Equal(s.ClosureA, before.ClosureA) {
		t.Fatalf("order A changed: %+v / %s", s.SaleLinesA, s.ClosureA)
	}
	// Ticket : une ligne « frais » à 10 %.
	if len(s.SaleLinesB) != 1 || s.SaleLinesB[0].Kind != models.SnapshotKindFee || s.SaleLinesB[0].UnitTTC != 3000 || s.SaleLinesB[0].Rate != 10 {
		t.Fatalf("sale lines B = %+v", s.SaleLinesB)
	}
	// Empreinte : fees présent pour B seulement.
	if !strings.Contains(string(s.ClosureB), `"fees":[{"id":`) || !strings.Contains(string(s.ClosureB), `"amount":3000,"tva_rate":10}]`) {
		t.Fatalf("closure B = %s", s.ClosureB)
	}
	// Analyses : +30,00 TTC, +27,27 HT, au taux de 10 %.
	if s.VAT.TotalTTCCents != before.VAT.TotalTTCCents+3000 || s.VAT.TotalHTCents != before.VAT.TotalHTCents+2727 {
		t.Fatalf("vat totals %+v, before %+v", s.VAT, before.VAT)
	}
	ttcAt := func(shares []analytics.VATRateShare, r float64) int64 {
		for _, sh := range shares {
			if sh.Rate == r {
				return sh.TTCCents
			}
		}
		return 0
	}
	if ttcAt(s.VATByRate, 10) != ttcAt(before.VATByRate, 10)+3000 || ttcAt(s.VATByRate, 20) != ttcAt(before.VATByRate, 20) {
		t.Fatalf("vat by rate %+v, before %+v", s.VATByRate, before.VATByRate)
	}
	// Rapport TVA de la caisse : périmètre « saisie en magasin », la commande
	// RESERVATION en est exclue comme ScanNOrder (docs/reservation-empreinte.md
	// §16.2) : inchangé.
	// (Ordre des lignes de taux non garanti : on compare les totaux du jour.)
	if len(s.Report) != 1 || len(before.Report) != 1 || s.Report[0].TTCSum != before.Report[0].TTCSum ||
		s.Report[0].HTSum != before.Report[0].HTSum || s.Report[0].TVASum != before.Report[0].TVASum ||
		len(s.Report[0].VATData) != len(before.Report[0].VATData) {
		t.Fatalf("tva report %+v, before %+v", s.Report, before.Report)
	}
	// Commande renvoyée par l'API : la ligne, avec son taux.
	if got := s.FetchedFees[idB]; len(got) != 1 || got[0].Type != models.OrderFeeTypeNoShow || got[0].Amount != 3000 ||
		got[0].TVARate == nil || *got[0].TVARate != 10 {
		t.Fatalf("fetched fees B = %+v", got)
	}
	if got := s.FetchedFees[idA]; len(got) != 0 {
		t.Fatalf("fetched fees A = %+v", got)
	}

	// Test 4 : ticket de B (émission réelle, chaîne scellée).
	svc := receipt.NewReceiptService(repo)
	ht := int64(2727)
	if err := dbutils.RunInTx(ctx, db, func(txCtx context.Context) error {
		return svc.GenerateFiscalReceipt(txCtx, &models.Order{OrderID: idB, MerchantID: &merchantID, TTC: 3000, HT: &ht}, nil)
	}); err != nil {
		t.Fatalf("GenerateFiscalReceipt: %v", err)
	}
	sale, err := svc.GetSaleReceiptByOrderID(ctx, idB)
	if err != nil {
		t.Fatal(err)
	}
	var items []models.SnapshotItem
	_ = json.Unmarshal(sale.ItemsSnapshot, &items)
	tax, ok := fiscal.ParseTaxDetails(sale.TaxDetails)
	if !ok || tax.TotalTTC() != 3000 || len(tax.Lines) != 1 || tax.Lines[0].Rate != 10 || tax.Lines[0].HT != 2727 {
		t.Fatalf("tax details %s", sale.TaxDetails)
	}
	if len(items) != 1 || items[0].Kind != models.SnapshotKindFee || items[0].Name != "Frais de non-présentation" || items[0].TotalTTC != 3000 {
		t.Fatalf("ticket lines %+v", items)
	}

	// Archive du mois : frais.csv avec la ligne, décrit dans la notice.
	built, err := fiscalarchive.Build(ctx, db, merchantID, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC), fiscalarchive.KindMonth, time.Now())
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	files := unzip(t, built.Zip)
	if csv := files["frais.csv"]; !strings.Contains(csv, idB+";") || !strings.Contains(csv, ";no_show;Frais de non-présentation;3000;10;") {
		t.Fatalf("frais.csv = %q", csv)
	}
	if !strings.Contains(files["NOTICE.txt"], "- frais.csv :") {
		t.Fatal("notice must describe frais.csv")
	}
	listed := false
	for _, f := range built.Manifest.Fichiers {
		listed = listed || f.Nom == "frais.csv"
	}
	if !listed {
		t.Fatal("frais.csv missing from the manifest")
	}
	// Le manifeste couvre frais.csv (les recoupements tickets / clôtures ne
	// concernent pas ce test : aucune clôture n'est seedée).
	rep, err := fiscalarchive.Verify(built.Zip)
	if err != nil {
		t.Fatalf("archive verify: %v", err)
	}
	for _, p := range rep.Problems {
		if strings.Contains(p, "frais.csv") {
			t.Fatalf("archive verify: %s", p)
		}
	}
	// Mois sans frais : pas de fichier, notice d'avant le lot.
	empty, err := fiscalarchive.Build(ctx, db, merchantID, time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC), fiscalarchive.KindMonth, time.Now())
	if err != nil {
		t.Fatalf("archive (février): %v", err)
	}
	if files := unzip(t, empty.Zip); files["frais.csv"] != "" || strings.Contains(files["NOTICE.txt"], "frais.csv") {
		t.Fatal("archive without fees must not mention frais.csv")
	}

	// Test 5 : un frais sans taux ni catégorie fait échouer le ticket, sans
	// panique ni taux 0.
	orderC := scanID("order C", `
		INSERT INTO orders (merchant_id, order_num, brand, brand_status, state, order_type, price, TVA, HT, delivery_fees, created_by, creation_date)
		VALUES ($1, 3, 'WELLO_RESTO', 'ACCEPTED', 'OPEN', 'IN', 1000, 0, 1000, 0, 'RESERVATION', $2) RETURNING order_id`, merchantID, day)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO order_fees (order_id, merchant_id, fee_type, label, amount) VALUES ($1, $2, 'no_show', 'Sans taux', 1000)`, orderC, merchantID); err != nil {
		t.Fatalf("seed fee without rate: %v", err)
	}
	if _, _, err := repo.GetOrderSaleLines(ctx, strconv.FormatInt(orderC, 10)); err == nil || !strings.Contains(err.Error(), "sans taux de TVA") {
		t.Fatalf("fee without rate: err = %v, want explicit error", err)
	}
	var rows int
	_ = db.QueryRowContext(ctx, `SELECT count(*) FROM order_fees WHERE merchant_id = $1`, merchantID).Scan(&rows)
	if rows != 2 {
		t.Fatalf("order_fees rows = %d, want 2", rows)
	}
}

func unzip(t *testing.T, data []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		out[f.Name] = string(bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF}))
	}
	return out
}
