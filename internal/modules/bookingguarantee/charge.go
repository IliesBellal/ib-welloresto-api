package bookingguarantee

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"welloresto-api/internal/diagnostics"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/infrastructure/mailer"
	stripeclient "welloresto-api/internal/infrastructure/stripe"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/modules/order_life_cycle"
	"welloresto-api/internal/utils/dbutils"

	"go.uber.org/zap"
)

// Prélèvement par le personnel (§7.2) et conclusion d'une tentative (§6.2) :
// la réponse de Stripe, le webhook et la tâche de rattrapage passent tous par
// finalize, idempotente.

// FeeOrders : commande de frais d'un prélèvement (order_life_cycle).
type FeeOrders interface {
	CreateBookingFeeOrder(ctx context.Context, in order_life_cycle.BookingFeeOrderInput) (orderID string, created bool, err error)
	RefundBookingFeeOrder(ctx context.Context, merchantID, orderID string, amountCents int64, stripeRefundRef, userID string) error
	BookingFeeReceiptPDF(ctx context.Context, merchantID, orderID, customerID, customerName string) (*order_life_cycle.BookingFeeReceipt, error)
	JournalBookingFeeReceipt(ctx context.Context, orderID, to, messageID string) error
}

// Mailer : e-mails de l'empreinte (brevo_mailer.BrevoMailer), synchrones.
type Mailer interface {
	SendBookingGuaranteeCharged(to string, data mailer.BookingGuaranteeChargedData, attachment mailer.Attachment) (string, error)
	SendBookingGuaranteePaymentLink(to string, data mailer.BookingGuaranteePaymentLinkData) (string, error)
}

// BrandResolver : habillage des e-mails aux couleurs de l'établissement
// (merchantbrand.Repository).
type BrandResolver interface {
	Resolve(ctx context.Context, merchantID, name string) mailer.MerchantBrand
}

// SMSSender : SMS compté pour l'établissement (merchantsms.Service).
type SMSSender interface {
	Send(ctx context.Context, merchantID, senderID, phoneNumber, message string) (string, error)
}

// SetFeeOrders branche la commande de frais (obligatoire pour prélever).
func (s *Service) SetFeeOrders(f FeeOrders) { s.feeOrders = f }

// SetMessaging branche l'e-mail (ticket, lien de paiement), l'habillage et
// les SMS. Chacun peut être nil : le canal correspondant est alors refusé
// (lien) ou sauté (ticket).
func (s *Service) SetMessaging(m Mailer, brands BrandResolver, sms SMSSender) {
	s.mailer, s.brands, s.sms = m, brands, sms
}

const smsSenderName = "Wello Resto"

// Refus des actions du personnel.
var (
	ErrNotChargeable = newError(http.StatusConflict, "guarantee_booking_not_chargeable",
		"Les frais ne peuvent être prélevés que pour une réservation marquée absente ou annulée tardivement.")
	ErrRequiresAction = newError(http.StatusConflict, "guarantee_requires_action",
		"La banque du client demande une validation : envoyez-lui un lien de paiement.")
	ErrAlreadyCharged = newError(http.StatusConflict, "guarantee_already_charged",
		"Les frais ont déjà été prélevés.")
	ErrGuaranteeClosed = newError(http.StatusConflict, "guarantee_closed",
		"Cette empreinte n'est plus utilisable : la carte a été libérée ou le délai est dépassé.")
	ErrDeadlinePassed = newError(http.StatusConflict, "guarantee_deadline_passed",
		"Le délai de prélèvement (7 jours après la réservation) est dépassé.")
	ErrTooManyAttempts = newError(http.StatusConflict, "guarantee_too_many_attempts",
		"Trois tentatives de prélèvement ont déjà été faites. Envoyez un lien de paiement au client.")
	ErrTooManyLinks = newError(http.StatusConflict, "guarantee_too_many_links",
		"Trois liens de paiement ont déjà été envoyés pour cette réservation.")
	ErrLinkNotNeeded = newError(http.StatusConflict, "guarantee_link_not_needed",
		"Le lien de paiement sert quand un prélèvement a été refusé ou que la banque demande une validation.")
	ErrNoEmail = newError(http.StatusUnprocessableEntity, "guarantee_no_email",
		"Le client n'a pas d'adresse e-mail.")
	ErrNoPhone = newError(http.StatusUnprocessableEntity, "guarantee_no_phone",
		"Le client n'a pas de numéro de téléphone valide.")
	ErrChannelInvalid = newError(http.StatusUnprocessableEntity, "guarantee_channel_invalid",
		"Choisissez l'envoi par e-mail ou par SMS.")
	ErrChannelUnavailable = newError(http.StatusServiceUnavailable, "guarantee_channel_unavailable",
		"Cet envoi n'est pas disponible pour le moment.")
	ErrLinkNotSent = newError(http.StatusBadGateway, "guarantee_link_not_sent",
		"Le lien n'a pas pu être envoyé. Réessayez.")
	ErrReleaseFailed = newError(http.StatusBadGateway, "guarantee_release_failed",
		"La carte n'a pas pu être libérée. Réessayez.")
	ErrNotReleasable = newError(http.StatusConflict, "guarantee_not_releasable",
		"Cette carte n'est plus enregistrée.")
	ErrNotRefundable = newError(http.StatusConflict, "guarantee_not_refundable",
		"Seuls des frais prélevés peuvent être remboursés.")
	ErrFeeOrderPending = newError(http.StatusConflict, "guarantee_fee_order_pending",
		"Le ticket des frais n'est pas encore créé. Réessayez dans quelques minutes.")
	ErrRefundFailed = newError(http.StatusBadGateway, "guarantee_refund_failed",
		"Le remboursement n'a pas pu être demandé. Réessayez.")
)

