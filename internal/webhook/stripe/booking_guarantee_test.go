package stripe

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// fakeGuarantees enregistre les appels reçus par le module d'empreinte.
type fakeGuarantees struct {
	owned    map[string]bool
	ownsErr  error
	calls    []string
	refunded int64
	closed   bool
	status   string
}

func (f *fakeGuarantees) OwnsPaymentIntent(_ context.Context, pi string) (bool, error) {
	return f.owned[pi], f.ownsErr
}
func (f *fakeGuarantees) HandleCheckoutSession(_ context.Context, _, eventType, _, mode string, _ map[string]string) error {
	f.calls = append(f.calls, "session:"+eventType+":"+mode)
	return nil
}
func (f *fakeGuarantees) HandleSetupIntent(context.Context, string, map[string]string) error {
	f.calls = append(f.calls, "setup_intent")
	return nil
}
func (f *fakeGuarantees) HandlePaymentIntent(_ context.Context, _, pi string, _ map[string]string) error {
	f.calls = append(f.calls, "payment_intent:"+pi)
	return nil
}
func (f *fakeGuarantees) HandleChargeRefunded(_ context.Context, _, pi string, total int64, _ string) error {
	f.calls = append(f.calls, "refunded:"+pi)
	f.refunded = total
	return nil
}
func (f *fakeGuarantees) HandleDispute(_ context.Context, _, pi, _, status, _ string, _ int64, closed bool) error {
	f.calls = append(f.calls, "dispute:"+pi)
	f.status, f.closed = status, closed
	return nil
}

func guaranteeEvent(t *testing.T, eventType string, object map[string]any) StripeEvent {
	t.Helper()
	raw, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	ev := StripeEvent{Type: eventType, Account: "acct_test"}
	ev.Data.Object = raw
	return ev
}

var guaranteeMD = map[string]string{"channel": "booking_guarantee", "guarantee_id": "7", "attempt_id": "9"}

// Les événements de l'empreinte sont aiguillés avant le flux ScanNOrder ;
// les autres suivent leur chemin habituel.
func TestDispatchBookingGuarantee(t *testing.T) {
	f := &fakeGuarantees{owned: map[string]bool{"pi_owned": true}}
	s := &StripeWebhookService{}
	s.SetBookingGuarantees(f)
	ctx := context.Background()

	cases := []struct {
		name    string
		event   StripeEvent
		handled bool
		call    string
	}{
		{"setup session", guaranteeEvent(t, "checkout.session.completed", map[string]any{"id": "cs_1", "mode": "setup", "metadata": guaranteeMD}), true, "session:checkout.session.completed:setup"},
		{"payment link expired", guaranteeEvent(t, "checkout.session.expired", map[string]any{"id": "cs_2", "mode": "payment", "metadata": guaranteeMD}), true, "session:checkout.session.expired:payment"},
		{"setup intent", guaranteeEvent(t, "setup_intent.succeeded", map[string]any{"id": "seti_1", "metadata": guaranteeMD}), true, "setup_intent"},
		{"payment intent", guaranteeEvent(t, "payment_intent.succeeded", map[string]any{"id": "pi_1", "metadata": guaranteeMD}), true, "payment_intent:pi_1"},
		{"payment intent created (ignored)", guaranteeEvent(t, "payment_intent.created", map[string]any{"id": "pi_1", "metadata": guaranteeMD}), true, ""},
		{"scannorder payment intent", guaranteeEvent(t, "payment_intent.succeeded", map[string]any{"id": "pi_sno", "metadata": map[string]string{"order_id": "1"}}), false, ""},
		{"refund of a fee", guaranteeEvent(t, "charge.refunded", map[string]any{"id": "ch_1", "payment_intent": "pi_owned", "amount_refunded": 1500}), true, "refunded:pi_owned"},
		{"refund of an order", guaranteeEvent(t, "charge.refunded", map[string]any{"id": "ch_2", "payment_intent": "pi_other", "amount_refunded": 1500}), false, ""},
		{"dispute closed", guaranteeEvent(t, "charge.dispute.closed", map[string]any{"id": "dp_1", "payment_intent": "pi_owned", "status": "lost", "amount": 4000}), true, "dispute:pi_owned"},
		{"payout", guaranteeEvent(t, "payout.paid", map[string]any{"id": "po_1"}), false, ""},
	}
	for _, c := range cases {
		f.calls = nil
		handled, err := s.dispatchBookingGuarantee(ctx, c.event)
		if err != nil || handled != c.handled {
			t.Fatalf("%s : handled=%v err=%v, want %v", c.name, handled, err, c.handled)
		}
		got := ""
		if len(f.calls) > 0 {
			got = f.calls[0]
		}
		if got != c.call {
			t.Fatalf("%s : appel %q, want %q", c.name, got, c.call)
		}
	}
	if f.refunded != 1500 || !f.closed || f.status != "lost" {
		t.Fatalf("valeurs transmises : remboursé %d, clos %v, statut %q", f.refunded, f.closed, f.status)
	}

	// Base indisponible : l'événement n'est pas laissé au flux ScanNOrder
	// (qui rembourserait la commande de frais) ; Stripe le renverra.
	f.ownsErr = errors.New("db down")
	handled, err := s.dispatchBookingGuarantee(ctx, guaranteeEvent(t, "charge.refunded", map[string]any{"id": "ch_3", "payment_intent": "pi_x", "amount_refunded": 1}))
	if !handled || err == nil {
		t.Fatalf("erreur de base : handled=%v err=%v, want true + erreur", handled, err)
	}
}
