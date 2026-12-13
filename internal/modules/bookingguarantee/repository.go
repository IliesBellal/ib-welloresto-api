package bookingguarantee

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingevents"
)

// ErrAttemptInProgress : une tentative est déjà en cours pour cette empreinte
// (index unique uq_bga_one_pending).
var ErrAttemptInProgress = errors.New("booking guarantee: attempt in progress")

// Repository : accès à booking_guarantees, booking_guarantee_attempts et aux
// réglages de l'empreinte (bookings_settings).
type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) conn(ctx context.Context) *dbx.DB {
	return dbx.GetDB(ctx, r.db)
}

// --- Réglages ---------------------------------------------------------------

// errNoBookingSettings : l'établissement n'a jamais enregistré ses réglages
// de réservation (ligne bookings_settings absente).
var errNoBookingSettings = errors.New("booking guarantee: no bookings_settings row")

// GetSettings lit les réglages de l'empreinte. Sans ligne de réglages : valeurs
// par défaut (désactivée). Colonnes absentes (migration 239 non jouée) :
// erreur, que l'appelant traite comme « désactivée ».
func (r *Repository) GetSettings(ctx context.Context, merchantID string) (Settings, error) {
	s := defaultSettings()
	var amount sql.NullInt64
	// guarantee_auto_charge (migration 241) est lu par to_jsonb : sans la
	// colonne, la requête ne tombe pas et le réglage vaut « désactivé ».
	err := r.conn(ctx).QueryRowContext(ctx, `
		SELECT guarantee_enabled, guarantee_amount_per_person_cents,
		       guarantee_min_party_size, guarantee_free_cancellation_hours,
		       COALESCE((to_jsonb(bookings_settings)->>'guarantee_auto_charge')::boolean, false)
		FROM bookings_settings
		WHERE merchant_id = ?
		ORDER BY id
		LIMIT 1`, merchantID).Scan(&s.Enabled, &amount, &s.MinPartySize, &s.FreeCancellationHours, &s.AutoCharge)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("booking guarantee: read settings: %w", err)
	}
	if amount.Valid {
		v := int(amount.Int64)
		s.AmountPerPersonCents = &v
	}
	return s, nil
}