// errAmount : montant hors bornes (au moins 0,50 €, au plus max).
func errAmount(max int) *Error {
	return newError(http.StatusUnprocessableEntity, "guarantee_amount_out_of_range",
		fmt.Sprintf("Le montant doit être compris entre %s et %s.",
			mailer.FormatEuros(MinChargeCents), mailer.FormatEuros(int64(max))))
}

// Messages renvoyés au personnel après un prélèvement.
const (
	msgCharged        = "Frais prélevés."
	msgChargePending  = "Le prélèvement est en cours de vérification. Le résultat s'affichera dans quelques minutes."
	msgRequiresAction = "La banque du client demande une validation : envoyez-lui un lien de paiement."
)

func lockKey(bookingID string) string { return "booking-guarantee:" + bookingID }

// NormalizeSource : source d'une action du personnel (pos par défaut).
func NormalizeSource(source string) string {
	if strings.TrimSpace(source) == SourceBackoffice {
		return SourceBackoffice
	}
	return SourcePOS
}

// chargeableBooking : réservation absente, ou annulée tardivement. Renvoie le
// libellé des frais.
func chargeableBooking(b BookingInfo) (feeLabel string, ok bool) {
	switch bookingcore.NormalizeLegacyStatus(b.Status) {
	case bookingcore.StatusNoShow:
		return FeeLabel(false), true
	case bookingcore.StatusCancelled:
		if b.LateCancellation {
			return FeeLabel(true), true
		}
	}
	return "", false
}

// --- Prélever -----------------------------------------------------------------

// ChargeInput : prélèvement demandé par le personnel.
type ChargeInput struct {
	MerchantID  string
	BookingID   string
	AmountCents int
	Source      string
	ActorUserID string
}

// ChargeResult : réponse de POST /bookings/{id}/guarantee/charge.
type ChargeResult struct {
	Status      string `json:"status"` // charged, charge_pending, charge_failed, requires_action
	Message     string `json:"message"`
	DeclineCode string `json:"decline_code,omitempty"`
	FeeOrderID  string `json:"fee_order_id,omitempty"`
}

