//go:build postgres_integration

package bookingguarantee

// Parcours de l'empreinte contre une vraie base Postgres (requêtes,
// transitions conditionnelles, verrous), Stripe et la commande de frais
// remplacés par des doublures (docs/reservation-empreinte.md §13). La
// commande de frais elle-même est testée par
// order_life_cycle.TestCreateBookingFeeOrder_Postgres.
//
//	DB_DIALECT=postgres POSTGRES_URL=... go test -tags postgres_integration \
//	  ./internal/modules/bookingguarantee/ -v

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/infrastructure/mailer"
	stripeclient "welloresto-api/internal/infrastructure/stripe"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/modules/bookings"
	"welloresto-api/internal/modules/order_life_cycle"
)

const itestAccount = "acct_itest_guarantee"

// --- Doublures -----------------------------------------------------------------

type fakeStripe struct {
	mu         sync.Mutex
	onCharge   func(p stripeclient.GuaranteeCharge) (stripeclient.GuaranteeChargeResult, error)
	charges    []stripeclient.GuaranteeCharge
	intents    map[string]stripeclient.GuaranteeChargeResult
	setups     map[string]stripeclient.GuaranteeSetupResult
	links      map[string]stripeclient.GuaranteePaymentLinkState
	expireHook func(sessionID string)
	expired    []string
	detached   []string
	refundKeys []string
	seq        int
}

func newFakeStripe() *fakeStripe {
	return &fakeStripe{
		intents: map[string]stripeclient.GuaranteeChargeResult{},
		setups:  map[string]stripeclient.GuaranteeSetupResult{},
		links:   map[string]stripeclient.GuaranteePaymentLinkState{},
	}
}

func (f *fakeStripe) next(prefix string) string {
	f.seq++
	return fmt.Sprintf("%s_itest_%d_%d", prefix, time.Now().UnixNano(), f.seq)
}

func (f *fakeStripe) AccountChargesEnabled(context.Context, string) (bool, error) { return true, nil }
func (f *fakeStripe) CreateGuaranteeCustomer(context.Context, stripeclient.GuaranteeCustomer) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.next("cus"), nil
}
func (f *fakeStripe) CreateGuaranteeSetupSession(context.Context, stripeclient.GuaranteeSetupSession) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.next("cs")
	f.setups[id] = stripeclient.GuaranteeSetupResult{SessionStatus: "open"}
	return id, id + "_secret", nil
}
func (f *fakeStripe) GetGuaranteeSetupSession(_ context.Context, _, id string) (stripeclient.GuaranteeSetupResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.setups[id], nil
}
func (f *fakeStripe) ExpireCheckoutSession(_ context.Context, _, id string) error {
	f.mu.Lock()
	f.expired = append(f.expired, id)
	if st, ok := f.setups[id]; ok && st.SessionStatus == "open" {
		st.SessionStatus = "expired"
		f.setups[id] = st
	}
	if st, ok := f.links[id]; ok && st.SessionStatus == "open" {
		st.SessionStatus = "expired"
		f.links[id] = st
	}
	hook := f.expireHook
	f.mu.Unlock()
	if hook != nil {
		hook(id)
	}
	return nil
}
func (f *fakeStripe) ChargeGuarantee(_ context.Context, p stripeclient.GuaranteeCharge) (stripeclient.GuaranteeChargeResult, error) {
	f.mu.Lock()
	f.charges = append(f.charges, p)
	on := f.onCharge
	f.mu.Unlock()
	res, err := on(p)
	if err == nil && res.PaymentIntentID != "" {
		f.mu.Lock()
		f.intents[res.PaymentIntentID] = res
		f.mu.Unlock()
	}
	return res, err
}
func (f *fakeStripe) GetGuaranteePaymentIntent(_ context.Context, _, id string) (stripeclient.GuaranteeChargeResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.intents[id], nil
}
func (f *fakeStripe) CreateGuaranteePaymentLink(context.Context, stripeclient.GuaranteePaymentLink) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.next("cs_link")
	url := "https://checkout.stripe.com/c/pay/" + id
	f.links[id] = stripeclient.GuaranteePaymentLinkState{SessionStatus: "open", URL: url}
	return id, url, nil
}
func (f *fakeStripe) GetGuaranteePaymentLink(_ context.Context, _, id string) (stripeclient.GuaranteePaymentLinkState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.links[id], nil
}
func (f *fakeStripe) DetachGuaranteeCard(_ context.Context, _, pm string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.detached = append(f.detached, pm)
	return nil
}
func (f *fakeStripe) RefundGuaranteeCharge(_ context.Context, _, _ string, _ int64, key string, _ map[string]string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refundKeys = append(f.refundKeys, key)
	return "re_" + key, nil
}
func (f *fakeStripe) PaymentFees(string, string) (int64, int64, int64, error) { return 0, 25, 25, nil }

func (f *fakeStripe) succeedWith(pi string) func(stripeclient.GuaranteeCharge) (stripeclient.GuaranteeChargeResult, error) {
	return func(stripeclient.GuaranteeCharge) (stripeclient.GuaranteeChargeResult, error) {
		return stripeclient.GuaranteeChargeResult{PaymentIntentID: pi, Status: stripeclient.GuaranteeChargeSucceeded}, nil
	}
}

type feeRefund struct {
	orderID string
	amount  int64
	ref     string
}

type fakeFeeOrders struct {
	mu      sync.Mutex
	byPI    map[string]string
	created int
	refunds []feeRefund
	journal int
	seq     int
}

func (f *fakeFeeOrders) CreateBookingFeeOrder(_ context.Context, in order_life_cycle.BookingFeeOrderInput) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, ok := f.byPI[in.PaymentIntentID]; ok {
		return id, false, nil
	}
	f.seq++
	id := strconv.Itoa(900000 + f.seq)
	f.byPI[in.PaymentIntentID] = id
	f.created++
	return id, true, nil
}
func (f *fakeFeeOrders) RefundBookingFeeOrder(_ context.Context, _, orderID string, amount int64, ref, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refunds = append(f.refunds, feeRefund{orderID, amount, ref})
	return nil
}
func (f *fakeFeeOrders) BookingFeeReceiptPDF(context.Context, string, string, string, string) (*order_life_cycle.BookingFeeReceipt, error) {
	return &order_life_cycle.BookingFeeReceipt{PDF: []byte("%PDF-itest"), FileName: "ticket.pdf", ReceiptNumber: "T-ITEST"}, nil
}
func (f *fakeFeeOrders) JournalBookingFeeReceipt(context.Context, string, string, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.journal++
	return nil
}

