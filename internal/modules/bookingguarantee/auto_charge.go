package bookingguarantee

import (
	"context"
	"errors"
	"strings"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/diagnostics"
	"welloresto-api/internal/docsmode"
	"welloresto-api/internal/infrastructure/mailer"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/bookingevents"

	"go.uber.org/zap"
)

// Prélèvement automatique des frais (§19, décision d'Ilies du 2026-12-13).
//
// Réglage de l'établissement (guarantee_auto_charge), figé sur l'empreinte à
// la réservation (auto_charge) : le texte accepté par le client l'annonce. Il
// est prévu (auto_charge_at) quand le personnel note l'absence, ou quand le
// client annule en ligne après le délai gratuit ; jamais pour une annulation
// faite par le personnel (il choisit lui-même de facturer ou non), ni pour une
// réservation restée « confirmée ». Le client est prévenu par e-mail au moins
// 24 h avant. Le personnel l'annule en libérant la carte ; un client noté
// absent puis installé l'annule aussi. Refusé : alerte au personnel (e-mail et
// caisse), qui décide (contacter le client, lien de paiement, rien).

// ErrAutoChargeUnavailable : activation sans la migration 241.
var ErrAutoChargeUnavailable = newError(503, "guarantee_auto_charge_unavailable",
	"Le prélèvement automatique n'est pas encore disponible. Réessayez plus tard.")

// autoChargeable : la réservation appelle un prélèvement automatique
// (absente, ou annulée tardivement par le client lui-même).
func autoChargeable(b BookingInfo) bool {
	switch bookingcore.NormalizeLegacyStatus(b.Status) {
	case bookingcore.StatusNoShow:
		return true
	case bookingcore.StatusCancelled:
		return b.LateCancellation && b.CancelledBy == cancelledByCustomer
	}
	return false
}

// AutoChargeTime : heure du prélèvement automatique d'une réservation qui
// commence à start, annoncé à now : le jour de la réservation + 5 jours à 10 h
// (loc : fuseau de l'établissement), au plus tôt 24 h après l'annonce. Faux si
// cette heure tombe à moins d'une heure de l'échéance : pas de prélèvement
// automatique, le personnel garde la main.
func AutoChargeTime(start time.Time, loc *time.Location, deadline, now time.Time) (time.Time, bool) {
	if loc == nil {
		loc = time.UTC
	}
	local := start.In(loc)
	at := time.Date(local.Year(), local.Month(), local.Day()+AutoChargeDelayDays, AutoChargeHour, 0, 0, 0, loc)
	if earliest := now.Add(AutoChargeNotice); at.Before(earliest) {
		at = earliest
	}
	if at.After(deadline.Add(-AutoChargeDeadlineGap)) {
		return time.Time{}, false
	}
	return at, true
}

// scheduleAutoCharge prévoit le prélèvement automatique d'une empreinte qui
// l'annonçait (réservation absente ou annulée tardivement par le client) et
// prévient le client. Sans effet sinon, ou s'il est déjà prévu. L'e-mail
// n'a pas pu partir : rien n'est prévu, la tâche réessaie.
func (s *Service) scheduleAutoCharge(ctx context.Context, g *Guarantee, b BookingInfo, source, actor string) {
	if !g.AutoCharge || g.Status != StatusActive || g.AutoChargeAt != nil || !autoChargeable(b) {
		return
	}
	if strings.TrimSpace(b.CustomerEmail) == "" || s.mailer == nil {
		return // annonce impossible : le personnel garde la main
	}
	if n, err := s.repo.CountAttempts(ctx, g.ID, KindOffSession); err != nil || n > 0 {
		return // le personnel a déjà prélevé (ou tenté)
	}
	at, ok := AutoChargeTime(b.StartAt, s.location(b), g.ChargeDeadline, s.now())
	if !ok {
		return
	}
	scheduled, err := s.repo.ScheduleAutoCharge(ctx, g.ID, at)
	if err != nil {
		s.log.Warn("booking guarantee: auto charge not scheduled", zap.String("booking_id", g.BookingID), zap.Error(err))
		return
	}
	if !scheduled {
		return // déjà prévu par un autre passage
	}
	if err := s.sendAutoChargeNotice(ctx, g, b, at); err != nil {
		s.log.Warn("booking guarantee: auto charge notice not sent, retried by the task",
			zap.String("booking_id", g.BookingID), zap.Error(err))
		if _, cerr := s.repo.ClearAutoCharge(ctx, g.ID); cerr != nil {
			s.log.Error("booking guarantee: unannounced auto charge not cleared",
				zap.String("booking_id", g.BookingID), zap.Error(cerr))
		}
		return
	}
	g.AutoChargeAt = &at
	s.logEvent(ctx, g.MerchantID, g.BookingID, bookingevents.TypeGuaranteeAutoChargeScheduled, source, actor,
		map[string]any{"auto_charge_at": at, "amount_cents": g.MaxAmountCents()})
	if s.bookings != nil {
		s.bookings.NotifyBookingChanged(g.MerchantID, g.BookingID)
	}
}

