package bookingguarantee

import (
	"context"
	"time"

	"welloresto-api/internal/diagnostics"
	stripeclient "welloresto-api/internal/infrastructure/stripe"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/modules/bookings"

	"go.uber.org/zap"
)

// Tâches (§5.4, §9) : appelées par internal/tasks. Chaque élément est traité
// à part : une erreur est journalisée et l'élément repris au passage suivant.

const (
	taskBatch = 200

	// reconcileDelay : une tentative en cours depuis 10 min est relue chez
	// Stripe ; alerte après 1 h (§9.2).
	reconcileDelay   = 10 * time.Minute
	pendingAlertTime = time.Hour

	// resendWindow : une tentative sans PaymentIntent enregistré est renvoyée
	// avec sa clé d'idempotence tant que Stripe la garde (24 h).
	resendWindow = 23 * time.Hour

	// stuckAlertTime : Stripe injoignable depuis 1 h pour une carte attendue.
	stuckAlertTime = time.Hour

	// feesCatchUpWindow : durée pendant laquelle les frais Stripe d'un
	// prélèvement sont relus s'ils manquent.
	feesCatchUpWindow = 48 * time.Hour
)

// ExpireAwaiting (toutes les 5 min, §5.4) : réservations dont la carte n'a pas
// été enregistrée 15 min après la dernière session. Session terminée chez
// Stripe : traitée comme le webhook. Sinon : session fermée, réservation
// annulée (créneau libéré), aucun message au client. Rattrape aussi les
// réservations restées « awaiting_guarantee » après un arrêt du serveur.
func (s *Service) ExpireAwaiting(ctx context.Context) {
	if s.stripe == nil || s.bookings == nil {
		return
	}
	now := s.now()
	list, err := s.repo.AwaitingBefore(ctx, now.Add(-AbandonDelay), taskBatch)
	if err != nil {
		s.log.Warn("booking guarantee: awaiting list failed", zap.Error(err))
		return
	}
	for i := range list {
		s.expireAwaitingOne(ctx, &list[i], now)
	}
	stuck, err := s.repo.StuckAwaitingBookings(ctx, now.Add(-AbandonDelay), taskBatch)
	if err != nil {
		s.log.Warn("booking guarantee: stuck bookings list failed", zap.Error(err))
		return
	}
	for _, sb := range stuck {
		s.resolveStuck(ctx, sb)
	}
}

func (s *Service) expireAwaitingOne(ctx context.Context, g *Guarantee, now time.Time) {
	if g.CheckoutSessionID == "" {
		// La session n'a jamais été créée (arrêt entre le COMMIT et Stripe) :
		// repli D5, la réservation est confirmée sans empreinte.
		s.fallback(ctx, g.MerchantID, g.BookingID, g, "no_session", nil, true)
		return
	}
	res, err := s.stripe.GetGuaranteeSetupSession(ctx, g.StripeAccountID, g.CheckoutSessionID)
	if err != nil {
		s.log.Warn("booking guarantee: abandoned session not read", zap.String("booking_id", g.BookingID), zap.Error(err))
		if now.Sub(g.UpdatedAt) > AbandonDelay+stuckAlertTime {
			s.alert(ctx, "guarantee_state_mismatch", diagnostics.SeverityError, g.MerchantID, g.BookingID,
				map[string]any{"step": "abandon", "error": err.Error()})
		}
		return
	}
	if res.SessionStatus == "complete" {
		if _, err := s.completeSetup(ctx, g, res, bookingevents.SourceSystem); err != nil {
			s.log.Warn("booking guarantee: late card not applied", zap.String("booking_id", g.BookingID), zap.Error(err))
		}
		return
	}
	ok, err := s.release(ctx, g, ReleasedAbandoned, bookingevents.SourceSystem, "", "")
	if err != nil {
		s.log.Warn("booking guarantee: abandoned session not closed", zap.String("booking_id", g.BookingID), zap.Error(err))
		return
	}
	if !ok {
		return
	}
	if _, err := s.bookings.CancelAbandonedGuarantee(ctx, g.MerchantID, g.BookingID); err != nil {
		// Réservation encore « awaiting_guarantee » : resolveStuck l'annule
		// au passage suivant.
		s.log.Warn("booking guarantee: abandoned booking not cancelled", zap.String("booking_id", g.BookingID), zap.Error(err))
	}
}

