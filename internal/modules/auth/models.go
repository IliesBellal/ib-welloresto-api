package auth

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"welloresto-api/internal/permission"
)

// failedLoginDelay : attente avant la réponse d'une connexion par mot de passe
// échouée, voir waitAfterFailedLogin. Variable pour que les tests la réduisent.
var failedLoginDelay = 2 * time.Second

// Seuil d'échecs de connexion par mot de passe par adresse IP, voir
// failedLoginGuard. Large : une équipe derrière la même box n'y arrive pas.
const (
	failedLoginsPerIP = 30
	failedLoginWindow = 15 * time.Minute
)

const (
	OTPResendCooldown = 60 * time.Second
	MFAExpiration     = 30 * 24 * time.Hour // For testing purposes, we will use 24 hours  //30 * 24 * time.Hour

	PINLength      = 4
	PINMaxAttempts = 5
	PINLockoutBase = 30 * time.Second

	// PasswordResetTTL is how long a reset link stays valid.
	PasswordResetTTL = 30 * time.Minute

	// PasswordResetTokenBytes is the entropy of the token sent by email
	// (32 bytes → 64 hex chars).
	PasswordResetTokenBytes = 32

	// PasswordResetMaxPerHour caps reset requests per account per hour. Enforced
	// in SQL (COUNT over password_resets), so it survives a Redis outage.
	PasswordResetMaxPerHour = 5
)

var (
	ErrPINInvalidLength = errors.New("pin_invalid_length")
	ErrPINConflict      = errors.New("pin_already_used")

	// ErrInvalidResetToken covers every rejection of a reset token — unknown,
	// expired, or already consumed. Deliberately indistinguishable to the
	// caller: telling them which one leaks whether a token ever existed.
	ErrInvalidResetToken = errors.New("invalid_or_expired_token")

	// ErrAccountNotEligibleForPasswordSet: POST /v1/auth/password/set (LOT A
	// Semaine 2, Chantier 8) only applies to an account that is
	// auth_provider='google' and has no password yet — either condition
	// failing (not a Google account, or a password already set) returns
	// this, deliberately not distinguishing the two: both mean "this
	// endpoint doesn't apply to your account right now".
	ErrAccountNotEligibleForPasswordSet = errors.New("account_not_eligible_for_password_set")
)

// ForgotPasswordRequest is the body of POST /auth/forgot-password.
// Login accepts a username or an email, exactly like POST /auth/login.
type ForgotPasswordRequest struct {
	Login string `json:"login"`
}

// ResetPasswordRequest is the body of POST /auth/reset-password.
type ResetPasswordRequest struct {
	Token       string `json:"token"`
	NewPassword string `json:"new_password"`
}

// PasswordResetUser is the minimal user projection the reset flow needs:
// who to email, and under what name.
type PasswordResetUser struct {
	UserID    string
	Email     string
	FirstName string
	LastName  string
}

type PINAuthRequest struct {
	PIN string `json:"pin"`
}

// SetPINRequest is used by POST /auth/pin/set (self-service).
// user_id is not accepted — the caller's identity comes from the auth token.
type SetPINRequest struct {
	PIN string `json:"pin"`
}

// SetPasswordRequest is used by POST /v1/auth/password/set (self-service,
// LOT A Semaine 2, Chantier 8). user_id is not accepted, same reasoning as
// SetPINRequest above.
type SetPasswordRequest struct {
	NewPassword string `json:"new_password"`
}

// ResetPINRequest is used by POST /auth/pin/reset (admin).
type ResetPINRequest struct {
	UserID string `json:"user_id"`
}

// PINLockoutError carries the remaining lockout delay for the caller.
type PINLockoutError struct {
	DelaySeconds int
}

func (e *PINLockoutError) Error() string {
	return fmt.Sprintf("pin_locked: retry in %ds", e.DelaySeconds)
}

type SaveDeviceTokenRequest struct {
	DeviceToken string `json:"device_token"`
	DeviceID    string `json:"device_id"`
	App         string `json:"app"`
	// AppVersion / VersionCode sont facultatifs : les appli antérieures à
	// docs/DEVICE_APP_VERSIONS.md ne les envoient pas.
	AppVersion  string `json:"app_version"`
	VersionCode *int   `json:"version_code"`
}

// DeviceVersion est une ligne de GET /device/versions : un appareil enregistré
// du merchant et la dernière version de l'appli qu'il a remontée.
type DeviceVersion struct {
	DeviceID     string  `json:"device_id"`
	App          string  `json:"app"`
	UserID       string  `json:"user_id"`
	UserName     string  `json:"user_name"`
	AppVersion   *string `json:"app_version"`
	VersionCode  *int    `json:"version_code"`
	AppVersionAt *string `json:"app_version_at"`
	LastUsed     string  `json:"last_used"`
}

