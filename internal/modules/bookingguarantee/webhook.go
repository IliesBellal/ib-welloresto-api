package bookingguarantee

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"welloresto-api/internal/diagnostics"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/utils/dbutils"
)

// Webhooks Stripe (§6), appelés par internal/webhook/stripe. Chaque méthode
// relit Stripe ou applique une transition conditionnelle : un événement reçu
// deux fois, ou dans le désordre, n'a qu'un effet. Une erreur renvoyée fait
// réessayer Stripe ; une incohérence (compte différent) est signalée et
// acquittée.

// sameAccount : l'événement vient du compte connecté de l'empreinte.
func (s *Service) sameAccount(ctx context.Context, g *Guarantee, accountID, step string) bool {
	if accountID == "" || g.StripeAccountID == "" || accountID == g.StripeAccountID {
		return true
	}
	s.alert(ctx, "guarantee_state_mismatch", diagnostics.SeverityError, g.MerchantID, g.BookingID,
		map[string]any{"step": step, "event_account": accountID, "guarantee_account": g.StripeAccountID})
	return false
}

// guaranteeFromMetadata : empreinte désignée par les métadonnées (nil si
// aucune).
func (s *Service) guaranteeFromMetadata(ctx context.Context, md map[string]string) (*Guarantee, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(md["guarantee_id"]), 10, 64)
	if err != nil {
		return nil, nil
	}
	return s.repo.ByID(ctx, id)
}

// attemptFromMetadata : tentative désignée par les métadonnées, vérifiée
// contre l'empreinte (nil si aucune).
func (s *Service) attemptFromMetadata(ctx context.Context, md map[string]string, paymentIntentID string) (*Attempt, error) {
	if id, err := strconv.ParseInt(strings.TrimSpace(md["attempt_id"]), 10, 64); err == nil {
		a, err := s.repo.AttemptByID(ctx, id)
		if err != nil || a == nil {
			return a, err
		}
		if gid := strings.TrimSpace(md["guarantee_id"]); gid != "" && gid != strconv.FormatInt(a.GuaranteeID, 10) {
			return nil, nil
		}
		return a, nil
	}
	return s.repo.AttemptByIntent(ctx, paymentIntentID)
}

// OwnsPaymentIntent : le PaymentIntent est celui d'une tentative d'empreinte
// (aiguillage des remboursements et litiges, §6 : recherche en base).
func (s *Service) OwnsPaymentIntent(ctx context.Context, paymentIntentID string) (bool, error) {
	a, err := s.repo.AttemptByIntent(ctx, paymentIntentID)
	return a != nil, err
}

// HandleCheckoutSession : checkout.session.completed / expired d'une session
// de l'empreinte. mode setup : carte enregistrée (§6.1, Stripe relu). mode
// payment : lien de paiement payé (§6.2) ou expiré.
func (s *Service) HandleCheckoutSession(ctx context.Context, accountID, eventType, sessionID, mode string, md map[string]string) error {
	if s.stripe == nil {
		return nil
	}
	switch mode {
	case "setup":
		if eventType != "checkout.session.completed" {
			return nil // session abandonnée : tâche ExpireAwaitingGuarantees
		}
		g, err := s.guaranteeFromMetadata(ctx, md)
		if err != nil || g == nil {
			return err
		}
		if !s.sameAccount(ctx, g, accountID, "setup_webhook") {
			return nil
		}
		if g.Status != StatusAwaiting && g.Status != StatusUnavailable && g.Status != StatusReleased {
			return nil
		}
		// La session de l'événement est relue, même si « Réessayer » en a
		// ouvert une autre depuis : une carte enregistrée compte.
		res, err := s.stripe.GetGuaranteeSetupSession(ctx, g.StripeAccountID, sessionID)
		if err != nil {
			return err
		}
		if res.SessionStatus != "complete" {
			return nil
		}
		_, err = s.completeSetup(ctx, g, res, bookingevents.SourceSystem)
		return err
	case "payment":
		a, err := s.attemptFromMetadata(ctx, md, "")
		if err != nil || a == nil || a.Kind != KindPaymentLink {
			return err
		}
		g, err := s.repo.ByID(ctx, a.GuaranteeID)
		if err != nil || g == nil {
			return err
		}
		if !s.sameAccount(ctx, g, accountID, "payment_link_webhook") {
			return nil
		}
		state, err := s.stripe.GetGuaranteePaymentLink(ctx, g.StripeAccountID, sessionID)
		if err != nil {
			return err
		}
		if state.Paid {
			_, err = s.finalizeSucceeded(ctx, g, a, state.PaymentIntentID, SourceSystem)
			return err
		}
		if state.SessionStatus == "expired" {
			_, err = s.repo.FinishAttempt(ctx, a.ID, []string{AttemptPending}, AttemptCanceled, "", "lien expiré")
			return err
		}
	}
	return nil
}

