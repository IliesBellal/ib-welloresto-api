package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"
	"welloresto-api/internal/permission"
)

type AuthRepository struct {
	database *sql.DB
}

func NewAuthRepository(db *sql.DB) AuthRepository {
	return AuthRepository{database: db}
}

// authMerchantJoinCast returns the SQL fragment used to join varchar
// merchant_id columns (users_rights, merchant_parameters, subscriptions,
// scannorder_settings, integration_uber_eats, integration_uber_direct,
// integration_deliveroo) against merchant.id, which is an integer identity —
// merchant_id is carried as a string everywhere else in the Go code (see
// 12-merchant-id-unification.md). MySQL implicitly casts across the join,
// Postgres requires an explicit one, and CAST syntax itself differs per
// dialect (CHAR vs TEXT). Shared by GetUserByToken/Login/GetUserByPIN, which
// all join the same set of tables identically.
func authMerchantJoinCast() string {
	if dbx.ActiveDialect() == dbx.Postgres {
		return "CAST(m.id AS TEXT)"
	}
	return "CAST(m.id AS CHAR)"
}

func (r *AuthRepository) GetUserByToken(ctx context.Context, token string) (*UserLoginRow, error) {
	if strings.TrimSpace(token) == "" {
		return nil, nil // ou une erreur métier type ErrUnauthorized
	}

	db := dbx.GetDB(ctx, r.database)
	joinCast := authMerchantJoinCast()
	query := fmt.Sprintf(`
SELECT
    u.user_id,
    u.password,
    u.name,
    u.first_name,
    u.last_name,
    u.email,
    u.tel,
    u.enabled,
    u.is_platform_staff,
    u.profile_picture,
	u.email_verified_at,

	ur.id AS merchant_rights_id,
    ur.token AS rights_token,
    ur.access_wrreception,
    ur.print_merchant_cash_report,
    ur.open_cash_drawer,
    ur.admin,
	COALESCE(ur.manage_menu, FALSE),
	COALESCE(ur.manage_plannings, FALSE),
	COALESCE(ur.manage_users, FALSE),
	COALESCE(ur.manage_settings, FALSE),
	COALESCE(ur.manage_haccp, FALSE),
	COALESCE(ur.view_reports, FALSE),
	COALESCE(ur.view_financials, FALSE),
	COALESCE(ur.manage_customers, FALSE),
    ur.merchant_id,
	ur.role_id,
	rl.system_key AS role_system_key,
	u.mfa_type,
	u.mfa_status,
	u.mfa_verified_at,
	u.mfa_otp_sent_at,

    m.fullName,
    m.merchantTel,
    COALESCE(m.lat, 0),
    COALESCE(m.lng, 0),
    COALESCE(m.timezone, ''),
    CONCAT(m.street_number,' ',m.street,', ',m.zip_code,' ',m.city,', ',m.country),
    COALESCE(NULLIF(m.logo_url, ''), m.logo),
    m.web_site,
    m.siret,
    m.vat_number,

    mp.delivery_fees,
    mp.delivery_fees_limit,
    mp.delivery_distance_limit,
    mp.manage_on_site,
    mp.manage_take_away,
    mp.manage_delivery,
    mp.kitchen_show_only_paid,
    mp.service_required_for_ordering,
    mp.warning_new_order_not_paid,
    mp.disable_components_under_safety_stock,
    mp.customer_form_requirements,
    mp.currency,
    mp.is_open,
	mp.pos_upsell_enabled,
	mp.pos_covers_count_required,
	mp.waiter_app_can_cash_in,

    COALESCE(p.scannorder_ready, FALSE),
    COALESCE(p.stock_management, 0),
    COALESCE(p.hr_management, FALSE),
	COALESCE(s.planning_enabled, p.planning_enabled, p.hr_management, FALSE) AS planning_enabled,
	COALESCE(s.haccp_enabled, p.haccp_enabled, TRUE) AS haccp_enabled,
	COALESCE(s.stock_enabled, p.stock_enabled, CASE WHEN p.stock_management > 0 THEN TRUE ELSE FALSE END) AS stock_enabled,
	COALESCE(s.scannorder_enabled, p.scannorder_enabled, p.scannorder_ready, FALSE) AS scannorder_enabled,
	COALESCE(s.bookings_enabled, p.bookings_enabled, TRUE) AS bookings_enabled,
	(COALESCE(s.kiosks_enabled, p.kiosks_enabled, TRUE) AND COALESCE(s.max_kiosks, 0) > 0) AS kiosks_enabled,
	COALESCE(s.delivery_enabled, p.delivery_enabled, TRUE) AS delivery_enabled,

    COALESCE(sset.activated, FALSE),

    iue.store_id,
    iue.estimated_preparation_time,
    iue.delay_until,
    iue.delay_duration,
    iue.closed_until,
	iue.commission_rate,

    iud.customer_id,

    ind.location_id,
	ind.commission_rate

FROM users u
INNER JOIN users_rights ur ON ur.user_id = u.user_id
INNER JOIN merchant m ON %[1]s = ur.merchant_id
LEFT JOIN roles rl ON rl.id = ur.role_id
LEFT JOIN merchant_parameters mp ON mp.merchant_id = %[1]s
LEFT JOIN subscriptions s ON s.merchant_id = %[1]s
LEFT JOIN packages p ON p.id = s.package_id
LEFT JOIN scannorder_settings sset ON sset.merchant_id = %[1]s
LEFT JOIN integration_uber_eats iue ON iue.merchant_id = %[1]s AND iue.bearer_token IS NOT NULL
LEFT JOIN integration_uber_direct iud ON iud.merchant_id = %[1]s AND iud.bearer_token IS NOT NULL
LEFT JOIN integration_deliveroo ind ON ind.merchant_id = %[1]s

WHERE ur.token = ?
  AND ur.enabled = TRUE
  AND ur.login_enabled = TRUE
LIMIT 1;
`, joinCast)

	row := db.QueryRowContext(ctx, query, token)
	data, err := scanUserLoginRow(row)
	if err != nil || data == nil {
		return data, err
	}
	if err := r.attachSessionExtras(ctx, data); err != nil {
		return nil, err
	}
	return data, nil
}

