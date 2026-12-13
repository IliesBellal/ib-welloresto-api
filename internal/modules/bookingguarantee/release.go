package bookingguarantee

import (
	"context"
	"net/http"
	"time"

	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/safego"

	"go.uber.org/zap"
)

// Libération de la carte (§7.4, §9.1) : la carte est détachée chez Stripe,
// puis l'empreinte passe « released ». Stripe injoignable : rien n'est changé,
// la tâche de rattrapage réessaie.

// ErrChargeInProgress : un prélèvement ou un lien de paiement est en cours.
var ErrChargeInProgress = newError(http.StatusConflict, "guarantee_charge_in_progress",
	"Un prélèvement ou un lien de paiement est en cours sur cette empreinte. Réessayez dans quelques minutes.")

// releasable : statuts dont la carte peut être libérée.
var releasable = []string{StatusActive, StatusChargeFailed, StatusRequiresAction}

// SyncBookingAsync : SyncBooking après la réponse, sans la retarder.
func (s *Service) SyncBookingAsync(merchantID, bookingID, source, actor string) {
	safego.Go("booking-guarantee-sync", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		s.SyncBooking(ctx, merchantID, bookingID, source, actor)
	})
}

// SyncBooking (bookings.GuaranteeSync) : suit un changement de la
// réservation. Venue, refusée ou annulée à temps : carte libérée. Déplacée :
// nouvelle échéance. Couverts changés : montant suivi, ou carte libérée sous
// le minimum de couverts. Absente, ou annulée tardivement par le client :
// prélèvement automatique prévu s'il était annoncé ; installée : retiré (§19).
func (s *Service) SyncBooking(ctx context.Context, merchantID, bookingID, source, actor string) {
	g, err := s.repo.ByBooking(ctx, merchantID, bookingID)
	if err != nil || g == nil {
		return
	}
	b, err := s.repo.Booking(ctx, merchantID, bookingID)
	if err != nil {
		return
	}
	reason := ""
	switch bookingcore.NormalizeLegacyStatus(b.Status) {
	case bookingcore.StatusCompleted:
		reason = ReleasedCompleted
	case bookingcore.StatusDenied:
		reason = ReleasedDenied
	case bookingcore.StatusCancelled:
		if !b.LateCancellation {
			reason = ReleasedCancelled
		} else {
			s.scheduleAutoCharge(ctx, g, b, source, actor)
		}
	case bookingcore.StatusNoShow:
		s.scheduleAutoCharge(ctx, g, b, source, actor)
	case bookingcore.StatusSeated:
		if g.AutoChargeAt != nil {
			s.cancelAutoCharge(ctx, g, "customer_arrived", source, actor)
		}
	case bookingcore.StatusPending, bookingcore.StatusConfirmed, bookingcore.StatusAwaitingGuarantee:
		reason = s.followBooking(ctx, g, b)
	}
	if reason == "" {
		return
	}
	if _, err := s.release(ctx, g, reason, source, actor, ""); err != nil {
		s.log.Warn("booking guarantee: release failed, retried by the task",
			zap.String("booking_id", bookingID), zap.String("reason", reason), zap.Error(err))
	}
}

// followBooking met l'échéance et les couverts de l'empreinte à jour.
// Renvoie un motif de libération si la réservation passe sous le minimum de
// couverts.
func (s *Service) followBooking(ctx context.Context, g *Guarantee, b BookingInfo) string {
	if deadline := b.StartAt.Add(GuaranteeChargeWindow); !deadline.Equal(g.ChargeDeadline) {
		if err := s.repo.SetChargeDeadline(ctx, g.ID, deadline); err != nil {
			s.log.Warn("booking guarantee: deadline update failed", zap.String("booking_id", g.BookingID), zap.Error(err))
		}
	}
	if b.PartySize == g.PartySize || b.PartySize <= 0 {
		return ""
	}
	if st, err := s.repo.GetSettings(ctx, g.MerchantID); err == nil && b.PartySize < st.MinPartySize {
		return ReleasedPartySize
	}
	if err := s.repo.SetPartySize(ctx, g.ID, b.PartySize); err != nil {
		s.log.Warn("booking guarantee: party size update failed", zap.String("booking_id", g.BookingID), zap.Error(err))
	}
	return ""
}