// HandleSetupIntent : setup_intent.succeeded d'une empreinte. La session
// Checkout est relue (comme la page de retour) ; sa fin est aussi annoncée
// par checkout.session.completed.
func (s *Service) HandleSetupIntent(ctx context.Context, accountID string, md map[string]string) error {
	if s.stripe == nil {
		return nil
	}
	g, err := s.guaranteeFromMetadata(ctx, md)
	if err != nil || g == nil || g.Status != StatusAwaiting || g.CheckoutSessionID == "" {
		return err
	}
	if !s.sameAccount(ctx, g, accountID, "setup_intent_webhook") {
		return nil
	}
	_, err = s.refreshFromStripe(ctx, g, bookingevents.SourceSystem)
	return err
}

// HandlePaymentIntent : payment_intent.* d'une tentative. Le PaymentIntent est
// relu chez Stripe puis appliqué par finalize (§6.2).
func (s *Service) HandlePaymentIntent(ctx context.Context, accountID, paymentIntentID string, md map[string]string) error {
	if s.stripe == nil || paymentIntentID == "" {
		return nil
	}
	a, err := s.attemptFromMetadata(ctx, md, paymentIntentID)
	if err != nil || a == nil {
		return err
	}
	g, err := s.repo.ByID(ctx, a.GuaranteeID)
	if err != nil || g == nil {
		return err
	}
	if !s.sameAccount(ctx, g, accountID, "payment_intent_webhook") {
		return nil
	}
	res, err := s.stripe.GetGuaranteePaymentIntent(ctx, g.StripeAccountID, paymentIntentID)
	if err != nil {
		return err
	}
	if res.PaymentIntentID == "" {
		res.PaymentIntentID = paymentIntentID
	}
	_, err = s.finalize(ctx, a.ID, res, SourceSystem)
	return err
}

// HandleChargeRefunded : charge.refunded d'un prélèvement (§6.3).
// totalRefunded est le cumul remboursé de la charge ; seule la différence
// avec ce qui est enregistré donne un avoir. Cumul = montant prélevé :
// empreinte « refunded ».
func (s *Service) HandleChargeRefunded(ctx context.Context, accountID, paymentIntentID string, totalRefunded int64, refundRef string) error {
	a, g, err := s.chargedAttempt(ctx, paymentIntentID)
	if err != nil || a == nil {
		return err
	}
	if !s.sameAccount(ctx, g, accountID, "refund_webhook") {
		return nil
	}
	orderID, err := s.requireFeeOrder(ctx, g, a)
	if err != nil {
		return err
	}
	var delta int
	var full bool
	err = dbutils.RunInTxLocked(ctx, s.db, lockKey(g.BookingID), func(txCtx context.Context) error {
		var err error
		if delta, err = s.repo.AddRefunded(txCtx, g.ID, int(totalRefunded)); err != nil || delta == 0 {
			return err
		}
		ref := strings.TrimSpace(refundRef)
		if ref == "" {
			ref = paymentIntentID
		}
		if err := s.feeOrders.RefundBookingFeeOrder(txCtx, g.MerchantID, orderID, int64(delta), ref, models.StripeWebhookUserID); err != nil {
			return err
		}
		if int(totalRefunded) >= a.AmountCents {
			full = true
			_, err = s.repo.Transition(txCtx, g.ID, []string{StatusCharged, StatusDisputed}, StatusRefunded)
		}
		return err
	})
	if err != nil {
		return err
	}
	if delta > 0 {
		s.logEvent(ctx, g.MerchantID, g.BookingID, bookingevents.TypeGuaranteeRefunded, SourceSystem, "",
			map[string]any{"amount_cents": delta, "refunded_total_cents": totalRefunded, "full": full, "fee_order_id": orderID})
		if s.bookings != nil {
			s.bookings.NotifyBookingChanged(g.MerchantID, g.BookingID)
		}
	}
	return nil
}