// scanUserLoginRow scans a row produced by the shared SELECT used by GetUserByToken
// and GetUserByPIN (74 columns, same order). Shared to keep both queries in sync.
func scanUserLoginRow(row *sql.Row) (*UserLoginRow, error) {
	data := &UserLoginRow{}
	var ueDelayUntil sql.NullTime
	var ueClosedUntil sql.NullTime

	err := row.Scan(
		&data.UserID, &data.Password, &data.Name, &data.FirstName, &data.LastName, &data.Email, &data.Tel,
		&data.Enabled, &data.IsPlatformStaff, &data.ProfilePicture, &data.EmailVerifiedAt,

		&data.MerchantRightsID,
		&data.Token, &data.Rights.AccessReception,
		&data.Rights.PrintMerchantCashReport, &data.Rights.OpenCashDrawer, &data.Rights.Admin,
		&data.Rights.CanManageMenu, &data.Rights.CanManagePlannings, &data.Rights.CanManageUsers,
		&data.Rights.CanManageSettings, &data.Rights.CanManageHACCP, &data.Rights.CanViewReports,
		&data.Rights.CanViewFinancials,
		&data.Rights.CanManageCustomers, &data.MerchantID,
		&data.RoleID, &data.RoleSystemKey,
		&data.MFAType, &data.MFAStatus, &data.MFAVerifiedAt, &data.MFAOTPSentAt,

		&data.MerchantName, &data.MerchantTel, &data.MerchantLat, &data.MerchantLng, &data.TimeZone,
		&data.MerchantAddress, &data.MerchantLogo, &data.WebSite,
		&data.MerchantSIRET, &data.MerchantVATNumber,

		&data.DeliveryFees, &data.DeliveryFeesLimit, &data.DeliveryDistanceLimit,
		&data.ManageOnSite, &data.ManageTakeAway, &data.ManageDelivery,
		&data.KitchenShowOnlyPaid, &data.ServiceRequiredForOrdering,
		&data.WarningNewOrderNotPaid, &data.DisableSafetyStock,
		&data.CustomerFormRequirements,
		&data.Currency, &data.IsOpen, &data.POSUpsellEnabled,
		&data.POSCoversCountRequired, &data.MobilePaymentEnabled,

		&data.ScanNOrderReady, &data.StockManagement, &data.HrManagement,
		&data.PlanningEnabled, &data.HACCPEnabled, &data.StockEnabled, &data.ScanNOrderEnabled, &data.BookingsEnabled,
		&data.KiosksEnabled, &data.DeliveryEnabled,

		&data.SNOActivated,

		&data.UEStoreID, &data.UEPrepTime, &ueDelayUntil, &data.UEDelayDuration, &ueClosedUntil, &data.UECommissionRate,

		&data.UDCustomerID,
		&data.DrooLocationID,
		&data.DrooCommissionRate,
	)

	data.UEDelayUntil = helpers.NullTimeToNullUnixInt(ueDelayUntil)
	data.UEClosedUntil = helpers.NullTimeToNullUnixInt(ueClosedUntil)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	return data, err
}

