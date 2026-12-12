package stripe

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	stripeclient "welloresto-api/internal/infrastructure/stripe"
	"welloresto-api/internal/logger"

	"github.com/stripe/stripe-go/v78"
)

// Empreinte bancaire des réservations (docs/reservation-empreinte.md §6) :
// ses événements sont aiguillés avant tout autre traitement, pour que ceux de
// ScanNOrder (commande, remboursement) ne s'appliquent jamais à ces paiements.
//   - checkout.session.*, payment_intent.*, setup_intent.* : par la
//     métadonnée channel=booking_guarantee ;
//   - charge.refunded, charge.dispute.* : par une recherche en base du
//     PaymentIntent (les métadonnées de la charge ne sont pas fiables).

// BookingGuaranteeEvents : traitements du module bookingguarantee.
type BookingGuaranteeEvents interface {
	OwnsPaymentIntent(ctx context.Context, paymentIntentID string) (bool, error)
	HandleCheckoutSession(ctx context.Context, accountID, eventType, sessionID, mode string, metadata map[string]string) error
	HandleSetupIntent(ctx context.Context, accountID string, metadata map[string]string) error
	HandlePaymentIntent(ctx context.Context, accountID, paymentIntentID string, metadata map[string]string) error
	HandleChargeRefunded(ctx context.Context, accountID, paymentIntentID string, totalRefunded int64, refundRef string) error
	HandleDispute(ctx context.Context, accountID, paymentIntentID, disputeID, status, reason string, amount int64, closed bool) error
}

// SetBookingGuarantees branche l'empreinte bancaire des réservations.
func (s *StripeWebhookService) SetBookingGuarantees(h BookingGuaranteeEvents) {
	s.bookingGuarantees = h
}

// bookingGuaranteeEvent : l'objet porte channel=booking_guarantee.
func bookingGuaranteeEvent(data json.RawMessage) bool {
	var obj struct {
		Metadata map[string]string `json:"metadata"`
	}
	return json.Unmarshal(data, &obj) == nil && obj.Metadata["channel"] == stripeclient.BookingGuaranteeChannel
}

// dispatchBookingGuarantee traite l'événement s'il concerne une empreinte.
// handled faux : l'événement suit le flux habituel.
func (s *StripeWebhookService) dispatchBookingGuarantee(ctx context.Context, event StripeEvent) (handled bool, err error) {
	t := event.Type
	switch {
	case strings.HasPrefix(t, "checkout.session."), strings.HasPrefix(t, "payment_intent."), strings.HasPrefix(t, "setup_intent."):
		if !bookingGuaranteeEvent(event.Data.Object) {
			return false, nil
		}
		if s.bookingGuarantees == nil {
			logger.FromContext(ctx).Warn("[stripe webhook] booking guarantee event ignored: module not wired")
			return true, nil
		}
		return true, s.bookingGuaranteeObject(ctx, event)
	case t == "charge.refunded":
		if s.bookingGuarantees == nil {
			return false, nil
		}
		var charge stripe.Charge
		if err := json.Unmarshal(event.Data.Object, &charge); err != nil {
			return false, nil
		}
		if charge.PaymentIntent == nil || charge.PaymentIntent.ID == "" {
			return false, nil
		}
		owned, err := s.bookingGuarantees.OwnsPaymentIntent(ctx, charge.PaymentIntent.ID)
		if err != nil {
			// Ne pas laisser le flux ScanNOrder rembourser une commande de
			// frais : Stripe renverra l'événement.
			return true, err
		}
		if !owned {
			return false, nil
		}
		ref := charge.ID
		if charge.Refunds != nil && len(charge.Refunds.Data) > 0 && charge.Refunds.Data[0] != nil {
			ref = charge.Refunds.Data[0].ID
		}
		return true, s.bookingGuarantees.HandleChargeRefunded(ctx, event.Account, charge.PaymentIntent.ID, charge.AmountRefunded, ref)
	case t == "charge.dispute.created", t == "charge.dispute.closed":
		if s.bookingGuarantees == nil {
			return false, nil
		}
		var dispute stripe.Dispute
		if err := json.Unmarshal(event.Data.Object, &dispute); err != nil {
			return false, nil
		}
		if dispute.PaymentIntent == nil || dispute.PaymentIntent.ID == "" {
			return false, nil
		}
		owned, err := s.bookingGuarantees.OwnsPaymentIntent(ctx, dispute.PaymentIntent.ID)
		if err != nil {
			return true, err
		}
		if !owned {
			return false, nil
		}
		return true, s.bookingGuarantees.HandleDispute(ctx, event.Account, dispute.PaymentIntent.ID, dispute.ID,
			string(dispute.Status), string(dispute.Reason), dispute.Amount, t == "charge.dispute.closed")
	}
	return false, nil
}

// bookingGuaranteeObject : session, PaymentIntent ou SetupIntent d'une
// empreinte.
func (s *StripeWebhookService) bookingGuaranteeObject(ctx context.Context, event StripeEvent) error {
	var obj struct {
		ID       string            `json:"id"`
		Mode     string            `json:"mode"`
		Metadata map[string]string `json:"metadata"`
	}
	if err := json.Unmarshal(event.Data.Object, &obj); err != nil {
		return fmt.Errorf("unmarshal booking guarantee object: %w", err)
	}
	switch {
	case event.Type == "checkout.session.completed", event.Type == "checkout.session.expired":
		return s.bookingGuarantees.HandleCheckoutSession(ctx, event.Account, event.Type, obj.ID, obj.Mode, obj.Metadata)
	case event.Type == "setup_intent.succeeded":
		return s.bookingGuarantees.HandleSetupIntent(ctx, event.Account, obj.Metadata)
	case event.Type == "payment_intent.succeeded", event.Type == "payment_intent.payment_failed",
		event.Type == "payment_intent.requires_action":
		return s.bookingGuarantees.HandlePaymentIntent(ctx, event.Account, obj.ID, obj.Metadata)
	}
	return nil
}