type CheckAppVersionRequest struct {
	Version string `json:"version"`
	App     string `json:"app"`
}

type LoginRequestPayload struct {
	App      string `json:"app"`
	Username string `json:"username"`
	Password string `json:"password"`
	Email    string `json:"email"`
	NFC      string `json:"nfc"`
	PIN      string `json:"pin"`
	// Use only Username or Email, one field will be removed as we will get rid of username and use only email for login
	// Or keep Username if it is better for evolving
}

type MerchantRow struct {
	MerchantID   string `json:"merchant_id"`
	FullName     string
	BusinessName string `json:"business_name"`
	Lat          float64
	Lng          float64
	Address      string
	City         string
	Country      string
	ZipCode      string
	LogoURL      *string `json:"logo_url"`
	Token        string  `json:"token"`
}

// ==============================================================
// UserRowRights - Structure contenant tous les droits de l'utilisateur
// ==============================================================
type UserRowRights struct {

	// Accès aux modules
	AccessReception bool

	// Gestion & Rapports
	PrintMerchantCashReport bool
	OpenCashDrawer          bool
	CanManageMenu           bool
	CanManagePlannings      bool
	CanManageUsers          bool
	CanManageSettings       bool
	CanManageHACCP          bool

	// Reports & Financials
	CanViewReports    bool
	CanViewFinancials bool

	// Customers
	CanManageCustomers bool

	// Admin
	Admin bool
}

// ==============================================================
// UserLoginRow - Utilisateur authentifié avec droits
// ==============================================================
type UserLoginRow struct {
	// User Info
	UserID    string
	Password  string
	Name      string
	FirstName string
	LastName  string
	Email     string
	Tel       string
	Enabled   bool
	// IsPlatformStaff mirrors users.is_platform_staff (LOT B PRÉALABLE/B1d) —
	// a WelloResto internal staff flag, orthogonal to every merchant-scoped
	// RBAC right above: it grants access to the cross-tenant /v1/admin/*
	// endpoints (subscription_overrides) via middleware.RequirePlatformAdmin,
	// never checked by RequirePermission's merchant-scoped Has().
	IsPlatformStaff      bool
	TermsOfUseAccepted   bool
	ProfilePicture       sql.NullString
	ReceptionDeviceToken sql.NullString
	WaiterDeviceToken    sql.NullString
	DeliveryDeviceToken  sql.NullString
	EmailVerifiedAt      *string
	TelVerifiedAt        *string

	CreatedAt *string

	// Rights
	Rights        UserRowRights
	MFAType       *string
	MFAStatus     *string
	MFAVerifiedAt *string
	MFAOTPSentAt  *string

	// RBAC lot 2: role-based authorization, coexisting with Rights during the
	// transition — see Has. RoleID mirrors users_rights.role_id (nil for
	// every user until a later lot starts assigning roles). RoleSystemKey
	// mirrors roles.system_key for that role (nil for a custom role, or when
	// RoleID itself is nil). Permissions is the flat list of
	// role_permissions.permission_key for that role, loaded by a second query
	// in the repository only when RoleID is non-nil — never aggregated in SQL
	// (string_agg/GROUP_CONCAT diverge between MySQL and Postgres).
	RoleID        *string
	RoleSystemKey *string
	Permissions   []string

	// Token de droits
	Token            string
	MerchantID       string
	MerchantRightsID string
	LoginEnabled     bool

	// Merchant Info
	MerchantName    string
	MerchantTel     string
	MerchantLat     float64
	MerchantLng     float64
	TimeZone        string
	MerchantAddress string
	MerchantLogo    sql.NullString
	WebSite         sql.NullString
	// Mentions légales imprimées sur le ticket : vat_number est nullable et
	// siret peut être vide ou hors format sur le parc historique.
	MerchantSIRET     sql.NullString
	MerchantVATNumber sql.NullString

	// Merchant Parameters
	DeliveryFees                    int
	DeliveryFeesLimit               int
	DeliveryDistanceLimit           int
	ManageOnSite                    bool
	ManageTakeAway                  bool
	ManageDelivery                  bool
	KitchenShowOnlyPaid             bool
	KitchenDistributionMode         string
	ProductionDisplayMode           string
	PagerNumberRequired             bool
	POSAutoLockEnabled              bool
	POSAutoLockDelayMinutes         int
	ServiceRequiredForOrdering      bool
	WarningNewOrderNotPaid          bool
	CashRegisterRequiredForOrdering bool
	DisableSafetyStock              bool
	CustomerFormRequirements        []byte
	Currency                        string
	IsOpen                          bool
	POSUpsellEnabled                bool
	POSCoversCountRequired          bool
	// Porte par merchant_parameters.waiter_app_can_cash_in : voir le
	// commentaire sur models.POSSettingsOrdering.
	MobilePaymentEnabled bool

	// StripeConnected : compte Stripe Connect actif (lecture séparée, cf.
	// attachStripeAccount).
	StripeConnected bool

	// HasFloorPlan : l'établissement a au moins une table active posée sur un
	// étage actif, donc un plan de salle à afficher (lecture séparée, cf.
	// attachFloorPlan).
	HasFloorPlan bool

	// Subscription / Package
	ScanNOrderReady   bool
	StockManagement   int
	HrManagement      bool
	PlanningEnabled   bool
	HACCPEnabled      bool
	StockEnabled      bool
	ScanNOrderEnabled bool
	BookingsEnabled   bool
	KiosksEnabled     bool
	DeliveryEnabled   bool

	// SNO
	SNOActivated bool

	// Integrations: Uber Eats
	UEStoreID        sql.NullString
	UEPrepTime       sql.NullString
	UEDelayUntil     *int
	UEDelayDuration  sql.NullInt64
	UEClosedUntil    *int
	UECommissionRate sql.NullFloat64

	// Uber Direct
	UDCustomerID sql.NullString

	// Deliveroo
	DrooLocationID     sql.NullString
	DrooCommissionRate sql.NullFloat64
}