// sendAutoChargeNotice : e-mail au client annonçant le prélèvement.
func (s *Service) sendAutoChargeNotice(ctx context.Context, g *Guarantee, b BookingInfo, at time.Time) error {
	start := s.localTime(b)
	label, _ := chargeableBooking(b)
	data := mailer.BookingGuaranteeAutoChargeNoticeData{
		Brand:            s.brand(ctx, g.MerchantID, b.MerchantName),
		MerchantName:     b.MerchantName,
		MerchantPhone:    b.MerchantPhone,
		CustomerName:     b.CustomerName,
		FeeLabel:         label,
		Amount:           mailer.FormatEuros(int64(g.MaxAmountCents())),
		DateLabel:        bookingcore.FormatDateLabelFR(start),
		TimeLabel:        start.Format("15:04"),
		ChargeDateLabel:  bookingcore.FormatDateLabelFR(at.In(start.Location())),
		PolicyText:       g.PolicyText,
		LateCancellation: bookingcore.NormalizeLegacyStatus(b.Status) == bookingcore.StatusCancelled,
	}
	if g.CardLast4 != "" {
		data.Card = CardLabel(g.CardBrand, g.CardLast4)
	}
	_, err := s.mailer.SendBookingGuaranteeAutoChargeNotice(strings.TrimSpace(b.CustomerEmail), data)
	return err
}

// cancelAutoCharge retire le prélèvement automatique prévu (client finalement
// venu, réservation changée). reason : dans l'événement.
func (s *Service) cancelAutoCharge(ctx context.Context, g *Guarantee, reason, source, actor string) {
	cleared, err := s.repo.ClearAutoCharge(ctx, g.ID)
	if err != nil {
		s.log.Warn("booking guarantee: auto charge not cancelled", zap.String("booking_id", g.BookingID), zap.Error(err))
		return
	}
	if !cleared {
		return
	}
	g.AutoChargeAt = nil
	s.logEvent(ctx, g.MerchantID, g.BookingID, bookingevents.TypeGuaranteeAutoChargeCancelled, source, actor,
		map[string]any{"reason": reason})
	if s.bookings != nil {
		s.bookings.NotifyBookingChanged(g.MerchantID, g.BookingID)
	}
}

// runAutoCharges (tâche de rattrapage, toutes les 10 min) : prélèvements
// automatiques dus, puis ceux qui n'ont pas été prévus (changement de
// réservation non suivi, annonce qui n'avait pas pu partir). Sans la
// migration 241 : rien.
func (s *Service) runAutoCharges(ctx context.Context, now time.Time) {
	due, err := s.repo.AutoChargesDue(ctx, now, taskBatch)
	if dbx.IsMissingSchema(err) {
		s.autoChargeWarnOnce.Do(func() {
			s.log.Warn("booking guarantee: auto charge columns missing (migration 241), automatic charges skipped")
		})
		return
	}
	if err != nil {
		s.log.Warn("booking guarantee: due auto charges list failed", zap.Error(err))
	}
	for i := range due {
		s.autoChargeOne(ctx, &due[i])
	}
	missed, err := s.repo.AutoChargesToSchedule(ctx, now.Add(AutoChargeNotice+AutoChargeDeadlineGap), taskBatch)
	if err != nil {
		s.log.Warn("booking guarantee: auto charges to schedule list failed", zap.Error(err))
		return
	}
	for i := range missed {
		g := &missed[i]
		b, err := s.repo.Booking(ctx, g.MerchantID, g.BookingID)
		if err != nil {
			continue
		}
		s.scheduleAutoCharge(ctx, g, b, bookingevents.SourceSystem, "")
	}
}