// Charge prélève les frais sur la carte enregistrée (§7.2).
func (s *Service) Charge(ctx context.Context, in ChargeInput) (*ChargeResult, error) {
	if s.stripe == nil || s.feeOrders == nil {
		return nil, ErrUnavailable
	}
	source := NormalizeSource(in.Source)
	var g *Guarantee
	var a *Attempt
	var b BookingInfo
	err := dbutils.RunInTxLocked(ctx, s.db, lockKey(in.BookingID), func(txCtx context.Context) error {
		var err error
		if g, err = s.repo.LockByBooking(txCtx, in.MerchantID, in.BookingID); err != nil {
			return err
		}
		if g == nil {
			return ErrNoGuarantee
		}
		if b, err = s.repo.Booking(txCtx, in.MerchantID, in.BookingID); err != nil {
			return err
		}
		label, ok := chargeableBooking(b)
		if !ok {
			return ErrNotChargeable
		}
		if err := chargeableStatus(g.Status); err != nil {
			return err
		}
		if s.now().After(g.ChargeDeadline) {
			return ErrDeadlinePassed
		}
		if in.AmountCents < MinChargeCents || in.AmountCents > g.MaxAmountCents() {
			return errAmount(g.MaxAmountCents())
		}
		n, err := s.repo.CountAttempts(txCtx, g.ID, KindOffSession)
		if err != nil {
			return err
		}
		if n >= MaxOffSessionAttempts {
			return ErrTooManyAttempts
		}
		a, err = s.repo.InsertAttempt(txCtx, Attempt{
			GuaranteeID: g.ID,
			Kind:        KindOffSession,
			AmountCents: in.AmountCents,
			FeeLabel:    label,
			ActorUserID: in.ActorUserID,
			ActorSource: source,
		})
		if errors.Is(err, ErrAttemptInProgress) {
			return ErrChargeInProgress
		}
		if err != nil {
			return err
		}
		moved, err := s.repo.Transition(txCtx, g.ID, []string{StatusActive, StatusChargeFailed}, StatusChargePending)
		if err != nil {
			return err
		}
		if !moved {
			return ErrChargeInProgress
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.logEvent(ctx, in.MerchantID, in.BookingID, bookingevents.TypeGuaranteeChargeAttempted, source, in.ActorUserID,
		map[string]any{"amount_cents": a.AmountCents, "attempt_no": a.AttemptNo, "fee_label": a.FeeLabel})
	if s.bookings != nil {
		s.bookings.NotifyBookingChanged(in.MerchantID, in.BookingID)
	}

	res, err := s.stripe.ChargeGuarantee(ctx, s.chargeParams(g, a, b))
	if err != nil {
		// Résultat inconnu (délai, réseau) : la tâche de rattrapage relira
		// Stripe avec la même clé d'idempotence.
		s.log.Warn("booking guarantee: charge outcome unknown, left to the reconcile task",
			zap.String("booking_id", in.BookingID), zap.Int64("attempt_id", a.ID), zap.Error(err))
		return &ChargeResult{Status: StatusChargePending, Message: msgChargePending}, nil
	}
	return s.finalize(ctx, a.ID, res, source)
}

// chargeableStatus : refus selon le statut de l'empreinte.
func chargeableStatus(status string) error {
	switch status {
	case StatusActive, StatusChargeFailed:
		return nil
	case StatusChargePending:
		return ErrChargeInProgress
	case StatusRequiresAction:
		return ErrRequiresAction
	case StatusCharged, StatusRefunded, StatusDisputed:
		return ErrAlreadyCharged
	default:
		return ErrGuaranteeClosed
	}
}

// chargeParams : paramètres du PaymentIntent d'une tentative, toujours les
// mêmes pour une tentative (la tâche de rattrapage les renvoie avec la même
// clé d'idempotence).
func (s *Service) chargeParams(g *Guarantee, a *Attempt, b BookingInfo) stripeclient.GuaranteeCharge {
	md := s.metadata(g)
	md["attempt_id"] = strconv.FormatInt(a.ID, 10)
	return stripeclient.GuaranteeCharge{
		AccountID:       g.StripeAccountID,
		CustomerID:      g.StripeCustomerID,
		PaymentMethodID: g.PaymentMethodID,
		AmountCents:     int64(a.AmountCents),
		Description:     fmt.Sprintf("%s — %s — réservation %s", a.FeeLabel, b.MerchantName, b.BookingNumber),
		IdempotencyKey:  fmt.Sprintf("bkg-guarantee-%s-%d", g.BookingID, a.AttemptNo),
		Metadata:        md,
	}
}

// --- Conclusion d'une tentative -------------------------------------------------

// finalize applique le résultat d'un PaymentIntent à une tentative. Sans
// effet s'il a déjà été appliqué.
func (s *Service) finalize(ctx context.Context, attemptID int64, res stripeclient.GuaranteeChargeResult, source string) (*ChargeResult, error) {
	a, err := s.repo.AttemptByID(ctx, attemptID)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, fmt.Errorf("booking guarantee: attempt %d not found", attemptID)
	}
	g, err := s.repo.ByID(ctx, a.GuaranteeID)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, fmt.Errorf("booking guarantee: guarantee %d not found", a.GuaranteeID)
	}
	if res.PaymentIntentID != "" && a.PaymentIntentID == "" {
		if err := s.repo.SetAttemptStripeRefs(ctx, a.ID, res.PaymentIntentID, ""); err != nil {
			s.log.Warn("booking guarantee: payment intent not recorded", zap.Int64("attempt_id", a.ID), zap.Error(err))
		}
		a.PaymentIntentID = res.PaymentIntentID
	}
	switch res.Status {
	case stripeclient.GuaranteeChargeSucceeded:
		return s.finalizeSucceeded(ctx, g, a, res.PaymentIntentID, source)
	case stripeclient.GuaranteeChargeRequiresAction, stripeclient.GuaranteeChargeFailed:
		if a.Kind == KindPaymentLink {
			// Sur la page de paiement, le client peut réessayer : seul le
			// paiement réussi conclut un lien.
			return &ChargeResult{Status: g.Status, Message: msgChargePending}, nil
		}
		return s.finalizeRefused(ctx, g, a, res, source)
	default:
		return &ChargeResult{Status: StatusChargePending, Message: msgChargePending}, nil
	}
}

// finalizeRefused : refus de la carte, ou validation demandée par la banque.
func (s *Service) finalizeRefused(ctx context.Context, g *Guarantee, a *Attempt, res stripeclient.GuaranteeChargeResult, source string) (*ChargeResult, error) {
	attemptStatus, guaranteeStatus, message := AttemptFailed, StatusChargeFailed, DeclineMessage(res.DeclineCode)
	code := res.DeclineCode
	if res.Status == stripeclient.GuaranteeChargeRequiresAction {
		attemptStatus, guaranteeStatus, message = AttemptRequiresAction, StatusRequiresAction, msgRequiresAction
		if code == "" {
			code = "authentication_required"
		}
	}
	var first bool
	err := dbutils.RunInTxLocked(ctx, s.db, lockKey(g.BookingID), func(txCtx context.Context) error {
		ok, err := s.repo.FinishAttempt(txCtx, a.ID, []string{AttemptPending}, attemptStatus, code, res.Message)
		if err != nil || !ok {
			return err
		}
		first = true
		_, err = s.repo.Transition(txCtx, g.ID, []string{StatusChargePending}, guaranteeStatus)
		return err
	})
	if err != nil {
		return nil, err
	}
	if first {
		s.logEvent(ctx, g.MerchantID, g.BookingID, bookingevents.TypeGuaranteeChargeFailed, source, "",
			map[string]any{"amount_cents": a.AmountCents, "attempt_no": a.AttemptNo, "decline_code": code})
		if s.bookings != nil {
			s.bookings.NotifyBookingChanged(g.MerchantID, g.BookingID)
		}
	}
	return &ChargeResult{Status: guaranteeStatus, Message: message, DeclineCode: code}, nil
}

// finalizeSucceeded : l'argent est encaissé. Tentative réussie, empreinte
// prélevée (même libérée ou expirée entre-temps : l'argent doit être
// enregistré), puis commande de frais, frais Stripe et e-mail au client.
func (s *Service) finalizeSucceeded(ctx context.Context, g *Guarantee, a *Attempt, paymentIntentID, source string) (*ChargeResult, error) {
	if paymentIntentID == "" {
		paymentIntentID = a.PaymentIntentID
	}
	var first, mismatch bool
	err := dbutils.RunInTxLocked(ctx, s.db, lockKey(g.BookingID), func(txCtx context.Context) error {
		ok, err := s.repo.FinishAttempt(txCtx, a.ID,
			[]string{AttemptPending, AttemptFailed, AttemptRequiresAction, AttemptCanceled}, AttemptSucceeded, "", "")
		if err != nil || !ok {
			return err
		}
		first = true
		if paymentIntentID != "" {
			if err := s.repo.SetAttemptStripeRefs(txCtx, a.ID, paymentIntentID, ""); err != nil {
				return err
			}
		}
		moved, err := s.repo.Transition(txCtx, g.ID,
			[]string{StatusChargePending, StatusRequiresAction, StatusChargeFailed, StatusActive, StatusReleased, StatusExpired},
			StatusCharged, set{"charged_amount_cents", a.AmountCents})
		mismatch = !moved
		return err
	})
	if err != nil {
		return nil, err
	}
	a.PaymentIntentID = paymentIntentID
	if first {
		s.logEvent(ctx, g.MerchantID, g.BookingID, bookingevents.TypeGuaranteeCharged, source, "",
			map[string]any{"amount_cents": a.AmountCents, "attempt_no": a.AttemptNo, "kind": a.Kind})
		if mismatch || g.Status == StatusReleased || g.Status == StatusExpired {
			s.alert(ctx, "guarantee_state_mismatch", diagnostics.SeverityWarn, g.MerchantID, g.BookingID,
				map[string]any{"step": "charged", "guarantee_status": g.Status, "attempt_id": a.ID})
		}
	}
	orderID := s.ensureFeeOrder(ctx, g, a)
	if s.bookings != nil && first {
		s.bookings.NotifyBookingChanged(g.MerchantID, g.BookingID)
	}
	return &ChargeResult{Status: StatusCharged, Message: msgCharged, FeeOrderID: orderID}, nil
}

// ensureFeeOrder crée (ou retrouve) la commande de frais d'une tentative
// réussie et la rattache. Au premier rattachement : frais Stripe et e-mail au
// client. Échec : alerte, la tâche de rattrapage réessaie toutes les 10 min ;
// jamais de remboursement automatique (§8.1). Renvoie la commande ("" sinon).
func (s *Service) ensureFeeOrder(ctx context.Context, g *Guarantee, a *Attempt) string {
	if a.FeeOrderID != "" {
		return a.FeeOrderID
	}
	if s.feeOrders == nil || a.PaymentIntentID == "" {
		return ""
	}
	b, err := s.repo.Booking(ctx, g.MerchantID, g.BookingID)
	if err != nil {
		s.orderFailed(ctx, g, a, err)
		return ""
	}
	actor := a.ActorUserID
	if a.Kind == KindPaymentLink || actor == "" {
		actor = models.StripeWebhookUserID
	}
	in := order_life_cycle.BookingFeeOrderInput{
		MerchantID:      g.MerchantID,
		BookingID:       g.BookingID,
		FeeLabel:        a.FeeLabel,
		AmountCents:     int64(a.AmountCents),
		PaymentIntentID: a.PaymentIntentID,
		ActorUserID:     actor,
	}
	if strings.TrimSpace(b.CustomerID) != "" {
		id := b.CustomerID
		in.CustomerID = &id
	}
	if strings.TrimSpace(b.CustomerEmail) != "" {
		email := strings.TrimSpace(b.CustomerEmail)
		in.CustomerEmail = &email
	}
	orderID, _, err := s.feeOrders.CreateBookingFeeOrder(ctx, in)
	if err != nil {
		s.orderFailed(ctx, g, a, err)
		return ""
	}
	linked, err := s.repo.SetAttemptFeeOrder(ctx, a.ID, g.ID, orderID)
	if err != nil {
		// La commande existe ; le rattachement sera refait par la tâche
		// (création idempotente par PaymentIntent).
		s.log.Warn("booking guarantee: fee order not linked", zap.String("order_id", orderID), zap.Error(err))
		return orderID
	}
	if linked {
		s.recordStripeFees(ctx, g, a)
		s.sendReceipt(ctx, g, a, b, orderID)
	}
	return orderID
}

func (s *Service) orderFailed(ctx context.Context, g *Guarantee, a *Attempt, err error) {
	s.log.Error("booking guarantee: fee order not created", zap.String("booking_id", g.BookingID),
		zap.Int64("attempt_id", a.ID), zap.Error(err))
	s.alert(ctx, "guarantee_order_creation_failed", diagnostics.SeverityError, g.MerchantID, g.BookingID,
		map[string]any{"attempt_id": a.ID, "payment_intent_id": a.PaymentIntentID, "error": err.Error()})
}

// recordStripeFees : frais Stripe du paiement, au mieux (comme pos_qr.go).
func (s *Service) recordStripeFees(ctx context.Context, g *Guarantee, a *Attempt) {
	wr, stripeFees, total, err := s.stripe.PaymentFees(g.StripeAccountID, a.PaymentIntentID)
	if err == nil {
		err = s.repo.UpdatePaymentFees(ctx, a.PaymentIntentID, wr, stripeFees, total)
	}
	if err != nil {
		// Souvent pas encore disponibles : la tâche de rattrapage les relit.
		s.log.Debug("booking guarantee: stripe fees not recorded yet", zap.String("payment_intent_id", a.PaymentIntentID), zap.Error(err))
	}
}

// sendReceipt : e-mail au client avec le ticket PDF (§8.4). Un échec ne
// change rien d'autre : événement et diagnostic en warn.
func (s *Service) sendReceipt(ctx context.Context, g *Guarantee, a *Attempt, b BookingInfo, orderID string) {
	to := strings.TrimSpace(b.CustomerEmail)
	if to == "" || s.mailer == nil {
		return
	}
	fail := func(step string, err error) {
		s.log.Warn("booking guarantee: receipt e-mail not sent", zap.String("booking_id", g.BookingID), zap.String("step", step), zap.Error(err))
		s.logEvent(ctx, g.MerchantID, g.BookingID, bookingevents.TypeGuaranteeReceiptEmailFailed, SourceSystem, "",
			map[string]any{"fee_order_id": orderID, "step": step})
		s.alert(ctx, "guarantee_receipt_email_failed", diagnostics.SeverityWarn, g.MerchantID, g.BookingID,
			map[string]any{"fee_order_id": orderID, "step": step, "error": err.Error()})
	}
	receipt, err := s.feeOrders.BookingFeeReceiptPDF(ctx, g.MerchantID, orderID, b.CustomerID, b.CustomerName)
	if err != nil {
		fail("pdf", err)
		return
	}
	start := s.localTime(b)
	data := mailer.BookingGuaranteeChargedData{
		Brand:         s.brand(ctx, g.MerchantID, b.MerchantName),
		MerchantName:  b.MerchantName,
		CustomerName:  b.CustomerName,
		FeeLabel:      a.FeeLabel,
		Amount:        mailer.FormatEuros(int64(a.AmountCents)),
		DateLabel:     bookingcore.FormatDateLabelFR(start),
		TimeLabel:     start.Format("15:04"),
		Card:          CardLabel(g.CardBrand, g.CardLast4),
		PolicyText:    g.PolicyText,
		ReceiptNumber: receipt.ReceiptNumber,
	}
	if g.CardLast4 == "" {
		data.Card = ""
	}
	messageID, err := s.mailer.SendBookingGuaranteeCharged(to, data, mailer.Attachment{
		Name:    receipt.FileName,
		Content: receipt.PDF,
	})
	if err != nil {
		fail("send", err)
		return
	}
	if err := s.feeOrders.JournalBookingFeeReceipt(ctx, orderID, to, messageID); err != nil {
		s.log.Warn("booking guarantee: receipt not journaled", zap.String("order_id", orderID), zap.Error(err))
	}
}

func (s *Service) brand(ctx context.Context, merchantID, name string) mailer.MerchantBrand {
	if s.brands == nil {
		return mailer.NewMerchantBrand(name, "", "", "")
	}
	return s.brands.Resolve(ctx, merchantID, name)
}

// localTime : début de la réservation à l'heure de l'établissement.
func (s *Service) localTime(b BookingInfo) time.Time {
	tz := strings.TrimSpace(b.Timezone)
	if tz == "" {
		tz = "Europe/Paris"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc, _ = time.LoadLocation("Europe/Paris")
	}
	if loc == nil {
		return b.StartAt
	}
	return b.StartAt.In(loc)
}

// --- Lien de paiement -----------------------------------------------------------

// Canaux d'envoi du lien de paiement.
const (
	ChannelEmail = "email"
	ChannelSMS   = "sms"
)

// PaymentLinkInput : lien demandé par le personnel.
type PaymentLinkInput struct {
	MerchantID  string
	BookingID   string
	AmountCents int
	Channel     string
	Source      string
	ActorUserID string
}

// PaymentLinkResult : réponse de POST /bookings/{id}/guarantee/payment-link.
type PaymentLinkResult struct {
	Status    string    `json:"status"` // sent
	ExpiresAt time.Time `json:"expires_at"`
}

// SendPaymentLink envoie au client un lien de paiement des frais (§7.3), quand
// sa banque demande une validation ou après un refus. Le paiement conclut par
// le webhook.
func (s *Service) SendPaymentLink(ctx context.Context, in PaymentLinkInput) (*PaymentLinkResult, error) {
	if s.stripe == nil || s.feeOrders == nil {
		return nil, ErrUnavailable
	}
	source := NormalizeSource(in.Source)
	switch in.Channel {
	case ChannelEmail:
		if s.mailer == nil {
			return nil, ErrChannelUnavailable
		}
	case ChannelSMS:
		if s.sms == nil {
			return nil, ErrChannelUnavailable
		}
	default:
		return nil, ErrChannelInvalid
	}
	var g *Guarantee
	var a *Attempt
	var b BookingInfo
	var phone string
	err := dbutils.RunInTxLocked(ctx, s.db, lockKey(in.BookingID), func(txCtx context.Context) error {
		var err error
		if g, err = s.repo.LockByBooking(txCtx, in.MerchantID, in.BookingID); err != nil {
			return err
		}
		if g == nil {
			return ErrNoGuarantee
		}
		if b, err = s.repo.Booking(txCtx, in.MerchantID, in.BookingID); err != nil {
			return err
		}
		label, ok := chargeableBooking(b)
		if !ok {
			return ErrNotChargeable
		}
		switch g.Status {
		case StatusRequiresAction, StatusChargeFailed:
		case StatusActive:
			return ErrLinkNotNeeded
		default:
			if err := chargeableStatus(g.Status); err != nil {
				return err
			}
		}
		if s.now().After(g.ChargeDeadline) {
			return ErrDeadlinePassed
		}
		if in.AmountCents < MinChargeCents || in.AmountCents > g.MaxAmountCents() {
			return errAmount(g.MaxAmountCents())
		}
		switch in.Channel {
		case ChannelEmail:
			if strings.TrimSpace(b.CustomerEmail) == "" {
				return ErrNoEmail
			}
		case ChannelSMS:
			if phone = normalizePhone(b.CustomerPhone); phone == "" {
				return ErrNoPhone
			}
		}
		n, err := s.repo.CountAttempts(txCtx, g.ID, KindPaymentLink)
		if err != nil {
			return err
		}
		if n >= MaxPaymentLinks {
			return ErrTooManyLinks
		}
		a, err = s.repo.InsertAttempt(txCtx, Attempt{
			GuaranteeID: g.ID,
			Kind:        KindPaymentLink,
			AmountCents: in.AmountCents,
			FeeLabel:    label,
			ActorUserID: in.ActorUserID,
			ActorSource: source,
		})
		if errors.Is(err, ErrAttemptInProgress) {
			return ErrChargeInProgress
		}
		return err
	})
	if err != nil {
		return nil, err
	}

	expiresAt := s.now().Add(PaymentLinkLifetime)
	md := s.metadata(g)
	md["attempt_id"] = strconv.FormatInt(a.ID, 10)
	page := s.bookingPageURL(b)
	sessionID, url, err := s.stripe.CreateGuaranteePaymentLink(ctx, stripeclient.GuaranteePaymentLink{
		AccountID:   g.StripeAccountID,
		CustomerID:  g.StripeCustomerID,
		AmountCents: int64(a.AmountCents),
		Label:       fmt.Sprintf("%s — %s", a.FeeLabel, b.MerchantName),
		SuccessURL:  page + "?guarantee=paid",
		CancelURL:   page,
		ExpiresAt:   expiresAt,
		Metadata:    md,
	})
	if err != nil {
		s.cancelLinkAttempt(ctx, g, a, "", "création du lien refusée par Stripe")
		s.log.Warn("booking guarantee: payment link not created", zap.String("booking_id", g.BookingID), zap.Error(err))
		return nil, ErrStripeUnavailable
	}
	if err := s.repo.SetAttemptStripeRefs(ctx, a.ID, "", sessionID); err != nil {
		s.cancelLinkAttempt(ctx, g, a, sessionID, "session non enregistrée")
		return nil, ErrUnavailable
	}

	start := s.localTime(b)
	amount := mailer.FormatEuros(int64(a.AmountCents))
	switch in.Channel {
	case ChannelEmail:
		loc := start.Location()
		_, err = s.mailer.SendBookingGuaranteePaymentLink(strings.TrimSpace(b.CustomerEmail), mailer.BookingGuaranteePaymentLinkData{
			Brand:        s.brand(ctx, g.MerchantID, b.MerchantName),
			MerchantName: b.MerchantName,
			CustomerName: b.CustomerName,
			FeeLabel:     a.FeeLabel,
			Amount:       amount,
			DateLabel:    bookingcore.FormatDateLabelFR(start),
			TimeLabel:    start.Format("15:04"),
			PaymentURL:   url,
			ExpiresLabel: expiresAt.In(loc).Format("02/01/2006 à 15:04"),
			PolicyText:   g.PolicyText,
		})
	case ChannelSMS:
		// Lien court : la page de la réservation, qui ouvre la page de
		// paiement (l'adresse Stripe compterait pour plusieurs SMS).
		link := url
		if b.MerchantSlug != "" {
			link = page + "?guarantee=pay"
		}
		text := fmt.Sprintf("%s : %s de %s pour votre réservation du %s. Réglez-les ici (lien valable 24 h) : %s",
			b.MerchantName, lowerFirst(a.FeeLabel), amount, start.Format("02/01"), link)
		_, err = s.sms.Send(ctx, g.MerchantID, smsSenderName, phone, text)
	}
	if err != nil {
		s.cancelLinkAttempt(ctx, g, a, sessionID, "envoi au client échoué")
		s.log.Warn("booking guarantee: payment link not sent", zap.String("booking_id", g.BookingID),
			zap.String("channel", in.Channel), zap.Error(err))
		return nil, ErrLinkNotSent
	}
	s.logEvent(ctx, g.MerchantID, g.BookingID, bookingevents.TypeGuaranteePaymentLinkSent, source, in.ActorUserID,
		map[string]any{"amount_cents": a.AmountCents, "attempt_no": a.AttemptNo, "channel": in.Channel})
	if s.bookings != nil {
		s.bookings.NotifyBookingChanged(g.MerchantID, g.BookingID)
	}
	return &PaymentLinkResult{Status: "sent", ExpiresAt: expiresAt}, nil
}

// cancelLinkAttempt : lien jamais parvenu au client. Session fermée (au
// mieux), tentative annulée : le personnel peut en envoyer un autre.
func (s *Service) cancelLinkAttempt(ctx context.Context, g *Guarantee, a *Attempt, sessionID, reason string) {
	if sessionID != "" {
		if err := s.stripe.ExpireCheckoutSession(ctx, g.StripeAccountID, sessionID); err != nil {
			s.log.Warn("booking guarantee: payment link session not expired", zap.String("session_id", sessionID), zap.Error(err))
		}
	}
	if _, err := s.repo.FinishAttempt(ctx, a.ID, []string{AttemptPending}, AttemptCanceled, "", reason); err != nil {
		s.log.Warn("booking guarantee: payment link attempt not cancelled", zap.Int64("attempt_id", a.ID), zap.Error(err))
	}
}

// lowerFirst : « Frais de… » → « frais de… » au milieu d'une phrase.
func lowerFirst(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	return strings.ToLower(string(r[0])) + string(r[1:])
}

var internationalPhone = regexp.MustCompile(`^\+[0-9]{8,15}$`)

// normalizePhone : numéro au format international, "" s'il n'est pas valide.
func normalizePhone(phone string) string {
	if strings.TrimSpace(phone) == "" {
		return ""
	}
	n := helpers.NormalizePhoneNumber(phone, "FR")
	if !internationalPhone.MatchString(n) {
		return ""
	}
	return n
}

// bookingPageURL : page publique de la réservation.
func (s *Service) bookingPageURL(b BookingInfo) string {
	base := s.reservationBaseURL
	if base == "" {
		base = "https://reservation.welloresto.fr"
	}
	if b.MerchantSlug == "" {
		return base
	}
	return fmt.Sprintf("%s/restaurant/%s/booking/%s", base, b.MerchantSlug, b.BookingNumber)
}

// --- Libérer ------------------------------------------------------------------

// ReleaseInput : libération demandée par le personnel.
type ReleaseInput struct {
	MerchantID  string
	BookingID   string
	Reason      string // texte libre du personnel, facultatif
	Source      string
	ActorUserID string
}

// Release libère la carte à la demande du personnel (§7.4).
func (s *Service) Release(ctx context.Context, in ReleaseInput) (*Detail, error) {
	if s.stripe == nil {
		return nil, ErrUnavailable
	}
	g, err := s.repo.ByBooking(ctx, in.MerchantID, in.BookingID)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, ErrNoGuarantee
	}
	switch g.Status {
	case StatusActive, StatusChargeFailed, StatusRequiresAction:
	case StatusChargePending:
		return nil, ErrChargeInProgress
	case StatusCharged, StatusRefunded, StatusDisputed:
		return nil, ErrAlreadyCharged
	default:
		return nil, ErrNotReleasable
	}
	ok, err := s.release(ctx, g, ReleasedStaff, NormalizeSource(in.Source), in.ActorUserID, truncate(strings.TrimSpace(in.Reason), 200))
	if err != nil {
		s.log.Warn("booking guarantee: staff release failed", zap.String("booking_id", in.BookingID), zap.Error(err))
		return nil, ErrReleaseFailed
	}
	if !ok {
		// Un lien payé entre-temps a été enregistré, ou un autre poste a agi.
		if g, err = s.repo.ByBooking(ctx, in.MerchantID, in.BookingID); err == nil && g != nil && g.Status == StatusCharged {
			return nil, ErrAlreadyCharged
		}
		return nil, ErrNotReleasable
	}
	return s.Detail(ctx, in.MerchantID, in.BookingID)
}

