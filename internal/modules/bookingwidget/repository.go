package bookingwidget

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"welloresto-api/internal/database/dbx"
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

// merchantInfo : ce que le widget sait d'un établissement.
type merchantInfo struct {
	MerchantID     string
	Slug           string
	PrimaryColor   string
	BookingEnabled bool
}

// bookingEnabledSQL : réservation en ligne ouverte — réglages activés, module
// compris dans l'abonnement, abonnement ni suspendu ni résilié (même règle
// que franchises.merchantReservationEnabled).
const bookingEnabledSQL = `EXISTS (SELECT 1 FROM bookings_settings be
	LEFT JOIN subscriptions sub ON sub.merchant_id = be.merchant_id
	LEFT JOIN packages p ON p.id = sub.package_id
	WHERE be.id = bs.id AND be.enabled = TRUE
		AND COALESCE(sub.bookings_enabled, p.bookings_enabled, TRUE)
		AND (sub.status IS NULL OR sub.status NOT IN ('suspended', 'canceled')))`

const merchantInfoSelect = `
	SELECT bs.merchant_id, bs.code, COALESCE(mp.primary_color, ''), ` + bookingEnabledSQL + `
	FROM bookings_settings bs
	LEFT JOIN merchant_parameters mp ON mp.merchant_id = bs.merchant_id`