func (r *AuthRepository) Login(ctx context.Context, username, plainPwd, token string) (*UserLoginRow, error) {
	db := dbx.GetDB(ctx, r.database)
	joinCast := authMerchantJoinCast()
	query := fmt.Sprintf(`
SELECT
    u.user_id,
    u.name,
    u.first_name,
    u.last_name,
    u.email,
    u.tel,
    u.enabled,
    u.is_platform_staff,
    u.profile_picture,
    u.terms_of_use_accepted,
    u.password,
	u.email_verified_at,

	ur.id AS merchant_rights_id,
    ur.token AS rights_token,
    ur.access_wrreception,
    ur.print_merchant_cash_report,
    ur.open_cash_drawer,
    ur.admin,
	COALESCE(ur.manage_menu, FALSE),
	COALESCE(ur.manage_plannings, FALSE),
	COALESCE(ur.manage_users, FALSE),
	COALESCE(ur.manage_settings, FALSE),
	COALESCE(ur.manage_haccp, FALSE),
	COALESCE(ur.view_reports, FALSE),
	COALESCE(ur.view_financials, FALSE),
	COALESCE(ur.manage_customers, FALSE),
	ur.merchant_id,
	ur.role_id,
	rl.system_key AS role_system_key,
	u.mfa_type,
	u.mfa_status,
	u.mfa_verified_at,
	u.mfa_otp_sent_at,

    m.fullName,
    m.merchantTel,
    COALESCE(m.lat, 0),
    COALESCE(m.lng, 0),
    COALESCE(m.timezone, ''),
    CONCAT(m.street_number,' ',m.street,', ',m.zip_code,' ',m.city,', ',m.country),
    COALESCE(NULLIF(m.logo_url, ''), m.logo),
    m.web_site,
    m.siret,
    m.vat_number,

    mp.delivery_fees,
    mp.delivery_fees_limit,
    mp.delivery_distance_limit,
    mp.manage_on_site,
    mp.manage_take_away,
    mp.manage_delivery,
    mp.kitchen_show_only_paid,
    mp.kitchen_distribution_mode,
    mp.production_display_mode,
    mp.pager_number_required,
    mp.pos_auto_lock_enabled,
    mp.pos_auto_lock_delay_minutes,
    mp.service_required_for_ordering,
    mp.cash_register_required_for_ordering,
    mp.warning_new_order_not_paid,
    mp.disable_components_under_safety_stock,
    mp.customer_form_requirements,
    mp.currency,
    mp.is_open,
	mp.pos_upsell_enabled,
	mp.pos_covers_count_required,
	mp.waiter_app_can_cash_in,

    COALESCE(p.scannorder_ready, FALSE),
    COALESCE(p.stock_management, 0),
    COALESCE(p.hr_management, FALSE),
	COALESCE(s.planning_enabled, p.planning_enabled, p.hr_management, FALSE) AS planning_enabled,
	COALESCE(s.haccp_enabled, p.haccp_enabled, TRUE) AS haccp_enabled,
	COALESCE(s.stock_enabled, p.stock_enabled, CASE WHEN p.stock_management > 0 THEN TRUE ELSE FALSE END) AS stock_enabled,
	COALESCE(s.scannorder_enabled, p.scannorder_enabled, p.scannorder_ready, FALSE) AS scannorder_enabled,
	COALESCE(s.bookings_enabled, p.bookings_enabled, TRUE) AS bookings_enabled,
	(COALESCE(s.kiosks_enabled, p.kiosks_enabled, TRUE) AND COALESCE(s.max_kiosks, 0) > 0) AS kiosks_enabled,
	COALESCE(s.delivery_enabled, p.delivery_enabled, TRUE) AS delivery_enabled,

    COALESCE(sset.activated, FALSE),

    iue.store_id,
    iue.estimated_preparation_time,
    iue.delay_until,
    iue.delay_duration,
    iue.closed_until,
	iue.commission_rate,

    iud.customer_id,

    ind.location_id,
	ind.commission_rate

FROM users u
INNER JOIN users_rights ur ON ur.user_id = u.user_id
INNER JOIN merchant m ON %[1]s = ur.merchant_id
LEFT JOIN roles rl ON rl.id = ur.role_id
LEFT JOIN merchant_parameters mp ON mp.merchant_id = %[1]s
LEFT JOIN subscriptions s ON s.merchant_id = %[1]s
LEFT JOIN packages p ON p.id = s.package_id
LEFT JOIN scannorder_settings sset ON sset.merchant_id = %[1]s
LEFT JOIN integration_uber_eats iue ON iue.merchant_id = %[1]s AND iue.bearer_token IS NOT NULL
LEFT JOIN integration_uber_direct iud ON iud.merchant_id = %[1]s AND iud.bearer_token IS NOT NULL
LEFT JOIN integration_deliveroo ind ON ind.merchant_id = %[1]s

WHERE
    (
        (UPPER(u.name)=UPPER(?) AND u.name <> '' AND u.name IS NOT NULL)
        OR (lower(u.email)=lower(?) AND u.email <> '' AND u.email IS NOT NULL)
        OR ur.token = ?
    )
  -- Same link filter as GetUserByToken: a link unlinked from the back office
  -- (enabled = FALSE) must never be handed out as the session token.
  AND ur.enabled = TRUE
  AND ur.login_enabled = TRUE
-- Deterministic pick for a user linked to several merchants: oldest link first.
ORDER BY ur.id ASC
LIMIT 1;
`, joinCast)

	row := db.QueryRowContext(ctx, query,
		username,
		username,
		token,
	)

	data := &UserLoginRow{}

	var ueDelayUntil sql.NullTime
	var ueClosedUntil sql.NullTime

	err := row.Scan(
		&data.UserID, &data.Name, &data.FirstName, &data.LastName, &data.Email,
		&data.Tel, &data.Enabled, &data.IsPlatformStaff, &data.ProfilePicture,
		&data.TermsOfUseAccepted, &data.Password, &data.EmailVerifiedAt,

		&data.MerchantRightsID,
		&data.Token, &data.Rights.AccessReception,
		&data.Rights.PrintMerchantCashReport, &data.Rights.OpenCashDrawer, &data.Rights.Admin,
		&data.Rights.CanManageMenu, &data.Rights.CanManagePlannings, &data.Rights.CanManageUsers,
		&data.Rights.CanManageSettings, &data.Rights.CanManageHACCP, &data.Rights.CanViewReports,
		&data.Rights.CanViewFinancials,
		&data.Rights.CanManageCustomers, &data.MerchantID,
		&data.RoleID, &data.RoleSystemKey,
		&data.MFAType, &data.MFAStatus, &data.MFAVerifiedAt, &data.MFAOTPSentAt,

		&data.MerchantName, &data.MerchantTel, &data.MerchantLat, &data.MerchantLng, &data.TimeZone,
		&data.MerchantAddress, &data.MerchantLogo, &data.WebSite,
		&data.MerchantSIRET, &data.MerchantVATNumber,

		&data.DeliveryFees, &data.DeliveryFeesLimit, &data.DeliveryDistanceLimit,
		&data.ManageOnSite, &data.ManageTakeAway, &data.ManageDelivery,
		&data.KitchenShowOnlyPaid, &data.KitchenDistributionMode, &data.ProductionDisplayMode, &data.PagerNumberRequired,
		&data.POSAutoLockEnabled, &data.POSAutoLockDelayMinutes, &data.ServiceRequiredForOrdering,
		&data.CashRegisterRequiredForOrdering, &data.WarningNewOrderNotPaid, &data.DisableSafetyStock,
		&data.CustomerFormRequirements,
		&data.Currency, &data.IsOpen, &data.POSUpsellEnabled,
		&data.POSCoversCountRequired, &data.MobilePaymentEnabled,

		&data.ScanNOrderReady, &data.StockManagement, &data.HrManagement,
		&data.PlanningEnabled, &data.HACCPEnabled, &data.StockEnabled, &data.ScanNOrderEnabled, &data.BookingsEnabled,
		&data.KiosksEnabled, &data.DeliveryEnabled,

		&data.SNOActivated,

		&data.UEStoreID,
		&data.UEPrepTime,
		&ueDelayUntil,
		&data.UEDelayDuration,
		&ueClosedUntil,
		&data.UECommissionRate,

		&data.UDCustomerID,
		&data.DrooLocationID,
		&data.DrooCommissionRate,
	)

	if err == sql.ErrNoRows {
		if token == "" {
			if noLinkErr := r.credentialsWithoutActiveLink(ctx, username, plainPwd); noLinkErr != nil {
				return nil, noLinkErr
			}
		}
		logger.FromContext(ctx).Warn("No user found for '" + username + "' with token '" + token + "'")
		return nil, models.ErrUserNotFound
	}
	if err != nil {
		logger.FromContext(ctx).Error("Login query failed " + err.Error())
		return nil, err
	}

	data.UEDelayUntil = helpers.NullTimeToNullUnixInt(ueDelayUntil)
	data.UEClosedUntil = helpers.NullTimeToNullUnixInt(ueClosedUntil)

	loggedByToken := token != "" && token == data.Token
	if !loggedByToken {
		if !helpers.PasswordMatches(plainPwd, data.Password) {
			return nil, models.ErrUserNotFound
		}
	}

	if err := r.attachSessionExtras(ctx, data); err != nil {
		return nil, err
	}

	return data, nil
}