// HandleDispute : charge.dispute.created / closed d'un prélèvement (§6.4).
// Ouvert : empreinte « disputed », restaurant et équipe prévenus. Clos :
// gagné → « charged » ; perdu → avoir du montant contesté, « refunded ».
func (s *Service) HandleDispute(ctx context.Context, accountID, paymentIntentID, disputeID, status, reason string, amount int64, closed bool) error {
	a, g, err := s.chargedAttempt(ctx, paymentIntentID)
	if err != nil || a == nil {
		return err
	}
	if !s.sameAccount(ctx, g, accountID, "dispute_webhook") {
		return nil
	}
	md := map[string]any{"dispute_id": disputeID, "status": status, "reason": reason, "amount_cents": amount}
	if !closed {
		ok, err := s.repo.Transition(ctx, g.ID, []string{StatusCharged}, StatusDisputed)
		if err != nil || !ok {
			return err
		}
		s.logEvent(ctx, g.MerchantID, g.BookingID, bookingevents.TypeGuaranteeDisputed, SourceSystem, "", md)
		s.alert(ctx, "guarantee_disputed", diagnostics.SeverityWarn, g.MerchantID, g.BookingID, md)
		if s.bookings != nil {
			s.bookings.NotifyBookingChanged(g.MerchantID, g.BookingID)
		}
		return nil
	}
	if status != "lost" {
		ok, err := s.repo.Transition(ctx, g.ID, []string{StatusDisputed}, StatusCharged)
		if err != nil || !ok {
			return err
		}
		s.logEvent(ctx, g.MerchantID, g.BookingID, bookingevents.TypeGuaranteeDisputeClosed, SourceSystem, "", md)
		if s.bookings != nil {
			s.bookings.NotifyBookingChanged(g.MerchantID, g.BookingID)
		}
		return nil
	}
	orderID, err := s.requireFeeOrder(ctx, g, a)
	if err != nil {
		return err
	}
	var moved bool
	err = dbutils.RunInTxLocked(ctx, s.db, lockKey(g.BookingID), func(txCtx context.Context) error {
		cur, err := s.repo.ByID(txCtx, g.ID)
		if err != nil || cur == nil {
			return err
		}
		if cur.Status != StatusDisputed {
			return nil
		}
		lost := int(amount)
		if remaining := a.AmountCents - cur.RefundedAmountCents; lost > remaining {
			lost = remaining
		}
		if lost > 0 {
			delta, err := s.repo.AddRefunded(txCtx, g.ID, cur.RefundedAmountCents+lost)
			if err != nil {
				return err
			}
			if delta > 0 {
				if err := s.feeOrders.RefundBookingFeeOrder(txCtx, g.MerchantID, orderID, int64(delta), "litige "+disputeID, models.StripeWebhookUserID); err != nil {
					return err
				}
			}
		}
		moved, err = s.repo.Transition(txCtx, g.ID, []string{StatusDisputed}, StatusRefunded)
		return err
	})
	if err != nil || !moved {
		return err
	}
	s.logEvent(ctx, g.MerchantID, g.BookingID, bookingevents.TypeGuaranteeDisputeClosed, SourceSystem, "", md)
	if s.bookings != nil {
		s.bookings.NotifyBookingChanged(g.MerchantID, g.BookingID)
	}
	return nil
}

// chargedAttempt : tentative réussie d'un PaymentIntent et son empreinte (nil
// si le PaymentIntent n'est pas celui d'un prélèvement réussi).
func (s *Service) chargedAttempt(ctx context.Context, paymentIntentID string) (*Attempt, *Guarantee, error) {
	if s.feeOrders == nil || strings.TrimSpace(paymentIntentID) == "" {
		return nil, nil, nil
	}
	a, err := s.repo.AttemptByIntent(ctx, paymentIntentID)
	if err != nil || a == nil || a.Status != AttemptSucceeded {
		return nil, nil, err
	}
	g, err := s.repo.ByID(ctx, a.GuaranteeID)
	if err != nil || g == nil {
		return nil, nil, err
	}
	return a, g, nil
}

// requireFeeOrder : commande de frais de la tentative, créée si besoin. Sans
// commande, l'avoir est impossible : erreur, Stripe renverra l'événement.
func (s *Service) requireFeeOrder(ctx context.Context, g *Guarantee, a *Attempt) (string, error) {
	if a.FeeOrderID != "" {
		return a.FeeOrderID, nil
	}
	if orderID := s.ensureFeeOrder(ctx, g, a); orderID != "" {
		return orderID, nil
	}
	return "", fmt.Errorf("booking guarantee: no fee order for attempt %d", a.ID)
}
