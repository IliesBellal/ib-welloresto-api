// Package bookingguarantee : empreinte bancaire des réservations en ligne
// (docs/reservation-empreinte.md, lot D). Une carte est enregistrée chez
// Stripe, sur le compte de l'établissement, à la réservation ; le personnel
// peut ensuite prélever des frais (absence, annulation tardive) ou libérer la
// carte. Un prélèvement réussi devient une commande de frais
// (order_life_cycle.CreateBookingFeeOrder).
//
// Règles de sûreté (§12) : toute transition d'empreinte est conditionnelle
// (UPDATE … WHERE status IN (…), 0 ligne = déjà fait, aucune action Stripe),
// aucun appel Stripe dans une transaction, et Stripe indisponible ne bloque
// jamais une réservation (D5).
package bookingguarantee

import (
	"time"
)

// Statuts d'une empreinte (booking_guarantees.status, §3.3).
const (
	StatusAwaiting       = "awaiting"
	StatusUnavailable    = "unavailable"
	StatusActive         = "active"
	StatusChargePending  = "charge_pending"
	StatusChargeFailed   = "charge_failed"
	StatusRequiresAction = "requires_action"
	StatusCharged        = "charged"
	StatusReleased       = "released"
	StatusExpired        = "expired"
	StatusRefunded       = "refunded"
	StatusDisputed       = "disputed"
)

// Statuts d'une tentative de prélèvement (booking_guarantee_attempts.status).
const (
	AttemptPending        = "pending"
	AttemptSucceeded      = "succeeded"
	AttemptFailed         = "failed"
	AttemptRequiresAction = "requires_action"
	AttemptCanceled       = "canceled"
)

// Types de tentative.
const (
	KindOffSession  = "off_session"
	KindPaymentLink = "payment_link"
)

// Auteurs d'une action (booking_guarantee_attempts.actor_source).
const (
	SourcePOS        = "pos"
	SourceBackoffice = "backoffice"
	SourceSystem     = "system"
)

// Motifs de libération (booking_guarantees.released_reason).
const (
	ReleasedAbandoned = "abandoned"
	ReleasedLateSetup = "late_setup"
	ReleasedStaff     = "staff"
	ReleasedCompleted = "completed"
	ReleasedCancelled = "cancelled"
	ReleasedDenied    = "denied"
	ReleasedPartySize = "party_size"
)

const (
	// GuaranteeChargeWindow : prélèvement possible jusqu'à 7 jours après
	// l'heure de la réservation (D4, décision d'Ilies du 2026-12-11). Pas un
	// réglage.
	GuaranteeChargeWindow = 7 * 24 * time.Hour

	// AbandonDelay : une carte pas enregistrée 15 min après la réservation
	// libère le créneau (§5.4).
	AbandonDelay = 15 * time.Minute

	// SetupSessionLifetime : durée de vie de la session Checkout
	// d'enregistrement (minimum Stripe : 30 min).
	SetupSessionLifetime = 31 * time.Minute

	// StatusPollDelay : la page de retour fait relire Stripe si l'empreinte
	// attend encore après ce délai (webhook en retard, §5.1).
	StatusPollDelay = 10 * time.Second

	// PaymentLinkLifetime : durée de vie d'un lien de paiement (maximum
	// Stripe : 24 h).
	PaymentLinkLifetime = 24 * time.Hour

	// MaxOffSessionAttempts et MaxPaymentLinks : au plus 3 prélèvements hors
	// session et 3 liens par empreinte (§7.2, §7.3).
	MaxOffSessionAttempts = 3
	MaxPaymentLinks       = 3

	// MinChargeCents : minimum Stripe en euros.
	MinChargeCents = 50

	// Bornes des réglages (§4).
	MinAmountPerPersonCents  = 100
	MaxAmountPerPersonCents  = 50000
	MaxFreeCancellationHours = 168

	// Prélèvement automatique (§19, décision d'Ilies du 2026-12-13) : le
	// jour de la réservation + 5 jours, à 10 h (heure de l'établissement),
	// et jamais moins de 24 h après l'annonce faite au client. Trop près de
	// l'échéance (moins d'une heure), il n'est pas prévu : le personnel garde
	// la main.
	AutoChargeDelayDays   = 5
	AutoChargeHour        = 10
	AutoChargeNotice      = 24 * time.Hour
	AutoChargeDeadlineGap = time.Hour
)

