package kiosk

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/models"
)

type Repository struct {
	database *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{database: db}
}

// GetEnrollmentCodeByHash récupère un code d'enrôlement par son hash.
// Retourne (nil, nil) si aucun code ne correspond.
func (r *Repository) GetEnrollmentCodeByHash(ctx context.Context, codeHash string) (*EnrollmentCodeRow, error) {
	db := dbx.GetDB(ctx, r.database)

	query := `
	SELECT id, merchant_id, code_hash, kiosk_id, expires_at, used_at, created_by_user_id, created_at
	FROM kiosk_enrollment_codes
	WHERE code_hash = ?`

	row := EnrollmentCodeRow{}
	err := db.QueryRowContext(ctx, query, codeHash).Scan(
		&row.ID, &row.MerchantID, &row.CodeHash, &row.KioskID, &row.ExpiresAt, &row.UsedAt, &row.CreatedByUserID, &row.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// CreateKiosk insère une nouvelle borne en statut "active". kioskID est
// généré par l'appelant (Service.EnrollDevice, via
// helpers.GeneratePrefixedID(helpers.KioskIDPrefix)) — le repository ne
// génère plus d'identifiant. adminPinEncrypted est déjà chiffré par
// l'appelant (helpers.Encrypt, AES-256-GCM) — le PIN en clair n'existe jamais
// côté repository.
func (r *Repository) CreateKiosk(ctx context.Context, kioskID, merchantID, name, hardwareModel, osVersion string, adminPinEncrypted []byte, deviceID *string) (*KioskRow, error) {
	db := dbx.GetDB(ctx, r.database)

	query := `
	INSERT INTO kiosks (id, merchant_id, name, hardware_model, os_version, admin_pin_encrypted, device_id, status)
	VALUES (?, ?, ?, ?, ?, ?, ?, 'active')`

	if _, err := db.ExecContext(ctx, query, kioskID, merchantID, name, hardwareModel, osVersion, adminPinEncrypted, deviceID); err != nil {
		return nil, err
	}

	return &KioskRow{
		ID:                kioskID,
		MerchantID:        merchantID,
		Name:              name,
		Status:            "active",
		HardwareModel:     &hardwareModel,
		OSVersion:         &osVersion,
		AdminPinEncrypted: adminPinEncrypted,
		DeviceID:          deviceID,
		Enabled:           true,
	}, nil
}

// MarkEnrollmentCodeUsed marque un code comme utilisé et le lie à la borne créée.
func (r *Repository) MarkEnrollmentCodeUsed(ctx context.Context, codeID string, kioskID string) error {
	db := dbx.GetDB(ctx, r.database)

	query := fmt.Sprintf(`UPDATE kiosk_enrollment_codes SET used_at = %s, kiosk_id = ? WHERE id = ?`, dbx.UTCNow())
	_, err := db.ExecContext(ctx, query, kioskID, codeID)
	return err
}

// CreateDeviceToken insère un nouveau refresh token pour une borne. tokenID
// est généré par l'appelant (Service, via
// helpers.GeneratePrefixedID(helpers.KioskDeviceTokenIDPrefix)) — le token
// opaque lui-même (tokenHash, déjà généré par helpers.GenerateToken) reste
// la seule valeur exposée au client, tokenID n'est qu'une clé technique.
func (r *Repository) CreateDeviceToken(ctx context.Context, tokenID, kioskID, tokenHash string, expiresAt time.Time) error {
	db := dbx.GetDB(ctx, r.database)

	query := `INSERT INTO kiosk_device_tokens (id, kiosk_id, token_hash, expires_at) VALUES (?, ?, ?, ?)`
	_, err := db.ExecContext(ctx, query, tokenID, kioskID, tokenHash, expiresAt)
	return err
}

// GetDeviceTokenByHash récupère un refresh token par son hash.
// Retourne (nil, nil) si aucun token ne correspond.
func (r *Repository) GetDeviceTokenByHash(ctx context.Context, tokenHash string) (*KioskDeviceTokenRow, error) {
	db := dbx.GetDB(ctx, r.database)

	query := `
	SELECT id, kiosk_id, token_hash, expires_at, revoked_at, last_used_at, created_at
	FROM kiosk_device_tokens
	WHERE token_hash = ?`

	row := KioskDeviceTokenRow{}
	err := db.QueryRowContext(ctx, query, tokenHash).Scan(
		&row.ID, &row.KioskID, &row.TokenHash, &row.ExpiresAt, &row.RevokedAt, &row.LastUsedAt, &row.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// RotateDeviceToken révoque l'ancien refresh token et insère le nouveau.
// newTokenID est généré par l'appelant, même convention que CreateDeviceToken.
func (r *Repository) RotateDeviceToken(ctx context.Context, oldTokenID, newTokenID, kioskID, newTokenHash string, newExpiresAt time.Time) error {
	db := dbx.GetDB(ctx, r.database)

	if _, err := db.ExecContext(ctx, fmt.Sprintf(`UPDATE kiosk_device_tokens SET revoked_at = %s WHERE id = ?`, dbx.UTCNow()), oldTokenID); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO kiosk_device_tokens (id, kiosk_id, token_hash, expires_at) VALUES (?, ?, ?, ?)`, newTokenID, kioskID, newTokenHash, newExpiresAt)
	return err
}

// RevokeAllDeviceTokens révoque immédiatement tous les refresh tokens d'une borne.
func (r *Repository) RevokeAllDeviceTokens(ctx context.Context, kioskID string) error {
	db := dbx.GetDB(ctx, r.database)

	query := fmt.Sprintf(`UPDATE kiosk_device_tokens SET revoked_at = %s WHERE kiosk_id = ? AND revoked_at IS NULL`, dbx.UTCNow())
	_, err := db.ExecContext(ctx, query, kioskID)
	return err
}

// UpdateDeviceTokenLastUsed marque un refresh token comme utilisé (heartbeat/refresh).
func (r *Repository) UpdateDeviceTokenLastUsed(ctx context.Context, tokenID string) error {
	db := dbx.GetDB(ctx, r.database)

	query := fmt.Sprintf(`UPDATE kiosk_device_tokens SET last_used_at = %s WHERE id = ?`, dbx.UTCNow())
	_, err := db.ExecContext(ctx, query, tokenID)
	return err
}

// UpdateKioskHeartbeat met à jour le dernier heartbeat reçu d'une borne.
// Un versionCode nil (appli antérieure à la migration 199) conserve la valeur
// déjà connue.
func (r *Repository) UpdateKioskHeartbeat(ctx context.Context, kioskID string, appVersion string, versionCode *int, ip string) error {
	db := dbx.GetDB(ctx, r.database)

	query := fmt.Sprintf(`UPDATE kiosks SET last_heartbeat_at = %s, app_version = ?, version_code = COALESCE(?, version_code), last_ip = ? WHERE id = ?`, dbx.UTCNow())
	_, err := db.ExecContext(ctx, query, appVersion, versionCode, ip, kioskID)
	return err
}

// CheckAppVersion recherche, pour ce merchant, la plus récente version
// applicative disponible au-delà de [currentVersionCode] — mêmes tables et
// même logique que `auth.AuthRepository.CheckAppVersion` (utilisé par le
// POS via `POST /app/version/check`), volontairement dupliquée plutôt que
// partagée entre modules (voir le commentaire d'AppVersionCheckResponse).
// `app_id` est fixé à "kiosk". `release_date` non atteinte = version pas
// encore publiée, jamais renvoyée. Une restriction dans
// `app_version_merchant` limite la version la plus haute à une liste de
// merchants (déploiement progressif) ; absence de restriction = version
// ouverte à tous.
func (r *Repository) CheckAppVersion(ctx context.Context, currentVersionCode int, merchantID string) (*AppVersionCheckResponse, error) {
	db := dbx.GetDB(ctx, r.database)

	q1 := fmt.Sprintf(`
SELECT version_code, download_url, checksum_sha256
FROM app_version
WHERE app_id = 'kiosk'
  AND version_code > ?
  AND release_date < %s
ORDER BY version_code DESC
LIMIT 1;
`, dbx.UTCNow())

	var versionCode int
	var downloadURL string
	var checksum *string
	err := db.QueryRowContext(ctx, q1, currentVersionCode).Scan(&versionCode, &downloadURL, &checksum)
	if err == sql.ErrNoRows {
		return &AppVersionCheckResponse{Status: "no_update"}, nil
	}
	if err != nil {
		return nil, err
	}

	// app_id = 'kiosk' filtré explicitement : version_code est un compteur
	// propre à chaque app (POS, kiosk...), donc deux apps peuvent partager le
	// même entier — sans ce filtre, une restriction de rollout POS
	// s'appliquerait par erreur au kiosk (ou l'inverse). Voir migration
	// 156_app_version_merchant_app_id.
	var restricted int
	err = db.QueryRowContext(
		ctx,
		`SELECT 1 FROM app_version_merchant WHERE version_code = ? AND app_id = 'kiosk' LIMIT 1;`,
		versionCode,
	).Scan(&restricted)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	if err == sql.ErrNoRows {
		// Pas de restriction : version ouverte à tous les merchants.
		return &AppVersionCheckResponse{
			Status:         "update_available",
			DownloadURL:    &downloadURL,
			VersionCode:    &versionCode,
			ChecksumSHA256: checksum,
		}, nil
	}

	var allowed int
	err = db.QueryRowContext(
		ctx,
		`SELECT 1 FROM app_version_merchant WHERE version_code = ? AND app_id = 'kiosk' AND merchant_id = ? LIMIT 1;`,
		versionCode, merchantID,
	).Scan(&allowed)
	if err == sql.ErrNoRows {
		return &AppVersionCheckResponse{Status: "no_update"}, nil
	}
	if err != nil {
		return nil, err
	}

	return &AppVersionCheckResponse{
		Status:         "update_available",
		DownloadURL:    &downloadURL,
		VersionCode:    &versionCode,
		ChecksumSHA256: checksum,
	}, nil
}

// UpdateKioskLastError enregistre la dernière erreur signalée par la borne
// elle-même (kiosk_unavailable) — visibilité support distant, voir
// docs/KIOSK_DECISIONS.md table kiosks.
func (r *Repository) UpdateKioskLastError(ctx context.Context, kioskID, reason string) error {
	db := dbx.GetDB(ctx, r.database)

	query := fmt.Sprintf(`UPDATE kiosks SET last_error = ?, last_error_at = %s WHERE id = ?`, dbx.UTCNow())
	_, err := db.ExecContext(ctx, query, reason, kioskID)
	return err
}

// UpdateKioskStatus met à jour le statut d'une borne (ex. "revoked").
func (r *Repository) UpdateKioskStatus(ctx context.Context, kioskID string, status string) error {
	db := dbx.GetDB(ctx, r.database)

	query := `UPDATE kiosks SET status = ? WHERE id = ?`
	_, err := db.ExecContext(ctx, query, status, kioskID)
	return err
}

// GetKioskByID récupère une borne par sa clé technique, sans scope merchant
// — utilisé uniquement quand l'appartenance est déjà garantie autrement (ex.
// via un refresh token déjà résolu pour cette borne, RefreshDeviceToken).
// Retourne (nil, nil) si aucune borne ne correspond.
func (r *Repository) GetKioskByID(ctx context.Context, kioskID string) (*KioskRow, error) {
	db := dbx.GetDB(ctx, r.database)

	query := `
	SELECT id, merchant_id, name, location_id, status, app_version, hardware_model, admin_pin_encrypted, os_version,
	       last_heartbeat_at, last_ip, last_error, last_error_at, enabled, created_at, updated_at
	FROM kiosks
	WHERE id = ?`

	row := KioskRow{}
	err := db.QueryRowContext(ctx, query, kioskID).Scan(
		&row.ID, &row.MerchantID, &row.Name, &row.LocationID, &row.Status, &row.AppVersion, &row.HardwareModel, &row.AdminPinEncrypted, &row.OSVersion,
		&row.LastHeartbeatAt, &row.LastIP, &row.LastError, &row.LastErrorAt, &row.Enabled, &row.CreatedAt, &row.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// GetKioskByIDForMerchant récupère une borne par id, scopée au merchant —
// utilisé par toutes les routes back-office (jamais d'accès cross-merchant).
// Retourne (nil, nil) si aucune borne ne correspond ou appartient à un autre
// merchant.
func (r *Repository) GetKioskByIDForMerchant(ctx context.Context, merchantID, kioskID string) (*KioskRow, error) {
	db := dbx.GetDB(ctx, r.database)

	query := `
	SELECT id, merchant_id, name, location_id, status, app_version, hardware_model, admin_pin_encrypted, os_version,
	       last_heartbeat_at, last_ip, last_error, last_error_at, enabled, created_at, updated_at
	FROM kiosks
	WHERE merchant_id = ? AND id = ?`

	row := KioskRow{}
	err := db.QueryRowContext(ctx, query, merchantID, kioskID).Scan(
		&row.ID, &row.MerchantID, &row.Name, &row.LocationID, &row.Status, &row.AppVersion, &row.HardwareModel, &row.AdminPinEncrypted, &row.OSVersion,
		&row.LastHeartbeatAt, &row.LastIP, &row.LastError, &row.LastErrorAt, &row.Enabled, &row.CreatedAt, &row.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// FindKioskCandidatesByDeviceID récupère les bornes candidates à un reclaim
// pour un device_id donné. Seuls les statuts 'active'/'inactive' sont
// éligibles — une borne 'revoked' n'est jamais retournée, quel que soit le
// device_id fourni, pour ne même pas laisser fuiter son existence côté
// client (voir docs/KIOSK_DECISIONS.md). L'appelant (Service.ReclaimDevice)
// traite 0 ligne et >1 ligne (collision de device_id) de façon identique :
// "not found".
func (r *Repository) FindKioskCandidatesByDeviceID(ctx context.Context, deviceID string) ([]KioskRow, error) {
	db := dbx.GetDB(ctx, r.database)

	query := `
	SELECT id, merchant_id, name, location_id, status, app_version, hardware_model, admin_pin_encrypted, os_version,
	       last_heartbeat_at, last_ip, last_error, last_error_at, enabled, created_at, updated_at
	FROM kiosks
	WHERE device_id = ? AND status IN ('active', 'inactive')`

	rows, err := db.QueryContext(ctx, query, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []KioskRow
	for rows.Next() {
		row := KioskRow{}
		if err := rows.Scan(
			&row.ID, &row.MerchantID, &row.Name, &row.LocationID, &row.Status, &row.AppVersion, &row.HardwareModel, &row.AdminPinEncrypted, &row.OSVersion,
			&row.LastHeartbeatAt, &row.LastIP, &row.LastError, &row.LastErrorAt, &row.Enabled, &row.CreatedAt, &row.UpdatedAt,
		); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// UpdateKioskLastSeenOnReclaim met à jour last_heartbeat_at/last_ip après un
// reclaim réussi — contrairement à UpdateKioskHeartbeat, ne touche pas
// app_version : le client de reclaim ne transmet pas cette information (voir
// Service.ReclaimDevice), et écraser la dernière valeur connue avec une
// chaîne vide serait une régression.
func (r *Repository) UpdateKioskLastSeenOnReclaim(ctx context.Context, kioskID, ip string) error {
	db := dbx.GetDB(ctx, r.database)

	query := fmt.Sprintf(`UPDATE kiosks SET last_heartbeat_at = %s, last_ip = ? WHERE id = ?`, dbx.UTCNow())
	_, err := db.ExecContext(ctx, query, ip, kioskID)
	return err
}

// ListKiosksByMerchant liste les bornes d'un merchant.
func (r *Repository) ListKiosksByMerchant(ctx context.Context, merchantID string) ([]KioskRow, error) {
	db := dbx.GetDB(ctx, r.database)

	// DATE_SUB(x, INTERVAL 24 HOUR) -> x - INTERVAL '24' HOUR : la forme SQL
	// standard (quantite en chaine) est acceptee par MySQL et Postgres.
	query := fmt.Sprintf(`
	SELECT id, merchant_id, name, location_id, status, app_version, hardware_model, os_version,
       last_heartbeat_at, last_ip, last_error, last_error_at, enabled, created_at, updated_at
	FROM kiosks
	WHERE merchant_id = ?
	AND (
		status IN ('active', 'inactive')
		OR (
		status = 'revoked'
		AND last_heartbeat_at >= %s - INTERVAL '24' HOUR
		)
	)
	ORDER BY created_at DESC;`, dbx.UTCNow())

	rows, err := db.QueryContext(ctx, query, merchantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []KioskRow
	for rows.Next() {
		row := KioskRow{}
		if err := rows.Scan(
			&row.ID, &row.MerchantID, &row.Name, &row.LocationID, &row.Status, &row.AppVersion, &row.HardwareModel, &row.OSVersion,
			&row.LastHeartbeatAt, &row.LastIP, &row.LastError, &row.LastErrorAt, &row.Enabled, &row.CreatedAt, &row.UpdatedAt,
		); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// UpdateKioskName renomme une borne (seul champ éditable pour l'instant côté back-office).
func (r *Repository) UpdateKioskName(ctx context.Context, kioskID, name string) error {
	db := dbx.GetDB(ctx, r.database)

	_, err := db.ExecContext(ctx, `UPDATE kiosks SET name = ? WHERE id = ?`, name, kioskID)
	return err
}

// UpdateKioskAdminPinEncrypted remplace le PIN admin chiffré d'une borne
// (régénération back-office, voir Service.RegenerateAdminPin). Le
// chiffrement est déjà fait par l'appelant (helpers.Encrypt) — le repository
// ne manipule jamais le PIN en clair.
func (r *Repository) UpdateKioskAdminPinEncrypted(ctx context.Context, kioskID string, adminPinEncrypted []byte) error {
	db := dbx.GetDB(ctx, r.database)

	_, err := db.ExecContext(ctx, `UPDATE kiosks SET admin_pin_encrypted = ? WHERE id = ?`, adminPinEncrypted, kioskID)
	return err
}

// SetKioskStatusEnabled met à jour status et enabled ensemble (enable/disable).
func (r *Repository) SetKioskStatusEnabled(ctx context.Context, kioskID, status string, enabled bool) error {
	db := dbx.GetDB(ctx, r.database)

	_, err := db.ExecContext(ctx, `UPDATE kiosks SET status = ?, enabled = ? WHERE id = ?`, status, enabled, kioskID)
	return err
}

// GetActiveKioskCount compte les bornes actives/pending d'un merchant (hors révoquées/inactives).
func (r *Repository) GetActiveKioskCount(ctx context.Context, merchantID string) (int, error) {
	db := dbx.GetDB(ctx, r.database)

	query := `SELECT COUNT(*) FROM kiosks WHERE merchant_id = ? AND status IN ('pending', 'active') AND enabled = TRUE`
	var count int
	if err := db.QueryRowContext(ctx, query, merchantID).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// GetMerchantMaxKiosks récupère le quota de bornes du merchant depuis subscriptions.
func (r *Repository) GetMerchantMaxKiosks(ctx context.Context, merchantID string) (int, error) {
	db := dbx.GetDB(ctx, r.database)

	query := `SELECT max_kiosks FROM subscriptions WHERE merchant_id = ?`
	var maxKiosks int
	err := db.QueryRowContext(ctx, query, merchantID).Scan(&maxKiosks)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return maxKiosks, nil
}

// GetSettingsByMerchant récupère les paramètres Kiosk d'un merchant.
// Retourne (nil, nil) si aucune ligne n'existe encore.
func (r *Repository) GetSettingsByMerchant(ctx context.Context, merchantID string) (*KioskSettingsRow, error) {
	db := dbx.GetDB(ctx, r.database)

	query := `
	SELECT merchant_id, fulfillment_dine_in, fulfillment_take_away, force_fulfillment_type, pager_number_required,
	       show_allergens, inactivity_timeout_sec, upsell_enabled, pay_at_counter_enabled, card_payment_enabled,
	       card_payment_pos_toggle, card_payment_closed_at,
	       show_promo_badge, logo_url, idle_image_url, idle_video_url, primary_color,
	       marketing_ribbon_enabled, marketing_default_duration_seconds, created_at, updated_at
	FROM kiosk_settings
	WHERE merchant_id = ?`

	row := KioskSettingsRow{}
	err := db.QueryRowContext(ctx, query, merchantID).Scan(
		&row.MerchantID, &row.FulfillmentDineIn, &row.FulfillmentTakeAway, &row.ForceFulfillmentType, &row.PagerNumberRequired,
		&row.ShowAllergens, &row.InactivityTimeoutSec, &row.UpsellEnabled, &row.PayAtCounterEnabled, &row.CardPaymentEnabled,
		&row.CardPaymentPOSToggle, &row.CardPaymentClosedAt,
		&row.ShowPromoBadge, &row.LogoURL, &row.IdleImageURL, &row.IdleVideoURL, &row.PrimaryColor,
		&row.MarketingRibbonEnabled, &row.MarketingDefaultDurationSeconds, &row.CreatedAt, &row.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// SetCardPaymentClosedAt enregistre la fermeture (closedAt non nil) ou la
// réouverture (nil) du paiement carte depuis le POS. Ne crée jamais la ligne :
// le droit card_payment_pos_toggle n'existe que sur une ligne déjà présente
// (voir Service.SetCardPaymentOpenFromPOS).
func (r *Repository) SetCardPaymentClosedAt(ctx context.Context, merchantID string, closedAt *time.Time) error {
	db := dbx.GetDB(ctx, r.database)
	_, err := db.ExecContext(ctx,
		`UPDATE kiosk_settings SET card_payment_closed_at = ? WHERE merchant_id = ?`,
		closedAt, merchantID)
	return err
}

// UpsertSettings crée ou met à jour les paramètres Kiosk d'un merchant.
// card_payment_pos_toggle et card_payment_closed_at n'y figurent pas
// volontairement : le droit est posé à la main, l'état passe par
// SetCardPaymentClosedAt.
func (r *Repository) UpsertSettings(ctx context.Context, s *KioskSettingsRow) error {
	db := dbx.GetDB(ctx, r.database)

	query := `
	INSERT INTO kiosk_settings (
		merchant_id, fulfillment_dine_in, fulfillment_take_away, force_fulfillment_type, pager_number_required,
		show_allergens, inactivity_timeout_sec, upsell_enabled, pay_at_counter_enabled, card_payment_enabled,
		show_promo_badge, logo_url, idle_image_url, idle_video_url, primary_color,
		marketing_ribbon_enabled, marketing_default_duration_seconds
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON DUPLICATE KEY UPDATE
		fulfillment_dine_in = VALUES(fulfillment_dine_in),
		fulfillment_take_away = VALUES(fulfillment_take_away),
		force_fulfillment_type = VALUES(force_fulfillment_type),
		pager_number_required = VALUES(pager_number_required),
		show_allergens = VALUES(show_allergens),
		inactivity_timeout_sec = VALUES(inactivity_timeout_sec),
		upsell_enabled = VALUES(upsell_enabled),
		pay_at_counter_enabled = VALUES(pay_at_counter_enabled),
		card_payment_enabled = VALUES(card_payment_enabled),
		show_promo_badge = VALUES(show_promo_badge),
		logo_url = VALUES(logo_url),
		idle_image_url = VALUES(idle_image_url),
		idle_video_url = VALUES(idle_video_url),
		primary_color = VALUES(primary_color),
		marketing_ribbon_enabled = VALUES(marketing_ribbon_enabled),
		marketing_default_duration_seconds = VALUES(marketing_default_duration_seconds)`
	if dbx.ActiveDialect() == dbx.Postgres {
		query = `
	INSERT INTO kiosk_settings (
		merchant_id, fulfillment_dine_in, fulfillment_take_away, force_fulfillment_type, pager_number_required,
		show_allergens, inactivity_timeout_sec, upsell_enabled, pay_at_counter_enabled, card_payment_enabled,
		show_promo_badge, logo_url, idle_image_url, idle_video_url, primary_color,
		marketing_ribbon_enabled, marketing_default_duration_seconds
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT (merchant_id) DO UPDATE SET
		fulfillment_dine_in = EXCLUDED.fulfillment_dine_in,
		fulfillment_take_away = EXCLUDED.fulfillment_take_away,
		force_fulfillment_type = EXCLUDED.force_fulfillment_type,
		pager_number_required = EXCLUDED.pager_number_required,
		show_allergens = EXCLUDED.show_allergens,
		inactivity_timeout_sec = EXCLUDED.inactivity_timeout_sec,
		upsell_enabled = EXCLUDED.upsell_enabled,
		pay_at_counter_enabled = EXCLUDED.pay_at_counter_enabled,
		card_payment_enabled = EXCLUDED.card_payment_enabled,
		show_promo_badge = EXCLUDED.show_promo_badge,
		logo_url = EXCLUDED.logo_url,
		idle_image_url = EXCLUDED.idle_image_url,
		idle_video_url = EXCLUDED.idle_video_url,
		primary_color = EXCLUDED.primary_color,
		marketing_ribbon_enabled = EXCLUDED.marketing_ribbon_enabled,
		marketing_default_duration_seconds = EXCLUDED.marketing_default_duration_seconds`
	}

	_, err := db.ExecContext(ctx, query,
		s.MerchantID, s.FulfillmentDineIn, s.FulfillmentTakeAway, s.ForceFulfillmentType, s.PagerNumberRequired,
		s.ShowAllergens, s.InactivityTimeoutSec, s.UpsellEnabled, s.PayAtCounterEnabled, s.CardPaymentEnabled,
		s.ShowPromoBadge, s.LogoURL, s.IdleImageURL, s.IdleVideoURL, s.PrimaryColor,
		s.MarketingRibbonEnabled, s.MarketingDefaultDurationSeconds,
	)
	return err
}

// CreateEnrollmentCode insère un nouveau code d'enrôlement. id est généré
// par l'appelant (Service, via
// helpers.GeneratePrefixedID(helpers.KioskEnrollmentCodeIDPrefix)) — c'est
// une clé technique interne, jamais exposée seule : l'identifiant pertinent
// pour le restaurateur reste le code lisible humainement (généré par
// generateEnrollmentCode), jamais stocké en clair.
func (r *Repository) CreateEnrollmentCode(ctx context.Context, id, merchantID, codeHash string, expiresAt time.Time, createdByUserID string) error {
	db := dbx.GetDB(ctx, r.database)

	query := `INSERT INTO kiosk_enrollment_codes (id, merchant_id, code_hash, expires_at, created_by_user_id) VALUES (?, ?, ?, ?, ?)`
	_, err := db.ExecContext(ctx, query, id, merchantID, codeHash, expiresAt, createdByUserID)
	return err
}

// ListPendingEnrollmentCodes liste les codes d'enrôlement non encore
// utilisés et non expirés d'un merchant — utile pour le back-office
// ("un code est en attente depuis N min").
func (r *Repository) ListPendingEnrollmentCodes(ctx context.Context, merchantID string) ([]EnrollmentCodeRow, error) {
	db := dbx.GetDB(ctx, r.database)

	query := fmt.Sprintf(`
	SELECT id, merchant_id, code_hash, kiosk_id, expires_at, used_at, created_by_user_id, created_at
	FROM kiosk_enrollment_codes
	WHERE merchant_id = ? AND used_at IS NULL AND expires_at > %s
	ORDER BY created_at DESC`, dbx.UTCNow())

	rows, err := db.QueryContext(ctx, query, merchantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []EnrollmentCodeRow
	for rows.Next() {
		row := EnrollmentCodeRow{}
		if err := rows.Scan(
			&row.ID, &row.MerchantID, &row.CodeHash, &row.KioskID, &row.ExpiresAt, &row.UsedAt, &row.CreatedByUserID, &row.CreatedAt,
		); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// GetEnrollmentCodeByID récupère un code d'enrôlement par son id interne,
// scopé au merchant. Retourne (nil, nil) si non trouvé ou appartenant à un
// autre merchant.
func (r *Repository) GetEnrollmentCodeByID(ctx context.Context, merchantID, id string) (*EnrollmentCodeRow, error) {
	db := dbx.GetDB(ctx, r.database)

	query := `
	SELECT id, merchant_id, code_hash, kiosk_id, expires_at, used_at, created_by_user_id, created_at
	FROM kiosk_enrollment_codes
	WHERE id = ? AND merchant_id = ?`

	row := EnrollmentCodeRow{}
	err := db.QueryRowContext(ctx, query, id, merchantID).Scan(
		&row.ID, &row.MerchantID, &row.CodeHash, &row.KioskID, &row.ExpiresAt, &row.UsedAt, &row.CreatedByUserID, &row.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// DeleteEnrollmentCode supprime définitivement un code d'enrôlement non
// utilisé (révocation avant usage, voir Service.RevokeEnrollmentCode).
func (r *Repository) DeleteEnrollmentCode(ctx context.Context, id string) error {
	db := dbx.GetDB(ctx, r.database)

	_, err := db.ExecContext(ctx, `DELETE FROM kiosk_enrollment_codes WHERE id = ?`, id)
	return err
}

// ---- Incrément 2 : menu, pricing, commandes ----

// defaultKioskSettingsRow renvoie les valeurs par défaut appliquées tant
// qu'un merchant n'a pas encore sa propre ligne dans kiosk_settings — une
// borne doit fonctionner sans configuration préalable.
func defaultKioskSettingsRow(merchantID string) *KioskSettingsRow {
	return &KioskSettingsRow{
		MerchantID:           merchantID,
		FulfillmentDineIn:    true,
		FulfillmentTakeAway:  true,
		ShowAllergens:        true,
		InactivityTimeoutSec: 90,
		UpsellEnabled:        true,
		PayAtCounterEnabled:  true,
		ShowPromoBadge:       true,
		// Même défaut que la colonne (migration 190) : le CHECK de la base
		// refuserait un 0 écrit par UpsertSettings sur un merchant sans ligne.
		MarketingDefaultDurationSeconds: defaultMarketingDurationSeconds,
	}
}

// GetKioskSettings récupère les paramètres Kiosk d'un merchant, ou les
// valeurs par défaut si la ligne n'existe pas encore — jamais sql.ErrNoRows.
// BusinessName et Slug viennent d'autres tables (jamais de kiosk_settings),
// donc ils sont attachés que la ligne kiosk_settings existe ou non.
func (r *Repository) GetKioskSettings(ctx context.Context, merchantID string) (*KioskSettingsRow, error) {
	row, err := r.GetSettingsByMerchant(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		row = defaultKioskSettingsRow(merchantID)
	}

	businessName, err := r.getMerchantBusinessName(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	row.BusinessName = businessName

	currency, err := r.getMerchantCurrency(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	row.Currency = currency

	slug, err := r.getMerchantSlug(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	row.Slug = slug

	return row, nil
}

// GetTerminalLocationID lit stripe_accounts.terminal_location_id pour un
// merchant. Retourne (nil, nil) si aucune ligne stripe_accounts n'existe ou si
// la colonne est NULL (Terminal non activé) — jamais sql.ErrNoRows, pour que
// GET /kiosk/settings renvoie null sans erreur (voir docs/KIOSK_DECISIONS.md).
func (r *Repository) GetTerminalLocationID(ctx context.Context, merchantID string) (*string, error) {
	db := dbx.GetDB(ctx, r.database)

	var loc sql.NullString
	err := db.QueryRowContext(ctx,
		`SELECT terminal_location_id FROM stripe_accounts WHERE merchant_id = ? LIMIT 1`,
		merchantID).Scan(&loc)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !loc.Valid {
		return nil, nil
	}
	return &loc.String, nil
}

// SetKioskReader appaire une borne à un reader Stripe Terminal
// (kiosks.stripe_reader_id/label/serial) — voir
// docs/TERMINAL_SERVER_DRIVEN_CONTRACT.md. Une violation de l'index unique
// partiel uq_kiosks_stripe_reader_id (migration 146 : ce reader est déjà
// appairé à un autre kiosk) doit être détectée par l'appelant via
// dbx.IsDuplicateEntry(err).
func (r *Repository) SetKioskReader(ctx context.Context, kioskID, readerID, label, serial string) error {
	db := dbx.GetDB(ctx, r.database)
	_, err := db.ExecContext(ctx,
		`UPDATE kiosks SET stripe_reader_id = ?, stripe_reader_label = ?, stripe_reader_serial = ? WHERE id = ?`,
		readerID, label, serial, kioskID)
	return err
}

// ClearKioskReader efface l'appairage reader d'une borne — appelé à
// l'unpairage explicite (DELETE /kiosk/terminal/reader), quand un reader
// appairé n'existe plus côté Stripe (GET /kiosk/terminal/reader), et
// obligatoirement à la révocation d'une borne (sinon l'index unique partiel
// bloquerait définitivement le ré-appairage de ce reader physique à un autre
// kiosk — voir docs/KIOSK_DECISIONS.md). Jamais au reclaim : l'appairage y
// est conservé.
func (r *Repository) ClearKioskReader(ctx context.Context, kioskID string) error {
	db := dbx.GetDB(ctx, r.database)
	_, err := db.ExecContext(ctx,
		`UPDATE kiosks SET stripe_reader_id = NULL, stripe_reader_label = NULL, stripe_reader_serial = NULL WHERE id = ?`,
		kioskID)
	return err
}

// GetKioskReader lit l'appairage reader courant d'une borne. found=false si
// aucun reader n'est appairé (stripe_reader_id NULL).
func (r *Repository) GetKioskReader(ctx context.Context, kioskID string) (readerID, label, serial string, found bool, err error) {
	db := dbx.GetDB(ctx, r.database)
	var rID, lbl, ser sql.NullString
	err = db.QueryRowContext(ctx,
		`SELECT stripe_reader_id, stripe_reader_label, stripe_reader_serial FROM kiosks WHERE id = ?`,
		kioskID).Scan(&rID, &lbl, &ser)
	if err == sql.ErrNoRows {
		return "", "", "", false, nil
	}
	if err != nil {
		return "", "", "", false, err
	}
	if !rID.Valid || rID.String == "" {
		return "", "", "", false, nil
	}
	return rID.String, lbl.String, ser.String, true, nil
}

// defaultKioskVariableFees / defaultKioskFixedFees sont les valeurs
// appliquées tant qu'un merchant n'a pas encore sa propre ligne
// kiosk_settings — mêmes valeurs que les DEFAULT de la migration 061
// (alignées sur scannorder_settings au moment du rollout, voir
// docs/KIOSK_DECISIONS.md).
const (
	defaultKioskVariableFees = 0.0070
	defaultKioskFixedFees    = int64(15)
)

// GetKioskFees lit la commission plateforme configurée pour le Kiosk d'un
// merchant (kiosk_settings.variable_fees/fixed_fees) — jamais exposée aux
// clients (ni GET /kiosk/settings, ni GET /pos/settings/kiosk/settings),
// consommée uniquement par CreateTerminalPaymentIntent pour calculer
// application_fee_amount. Retourne les valeurs par défaut si le merchant n'a
// pas encore de ligne kiosk_settings, jamais sql.ErrNoRows — une borne doit
// pouvoir encaisser sans configuration préalable.
func (r *Repository) GetKioskFees(ctx context.Context, merchantID string) (variableFees float64, fixedFees int64, err error) {
	db := dbx.GetDB(ctx, r.database)

	err = db.QueryRowContext(ctx,
		`SELECT variable_fees, fixed_fees FROM kiosk_settings WHERE merchant_id = ?`,
		merchantID).Scan(&variableFees, &fixedFees)
	if err == sql.ErrNoRows {
		return defaultKioskVariableFees, defaultKioskFixedFees, nil
	}
	if err != nil {
		return 0, 0, err
	}
	return variableFees, fixedFees, nil
}

// getMerchantBusinessName récupère merchant.fullName — utilisé pour le
// bandeau d'accueil du Menu côté borne (kiosk_settings n'a pas cette
// information, voir docs/KIOSK_DECISIONS.md).
func (r *Repository) getMerchantBusinessName(ctx context.Context, merchantID string) (*string, error) {
	db := dbx.GetDB(ctx, r.database)

	var fullName *string
	err := db.QueryRowContext(ctx, `SELECT fullName FROM merchant WHERE id = ?`, merchantID).Scan(&fullName)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return fullName, nil
}

// getMerchantCurrency récupère merchant_parameters.currency (code ISO 4217,
// ex. "EUR") : la borne en déduit le symbole des prix affichés et imprimés.
// Nil si le merchant n'a pas encore de paramètres.
func (r *Repository) getMerchantCurrency(ctx context.Context, merchantID string) (*string, error) {
	db := dbx.GetDB(ctx, r.database)

	var currency *string
	err := db.QueryRowContext(ctx, `SELECT currency FROM merchant_parameters WHERE merchant_id = ?`, merchantID).Scan(&currency)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return currency, nil
}

// getMerchantSlug récupère le code QR principal du merchant (sans location_id
// ni user_id) — c'est le {merchant_slug} utilisé dans les routes scannorder.
func (r *Repository) getMerchantSlug(ctx context.Context, merchantID string) (*string, error) {
	db := dbx.GetDB(ctx, r.database)

	var slug *string
	err := db.QueryRowContext(ctx, `
		SELECT code FROM qrcodes
		WHERE merchant_id = ?
		  AND location_id IS NULL
		  AND user_id IS NULL
		  AND deleted = false
		LIMIT 1`, merchantID).Scan(&slug)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return slug, nil
}

// GetAvailableKioskProductIDs filtre productIDs et ne retourne que ceux qui
// existent pour ce merchant ET ont is_available_on_kiosk = TRUE. Un produit
// absent du résultat doit être traité comme invalide par l'appelant (qu'il
// n'existe pas ou qu'il soit simplement masqué sur la borne ne change rien
// côté sécurité : dans les deux cas, la commande ne doit pas être acceptée).
// orderType (déjà normalisé, voir normalizeKioskOrderType) exclut aussi les
// produits dont la disponibilité du mode (available_in/available_take_away)
// est à FALSE ; NULL vaut disponible. Un produit masqué (status not_available,
// voir ProductEntry.IsHiddenByStatus) est exclu : le menu l'affiche grisé, mais
// il n'est ni suggéré ni commandable. out_of_stock n'est pas exclu ici, le
// pricing le signale dans unavailable_products.
func (r *Repository) GetAvailableKioskProductIDs(ctx context.Context, merchantID, orderType string, productIDs []string) (map[string]bool, error) {
	result := make(map[string]bool)
	if len(productIDs) == 0 {
		return result, nil
	}

	db := dbx.GetDB(ctx, r.database)

	placeholders := ""
	args := []interface{}{merchantID}
	for i, id := range productIDs {
		if i > 0 {
			placeholders += ","
		}
		placeholders += "?"
		args = append(args, id)
	}

	// Colonne issue d'une liste fixe (OrderTypeAvailabilityColumn) :
	// interpolation sûre.
	query := fmt.Sprintf(`
	SELECT product_id FROM products
	WHERE merchant_id = ? AND is_available_on_kiosk = TRUE AND COALESCE(%s, TRUE) = TRUE
	  AND LOWER(COALESCE(status, '')) NOT IN ('not_available', '0', 'false', 'unavailable')
	  AND product_id IN (%s)`,
		models.OrderTypeAvailabilityColumn(orderType), placeholders)

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query kiosk product availability: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var productID string
		if err := rows.Scan(&productID); err != nil {
			return nil, fmt.Errorf("failed to scan kiosk product availability: %w", err)
		}
		result[productID] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows error during kiosk product availability fetch: %w", err)
	}
	return result, nil
}

// GetKioskProductAvailabilityMap retourne is_available_on_kiosk pour tous
// les produits d'un merchant — utilisé pour filtrer le menu complet renvoyé
// par menuService sans avoir à modifier ce module.
func (r *Repository) GetKioskProductAvailabilityMap(ctx context.Context, merchantID string) (map[string]bool, error) {
	db := dbx.GetDB(ctx, r.database)

	query := `SELECT product_id, is_available_on_kiosk FROM products WHERE merchant_id = ?`
	rows, err := db.QueryContext(ctx, query, merchantID)
	if err != nil {
		return nil, fmt.Errorf("failed to query kiosk product availability map: %w", err)
	}
	defer rows.Close()

	result := make(map[string]bool)
	for rows.Next() {
		var productID string
		var available bool
		if err := rows.Scan(&productID, &available); err != nil {
			return nil, fmt.Errorf("failed to scan kiosk product availability map: %w", err)
		}
		result[productID] = available
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows error during kiosk product availability map fetch: %w", err)
	}
	return result, nil
}

// GetDiscountProductIDs retourne les produits ciblés par chaque promotion
// (discounts_products, discount_id → product_ids). Même lecture que le pricing
// (orders.GetDiscountProducts, sans filtre enabled) pour que le badge promo
// corresponde exactement aux remises appliquées : un produit d'une promotion
// NEWPRICE sans prix saisi (new_price NULL) n'est pas remisé par le pricing,
// il n'est donc pas renvoyé. Une promotion absente de la map ne badge aucun
// produit.
func (r *Repository) GetDiscountProductIDs(ctx context.Context, discountIDs []string) (map[string][]string, error) {
	result := make(map[string][]string)
	if len(discountIDs) == 0 {
		return result, nil
	}

	db := dbx.GetDB(ctx, r.database)

	placeholders := ""
	args := make([]interface{}, 0, len(discountIDs))
	for i, id := range discountIDs {
		if i > 0 {
			placeholders += ","
		}
		placeholders += "?"
		args = append(args, id)
	}

	query := fmt.Sprintf(`
	SELECT dp.discount_id_new::text, dp.product_id
	FROM discounts_products dp
	INNER JOIN discounts d ON d.discount_id_new = dp.discount_id_new
	WHERE dp.discount_id_new IN (%s)
	AND NOT (d.discount_unit = 'NEWPRICE' AND dp.new_price IS NULL)`, placeholders)
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query kiosk discount products: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var discountID, productID string
		if err := rows.Scan(&discountID, &productID); err != nil {
			return nil, fmt.Errorf("failed to scan kiosk discount product: %w", err)
		}
		result[discountID] = append(result[discountID], productID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows error during kiosk discount products fetch: %w", err)
	}
	return result, nil
}

// GetConfigurationOptionAttributeIDs vérifie l'existence réelle des options de
// configuration (rejette les IDs fabriqués côté client — même esprit que
// GetProductPricesForSNO dans scannorder) ET retourne le vrai
// configurable_attribute_id de chacune, pour regrouper correctement les
// options sélectionnées par groupe de modificateur (voir
// docs/KIOSK_VS_SCANNORDER_STRUCTS.md écart #2 — buildOrderProducts utilisait
// auparavant un id fictif "kiosk-options" pour tout regrouper).
func (r *Repository) GetConfigurationOptionAttributeIDs(ctx context.Context, optionIDs []string) (map[string]string, error) {
	result := make(map[string]string)
	if len(optionIDs) == 0 {
		return result, nil
	}

	db := dbx.GetDB(ctx, r.database)

	placeholders := ""
	args := []interface{}{}
	for i, id := range optionIDs {
		if i > 0 {
			placeholders += ","
		}
		placeholders += "?"
		args = append(args, id)
	}

	query := fmt.Sprintf(`SELECT id, configurable_attribute_id FROM configurable_attribute_options WHERE id IN (%s)`, placeholders)
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query configuration option attribute ids: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id, attributeID string
		if err := rows.Scan(&id, &attributeID); err != nil {
			return nil, fmt.Errorf("failed to scan configuration option attribute id: %w", err)
		}
		result[id] = attributeID
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows error during configuration option attribute id fetch: %w", err)
	}
	return result, nil
}

// SetKioskIDOnOrder renseigne orders.kiosk_id après création — la création
// elle-même passe par OrdersLifeCycleService.CreateOrder (non modifiable),
// qui ne connaît pas la notion de borne ; ce point UPDATE ciblé referme la
// boucle sans toucher à ce service.
func (r *Repository) SetKioskIDOnOrder(ctx context.Context, orderID, kioskID string) error {
	db := dbx.GetDB(ctx, r.database)

	query := `UPDATE orders SET kiosk_id = ? WHERE order_id = ?`
	_, err := db.ExecContext(ctx, query, kioskID, orderID)
	return err
}

// UpdateOrderMerchantApproval force merchant_approval sur une commande, scopé au
// merchant. Depuis l'homogénéisation du statut paiement carte Kiosk
// (merchant_approval="ACCEPTED" immédiat dans tous les cas, voir
// docs/KIOSK_DECISIONS.md), plus aucun appelant n'utilise cette méthode — le
// basculement carte->caisse transite désormais brand_status via
// ConfirmKioskCardToCounterBrandStatus. Conservée (pas supprimée) : signalée
// comme code potentiellement mort à nettoyer dans une session dédiée.
func (r *Repository) UpdateOrderMerchantApproval(ctx context.Context, merchantID, orderID, approval string) error {
	db := dbx.GetDB(ctx, r.database)

	query := fmt.Sprintf(`UPDATE orders SET merchant_approval = ?, last_update = %s WHERE order_id = ? AND merchant_id = ?`, dbx.UTCNow())
	_, err := db.ExecContext(ctx, query, approval, orderID, merchantID)
	return err
}

// ConfirmKioskCardToCounterBrandStatus fait transiter brand_status de
// PENDING_CARD_PAYMENT vers PENDING lors d'un basculement manuel carte -> caisse
// (SwitchToCounterPayment, après échec/abandon du paiement Terminal).
// merchant_approval n'est plus touché : il est déjà "ACCEPTED" depuis la
// création (voir Service.CreateOrder) — c'est exactement la même transition
// brand_status que celle appliquée par le webhook Stripe au succès du paiement
// Terminal (stripe.Repository.ConfirmKioskCardPayment), déclenchée ici
// manuellement par le staff/client plutôt que par payment_intent.succeeded.
// Guard WHERE brand_status = 'PENDING_CARD_PAYMENT' : no-op si déjà transitionné
// (ex. webhook Stripe arrivé entre-temps). Retourne true si une ligne a été
// modifiée.
func (r *Repository) ConfirmKioskCardToCounterBrandStatus(ctx context.Context, merchantID, orderID string) (bool, error) {
	db := dbx.GetDB(ctx, r.database)

	query := fmt.Sprintf(`UPDATE orders SET brand_status = 'PENDING', last_update = %s
              WHERE order_id = ? AND merchant_id = ? AND brand_status = 'PENDING_CARD_PAYMENT'`, dbx.UTCNow())
	res, err := db.ExecContext(ctx, query, orderID, merchantID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// GetMerchantTimezone récupère le fuseau horaire du merchant, nécessaire pour
// calculer le jour de la semaine courant côté GetDiscounts (les promotions
// peuvent être limitées à certains jours via discounts_schedules). Le module
// kiosk connaît déjà le merchant_id (via KioskAuth, pas de QR code à
// résoudre comme scannorder.GetMerchantIDAndTZFromQR) — cette requête isolée
// évite d'importer le module scannorder juste pour ce champ.
func (r *Repository) GetMerchantTimezone(ctx context.Context, merchantID string) (string, error) {
	db := dbx.GetDB(ctx, r.database)

	var tz string
	err := db.QueryRowContext(ctx, `SELECT timezone FROM merchant WHERE id = ?`, merchantID).Scan(&tz)
	if err != nil {
		return "", err
	}
	return tz, nil
}

// GetDiscounts liste les promotions actives du merchant, valides à l'instant
// présent et pour le jour de la semaine donné (1=lundi...7=dimanche, même
// convention que scannorder.Repository.GetDiscounts). orderType filtre sur
// discounts.discount_order_type via LIKE — passer "" pour ne filtrer sur
// aucun type (voir kiosk.Service.GetDiscounts : la borne n'a pas toujours un
// fulfillment_type connu au moment de l'affichage des promotions, à la
// différence de ScanNOrder qui reçoit ?order_type= en query).
// GetDiscounts liste les promotions actives à localNow (heure locale du
// merchant) : date de validité comparée en date calendaire locale (fin
// incluse), créneau [début, fin[ au jour et à l'heure locaux — mêmes règles
// que le pricing (orders.GetDiscounts).
func (r *Repository) GetDiscounts(ctx context.Context, merchantID string, orderType string, localNow time.Time) ([]KioskDiscount, error) {
	db := dbx.GetDB(ctx, r.database)

	query := `
	SELECT DISTINCT
		d.discount_id_new::text,
		COALESCE(d.discount_order_type, ''),
		d.discount_code,
		d.discount_desc,
		d.discount_name,
		d.discount_value,
		d.discount_unit,
		d.min_order_value,
		COALESCE(d.min_order_unit, ''),
		d.max_discount_value,
		d.max_discount_unit,
		d.discounted_quantity,
		CASE WHEN d.is_cumulative THEN 1 ELSE 0 END,
		CASE WHEN d.available THEN 1 ELSE 0 END,
		d.prefered_order
	FROM discounts d
	LEFT JOIN discounts_schedules ds ON ds.discount_id_new = d.discount_id_new AND ds.enabled = true
	WHERE d.merchant_id = ?
	AND (COALESCE(d.discount_order_type, '') = '' OR d.discount_order_type LIKE ?)
	AND (COALESCE(d.discount_channels, '') = '' OR d.discount_channels LIKE ?)
	AND %[1]s <= ?
	AND (d.valid_to IS NULL OR %[2]s >= ?)
	AND (
		(ds.available_from <= ? AND (ds.available_to > ? OR ds.available_to = '00:00:00')
		 AND ds.day_of_week = ?)
		OR NOT d.is_time_limited
	)
	AND d.available = true
	AND d.enabled = true
	ORDER BY d.prefered_order ASC, d.discount_id_new::text ASC
	`
	// discount_id = discount_id_new en texte, même clé que le pricing
	// (orders.GetDiscounts) : la borne renvoie cette valeur dans la commande.
	// L'ORDER BY reprend l'expression du SELECT, exigé par le DISTINCT.
	//
	// Ordre de priorité du pricing (orders.GetDiscounts, prefered_order) :
	// le badge promo d'un produit visé par plusieurs promotions affiche la
	// première (voir promoProducts). prefered_order est sélectionné pour
	// être autorisé dans l'ORDER BY d'un SELECT DISTINCT (Postgres).
	//
	// discount_order_type vide/NULL = tous les modes, comme le pricing ;
	// min_order_unit nullable lu via COALESCE ; booleens scannes en int via
	// CASE 1/0.
	query = fmt.Sprintf(query, dbx.UTCDate("d.valid_from"), dbx.UTCDate("d.valid_to"))

	localDate := localNow.Format("2006-01-02")
	clock := localNow.Format("15:04:05")
	// discount_channels vide/NULL = tous les canaux ; sinon la borne n'affiche
	// que les promotions qui la citent (le pricing applique la même règle).
	rows, err := db.QueryContext(ctx, query, merchantID, "%"+orderType+"%", "%"+models.ChannelKiosk+"%", localDate, localDate, clock, clock, helpers.ISOWeekday(localNow))
	if err != nil {
		return nil, fmt.Errorf("failed to query kiosk discounts: %w", err)
	}
	defer rows.Close()

	discounts := []KioskDiscount{}

	for rows.Next() {
		var d KioskDiscount
		var isCumulative int
		var available int
		var preferredOrder int

		err := rows.Scan(
			&d.DiscountID,
			&d.DiscountOrderType,
			&d.DiscountCode,
			&d.DiscountDesc,
			&d.DiscountName,
			&d.DiscountValue,
			&d.DiscountUnit,
			&d.MinOrderValue,
			&d.MinOrderUnit,
			&d.MaxDiscountValue,
			&d.MaxDiscountUnit,
			&d.DiscountedQuantity,
			&isCumulative,
			&available,
			&preferredOrder,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan kiosk discount: %w", err)
		}

		d.IsCumulative = isCumulative == 1
		d.Available = available == 1

		discounts = append(discounts, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows error during kiosk discounts fetch: %w", err)
	}

	return discounts, nil
}
