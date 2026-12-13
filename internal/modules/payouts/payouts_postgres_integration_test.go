//go:build postgres_integration

package payouts

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx/pgtest"
)

// À lancer sur une base où les migrations 178 et 180 sont appliquées :
//
//	POSTGRES_URL=... DB_DIALECT=postgres go test -tags postgres_integration ./internal/modules/payouts/ -run _Postgres
//
// Tout ce que le test écrit porte des identifiants à lui (payouts po_itest_*,
// établissement fictif itestMerchant, série ITEST, année 2099) : il ne touche
// ni aux virements ni aux numéros de facture réels, et les tâches planifiées
// ne prennent pas ses virements (arrivés en 2099, ils ne sont jamais « avant »
// la date de facturation d'une tâche réelle).
const (
	itestMerchant = "itest_payouts"
	itestSeries   = "ITEST"
)

func TestPayoutDocuments_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()
	repo := NewRepository(db)

	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM payout_documents WHERE payout_id LIKE 'po_itest_%'`,
			`DELETE FROM commission_invoices WHERE merchant_id = '` + itestMerchant + `' OR series = '` + itestSeries + `'`,
			`DELETE FROM invoice_counters WHERE series = '` + itestSeries + `'`,
		} {
			if _, err := db.ExecContext(ctx, q); err != nil {
				t.Fatalf("cleanup: %v", err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	day := func(m time.Month, d int) time.Time { return time.Date(2099, m, d, 0, 0, 0, 0, time.UTC) }
	ref := func(id string, arrival time.Time) Ref {
		return Ref{PayoutID: id, AccountID: "acct_itest", Amount: 12345, Currency: "eur", ArrivalDate: arrival}
	}

	// File d'attente : un payout rejoué n'est enregistré qu'une fois.
	for i := 0; i < 2; i++ {
		if err := repo.InsertPending(ctx, ref("po_itest_1", day(1, 7))); err != nil {
			t.Fatalf("InsertPending: %v", err)
		}
	}
	if n := countPending(t, repo, "po_itest_1"); n != 1 {
		t.Fatalf("payout en file %d fois, want 1", n)
	}

	// Un échec compte une tentative et laisse le payout en attente ; MarkDone le sort de la file.
	if err := repo.RecordFailure(ctx, "po_itest_1", "pas rapproché", false); err != nil {
		t.Fatal(err)
	}
	pending, err := repo.ListPending(ctx, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pending {
		if p.PayoutID == "po_itest_1" && (p.Attempts != 1 || p.Amount != 12345 || p.AccountID != "acct_itest") {
			t.Errorf("pending = %+v, want 1 tentative", p)
		}
	}
	totals := Line{ScanNOrder: 10000, Kiosk: 2000, Other: 500, Commission: 60, StripeFees: 95}
	if err := repo.MarkDone(ctx, "po_itest_1", Done{MerchantID: itestMerchant, Recipient: "a@b.fr", StatementKey: "k1", Totals: totals}); err != nil {
		t.Fatal(err)
	}
	if n := countPending(t, repo, "po_itest_1"); n != 0 {
		t.Error("un payout traité ne doit plus être en file")
	}

	// Back-office : le payout traité est listé pour son établissement, et pour lui seul.
	listed, err := repo.ListForMerchant(ctx, itestMerchant, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].PayoutID != "po_itest_1" || !listed[0].HasStatement ||
		listed[0].Amount != 12345 || listed[0].CommissionTTC != 60 {
		t.Fatalf("payouts listés = %+v", listed)
	}
	if other, err := repo.GetForMerchant(ctx, "itest_other", "po_itest_1"); err != nil || other != nil {
		t.Errorf("un autre établissement ne doit pas voir ce payout : %+v, %v", other, err)
	}
	if mine, err := repo.GetForMerchant(ctx, itestMerchant, "po_itest_1"); err != nil || mine == nil || mine.StatementKey != "k1" {
		t.Errorf("GetForMerchant = %+v, %v", mine, err)
	}

	// Deux autres virements traités du même mois, un troisième sans commission.
	for _, id := range []string{"po_itest_2", "po_itest_3"} {
		if err := repo.InsertPending(ctx, ref(id, day(1, 21))); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.MarkDone(ctx, "po_itest_2", Done{MerchantID: itestMerchant, StatementKey: "k2", Totals: Line{ScanNOrder: 3000, Commission: 60}}); err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkDone(ctx, "po_itest_3", Done{MerchantID: itestMerchant, StatementKey: "k3"}); err != nil {
		t.Fatal(err)
	}
	if err := repo.SkipInvoicing(ctx, []string{"po_itest_3"}); err != nil {
		t.Fatal(err)
	}

	// Facturation mensuelle : l'établissement est candidat tant que janvier n'est pas facturé.
	before, january := day(2, 1), day(1, 1)
	if c := candidates(t, repo, before, january); !slices.Contains(c, itestMerchant) {
		t.Fatalf("candidats = %v, want %s", c, itestMerchant)
	}
	lines, err := repo.PayoutsToInvoice(ctx, itestMerchant, before)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 || lines[0].PayoutID != "po_itest_1" || lines[1].PayoutID != "po_itest_2" ||
		lines[0].ScanNOrder != 10000 || lines[0].Other != 500 || lines[0].StripeFees != 95 || lines[0].Net != 12345 {
		t.Fatalf("virements à facturer = %+v, want po_itest_1 et po_itest_2 (po_itest_3 écarté)", lines)
	}

	in := NewInvoice{Series: itestSeries, MerchantID: itestMerchant, PeriodMonth: january,
		PayoutIDs: []string{"po_itest_1", "po_itest_2"}, AmountTTC: 120,
		PeriodStart: january, PeriodEnd: before, IssuedAt: time.Date(2099, 2, 3, 12, 0, 0, 0, time.UTC)}
	first, err := repo.IssueInvoice(ctx, in)
	if err != nil || first == nil {
		t.Fatalf("IssueInvoice: %+v, %v", first, err)
	}
	if first.Number != "ITEST-2099-000001" || first.AmountHT != 100 || first.AmountVAT != 20 || first.PayoutCount != 2 {
		t.Errorf("facture = %+v", first)
	}
	if lines, _ := repo.PayoutsToInvoice(ctx, itestMerchant, before); len(lines) != 0 {
		t.Errorf("virements encore à facturer après émission : %+v", lines)
	}
	if got, err := repo.InvoiceLines(ctx, first.ID); err != nil || len(got) != 2 {
		t.Errorf("InvoiceLines = %+v, %v — want les 2 virements", got, err)
	}
	if c := candidates(t, repo, before, january); slices.Contains(c, itestMerchant) {
		t.Errorf("l'établissement ne doit plus être candidat pour janvier : %v", c)
	}

	// Une seconde facture pour le même mois n'est pas émise et ne consomme pas de numéro.
	if err := repo.InsertPending(ctx, ref("po_itest_4", day(1, 28))); err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkDone(ctx, "po_itest_4", Done{MerchantID: itestMerchant, StatementKey: "k4", Totals: Line{Commission: 30}}); err != nil {
		t.Fatal(err)
	}
	dup := in
	dup.PayoutIDs = []string{"po_itest_4"}
	if again, err := repo.IssueInvoice(ctx, dup); err != nil || again != nil {
		t.Fatalf("même mois : %+v, %v — want nil, nil", again, err)
	}

	// Mois suivant, émissions concurrentes : une seule facture, un seul numéro, sans trou.
	february := day(2, 1)
	next := in
	next.PeriodMonth, next.PeriodStart, next.PeriodEnd = february, february, day(3, 1)
	next.PayoutIDs = []string{"po_itest_4"}
	var wg sync.WaitGroup
	results := make([]*Invoice, 5)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			inv, err := repo.IssueInvoice(ctx, next)
			if err != nil {
				t.Errorf("IssueInvoice concurrent: %v", err)
				return
			}
			results[i] = inv
		}(i)
	}
	wg.Wait()
	issued := 0
	for _, inv := range results {
		if inv != nil {
			issued++
			if inv.Number != "ITEST-2099-000002" {
				t.Errorf("numéro = %s, want ITEST-2099-000002", inv.Number)
			}
		}
	}
	if issued != 1 {
		t.Errorf("%d factures émises pour février, want 1", issued)
	}

	// Envoi : une facture n'est visible du back-office qu'une fois envoyée.
	if mine, _ := repo.ListInvoicesForMerchant(ctx, itestMerchant, 10); len(mine) != 0 {
		t.Errorf("factures visibles avant envoi : %+v", mine)
	}
	unsent, err := repo.UnsentInvoices(ctx, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(unsent, func(i Invoice) bool { return i.ID == first.ID }) {
		t.Fatalf("facture %s absente des factures à envoyer", first.Number)
	}
	if err := repo.RecordInvoiceFailure(ctx, first.ID, "mail refusé", false); err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkInvoiceSent(ctx, first.ID, InvoiceSent{Recipient: "a@b.fr", InvoiceKey: "inv1", RecapKey: "rec1"}); err != nil {
		t.Fatal(err)
	}
	mine, err := repo.ListInvoicesForMerchant(ctx, itestMerchant, 10)
	if err != nil || len(mine) != 1 || mine[0].Number != first.Number || !mine[0].HasInvoice || !mine[0].HasRecap || mine[0].Attempts != 1 {
		t.Fatalf("factures envoyées = %+v, %v", mine, err)
	}
	if got, err := repo.GetInvoiceForMerchant(ctx, itestMerchant, first.Number); err != nil || got == nil || got.InvoiceKey != "inv1" {
		t.Errorf("GetInvoiceForMerchant = %+v, %v", got, err)
	}
	if got, err := repo.GetInvoiceForMerchant(ctx, "itest_other", first.Number); err != nil || got != nil {
		t.Errorf("un autre établissement ne doit pas voir la facture : %+v, %v", got, err)
	}
}

func countPending(t *testing.T, repo Repository, payoutID string) int {
	t.Helper()
	pending, err := repo.ListPending(context.Background(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, p := range pending {
		if p.PayoutID == payoutID {
			n++
		}
	}
	return n
}

func candidates(t *testing.T, repo Repository, before, month time.Time) []string {
	t.Helper()
	c, err := repo.InvoiceCandidates(context.Background(), before, month)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