// ============================================================
// PERMISSION METHODS
// Ces méthodes centralisent la logique de vérification des droits
// ============================================================

// CanOpenCashDrawer vérifie si l'utilisateur peut ouvrir le tiroir-caisse
func (u *UserLoginRow) CanOpenCashDrawer() bool {
	return u.Has(permission.POSCashDrawerOpen)
}

// HasMenuAccess vérifie si l'utilisateur peut gérer le menu.
//
// RBAC lot 6 (§0) : route par Has(catalog.manage) plutôt que par la seule
// colonne booléenne historique. Sans ça, un compte promu admin par role_id
// (lot 4) restait affiché comme non-admin dans /login — le back-office
// masquait des menus que l'API autorisait déjà. Has() retombe sur
// Rights.Admin || Rights.CanManageMenu pour un utilisateur sans role_id
// (RoleID nil), donc ce changement ne modifie rien pour le monde historique
// non-admin ; pour un admin historique (Rights.Admin=true, RoleID nil),
// Has() court-circuite à true dès l'entrée — avant ce correctif, ce champ
// précis pouvait valoir false pour un tel compte (voir même remarque dans
// buildLoginResponse). Repris pour les 8 méthodes suivantes.
func (u *UserLoginRow) HasMenuAccess() bool {
	return u.Has(permission.CatalogManage)
}

// HasPlanningAccess vérifie si l'utilisateur peut gérer les plannings
func (u *UserLoginRow) HasPlanningAccess() bool {
	return u.Has(permission.StaffScheduleManage)
}

// HasUserManagementAccess vérifie si l'utilisateur peut gérer les utilisateurs
func (u *UserLoginRow) HasUserManagementAccess() bool {
	return u.Has(permission.StaffManage)
}

// HasSettingsAccess vérifie si l'utilisateur peut gérer les paramètres
func (u *UserLoginRow) HasSettingsAccess() bool {
	return u.Has(permission.SettingsManage)
}

// HasHACCPAccess vérifie si l'utilisateur peut gérer le HACCP
func (u *UserLoginRow) HasHACCPAccess() bool {
	return u.Has(permission.HACCPManage)
}

// HasReportsViewAccess vérifie si l'utilisateur peut consulter les rapports
func (u *UserLoginRow) HasReportsViewAccess() bool {
	return u.Has(permission.ReportsSalesRead)
}

// HasFinancialsViewAccess vérifie si l'utilisateur peut consulter les données financières
func (u *UserLoginRow) HasFinancialsViewAccess() bool {
	return u.Has(permission.ReportsFinancialRead)
}

// HasCustomerManagementAccess vérifie si l'utilisateur peut gérer les clients
func (u *UserLoginRow) HasCustomerManagementAccess() bool {
	return u.Has(permission.CustomersManage)
}

type VerifyOTPRequestPayload struct {
	Code string `json:"code"`
	Mode string `json:"mode"` // "email" ou "sms" ou mfa
}