// resolveStuck applique la suite d'une empreinte déjà conclue à sa
// réservation restée « awaiting_guarantee ».
func (s *Service) resolveStuck(ctx context.Context, sb StuckBooking) {
	switch sb.GuaranteeStatus {
	case StatusReleased, StatusExpired:
		if _, err := s.bookings.CancelAbandonedGuarantee(ctx, sb.MerchantID, sb.BookingID); err != nil {
			s.log.Warn("booking guarantee: stuck booking not cancelled", zap.String("booking_id", sb.BookingID), zap.Error(err))
		}
		return
	case StatusAwaiting:
		return
	}
	_, changed, err := s.bookings.ResolveAwaitingGuarantee(ctx, sb.MerchantID, sb.BookingID)
	if err != nil {
		s.log.Warn("booking guarantee: stuck booking not resolved", zap.String("booking_id", sb.BookingID), zap.Error(err))
		return
	}
	if !changed {
		return
	}
	conf := bookings.GuaranteeConfirmation{}
	if g, err := s.repo.ByBooking(ctx, sb.MerchantID, sb.BookingID); err == nil && g != nil && g.PaymentMethodID != "" {
		conf.PolicyText = g.PolicyText
		if g.CardLast4 != "" {
			conf.Card = CardLabel(g.CardBrand, g.CardLast4)
		}
	}
	s.bookings.NotifyGuaranteeResolved(ctx, sb.MerchantID, sb.BookingID, conf)
	s.alert(ctx, "guarantee_state_mismatch", diagnostics.SeverityWarn, sb.MerchantID, sb.BookingID,
		map[string]any{"step": "stuck_booking", "guarantee_status": sb.GuaranteeStatus})
}

// Reconcile (toutes les 10 min, §9.2) : tentatives sans réponse, empreintes
// restées « charge_pending », prélèvements réussis sans commande de frais.
func (s *Service) Reconcile(ctx context.Context) {
	if s.stripe == nil || s.feeOrders == nil {
		return
	}
	now := s.now()
	pending, err := s.repo.PendingAttemptsBefore(ctx, now.Add(-reconcileDelay), taskBatch)
	if err != nil {
		s.log.Warn("booking guarantee: pending attempts list failed", zap.Error(err))
	}
	for i := range pending {
		s.reconcileAttempt(ctx, &pending[i], now)
	}
	lost, err := s.repo.ChargePendingBefore(ctx, now.Add(-reconcileDelay), taskBatch)
	if err != nil {
		s.log.Warn("booking guarantee: charge_pending list failed", zap.Error(err))
	}
	for i := range lost {
		s.repairChargePending(ctx, &lost[i])
	}
	orphans, err := s.repo.SucceededWithoutOrder(ctx, taskBatch)
	if err != nil {
		s.log.Warn("booking guarantee: orders to create list failed", zap.Error(err))
	}
	for i := range orphans {
		a := &orphans[i]
		g, err := s.repo.ByID(ctx, a.GuaranteeID)
		if err != nil || g == nil {
			continue
		}
		s.ensureFeeOrder(ctx, g, a)
	}
	// Frais Stripe pas encore disponibles au moment du prélèvement : relus
	// pendant 2 jours.
	noFees, err := s.repo.AttemptsMissingFees(ctx, now.Add(-feesCatchUpWindow), taskBatch)
	if err != nil {
		s.log.Warn("booking guarantee: missing fees list failed", zap.Error(err))
	}
	for i := range noFees {
		a := &noFees[i]
		if g, err := s.repo.ByID(ctx, a.GuaranteeID); err == nil && g != nil {
			s.recordStripeFees(ctx, g, a)
		}
	}
}

