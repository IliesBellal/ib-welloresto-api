//go:build stripe_e2e

package stripeclient

// Vérification en mode test Stripe des appels de l'empreinte bancaire
// (docs/reservation-empreinte.md §13), sur un compte connecté de test.
// Jamais lancé par défaut :
//
//	STRIPE_API_KEY=sk_test_… STRIPE_E2E_ACCOUNT=acct_… go test -tags stripe_e2e ./internal/infrastructure/stripe/ -run BookingGuarantee -v
//
// Refuse toute clé qui n'est pas une clé de test. Crée des objets de test sur
// le compte (client, sessions, prélèvements remboursés) ; aucun en réel.

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stripe/stripe-go/v84"
)

func e2eManager(t *testing.T) (*StripeManager, string) {
	t.Helper()
	key := os.Getenv("STRIPE_API_KEY")
	acct := os.Getenv("STRIPE_E2E_ACCOUNT")
	if !strings.HasPrefix(key, "sk_test_") {
		t.Skip("STRIPE_API_KEY absente ou pas une clé de test : vérification ignorée")
	}
	if !strings.HasPrefix(acct, "acct_") {
		t.Skip("STRIPE_E2E_ACCOUNT absent : vérification ignorée")
	}
	return NewStripeManager(key), acct
}

// attachTestCard attache une carte de test Stripe (pm_card_…) au client.
func attachTestCard(t *testing.T, c *StripeManager, acct, customerID, testPM string) string {
	t.Helper()
	params := &stripe.PaymentMethodAttachParams{Customer: stripe.String(customerID)}
	params.SetStripeAccount(acct)
	pm, err := c.client.PaymentMethods.Attach(testPM, params)
	if err != nil {
		t.Fatalf("attach %s: %v", testPM, err)
	}
	return pm.ID
}