// credentialsWithoutActiveLink runs only after Login found no row for a
// username/password attempt. It tells "wrong credentials" apart from "right
// credentials, but every users_rights link is disabled": the latter returns
// ErrNoActiveMerchant (or ErrAccountDisabled when users.enabled is false
// too). The password is always checked first, so a wrong password still
// yields nil and never reveals that the account exists.
func (r *AuthRepository) credentialsWithoutActiveLink(ctx context.Context, username, plainPwd string) error {
	if strings.TrimSpace(username) == "" || plainPwd == "" {
		return nil
	}
	db := dbx.GetDB(ctx, r.database)
	rows, err := db.QueryContext(ctx, `
SELECT u.password, u.enabled
FROM users u
WHERE (UPPER(u.name)=UPPER(?) AND u.name <> '' AND u.name IS NOT NULL)
   OR (lower(u.email)=lower(?) AND u.email <> '' AND u.email IS NOT NULL)
`, username, username)
	if err != nil {
		logger.FromContext(ctx).Error("credentialsWithoutActiveLink query failed " + err.Error())
		return nil
	}
	defer rows.Close()

	for rows.Next() {
		var password sql.NullString
		var enabled bool
		if err := rows.Scan(&password, &enabled); err != nil {
			logger.FromContext(ctx).Error("credentialsWithoutActiveLink scan failed " + err.Error())
			return nil
		}
		if !password.Valid || password.String == "" || !helpers.PasswordMatches(plainPwd, password.String) {
			continue
		}
		if !enabled {
			return models.ErrAccountDisabled
		}
		return models.ErrNoActiveMerchant
	}
	return nil
}

// attachSessionExtras complète la ligne de session par des lectures séparées de
// la requête principale : droits du rôle, puis compte Stripe de l'établissement.
func (r *AuthRepository) attachSessionExtras(ctx context.Context, data *UserLoginRow) error {
	if err := r.attachRolePermissions(ctx, data); err != nil {
		return err
	}
	r.attachStripeAccount(ctx, data)
	r.attachFloorPlan(ctx, data)
	return nil
}

// attachFloorPlan renseigne HasFloorPlan : au moins une table active sur un
// étage actif de l'établissement (le bouton « Plan de salle » de la caisse).
// Au mieux, comme attachStripeAccount : un échec de lecture ne bloque pas la
// connexion, il masque seulement le bouton.
func (r *AuthRepository) attachFloorPlan(ctx context.Context, data *UserLoginRow) {
	if data == nil || data.MerchantID == "" {
		return
	}
	db := dbx.GetDB(ctx, r.database)
	if err := db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM locations l
			INNER JOIN floors f ON f.id = l.floor_id AND f.merchant_id = l.merchant_id
			WHERE l.merchant_id = ? AND l.enabled IS TRUE AND f.enabled IS TRUE
		)`, data.MerchantID).Scan(&data.HasFloorPlan); err != nil {
		data.HasFloorPlan = false
		logger.FromContext(ctx).Warn("auth: floor plan lookup failed: " + err.Error())
	}
}

// attachStripeAccount renseigne StripeConnected : l'établissement a un compte
// Stripe Connect actif (paiement par QR code de la caisse). Au mieux : un échec
// de lecture ne doit pas bloquer la connexion, il masque seulement le bouton.
func (r *AuthRepository) attachStripeAccount(ctx context.Context, data *UserLoginRow) {
	if data == nil || data.MerchantID == "" {
		return
	}
	db := dbx.GetDB(ctx, r.database)
	if err := db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM stripe_accounts WHERE merchant_id = ? AND COALESCE(account_id, '') <> '')`,
		data.MerchantID).Scan(&data.StripeConnected); err != nil {
		data.StripeConnected = false
		logger.FromContext(ctx).Warn("auth: stripe account lookup failed: " + err.Error())
	}
}

// attachRolePermissions loads role_permissions.permission_key for data's role
// (a second query, deliberately not aggregated in SQL — string_agg/
// GROUP_CONCAT diverge between MySQL and Postgres) and sets data.Permissions.
// No-op when data is nil or has no role yet: every GetUserByToken/Login/
// GetUserByPIN call site must build a UserLoginRow through this so a session
// looks the same in Redis regardless of which login path produced it.
func (r *AuthRepository) attachRolePermissions(ctx context.Context, data *UserLoginRow) error {
	if data == nil || data.RoleID == nil {
		return nil
	}
	perms, err := r.loadRolePermissions(ctx, *data.RoleID)
	if err != nil {
		return err
	}
	data.Permissions = permission.FilterValid(perms)
	return nil
}

