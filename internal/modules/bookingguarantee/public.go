package bookingguarantee

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"welloresto-api/internal/diagnostics"
	stripeclient "welloresto-api/internal/infrastructure/stripe"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/modules/bookings"
	"welloresto-api/internal/utils/dbutils"

	"go.uber.org/zap"
)

// Parcours du client sur le site de réservation (§5) : la réservation est
// créée « awaiting_guarantee » avec son empreinte « awaiting » dans la
// transaction de réservation, puis, après le COMMIT, la session Stripe
// d'enregistrement de carte est créée. Stripe indisponible : la réservation
// suit son cours sans empreinte (D5).

// Bookings : ce que le module demande aux réservations (bookings.BookingsService).
type Bookings interface {
	ResolveAwaitingGuarantee(ctx context.Context, merchantID, bookingID string) (status string, changed bool, err error)
	CancelAbandonedGuarantee(ctx context.Context, merchantID, bookingID string) (bool, error)
	NotifyGuaranteeResolved(ctx context.Context, merchantID, bookingID string, g bookings.GuaranteeConfirmation)
	NotifyBookingChanged(merchantID, bookingID string)
	NotifyGuaranteeChargeFailed(merchantID, bookingID string)
}

// SetBookings branche les réservations (obligatoire en production).
func (s *Service) SetBookings(b Bookings) {
	s.bookings = b
}

// SetReservationBaseURL : racine du site de réservation
// (PUBLIC_RESERVATION_BASE_URL), pour l'adresse de retour de Stripe.
func (s *Service) SetReservationBaseURL(baseURL string) {
	s.reservationBaseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
}

// PublicConfig : bloc « guarantee » de GET /rsv/{slug}/open-hours (absent si
// l'empreinte n'est pas demandée).
type PublicConfig struct {
	Enabled               bool `json:"enabled"`
	AmountPerPersonCents  int  `json:"amount_per_person_cents"`
	MinPartySize          int  `json:"min_party_size"`
	FreeCancellationHours int  `json:"free_cancellation_hours"`
	// AutoCharge : le texte annoncera le prélèvement automatique, AutoChargeDelayDays
	// jours après la réservation (§19).
	AutoCharge          bool `json:"auto_charge"`
	AutoChargeDelayDays int  `json:"auto_charge_delay_days"`
}

// Requirement : empreinte demandée pour une réservation en ligne.
type Requirement struct {
	AmountPerPersonCents  int
	FreeCancellationHours int
	PartySize             int
	StripeAccountID       string
	// AutoCharge : prélèvement automatique annoncé dans PolicyText (§19).
	AutoCharge bool
	PolicyText string
}

// activeSettings : réglages si l'empreinte est activée, compte Stripe
// enregistré. Réglages illisibles (migration absente) : désactivée, journalisé
// une fois.
func (s *Service) activeSettings(ctx context.Context, merchantID string) (Settings, string, bool) {
	if s.stripe == nil || s.bookings == nil {
		return Settings{}, "", false
	}
	st, err := s.repo.GetSettings(ctx, merchantID)
	if err != nil {
		s.settingsWarnOnce.Do(func() {
			s.log.Warn("booking guarantee: settings unreadable, guarantee disabled", zap.Error(err))
		})
		return Settings{}, "", false
	}
	if !st.Enabled || st.AmountPerPersonCents == nil || *st.AmountPerPersonCents < MinAmountPerPersonCents {
		return Settings{}, "", false
	}
	accountID, err := s.repo.StripeAccountID(ctx, merchantID)
	if err != nil || accountID == "" {
		return Settings{}, "", false
	}
	return st, accountID, true
}

// PublicConfig : réglages publics de l'empreinte (nil si désactivée).
func (s *Service) PublicConfig(ctx context.Context, merchantID string) *PublicConfig {
	st, _, ok := s.activeSettings(ctx, merchantID)
	if !ok {
		return nil
	}
	return &PublicConfig{
		Enabled:               true,
		AmountPerPersonCents:  *st.AmountPerPersonCents,
		MinPartySize:          st.MinPartySize,
		FreeCancellationHours: st.FreeCancellationHours,
		AutoCharge:            st.AutoCharge,
		AutoChargeDelayDays:   AutoChargeDelayDays,
	}
}