func TestBookingGuaranteeStripeE2E(t *testing.T) {
	c, acct := e2eManager(t)
	ctx := context.Background()
	md := map[string]string{"channel": BookingGuaranteeChannel, "booking_id": "e2e", "merchant_id": "e2e", "guarantee_id": "0"}
	run := time.Now().Format("20060102150405")

	ok, err := c.AccountChargesEnabled(ctx, acct)
	if err != nil || !ok {
		t.Fatalf("compte %s : charges_enabled=%v err=%v", acct, ok, err)
	}

	customerID, err := c.CreateGuaranteeCustomer(ctx, GuaranteeCustomer{
		AccountID: acct, Email: "empreinte-e2e@example.com", Name: "Test Empreinte", Phone: "+33600000000", Metadata: md,
	})
	if err != nil {
		t.Fatalf("client : %v", err)
	}

	// Session d'enregistrement intégrée (mode setup, ui_mode embedded) sur un
	// compte connecté : à vérifier en tout premier (§5.2).
	sessionID, secret, err := c.CreateGuaranteeSetupSession(ctx, GuaranteeSetupSession{
		AccountID:  acct,
		CustomerID: customerID,
		PolicyText: "En cas d'absence, des frais de 10,00 € pourront être prélevés sur cette carte.",
		ReturnURL:  "https://reservation.welloresto.fr/restaurant/demo/booking/E2E?guarantee=return&session_id={CHECKOUT_SESSION_ID}",
		ExpiresAt:  time.Now().Add(31 * time.Minute),
		Metadata:   md,
	})
	if err != nil || sessionID == "" || secret == "" {
		t.Fatalf("session setup intégrée : id=%q secret vide=%v err=%v", sessionID, secret == "", err)
	}
	st, err := c.GetGuaranteeSetupSession(ctx, acct, sessionID)
	if err != nil || st.SessionStatus != "open" || st.SetupSucceeded {
		t.Fatalf("relecture de la session : %+v err=%v", st, err)
	}
	if err := c.ExpireCheckoutSession(ctx, acct, sessionID); err != nil {
		t.Fatalf("expiration : %v", err)
	}
	if err := c.ExpireCheckoutSession(ctx, acct, sessionID); err != nil {
		t.Fatalf("seconde expiration (doit être ignorée) : %v", err)
	}
	if st, err = c.GetGuaranteeSetupSession(ctx, acct, sessionID); err != nil || st.SessionStatus != "expired" {
		t.Fatalf("session après expiration : %+v err=%v", st, err)
	}

	// Prélèvement hors session réussi, rejoué avec la même clé.
	visa := attachTestCard(t, c, acct, customerID, "pm_card_visa")
	charge := GuaranteeCharge{
		AccountID: acct, CustomerID: customerID, PaymentMethodID: visa, AmountCents: 1500,
		Description: "Frais de non-présentation — e2e", IdempotencyKey: "bkg-guarantee-e2e-" + run + "-1", Metadata: md,
	}
	res, err := c.ChargeGuarantee(ctx, charge)
	if err != nil || res.Status != GuaranteeChargeSucceeded || res.PaymentIntentID == "" {
		t.Fatalf("prélèvement : %+v err=%v", res, err)
	}
	again, err := c.ChargeGuarantee(ctx, charge)
	if err != nil || again.PaymentIntentID != res.PaymentIntentID {
		t.Fatalf("rejeu idempotent : %+v err=%v (attendu %s)", again, err, res.PaymentIntentID)
	}
	read, err := c.GetGuaranteePaymentIntent(ctx, acct, res.PaymentIntentID)
	if err != nil || read.Status != GuaranteeChargeSucceeded {
		t.Fatalf("relecture du PaymentIntent : %+v err=%v", read, err)
	}
	// Frais Stripe : souvent absents juste après le prélèvement (la tâche de
	// rattrapage les relit), disponibles quelques secondes plus tard.
	var feesErr error
	for i := 0; i < 10; i++ {
		var stripeFees, total int64
		if _, stripeFees, total, feesErr = c.PaymentFees(acct, res.PaymentIntentID); feesErr == nil {
			t.Logf("frais Stripe après %d s : %d (total %d)", i*2, stripeFees, total)
			break
		}
		time.Sleep(2 * time.Second)
	}
	if feesErr != nil {
		t.Fatalf("frais Stripe toujours indisponibles après 20 s : %v", feesErr)
	}

	// Remboursement partiel, rejoué avec la même clé : un seul remboursement.
	refundKey := "bkg-guarantee-refund-e2e-" + run + "-0-500"
	r1, err := c.RefundGuaranteeCharge(ctx, acct, res.PaymentIntentID, 500, refundKey, md)
	if err != nil || r1 == "" {
		t.Fatalf("remboursement : %q err=%v", r1, err)
	}
	r2, err := c.RefundGuaranteeCharge(ctx, acct, res.PaymentIntentID, 500, refundKey, md)
	if err != nil || r2 != r1 {
		t.Fatalf("rejeu du remboursement : %q err=%v (attendu %s)", r2, err, r1)
	}
	if _, err := c.RefundGuaranteeCharge(ctx, acct, res.PaymentIntentID, 1000, "bkg-guarantee-refund-e2e-"+run+"-500-1000", md); err != nil {
		t.Fatalf("remboursement du reste : %v", err)
	}

	// Carte enregistrée puis refusée au prélèvement (4000 0000 0000 0341) :
	// refus rendu dans le résultat, pas en erreur. (La carte « fonds
	// insuffisants » est refusée dès son enregistrement.)
	declined := attachTestCard(t, c, acct, customerID, "pm_card_chargeCustomerFail")
	res, err = c.ChargeGuarantee(ctx, GuaranteeCharge{
		AccountID: acct, CustomerID: customerID, PaymentMethodID: declined, AmountCents: 1500,
		Description: "e2e refus", IdempotencyKey: "bkg-guarantee-e2e-" + run + "-2", Metadata: md,
	})
	if err != nil || res.Status != GuaranteeChargeFailed || res.DeclineCode == "" {
		t.Fatalf("refus attendu : %+v err=%v", res, err)
	}
	t.Logf("refus : code %s → %q", res.DeclineCode, res.Message)
	if res.PaymentIntentID != "" {
		if read, err := c.GetGuaranteePaymentIntent(ctx, acct, res.PaymentIntentID); err != nil || read.Status != GuaranteeChargeFailed {
			t.Fatalf("relecture du refus : %+v err=%v", read, err)
		}
	}

	// Validation exigée par la banque (4000 0027 6000 3184).
	auth := attachTestCard(t, c, acct, customerID, "pm_card_authenticationRequired")
	res, err = c.ChargeGuarantee(ctx, GuaranteeCharge{
		AccountID: acct, CustomerID: customerID, PaymentMethodID: auth, AmountCents: 1500,
		Description: "e2e validation", IdempotencyKey: "bkg-guarantee-e2e-" + run + "-3", Metadata: md,
	})
	if err != nil || res.Status != GuaranteeChargeRequiresAction {
		t.Fatalf("validation attendue : %+v err=%v", res, err)
	}
	if res.PaymentIntentID != "" {
		if read, err := c.GetGuaranteePaymentIntent(ctx, acct, res.PaymentIntentID); err != nil || read.Status != GuaranteeChargeRequiresAction {
			t.Fatalf("relecture de la validation : %+v err=%v", read, err)
		}
	}

	// Lien de paiement (Checkout mode payment), puis fermeture.
	linkID, url, err := c.CreateGuaranteePaymentLink(ctx, GuaranteePaymentLink{
		AccountID: acct, CustomerID: customerID, AmountCents: 1500, Label: "Frais de non-présentation — e2e",
		SuccessURL: "https://reservation.welloresto.fr/?guarantee=paid", CancelURL: "https://reservation.welloresto.fr/",
		ExpiresAt: time.Now().Add(24 * time.Hour), Metadata: md,
	})
	if err != nil || linkID == "" || !strings.HasPrefix(url, "https://") {
		t.Fatalf("lien de paiement : id=%q url=%q err=%v", linkID, url, err)
	}
	link, err := c.GetGuaranteePaymentLink(ctx, acct, linkID)
	if err != nil || link.SessionStatus != "open" || link.Paid {
		t.Fatalf("relecture du lien : %+v err=%v", link, err)
	}
	if err := c.ExpireCheckoutSession(ctx, acct, linkID); err != nil {
		t.Fatalf("fermeture du lien : %v", err)
	}

	// Libération : carte détachée, seconde fois sans erreur.
	for _, pm := range []string{visa, declined, auth} {
		if err := c.DetachGuaranteeCard(ctx, acct, pm); err != nil {
			t.Fatalf("détachement %s : %v", pm, err)
		}
	}
	if err := c.DetachGuaranteeCard(ctx, acct, visa); err != nil {
		t.Fatalf("second détachement (doit être ignoré) : %v", err)
	}

	// Carte détachée : refus définitif de Stripe, rendu comme un refus (pas
	// comme une issue inconnue qui resterait « en cours »).
	res, err = c.ChargeGuarantee(ctx, GuaranteeCharge{
		AccountID: acct, CustomerID: customerID, PaymentMethodID: visa, AmountCents: 1500,
		Description: "e2e carte libérée", IdempotencyKey: "bkg-guarantee-e2e-" + run + "-4", Metadata: md,
	})
	if err != nil || res.Status != GuaranteeChargeFailed {
		t.Fatalf("carte détachée : refus attendu, %+v err=%v", res, err)
	}
	t.Logf("carte détachée : code %s", res.DeclineCode)
}