// autoChargeOne prélève les frais d'une empreinte dont le prélèvement
// automatique est dû : le montant maximum, comme une tentative du personnel
// (source system). Le résultat suit le chemin habituel (finalize) ; un refus
// prévient le personnel (finalizeRefused).
func (s *Service) autoChargeOne(ctx context.Context, g *Guarantee) {
	b, err := s.repo.Booking(ctx, g.MerchantID, g.BookingID)
	if err != nil {
		s.log.Warn("booking guarantee: auto charge booking unreadable", zap.String("booking_id", g.BookingID), zap.Error(err))
		return
	}
	if !autoChargeable(b) {
		// Réservation changée depuis (client installé…) : plus rien à prélever.
		s.cancelAutoCharge(ctx, g, "booking_changed", bookingevents.SourceSystem, "")
		return
	}
	// Garde-fou : l'annonce au client doit être enregistrée. Introuvable
	// (e-mail en échec puis date non retirée, événement perdu) : plus de
	// prélèvement automatique pour cette empreinte, jamais de nouvel essai
	// d'annonce en boucle.
	announced, err := s.repo.AutoChargeAnnounced(ctx, g.MerchantID, g.BookingID, *g.AutoChargeAt)
	if err != nil {
		s.log.Warn("booking guarantee: auto charge notice unreadable, retried by the task", zap.String("booking_id", g.BookingID), zap.Error(err))
		return
	}
	if !announced {
		if err := s.repo.DisableAutoCharge(ctx, g.ID); err != nil {
			s.log.Warn("booking guarantee: unannounced auto charge not disabled", zap.String("booking_id", g.BookingID), zap.Error(err))
			return
		}
		s.alert(ctx, "guarantee_state_mismatch", diagnostics.SeverityWarn, g.MerchantID, g.BookingID,
			map[string]any{"step": "auto_charge_unannounced", "auto_charge_at": g.AutoChargeAt})
		s.logEvent(ctx, g.MerchantID, g.BookingID, bookingevents.TypeGuaranteeAutoChargeCancelled, bookingevents.SourceSystem, "",
			map[string]any{"reason": "notice_missing"})
		if s.bookings != nil {
			s.bookings.NotifyBookingChanged(g.MerchantID, g.BookingID)
		}
		return
	}
	_, err = s.charge(ctx, ChargeInput{MerchantID: g.MerchantID, BookingID: g.BookingID, AmountCents: g.MaxAmountCents()}, SourceSystem)
	var refusal *Error
	if errors.As(err, &refusal) {
		// Refus métier (déjà prélevé, délai dépassé, tentative en cours…) :
		// plus de prélèvement automatique, le personnel garde la main.
		s.cancelAutoCharge(ctx, g, refusal.Code, bookingevents.SourceSystem, "")
		return
	}
	if err != nil {
		s.log.Warn("booking guarantee: auto charge failed, retried by the task", zap.String("booking_id", g.BookingID), zap.Error(err))
		return
	}
	// Tentative faite : la suite est celle d'un prélèvement du personnel.
	if _, err := s.repo.ClearAutoCharge(ctx, g.ID); err != nil {
		s.log.Warn("booking guarantee: auto charge not cleared after attempt", zap.String("booking_id", g.BookingID), zap.Error(err))
	}
}

// notifyAutoChargeFailed : prélèvement automatique refusé. Alerte en caisse
// et e-mail à l'établissement ; le personnel décide de la suite.
func (s *Service) notifyAutoChargeFailed(ctx context.Context, g *Guarantee, a *Attempt, reason string) {
	if s.bookings != nil {
		s.bookings.NotifyGuaranteeChargeFailed(g.MerchantID, g.BookingID)
	}
	if s.mailer == nil {
		return
	}
	to, err := s.repo.MerchantAlertEmail(ctx, g.MerchantID)
	if err != nil || to == "" {
		s.log.Warn("booking guarantee: no address for the refused auto charge alert",
			zap.String("merchant_id", g.MerchantID), zap.Error(err))
		return
	}
	b, err := s.repo.Booking(ctx, g.MerchantID, g.BookingID)
	if err != nil {
		s.log.Warn("booking guarantee: refused auto charge alert without booking", zap.String("booking_id", g.BookingID), zap.Error(err))
		return
	}
	start := s.localTime(b)
	name := strings.TrimSpace(b.CustomerName)
	if name == "" {
		name = "Client"
	}
	data := mailer.BookingGuaranteeAutoChargeFailedData{
		Establishment: mailer.Establishment{ID: g.MerchantID, Name: b.MerchantName},
		MerchantName:  b.MerchantName,
		CustomerName:  name,
		CustomerPhone: b.CustomerPhone,
		CustomerEmail: b.CustomerEmail,
		BookingNumber: b.BookingNumber,
		FeeLabel:      a.FeeLabel,
		Amount:        mailer.FormatEuros(int64(a.AmountCents)),
		DateLabel:     bookingcore.FormatDateLabelFR(start),
		TimeLabel:     start.Format("15:04"),
		Reason:        reason,
		DeadlineLabel: bookingcore.FormatDateLabelFR(g.ChargeDeadline.In(start.Location())),
		BackOfficeURL: docsmode.BackOfficeURL + "/reservations/list",
	}
	if _, err := s.mailer.SendBookingGuaranteeAutoChargeFailed(to, data); err != nil {
		s.log.Warn("booking guarantee: refused auto charge alert not sent", zap.String("booking_id", g.BookingID), zap.Error(err))
	}
}
