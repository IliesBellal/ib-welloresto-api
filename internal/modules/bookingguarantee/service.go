package bookingguarantee

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"sync"
	"time"

	"welloresto-api/internal/diagnostics"
	stripeclient "welloresto-api/internal/infrastructure/stripe"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/modules/bookingevents"

	"go.uber.org/zap"
)

// StripeAPI : appels Stripe du module (stripeclient.StripeManager). Interface
// pour les tests sans réseau.
type StripeAPI interface {
	AccountChargesEnabled(ctx context.Context, accountID string) (bool, error)
	CreateGuaranteeCustomer(ctx context.Context, p stripeclient.GuaranteeCustomer) (string, error)
	CreateGuaranteeSetupSession(ctx context.Context, p stripeclient.GuaranteeSetupSession) (sessionID, clientSecret string, err error)
	GetGuaranteeSetupSession(ctx context.Context, accountID, sessionID string) (stripeclient.GuaranteeSetupResult, error)
	ExpireCheckoutSession(ctx context.Context, accountID, sessionID string) error
	ChargeGuarantee(ctx context.Context, p stripeclient.GuaranteeCharge) (stripeclient.GuaranteeChargeResult, error)
	GetGuaranteePaymentIntent(ctx context.Context, accountID, paymentIntentID string) (stripeclient.GuaranteeChargeResult, error)
	CreateGuaranteePaymentLink(ctx context.Context, p stripeclient.GuaranteePaymentLink) (sessionID, url string, err error)
	GetGuaranteePaymentLink(ctx context.Context, accountID, sessionID string) (stripeclient.GuaranteePaymentLinkState, error)
	DetachGuaranteeCard(ctx context.Context, accountID, paymentMethodID string) error
	RefundGuaranteeCharge(ctx context.Context, accountID, paymentIntentID string, amountCents int64, idempotencyKey string, metadata map[string]string) (string, error)
	PaymentFees(accountID, paymentIntentID string) (wrFees, stripeFees, total int64, err error)
}

// Service : empreinte bancaire des réservations.
type Service struct {
	db     *sql.DB
	repo   *Repository
	stripe StripeAPI
	events *bookingevents.Repository
	log    *zap.Logger

	// bookings : statuts et messages des réservations (SetBookings).
	bookings Bookings
	// reservationBaseURL : racine du site de réservation (SetReservationBaseURL).
	reservationBaseURL string

	// feeOrders : commande de frais (SetFeeOrders) ; mailer, brands : e-mails
	// au client et à l'établissement (SetMessaging).
	feeOrders FeeOrders
	mailer    Mailer
	brands    BrandResolver

	// now : horloge (remplacée dans les tests).
	now func() time.Time

	settingsWarnOnce   sync.Once
	autoChargeWarnOnce sync.Once
}

// NewService : stripe peut être nil (clé Stripe absente) : l'empreinte est
// alors considérée indisponible partout.
func NewService(db *sql.DB, repo *Repository, stripe StripeAPI, events *bookingevents.Repository, log *zap.Logger) *Service {
	if log == nil {
		log = zap.NewNop()
	}
	return &Service{db: db, repo: repo, stripe: stripe, events: events, log: log, now: time.Now}
}

// Error : refus métier renvoyé au personnel ou au site, avec un code stable et
// un message en français.
type Error struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *Error) Error() string { return e.Code }

func newError(status int, code, message string) *Error {
	return &Error{HTTPStatus: status, Code: code, Message: message}
}