// Requirement : empreinte demandée pour partySize couverts (nil sinon).
func (s *Service) Requirement(ctx context.Context, merchantID string, partySize int) *Requirement {
	st, accountID, ok := s.activeSettings(ctx, merchantID)
	if !ok || partySize < st.MinPartySize {
		return nil
	}
	return &Requirement{
		AmountPerPersonCents:  *st.AmountPerPersonCents,
		FreeCancellationHours: st.FreeCancellationHours,
		PartySize:             partySize,
		StripeAccountID:       accountID,
		AutoCharge:            st.AutoCharge,
		PolicyText:            PolicyText(*st.AmountPerPersonCents, st.FreeCancellationHours, partySize, st.AutoCharge),
	}
}

// AwaitingInput : empreinte à créer avec la réservation.
type AwaitingInput struct {
	MerchantID  string
	BookingID   string
	StartAt     time.Time
	Requirement *Requirement
	// FallbackStatus : statut donné à la réservation si l'empreinte ne peut
	// pas être enregistrée (confirmed ou pending).
	FallbackStatus string
}

// CreateAwaiting enregistre l'empreinte dans la transaction de création de la
// réservation (point de sauvegarde : un échec ne la rend pas inutilisable).
// Faux si elle n'a pas pu l'être : la réservation est alors passée au statut
// de repli, sans empreinte, et l'équipe est alertée.
func (s *Service) CreateAwaiting(txCtx context.Context, in AwaitingInput) bool {
	ctx := dbutils.WithSavepoints(txCtx)
	err := dbutils.Isolated(ctx, func() error {
		id, err := s.repo.InsertAwaiting(ctx, Guarantee{
			BookingID:             in.BookingID,
			MerchantID:            in.MerchantID,
			AmountPerPersonCents:  in.Requirement.AmountPerPersonCents,
			PartySize:             in.Requirement.PartySize,
			FreeCancellationHours: in.Requirement.FreeCancellationHours,
			PolicyText:            in.Requirement.PolicyText,
			StripeAccountID:       in.Requirement.StripeAccountID,
			ChargeDeadline:        in.StartAt.Add(GuaranteeChargeWindow),
		})
		if err != nil || !in.Requirement.AutoCharge {
			return err
		}
		// Prélèvement automatique annoncé : figé avec le texte. Le réglage
		// n'est vrai que si la migration 241 est passée.
		return s.repo.SetAutoChargeFlag(ctx, id)
	})
	if err == nil {
		return true
	}
	s.log.Error("booking guarantee: insert failed, booking kept without guarantee",
		zap.String("booking_id", in.BookingID), zap.Error(err))
	if _, uerr := s.repo.conn(ctx).ExecContext(ctx,
		`UPDATE bookings SET status = ? WHERE booking_id = ? AND merchant_id = ? AND status = ?`,
		in.FallbackStatus, in.BookingID, in.MerchantID, bookingcore.StatusAwaitingGuarantee); uerr != nil {
		s.log.Error("booking guarantee: fallback status failed", zap.String("booking_id", in.BookingID), zap.Error(uerr))
	}
	s.alert(txCtx, "guarantee_state_mismatch", diagnostics.SeverityError, in.MerchantID, in.BookingID,
		map[string]any{"step": "insert", "error": err.Error()})
	return false
}

// StartInput : réservation dont on ouvre l'enregistrement de carte.
type StartInput struct {
	MerchantID    string
	BookingID     string
	BookingNumber string
	MerchantSlug  string
	CustomerName  string
	CustomerEmail string
	CustomerPhone string
}

// PublicView : bloc « guarantee » des réponses publiques. À la création :
// required, client_secret, stripe_account_id, policy_text. Sur la page de la
// réservation : status, carte, politique et frais d'annulation tardive.
type PublicView struct {
	Required                 bool   `json:"required"`
	Status                   string `json:"status,omitempty"`
	ClientSecret             string `json:"client_secret,omitempty"`
	StripeAccountID          string `json:"stripe_account_id,omitempty"`
	PolicyText               string `json:"policy_text,omitempty"`
	CardBrand                string `json:"card_brand,omitempty"`
	CardLast4                string `json:"card_last4,omitempty"`
	LateCancellationFeeCents int    `json:"late_cancellation_fee_cents"`
	// AutoCharge : les frais sont prélevés automatiquement (§19) ;
	// AutoChargeAt : prélèvement prévu (absence notée, annulation tardive).
	AutoCharge   bool       `json:"auto_charge"`
	AutoChargeAt *time.Time `json:"auto_charge_at,omitempty"`
	// PaymentDue : frais à régler par un lien de paiement envoyé par le
	// restaurant (page de la réservation : bouton « Régler les frais »).
	PaymentDue *PaymentDue `json:"payment_due,omitempty"`
}