// SaveSettings écrit les réglages sur la ligne de réglages lue par les autres
// lecteurs (la plus ancienne, cf. bookings.UpsertBookingSettings).
func (r *Repository) SaveSettings(ctx context.Context, merchantID string, s Settings) error {
	var amount any
	if s.AmountPerPersonCents != nil {
		amount = *s.AmountPerPersonCents
	}
	res, err := r.conn(ctx).ExecContext(ctx, `
		UPDATE bookings_settings
		SET guarantee_enabled = ?, guarantee_amount_per_person_cents = ?,
		    guarantee_min_party_size = ?, guarantee_free_cancellation_hours = ?
		WHERE id = (SELECT id FROM bookings_settings WHERE merchant_id = ? ORDER BY id LIMIT 1)`,
		s.Enabled, amount, s.MinPartySize, s.FreeCancellationHours, merchantID)
	if err != nil {
		return fmt.Errorf("booking guarantee: save settings: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNoBookingSettings
	}
	_, err = r.conn(ctx).ExecContext(ctx, `
		UPDATE bookings_settings SET guarantee_auto_charge = ?
		WHERE id = (SELECT id FROM bookings_settings WHERE merchant_id = ? ORDER BY id LIMIT 1)`,
		s.AutoCharge, merchantID)
	if dbx.IsMissingSchema(err) {
		if s.AutoCharge {
			return errAutoChargeSchemaMissing
		}
		return nil // migration 241 absente : rien à enregistrer
	}
	if err != nil {
		return fmt.Errorf("booking guarantee: save auto charge: %w", err)
	}
	return nil
}

// errAutoChargeSchemaMissing : activation du prélèvement automatique sans la
// migration 241.
var errAutoChargeSchemaMissing = errors.New("booking guarantee: guarantee_auto_charge column missing (migration 241)")

// StripeAccountID : compte Stripe Connect enregistré de l'établissement (""
// sans compte).
func (r *Repository) StripeAccountID(ctx context.Context, merchantID string) (string, error) {
	var id sql.NullString
	err := r.conn(ctx).QueryRowContext(ctx, `
		SELECT account_id FROM stripe_accounts
		WHERE merchant_id = ? AND COALESCE(TRIM(account_id), '') <> ''
		LIMIT 1`, merchantID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("booking guarantee: stripe account: %w", err)
	}
	return strings.TrimSpace(id.String), nil
}

// NoShowVAT : taux de la catégorie de TVA des frais (-2, D15) et si elle est
// active. ok=false si la catégorie n'existe pas.
func (r *Repository) NoShowVAT(ctx context.Context) (rate float64, enabled, ok bool, err error) {
	err = r.conn(ctx).QueryRowContext(ctx,
		`SELECT tva_rate, enabled FROM tva_categories WHERE tva_id = ?`, models.TVACategoryNoShowID).Scan(&rate, &enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, false, nil
	}
	if err != nil {
		return 0, false, false, fmt.Errorf("booking guarantee: no-show vat: %w", err)
	}
	return rate, enabled, true, nil
}

// --- Réservation ------------------------------------------------------------

// BookingInfo : ce que le module lit d'une réservation et de son client.
type BookingInfo struct {
	BookingID        string
	BookingNumber    string
	MerchantID       string
	MerchantName     string
	MerchantSlug     string // bookings_settings.code (adresse /restaurant/{slug})
	Timezone         string
	Status           string
	LateCancellation bool
	PartySize        int
	StartAt          time.Time
	CustomerID       string
	CustomerName     string
	CustomerEmail    string
	CustomerPhone    string
	MerchantPhone    string
	// CancelledBy : bookings.cancelled_by (CUSTOMER pour une annulation par
	// le client, identifiant de l'utilisateur pour le personnel).
	CancelledBy string
}

// Booking lit une réservation de l'établissement (models.ErrNotFound sinon).
func (r *Repository) Booking(ctx context.Context, merchantID, bookingID string) (BookingInfo, error) {
	var b BookingInfo
	id, err := strconv.ParseInt(strings.TrimSpace(bookingID), 10, 64)
	if err != nil {
		return b, models.ErrNotFound
	}
	var name, email, phone, tz, slug, cancelledBy sql.NullString
	err = r.conn(ctx).QueryRowContext(ctx, `
		SELECT CAST(b.booking_id AS TEXT), b.booking_number, b.merchant_id, COALESCE(m.fullname, ''),
		       m.timezone, b.status, b.late_cancellation, b.party_size, b.booking_date_from,
		       CAST(b.customer_id AS TEXT), c.customer_name, c.customer_email, c.customer_tel,
		       (SELECT s.code FROM bookings_settings s WHERE s.merchant_id = b.merchant_id ORDER BY s.id LIMIT 1),
		       CAST(b.cancelled_by AS TEXT), COALESCE(m.merchanttel, '')
		FROM bookings b
		LEFT JOIN merchant m ON CAST(m.id AS TEXT) = b.merchant_id
		LEFT JOIN customer c ON c.customer_id = b.customer_id
		WHERE b.booking_id = ? AND b.merchant_id = ?`, id, merchantID).Scan(
		&b.BookingID, &b.BookingNumber, &b.MerchantID, &b.MerchantName,
		&tz, &b.Status, &b.LateCancellation, &b.PartySize, &b.StartAt,
		&b.CustomerID, &name, &email, &phone, &slug, &cancelledBy, &b.MerchantPhone)
	if errors.Is(err, sql.ErrNoRows) {
		return b, models.ErrNotFound
	}
	if err != nil {
		return b, fmt.Errorf("booking guarantee: read booking: %w", err)
	}
	b.Timezone = tz.String
	b.MerchantSlug = strings.TrimSpace(slug.String)
	b.CustomerName, b.CustomerEmail, b.CustomerPhone = name.String, email.String, phone.String
	b.CancelledBy = strings.TrimSpace(cancelledBy.String)
	b.MerchantPhone = strings.TrimSpace(b.MerchantPhone)
	return b, nil
}

// SetLateCancellation marque (ou non) une réservation comme annulée tardivement.
func (r *Repository) SetLateCancellation(ctx context.Context, merchantID, bookingID string, late bool) error {
	_, err := r.conn(ctx).ExecContext(ctx,
		`UPDATE bookings SET late_cancellation = ? WHERE booking_id = ? AND merchant_id = ?`,
		late, bookingID, merchantID)
	return err
}

// --- Empreintes ---------------------------------------------------------------

const guaranteeColumns = `id, CAST(booking_id AS TEXT), merchant_id, status, amount_per_person_cents, party_size,
	free_cancellation_hours, policy_text, policy_accepted_at, COALESCE(stripe_account_id, ''),
	COALESCE(stripe_customer_id, ''), COALESCE(checkout_session_id, ''), COALESCE(setup_intent_id, ''),
	COALESCE(payment_method_id, ''), COALESCE(card_brand, ''), COALESCE(card_last4, ''),
	charged_amount_cents, refunded_amount_cents, COALESCE(CAST(fee_order_id AS TEXT), ''),
	charge_deadline, released_at, COALESCE(released_reason, ''), created_at, updated_at,
	COALESCE((to_jsonb(booking_guarantees)->>'auto_charge')::boolean, false),
	(to_jsonb(booking_guarantees)->>'auto_charge_at')::timestamptz`

// Les colonnes de la migration 241 (auto_charge, auto_charge_at) sont lues par
// to_jsonb : sans elles, les lectures ne tombent pas (prélèvement automatique
// absent). Les requêtes qui utilisent guaranteeColumns lisent donc la table
// sans alias.

type rowScanner interface {
	Scan(dest ...any) error
}

func scanGuarantee(s rowScanner) (*Guarantee, error) {
	var g Guarantee
	var accepted, released, autoAt sql.NullTime
	var charged sql.NullInt64
	err := s.Scan(&g.ID, &g.BookingID, &g.MerchantID, &g.Status, &g.AmountPerPersonCents, &g.PartySize,
		&g.FreeCancellationHours, &g.PolicyText, &accepted, &g.StripeAccountID,
		&g.StripeCustomerID, &g.CheckoutSessionID, &g.SetupIntentID,
		&g.PaymentMethodID, &g.CardBrand, &g.CardLast4,
		&charged, &g.RefundedAmountCents, &g.FeeOrderID,
		&g.ChargeDeadline, &released, &g.ReleasedReason, &g.CreatedAt, &g.UpdatedAt,
		&g.AutoCharge, &autoAt)
	if err != nil {
		return nil, err
	}
	if autoAt.Valid {
		t := autoAt.Time
		g.AutoChargeAt = &t
	}
	g.CardLast4 = strings.TrimSpace(g.CardLast4)
	if accepted.Valid {
		t := accepted.Time
		g.PolicyAcceptedAt = &t
	}
	if released.Valid {
		t := released.Time
		g.ReleasedAt = &t
	}
	if charged.Valid {
		v := int(charged.Int64)
		g.ChargedAmountCents = &v
	}
	return &g, nil
}

// InsertAwaiting crée l'empreinte d'une réservation qui attend la carte, dans
// la transaction de création de la réservation.
func (r *Repository) InsertAwaiting(ctx context.Context, g Guarantee) (int64, error) {
	bookingID, err := strconv.ParseInt(strings.TrimSpace(g.BookingID), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("booking guarantee: booking id %q: %w", g.BookingID, err)
	}
	var id int64
	err = r.conn(ctx).QueryRowContext(ctx, `
		INSERT INTO booking_guarantees (
			booking_id, merchant_id, status, amount_per_person_cents, party_size,
			free_cancellation_hours, policy_text, policy_accepted_at, stripe_account_id, charge_deadline
		) VALUES (?, ?, ?, ?, ?, ?, ?, now(), ?, ?)
		RETURNING id`,
		bookingID, g.MerchantID, StatusAwaiting, g.AmountPerPersonCents, g.PartySize,
		g.FreeCancellationHours, g.PolicyText, nullIfEmpty(g.StripeAccountID), g.ChargeDeadline).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("booking guarantee: insert: %w", err)
	}
	return id, nil
}