func (r *Repository) scanMerchantInfo(ctx context.Context, where string, arg interface{}) (*merchantInfo, error) {
	db := dbx.GetDB(ctx, r.db)
	var m merchantInfo
	err := db.QueryRowContext(ctx, merchantInfoSelect+` WHERE `+where+` ORDER BY bs.id LIMIT 1`, arg).
		Scan(&m.MerchantID, &m.Slug, &m.PrimaryColor, &m.BookingEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// MerchantByID : nil si la réservation n'a jamais été configurée.
func (r *Repository) MerchantByID(ctx context.Context, merchantID string) (*merchantInfo, error) {
	return r.scanMerchantInfo(ctx, `bs.merchant_id = ?`, merchantID)
}

// MerchantBySlug : nil si le slug est inconnu.
func (r *Repository) MerchantBySlug(ctx context.Context, slug string) (*merchantInfo, error) {
	return r.scanMerchantInfo(ctx, `bs.code = ?`, slug)
}

// MerchantColor : couleur de l'établissement (merchant_parameters), pour un
// établissement sans réglages de réservation.
func (r *Repository) MerchantColor(ctx context.Context, merchantID string) (string, error) {
	db := dbx.GetDB(ctx, r.db)
	var color string
	err := db.QueryRowContext(ctx, `
		SELECT COALESCE(primary_color, '') FROM merchant_parameters WHERE merchant_id = ? LIMIT 1`, merchantID).Scan(&color)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return color, err
}

// Settings : réglages de l'établissement ; valeurs par défaut sans ligne.
// available est faux si la table manque (migration 243).
func (r *Repository) Settings(ctx context.Context, merchantID string) (s Settings, available bool, err error) {
	db := dbx.GetDB(ctx, r.db)
	s = DefaultSettings()
	var color, text sql.NullString
	err = db.QueryRowContext(ctx, `
		SELECT enabled, color, button_text, position, show_button, auto_open_seconds
		FROM booking_widget_settings WHERE merchant_id = ?`, merchantID).
		Scan(&s.Enabled, &color, &text, &s.Position, &s.ShowButton, &s.AutoOpenSeconds)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return DefaultSettings(), true, nil
	case dbx.IsMissingSchema(err):
		return DefaultSettings(), false, nil
	case err != nil:
		return DefaultSettings(), false, err
	}
	if color.Valid && color.String != "" {
		c := color.String
		s.Color = &c
	}
	if text.Valid && text.String != "" {
		t := text.String
		s.ButtonText = &t
	}
	return s, true, nil
}

// SaveSettings : ErrUnavailable si la table manque.
func (r *Repository) SaveSettings(ctx context.Context, merchantID string, s Settings) error {
	db := dbx.GetDB(ctx, r.db)
	_, err := db.ExecContext(ctx, `
		INSERT INTO booking_widget_settings
			(merchant_id, enabled, color, button_text, position, show_button, auto_open_seconds, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, now())
		ON CONFLICT (merchant_id) DO UPDATE SET
			enabled = EXCLUDED.enabled,
			color = EXCLUDED.color,
			button_text = EXCLUDED.button_text,
			position = EXCLUDED.position,
			show_button = EXCLUDED.show_button,
			auto_open_seconds = EXCLUDED.auto_open_seconds,
			updated_at = now()`,
		merchantID, s.Enabled, nullableString(s.Color), nullableString(s.ButtonText), s.Position, s.ShowButton, s.AutoOpenSeconds)
	if dbx.IsMissingSchema(err) {
		return ErrUnavailable
	}
	return err
}

// MerchantIDsBySlug : slug → établissement, pour les slugs connus.
func (r *Repository) MerchantIDsBySlug(ctx context.Context, slugs []string) (map[string]string, error) {
	out := map[string]string{}
	if len(slugs) == 0 {
		return out, nil
	}
	db := dbx.GetDB(ctx, r.db)
	rows, err := db.QueryContext(ctx, `
		SELECT code, merchant_id FROM bookings_settings WHERE code = ANY(?) ORDER BY id`, slugs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var slug, merchantID string
		if err := rows.Scan(&slug, &merchantID); err != nil {
			return nil, err
		}
		if _, seen := out[slug]; !seen {
			out[slug] = merchantID
		}
	}
	return out, rows.Err()
}

// eventRow : un événement validé, prêt à écrire.
type eventRow struct {
	MerchantID, Type, Channel, Source, Host, Detail string
}

// InsertEvents écrit un lot d'événements. Table absente (migration 244) :
// rien n'est écrit, sans erreur.
func (r *Repository) InsertEvents(ctx context.Context, visitID string, events []eventRow) error {
	if len(events) == 0 {
		return nil
	}
	db := dbx.GetDB(ctx, r.db)
	var sb strings.Builder
	args := make([]interface{}, 0, len(events)*7)
	sb.WriteString(`INSERT INTO rsv_events (merchant_id, event_type, channel, visit_id, source, host, detail) VALUES `)
	for i, e := range events {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString("(?, ?, ?, CAST(? AS uuid), ?, ?, ?)")
		args = append(args, e.MerchantID, e.Type, e.Channel, nullable(visitID), nullable(e.Source), nullable(e.Host), nullable(e.Detail))
	}
	_, err := db.ExecContext(ctx, sb.String(), args...)
	if dbx.IsMissingSchema(err) {
		return nil
	}
	return err
}

// Attribution : origine d'une réservation en ligne.
type Attribution struct {
	BookingID  string
	MerchantID string
	Channel    string
	Source     string
	Host       string
}

// InsertAttribution écrit l'origine d'une réservation dans la transaction de
// sa création (ctx). L'appelant l'isole par un point de sauvegarde : une
// erreur (table absente…) ne doit jamais empêcher la réservation.
func InsertAttribution(ctx context.Context, database *sql.DB, a Attribution) error {
	db := dbx.GetDB(ctx, database)
	_, err := db.ExecContext(ctx, `
		INSERT INTO rsv_booking_attributions (booking_id, merchant_id, channel, source, host)
		VALUES (CAST(? AS integer), ?, ?, ?, ?)
		ON CONFLICT (booking_id) DO NOTHING`,
		a.BookingID, a.MerchantID, NormalizeChannel(a.Channel), nullable(NormalizeSource(a.Source)), nullable(NormalizeHost(a.Host)))
	return err
}

func nullable(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

func nullableString(s *string) interface{} {
	if s == nil || *s == "" {
		return nil
	}
	return *s
}