// Refus des réglages (§4).
var (
	ErrStripeNotReady = newError(http.StatusUnprocessableEntity, "guarantee_stripe_not_ready",
		"Activez d'abord les paiements en ligne (compte Stripe) pour demander une empreinte bancaire.")
	ErrStripeUnavailable = newError(http.StatusServiceUnavailable, "guarantee_stripe_unavailable",
		"Le service de paiement ne répond pas. Réessayez dans quelques instants.")
	ErrAmountRequired = newError(http.StatusUnprocessableEntity, "guarantee_amount_required",
		"Indiquez le montant des frais par personne pour activer l'empreinte bancaire.")
	ErrAmountInvalid = newError(http.StatusUnprocessableEntity, "guarantee_amount_invalid",
		"Le montant par personne doit être compris entre 1 € et 500 €.")
	ErrMinPartySizeInvalid = newError(http.StatusUnprocessableEntity, "guarantee_min_party_size_invalid",
		"Le nombre de couverts minimum doit être d'au moins 1.")
	ErrFreeCancellationInvalid = newError(http.StatusUnprocessableEntity, "guarantee_free_cancellation_hours_invalid",
		"Le délai d'annulation gratuite doit être compris entre 0 et 168 heures.")
	ErrTVAMissing = newError(http.StatusUnprocessableEntity, "guarantee_tva_missing",
		"La TVA des frais de non-présentation n'est pas disponible. Contactez le support WelloResto.")
	ErrBookingSettingsMissing = newError(http.StatusConflict, "guarantee_booking_settings_missing",
		"Enregistrez d'abord les paramètres de réservation.")
	ErrUnavailable = newError(http.StatusServiceUnavailable, "guarantee_unavailable",
		"L'empreinte bancaire n'est pas disponible pour le moment.")
)

// Statut du compte Stripe pour l'empreinte.
const (
	StripeReady        = "ready"
	StripeNotConnected = "not_connected"
	StripeNotReady     = "not_ready"
	StripeUnknown      = "unknown" // Stripe n'a pas répondu
)

// stripeStatus : compte connecté enregistré et autorisé à encaisser (lecture
// en direct chez Stripe).
func (s *Service) stripeStatus(ctx context.Context, merchantID string) (status, accountID string) {
	accountID, err := s.repo.StripeAccountID(ctx, merchantID)
	if err != nil {
		s.log.Warn("booking guarantee: stripe account lookup failed", zap.String("merchant_id", merchantID), zap.Error(err))
		return StripeUnknown, ""
	}
	if accountID == "" {
		return StripeNotConnected, ""
	}
	if s.stripe == nil {
		return StripeNotReady, accountID
	}
	ok, err := s.stripe.AccountChargesEnabled(ctx, accountID)
	if err != nil {
		s.log.Warn("booking guarantee: stripe account check failed", zap.String("merchant_id", merchantID), zap.Error(err))
		return StripeUnknown, accountID
	}
	if !ok {
		return StripeNotReady, accountID
	}
	return StripeReady, accountID
}

// SettingsView : réponse de GET /bookings/settings/guarantee.
type SettingsView struct {
	Settings
	StripeStatus string `json:"stripe_status"`
	StripeReady  bool   `json:"stripe_ready"`
	// PolicyPreview : texte que verra un client, pour PreviewPartySize
	// couverts (vide sans montant).
	PolicyPreview    string `json:"policy_preview"`
	PreviewPartySize int    `json:"policy_preview_party_size"`
	// TVA des frais (catégorie -2, D15), affichée pour information.
	TVARate      float64 `json:"tva_rate"`
	TVAAvailable bool    `json:"tva_available"`
	// CancelBookingLimitOffsetHours : délai jusqu'auquel le client peut
	// annuler en ligne (réglage existant), pour l'explication sous les champs.
	CancelBookingLimitOffsetHours int `json:"cancel_booking_limit_offset_hours"`
	ChargeWindowDays              int `json:"charge_window_days"`
	// AutoChargeDelayDays : prélèvement automatique ce nombre de jours après
	// la réservation (§19), pour l'explication sous l'option.
	AutoChargeDelayDays int `json:"auto_charge_delay_days"`
}

// GetSettings : réglages de l'empreinte et état du compte Stripe.
func (s *Service) GetSettings(ctx context.Context, merchantID string) (*SettingsView, error) {
	st, err := s.repo.GetSettings(ctx, merchantID)
	if err != nil {
		s.log.Warn("booking guarantee: settings unavailable", zap.Error(err))
		return nil, ErrUnavailable
	}
	v := &SettingsView{Settings: st, ChargeWindowDays: int(GuaranteeChargeWindow / (24 * time.Hour)), AutoChargeDelayDays: AutoChargeDelayDays}
	v.StripeStatus, _ = s.stripeStatus(ctx, merchantID)
	v.StripeReady = v.StripeStatus == StripeReady
	v.PreviewPartySize = st.MinPartySize
	if v.PreviewPartySize < 2 {
		v.PreviewPartySize = 2
	}
	if st.AmountPerPersonCents != nil {
		v.PolicyPreview = PolicyText(*st.AmountPerPersonCents, st.FreeCancellationHours, v.PreviewPartySize, st.AutoCharge)
	}
	if rate, enabled, ok, err := s.repo.NoShowVAT(ctx); err == nil && ok && enabled {
		v.TVARate, v.TVAAvailable = rate, true
	}
	v.CancelBookingLimitOffsetHours = s.cancelLimitHours(ctx, merchantID)
	return v, nil
}