// ByBooking : empreinte d'une réservation de l'établissement (nil si aucune).
func (r *Repository) ByBooking(ctx context.Context, merchantID, bookingID string) (*Guarantee, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(bookingID), 10, 64)
	if err != nil {
		return nil, nil
	}
	g, err := scanGuarantee(r.conn(ctx).QueryRowContext(ctx,
		`SELECT `+guaranteeColumns+` FROM booking_guarantees WHERE booking_id = ? AND merchant_id = ?`, id, merchantID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("booking guarantee: read: %w", err)
	}
	return g, nil
}

// ByID : empreinte par identifiant (nil si aucune).
func (r *Repository) ByID(ctx context.Context, id int64) (*Guarantee, error) {
	g, err := scanGuarantee(r.conn(ctx).QueryRowContext(ctx,
		`SELECT `+guaranteeColumns+` FROM booking_guarantees WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("booking guarantee: read %d: %w", id, err)
	}
	return g, nil
}

// LockByBooking relit l'empreinte en la verrouillant (FOR UPDATE), dans la
// transaction de l'appelant.
func (r *Repository) LockByBooking(ctx context.Context, merchantID, bookingID string) (*Guarantee, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(bookingID), 10, 64)
	if err != nil {
		return nil, nil
	}
	g, err := scanGuarantee(r.conn(ctx).QueryRowContext(ctx,
		`SELECT `+guaranteeColumns+` FROM booking_guarantees WHERE booking_id = ? AND merchant_id = ? FOR UPDATE`, id, merchantID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("booking guarantee: lock: %w", err)
	}
	return g, nil
}

// set : une colonne modifiée par une transition (nom écrit dans le code,
// jamais venu d'une requête).
type set struct {
	col string
	val any
}

// Transition fait passer l'empreinte id d'un des statuts from à to, avec les
// colonnes données. Faux si l'empreinte n'était dans aucun de ces statuts :
// la transition a déjà eu lieu (webhook reçu deux fois, double clic) ou
// n'est plus permise ; l'appelant ne fait alors rien d'autre.
func (r *Repository) Transition(ctx context.Context, id int64, from []string, to string, sets ...set) (bool, error) {
	if len(from) == 0 {
		return false, errors.New("booking guarantee: transition without origin")
	}
	var b strings.Builder
	args := make([]any, 0, len(sets)+len(from)+2)
	b.WriteString(`UPDATE booking_guarantees SET status = ?, updated_at = now()`)
	args = append(args, to)
	for _, s := range sets {
		b.WriteString(", " + s.col + " = ?")
		args = append(args, s.val)
	}
	b.WriteString(` WHERE id = ? AND status IN (` + placeholders(len(from)) + `)`)
	args = append(args, id)
	for _, f := range from {
		args = append(args, f)
	}
	res, err := r.conn(ctx).ExecContext(ctx, b.String(), args...)
	if err != nil {
		return false, fmt.Errorf("booking guarantee: transition %d -> %s: %w", id, to, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

// SetCheckout enregistre le client Stripe et la session d'enregistrement de
// carte d'une empreinte qui attend sa carte.
func (r *Repository) SetCheckout(ctx context.Context, id int64, customerID, sessionID string) error {
	_, err := r.conn(ctx).ExecContext(ctx, `
		UPDATE booking_guarantees
		SET stripe_customer_id = ?, checkout_session_id = ?, updated_at = now()
		WHERE id = ? AND status = ?`, customerID, sessionID, id, StatusAwaiting)
	return err
}

// SetPartySize met à jour le nombre de couverts d'une empreinte encore
// prélevable (modification de la réservation).
func (r *Repository) SetPartySize(ctx context.Context, id int64, partySize int) error {
	_, err := r.conn(ctx).ExecContext(ctx, `
		UPDATE booking_guarantees SET party_size = ?, updated_at = now()
		WHERE id = ? AND status IN (?, ?, ?)`, partySize, id, StatusAwaiting, StatusActive, StatusChargeFailed)
	return err
}

// SetChargeDeadline : nouvelle échéance (réservation déplacée).
func (r *Repository) SetChargeDeadline(ctx context.Context, id int64, deadline time.Time) error {
	_, err := r.conn(ctx).ExecContext(ctx, `
		UPDATE booking_guarantees SET charge_deadline = ?, updated_at = now()
		WHERE id = ? AND status IN (?, ?, ?, ?)`, deadline, id, StatusAwaiting, StatusActive, StatusChargeFailed, StatusRequiresAction)
	return err
}

// AddRefunded porte le cumul remboursé à total s'il est plus grand que celui
// enregistré, et renvoie l'écart (0 = déjà enregistré). Dans la transaction
// de l'appelant, qui tient le verrou de l'empreinte.
func (r *Repository) AddRefunded(ctx context.Context, id int64, total int) (int, error) {
	var before int
	if err := r.conn(ctx).QueryRowContext(ctx,
		`SELECT refunded_amount_cents FROM booking_guarantees WHERE id = ? FOR UPDATE`, id).Scan(&before); err != nil {
		return 0, fmt.Errorf("booking guarantee: refunded: %w", err)
	}
	if total <= before {
		return 0, nil
	}
	if _, err := r.conn(ctx).ExecContext(ctx,
		`UPDATE booking_guarantees SET refunded_amount_cents = ?, updated_at = now() WHERE id = ?`, total, id); err != nil {
		return 0, fmt.Errorf("booking guarantee: refunded: %w", err)
	}
	return total - before, nil
}

// --- Tentatives ---------------------------------------------------------------

const attemptColumns = `id, guarantee_id, attempt_no, kind, amount_cents, fee_label,
	COALESCE(payment_intent_id, ''), COALESCE(checkout_session_id, ''), status,
	COALESCE(decline_code, ''), COALESCE(error_message, ''), COALESCE(actor_user_id, ''),
	actor_source, COALESCE(CAST(fee_order_id AS TEXT), ''), created_at, updated_at`

func scanAttempt(s rowScanner) (*Attempt, error) {
	var a Attempt
	err := s.Scan(&a.ID, &a.GuaranteeID, &a.AttemptNo, &a.Kind, &a.AmountCents, &a.FeeLabel,
		&a.PaymentIntentID, &a.CheckoutSessionID, &a.Status,
		&a.DeclineCode, &a.ErrorMessage, &a.ActorUserID,
		&a.ActorSource, &a.FeeOrderID, &a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// InsertAttempt crée une tentative au numéro suivant. ErrAttemptInProgress si
// une tentative est déjà en cours.
func (r *Repository) InsertAttempt(ctx context.Context, a Attempt) (*Attempt, error) {
	db := r.conn(ctx)
	var next int
	if err := db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(attempt_no), 0) + 1 FROM booking_guarantee_attempts WHERE guarantee_id = ?`,
		a.GuaranteeID).Scan(&next); err != nil {
		return nil, fmt.Errorf("booking guarantee: attempt number: %w", err)
	}
	a.AttemptNo = next
	a.Status = AttemptPending
	err := db.QueryRowContext(ctx, `
		INSERT INTO booking_guarantee_attempts (
			guarantee_id, attempt_no, kind, amount_cents, fee_label, status, actor_user_id, actor_source
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		RETURNING id, created_at, updated_at`,
		a.GuaranteeID, a.AttemptNo, a.Kind, a.AmountCents, a.FeeLabel, a.Status,
		nullIfEmpty(a.ActorUserID), a.ActorSource).Scan(&a.ID, &a.CreatedAt, &a.UpdatedAt)
	if dbx.IsDuplicateEntry(err) {
		return nil, ErrAttemptInProgress
	}
	if err != nil {
		return nil, fmt.Errorf("booking guarantee: insert attempt: %w", err)
	}
	return &a, nil
}

// CountAttempts : nombre de tentatives d'un type pour une empreinte.
func (r *Repository) CountAttempts(ctx context.Context, guaranteeID int64, kind string) (int, error) {
	var n int
	err := r.conn(ctx).QueryRowContext(ctx,
		`SELECT COUNT(*) FROM booking_guarantee_attempts WHERE guarantee_id = ? AND kind = ?`,
		guaranteeID, kind).Scan(&n)
	return n, err
}

// SetAttemptStripeRefs enregistre le PaymentIntent et/ou la session d'une
// tentative (valeurs vides ignorées).
func (r *Repository) SetAttemptStripeRefs(ctx context.Context, attemptID int64, paymentIntentID, sessionID string) error {
	_, err := r.conn(ctx).ExecContext(ctx, `
		UPDATE booking_guarantee_attempts
		SET payment_intent_id = COALESCE(?, payment_intent_id),
		    checkout_session_id = COALESCE(?, checkout_session_id),
		    updated_at = now()
		WHERE id = ?`, nullIfEmpty(paymentIntentID), nullIfEmpty(sessionID), attemptID)
	return err
}

// FinishAttempt fait passer une tentative d'un des statuts from à to. Faux si
// elle n'y était plus (déjà conclue).
func (r *Repository) FinishAttempt(ctx context.Context, attemptID int64, from []string, to, declineCode, message string) (bool, error) {
	args := []any{to, nullIfEmpty(declineCode), nullIfEmpty(truncate(message, 500)), attemptID}
	for _, f := range from {
		args = append(args, f)
	}
	res, err := r.conn(ctx).ExecContext(ctx, `
		UPDATE booking_guarantee_attempts
		SET status = ?, decline_code = ?, error_message = ?, updated_at = now()
		WHERE id = ? AND status IN (`+placeholders(len(from))+`)`, args...)
	if err != nil {
		return false, fmt.Errorf("booking guarantee: finish attempt %d: %w", attemptID, err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// SetAttemptFeeOrder rattache la commande de frais à la tentative et à son
// empreinte. Faux si la tentative l'avait déjà : seul le premier rattachement
// envoie l'e-mail au client.
func (r *Repository) SetAttemptFeeOrder(ctx context.Context, attemptID, guaranteeID int64, orderID string) (bool, error) {
	db := r.conn(ctx)
	res, err := db.ExecContext(ctx,
		`UPDATE booking_guarantee_attempts SET fee_order_id = ?, updated_at = now() WHERE id = ? AND fee_order_id IS NULL`,
		orderID, attemptID)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	_, err = db.ExecContext(ctx,
		`UPDATE booking_guarantees SET fee_order_id = ?, updated_at = now() WHERE id = ?`, orderID, guaranteeID)
	return err == nil, err
}

// UpdatePaymentFees enregistre les frais Stripe du paiement d'un
// PaymentIntent (même calcul que les webhooks : stripe_payments, puis fee et
// net_amount du paiement).
func (r *Repository) UpdatePaymentFees(ctx context.Context, paymentIntentID string, wrFees, stripeFees, totalFee int64) error {
	db := r.conn(ctx)
	if _, err := db.ExecContext(ctx,
		`UPDATE stripe_payments SET wello_resto_total_fees = ?, stripe_total_fees = ? WHERE payment_intent_id = ?`,
		wrFees, stripeFees, paymentIntentID); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `UPDATE payments p SET fee = ?, net_amount = p.amount - ?
		WHERE EXISTS (SELECT 1 FROM stripe_payments sp WHERE sp.payment_id = p.payment_id AND sp.payment_intent_id = ?)`,
		totalFee, totalFee, paymentIntentID)
	return err
}

// SucceededAttempt : tentative réussie d'une empreinte (nil si aucune).
func (r *Repository) SucceededAttempt(ctx context.Context, guaranteeID int64) (*Attempt, error) {
	a, err := scanAttempt(r.conn(ctx).QueryRowContext(ctx,
		`SELECT `+attemptColumns+` FROM booking_guarantee_attempts WHERE guarantee_id = ? AND status = ? ORDER BY id DESC LIMIT 1`,
		guaranteeID, AttemptSucceeded))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("booking guarantee: succeeded attempt: %w", err)
	}
	return a, nil
}

// LastAttempt : dernière tentative d'une empreinte (nil si aucune).
func (r *Repository) LastAttempt(ctx context.Context, guaranteeID int64) (*Attempt, error) {
	a, err := scanAttempt(r.conn(ctx).QueryRowContext(ctx,
		`SELECT `+attemptColumns+` FROM booking_guarantee_attempts WHERE guarantee_id = ? ORDER BY attempt_no DESC LIMIT 1`,
		guaranteeID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("booking guarantee: last attempt: %w", err)
	}
	return a, nil
}

// AttemptByID, AttemptByIntent, AttemptBySession : nil si aucune.
func (r *Repository) AttemptByID(ctx context.Context, id int64) (*Attempt, error) {
	return r.oneAttempt(ctx, `id = ?`, id)
}

func (r *Repository) AttemptByIntent(ctx context.Context, paymentIntentID string) (*Attempt, error) {
	if strings.TrimSpace(paymentIntentID) == "" {
		return nil, nil
	}
	return r.oneAttempt(ctx, `payment_intent_id = ?`, paymentIntentID)
}

func (r *Repository) AttemptBySession(ctx context.Context, sessionID string) (*Attempt, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	return r.oneAttempt(ctx, `checkout_session_id = ?`, sessionID)
}

func (r *Repository) oneAttempt(ctx context.Context, where string, arg any) (*Attempt, error) {
	a, err := scanAttempt(r.conn(ctx).QueryRowContext(ctx,
		`SELECT `+attemptColumns+` FROM booking_guarantee_attempts WHERE `+where+` ORDER BY id LIMIT 1`, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("booking guarantee: read attempt: %w", err)
	}
	return a, nil
}

// Attempts : tentatives d'une empreinte, de la plus ancienne à la plus récente.
func (r *Repository) Attempts(ctx context.Context, guaranteeID int64) ([]Attempt, error) {
	rows, err := r.conn(ctx).QueryContext(ctx,
		`SELECT `+attemptColumns+` FROM booking_guarantee_attempts WHERE guarantee_id = ? ORDER BY attempt_no`, guaranteeID)
	if err != nil {
		return nil, fmt.Errorf("booking guarantee: attempts: %w", err)
	}
	defer rows.Close()
	out := []Attempt{}
	for rows.Next() {
		a, err := scanAttempt(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// --- Listes des tâches --------------------------------------------------------

// AwaitingBefore : empreintes qui attendent leur carte sans changement depuis
// before (updated_at : une nouvelle session, « Réessayer », prolonge l'attente).
func (r *Repository) AwaitingBefore(ctx context.Context, before time.Time, limit int) ([]Guarantee, error) {
	return r.listGuarantees(ctx, `status = ? AND updated_at < ? ORDER BY id LIMIT ?`, StatusAwaiting, before, limit)
}

// StuckBooking : réservation restée « awaiting_guarantee » alors que son
// empreinte n'attend plus (ou n'existe pas) : la suite n'a pas été appliquée
// (arrêt du serveur entre deux étapes).
type StuckBooking struct {
	MerchantID      string
	BookingID       string
	GuaranteeStatus string // "" sans empreinte
}

// StuckAwaitingBookings : réservations « awaiting_guarantee » créées avant
// before dont l'empreinte n'est pas « awaiting ».
func (r *Repository) StuckAwaitingBookings(ctx context.Context, before time.Time, limit int) ([]StuckBooking, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `
		SELECT b.merchant_id, CAST(b.booking_id AS TEXT), COALESCE(g.status, '')
		FROM bookings b
		LEFT JOIN booking_guarantees g ON g.booking_id = b.booking_id
		WHERE b.status = 'awaiting_guarantee' AND b.creation_date < ?
		  AND (g.id IS NULL OR g.status <> ?)
		ORDER BY b.booking_id
		LIMIT ?`, before, StatusAwaiting, limit)
	if err != nil {
		return nil, fmt.Errorf("booking guarantee: stuck bookings: %w", err)
	}
	defer rows.Close()
	out := []StuckBooking{}
	for rows.Next() {
		var sb StuckBooking
		if err := rows.Scan(&sb.MerchantID, &sb.BookingID, &sb.GuaranteeStatus); err != nil {
			return nil, err
		}
		out = append(out, sb)
	}
	return out, rows.Err()
}

// ToRelease : empreintes encore prélevables dont la carte doit être libérée :
// échéance passée, ou réservation venue, refusée ou annulée à temps (§9.1).
func (r *Repository) ToRelease(ctx context.Context, now time.Time, limit int) ([]Guarantee, error) {
	return r.listGuarantees(ctx, `status IN (?, ?, ?) AND (
			charge_deadline < ?
			OR EXISTS (SELECT 1 FROM bookings b WHERE b.booking_id = booking_guarantees.booking_id
			           AND (b.status IN ('completed', '0', 'denied', 'DENIED')
			                OR (b.status IN ('cancelled', 'CANCELED') AND b.late_cancellation = FALSE))))
		ORDER BY id LIMIT ?`,
		StatusActive, StatusChargeFailed, StatusRequiresAction, now, limit)
}

// ChargePendingBefore : empreintes en cours de prélèvement depuis avant before
// sans tentative en cours (tentative perdue : réponse jamais enregistrée).
func (r *Repository) ChargePendingBefore(ctx context.Context, before time.Time, limit int) ([]Guarantee, error) {
	return r.listGuarantees(ctx, `status = ? AND updated_at < ?
		AND NOT EXISTS (SELECT 1 FROM booking_guarantee_attempts a WHERE a.guarantee_id = booking_guarantees.id AND a.status = ?)
		ORDER BY id LIMIT ?`, StatusChargePending, before, AttemptPending, limit)
}

func (r *Repository) listGuarantees(ctx context.Context, where string, args ...any) ([]Guarantee, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT `+guaranteeColumns+` FROM booking_guarantees WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("booking guarantee: list: %w", err)
	}
	defer rows.Close()
	out := []Guarantee{}
	for rows.Next() {
		g, err := scanGuarantee(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *g)
	}
	return out, rows.Err()
}

// PendingAttemptsBefore : tentatives en cours créées avant before.
func (r *Repository) PendingAttemptsBefore(ctx context.Context, before time.Time, limit int) ([]Attempt, error) {
	return r.listAttempts(ctx, `status = ? AND created_at < ? ORDER BY id LIMIT ?`, AttemptPending, before, limit)
}

// SucceededWithoutOrder : prélèvements réussis dont la commande de frais n'a
// pas été créée (§8.1).
func (r *Repository) SucceededWithoutOrder(ctx context.Context, limit int) ([]Attempt, error) {
	return r.listAttempts(ctx, `status = ? AND fee_order_id IS NULL AND payment_intent_id IS NOT NULL ORDER BY id LIMIT ?`, AttemptSucceeded, limit)
}

// AttemptsMissingFees : prélèvements réussis depuis since dont les frais
// Stripe ne sont pas encore enregistrés (Stripe ne les donne pas toujours
// juste après le prélèvement).
func (r *Repository) AttemptsMissingFees(ctx context.Context, since time.Time, limit int) ([]Attempt, error) {
	return r.listAttempts(ctx, `status = ? AND fee_order_id IS NOT NULL AND payment_intent_id IS NOT NULL AND updated_at > ?
		AND EXISTS (SELECT 1 FROM stripe_payments sp WHERE sp.payment_intent_id = booking_guarantee_attempts.payment_intent_id
		            AND sp.stripe_total_fees = 0)
		ORDER BY id LIMIT ?`, AttemptSucceeded, since, limit)
}

func (r *Repository) listAttempts(ctx context.Context, where string, args ...any) ([]Attempt, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT `+attemptColumns+` FROM booking_guarantee_attempts WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("booking guarantee: list attempts: %w", err)
	}
	defer rows.Close()
	out := []Attempt{}
	for rows.Next() {
		a, err := scanAttempt(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// ToProcessItem : réservation absente ou annulée tardivement dont la carte
// peut encore être prélevée (liste « Empreintes à traiter »).
type ToProcessItem struct {
	BookingID        string    `json:"booking_id"`
	BookingNumber    string    `json:"booking_number"`
	BookingStatus    string    `json:"booking_status"`
	LateCancellation bool      `json:"late_cancellation"`
	StartAt          time.Time `json:"start_at"`
	PartySize        int       `json:"party_size"`
	CustomerName     string    `json:"customer_name"`
	GuaranteeStatus  string    `json:"guarantee_status"`
	MaxAmountCents   int       `json:"max_amount_cents"`
	ChargeDeadline   time.Time `json:"charge_deadline"`
	CardBrand        string    `json:"card_brand,omitempty"`
	CardLast4        string    `json:"card_last4,omitempty"`
	// AutoChargeAt : prélèvement automatique prévu (§19), nil sinon.
	AutoChargeAt *time.Time `json:"auto_charge_at,omitempty"`
}

// ToProcess : liste « Empreintes à traiter » d'un établissement (§7.1).
func (r *Repository) ToProcess(ctx context.Context, merchantID string, now time.Time) ([]ToProcessItem, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `
		SELECT CAST(b.booking_id AS TEXT), b.booking_number, b.status, b.late_cancellation, b.booking_date_from,
		       g.party_size, COALESCE(c.customer_name, ''), g.status,
		       g.amount_per_person_cents * g.party_size, g.charge_deadline,
		       COALESCE(g.card_brand, ''), COALESCE(g.card_last4, ''),
		       (to_jsonb(g)->>'auto_charge_at')::timestamptz
		FROM booking_guarantees g
		INNER JOIN bookings b ON b.booking_id = g.booking_id
		LEFT JOIN customer c ON c.customer_id = b.customer_id
		WHERE g.merchant_id = ?
		  AND g.status IN (?, ?, ?)
		  AND g.charge_deadline >= ?
		  AND (b.status = 'no_show' OR (b.status IN ('cancelled', 'CANCELED') AND b.late_cancellation = TRUE))
		ORDER BY b.booking_date_from DESC`,
		merchantID, StatusActive, StatusChargeFailed, StatusRequiresAction, now)
	if err != nil {
		return nil, fmt.Errorf("booking guarantee: to process: %w", err)
	}
	defer rows.Close()
	out := []ToProcessItem{}
	for rows.Next() {
		var it ToProcessItem
		var autoAt sql.NullTime
		if err := rows.Scan(&it.BookingID, &it.BookingNumber, &it.BookingStatus, &it.LateCancellation, &it.StartAt,
			&it.PartySize, &it.CustomerName, &it.GuaranteeStatus,
			&it.MaxAmountCents, &it.ChargeDeadline, &it.CardBrand, &it.CardLast4, &autoAt); err != nil {
			return nil, err
		}
		it.CardLast4 = strings.TrimSpace(it.CardLast4)
		if autoAt.Valid && it.GuaranteeStatus == StatusActive {
			t := autoAt.Time
			it.AutoChargeAt = &t
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// HistoryItem : événement guarantee_* d'une réservation (fiche de l'empreinte).
type HistoryItem struct {
	EventType string         `json:"event_type"`
	Source    string         `json:"source,omitempty"`
	Actor     string         `json:"actor,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

// History : événements guarantee_* d'une réservation, du plus ancien au plus
// récent.
func (r *Repository) History(ctx context.Context, merchantID, bookingID string) ([]HistoryItem, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(bookingID), 10, 64)
	if err != nil {
		return []HistoryItem{}, nil
	}
	rows, err := r.conn(ctx).QueryContext(ctx, `
		SELECT event_type, COALESCE(source, ''), COALESCE(actor, ''), COALESCE(CAST(metadata AS TEXT), ''), created_at
		FROM booking_events
		WHERE merchant_id = ? AND booking_id = ? AND event_type LIKE 'guarantee\_%'
		ORDER BY created_at, id`, merchantID, id)
	if err != nil {
		return nil, fmt.Errorf("booking guarantee: history: %w", err)
	}
	defer rows.Close()
	out := []HistoryItem{}
	for rows.Next() {
		var it HistoryItem
		var raw string
		if err := rows.Scan(&it.EventType, &it.Source, &it.Actor, &raw, &it.CreatedAt); err != nil {
			return nil, err
		}
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &it.Metadata)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// --- Utilitaires ----------------------------------------------------------------

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

func nullIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// --- Prélèvement automatique (§19, migration 241) ----------------------------

// SetAutoChargeFlag : le texte accepté par le client annonce le prélèvement
// automatique (création de l'empreinte).
func (r *Repository) SetAutoChargeFlag(ctx context.Context, id int64) error {
	_, err := r.conn(ctx).ExecContext(ctx, `UPDATE booking_guarantees SET auto_charge = TRUE WHERE id = ?`, id)
	return err
}

// ScheduleAutoCharge prévoit le prélèvement automatique d'une empreinte active
// qui l'annonçait. Faux s'il est déjà prévu (ou plus possible) : l'annonce au
// client ne part qu'une fois.
func (r *Repository) ScheduleAutoCharge(ctx context.Context, id int64, at time.Time) (bool, error) {
	res, err := r.conn(ctx).ExecContext(ctx, `
		UPDATE booking_guarantees SET auto_charge_at = ?, updated_at = now()
		WHERE id = ? AND status = ? AND auto_charge = TRUE AND auto_charge_at IS NULL`, at, id, StatusActive)
	if err != nil {
		return false, fmt.Errorf("booking guarantee: schedule auto charge: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// ClearAutoCharge retire le prélèvement automatique prévu. Faux s'il n'y en
// avait pas.
func (r *Repository) ClearAutoCharge(ctx context.Context, id int64) (bool, error) {
	res, err := r.conn(ctx).ExecContext(ctx, `
		UPDATE booking_guarantees SET auto_charge_at = NULL, updated_at = now()
		WHERE id = ? AND auto_charge_at IS NOT NULL`, id)
	if err != nil {
		return false, fmt.Errorf("booking guarantee: clear auto charge: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// AutoChargeAnnounced : l'annonce au client du prélèvement prévu à at est
// enregistrée (événement guarantee_auto_charge_scheduled, écrit après l'envoi
// de l'e-mail). Garde-fou : jamais de prélèvement automatique non annoncé.
func (r *Repository) AutoChargeAnnounced(ctx context.Context, merchantID, bookingID string, at time.Time) (bool, error) {
	var ok bool
	err := r.conn(ctx).QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM booking_events
			WHERE merchant_id = ? AND booking_id = CAST(? AS INTEGER) AND event_type = ?
			  AND (metadata->>'auto_charge_at')::timestamptz BETWEEN ? AND ?)`,
		merchantID, bookingID, bookingevents.TypeGuaranteeAutoChargeScheduled,
		at.Add(-time.Second), at.Add(time.Second)).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("booking guarantee: auto charge notice lookup: %w", err)
	}
	return ok, nil
}

// DisableAutoCharge : plus de prélèvement automatique pour cette empreinte
// (annonce introuvable) ; le personnel garde la main.
func (r *Repository) DisableAutoCharge(ctx context.Context, id int64) error {
	_, err := r.conn(ctx).ExecContext(ctx, `
		UPDATE booking_guarantees SET auto_charge = FALSE, auto_charge_at = NULL, updated_at = now() WHERE id = ?`, id)
	return err
}

// AutoChargesDue : empreintes actives dont le prélèvement automatique est dû.
func (r *Repository) AutoChargesDue(ctx context.Context, now time.Time, limit int) ([]Guarantee, error) {
	return r.listGuarantees(ctx, `status = ? AND auto_charge_at IS NOT NULL AND auto_charge_at <= ?
		ORDER BY auto_charge_at LIMIT ?`, StatusActive, now, limit)
}

// AutoChargesToSchedule : empreintes actives qui annonçaient le prélèvement
// automatique, réservation absente ou annulée tardivement par le client, sans
// prélèvement prévu ni tentative, encore assez loin de leur échéance
// (rattrapage d'un changement de réservation non suivi). latestDeadline :
// échéance minimale pour qu'un prélèvement puisse encore être prévu.
func (r *Repository) AutoChargesToSchedule(ctx context.Context, latestDeadline time.Time, limit int) ([]Guarantee, error) {
	return r.listGuarantees(ctx, `status = ? AND auto_charge = TRUE AND auto_charge_at IS NULL AND charge_deadline > ?
		AND NOT EXISTS (SELECT 1 FROM booking_guarantee_attempts a WHERE a.guarantee_id = booking_guarantees.id)
		AND EXISTS (SELECT 1 FROM bookings b WHERE b.booking_id = booking_guarantees.booking_id
		            AND (b.status = 'no_show'
		                 OR (b.status IN ('cancelled', 'CANCELED') AND b.late_cancellation = TRUE AND b.cancelled_by = ?)))
		ORDER BY id LIMIT ?`, StatusActive, latestDeadline, cancelledByCustomer, limit)
}

// cancelledByCustomer : bookings.cancelled_by d'une annulation par le client
// (bookingcore.ResolveCancellationActor("customer", "")).
const cancelledByCustomer = "CUSTOMER"

// MerchantAlertEmail : adresse de l'établissement pour les alertes au
// personnel (merchant.email, à défaut le premier admin actif). "" si aucune.
func (r *Repository) MerchantAlertEmail(ctx context.Context, merchantID string) (string, error) {
	var email string
	err := r.conn(ctx).QueryRowContext(ctx, `
		SELECT COALESCE(NULLIF(TRIM(m.email), ''), (
		           SELECT u.email
		           FROM users_rights ur
		           JOIN users u ON u.user_id = ur.user_id
		           WHERE ur.merchant_id = CAST(m.id AS TEXT) AND ur.admin = TRUE AND ur.enabled = TRUE
		           ORDER BY u.created_at ASC
		           LIMIT 1), '')
		FROM merchant m
		WHERE CAST(m.id AS TEXT) = ?`, merchantID).Scan(&email)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("booking guarantee: merchant e-mail: %w", err)
	}
	return strings.TrimSpace(email), nil
}