// AutoCharge (toutes les 10 min, §19) : prélèvements automatiques dus, et
// rattrapage de ceux qui n'ont pas été prévus.
func (s *Service) AutoCharge(ctx context.Context) {
	if s.stripe == nil || s.feeOrders == nil {
		return
	}
	s.runAutoCharges(ctx, s.now())
}

// reconcileAttempt relit une tentative en cours chez Stripe.
func (s *Service) reconcileAttempt(ctx context.Context, a *Attempt, now time.Time) {
	g, err := s.repo.ByID(ctx, a.GuaranteeID)
	if err != nil || g == nil {
		return
	}
	if a.Kind == KindPaymentLink {
		s.reconcileLink(ctx, g, a, now)
		return
	}
	stillPending := true
	defer func() {
		if stillPending && now.Sub(a.CreatedAt) > pendingAlertTime {
			s.alert(ctx, "guarantee_charge_pending_too_long", diagnostics.SeverityError, g.MerchantID, g.BookingID,
				map[string]any{"attempt_id": a.ID, "payment_intent_id": a.PaymentIntentID, "since": a.CreatedAt})
		}
	}()
	var res stripeclient.GuaranteeChargeResult
	if a.PaymentIntentID != "" {
		r, err := s.stripe.GetGuaranteePaymentIntent(ctx, g.StripeAccountID, a.PaymentIntentID)
		if err != nil {
			s.log.Warn("booking guarantee: payment intent not read", zap.Int64("attempt_id", a.ID), zap.Error(err))
			return
		}
		res = r
	} else {
		// Réponse jamais reçue : même demande, même clé d'idempotence
		// (Stripe rend le résultat déjà obtenu, ou fait le prélèvement s'il ne
		// l'avait pas reçu).
		if now.Sub(a.CreatedAt) > resendWindow {
			return
		}
		b, err := s.repo.Booking(ctx, g.MerchantID, g.BookingID)
		if err != nil {
			return
		}
		r, err := s.stripe.ChargeGuarantee(ctx, s.chargeParams(g, a, b))
		if err != nil {
			s.log.Warn("booking guarantee: charge replay failed", zap.Int64("attempt_id", a.ID), zap.Error(err))
			return
		}
		res = r
	}
	out, err := s.finalize(ctx, a.ID, res, SourceSystem)
	if err != nil {
		s.log.Warn("booking guarantee: attempt not finalized", zap.Int64("attempt_id", a.ID), zap.Error(err))
		return
	}
	stillPending = out.Status == StatusChargePending
}

// reconcileLink relit la session d'un lien de paiement : payé → enregistré ;
// expiré → tentative annulée ; jamais créée → annulée.
func (s *Service) reconcileLink(ctx context.Context, g *Guarantee, a *Attempt, now time.Time) {
	if a.CheckoutSessionID == "" {
		if _, err := s.repo.FinishAttempt(ctx, a.ID, []string{AttemptPending}, AttemptCanceled, "", "lien jamais créé"); err != nil {
			s.log.Warn("booking guarantee: orphan link attempt not cancelled", zap.Int64("attempt_id", a.ID), zap.Error(err))
		}
		return
	}
	state, err := s.stripe.GetGuaranteePaymentLink(ctx, g.StripeAccountID, a.CheckoutSessionID)
	if err != nil {
		s.log.Warn("booking guarantee: payment link not read", zap.Int64("attempt_id", a.ID), zap.Error(err))
		return
	}
	switch {
	case state.Paid:
		if _, err := s.finalizeSucceeded(ctx, g, a, state.PaymentIntentID, SourceSystem); err != nil {
			s.log.Warn("booking guarantee: paid link not finalized", zap.Int64("attempt_id", a.ID), zap.Error(err))
		}
	case state.SessionStatus == "expired":
		if _, err := s.repo.FinishAttempt(ctx, a.ID, []string{AttemptPending}, AttemptCanceled, "", "lien expiré"); err != nil {
			s.log.Warn("booking guarantee: expired link not closed", zap.Int64("attempt_id", a.ID), zap.Error(err))
		}
	case now.Sub(a.CreatedAt) > PaymentLinkLifetime+time.Hour:
		// Session encore ouverte bien après son expiration : fermée.
		if err := s.stripe.ExpireCheckoutSession(ctx, g.StripeAccountID, a.CheckoutSessionID); err == nil {
			_, _ = s.repo.FinishAttempt(ctx, a.ID, []string{AttemptPending}, AttemptCanceled, "", "lien expiré")
		}
	}
}