// PaymentDue : lien de paiement en attente.
type PaymentDue struct {
	AmountCents int       `json:"amount_cents"`
	FeeLabel    string    `json:"fee_label"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// CheckoutStart : issue de l'ouverture de l'enregistrement de carte.
type CheckoutStart struct {
	// View : à renvoyer au site (client_secret renseigné) ; nil si
	// l'empreinte n'a pas pu être demandée.
	View *PublicView
	// BookingStatus : statut de la réservation après le repli D5 (vide si
	// l'enregistrement est ouvert).
	BookingStatus string
}

// StartCheckout crée le client et la session Stripe d'une réservation qui
// attend sa carte (après le COMMIT). En cas d'échec, repli D5 : la
// réservation passe au statut qu'elle aurait eu sans empreinte, et l'appelant
// envoie les messages habituels.
func (s *Service) StartCheckout(ctx context.Context, in StartInput) CheckoutStart {
	g, err := s.repo.ByBooking(ctx, in.MerchantID, in.BookingID)
	if err != nil || g == nil || g.Status != StatusAwaiting {
		status := s.fallback(ctx, in.MerchantID, in.BookingID, g, "guarantee_unreadable", err, false)
		return CheckoutStart{BookingStatus: status}
	}
	view, reason, err := s.openCheckout(ctx, g, in)
	if err != nil {
		return CheckoutStart{BookingStatus: s.fallback(ctx, in.MerchantID, in.BookingID, g, reason, err, false)}
	}
	s.logEvent(ctx, in.MerchantID, in.BookingID, bookingevents.TypeGuaranteeRequested, bookingevents.SourcePublic, "",
		map[string]any{"amount_per_person_cents": g.AmountPerPersonCents, "party_size": g.PartySize})
	return CheckoutStart{View: view}
}

// openCheckout : compte prêt, client Stripe (réutilisé s'il existe) et
// session d'enregistrement.
func (s *Service) openCheckout(ctx context.Context, g *Guarantee, in StartInput) (*PublicView, string, error) {
	if g.StripeAccountID == "" {
		return nil, "no_account", fmt.Errorf("booking guarantee: no stripe account")
	}
	ok, err := s.stripe.AccountChargesEnabled(ctx, g.StripeAccountID)
	if err != nil {
		return nil, "stripe_error", err
	}
	if !ok {
		return nil, "account_not_ready", fmt.Errorf("booking guarantee: account %s cannot charge", g.StripeAccountID)
	}
	md := s.metadata(g)
	customerID := g.StripeCustomerID
	if customerID == "" {
		customerID, err = s.stripe.CreateGuaranteeCustomer(ctx, stripeclient.GuaranteeCustomer{
			AccountID: g.StripeAccountID,
			Email:     in.CustomerEmail,
			Name:      in.CustomerName,
			Phone:     in.CustomerPhone,
			Metadata:  md,
		})
		if err != nil {
			return nil, "stripe_error", err
		}
	}
	sessionID, secret, err := s.stripe.CreateGuaranteeSetupSession(ctx, stripeclient.GuaranteeSetupSession{
		AccountID:  g.StripeAccountID,
		CustomerID: customerID,
		PolicyText: g.PolicyText,
		ReturnURL:  s.returnURL(in.MerchantSlug, in.BookingNumber),
		ExpiresAt:  s.now().Add(SetupSessionLifetime),
		Metadata:   md,
	})
	if err != nil {
		return nil, "stripe_error", err
	}
	if err := s.repo.SetCheckout(ctx, g.ID, customerID, sessionID); err != nil {
		_ = s.stripe.ExpireCheckoutSession(ctx, g.StripeAccountID, sessionID)
		return nil, "database_error", err
	}
	return &PublicView{
		Required:        true,
		Status:          StatusAwaiting,
		ClientSecret:    secret,
		StripeAccountID: g.StripeAccountID,
		PolicyText:      g.PolicyText,
	}, "", nil
}

// metadata : métadonnées des objets Stripe de l'empreinte (aiguillage du
// webhook, §6).
func (s *Service) metadata(g *Guarantee) map[string]string {
	return map[string]string{
		"channel":      stripeclient.BookingGuaranteeChannel,
		"booking_id":   g.BookingID,
		"merchant_id":  g.MerchantID,
		"guarantee_id": strconv.FormatInt(g.ID, 10),
	}
}

// returnURL : page de la réservation, où Stripe renvoie le client si la
// banque a dû l'emmener ailleurs (3-D Secure).
func (s *Service) returnURL(slug, bookingNumber string) string {
	base := s.reservationBaseURL
	if base == "" {
		base = "https://reservation.welloresto.fr"
	}
	return fmt.Sprintf("%s/restaurant/%s/booking/%s?guarantee=return&session_id={CHECKOUT_SESSION_ID}", base, slug, bookingNumber)
}

// fallback : repli D5. Empreinte « unavailable », réservation au statut
// qu'elle aurait eu sans empreinte. notify : prévenir la caisse et le client
// (tâche de rattrapage) ; faux quand l'appelant (création de la réservation)
// envoie lui-même les messages habituels. Renvoie le statut de la réservation
// ("" s'il n'a pas pu être changé : la tâche de rattrapage s'en charge).
func (s *Service) fallback(ctx context.Context, merchantID, bookingID string, g *Guarantee, reason string, cause error, notify bool) string {
	if g != nil {
		if _, err := s.repo.Transition(ctx, g.ID, []string{StatusAwaiting}, StatusUnavailable); err != nil {
			s.log.Error("booking guarantee: unavailable transition failed", zap.String("booking_id", bookingID), zap.Error(err))
		}
	}
	status, changed, err := s.bookings.ResolveAwaitingGuarantee(ctx, merchantID, bookingID)
	if err != nil {
		s.log.Error("booking guarantee: fallback status failed", zap.String("booking_id", bookingID), zap.Error(err))
		status = ""
	}
	data := map[string]any{"reason": reason}
	if cause != nil {
		data["error"] = cause.Error()
	}
	s.logEvent(ctx, merchantID, bookingID, bookingevents.TypeGuaranteeUnavailable, bookingevents.SourceSystem, "", data)
	s.alert(ctx, "guarantee_stripe_unavailable", diagnostics.SeverityError, merchantID, bookingID, data)
	if notify && changed {
		s.bookings.NotifyGuaranteeResolved(ctx, merchantID, bookingID, bookings.GuaranteeConfirmation{})
	}
	return status
}

// completeSetup : la carte est enregistrée (webhook, page de retour ou tâche).
// Empreinte « active », réservation confirmée (ou en attente d'acceptation),
// confirmation au client. Sans effet si déjà fait.
func (s *Service) completeSetup(ctx context.Context, g *Guarantee, res stripeclient.GuaranteeSetupResult, source string) (bool, error) {
	if !res.SetupSucceeded || res.PaymentMethodID == "" {
		return false, nil
	}
	b, err := s.repo.Booking(ctx, g.MerchantID, g.BookingID)
	if err != nil {
		return false, err
	}
	switch bookingcore.NormalizeLegacyStatus(b.Status) {
	case bookingcore.StatusCancelled, bookingcore.StatusDenied:
		// Carte enregistrée après l'abandon (course avec la tâche) : supprimée.
		if g.Status == StatusAwaiting || g.Status == StatusReleased {
			_ = s.stripe.DetachGuaranteeCard(ctx, g.StripeAccountID, res.PaymentMethodID)
			_, _ = s.repo.Transition(ctx, g.ID, []string{StatusAwaiting}, StatusReleased,
				set{"released_at", s.now()}, set{"released_reason", ReleasedLateSetup})
			s.alert(ctx, "guarantee_state_mismatch", diagnostics.SeverityWarn, g.MerchantID, g.BookingID,
				map[string]any{"step": "late_setup", "booking_status": b.Status})
		}
		return false, nil
	}
	ok, err := s.repo.Transition(ctx, g.ID, []string{StatusAwaiting}, StatusActive,
		set{"setup_intent_id", nullIfEmpty(res.SetupIntentID)},
		set{"payment_method_id", res.PaymentMethodID},
		set{"card_brand", nullIfEmpty(truncate(res.CardBrand, 20))},
		set{"card_last4", nullIfEmpty(truncate(res.CardLast4, 4))})
	if err != nil {
		return false, err
	}
	if !ok {
		if g.Status == StatusUnavailable {
			// Repli D5 déjà appliqué : la carte ne servira pas.
			_ = s.stripe.DetachGuaranteeCard(ctx, g.StripeAccountID, res.PaymentMethodID)
		}
		return false, nil
	}
	s.logEvent(ctx, g.MerchantID, g.BookingID, bookingevents.TypeGuaranteeSaved, source, "",
		map[string]any{"card_brand": res.CardBrand, "card_last4": res.CardLast4})
	_, changed, err := s.bookings.ResolveAwaitingGuarantee(ctx, g.MerchantID, g.BookingID)
	if err != nil {
		// La tâche de rattrapage confirmera la réservation.
		s.log.Error("booking guarantee: booking not resolved after card saved", zap.String("booking_id", g.BookingID), zap.Error(err))
		return true, nil
	}
	if changed {
		s.bookings.NotifyGuaranteeResolved(ctx, g.MerchantID, g.BookingID, bookings.GuaranteeConfirmation{
			PolicyText: g.PolicyText,
			Card:       CardLabel(res.CardBrand, res.CardLast4),
		})
	}
	return true, nil
}

// CardLabel : « Visa •••• 4242 ».
func CardLabel(brand, last4 string) string {
	names := map[string]string{
		"visa": "Visa", "mastercard": "Mastercard", "amex": "American Express",
		"cartes_bancaires": "CB", "discover": "Discover", "diners": "Diners Club",
		"jcb": "JCB", "unionpay": "UnionPay",
	}
	name := names[strings.ToLower(brand)]
	if name == "" {
		name = "Carte"
	}
	if strings.TrimSpace(last4) == "" {
		return name
	}
	return name + " •••• " + strings.TrimSpace(last4)
}

// refreshFromStripe : relit la session d'une empreinte qui attend sa carte et
// applique le résultat comme le webhook.
func (s *Service) refreshFromStripe(ctx context.Context, g *Guarantee, source string) (stripeclient.GuaranteeSetupResult, error) {
	res, err := s.stripe.GetGuaranteeSetupSession(ctx, g.StripeAccountID, g.CheckoutSessionID)
	if err != nil {
		return res, err
	}
	if res.SessionStatus == "complete" {
		_, err = s.completeSetup(ctx, g, res, source)
	}
	return res, err
}

// PublicStatus : réponse de GET /rsv/{slug}/booking/{n}/guarantee-status.
type PublicStatus struct {
	BookingStatus   string `json:"booking_status"`
	GuaranteeStatus string `json:"guarantee_status"`
	CardBrand       string `json:"card_brand,omitempty"`
	CardLast4       string `json:"card_last4,omitempty"`
}

// PublicStatus : état de la réservation et de son empreinte, pour la page qui
// attend la validation de la carte. Si le webhook tarde (plus de 10 s), Stripe
// est relu.
func (s *Service) PublicStatus(ctx context.Context, merchantID, bookingID string) (*PublicStatus, error) {
	g, err := s.repo.ByBooking(ctx, merchantID, bookingID)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, ErrNoGuarantee
	}
	if g.Status == StatusAwaiting && g.CheckoutSessionID != "" && s.now().Sub(g.UpdatedAt) > StatusPollDelay {
		if _, err := s.refreshFromStripe(ctx, g, bookingevents.SourcePublic); err != nil {
			s.log.Warn("booking guarantee: status refresh failed", zap.String("booking_id", bookingID), zap.Error(err))
		}
		if g, err = s.repo.ByBooking(ctx, merchantID, bookingID); err != nil || g == nil {
			return nil, ErrNoGuarantee
		}
	}
	b, err := s.repo.Booking(ctx, merchantID, bookingID)
	if err != nil {
		return nil, err
	}
	return &PublicStatus{
		BookingStatus:   bookingcore.NormalizeLegacyStatus(b.Status),
		GuaranteeStatus: g.Status,
		CardBrand:       g.CardBrand,
		CardLast4:       g.CardLast4,
	}, nil
}

// Refus des routes publiques.
var (
	ErrNoGuarantee = newError(http.StatusNotFound, "guarantee_not_found",
		"Aucune empreinte bancaire pour cette réservation.")
	ErrNotAwaiting = newError(http.StatusConflict, "guarantee_not_awaiting",
		"Cette réservation n'attend plus de carte bancaire.")
)

// Retry : nouvelle session d'enregistrement pour une réservation qui attend
// encore sa carte (l'ancienne session est fermée). ErrNotAwaiting si la carte
// a été enregistrée entre-temps ou si la réservation n'attend plus.
func (s *Service) Retry(ctx context.Context, in StartInput) (*PublicView, error) {
	g, err := s.repo.ByBooking(ctx, in.MerchantID, in.BookingID)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, ErrNoGuarantee
	}
	b, err := s.repo.Booking(ctx, in.MerchantID, in.BookingID)
	if err != nil {
		return nil, err
	}
	if g.Status != StatusAwaiting || bookingcore.NormalizeLegacyStatus(b.Status) != bookingcore.StatusAwaitingGuarantee {
		return nil, ErrNotAwaiting
	}
	if g.CheckoutSessionID != "" {
		res, err := s.refreshFromStripe(ctx, g, bookingevents.SourcePublic)
		if err != nil {
			return nil, ErrStripeUnavailable
		}
		if res.SessionStatus == "complete" {
			return nil, ErrNotAwaiting
		}
		if res.SessionStatus == "open" {
			if err := s.stripe.ExpireCheckoutSession(ctx, g.StripeAccountID, g.CheckoutSessionID); err != nil {
				return nil, ErrStripeUnavailable
			}
		}
	}
	view, _, err := s.openCheckout(ctx, g, in)
	if err != nil {
		s.log.Warn("booking guarantee: retry failed", zap.String("booking_id", in.BookingID), zap.Error(err))
		return nil, ErrStripeUnavailable
	}
	return view, nil
}

// PublicView : empreinte d'une réservation pour sa page publique (nil sans
// empreinte).
func (s *Service) PublicView(ctx context.Context, merchantID, bookingID string) *PublicView {
	g, err := s.repo.ByBooking(ctx, merchantID, bookingID)
	if err != nil || g == nil {
		return nil
	}
	v := &PublicView{
		Required:   true,
		Status:     g.Status,
		PolicyText: g.PolicyText,
		CardBrand:  g.CardBrand,
		CardLast4:  g.CardLast4,
		AutoCharge: g.AutoCharge,
	}
	if b, err := s.repo.Booking(ctx, merchantID, bookingID); err == nil {
		if s.isLate(g, b, s.now()) {
			v.LateCancellationFeeCents = g.MaxAmountCents()
		}
		if g.Status == StatusActive && g.AutoChargeAt != nil && autoChargeable(b) {
			v.AutoChargeAt = g.AutoChargeAt
		}
	}
	if a := s.pendingLink(ctx, g); a != nil {
		v.PaymentDue = &PaymentDue{AmountCents: a.AmountCents, FeeLabel: a.FeeLabel, ExpiresAt: a.CreatedAt.Add(PaymentLinkLifetime)}
	}
	return v
}

// pendingLink : lien de paiement en attente et encore valable (nil sinon).
func (s *Service) pendingLink(ctx context.Context, g *Guarantee) *Attempt {
	if g.Status != StatusRequiresAction && g.Status != StatusChargeFailed {
		return nil
	}
	attempts, err := s.repo.Attempts(ctx, g.ID)
	if err != nil {
		return nil
	}
	for i := range attempts {
		a := &attempts[i]
		if a.Kind == KindPaymentLink && a.Status == AttemptPending && a.CheckoutSessionID != "" &&
			s.now().Before(a.CreatedAt.Add(PaymentLinkLifetime)) {
			return a
		}
	}
	return nil
}

// Refus de la page de paiement.
var (
	ErrNoPaymentDue = newError(http.StatusNotFound, "guarantee_no_payment_due",
		"Aucun paiement n'est en attente pour cette réservation.")
	ErrAlreadyPaid = newError(http.StatusConflict, "guarantee_already_paid",
		"Ces frais ont déjà été réglés. Merci.")
)

// PaymentURL : adresse de la page de paiement Stripe du lien en attente (lien
// court du SMS : la page de la réservation l'ouvre au clic). Un lien déjà payé
// est enregistré ; un lien expiré est fermé.
func (s *Service) PaymentURL(ctx context.Context, merchantID, bookingID string) (string, error) {
	if s.stripe == nil {
		return "", ErrUnavailable
	}
	g, err := s.repo.ByBooking(ctx, merchantID, bookingID)
	if err != nil {
		return "", err
	}
	if g == nil {
		return "", ErrNoPaymentDue
	}
	if g.Status == StatusCharged || g.Status == StatusRefunded || g.Status == StatusDisputed {
		return "", ErrAlreadyPaid
	}
	a := s.pendingLink(ctx, g)
	if a == nil {
		return "", ErrNoPaymentDue
	}
	state, err := s.stripe.GetGuaranteePaymentLink(ctx, g.StripeAccountID, a.CheckoutSessionID)
	if err != nil {
		return "", ErrStripeUnavailable
	}
	switch {
	case state.Paid:
		if _, err := s.finalizeSucceeded(ctx, g, a, state.PaymentIntentID, SourceSystem); err != nil {
			s.log.Warn("booking guarantee: paid link not finalized", zap.Int64("attempt_id", a.ID), zap.Error(err))
		}
		return "", ErrAlreadyPaid
	case state.SessionStatus == "expired":
		if _, err := s.repo.FinishAttempt(ctx, a.ID, []string{AttemptPending}, AttemptCanceled, "", "lien expiré"); err != nil {
			s.log.Warn("booking guarantee: expired link not closed", zap.Int64("attempt_id", a.ID), zap.Error(err))
		}
		return "", ErrNoPaymentDue
	case state.SessionStatus != "open" || state.URL == "":
		// Paiement en cours de traitement chez Stripe : le webhook conclura.
		return "", ErrNoPaymentDue
	}
	return state.URL, nil
}

// isLate : annuler maintenant serait une annulation tardive (frais
// prélevables) : carte enregistrée, délai gratuit dépassé.
func (s *Service) isLate(g *Guarantee, b BookingInfo, now time.Time) bool {
	if g.Status != StatusActive || g.FreeCancellationHours <= 0 {
		return false
	}
	switch bookingcore.NormalizeLegacyStatus(b.Status) {
	case bookingcore.StatusPending, bookingcore.StatusConfirmed:
	default:
		return false
	}
	return !now.Before(b.StartAt.Add(-time.Duration(g.FreeCancellationHours) * time.Hour))
}

// CancellationIsLate : à appeler avant l'annulation en ligne (§5.1).
func (s *Service) CancellationIsLate(ctx context.Context, merchantID, bookingID string) bool {
	g, err := s.repo.ByBooking(ctx, merchantID, bookingID)
	if err != nil || g == nil {
		return false
	}
	b, err := s.repo.Booking(ctx, merchantID, bookingID)
	if err != nil {
		return false
	}
	return s.isLate(g, b, s.now())
}

// AfterPublicCancel : annulation en ligne faite. Tardive : drapeau sur la
// réservation, empreinte gardée (prélevable), prélèvement automatique prévu
// s'il était annoncé (§19). Sinon : carte libérée.
func (s *Service) AfterPublicCancel(ctx context.Context, merchantID, bookingID string, late bool) {
	if !late {
		s.SyncBookingAsync(merchantID, bookingID, bookingevents.SourcePublic, "")
		return
	}
	if err := s.repo.SetLateCancellation(ctx, merchantID, bookingID, true); err != nil {
		s.log.Error("booking guarantee: late cancellation flag failed", zap.String("booking_id", bookingID), zap.Error(err))
		s.alert(ctx, "guarantee_state_mismatch", diagnostics.SeverityError, merchantID, bookingID,
			map[string]any{"step": "late_cancellation_flag", "error": err.Error()})
		return
	}
	s.logEvent(ctx, merchantID, bookingID, bookingevents.TypeGuaranteeLateCancellation, bookingevents.SourcePublic, "", nil)
	s.SyncBookingAsync(merchantID, bookingID, bookingevents.SourcePublic, "")
}