// release libère la carte. Faux si l'empreinte n'était pas libérable (déjà
// libérée, prélevée, lien payé entre-temps...). Erreur : Stripe n'a pas
// répondu, rien n'a changé. note : texte libre du personnel, dans l'événement.
func (s *Service) release(ctx context.Context, g *Guarantee, reason, source, actor, note string) (bool, error) {
	var ok bool
	var err error
	switch g.Status {
	case StatusAwaiting:
		if g.CheckoutSessionID != "" {
			if err := s.stripe.ExpireCheckoutSession(ctx, g.StripeAccountID, g.CheckoutSessionID); err != nil {
				return false, err
			}
			// Carte enregistrée juste avant la fermeture : supprimée.
			if res, rerr := s.stripe.GetGuaranteeSetupSession(ctx, g.StripeAccountID, g.CheckoutSessionID); rerr == nil && res.PaymentMethodID != "" {
				_ = s.stripe.DetachGuaranteeCard(ctx, g.StripeAccountID, res.PaymentMethodID)
			}
		}
		ok, err = s.repo.Transition(ctx, g.ID, []string{StatusAwaiting}, StatusReleased,
			set{"released_at", s.now()}, set{"released_reason", reason})
	case StatusActive, StatusChargeFailed, StatusRequiresAction:
		paid, err := s.closePaymentLinks(ctx, g)
		if err != nil {
			return false, err
		}
		if paid {
			return false, nil
		}
		if err := s.stripe.DetachGuaranteeCard(ctx, g.StripeAccountID, g.PaymentMethodID); err != nil {
			return false, err
		}
		ok, err = s.repo.Transition(ctx, g.ID, releasable, StatusReleased,
			set{"released_at", s.now()}, set{"released_reason", reason})
	default:
		return false, nil
	}
	if err != nil || !ok {
		return ok, err
	}
	md := map[string]any{"reason": reason}
	if note != "" {
		md["note"] = note
	}
	// Prélèvement automatique prévu : annulé avec la carte (§19).
	if g.AutoChargeAt != nil {
		if _, err := s.repo.ClearAutoCharge(ctx, g.ID); err != nil {
			s.log.Warn("booking guarantee: auto charge not cleared on release", zap.String("booking_id", g.BookingID), zap.Error(err))
		}
		md["auto_charge_cancelled"] = true
	}
	s.logEvent(ctx, g.MerchantID, g.BookingID, bookingevents.TypeGuaranteeReleased, source, actor, md)
	if s.bookings != nil {
		s.bookings.NotifyBookingChanged(g.MerchantID, g.BookingID)
	}
	return true, nil
}

// closePaymentLinks ferme les liens de paiement encore ouverts d'une
// empreinte avant de libérer sa carte. Un lien déjà payé est enregistré
// (finalizeSucceeded) et paid est vrai : la carte n'est alors pas libérée.
func (s *Service) closePaymentLinks(ctx context.Context, g *Guarantee) (paid bool, err error) {
	attempts, err := s.repo.Attempts(ctx, g.ID)
	if err != nil {
		return false, err
	}
	for i := range attempts {
		a := &attempts[i]
		if a.Kind != KindPaymentLink || a.Status != AttemptPending || a.CheckoutSessionID == "" {
			continue
		}
		state, err := s.stripe.GetGuaranteePaymentLink(ctx, g.StripeAccountID, a.CheckoutSessionID)
		if err != nil {
			return false, err
		}
		if state.SessionStatus == "open" {
			if err := s.stripe.ExpireCheckoutSession(ctx, g.StripeAccountID, a.CheckoutSessionID); err != nil {
				return false, err
			}
			// Payé juste avant la fermeture : relu.
			if state, err = s.stripe.GetGuaranteePaymentLink(ctx, g.StripeAccountID, a.CheckoutSessionID); err != nil {
				return false, err
			}
		}
		if state.Paid {
			if _, err := s.finalizeSucceeded(ctx, g, a, state.PaymentIntentID, SourceSystem); err != nil {
				return false, err
			}
			return true, nil
		}
		if _, err := s.repo.FinishAttempt(ctx, a.ID, []string{AttemptPending}, AttemptCanceled, "", "lien fermé à la libération de la carte"); err != nil {
			return false, err
		}
	}
	return false, nil
}