type fakeMailer struct {
	mu      sync.Mutex
	charged []mailer.BookingGuaranteeChargedData
	links   []mailer.BookingGuaranteePaymentLinkData
	notices []mailer.BookingGuaranteeAutoChargeNoticeData
	failed  []string // destinataires des alertes « prélèvement refusé »
}

func (m *fakeMailer) SendBookingGuaranteeAutoChargeNotice(_ string, d mailer.BookingGuaranteeAutoChargeNoticeData) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notices = append(m.notices, d)
	return "msg-notice", nil
}
func (m *fakeMailer) SendBookingGuaranteeAutoChargeFailed(to string, _ mailer.BookingGuaranteeAutoChargeFailedData) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failed = append(m.failed, to)
	return "msg-failed", nil
}

func (m *fakeMailer) SendBookingGuaranteeCharged(_ string, d mailer.BookingGuaranteeChargedData, a mailer.Attachment) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(a.Content) == 0 {
		return "", errors.New("pièce jointe vide")
	}
	m.charged = append(m.charged, d)
	return "msg-charged", nil
}
func (m *fakeMailer) SendBookingGuaranteePaymentLink(_ string, d mailer.BookingGuaranteePaymentLinkData) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.links = append(m.links, d)
	return "msg-link", nil
}

// fakeBookings applique les changements de statut en base, comme le module
// des réservations, et compte les notifications.
type fakeBookings struct {
	db           *sql.DB
	mu           sync.Mutex
	resolved     []bookings.GuaranteeConfirmation
	changed      int
	chargeFailed int
}

func (b *fakeBookings) ResolveAwaitingGuarantee(ctx context.Context, merchantID, bookingID string) (string, bool, error) {
	res, err := b.db.ExecContext(ctx, `UPDATE bookings SET status = 'confirmed' WHERE booking_id = $1::int AND merchant_id = $2 AND status = 'awaiting_guarantee'`, bookingID, merchantID)
	if err != nil {
		return "", false, err
	}
	n, _ := res.RowsAffected()
	return "confirmed", n == 1, nil
}
func (b *fakeBookings) CancelAbandonedGuarantee(ctx context.Context, merchantID, bookingID string) (bool, error) {
	res, err := b.db.ExecContext(ctx, `UPDATE bookings SET status = 'cancelled' WHERE booking_id = $1::int AND merchant_id = $2 AND status = 'awaiting_guarantee'`, bookingID, merchantID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}
func (b *fakeBookings) NotifyGuaranteeResolved(_ context.Context, _, _ string, g bookings.GuaranteeConfirmation) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.resolved = append(b.resolved, g)
}
func (b *fakeBookings) NotifyBookingChanged(string, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.changed++
}
func (b *fakeBookings) NotifyGuaranteeChargeFailed(string, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.chargeFailed++
}

// --- Environnement -------------------------------------------------------------

type itestEnv struct {
	t          *testing.T
	db         *sql.DB
	ctx        context.Context
	merchantID string
	customerID string
	svc        *Service
	stripe     *fakeStripe
	orders     *fakeFeeOrders
	mail       *fakeMailer
	books      *fakeBookings
	seq        int
}