// repairChargePending : empreinte restée « charge_pending » alors que sa
// dernière tentative est conclue (arrêt entre les deux écritures).
func (s *Service) repairChargePending(ctx context.Context, g *Guarantee) {
	a, err := s.repo.LastAttempt(ctx, g.ID)
	if err != nil {
		return
	}
	to := StatusActive
	sets := []set{}
	if a != nil {
		switch a.Status {
		case AttemptSucceeded:
			to = StatusCharged
			sets = append(sets, set{"charged_amount_cents", a.AmountCents})
		case AttemptFailed:
			to = StatusChargeFailed
		case AttemptRequiresAction:
			to = StatusRequiresAction
		}
	}
	if _, err := s.repo.Transition(ctx, g.ID, []string{StatusChargePending}, to, sets...); err != nil {
		s.log.Warn("booking guarantee: charge_pending not repaired", zap.String("booking_id", g.BookingID), zap.Error(err))
		return
	}
	s.alert(ctx, "guarantee_state_mismatch", diagnostics.SeverityWarn, g.MerchantID, g.BookingID,
		map[string]any{"step": "charge_pending_repaired", "to": to})
}

// ExpireDaily (chaque jour à 4 h 30, §9.1) : cartes à libérer. Échéance
// dépassée sans prélèvement : « expired ». Réservation venue, refusée ou
// annulée à temps (changement non suivi, ou libération qui avait échoué) :
// « released ».
func (s *Service) ExpireDaily(ctx context.Context) {
	if s.stripe == nil {
		return
	}
	now := s.now()
	list, err := s.repo.ToRelease(ctx, now, taskBatch)
	if err != nil {
		s.log.Warn("booking guarantee: release list failed", zap.Error(err))
		return
	}
	for i := range list {
		g := &list[i]
		if now.After(g.ChargeDeadline) {
			s.expire(ctx, g)
			continue
		}
		s.SyncBooking(ctx, g.MerchantID, g.BookingID, bookingevents.SourceSystem, "")
	}
}

// expire : échéance dépassée, carte supprimée.
func (s *Service) expire(ctx context.Context, g *Guarantee) {
	paid, err := s.closePaymentLinks(ctx, g)
	if err != nil || paid {
		return
	}
	if g.PaymentMethodID != "" {
		if err := s.stripe.DetachGuaranteeCard(ctx, g.StripeAccountID, g.PaymentMethodID); err != nil {
			s.log.Warn("booking guarantee: expired card not detached", zap.String("booking_id", g.BookingID), zap.Error(err))
			return
		}
	}
	ok, err := s.repo.Transition(ctx, g.ID, releasable, StatusExpired, set{"released_at", s.now()})
	if err != nil || !ok {
		return
	}
	s.logEvent(ctx, g.MerchantID, g.BookingID, bookingevents.TypeGuaranteeExpired, bookingevents.SourceSystem, "", nil)
	if s.bookings != nil {
		s.bookings.NotifyBookingChanged(g.MerchantID, g.BookingID)
	}
}
