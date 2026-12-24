package merchantsms

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"welloresto-api/internal/database/dbx"
)

// defaultSMSUnitPrice reprend le DEFAULT de merchant_marketing_settings.sms_unit_price
// (centimes), appliqué quand l'établissement n'a pas de ligne de réglages.
const defaultSMSUnitPrice = 7

type MarketingRepository interface {
	GetMarketingSettings(ctx context.Context, merchantID string) (*MarketingSettings, error)
	GetSMSUnitPrice(ctx context.Context, merchantID string) (float64, error)
	RecordSMSCost(ctx context.Context, merchantID string, segments int, unitPrice float64) error
	GetOrderTrackingRef(ctx context.Context, merchantID, orderID string) (*OrderTrackingRef, error)
}

type marketingRepository struct {
	db *sql.DB
}

func NewMarketingRepository(db *sql.DB) MarketingRepository {
	return &marketingRepository{db: db}
}

func (r *marketingRepository) GetMarketingSettings(ctx context.Context, merchantID string) (*MarketingSettings, error) {
	db := dbx.GetDB(ctx, r.db)

	query := `
		SELECT mms.sms_enabled,
			   mms.delivery_sms_enabled,
			   mms.sms_sender_name,
			   mms.tracking_template,
			   qr.code,
			   mms.sms_unit_price
		FROM merchant_marketing_settings mms
		INNER JOIN qrcodes qr
			ON qr.creation_date IS NULL
			AND qr.enabled = TRUE
			AND qr.merchant_id = mms.merchant_id
			AND qr.menu_only = FALSE
		WHERE mms.merchant_id = ?
	`

	row := db.QueryRowContext(ctx, query, merchantID)

	var settings MarketingSettings
	var smsEnabled sql.NullBool
	var senderName, trackingTemplate sql.NullString

	err := row.Scan(
		&smsEnabled,
		&settings.DeliverySMSEnabled,
		&senderName,
		&trackingTemplate,
		&settings.QRCode,
		&settings.SMSUnitPrice,
	)

	if err != nil {
		return nil, err
	}

	settings.MerchantID = merchantID
	settings.SMSEnabled = smsEnabled.Bool
	settings.SMSSenderName = senderName.String
	settings.TrackingTemplate = trackingTemplate.String

	return &settings, nil
}

// GetSMSUnitPrice renvoie le prix unitaire (centimes) facturé à l'établissement
// pour un SMS ; le prix par défaut s'applique en l'absence de réglages.
func (r *marketingRepository) GetSMSUnitPrice(ctx context.Context, merchantID string) (float64, error) {
	db := dbx.GetDB(ctx, r.db)

	var unitPrice float64
	err := db.QueryRowContext(ctx,
		`SELECT sms_unit_price FROM merchant_marketing_settings WHERE merchant_id = ?`,
		merchantID,
	).Scan(&unitPrice)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultSMSUnitPrice, nil
	}
	if err != nil {
		return 0, err
	}
	return unitPrice, nil
}

// GetOrderTrackingRef renvoie ce qu'un SMS de suivi peut montrer au client
// d'une commande : son id public (lien) et son numéro de retrait.
func (r *marketingRepository) GetOrderTrackingRef(ctx context.Context, merchantID, orderID string) (*OrderTrackingRef, error) {
	db := dbx.GetDB(ctx, r.db)

	var publicID, orderNum sql.NullString
	err := db.QueryRowContext(ctx,
		`SELECT public_id, order_num FROM orders WHERE order_id = ? AND merchant_id = ?`,
		orderID, merchantID,
	).Scan(&publicID, &orderNum)
	if err != nil {
		return nil, err
	}
	return &OrderTrackingRef{PublicID: publicID.String, OrderNum: orderNum.String}, nil
}

// RecordSMSCost compte un SMS accepté par Brevo pour le mois courant (UTC) :
// sms_count + 1 (messages), segment_count + segments (SMS facturés par
// Brevo) et total_cost + segments × prix unitaire (centimes).
//
// Tant que la migration 252 (segment_count) n'est pas jouée, retombe sur
// l'ancien upsert sans segment_count, coût déjà calculé au segment : le
// comptage ne s'interrompt jamais.
func (r *marketingRepository) RecordSMSCost(
	ctx context.Context,
	merchantID string,
	segments int,
	unitPrice float64,
) error {
	db := dbx.GetDB(ctx, r.db)

	if segments < 1 {
		segments = 1
	}
	// Premier jour du mois courant (UTC), calculé côté Go pour rester
	// identique sur les deux dialectes (remplace DATE_FORMAT(UTC_TIMESTAMP(), '%Y-%m-01')).
	now := time.Now().UTC()
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")

	// Coût calculé côté Go (centimes entiers, total_cost est un int4) : `? * ?`
	// en SQL laisse les deux paramètres sans type inférable en Postgres
	// (erreur « operator is not unique »).
	cost := int64(math.Round(unitPrice * float64(segments)))

	if dbx.ActiveDialect() == dbx.Postgres {
		_, err := db.ExecContext(ctx, `
	INSERT INTO merchant_sms_monthly(merchant_id, month, sms_count, segment_count, total_cost)
	VALUES(?, ?, 1, ?, ?)
	ON CONFLICT (merchant_id, month) DO UPDATE SET
	sms_count = merchant_sms_monthly.sms_count + 1,
	segment_count = merchant_sms_monthly.segment_count + EXCLUDED.segment_count,
	total_cost = merchant_sms_monthly.total_cost + EXCLUDED.total_cost
	`, merchantID, month, segments, cost)
		if err == nil || !dbx.IsMissingSchema(err) {
			return err
		}
		_, err = db.ExecContext(ctx, `
	INSERT INTO merchant_sms_monthly(merchant_id, month, sms_count, total_cost)
	VALUES(?, ?, 1, ?)
	ON CONFLICT (merchant_id, month) DO UPDATE SET
	sms_count = merchant_sms_monthly.sms_count + 1,
	total_cost = merchant_sms_monthly.total_cost + EXCLUDED.total_cost
	`, merchantID, month, cost)
		return err
	}

	// Ancien dialecte MySQL (plus de cible vivante) : pas de segment_count.
	_, err := db.ExecContext(ctx, `
	INSERT INTO merchant_sms_monthly(merchant_id, month, sms_count, total_cost)
	VALUES(?, ?, 1, ?)
	ON DUPLICATE KEY UPDATE
	sms_count = sms_count + 1,
	total_cost = total_cost + ?
	`, merchantID, month, cost, cost)
	return err
}