// --- Rembourser -----------------------------------------------------------------

// RefundInput : remboursement demandé par le personnel.
type RefundInput struct {
	MerchantID  string
	BookingID   string
	AmountCents int
	Reason      string
	Source      string
	ActorUserID string
}

// RefundResult : réponse de POST /bookings/{id}/guarantee/refund. L'avoir est
// émis à la réception du webhook charge.refunded (§8.3).
type RefundResult struct {
	Status string `json:"status"` // refund_pending
}

// Refund demande à Stripe le remboursement de tout ou partie des frais.
func (s *Service) Refund(ctx context.Context, in RefundInput) (*RefundResult, error) {
	if s.stripe == nil {
		return nil, ErrUnavailable
	}
	g, err := s.repo.ByBooking(ctx, in.MerchantID, in.BookingID)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, ErrNoGuarantee
	}
	if g.Status != StatusCharged || g.ChargedAmountCents == nil {
		return nil, ErrNotRefundable
	}
	refundable := *g.ChargedAmountCents - g.RefundedAmountCents
	if in.AmountCents < 1 || in.AmountCents > refundable {
		return nil, newError(http.StatusUnprocessableEntity, "guarantee_amount_out_of_range",
			fmt.Sprintf("Le montant à rembourser doit être compris entre 0,01 € et %s.", mailer.FormatEuros(int64(refundable))))
	}
	a, err := s.repo.SucceededAttempt(ctx, g.ID)
	if err != nil {
		return nil, err
	}
	if a == nil || a.PaymentIntentID == "" {
		return nil, ErrNotRefundable
	}
	if a.FeeOrderID == "" {
		return nil, ErrFeeOrderPending
	}
	source := NormalizeSource(in.Source)
	md := s.metadata(g)
	md["attempt_id"] = strconv.FormatInt(a.ID, 10)
	// Même clé pour un double clic (même cumul, même montant) : un seul
	// remboursement chez Stripe.
	key := fmt.Sprintf("bkg-guarantee-refund-%s-%d-%d", g.BookingID, g.RefundedAmountCents, in.AmountCents)
	refundID, err := s.stripe.RefundGuaranteeCharge(ctx, g.StripeAccountID, a.PaymentIntentID, int64(in.AmountCents), key, md)
	if err != nil {
		s.log.Warn("booking guarantee: refund not requested", zap.String("booking_id", g.BookingID), zap.Error(err))
		return nil, ErrRefundFailed
	}
	s.logEvent(ctx, g.MerchantID, g.BookingID, bookingevents.TypeGuaranteeRefundRequested, source, in.ActorUserID,
		map[string]any{"amount_cents": in.AmountCents, "refund_id": refundID, "reason": truncate(strings.TrimSpace(in.Reason), 200)})
	return &RefundResult{Status: "refund_pending"}, nil
}