func newItestEnv(t *testing.T) *itestEnv {
	t.Helper()
	db := pgtest.Open(t)
	ctx := context.Background()
	var ok bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('booking_guarantees') IS NOT NULL`).Scan(&ok); err != nil || !ok {
		t.Skip("table booking_guarantees absente (migration 239)")
	}
	const siret = "itest-bkg-guar"
	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM booking_guarantee_attempts WHERE guarantee_id IN (SELECT id FROM booking_guarantees WHERE merchant_id IN (SELECT id::text FROM merchant WHERE siret = $1))`,
			`DELETE FROM booking_guarantees WHERE merchant_id IN (SELECT id::text FROM merchant WHERE siret = $1)`,
			`DELETE FROM booking_events WHERE merchant_id IN (SELECT id::text FROM merchant WHERE siret = $1)`,
			`DELETE FROM bookings WHERE merchant_id IN (SELECT id::text FROM merchant WHERE siret = $1)`,
			`DELETE FROM customer WHERE merchant_id IN (SELECT id::text FROM merchant WHERE siret = $1)`,
			`DELETE FROM bookings_settings WHERE merchant_id IN (SELECT id::text FROM merchant WHERE siret = $1)`,
			`DELETE FROM diagnostic_events WHERE merchant_id IN (SELECT id::text FROM merchant WHERE siret = $1)`,
			`DELETE FROM merchant WHERE siret = $1`,
		} {
			if _, err := db.ExecContext(ctx, q, siret); err != nil {
				t.Logf("nettoyage : %v", err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	e := &itestEnv{t: t, db: db, ctx: ctx}
	var mid int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
		VALUES ('ITest Empreinte', 'a', '1', 's', '75001', 'Paris', $1, 'https://x', '06', $2, 'Europe/Paris')
		RETURNING id`, siret, "mtok-"+siret).Scan(&mid); err != nil {
		t.Fatalf("seed merchant: %v", err)
	}
	e.merchantID = strconv.FormatInt(mid, 10)
	e.exec(`INSERT INTO bookings_settings (merchant_id, code, guarantee_enabled, guarantee_amount_per_person_cents) VALUES ($1, 'itest-empreinte', true, 2000)`, e.merchantID)
	if err := db.QueryRowContext(ctx, `
		INSERT INTO customer (merchant_id, customer_name, customer_tel, customer_email, customer_brand)
		VALUES ($1, 'Camille ITest', '+33612345678', 'camille.itest@example.com', 'WELLO_RESTO') RETURNING customer_id::text`,
		e.merchantID).Scan(&e.customerID); err != nil {
		t.Fatalf("seed customer: %v", err)
	}

	e.stripe = newFakeStripe()
	e.orders = &fakeFeeOrders{byPI: map[string]string{}}
	e.mail = &fakeMailer{}
	e.books = &fakeBookings{db: db}
	e.svc = NewService(db, NewRepository(db), e.stripe, bookingevents.NewRepository(db), nil)
	e.svc.SetBookings(e.books)
	e.svc.SetFeeOrders(e.orders)
	e.svc.SetMessaging(e.mail, nil)
	return e
}

func (e *itestEnv) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.db.ExecContext(e.ctx, q, args...); err != nil {
		e.t.Fatalf("%s: %v", q, err)
	}
}

func (e *itestEnv) count(q string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.db.QueryRowContext(e.ctx, q, args...).Scan(&n); err != nil {
		e.t.Fatalf("%s: %v", q, err)
	}
	return n
}

// newBooking crée une réservation de 2 couverts (hier soir par défaut) et son
// empreinte au statut donné ; les statuts après l'enregistrement de la carte
// portent une carte de test.
func (e *itestEnv) newBooking(bookingStatus, guaranteeStatus string, start time.Time) (bookingID string, g *Guarantee) {
	e.t.Helper()
	e.seq++
	if err := e.db.QueryRowContext(e.ctx, `
		INSERT INTO bookings (booking_number, merchant_id, party_size, customer_id, booking_date_from, booking_date_to,
		                      booking_duration, created_by, status, source)
		VALUES ($1, $2, 2, $3::int, $4, $5, 90, 'itest', $6, 'online') RETURNING booking_id::text`,
		fmt.Sprintf("IT%04d", e.seq), e.merchantID, e.customerID, start, start.Add(90*time.Minute), bookingStatus).Scan(&bookingID); err != nil {
		e.t.Fatalf("seed booking: %v", err)
	}
	repo := e.svc.repo
	id, err := repo.InsertAwaiting(e.ctx, Guarantee{
		BookingID: bookingID, MerchantID: e.merchantID, AmountPerPersonCents: 2000, PartySize: 2,
		FreeCancellationHours: 24, PolicyText: PolicyText(2000, 24, 2, false), StripeAccountID: itestAccount,
		ChargeDeadline: start.Add(GuaranteeChargeWindow),
	})
	if err != nil {
		e.t.Fatalf("seed guarantee: %v", err)
	}
	if guaranteeStatus != StatusAwaiting {
		e.exec(`UPDATE booking_guarantees SET status = $1, stripe_customer_id = 'cus_itest', payment_method_id = $2,
			card_brand = 'visa', card_last4 = '4242' WHERE id = $3`, guaranteeStatus, "pm_itest_"+bookingID, id)
	}
	if g, err = repo.ByID(e.ctx, id); err != nil || g == nil {
		e.t.Fatalf("read guarantee: %v", err)
	}
	return bookingID, g
}

func (e *itestEnv) guarantee(bookingID string) *Guarantee {
	e.t.Helper()
	g, err := e.svc.repo.ByBooking(e.ctx, e.merchantID, bookingID)
	if err != nil || g == nil {
		e.t.Fatalf("guarantee %s: %v", bookingID, err)
	}
	return g
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var ge *Error
	if !errors.As(err, &ge) || ge.Code != code {
		t.Fatalf("erreur = %v, want %s", err, code)
	}
}

// --- Tests -----------------------------------------------------------------------

// Prélèvement réussi : commande de frais, e-mail avec ticket ; le webhook du
// même PaymentIntent n'ajoute rien (§13 : finalisé deux fois → une commande).
func TestGuaranteeChargeSucceeded_Postgres(t *testing.T) {
	e := newItestEnv(t)
	bookingID, _ := e.newBooking("no_show", StatusActive, time.Now().Add(-20*time.Hour))
	pi := "pi_itest_ok_" + bookingID
	e.stripe.onCharge = e.stripe.succeedWith(pi)

	res, err := e.svc.Charge(e.ctx, ChargeInput{MerchantID: e.merchantID, BookingID: bookingID, Source: "backoffice", ActorUserID: "42"})
	if err != nil || res.Status != StatusCharged || res.FeeOrderID == "" {
		t.Fatalf("Charge = %+v, %v", res, err)
	}
	g := e.guarantee(bookingID)
	if g.Status != StatusCharged || g.ChargedAmountCents == nil || *g.ChargedAmountCents != 4000 || g.FeeOrderID != res.FeeOrderID {
		t.Fatalf("empreinte %+v", g)
	}
	if n := e.count(`SELECT COUNT(*) FROM booking_guarantee_attempts WHERE guarantee_id = $1 AND status = 'succeeded'
		AND payment_intent_id = $2 AND fee_order_id = $3::int AND actor_source = 'backoffice' AND fee_label = 'Frais de non-présentation'`,
		g.ID, pi, res.FeeOrderID); n != 1 {
		t.Fatalf("%d tentative(s) réussie(s), want 1", n)
	}
	p := e.stripe.charges[0]
	if p.IdempotencyKey != "bkg-guarantee-"+bookingID+"-1" || p.AmountCents != 4000 || p.Metadata["attempt_id"] == "" || p.Metadata["channel"] != stripeclient.BookingGuaranteeChannel {
		t.Fatalf("paramètres Stripe %+v", p)
	}

	// Webhook du même PaymentIntent : rien de plus.
	if err := e.svc.HandlePaymentIntent(e.ctx, itestAccount, pi, p.Metadata); err != nil {
		t.Fatalf("webhook: %v", err)
	}
	if e.orders.created != 1 || len(e.mail.charged) != 1 || e.orders.journal != 1 {
		t.Fatalf("commandes %d, e-mails %d, journal %d ; want 1, 1, 1", e.orders.created, len(e.mail.charged), e.orders.journal)
	}
	m := e.mail.charged[0]
	if m.Amount != mailer.FormatEuros(4000) || m.Card != "Visa •••• 4242" || m.ReceiptNumber != "T-ITEST" || m.FeeLabel != "Frais de non-présentation" {
		t.Fatalf("e-mail %+v", m)
	}
	if _, err := e.svc.Charge(e.ctx, ChargeInput{MerchantID: e.merchantID, BookingID: bookingID, AmountCents: 1000}); err == nil {
		t.Fatal("second prélèvement accepté")
	} else {
		wantCode(t, err, "guarantee_already_charged")
	}
	if n := e.count(`SELECT COUNT(*) FROM booking_events WHERE booking_id = $1::int AND event_type IN ('guarantee_charge_attempted', 'guarantee_charged')`, bookingID); n != 2 {
		t.Fatalf("%d événement(s), want 2", n)
	}
	d, err := e.svc.Detail(e.ctx, e.merchantID, bookingID)
	if err != nil || !d.CanRefund || d.CanCharge || d.RefundableCents != 4000 || len(d.Attempts) != 1 || len(d.History) < 2 {
		t.Fatalf("fiche %+v, %v", d, err)
	}
}

// Annulation tardive vue de la caisse (§7.5) : la fiche dit si annuler
// maintenant serait tardif (carte enregistrée, délai gratuit de 24 h dépassé).
func TestGuaranteeCancelWouldBeLate_Postgres(t *testing.T) {
	e := newItestEnv(t)
	cases := []struct {
		name            string
		bookingStatus   string
		guaranteeStatus string
		start           time.Time
		want            bool
	}{
		{"dans le délai gratuit", "confirmed", StatusActive, time.Now().Add(72 * time.Hour), false},
		{"délai gratuit dépassé", "confirmed", StatusActive, time.Now().Add(5 * time.Hour), true},
		{"en attente d'acceptation", "pending", StatusActive, time.Now().Add(5 * time.Hour), true},
		{"carte libérée", "confirmed", StatusReleased, time.Now().Add(5 * time.Hour), false},
		{"déjà absent", "no_show", StatusActive, time.Now().Add(-1 * time.Hour), false},
	}
	for _, c := range cases {
		bookingID, _ := e.newBooking(c.bookingStatus, c.guaranteeStatus, c.start)
		d, err := e.svc.Detail(e.ctx, e.merchantID, bookingID)
		if err != nil || d.CancelWouldBeLate != c.want {
			t.Fatalf("%s : cancel_would_be_late = %v (%v), want %v", c.name, d != nil && d.CancelWouldBeLate, err, c.want)
		}
	}
}

// Refus, validation demandée, trois tentatives au plus, conditions (§7.2).
func TestGuaranteeChargeRefusals_Postgres(t *testing.T) {
	e := newItestEnv(t)
	start := time.Now().Add(-20 * time.Hour)
	bookingID, _ := e.newBooking("no_show", StatusActive, start)

	e.stripe.onCharge = func(stripeclient.GuaranteeCharge) (stripeclient.GuaranteeChargeResult, error) {
		return stripeclient.GuaranteeChargeResult{Status: stripeclient.GuaranteeChargeFailed, DeclineCode: "insufficient_funds", Message: "Your card has insufficient funds."}, nil
	}
	// Les frais sont toujours ceux prévus (§19) : ni plus, ni moins.
	for _, amount := range []int{4001, 3000} {
		if _, err := e.svc.Charge(e.ctx, ChargeInput{MerchantID: e.merchantID, BookingID: bookingID, AmountCents: amount}); err == nil {
			t.Fatalf("montant %d accepté", amount)
		} else {
			wantCode(t, err, "guarantee_amount_fixed")
		}
	}
	if n := e.count(`SELECT COUNT(*) FROM booking_guarantee_attempts a JOIN booking_guarantees g ON g.id = a.guarantee_id WHERE g.booking_id = $1::int`, bookingID); n != 0 {
		t.Fatalf("%d tentative(s) après un montant refusé, want 0", n)
	}
	res, err := e.svc.Charge(e.ctx, ChargeInput{MerchantID: e.merchantID, BookingID: bookingID, AmountCents: 4000})
	if err != nil || res.Status != StatusChargeFailed || res.Message != "Fonds insuffisants sur la carte du client." {
		t.Fatalf("refus = %+v, %v", res, err)
	}
	if g := e.guarantee(bookingID); g.Status != StatusChargeFailed {
		t.Fatalf("statut %s, want charge_failed", g.Status)
	}

	e.stripe.onCharge = func(stripeclient.GuaranteeCharge) (stripeclient.GuaranteeChargeResult, error) {
		return stripeclient.GuaranteeChargeResult{Status: stripeclient.GuaranteeChargeRequiresAction, DeclineCode: "authentication_required"}, nil
	}
	if res, err = e.svc.Charge(e.ctx, ChargeInput{MerchantID: e.merchantID, BookingID: bookingID, AmountCents: 4000}); err != nil || res.Status != StatusRequiresAction {
		t.Fatalf("validation = %+v, %v", res, err)
	}
	_, err = e.svc.Charge(e.ctx, ChargeInput{MerchantID: e.merchantID, BookingID: bookingID, AmountCents: 4000})
	wantCode(t, err, "guarantee_requires_action")
	d, _ := e.svc.Detail(e.ctx, e.merchantID, bookingID)
	if d.CanCharge || !d.CanSendLink || !d.CanRelease {
		t.Fatalf("actions %+v", d)
	}

	// Troisième tentative, puis plus aucune.
	e.exec(`UPDATE booking_guarantees SET status = 'charge_failed' WHERE booking_id = $1::int`, bookingID)
	e.stripe.onCharge = func(stripeclient.GuaranteeCharge) (stripeclient.GuaranteeChargeResult, error) {
		return stripeclient.GuaranteeChargeResult{Status: stripeclient.GuaranteeChargeFailed, DeclineCode: "card_declined"}, nil
	}
	if _, err := e.svc.Charge(e.ctx, ChargeInput{MerchantID: e.merchantID, BookingID: bookingID, AmountCents: 4000}); err != nil {
		t.Fatalf("troisième tentative : %v", err)
	}
	_, err = e.svc.Charge(e.ctx, ChargeInput{MerchantID: e.merchantID, BookingID: bookingID, AmountCents: 4000})
	wantCode(t, err, "guarantee_too_many_attempts")

	// Réservation venue à l'heure : pas de frais.
	other, _ := e.newBooking("confirmed", StatusActive, start)
	_, err = e.svc.Charge(e.ctx, ChargeInput{MerchantID: e.merchantID, BookingID: other})
	wantCode(t, err, "guarantee_booking_not_chargeable")

	// Échéance passée.
	late, _ := e.newBooking("no_show", StatusActive, time.Now().Add(-8*24*time.Hour))
	_, err = e.svc.Charge(e.ctx, ChargeInput{MerchantID: e.merchantID, BookingID: late})
	wantCode(t, err, "guarantee_deadline_passed")

	// Annulation tardive : libellé dédié.
	lateCancel, _ := e.newBooking("cancelled", StatusActive, start)
	e.exec(`UPDATE bookings SET late_cancellation = true WHERE booking_id = $1::int`, lateCancel)
	e.stripe.onCharge = e.stripe.succeedWith("pi_itest_late_" + lateCancel)
	if res, err := e.svc.Charge(e.ctx, ChargeInput{MerchantID: e.merchantID, BookingID: lateCancel}); err != nil || res.Status != StatusCharged {
		t.Fatalf("annulation tardive = %+v, %v", res, err)
	}
	if n := e.count(`SELECT COUNT(*) FROM booking_guarantee_attempts a JOIN booking_guarantees g ON g.id = a.guarantee_id
		WHERE g.booking_id = $1::int AND a.fee_label = 'Frais d''annulation tardive'`, lateCancel); n != 1 {
		t.Fatal("libellé « Frais d'annulation tardive » absent")
	}
}

// Issue inconnue : la tâche de rattrapage renvoie la même demande avec la
// même clé (§9.2).
func TestGuaranteeChargeUnknownOutcome_Postgres(t *testing.T) {
	e := newItestEnv(t)
	bookingID, _ := e.newBooking("no_show", StatusActive, time.Now().Add(-20*time.Hour))
	e.stripe.onCharge = func(stripeclient.GuaranteeCharge) (stripeclient.GuaranteeChargeResult, error) {
		return stripeclient.GuaranteeChargeResult{}, errors.New("timeout")
	}
	res, err := e.svc.Charge(e.ctx, ChargeInput{MerchantID: e.merchantID, BookingID: bookingID})
	if err != nil || res.Status != StatusChargePending {
		t.Fatalf("Charge = %+v, %v", res, err)
	}
	d, _ := e.svc.Detail(e.ctx, e.merchantID, bookingID)
	if d.CanCharge || d.CanRelease || d.CanSendLink {
		t.Fatalf("actions ouvertes pendant le prélèvement : %+v", d)
	}
	_, err = e.svc.Release(e.ctx, ReleaseInput{MerchantID: e.merchantID, BookingID: bookingID})
	wantCode(t, err, "guarantee_charge_in_progress")

	e.stripe.onCharge = e.stripe.succeedWith("pi_itest_replay_" + bookingID)
	e.svc.now = func() time.Time { return time.Now().Add(11 * time.Minute) }
	e.svc.Reconcile(e.ctx)
	if g := e.guarantee(bookingID); g.Status != StatusCharged {
		t.Fatalf("statut après rattrapage %s, want charged", g.Status)
	}
	if len(e.stripe.charges) != 2 || e.stripe.charges[0].IdempotencyKey != e.stripe.charges[1].IdempotencyKey ||
		e.stripe.charges[0].Description != e.stripe.charges[1].Description || e.stripe.charges[0].AmountCents != e.stripe.charges[1].AmountCents {
		t.Fatalf("demande rejouée différente : %+v", e.stripe.charges)
	}
	if e.orders.created != 1 || len(e.mail.charged) != 1 {
		t.Fatalf("commandes %d, e-mails %d ; want 1, 1", e.orders.created, len(e.mail.charged))
	}
}

// Lien de paiement après une validation demandée, payé par le client
// (webhook de la session).
func TestGuaranteePaymentLink_Postgres(t *testing.T) {
	e := newItestEnv(t)
	bookingID, g := e.newBooking("no_show", StatusRequiresAction, time.Now().Add(-20*time.Hour))
	_, err := e.svc.SendPaymentLink(e.ctx, PaymentLinkInput{MerchantID: e.merchantID, BookingID: bookingID, AmountCents: 2500, Channel: "fax"})
	wantCode(t, err, "guarantee_channel_invalid")
	// Plus de SMS (2026-12-13) : refusé.
	_, err = e.svc.SendPaymentLink(e.ctx, PaymentLinkInput{MerchantID: e.merchantID, BookingID: bookingID, AmountCents: 2500, Channel: "sms"})
	wantCode(t, err, "guarantee_channel_invalid")

	res, err := e.svc.SendPaymentLink(e.ctx, PaymentLinkInput{MerchantID: e.merchantID, BookingID: bookingID, Channel: ChannelEmail, ActorUserID: "42"})
	if err != nil || res.Status != "sent" {
		t.Fatalf("lien = %+v, %v", res, err)
	}
	if len(e.mail.links) != 1 || e.mail.links[0].Amount != mailer.FormatEuros(4000) || e.mail.links[0].PaymentURL == "" {
		t.Fatalf("e-mail du lien %+v", e.mail.links)
	}
	var attemptID int64
	var sessionID string
	if err := e.db.QueryRowContext(e.ctx, `SELECT id, checkout_session_id FROM booking_guarantee_attempts
		WHERE guarantee_id = $1 AND kind = 'payment_link' AND status = 'pending'`, g.ID).Scan(&attemptID, &sessionID); err != nil {
		t.Fatalf("tentative du lien : %v", err)
	}
	if _, err := e.svc.SendPaymentLink(e.ctx, PaymentLinkInput{MerchantID: e.merchantID, BookingID: bookingID, Channel: ChannelEmail}); err == nil {
		t.Fatal("second lien accepté pendant le premier")
	}

	md := map[string]string{"channel": stripeclient.BookingGuaranteeChannel, "guarantee_id": strconv.FormatInt(g.ID, 10), "attempt_id": strconv.FormatInt(attemptID, 10)}
	// Compte différent : ignoré.
	pi := "pi_itest_link_" + bookingID
	e.stripe.links[sessionID] = stripeclient.GuaranteePaymentLinkState{SessionStatus: "complete", Paid: true, PaymentIntentID: pi}
	if err := e.svc.HandleCheckoutSession(e.ctx, "acct_other", "checkout.session.completed", sessionID, "payment", md); err != nil {
		t.Fatal(err)
	}
	if e.guarantee(bookingID).Status != StatusRequiresAction {
		t.Fatal("événement d'un autre compte appliqué")
	}
	if err := e.svc.HandleCheckoutSession(e.ctx, itestAccount, "checkout.session.completed", sessionID, "payment", md); err != nil {
		t.Fatal(err)
	}
	got := e.guarantee(bookingID)
	if got.Status != StatusCharged || *got.ChargedAmountCents != 4000 || got.FeeOrderID == "" {
		t.Fatalf("empreinte après paiement %+v", got)
	}
	// Webhook du PaymentIntent du lien : rien de plus.
	e.stripe.intents[pi] = stripeclient.GuaranteeChargeResult{PaymentIntentID: pi, Status: stripeclient.GuaranteeChargeSucceeded}
	if err := e.svc.HandlePaymentIntent(e.ctx, itestAccount, pi, md); err != nil {
		t.Fatal(err)
	}
	if e.orders.created != 1 || len(e.mail.charged) != 1 {
		t.Fatalf("commandes %d, e-mails %d ; want 1, 1", e.orders.created, len(e.mail.charged))
	}
}

// Page de la réservation pendant un lien de paiement : frais dus affichés,
// bouton vers la page de paiement Stripe (§17.4 ; le lien part par e-mail).
func TestGuaranteePaymentPage_Postgres(t *testing.T) {
	e := newItestEnv(t)
	bookingID, g := e.newBooking("no_show", StatusChargeFailed, time.Now().Add(-20*time.Hour))
	if _, err := e.svc.PaymentURL(e.ctx, e.merchantID, bookingID); err == nil {
		t.Fatal("adresse de paiement sans lien envoyé")
	}
	if _, err := e.svc.SendPaymentLink(e.ctx, PaymentLinkInput{MerchantID: e.merchantID, BookingID: bookingID, AmountCents: 4000}); err != nil {
		t.Fatal(err)
	}
	if len(e.mail.links) != 1 {
		t.Fatalf("e-mails du lien %d, want 1", len(e.mail.links))
	}
	v := e.svc.PublicView(e.ctx, e.merchantID, bookingID)
	if v == nil || v.PaymentDue == nil || v.PaymentDue.AmountCents != 4000 || v.PaymentDue.FeeLabel == "" {
		t.Fatalf("vue publique %+v", v)
	}
	url, err := e.svc.PaymentURL(e.ctx, e.merchantID, bookingID)
	if err != nil || !strings.HasPrefix(url, "https://checkout.stripe.com/") {
		t.Fatalf("adresse de paiement %q, %v", url, err)
	}

	// Payé, webhook pas encore reçu : enregistré à la lecture.
	var sessionID string
	if err := e.db.QueryRowContext(e.ctx, `SELECT checkout_session_id FROM booking_guarantee_attempts
		WHERE guarantee_id = $1 AND kind = 'payment_link' AND status = 'pending'`, g.ID).Scan(&sessionID); err != nil {
		t.Fatal(err)
	}
	e.stripe.links[sessionID] = stripeclient.GuaranteePaymentLinkState{SessionStatus: "complete", Paid: true, PaymentIntentID: "pi_itest_page_" + bookingID}
	_, err = e.svc.PaymentURL(e.ctx, e.merchantID, bookingID)
	wantCode(t, err, "guarantee_already_paid")
	if g := e.guarantee(bookingID); g.Status != StatusCharged {
		t.Fatalf("empreinte %s, want charged", g.Status)
	}
	if v := e.svc.PublicView(e.ctx, e.merchantID, bookingID); v != nil && v.PaymentDue != nil {
		t.Fatalf("frais encore dus après paiement : %+v", v.PaymentDue)
	}

	// Lien expiré chez Stripe : fermé, plus rien à régler.
	other, og := e.newBooking("no_show", StatusChargeFailed, time.Now().Add(-20*time.Hour))
	if _, err := e.svc.SendPaymentLink(e.ctx, PaymentLinkInput{MerchantID: e.merchantID, BookingID: other, Channel: ChannelEmail}); err != nil {
		t.Fatal(err)
	}
	if err := e.db.QueryRowContext(e.ctx, `SELECT checkout_session_id FROM booking_guarantee_attempts
		WHERE guarantee_id = $1 AND kind = 'payment_link' AND status = 'pending'`, og.ID).Scan(&sessionID); err != nil {
		t.Fatal(err)
	}
	e.stripe.links[sessionID] = stripeclient.GuaranteePaymentLinkState{SessionStatus: "expired"}
	_, err = e.svc.PaymentURL(e.ctx, e.merchantID, other)
	wantCode(t, err, "guarantee_no_payment_due")
	if n := e.count(`SELECT count(*) FROM booking_guarantee_attempts WHERE guarantee_id = $1 AND status = 'canceled'`, og.ID); n != 1 {
		t.Fatalf("tentatives annulées %d, want 1", n)
	}
}

// Libérations : personnel, réservation venue, échéance, lien payé pendant la
// libération (§7.4, §9.1).
func TestGuaranteeRelease_Postgres(t *testing.T) {
	e := newItestEnv(t)
	start := time.Now().Add(-20 * time.Hour)

	staff, _ := e.newBooking("confirmed", StatusActive, start)
	d, err := e.svc.Release(e.ctx, ReleaseInput{MerchantID: e.merchantID, BookingID: staff, Reason: "client venu", ActorUserID: "42"})
	if err != nil || d.Guarantee.Status != StatusReleased || d.Guarantee.ReleasedReason != ReleasedStaff {
		t.Fatalf("libération = %+v, %v", d, err)
	}
	if len(e.stripe.detached) != 1 {
		t.Fatalf("cartes détachées %v", e.stripe.detached)
	}
	_, err = e.svc.Release(e.ctx, ReleaseInput{MerchantID: e.merchantID, BookingID: staff})
	wantCode(t, err, "guarantee_not_releasable")

	came, _ := e.newBooking("completed", StatusActive, start)
	e.svc.SyncBooking(e.ctx, e.merchantID, came, SourcePOS, "")
	if g := e.guarantee(came); g.Status != StatusReleased || g.ReleasedReason != ReleasedCompleted {
		t.Fatalf("réservation venue : %s / %s", g.Status, g.ReleasedReason)
	}

	expired, _ := e.newBooking("no_show", StatusActive, time.Now().Add(-8*24*time.Hour))
	e.svc.ExpireDaily(e.ctx)
	if g := e.guarantee(expired); g.Status != StatusExpired {
		t.Fatalf("échéance passée : %s, want expired", g.Status)
	}
	if n := e.count(`SELECT COUNT(*) FROM booking_events WHERE booking_id = $1::int AND event_type = 'guarantee_expired'`, expired); n != 1 {
		t.Fatalf("%d événement(s) guarantee_expired", n)
	}

	// Lien payé au moment où le personnel libère la carte : l'argent est
	// enregistré, la carte n'est pas libérée.
	paid, g := e.newBooking("no_show", StatusRequiresAction, start)
	if _, err := e.svc.SendPaymentLink(e.ctx, PaymentLinkInput{MerchantID: e.merchantID, BookingID: paid, Channel: ChannelEmail}); err != nil {
		t.Fatal(err)
	}
	var sessionID string
	if err := e.db.QueryRowContext(e.ctx, `SELECT checkout_session_id FROM booking_guarantee_attempts WHERE guarantee_id = $1`, g.ID).Scan(&sessionID); err != nil {
		t.Fatal(err)
	}
	e.stripe.expireHook = func(id string) {
		if id == sessionID {
			e.stripe.mu.Lock()
			e.stripe.links[id] = stripeclient.GuaranteePaymentLinkState{SessionStatus: "complete", Paid: true, PaymentIntentID: "pi_itest_race_" + paid}
			e.stripe.mu.Unlock()
		}
	}
	_, err = e.svc.Release(e.ctx, ReleaseInput{MerchantID: e.merchantID, BookingID: paid})
	wantCode(t, err, "guarantee_already_charged")
	if got := e.guarantee(paid); got.Status != StatusCharged || got.FeeOrderID == "" {
		t.Fatalf("lien payé : %+v", got)
	}
}

// Remboursements partiels puis total, litiges (§6.3, §6.4).
func TestGuaranteeRefundsAndDisputes_Postgres(t *testing.T) {
	e := newItestEnv(t)
	start := time.Now().Add(-20 * time.Hour)
	bookingID, _ := e.newBooking("no_show", StatusActive, start)
	pi := "pi_itest_refund_" + bookingID
	e.stripe.onCharge = e.stripe.succeedWith(pi)
	charged, err := e.svc.Charge(e.ctx, ChargeInput{MerchantID: e.merchantID, BookingID: bookingID})
	if err != nil || charged.Status != StatusCharged {
		t.Fatalf("Charge = %+v, %v", charged, err)
	}

	if _, err := e.svc.Refund(e.ctx, RefundInput{MerchantID: e.merchantID, BookingID: bookingID, AmountCents: 4001}); err == nil {
		t.Fatal("remboursement au-delà du prélèvement accepté")
	}
	r, err := e.svc.Refund(e.ctx, RefundInput{MerchantID: e.merchantID, BookingID: bookingID, AmountCents: 1000, Reason: "geste"})
	if err != nil || r.Status != "refund_pending" || e.stripe.refundKeys[0] != "bkg-guarantee-refund-"+bookingID+"-0-1000" {
		t.Fatalf("Refund = %+v, %v, clés %v", r, err, e.stripe.refundKeys)
	}
	for i := 0; i < 2; i++ { // webhook reçu deux fois
		if err := e.svc.HandleChargeRefunded(e.ctx, itestAccount, pi, 1000, "re_1"); err != nil {
			t.Fatal(err)
		}
	}
	if len(e.orders.refunds) != 1 || e.orders.refunds[0].amount != 1000 || e.orders.refunds[0].orderID != charged.FeeOrderID {
		t.Fatalf("avoirs %+v", e.orders.refunds)
	}
	if g := e.guarantee(bookingID); g.Status != StatusCharged || g.RefundedAmountCents != 1000 {
		t.Fatalf("après remboursement partiel : %s %d", g.Status, g.RefundedAmountCents)
	}
	if err := e.svc.HandleChargeRefunded(e.ctx, itestAccount, pi, 4000, "re_2"); err != nil {
		t.Fatal(err)
	}
	if len(e.orders.refunds) != 2 || e.orders.refunds[1].amount != 3000 {
		t.Fatalf("avoirs %+v", e.orders.refunds)
	}
	if g := e.guarantee(bookingID); g.Status != StatusRefunded || g.RefundedAmountCents != 4000 {
		t.Fatalf("après remboursement total : %s %d", g.Status, g.RefundedAmountCents)
	}

	// Litige perdu : avoir du montant contesté.
	lost, _ := e.newBooking("no_show", StatusActive, start)
	piLost := "pi_itest_dispute_" + lost
	e.stripe.onCharge = e.stripe.succeedWith(piLost)
	if _, err := e.svc.Charge(e.ctx, ChargeInput{MerchantID: e.merchantID, BookingID: lost, AmountCents: 4000}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.HandleDispute(e.ctx, itestAccount, piLost, "dp_itest", "needs_response", "fraudulent", 4000, false); err != nil {
		t.Fatal(err)
	}
	if g := e.guarantee(lost); g.Status != StatusDisputed {
		t.Fatalf("litige ouvert : %s", g.Status)
	}
	if err := e.svc.HandleDispute(e.ctx, itestAccount, piLost, "dp_itest", "lost", "fraudulent", 4000, true); err != nil {
		t.Fatal(err)
	}
	if g := e.guarantee(lost); g.Status != StatusRefunded || g.RefundedAmountCents != 4000 {
		t.Fatalf("litige perdu : %s %d", g.Status, g.RefundedAmountCents)
	}
	if last := e.orders.refunds[len(e.orders.refunds)-1]; last.amount != 4000 || last.ref != "litige dp_itest" {
		t.Fatalf("avoir du litige %+v", last)
	}

	// Litige gagné : retour à « charged ».
	won, _ := e.newBooking("no_show", StatusActive, start)
	piWon := "pi_itest_won_" + won
	e.stripe.onCharge = e.stripe.succeedWith(piWon)
	if _, err := e.svc.Charge(e.ctx, ChargeInput{MerchantID: e.merchantID, BookingID: won, AmountCents: 4000}); err != nil {
		t.Fatal(err)
	}
	_ = e.svc.HandleDispute(e.ctx, itestAccount, piWon, "dp_won", "needs_response", "general", 4000, false)
	if err := e.svc.HandleDispute(e.ctx, itestAccount, piWon, "dp_won", "won", "general", 4000, true); err != nil {
		t.Fatal(err)
	}
	if g := e.guarantee(won); g.Status != StatusCharged {
		t.Fatalf("litige gagné : %s", g.Status)
	}
}

// Abandon de la carte et réservations restées en attente (§5.4).
func TestGuaranteeExpireAwaiting_Postgres(t *testing.T) {
	e := newItestEnv(t)
	start := time.Now().Add(48 * time.Hour)
	old := time.Now().Add(-20 * time.Minute)

	// Session ouverte depuis 20 min : réservation annulée, carte libérée.
	abandoned, g1 := e.newBooking("awaiting_guarantee", StatusAwaiting, start)
	sess1, _, _ := e.stripe.CreateGuaranteeSetupSession(e.ctx, stripeclient.GuaranteeSetupSession{})
	e.exec(`UPDATE booking_guarantees SET checkout_session_id = $1, updated_at = $2 WHERE id = $3`, sess1, old, g1.ID)

	// Carte enregistrée sans webhook : confirmée.
	saved, g2 := e.newBooking("awaiting_guarantee", StatusAwaiting, start)
	sess2, _, _ := e.stripe.CreateGuaranteeSetupSession(e.ctx, stripeclient.GuaranteeSetupSession{})
	e.stripe.setups[sess2] = stripeclient.GuaranteeSetupResult{SessionStatus: "complete", SetupSucceeded: true, SetupIntentID: "seti_itest", PaymentMethodID: "pm_itest_saved", CardBrand: "mastercard", CardLast4: "4444"}
	e.exec(`UPDATE booking_guarantees SET checkout_session_id = $1, updated_at = $2 WHERE id = $3`, sess2, old, g2.ID)

	// Session jamais créée : repli D5, réservation confirmée sans empreinte.
	noSession, g3 := e.newBooking("awaiting_guarantee", StatusAwaiting, start)
	e.exec(`UPDATE booking_guarantees SET updated_at = $1 WHERE id = $2`, old, g3.ID)

	// Réservation restée en attente alors que la carte est enregistrée.
	stuck, _ := e.newBooking("awaiting_guarantee", StatusActive, start)
	e.exec(`UPDATE bookings SET creation_date = $1 WHERE booking_id = $2::int`, old, stuck)

	// Session récente : rien.
	recent, g5 := e.newBooking("awaiting_guarantee", StatusAwaiting, start)
	sess5, _, _ := e.stripe.CreateGuaranteeSetupSession(e.ctx, stripeclient.GuaranteeSetupSession{})
	e.exec(`UPDATE booking_guarantees SET checkout_session_id = $1 WHERE id = $2`, sess5, g5.ID)

	e.svc.ExpireAwaiting(e.ctx)

	status := func(bookingID string) string {
		var s string
		if err := e.db.QueryRowContext(e.ctx, `SELECT status FROM bookings WHERE booking_id = $1::int`, bookingID).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if g := e.guarantee(abandoned); g.Status != StatusReleased || g.ReleasedReason != ReleasedAbandoned || status(abandoned) != "cancelled" {
		t.Fatalf("abandon : %s / %s / %s", g.Status, g.ReleasedReason, status(abandoned))
	}
	if g := e.guarantee(saved); g.Status != StatusActive || g.CardLast4 != "4444" || status(saved) != "confirmed" {
		t.Fatalf("carte enregistrée : %s / %s / %s", g.Status, g.CardLast4, status(saved))
	}
	if g := e.guarantee(noSession); g.Status != StatusUnavailable || status(noSession) != "confirmed" {
		t.Fatalf("sans session : %s / %s", g.Status, status(noSession))
	}
	if status(stuck) != "confirmed" {
		t.Fatalf("réservation bloquée : %s", status(stuck))
	}
	if g := e.guarantee(recent); g.Status != StatusAwaiting || status(recent) != "awaiting_guarantee" {
		t.Fatalf("session récente : %s / %s", g.Status, status(recent))
	}
	// Confirmations : carte enregistrée (avec carte), repli D5 (sans), bloquée (avec carte).
	if len(e.books.resolved) != 3 {
		t.Fatalf("%d confirmation(s), want 3 : %+v", len(e.books.resolved), e.books.resolved)
	}
	withCard := 0
	for _, r := range e.books.resolved {
		if r.Card != "" {
			withCard++
		}
	}
	if withCard != 2 {
		t.Fatalf("%d confirmation(s) avec carte, want 2", withCard)
	}

	// Webhook tardif de la session abandonnée : carte supprimée, réservation
	// toujours annulée.
	e.stripe.setups[sess1] = stripeclient.GuaranteeSetupResult{SessionStatus: "complete", SetupSucceeded: true, PaymentMethodID: "pm_itest_late"}
	md := map[string]string{"guarantee_id": strconv.FormatInt(g1.ID, 10)}
	if err := e.svc.HandleCheckoutSession(e.ctx, itestAccount, "checkout.session.completed", sess1, "setup", md); err != nil {
		t.Fatal(err)
	}
	if status(abandoned) != "cancelled" || e.stripe.detached[len(e.stripe.detached)-1] != "pm_itest_late" {
		t.Fatalf("carte tardive : réservation %s, détachées %v", status(abandoned), e.stripe.detached)
	}
}