// cancelLimitHours : cancel_booking_limit_offset_hours (48 par défaut).
func (s *Service) cancelLimitHours(ctx context.Context, merchantID string) int {
	var h sql.NullInt64
	err := s.repo.conn(ctx).QueryRowContext(ctx,
		`SELECT cancel_booking_limit_offset_hours FROM bookings_settings WHERE merchant_id = ? ORDER BY id LIMIT 1`,
		merchantID).Scan(&h)
	if err != nil || !h.Valid {
		return 48
	}
	return int(h.Int64)
}

// validateSettings : règles des champs (§4), activation à part.
func validateSettings(st Settings) error {
	if st.MinPartySize < 1 {
		return ErrMinPartySizeInvalid
	}
	if st.FreeCancellationHours < 0 || st.FreeCancellationHours > MaxFreeCancellationHours {
		return ErrFreeCancellationInvalid
	}
	if st.AmountPerPersonCents != nil {
		a := *st.AmountPerPersonCents
		if a < MinAmountPerPersonCents || a > MaxAmountPerPersonCents {
			return ErrAmountInvalid
		}
	}
	if st.Enabled && st.AmountPerPersonCents == nil {
		return ErrAmountRequired
	}
	return nil
}

// PutSettings enregistre les réglages. L'activation exige un compte Stripe
// prêt et la catégorie de TVA -2 active ; la désactivation est toujours
// possible (les empreintes existantes restent prélevables).
func (s *Service) PutSettings(ctx context.Context, merchantID string, st Settings) (*SettingsView, error) {
	if err := validateSettings(st); err != nil {
		return nil, err
	}
	if st.Enabled {
		_, enabled, ok, err := s.repo.NoShowVAT(ctx)
		if err != nil {
			return nil, err
		}
		if !ok || !enabled {
			return nil, ErrTVAMissing
		}
		switch status, _ := s.stripeStatus(ctx, merchantID); status {
		case StripeReady:
		case StripeUnknown:
			return nil, ErrStripeUnavailable
		default:
			return nil, ErrStripeNotReady
		}
	}
	if err := s.repo.SaveSettings(ctx, merchantID, st); err != nil {
		if errors.Is(err, errNoBookingSettings) {
			return nil, ErrBookingSettingsMissing
		}
		if errors.Is(err, errAutoChargeSchemaMissing) {
			return nil, ErrAutoChargeUnavailable
		}
		s.log.Warn("booking guarantee: save settings failed", zap.Error(err))
		return nil, ErrUnavailable
	}
	return s.GetSettings(ctx, merchantID)
}

// --- Journal et alertes -----------------------------------------------------

// logEvent écrit un événement guarantee_* dans booking_events, au mieux.
func (s *Service) logEvent(ctx context.Context, merchantID, bookingID, eventType, source, actor string, metadata map[string]any) {
	if s.events == nil {
		return
	}
	if err := s.events.Log(ctx, bookingevents.Event{
		MerchantID: merchantID,
		BookingID:  bookingID,
		EventType:  eventType,
		Source:     source,
		Actor:      actor,
		Metadata:   metadata,
	}); err != nil {
		logger.FromContext(ctx).Warn("booking guarantee: event log failed",
			zap.String("event", eventType), zap.String("booking_id", bookingID), zap.Error(err))
	}
}

// alert enregistre un diagnostic (sévérité error : e-mail à l'équipe).
func (s *Service) alert(ctx context.Context, kind, severity, merchantID, bookingID string, data map[string]any) {
	diagnostics.Record(ctx, diagnostics.Event{
		Kind:        kind,
		Severity:    severity,
		MerchantID:  merchantID,
		SubjectType: "booking",
		SubjectID:   bookingID,
		Data:        data,
	})
}