// --- Fiche de l'empreinte -------------------------------------------------------

// Detail : réponse de GET /bookings/{id}/guarantee.
type Detail struct {
	Guarantee        *Guarantee `json:"guarantee"`
	Card             string     `json:"card,omitempty"`
	BookingStatus    string     `json:"booking_status"`
	LateCancellation bool       `json:"late_cancellation"`
	// CancelWouldBeLate : annuler maintenant serait une annulation tardive
	// (carte enregistrée, délai gratuit dépassé) ; la caisse pose alors la
	// question « Annulation tardive ? » (§7.5).
	CancelWouldBeLate bool          `json:"cancel_would_be_late"`
	FeeLabel          string        `json:"fee_label,omitempty"`
	MaxAmountCents    int           `json:"max_amount_cents"`
	RefundableCents   int           `json:"refundable_cents"`
	CanCharge         bool          `json:"can_charge"`
	CanSendLink       bool          `json:"can_send_link"`
	CanRelease        bool          `json:"can_release"`
	CanRefund         bool          `json:"can_refund"`
	Attempts          []Attempt     `json:"attempts"`
	History           []HistoryItem `json:"history"`
}

// Detail : empreinte d'une réservation, ses tentatives, son historique et les
// actions possibles.
func (s *Service) Detail(ctx context.Context, merchantID, bookingID string) (*Detail, error) {
	g, err := s.repo.ByBooking(ctx, merchantID, bookingID)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, ErrNoGuarantee
	}
	b, err := s.repo.Booking(ctx, merchantID, bookingID)
	if err != nil {
		return nil, err
	}
	attempts, err := s.repo.Attempts(ctx, g.ID)
	if err != nil {
		return nil, err
	}
	history, err := s.repo.History(ctx, merchantID, bookingID)
	if err != nil {
		s.log.Warn("booking guarantee: history unavailable", zap.String("booking_id", bookingID), zap.Error(err))
		history = []HistoryItem{}
	}
	d := &Detail{
		Guarantee:        g,
		BookingStatus:    bookingcore.NormalizeLegacyStatus(b.Status),
		LateCancellation: b.LateCancellation,
		MaxAmountCents:   g.MaxAmountCents(),
		Attempts:         attempts,
		History:          history,
	}
	if g.CardLast4 != "" {
		d.Card = CardLabel(g.CardBrand, g.CardLast4)
	}
	pending := false
	offSession, links := 0, 0
	for _, a := range attempts {
		if a.Status == AttemptPending {
			pending = true
		}
		switch a.Kind {
		case KindOffSession:
			offSession++
		case KindPaymentLink:
			links++
		}
	}
	d.CancelWouldBeLate = s.isLate(g, b, s.now())
	label, chargeable := chargeableBooking(b)
	inTime := !s.now().After(g.ChargeDeadline)
	if chargeable {
		d.FeeLabel = label
	}
	ready := s.stripe != nil && s.feeOrders != nil
	d.CanCharge = ready && chargeable && inTime && !pending && offSession < MaxOffSessionAttempts &&
		(g.Status == StatusActive || g.Status == StatusChargeFailed)
	d.CanSendLink = ready && chargeable && inTime && !pending && links < MaxPaymentLinks &&
		(g.Status == StatusRequiresAction || g.Status == StatusChargeFailed)
	d.CanRelease = s.stripe != nil && !pending &&
		(g.Status == StatusActive || g.Status == StatusChargeFailed || g.Status == StatusRequiresAction)
	if g.Status == StatusCharged && g.ChargedAmountCents != nil {
		d.RefundableCents = *g.ChargedAmountCents - g.RefundedAmountCents
		d.CanRefund = s.stripe != nil && d.RefundableCents > 0 && g.FeeOrderID != ""
	}
	return d, nil
}

// ToProcess : liste « Empreintes à traiter » (§7.1).
func (s *Service) ToProcess(ctx context.Context, merchantID string) ([]ToProcessItem, error) {
	return s.repo.ToProcess(ctx, merchantID, s.now())
}