// Settings : réglages de l'empreinte d'un établissement (bookings_settings).
type Settings struct {
	Enabled               bool `json:"guarantee_enabled"`
	AmountPerPersonCents  *int `json:"guarantee_amount_per_person_cents"`
	MinPartySize          int  `json:"guarantee_min_party_size"`
	FreeCancellationHours int  `json:"guarantee_free_cancellation_hours"`
	// AutoCharge : frais prélevés automatiquement après une absence ou une
	// annulation tardive par le client (§19, migration 241).
	AutoCharge bool `json:"guarantee_auto_charge"`
}

// defaultSettings : valeurs par défaut de la migration 239 (désactivée).
func defaultSettings() Settings {
	return Settings{MinPartySize: 1, FreeCancellationHours: 24}
}

// Guarantee : une ligne de booking_guarantees.
type Guarantee struct {
	ID                    int64      `json:"id"`
	BookingID             string     `json:"booking_id"`
	MerchantID            string     `json:"-"`
	Status                string     `json:"status"`
	AmountPerPersonCents  int        `json:"amount_per_person_cents"`
	PartySize             int        `json:"party_size"`
	FreeCancellationHours int        `json:"free_cancellation_hours"`
	PolicyText            string     `json:"policy_text"`
	PolicyAcceptedAt      *time.Time `json:"policy_accepted_at,omitempty"`
	StripeAccountID       string     `json:"-"`
	StripeCustomerID      string     `json:"-"`
	CheckoutSessionID     string     `json:"-"`
	SetupIntentID         string     `json:"-"`
	PaymentMethodID       string     `json:"-"`
	CardBrand             string     `json:"card_brand,omitempty"`
	CardLast4             string     `json:"card_last4,omitempty"`
	ChargedAmountCents    *int       `json:"charged_amount_cents,omitempty"`
	RefundedAmountCents   int        `json:"refunded_amount_cents"`
	FeeOrderID            string     `json:"fee_order_id,omitempty"`
	ChargeDeadline        time.Time  `json:"charge_deadline"`
	ReleasedAt            *time.Time `json:"released_at,omitempty"`
	ReleasedReason        string     `json:"released_reason,omitempty"`
	// AutoCharge : prélèvement automatique annoncé au client à la
	// réservation ; AutoChargeAt : prélèvement prévu (nil : aucun), §19.
	AutoCharge   bool       `json:"auto_charge"`
	AutoChargeAt *time.Time `json:"auto_charge_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// MaxAmountCents : montant maximum prélevable (montant par personne × couverts).
func (g *Guarantee) MaxAmountCents() int {
	return g.AmountPerPersonCents * g.PartySize
}

// Attempt : une tentative de prélèvement (booking_guarantee_attempts).
type Attempt struct {
	ID                int64     `json:"id"`
	GuaranteeID       int64     `json:"-"`
	AttemptNo         int       `json:"attempt_no"`
	Kind              string    `json:"kind"`
	AmountCents       int       `json:"amount_cents"`
	FeeLabel          string    `json:"fee_label"`
	PaymentIntentID   string    `json:"-"`
	CheckoutSessionID string    `json:"-"`
	Status            string    `json:"status"`
	DeclineCode       string    `json:"decline_code,omitempty"`
	ErrorMessage      string    `json:"error_message,omitempty"`
	ActorUserID       string    `json:"actor_user_id,omitempty"`
	ActorSource       string    `json:"actor_source"`
	FeeOrderID        string    `json:"fee_order_id,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}