// loadRolePermissions is the second query attachRolePermissions runs.
func (r *AuthRepository) loadRolePermissions(ctx context.Context, roleID string) ([]string, error) {
	db := dbx.GetDB(ctx, r.database)
	rows, err := db.QueryContext(ctx, `SELECT permission_key FROM role_permissions WHERE role_id = ?`, roleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	keys := make([]string, 0)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

// UpdatePassword overwrites a user's stored password hash.
func (r *AuthRepository) UpdatePassword(ctx context.Context, userID, newHash string) error {
	db := dbx.GetDB(ctx, r.database)
	_, err := db.ExecContext(ctx, `UPDATE users SET password = ? WHERE user_id = ?`, newHash, userID)
	return err
}

// NeedsPasswordSet reports whether userID is a Google-origin account with no
// password yet — LOT A Semaine 3, Chantier 14's "forced password screen at
// first POS access" needs this without paying for the giant login JOIN
// (GetUserByToken/scanUserLoginRow) a second time or, worse, adding a column
// to that already-74-column shared query. Deliberately its own tiny
// single-table SELECT.
func (r *AuthRepository) NeedsPasswordSet(ctx context.Context, userID string) (bool, error) {
	db := dbx.GetDB(ctx, r.database)
	var needsSet bool
	err := db.QueryRowContext(ctx, `
		SELECT auth_provider = 'google' AND password = ''
		FROM users
		WHERE user_id = ?
	`, userID).Scan(&needsSet)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return needsSet, err
}

// SetPasswordForGoogleAccount defines a password on a Google-origin account
// that does not have one yet (LOT A Semaine 2, Chantier 8) — the WHERE guard
// (auth_provider='google' AND password=”) is the actual eligibility check,
// atomic with the write: matched=false covers both "not a Google account"
// and "already has a password" without a separate read-then-write race.
// auth_provider becomes 'both' — see docs/decisions.md for why (the account
// genuinely gains a second working login method).
func (r *AuthRepository) SetPasswordForGoogleAccount(ctx context.Context, userID, newHash string) (matched bool, err error) {
	db := dbx.GetDB(ctx, r.database)
	res, err := db.ExecContext(ctx, `
		UPDATE users
		SET password = ?, auth_provider = 'both'
		WHERE user_id = ? AND auth_provider = 'google' AND password = ''
	`, newHash, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// ---------------------------------------------------------------------------
// Password reset ("mot de passe oublié") — see docs/PASSWORD_RESET.md
// ---------------------------------------------------------------------------

// GetUserForPasswordReset resolves a login (username OR email) to the account
// that should receive a reset link. Returns (nil, nil) when nothing matches —
// the caller must not turn that into a distinguishable HTTP response.
//
// The name/email predicate is a deliberate copy of the one in Login so that
// "whatever works to sign in also works here". Two extra conditions apply:
// the account must be enabled, and it must have a deliverable email.
func (r *AuthRepository) GetUserForPasswordReset(ctx context.Context, login string) (*PasswordResetUser, error) {
	login = strings.TrimSpace(login)
	if login == "" {
		return nil, nil
	}

	db := dbx.GetDB(ctx, r.database)
	row := db.QueryRowContext(ctx, `
SELECT u.user_id, u.email, u.first_name, u.last_name
FROM users u
INNER JOIN users_rights ur ON ur.user_id = u.user_id
WHERE
    (
        (UPPER(u.name) = UPPER(?) AND u.name <> '' AND u.name IS NOT NULL)
        OR (UPPER(u.email) = UPPER(?) AND u.email <> '' AND u.email IS NOT NULL)
    )
    AND u.enabled = TRUE
    AND u.email IS NOT NULL
    AND u.email <> ''
LIMIT 1`, login, login)

	user := &PasswordResetUser{}
	err := row.Scan(&user.UserID, &user.Email, &user.FirstName, &user.LastName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return user, nil
}

// CountPasswordResetsSince counts a user's reset requests since a cutoff.
// Backs the per-account rate limit, which lives in SQL rather than Redis so it
// keeps working when the cache is down.
func (r *AuthRepository) CountPasswordResetsSince(ctx context.Context, userID string, since time.Time) (int, error) {
	db := dbx.GetDB(ctx, r.database)

	var count int
	err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM password_resets WHERE user_id = ? AND created_at >= ?`,
		userID, since,
	).Scan(&count)

	return count, err
}

// InsertPasswordReset stores a new reset request. tokenHash is the sha256 hex
// of the token mailed to the user — the clear token is never persisted.
func (r *AuthRepository) InsertPasswordReset(ctx context.Context, id, userID, tokenHash string, expiresAt time.Time, requestedIP string) error {
	db := dbx.GetDB(ctx, r.database)

	var ip interface{}
	if strings.TrimSpace(requestedIP) != "" {
		ip = requestedIP
	}

	_, err := db.ExecContext(ctx, `
INSERT INTO password_resets (id, user_id, token_hash, expires_at, requested_ip)
VALUES (?, ?, ?, ?, ?)`, id, userID, tokenHash, expiresAt, ip)

	return err
}

// ConsumePasswordResetToken atomically marks a token as used and returns the
// user it belongs to. Returns ErrInvalidResetToken when the token is unknown,
// expired, or already consumed — the three are not distinguished on purpose.
//
// The single UPDATE ... RETURNING is what makes the single-use guarantee hold:
// a SELECT followed by an UPDATE would leave a window in which two concurrent
// clicks on the same link both pass. Postgres-only by design — password_resets
// never existed in MySQL (see docs/PASSWORD_RESET.md, decision D8).
func (r *AuthRepository) ConsumePasswordResetToken(ctx context.Context, tokenHash string) (string, error) {
	db := dbx.GetDB(ctx, r.database)

	var userID string
	err := db.QueryRowContext(ctx, `
UPDATE password_resets
SET used_at = `+dbx.UTCNow()+`
WHERE token_hash = ?
  AND used_at IS NULL
  AND expires_at > `+dbx.UTCNow()+`
RETURNING user_id`, tokenHash).Scan(&userID)

	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrInvalidResetToken
	}
	if err != nil {
		return "", err
	}

	return userID, nil
}

// RotateRightsTokensForUser issues a fresh session token for every merchant
// link of a user and returns the tokens it replaced.
//
// This is what actually signs the user out everywhere. Deleting the Redis
// entries is not enough: GetUserByToken falls back to `WHERE ur.token = ?` in
// the database, so a cache eviction is silently repaired by the next request.
// Callers should purge the returned tokens from Redis afterwards.
func (r *AuthRepository) RotateRightsTokensForUser(ctx context.Context, userID string) ([]string, error) {
	db := dbx.GetDB(ctx, r.database)

	rows, err := db.QueryContext(ctx, `SELECT id, token FROM users_rights WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}

	type rightsRow struct {
		id    string
		token string
	}

	var links []rightsRow
	for rows.Next() {
		var link rightsRow
		if err := rows.Scan(&link.id, &link.token); err != nil {
			rows.Close()
			return nil, err
		}
		links = append(links, link)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	oldTokens := make([]string, 0, len(links))
	for _, link := range links {
		newToken, err := helpers.GenerateToken(32)
		if err != nil {
			return oldTokens, err
		}
		if _, err := db.ExecContext(ctx,
			`UPDATE users_rights SET token = ? WHERE id = ?`, newToken, link.id); err != nil {
			return oldTokens, err
		}
		if strings.TrimSpace(link.token) != "" {
			oldTokens = append(oldTokens, link.token)
		}
	}

	return oldTokens, nil
}

// ListRightsTokensForUser returns the session token of every merchant link of a
// user. mfa_status lives on the user row while the Redis user cache is keyed by
// token, so a status change must purge the cache entry of each of these tokens.
func (r *AuthRepository) ListRightsTokensForUser(ctx context.Context, userID string) ([]string, error) {
	db := dbx.GetDB(ctx, r.database)

	rows, err := db.QueryContext(ctx, `SELECT token FROM users_rights WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tokens []string
	for rows.Next() {
		var token string
		if err := rows.Scan(&token); err != nil {
			return nil, err
		}
		if strings.TrimSpace(token) != "" {
			tokens = append(tokens, token)
		}
	}
	return tokens, rows.Err()
}

// GetUserByPIN looks up the employee whose PIN matches within a merchant.
// Requires ur.enabled = true AND ur.login_enabled = true so a deactivated link
// cannot authenticate even if its pin_hash was not cleared.
func (r *AuthRepository) GetUserByPIN(ctx context.Context, merchantID, pinHash string) (*UserLoginRow, error) {
	db := dbx.GetDB(ctx, r.database)
	joinCast := authMerchantJoinCast()
	query := fmt.Sprintf(`
SELECT
    u.user_id,
    u.password,
    u.name,
    u.first_name,
    u.last_name,
    u.email,
    u.tel,
    u.enabled,
    u.is_platform_staff,
    u.profile_picture,
	u.email_verified_at,

	ur.id AS merchant_rights_id,
    ur.token AS rights_token,
    ur.access_wrreception,
    ur.print_merchant_cash_report,
    ur.open_cash_drawer,
    ur.admin,
	COALESCE(ur.manage_menu, FALSE),
	COALESCE(ur.manage_plannings, FALSE),
	COALESCE(ur.manage_users, FALSE),
	COALESCE(ur.manage_settings, FALSE),
	COALESCE(ur.manage_haccp, FALSE),
	COALESCE(ur.view_reports, FALSE),
	COALESCE(ur.view_financials, FALSE),
	COALESCE(ur.manage_customers, FALSE),
    ur.merchant_id,
	ur.role_id,
	rl.system_key AS role_system_key,
	u.mfa_type,
	u.mfa_status,
	u.mfa_verified_at,
	u.mfa_otp_sent_at,

    m.fullName,
    m.merchantTel,
    COALESCE(m.lat, 0),
    COALESCE(m.lng, 0),
    COALESCE(m.timezone, ''),
    CONCAT(m.street_number,' ',m.street,', ',m.zip_code,' ',m.city,', ',m.country),
    COALESCE(NULLIF(m.logo_url, ''), m.logo),
    m.web_site,
    m.siret,
    m.vat_number,

    mp.delivery_fees,
    mp.delivery_fees_limit,
    mp.delivery_distance_limit,
    mp.manage_on_site,
    mp.manage_take_away,
    mp.manage_delivery,
    mp.kitchen_show_only_paid,
    mp.service_required_for_ordering,
    mp.warning_new_order_not_paid,
    mp.disable_components_under_safety_stock,
    mp.customer_form_requirements,
    mp.currency,
    mp.is_open,
	mp.pos_upsell_enabled,
	mp.pos_covers_count_required,
	mp.waiter_app_can_cash_in,

    COALESCE(p.scannorder_ready, FALSE),
    COALESCE(p.stock_management, 0),
    COALESCE(p.hr_management, FALSE),
	COALESCE(s.planning_enabled, p.planning_enabled, p.hr_management, FALSE) AS planning_enabled,
	COALESCE(s.haccp_enabled, p.haccp_enabled, TRUE) AS haccp_enabled,
	COALESCE(s.stock_enabled, p.stock_enabled, CASE WHEN p.stock_management > 0 THEN TRUE ELSE FALSE END) AS stock_enabled,
	COALESCE(s.scannorder_enabled, p.scannorder_enabled, p.scannorder_ready, FALSE) AS scannorder_enabled,
	COALESCE(s.bookings_enabled, p.bookings_enabled, TRUE) AS bookings_enabled,
	(COALESCE(s.kiosks_enabled, p.kiosks_enabled, TRUE) AND COALESCE(s.max_kiosks, 0) > 0) AS kiosks_enabled,
	COALESCE(s.delivery_enabled, p.delivery_enabled, TRUE) AS delivery_enabled,

    COALESCE(sset.activated, FALSE),

    iue.store_id,
    iue.estimated_preparation_time,
    iue.delay_until,
    iue.delay_duration,
    iue.closed_until,
	iue.commission_rate,

    iud.customer_id,

    ind.location_id,
	ind.commission_rate

FROM users u
INNER JOIN users_rights ur ON ur.user_id = u.user_id
INNER JOIN merchant m ON %[1]s = ur.merchant_id
LEFT JOIN roles rl ON rl.id = ur.role_id
LEFT JOIN merchant_parameters mp ON mp.merchant_id = %[1]s
LEFT JOIN subscriptions s ON s.merchant_id = %[1]s
LEFT JOIN packages p ON p.id = s.package_id
LEFT JOIN scannorder_settings sset ON sset.merchant_id = %[1]s
LEFT JOIN integration_uber_eats iue ON iue.merchant_id = %[1]s AND iue.bearer_token IS NOT NULL
LEFT JOIN integration_uber_direct iud ON iud.merchant_id = %[1]s AND iud.bearer_token IS NOT NULL
LEFT JOIN integration_deliveroo ind ON ind.merchant_id = %[1]s

WHERE ur.merchant_id = ? AND ur.pin_hash = ? AND ur.enabled = true AND ur.login_enabled = true
LIMIT 1;
`, joinCast)
	row := db.QueryRowContext(ctx, query, merchantID, pinHash)
	data, err := scanUserLoginRow(row)
	if err != nil || data == nil {
		return data, err
	}
	if err := r.attachSessionExtras(ctx, data); err != nil {
		return nil, err
	}
	return data, nil
}

func (r *AuthRepository) SetPINHash(ctx context.Context, merchantID, userID string, pinHash *string) error {
	db := dbx.GetDB(ctx, r.database)
	_, err := db.ExecContext(ctx,
		`UPDATE users_rights SET pin_hash = ? WHERE merchant_id = ? AND user_id = ?`,
		pinHash, merchantID, userID)
	return err
}

func (r *AuthRepository) CheckPINConflict(ctx context.Context, merchantID, pinHash, excludeUserID string) (bool, error) {
	db := dbx.GetDB(ctx, r.database)
	var exists int
	err := db.QueryRowContext(ctx,
		`SELECT 1 FROM users_rights WHERE merchant_id = ? AND pin_hash = ? AND user_id != ? LIMIT 1`,
		merchantID, pinHash, excludeUserID).Scan(&exists)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

// HasRightsOnMerchant verifie qu'un utilisateur a un acces actif au marchand
// donne, independamment du marchand courant de sa session — c'est le controle
// d'autorisation de l'import cross-marchand (menu.ImportService.PreviewImportFromMerchant) :
// merchantID y arrive comme un champ du corps de requete, donc non fiable par
// defaut, alors que userID vient du token deja verifie par le middleware d'auth.
//
// Mêmes filtres que GetUserByToken (enabled, login_enabled) : GetMerchants,
// utilisee pour le selecteur d'etablissement du back-office, les omet
// volontairement et ne convient donc pas ici — un acces revoque y apparaitrait
// encore, ce qui autoriserait une lecture cross-marchand qui ne devrait plus
// l'etre.
func (r *AuthRepository) HasRightsOnMerchant(ctx context.Context, userID, merchantID string) (bool, error) {
	db := dbx.GetDB(ctx, r.database)
	var exists int
	err := db.QueryRowContext(ctx,
		`SELECT 1 FROM users_rights
		 WHERE user_id = ? AND merchant_id = ? AND enabled = TRUE AND login_enabled = TRUE
		 LIMIT 1`,
		userID, merchantID).Scan(&exists)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func (r *AuthRepository) GetMerchants(ctx context.Context, userID string) ([]MerchantRow, error) {
	db := dbx.GetDB(ctx, r.database)
	query := fmt.Sprintf(`
SELECT
    m.id,
    m.fullName,
    COALESCE(m.lat, 0),
    COALESCE(m.lng, 0),
    CONCAT(m.street_number,' ',m.street,', ',m.zip_code,' ',m.city,', ',m.country),
    m.city,
    m.country,
    m.zip_code,
	m.logo_url,
    ur.token
FROM merchant m
INNER JOIN users_rights ur ON ur.merchant_id = %s
WHERE ur.user_id IS NOT NULL AND ur.user_id = ?
  -- Only links the user can actually open a session on (same filter as
  -- GetUserByToken): a merchant they were unlinked from is not offered.
  AND ur.enabled = TRUE
  AND ur.login_enabled = TRUE
ORDER BY ur.id ASC
`, authMerchantJoinCast())
	rows, err := db.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, err
	}

	defer rows.Close()

	var list []MerchantRow
	for rows.Next() {
		var m MerchantRow
		// A failed Scan used to be ignored: the row was appended half-filled
		// (empty token), so the back-office merchant switcher offered an
		// establishment it could not log into. Skip the row instead.
		if err := rows.Scan(&m.MerchantID, &m.BusinessName, &m.Lat, &m.Lng, &m.Address, &m.City, &m.Country, &m.ZipCode, &m.LogoURL, &m.Token); err != nil {
			logger.FromContext(ctx).Error("GetMerchants: failed to scan merchant row: " + err.Error())
			continue
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

func (r *AuthRepository) CheckAppVersion(ctx context.Context, currentVersion int, app, merchantID string) (map[string]interface{}, error) {
	db := dbx.GetDB(ctx, r.database)

	// Step 1: get highest version > currentVersion
	q1 := fmt.Sprintf(`
SELECT id, version_code, download_url, COALESCE(checksum_sha256, '')
FROM app_version
WHERE app_id = ?
  AND version_code > ?
  AND release_date < %s
ORDER BY version_code DESC
LIMIT 1;
`, dbx.UTCNow())
	row := db.QueryRowContext(ctx, q1, app, currentVersion)

	var versionID int
	var versionCode int
	var downloadURL string
	var checksum string

	err := row.Scan(&versionID, &versionCode, &downloadURL, &checksum)
	if err == sql.ErrNoRows {
		return map[string]interface{}{"status": "no_update"}, nil
	}
	if err != nil {
		return nil, err
	}

	// Step 2: check if version is restricted. app_id filtré explicitement :
	// version_code est un compteur propre à chaque app (POS, kiosk...), donc
	// deux apps peuvent partager le même entier — sans ce filtre, une
	// restriction de rollout posée pour l'une s'appliquerait par erreur à
	// l'autre. Voir migration 156_app_version_merchant_app_id.
	q2 := `
SELECT 1 FROM app_version_merchant
WHERE version_code = ?
  AND app_id = ?
LIMIT 1;
`
	var restricted int
	err = db.QueryRowContext(ctx, q2, versionCode, app).Scan(&restricted)
	if err == sql.ErrNoRows {
		// Not restricted → update available
		return updateAvailableResult(versionCode, downloadURL, checksum), nil
	}
	if err != nil {
		return nil, err
	}

	// Step 3: restricted → check if merchant allowed
	q3 := `
SELECT 1 FROM app_version_merchant
WHERE version_code = ?
  AND app_id = ?
  AND merchant_id = ?
LIMIT 1;
`

	var allowed int
	err = db.QueryRowContext(ctx, q3, versionCode, app, merchantID).Scan(&allowed)
	if err == sql.ErrNoRows {
		return map[string]interface{}{"status": "no_update"}, nil
	}
	if err != nil {
		return nil, err
	}

	// Allowed → update available
	return updateAvailableResult(versionCode, downloadURL, checksum), nil
}

// updateAvailableResult construit la réponse « mise à jour disponible » de
// POST /app/version/check. version_code et checksum_sha256 sont des ajouts
// pour la mise à jour automatique du POS (docs/POS_AUTO_UPDATE.md) : les
// clients qui ne lisent que status/download_url les ignorent. L'empreinte est
// omise tant qu'elle n'est pas renseignée dans app_version — l'appli refuse
// alors d'installer seule et retombe sur le téléchargement manuel.
func updateAvailableResult(versionCode int, downloadURL, checksum string) map[string]interface{} {
	result := map[string]interface{}{
		"status":       "update_available",
		"download_url": downloadURL,
		"version_code": versionCode,
	}
	if checksum != "" {
		result["checksum_sha256"] = checksum
	}
	return result
}

func (r *AuthRepository) SaveDevice(ctx context.Context, userID, merchantID, app, deviceID, fcmToken string) error {
	db := dbx.GetDB(ctx, r.database)

	// No syntax common to both dialects: ON DUPLICATE KEY UPDATE (MySQL) vs
	// ON CONFLICT ... DO UPDATE (Postgres, on the PK device_id).
	q := fmt.Sprintf(`
INSERT INTO users_devices
(user_id, merchant_id, app, device_id, fcm_token, last_used)
VALUES (?, ?, ?, ?, ?, %[1]s)
ON DUPLICATE KEY UPDATE
    fcm_token = VALUES(fcm_token),
    last_used = %[1]s,
    user_id = VALUES(user_id),
    merchant_id = VALUES(merchant_id)
`, dbx.UTCNow())
	if dbx.ActiveDialect() == dbx.Postgres {
		q = fmt.Sprintf(`
INSERT INTO users_devices
(user_id, merchant_id, app, device_id, fcm_token, last_used)
VALUES (?, ?, ?, ?, ?, %[1]s)
ON CONFLICT (device_id) DO UPDATE SET
    fcm_token = EXCLUDED.fcm_token,
    last_used = %[1]s,
    user_id = EXCLUDED.user_id,
    merchant_id = EXCLUDED.merchant_id
`, dbx.UTCNow())
	}

	_, execErr := db.ExecContext(ctx, q, userID, merchantID, app, deviceID, fcmToken)
	if execErr != nil {
		return execErr
	}

	return nil
}

// UpdateDeviceAppVersion enregistre la version de l'appli remontée par un
// appareil déjà présent dans users_devices. Volontairement séparé de
// SaveDevice : l'enregistrement du token FCM ne doit jamais dépendre de ces
// colonnes (migration 184). Un versionCode nil conserve la valeur connue.
func (r *AuthRepository) UpdateDeviceAppVersion(ctx context.Context, deviceID, appVersion string, versionCode *int) error {
	db := dbx.GetDB(ctx, r.database)

	_, err := db.ExecContext(ctx, fmt.Sprintf(`
UPDATE users_devices
SET app_version = ?,
    version_code = COALESCE(?, version_code),
    app_version_at = %s
WHERE device_id = ?
`, dbx.UTCNow()), appVersion, versionCode, deviceID)
	return err
}

// ListDeviceVersions retourne les appareils du merchant avec leur version
// applicative, les plus récemment utilisés d'abord.
func (r *AuthRepository) ListDeviceVersions(ctx context.Context, merchantID string) ([]DeviceVersion, error) {
	db := dbx.GetDB(ctx, r.database)

	rows, err := db.QueryContext(ctx, `
SELECT ud.device_id, ud.app, ud.user_id, COALESCE(u.name, ''),
       ud.app_version, ud.version_code, ud.app_version_at, ud.last_used
FROM users_devices ud
LEFT JOIN users u ON u.user_id = ud.user_id
WHERE ud.merchant_id = ?
ORDER BY ud.last_used DESC
`, merchantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	devices := []DeviceVersion{}
	for rows.Next() {
		var d DeviceVersion
		var versionAt, lastUsed sql.NullTime
		if err := rows.Scan(&d.DeviceID, &d.App, &d.UserID, &d.UserName,
			&d.AppVersion, &d.VersionCode, &versionAt, &lastUsed); err != nil {
			return nil, err
		}
		if versionAt.Valid {
			s := versionAt.Time.UTC().Format(time.RFC3339)
			d.AppVersionAt = &s
		}
		if lastUsed.Valid {
			d.LastUsed = lastUsed.Time.UTC().Format(time.RFC3339)
		}
		devices = append(devices, d)
	}
	return devices, rows.Err()
}

// UpdateMFAStatus met à jour le statut MFA dans users_rights pour un token donné
func (r *AuthRepository) UpdateMFAStatus(ctx context.Context, userID string, status string) error {
	db := dbx.GetDB(ctx, r.database)
	query := `UPDATE users SET mfa_status = ? WHERE user_id = ?`

	_, err := db.ExecContext(ctx, query, status, userID)
	if err != nil {
		return err
	}

	return nil
}

func (r *AuthRepository) MarkAsOTPSent(ctx context.Context, userID string) error {
	db := dbx.GetDB(ctx, r.database)
	query := fmt.Sprintf(`UPDATE users SET mfa_otp_sent_at = %s WHERE user_id = ?`, dbx.UTCNow())

	_, err := db.ExecContext(ctx, query, userID)
	if err != nil {
		return err
	}

	return nil
}

func (r *AuthRepository) MarkAsMFAVerified(ctx context.Context, userID string) error {
	db := dbx.GetDB(ctx, r.database)
	query := fmt.Sprintf(`UPDATE users SET mfa_status = ?, mfa_verified_at = %s WHERE user_id = ?`, dbx.UTCNow())

	_, err := db.ExecContext(ctx, query, models.MFAStatusVerified, userID)
	if err != nil {
		return err
	}

	return nil
}

func (r *AuthRepository) MarkLastLoginAt(ctx context.Context, userID string) error {
	db := dbx.GetDB(ctx, r.database)
	query := fmt.Sprintf(`UPDATE users SET last_login_at = %s WHERE user_id = ?`, dbx.UTCNow())
	_, err := db.ExecContext(ctx, query, userID)
	return err
}

// MarkAsVerified met à jour la date de validation pour l'email ou le téléphone
func (r *AuthRepository) MarkAsVerified(ctx context.Context, token string, mode string) error {
	db := dbx.GetDB(ctx, r.database)
	var column string

	// On détermine quelle colonne mettre à jour selon le mode
	switch strings.ToUpper(mode) {
	case "EMAIL":
		column = "email_verified_at"
	case "SMS", "TEL":
		column = "tel_verified_at"
	default:
		return errors.New("mode de vérification invalide")
	}

	// UPDATE...JOIN rewritten as EXISTS (portable MySQL/Postgres). Postgres
	// does not allow qualifying SET target columns with the table alias.
	query := fmt.Sprintf(`
		UPDATE users u
		SET %s = NOW()
		WHERE EXISTS (SELECT 1 FROM users_rights ur WHERE ur.user_id = u.user_id AND ur.token = ?)`, column)

	result, err := db.ExecContext(ctx, query, token)
	if err != nil {
		return err
	}

	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errors.New("aucun utilisateur trouvé pour ce token")
	}

	return nil
}
