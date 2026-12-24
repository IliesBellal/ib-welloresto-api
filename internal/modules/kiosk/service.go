package kiosk

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/helpers"
	redisclient "welloresto-api/internal/infrastructure/redis"
	stripeclient "welloresto-api/internal/infrastructure/stripe"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/availabilities"
	"welloresto-api/internal/modules/menu"
	"welloresto-api/internal/modules/notification"
	"welloresto-api/internal/modules/onboarding"
	"welloresto-api/internal/modules/order_life_cycle"
	"welloresto-api/internal/modules/orders"
	"welloresto-api/internal/modules/upsell"
	"welloresto-api/internal/timeutil"
	"welloresto-api/internal/utils/dbutils"
	"welloresto-api/internal/utils/security"
)

type Service struct {
	cfg                Config
	repo               *Repository
	db                 *sql.DB
	redis              *redisclient.Client
	menuService        *menu.MenuService
	ordersService      *orders.OrdersService
	ordersLifeCycleSvc *order_life_cycle.OrdersLifeCycleService
	upsellService      *upsell.Service
	notificationSvc    *notification.NotificationService
	terminal           TerminalGateway
	onboarding         *onboarding.Service
	availabilities     ScheduleAvailability
}

// ScheduleAvailability expose les produits masqués par une disponibilité
// horaire (module availabilities) à un instant donné — implémenté par
// *availabilities.AvailabilitiesService, interface pour les tests.
type ScheduleAvailability interface {
	GetUnavailableProductsAt(ctx context.Context, merchantID string, at time.Time) (map[string]string, error)
}

// SetOnboardingService wires LOT A Semaine 3, Chantier 13's automatic
// onboarding completion ("device" task) — late-bound, see
// menu.MenuService.SetOnboardingService's doc comment for why.
func (s *Service) SetOnboardingService(o *onboarding.Service) {
	s.onboarding = o
}

func NewService(
	cfg Config,
	repo *Repository,
	db *sql.DB,
	redis *redisclient.Client,
	menuService *menu.MenuService,
	ordersService *orders.OrdersService,
	ordersLifeCycleSvc *order_life_cycle.OrdersLifeCycleService,
	upsellService *upsell.Service,
	notificationSvc *notification.NotificationService,
	terminal TerminalGateway,
	availabilitiesSvc ScheduleAvailability,
) *Service {
	return &Service{
		cfg:                cfg,
		repo:               repo,
		db:                 db,
		redis:              redis,
		menuService:        menuService,
		ordersService:      ordersService,
		ordersLifeCycleSvc: ordersLifeCycleSvc,
		upsellService:      upsellService,
		notificationSvc:    notificationSvc,
		terminal:           terminal,
		availabilities:     availabilitiesSvc,
	}
}

// kioskCreatedBy / kioskCashRegisterID marquent les commandes créées depuis
// une borne — même convention que "SCANNORDER" pour les commandes ScanNOrder
// (voir scannorder.CreateOrderSNO). orders.kiosk_id (colonne dédiée, migration
// 038) porte en plus l'identité précise de la borne.
const (
	kioskCreatedBy    = "KIOSK"
	kioskCashRegister = models.KioskCashRegisterID
)

// EnrollDevice valide un code d'enrôlement et crée la borne + son premier
// couple de tokens. Tout se passe dans une transaction : création de la
// borne, marquage du code comme utilisé, création du refresh token.
func (s *Service) EnrollDevice(ctx context.Context, req EnrollRequest, ip string) (*EnrollResponse, error) {
	if err := validateKioskName(req.Name); err != nil {
		return nil, err
	}
	req.Name = strings.TrimSpace(req.Name)

	codeHash := security.HashPIN(req.EnrollmentCode, s.cfg.Pepper)

	code, err := s.repo.GetEnrollmentCodeByHash(ctx, codeHash)
	if err != nil {
		return nil, err
	}
	if code == nil {
		return nil, models.ErrKioskEnrollmentCodeInvalid
	}
	if code.UsedAt != nil {
		return nil, models.ErrKioskEnrollmentCodeUsed
	}
	if time.Now().UTC().After(code.ExpiresAt) {
		return nil, models.ErrKioskEnrollmentCodeExpired
	}

	maxKiosks, err := s.repo.GetMerchantMaxKiosks(ctx, code.MerchantID)
	if err != nil {
		return nil, err
	}
	activeCount, err := s.repo.GetActiveKioskCount(ctx, code.MerchantID)
	if err != nil {
		return nil, err
	}
	if activeCount >= maxKiosks {
		return nil, models.ErrKioskMaxKiosksReached
	}

	kioskID := helpers.GeneratePrefixedID(helpers.KioskIDPrefix)
	deviceTokenID := helpers.GeneratePrefixedID(helpers.KioskDeviceTokenIDPrefix)
	refreshToken, err := helpers.GenerateToken(32)
	if err != nil {
		return nil, fmt.Errorf("kiosk enroll: generate refresh token: %w", err)
	}
	refreshTokenHash := security.HashPIN(refreshToken, s.cfg.Pepper)
	refreshExpiresAt := time.Now().UTC().AddDate(0, 0, s.cfg.DeviceRefreshTokenTTLDays)

	adminPin, err := generateAdminPin()
	if err != nil {
		return nil, fmt.Errorf("kiosk enroll: generate admin pin: %w", err)
	}
	adminPinEncrypted, err := helpers.Encrypt(adminPin)
	if err != nil {
		return nil, fmt.Errorf("kiosk enroll: encrypt admin pin: %w", err)
	}

	// DeviceID est optionnel (compat ascendante) : chaîne vide -> NULL en
	// base plutôt qu'une valeur vide stockée, pour ne jamais faire
	// coïncider deux bornes sur un device_id "vide" au lieu d'un NULL (qui
	// ne matche jamais rien) — voir docs/KIOSK_ENROLLMENT_RESILIENCE_AUDIT.md.
	var deviceID *string
	if trimmed := strings.TrimSpace(req.DeviceID); trimmed != "" {
		deviceID = &trimmed
	}

	var kiosk *KioskRow
	err = dbutils.RunInTx(ctx, s.db, func(txCtx context.Context) error {
		kiosk, err = s.repo.CreateKiosk(txCtx, kioskID, code.MerchantID, req.Name, req.HardwareModel, req.OSVersion, adminPinEncrypted, deviceID)
		if err != nil {
			return err
		}
		if err := s.repo.MarkEnrollmentCodeUsed(txCtx, code.ID, kiosk.ID); err != nil {
			return err
		}
		return s.repo.CreateDeviceToken(txCtx, deviceTokenID, kiosk.ID, refreshTokenHash, refreshExpiresAt)
	})
	if err != nil {
		return nil, err
	}

	accessToken, expiresAt, err := s.generateAccessToken(kiosk.ID, kiosk.MerchantID)
	if err != nil {
		return nil, err
	}

	if s.onboarding != nil {
		s.onboarding.RecomputeOnboardingBestEffort(ctx, kiosk.MerchantID)
	}

	return &EnrollResponse{
		KioskID:      kiosk.ID,
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    expiresAt.Format(time.RFC3339),
		AdminPin:     adminPin,
	}, nil
}

// validateKioskName impose un nom non vide et <= 100 caractères (colonne
// kiosks.name VARCHAR(100)) — comptage en runes, pas en octets, pour rester
// correct avec des noms accentués (utf8mb4).
func validateKioskName(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || utf8.RuneCountInString(trimmed) > 100 {
		return models.ErrKioskNameInvalid
	}
	return nil
}

// generateAdminPin produit un PIN numérique à 4 chiffres — même esprit que
// generateEnrollmentCode (crypto/rand, pas math/rand), mais alphabet limité
// à 0-9 puisque le PIN est saisi sur le pavé numérique de l'écran admin de la
// borne.
func generateAdminPin() (string, error) {
	raw := make([]byte, 4)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	digits := make([]byte, 4)
	for i, b := range raw {
		digits[i] = '0' + b%10
	}
	return string(digits), nil
}

// RefreshDeviceToken échange un refresh token valide contre une nouvelle
// paire access/refresh (rotation : l'ancien refresh token est révoqué).
func (s *Service) RefreshDeviceToken(ctx context.Context, refreshToken string) (*RefreshTokenResponse, error) {
	tokenHash := security.HashPIN(refreshToken, s.cfg.Pepper)

	deviceToken, err := s.repo.GetDeviceTokenByHash(ctx, tokenHash)
	if err != nil {
		return nil, err
	}
	if deviceToken == nil {
		return nil, models.ErrKioskDeviceTokenInvalid
	}
	if deviceToken.RevokedAt != nil {
		return nil, models.ErrKioskDeviceTokenInvalid
	}
	if time.Now().UTC().After(deviceToken.ExpiresAt) {
		return nil, models.ErrKioskDeviceTokenInvalid
	}

	kiosk, err := s.repo.GetKioskByID(ctx, deviceToken.KioskID)
	if err != nil {
		return nil, err
	}
	if kiosk == nil {
		return nil, models.ErrKioskNotFound
	}
	if kiosk.Status == "revoked" {
		return nil, models.ErrKioskRevoked
	}

	newRefreshToken, err := helpers.GenerateToken(32)
	if err != nil {
		return nil, fmt.Errorf("kiosk refresh: generate refresh token: %w", err)
	}
	newRefreshTokenHash := security.HashPIN(newRefreshToken, s.cfg.Pepper)
	newRefreshExpiresAt := time.Now().UTC().AddDate(0, 0, s.cfg.DeviceRefreshTokenTTLDays)
	newTokenID := helpers.GeneratePrefixedID(helpers.KioskDeviceTokenIDPrefix)

	err = dbutils.RunInTx(ctx, s.db, func(txCtx context.Context) error {
		return s.repo.RotateDeviceToken(txCtx, deviceToken.ID, newTokenID, kiosk.ID, newRefreshTokenHash, newRefreshExpiresAt)
	})
	if err != nil {
		return nil, err
	}

	accessToken, expiresAt, err := s.generateAccessToken(kiosk.ID, kiosk.MerchantID)
	if err != nil {
		return nil, err
	}

	return &RefreshTokenResponse{
		AccessToken:  accessToken,
		RefreshToken: newRefreshToken,
		ExpiresAt:    expiresAt.Format(time.RFC3339),
	}, nil
}

// ValidateAccessToken vérifie la signature et l'expiration de l'access
// token, sans accès base de données (token auto-porteur, signé HMAC-SHA256,
// non persisté — voir docs/KIOSK_DECISIONS.md section G.1). C'est le
// middleware.KioskAuth qui appelle cette méthode sur chaque requête protégée.
func (s *Service) ValidateAccessToken(ctx context.Context, accessToken string) (*AuthenticatedKiosk, error) {
	kioskID, merchantID, expiresAt, err := s.parseAccessToken(accessToken)
	if err != nil {
		return nil, models.ErrKioskDeviceTokenInvalid
	}
	if time.Now().UTC().After(expiresAt) {
		return nil, models.ErrKioskDeviceTokenInvalid
	}

	return &AuthenticatedKiosk{KioskID: kioskID, MerchantID: merchantID}, nil
}

// RecordHeartbeat met à jour le dernier contact connu de la borne.
func (s *Service) RecordHeartbeat(ctx context.Context, kiosk *AuthenticatedKiosk, req HeartbeatRequest, ip string) (*HeartbeatResponse, error) {
	row, err := s.repo.GetKioskByIDForMerchant(ctx, kiosk.MerchantID, kiosk.KioskID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, models.ErrKioskNotFound
	}
	if row.Status == "revoked" {
		return nil, models.ErrKioskRevoked
	}

	if err := s.repo.UpdateKioskHeartbeat(ctx, row.ID, req.AppVersion, req.VersionCode, ip); err != nil {
		return nil, err
	}

	return &HeartbeatResponse{Status: "ok", KioskStatus: row.Status, Enabled: row.Enabled}, nil
}

// CheckAppVersion vérifie l'existence d'une mise à jour applicative pour le
// build courant de la borne. Même garde-fou que RecordHeartbeat (borne
// inconnue/révoquée) pour qu'une borne révoquée dont le token n'a pas encore
// expiré ne reçoive plus d'information de mise à jour.
func (s *Service) CheckAppVersion(ctx context.Context, kiosk *AuthenticatedKiosk, req AppVersionCheckRequest) (*AppVersionCheckResponse, error) {
	row, err := s.repo.GetKioskByIDForMerchant(ctx, kiosk.MerchantID, kiosk.KioskID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, models.ErrKioskNotFound
	}
	if row.Status == "revoked" {
		return nil, models.ErrKioskRevoked
	}

	return s.repo.CheckAppVersion(ctx, req.VersionCode, kiosk.MerchantID)
}

// ---- PIN admin (déverrouillage de l'écran admin local de la borne) ----

const (
	adminPinMaxAttempts     = 5
	adminPinLockoutSeconds  = 30
	adminPinLockoutStateTTL = 24 * time.Hour
)

const adminPinLockoutKeyPrefix = "kiosk:admin_pin:lockout:"

// AdminPinLockoutError carries the remaining lockout delay for the caller —
// même pattern que auth.PINLockoutError.
type AdminPinLockoutError struct {
	DelaySeconds int
}

func (e *AdminPinLockoutError) Error() string {
	return fmt.Sprintf("kiosk_admin_pin_locked: retry in %ds", e.DelaySeconds)
}

// adminPinLockoutState est sérialisé en JSON dans Redis sous
// adminPinLockoutKeyPrefix+kioskID.
type adminPinLockoutState struct {
	Count       int   `json:"count"`
	LockedUntil int64 `json:"locked_until"`
}

func (s *Service) checkAdminPinLockout(ctx context.Context, kioskID string) time.Duration {
	if s.redis == nil {
		return 0
	}
	val, found := s.redis.Get(ctx, adminPinLockoutKeyPrefix+kioskID)
	if !found {
		return 0
	}
	var state adminPinLockoutState
	if err := json.Unmarshal([]byte(val), &state); err != nil || state.LockedUntil == 0 {
		return 0
	}
	remaining := time.Until(time.Unix(state.LockedUntil, 0))
	if remaining <= 0 {
		return 0
	}
	return remaining
}

func (s *Service) incrementAdminPinLockout(ctx context.Context, kioskID string) {
	if s.redis == nil {
		return
	}
	key := adminPinLockoutKeyPrefix + kioskID
	var state adminPinLockoutState
	if val, found := s.redis.Get(ctx, key); found {
		json.Unmarshal([]byte(val), &state) //nolint:errcheck
	}
	state.Count++
	if state.Count >= adminPinMaxAttempts {
		state.LockedUntil = time.Now().Add(adminPinLockoutSeconds * time.Second).Unix()
	}
	data, _ := json.Marshal(state)
	s.redis.Set(ctx, key, string(data), adminPinLockoutStateTTL)
}

func (s *Service) resetAdminPinLockout(ctx context.Context, kioskID string) {
	if s.redis == nil {
		return
	}
	s.redis.Delete(ctx, adminPinLockoutKeyPrefix+kioskID)
}

// VerifyAdminPin déchiffre admin_pin_encrypted et compare en temps constant
// au PIN fourni — la borne est déjà authentifiée (KioskAuth), ce PIN ne fait
// que déverrouiller l'écran admin local. Rate-limité par borne (pas par
// merchant) : 5 tentatives puis 30s de lockout, voir docs/KIOSK_DECISIONS.md.
// Une erreur de déchiffrement (clé KIOSK_PIN_ENCRYPTION_KEY absente/invalide,
// ciphertext corrompu) est propagée telle quelle — ce n'est pas un PIN
// invalide, c'est une erreur de configuration serveur, jamais comptée dans
// le lockout.
func (s *Service) VerifyAdminPin(ctx context.Context, kiosk *AuthenticatedKiosk, pin string) (*VerifyAdminPinResponse, error) {
	row, err := s.repo.GetKioskByIDForMerchant(ctx, kiosk.MerchantID, kiosk.KioskID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, models.ErrKioskNotFound
	}

	if err := s.verifyAdminPinCore(ctx, kiosk.KioskID, row.AdminPinEncrypted, pin); err != nil {
		return nil, err
	}

	return &VerifyAdminPinResponse{Valid: true}, nil
}

// verifyAdminPinCore centralise la vérification PIN admin (lockout Redis,
// déchiffrement, comparaison en temps constant) — partagée par VerifyAdminPin
// (borne déjà authentifiée, KioskAuth) et Service.ReclaimDevice (PIN exigé
// avant réémission de tokens sur un reclaim "ancien", voir
// docs/KIOSK_DECISIONS.md). Même lockout par kioskID dans les deux cas :
// aucun lockout serveur dédié n'existe pour /reclaim.
func (s *Service) verifyAdminPinCore(ctx context.Context, kioskID string, adminPinEncrypted []byte, pin string) error {
	if delay := s.checkAdminPinLockout(ctx, kioskID); delay > 0 {
		return &AdminPinLockoutError{DelaySeconds: int(delay.Seconds())}
	}

	if len(adminPinEncrypted) == 0 {
		s.incrementAdminPinLockout(ctx, kioskID)
		return models.ErrKioskAdminPinInvalid
	}

	decrypted, err := helpers.Decrypt(adminPinEncrypted)
	if err != nil {
		return fmt.Errorf("kiosk verify admin pin: decrypt: %w", err)
	}

	if subtle.ConstantTimeCompare([]byte(decrypted), []byte(pin)) != 1 {
		s.incrementAdminPinLockout(ctx, kioskID)
		return models.ErrKioskAdminPinInvalid
	}

	s.resetAdminPinLockout(ctx, kioskID)
	return nil
}

// kioskReclaimSilentWindow — au-delà de ce délai depuis le dernier heartbeat
// connu (ou si aucun heartbeat n'a jamais été reçu), un reclaim par
// device_id exige le PIN admin avant réémission de tokens ; en-deçà, la
// réémission est silencieuse — voir docs/KIOSK_DECISIONS.md.
const kioskReclaimSilentWindow = 30 * 24 * time.Hour

// ReclaimDevice ré-identifie une borne par device_id quand son refresh token
// est perdu (stockage effacé, réinstallation, rotation sans fenêtre de grâce)
// — voir docs/KIOSK_ENROLLMENT_RESILIENCE_AUDIT.md et docs/KIOSK_DECISIONS.md.
// La ligne kiosks existante est réutilisée telle quelle (même kiosk_id) :
// aucune nouvelle borne créée, aucun double comptage de quota, PIN admin
// inchangé (jamais régénéré ni ré-exposé ici).
func (s *Service) ReclaimDevice(ctx context.Context, req ReclaimDeviceRequest, ip string) (*ReclaimDeviceResponse, error) {
	deviceID := strings.TrimSpace(req.DeviceID)
	if deviceID == "" {
		return nil, models.ErrInvalidInput
	}

	candidates, err := s.repo.FindKioskCandidatesByDeviceID(ctx, deviceID)
	if err != nil {
		return nil, err
	}
	// 0 candidat ou collision (>1) : même réponse "not found" dans les deux
	// cas, pour ne jamais révéler l'existence d'une collision de device_id
	// côté client — voir docs/KIOSK_DECISIONS.md.
	if len(candidates) != 1 {
		return nil, models.ErrKioskNotFound
	}
	kiosk := candidates[0]

	silentEligible := kiosk.LastHeartbeatAt != nil && time.Since(*kiosk.LastHeartbeatAt) < kioskReclaimSilentWindow
	if !silentEligible {
		if strings.TrimSpace(req.AdminPin) == "" {
			return nil, models.ErrKioskReclaimPinRequired
		}
		if err := s.verifyAdminPinCore(ctx, kiosk.ID, kiosk.AdminPinEncrypted, req.AdminPin); err != nil {
			return nil, err
		}
	}

	newRefreshToken, err := helpers.GenerateToken(32)
	if err != nil {
		return nil, fmt.Errorf("kiosk reclaim: generate refresh token: %w", err)
	}
	newRefreshTokenHash := security.HashPIN(newRefreshToken, s.cfg.Pepper)
	newRefreshExpiresAt := time.Now().UTC().AddDate(0, 0, s.cfg.DeviceRefreshTokenTTLDays)
	newTokenID := helpers.GeneratePrefixedID(helpers.KioskDeviceTokenIDPrefix)

	err = dbutils.RunInTx(ctx, s.db, func(txCtx context.Context) error {
		if err := s.repo.RevokeAllDeviceTokens(txCtx, kiosk.ID); err != nil {
			return err
		}
		if err := s.repo.CreateDeviceToken(txCtx, newTokenID, kiosk.ID, newRefreshTokenHash, newRefreshExpiresAt); err != nil {
			return err
		}
		// L'appairage TPE est conservé : même ligne kiosks, même appareil. Un
		// reclaim survient après une perte de tokens (stockage effacé, tokens
		// invalidés côté serveur) — il ne doit pas désappairer le lecteur de
		// toutes les bornes concernées. Seule la révocation efface l'appairage
		// (RevokeKiosk) — voir docs/KIOSK_DECISIONS.md, "Reclaim : appairage
		// TPE conservé".
		return s.repo.UpdateKioskLastSeenOnReclaim(txCtx, kiosk.ID, ip)
	})
	if err != nil {
		return nil, err
	}

	accessToken, expiresAt, err := s.generateAccessToken(kiosk.ID, kiosk.MerchantID)
	if err != nil {
		return nil, err
	}

	return &ReclaimDeviceResponse{
		KioskID:      kiosk.ID,
		AccessToken:  accessToken,
		RefreshToken: newRefreshToken,
		ExpiresAt:    expiresAt.Format(time.RFC3339),
	}, nil
}

// GetAdminPin (back-office) déchiffre et retourne le PIN admin courant d'une
// borne — consultation depuis le POS, sans le régénérer. 404 dédié si la
// borne n'a jamais eu de PIN chiffré en base (créée avant cette
// fonctionnalité, ou régénération jamais effectuée).
func (s *Service) GetAdminPin(ctx context.Context, merchantID, kioskID string) (*AdminPinResponse, error) {
	kiosk, err := s.repo.GetKioskByIDForMerchant(ctx, merchantID, kioskID)
	if err != nil {
		return nil, err
	}
	if kiosk == nil {
		return nil, models.ErrKioskNotFound
	}
	if len(kiosk.AdminPinEncrypted) == 0 {
		return nil, models.ErrKioskAdminPinNotConfigured
	}

	adminPin, err := helpers.Decrypt(kiosk.AdminPinEncrypted)
	if err != nil {
		return nil, fmt.Errorf("kiosk get admin pin: decrypt: %w", err)
	}

	return &AdminPinResponse{AdminPin: adminPin}, nil
}

// RegenerateAdminPin (back-office) génère un nouveau PIN admin pour une
// borne — utile si le technicien a perdu le PIN initial reçu une seule fois
// à l'enrôlement, ou si la borne est suspectée compromise. Retourné en clair
// une seule fois, même pattern que EnrollResponse.AdminPin.
func (s *Service) RegenerateAdminPin(ctx context.Context, merchantID, kioskID string) (*AdminPinResponse, error) {
	kiosk, err := s.repo.GetKioskByIDForMerchant(ctx, merchantID, kioskID)
	if err != nil {
		return nil, err
	}
	if kiosk == nil {
		return nil, models.ErrKioskNotFound
	}

	adminPin, err := generateAdminPin()
	if err != nil {
		return nil, fmt.Errorf("kiosk admin: generate admin pin: %w", err)
	}
	adminPinEncrypted, err := helpers.Encrypt(adminPin)
	if err != nil {
		return nil, fmt.Errorf("kiosk admin: encrypt admin pin: %w", err)
	}

	if err := s.repo.UpdateKioskAdminPinEncrypted(ctx, kiosk.ID, adminPinEncrypted); err != nil {
		return nil, err
	}

	return &AdminPinResponse{AdminPin: adminPin}, nil
}

// RevokeKiosk révoque immédiatement une borne : tous ses refresh tokens
// sont invalidés et son statut passe à "revoked". L'access token déjà
// émis (non révocable, auto-porteur) reste valide au maximum
// AccessTokenTTL — voir docs/KIOSK_DECISIONS.md section G.1.
func (s *Service) RevokeKiosk(ctx context.Context, merchantID, kioskID string) error {
	kiosk, err := s.repo.GetKioskByIDForMerchant(ctx, merchantID, kioskID)
	if err != nil {
		return err
	}
	if kiosk == nil {
		return models.ErrKioskNotFound
	}

	if err := dbutils.RunInTx(ctx, s.db, func(txCtx context.Context) error {
		if err := s.repo.RevokeAllDeviceTokens(txCtx, kiosk.ID); err != nil {
			return err
		}
		// Obligatoire, pas cosmétique : l'index unique partiel
		// uq_kiosks_stripe_reader_id (migration 146) bloquerait sinon
		// définitivement le ré-appairage de ce reader physique à un autre
		// kiosk — la ligne révoquée garderait stripe_reader_id non NULL
		// indéfiniment (voir docs/KIOSK_DECISIONS.md).
		if err := s.repo.ClearKioskReader(txCtx, kiosk.ID); err != nil {
			return err
		}
		return s.repo.UpdateKioskStatus(txCtx, kiosk.ID, "revoked")
	}); err != nil {
		return err
	}

	// Best-effort : ferme la connexion /ws-kiosk active de la borne sans
	// attendre l'expiration naturelle de son access token déjà émis.
	if s.notificationSvc != nil {
		s.notificationSvc.CloseKioskConnection(merchantID, kiosk.ID)
	}

	return nil
}

// ---- Back-office (admin) ----

// GenerateEnrollmentCode crée un code d'enrôlement à usage unique pour le
// merchant, après vérification du quota de bornes actives.
func (s *Service) GenerateEnrollmentCode(ctx context.Context, merchantID, createdByUserID string) (*GenerateEnrollmentCodeResponse, error) {
	maxKiosks, err := s.repo.GetMerchantMaxKiosks(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	activeCount, err := s.repo.GetActiveKioskCount(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	if activeCount >= maxKiosks {
		return nil, models.ErrKioskMaxKiosksReached
	}

	code, err := generateEnrollmentCode()
	if err != nil {
		return nil, fmt.Errorf("kiosk admin: generate enrollment code: %w", err)
	}
	codeHash := security.HashPIN(code, s.cfg.Pepper)
	expiresAt := time.Now().UTC().Add(time.Duration(s.cfg.EnrollmentCodeTTLMinutes) * time.Minute)
	codeID := helpers.GeneratePrefixedID(helpers.KioskEnrollmentCodeIDPrefix)

	if err := s.repo.CreateEnrollmentCode(ctx, codeID, merchantID, codeHash, expiresAt, createdByUserID); err != nil {
		return nil, err
	}

	return &GenerateEnrollmentCodeResponse{Code: code, ExpiresAt: expiresAt.Format(time.RFC3339)}, nil
}

// ListKioskDevices liste les bornes enrôlées d'un merchant.
func (s *Service) ListKioskDevices(ctx context.Context, merchantID string) (*ListKioskDevicesResponse, error) {
	rows, err := s.repo.ListKiosksByMerchant(ctx, merchantID)
	if err != nil {
		return nil, err
	}

	devices := make([]KioskDeviceResponse, 0, len(rows))
	for i := range rows {
		devices = append(devices, toKioskDeviceResponse(&rows[i]))
	}
	return &ListKioskDevicesResponse{Devices: devices}, nil
}

// toKioskDeviceResponse mappe une ligne kiosks vers la réponse exposée au
// back-office — factorisé pour rester identique entre liste et détail.
func toKioskDeviceResponse(row *KioskRow) KioskDeviceResponse {
	var lastHeartbeat *string
	if row.LastHeartbeatAt != nil {
		v := row.LastHeartbeatAt.Format(time.RFC3339)
		lastHeartbeat = &v
	}
	return KioskDeviceResponse{
		KioskID:         row.ID,
		Name:            row.Name,
		Status:          row.Status,
		AppVersion:      row.AppVersion,
		HardwareModel:   row.HardwareModel,
		OSVersion:       row.OSVersion,
		LastHeartbeatAt: lastHeartbeat,
		LastIP:          row.LastIP,
		Enabled:         row.Enabled,
		CreatedAt:       row.CreatedAt.Format(time.RFC3339),
	}
}

// GetKioskDevice retourne le détail d'une borne, scopée au merchant
// authentifié — 404 si non trouvée ou appartenant à un autre merchant.
func (s *Service) GetKioskDevice(ctx context.Context, merchantID, kioskID string) (*KioskDeviceResponse, error) {
	kiosk, err := s.repo.GetKioskByIDForMerchant(ctx, merchantID, kioskID)
	if err != nil {
		return nil, err
	}
	if kiosk == nil {
		return nil, models.ErrKioskNotFound
	}
	resp := toKioskDeviceResponse(kiosk)
	return &resp, nil
}

// UpdateKioskDeviceName renomme une borne (seul champ éditable pour
// l'instant côté back-office).
func (s *Service) UpdateKioskDeviceName(ctx context.Context, merchantID, kioskID, name string) (*KioskDeviceResponse, error) {
	if err := validateKioskName(name); err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)

	kiosk, err := s.repo.GetKioskByIDForMerchant(ctx, merchantID, kioskID)
	if err != nil {
		return nil, err
	}
	if kiosk == nil {
		return nil, models.ErrKioskNotFound
	}

	if err := s.repo.UpdateKioskName(ctx, kiosk.ID, name); err != nil {
		return nil, err
	}
	kiosk.Name = name
	resp := toKioskDeviceResponse(kiosk)
	return &resp, nil
}

// EnableKioskDevice repasse une borne en "active" — vérifie le quota de
// bornes actives du merchant avant d'autoriser le passage (sauf si déjà
// active, no-op de quota).
func (s *Service) EnableKioskDevice(ctx context.Context, merchantID, kioskID string) (*KioskDeviceResponse, error) {
	kiosk, err := s.repo.GetKioskByIDForMerchant(ctx, merchantID, kioskID)
	if err != nil {
		return nil, err
	}
	if kiosk == nil {
		return nil, models.ErrKioskNotFound
	}

	if kiosk.Status != "active" {
		maxKiosks, err := s.repo.GetMerchantMaxKiosks(ctx, merchantID)
		if err != nil {
			return nil, err
		}
		activeCount, err := s.repo.GetActiveKioskCount(ctx, merchantID)
		if err != nil {
			return nil, err
		}
		if activeCount >= maxKiosks {
			return nil, models.ErrKioskMaxKiosksReached
		}
	}

	if err := s.repo.SetKioskStatusEnabled(ctx, kiosk.ID, "active", true); err != nil {
		return nil, err
	}
	kiosk.Status, kiosk.Enabled = "active", true
	s.broadcastKioskStatus(merchantID, kiosk.ID, true, "backoffice")
	resp := toKioskDeviceResponse(kiosk)
	return &resp, nil
}

// DisableKioskDevice passe une borne en "inactive" sans révoquer ses tokens
// — elle peut se réactiver (heartbeat/refresh restent fonctionnels tant que
// le statut n'est pas "revoked", voir RefreshDeviceToken/RecordHeartbeat).
func (s *Service) DisableKioskDevice(ctx context.Context, merchantID, kioskID string) (*KioskDeviceResponse, error) {
	kiosk, err := s.repo.GetKioskByIDForMerchant(ctx, merchantID, kioskID)
	if err != nil {
		return nil, err
	}
	if kiosk == nil {
		return nil, models.ErrKioskNotFound
	}

	if err := s.repo.SetKioskStatusEnabled(ctx, kiosk.ID, "inactive", false); err != nil {
		return nil, err
	}
	kiosk.Status, kiosk.Enabled = "inactive", false
	s.broadcastKioskStatus(merchantID, kiosk.ID, false, "backoffice")
	resp := toKioskDeviceResponse(kiosk)
	return &resp, nil
}

// SetKioskStatusFromPOS active/désactive une borne depuis l'app POS Flutter
// (staff en salle, pas le back-office web) — même mécanique que
// Enable/DisableKioskDevice (quota vérifié uniquement à l'activation), avec
// triggered_by = "pos" dans l'event diffusé.
func (s *Service) SetKioskStatusFromPOS(ctx context.Context, merchantID, kioskID string, enabled bool) (*KioskDeviceResponse, error) {
	kiosk, err := s.repo.GetKioskByIDForMerchant(ctx, merchantID, kioskID)
	if err != nil {
		return nil, err
	}
	if kiosk == nil {
		return nil, models.ErrKioskNotFound
	}

	status := "inactive"
	if enabled {
		status = "active"
		if kiosk.Status != "active" {
			maxKiosks, err := s.repo.GetMerchantMaxKiosks(ctx, merchantID)
			if err != nil {
				return nil, err
			}
			activeCount, err := s.repo.GetActiveKioskCount(ctx, merchantID)
			if err != nil {
				return nil, err
			}
			if activeCount >= maxKiosks {
				return nil, models.ErrKioskMaxKiosksReached
			}
		}
	}

	if err := s.repo.SetKioskStatusEnabled(ctx, kiosk.ID, status, enabled); err != nil {
		return nil, err
	}
	kiosk.Status, kiosk.Enabled = status, enabled
	s.broadcastKioskStatus(merchantID, kiosk.ID, enabled, "pos")
	resp := toKioskDeviceResponse(kiosk)
	return &resp, nil
}

// validKioskUnavailableReasons — voir docs/KIOSK_DECISIONS.md, payload
// kiosk_unavailable.
var validKioskUnavailableReasons = map[string]bool{
	"connection_lost": true,
	"app_error":       true,
	"manual":          true,
}

// ReportUnavailable est appelé par la borne elle-même (pas le POS/back-office)
// quand elle détecte un problème (ex. perte réseau récupérée, erreur
// critique côté app). Persiste last_error/last_error_at pour le support
// distant (table kiosks) et diffuse kiosk_unavailable sur le hub WebSocket du
// merchant — best-effort, ça n'altère jamais kiosks.status/enabled (la borne
// reste "active" : elle signale un souci, elle ne se désactive pas elle-même).
func (s *Service) ReportUnavailable(ctx context.Context, kiosk *AuthenticatedKiosk, reason string) error {
	if !validKioskUnavailableReasons[reason] {
		return models.ErrInvalidInput
	}

	row, err := s.repo.GetKioskByIDForMerchant(ctx, kiosk.MerchantID, kiosk.KioskID)
	if err != nil {
		return err
	}
	if row == nil {
		return models.ErrKioskNotFound
	}

	if err := s.repo.UpdateKioskLastError(ctx, row.ID, reason); err != nil {
		return err
	}

	if s.notificationSvc != nil {
		s.notificationSvc.BroadcastToMerchant(kiosk.MerchantID, map[string]interface{}{
			"type":     notification.WSEventKioskUnavailable,
			"kiosk_id": kiosk.KioskID,
			"reason":   reason,
		})
	}

	return nil
}

// broadcastKioskStatus diffuse kiosk_status_changed sur le hub WebSocket du
// merchant (voir docs/KIOSK_DECISIONS.md) — extrait pour être appelé aussi
// bien par le flux POS que par le flux back-office, sans dupliquer le
// payload. Best-effort : le hub WebSocket n'est qu'un canal temps réel, le
// heartbeat (RecordHeartbeat) reste le mécanisme de fallback fiable.
func (s *Service) broadcastKioskStatus(merchantID, kioskID string, enabled bool, triggeredBy string) {
	if s.notificationSvc == nil {
		return
	}
	status := "inactive"
	if enabled {
		status = "active"
	}
	s.notificationSvc.BroadcastToMerchant(merchantID, map[string]interface{}{
		"type":         notification.WSEventKioskStatusChanged,
		"kiosk_id":     kioskID,
		"status":       status,
		"enabled":      enabled,
		"triggered_by": triggeredBy,
	})
}

// ---- Paiement carte ouvert/fermé depuis le POS ----
//
// Réservé aux établissements dont kiosk_settings.card_payment_pos_toggle est
// activé (à la main, par l'équipe Wello). Le gérant ferme la carte quand il
// préfère encaisser lui-même, la rouvre pendant un rush. Ouvert par défaut,
// rouvert automatiquement à minuit (heure locale du merchant) : seule la
// date de dernière fermeture est stockée, comparée à la journée courante —
// aucune tâche planifiée. Voir docs/KIOSK_DECISIONS.md.

// cardPaymentClosedToday dit si le paiement carte a été fermé depuis le POS
// dans la journée locale (loc) contenant now. Toujours false sans le droit,
// ou si "payer en caisse" est désactivé (la carte est alors le seul moyen de
// paiement : la fermer laisserait la borne sans issue).
func cardPaymentClosedToday(row *KioskSettingsRow, now time.Time, loc *time.Location) bool {
	if !row.CardPaymentPOSToggle || !row.PayAtCounterEnabled || row.CardPaymentClosedAt == nil {
		return false
	}
	dayStart, _ := timeutil.LocalDayBounds(now, loc)
	return !row.CardPaymentClosedAt.Before(dayStart)
}

// cardPaymentClosedNow — cardPaymentClosedToday à l'instant présent, dans le
// fuseau du merchant. Ne lit le fuseau que si une fermeture est enregistrée.
func (s *Service) cardPaymentClosedNow(ctx context.Context, merchantID string, row *KioskSettingsRow) (bool, error) {
	if !row.CardPaymentPOSToggle || row.CardPaymentClosedAt == nil {
		return false, nil
	}
	tz, err := s.repo.GetMerchantTimezone(ctx, merchantID)
	if err != nil {
		return false, err
	}
	return cardPaymentClosedToday(row, time.Now(), helpers.MerchantLocation(ctx, tz)), nil
}

// GetCardPaymentStateForPOS — GET /pos/kiosk/card-payment. Available=false
// (sans erreur) quand l'établissement n'a pas le droit : le POS n'affiche
// alors rien.
func (s *Service) GetCardPaymentStateForPOS(ctx context.Context, merchantID string) (*KioskCardPaymentStateResponse, error) {
	row, err := s.repo.GetKioskSettings(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	if !row.CardPaymentPOSToggle {
		return &KioskCardPaymentStateResponse{}, nil
	}
	closed, err := s.cardPaymentClosedNow(ctx, merchantID, row)
	if err != nil {
		return nil, err
	}
	return &KioskCardPaymentStateResponse{
		Available:          true,
		Open:               !closed,
		CardPaymentEnabled: row.CardPaymentEnabled,
		LockedOpen:         !row.PayAtCounterEnabled,
	}, nil
}

// SetCardPaymentOpenFromPOS — POST /pos/kiosk/card-payment. Diffuse
// kiosk_settings_updated pour que les bornes et les autres POS du merchant
// se resynchronisent immédiatement.
func (s *Service) SetCardPaymentOpenFromPOS(ctx context.Context, merchantID string, open bool) (*KioskCardPaymentStateResponse, error) {
	row, err := s.repo.GetKioskSettings(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	if !row.CardPaymentPOSToggle {
		return nil, models.ErrKioskCardPaymentToggleUnavailable
	}

	var closedAt *time.Time
	if !open {
		if !row.PayAtCounterEnabled {
			return nil, models.ErrKioskCardPaymentLockedOpen
		}
		now := time.Now().UTC()
		closedAt = &now
	}
	if err := s.repo.SetCardPaymentClosedAt(ctx, merchantID, closedAt); err != nil {
		return nil, err
	}

	if s.notificationSvc != nil {
		s.notificationSvc.BroadcastToMerchant(merchantID, map[string]interface{}{
			"type":         notification.WSEventKioskSettingsUpdated,
			"triggered_by": "pos",
		})
	}

	return s.GetCardPaymentStateForPOS(ctx, merchantID)
}

// ListEnrollmentCodes liste les codes d'enrôlement en attente (non utilisés,
// non expirés) d'un merchant — jamais le code en clair ni son hash.
func (s *Service) ListEnrollmentCodes(ctx context.Context, merchantID string) (*ListEnrollmentCodesResponse, error) {
	rows, err := s.repo.ListPendingEnrollmentCodes(ctx, merchantID)
	if err != nil {
		return nil, err
	}

	codes := make([]EnrollmentCodeListItem, 0, len(rows))
	for _, row := range rows {
		var usedAt *string
		if row.UsedAt != nil {
			v := row.UsedAt.Format(time.RFC3339)
			usedAt = &v
		}
		codes = append(codes, EnrollmentCodeListItem{
			ID:        row.ID,
			CreatedAt: row.CreatedAt.Format(time.RFC3339),
			ExpiresAt: row.ExpiresAt.Format(time.RFC3339),
			UsedAt:    usedAt,
		})
	}
	return &ListEnrollmentCodesResponse{Codes: codes}, nil
}

// RevokeEnrollmentCode supprime un code d'enrôlement avant son utilisation.
// 409 si déjà utilisé, 404 si introuvable ou déjà expiré (un code expiré
// n'a plus d'existence actionnable côté back-office).
func (s *Service) RevokeEnrollmentCode(ctx context.Context, merchantID, codeID string) error {
	code, err := s.repo.GetEnrollmentCodeByID(ctx, merchantID, codeID)
	if err != nil {
		return err
	}
	if code == nil {
		return models.ErrKioskEnrollmentCodeNotFound
	}
	if code.UsedAt != nil {
		return models.ErrKioskEnrollmentCodeAlreadyUsed
	}
	if time.Now().UTC().After(code.ExpiresAt) {
		return models.ErrKioskEnrollmentCodeNotFound
	}

	return s.repo.DeleteEnrollmentCode(ctx, code.ID)
}

// GetSettings récupère les paramètres Kiosk d'un merchant (valeurs par
// défaut si jamais configurés).
func (s *Service) GetSettings(ctx context.Context, merchantID string) (*KioskSettingsResponse, error) {
	row, err := s.repo.GetKioskSettings(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	return s.settingsResponse(ctx, merchantID, row)
}

// GetSettingsForKiosk — GET /kiosk/settings : mêmes paramètres que
// GetSettings, sauf card_payment_enabled qui reflète la disponibilité
// effective de la carte (false si fermée depuis le POS aujourd'hui). Le
// back-office continue de lire et d'éditer la valeur brute via GetSettings.
// Une borne d'une version antérieure respecte donc la fermeture sans mise à
// jour (au prochain rechargement de ses paramètres).
func (s *Service) GetSettingsForKiosk(ctx context.Context, merchantID string) (*KioskSettingsResponse, error) {
	row, err := s.repo.GetKioskSettings(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	closed, err := s.cardPaymentClosedNow(ctx, merchantID, row)
	if err != nil {
		return nil, err
	}
	resp, err := s.settingsResponse(ctx, merchantID, row)
	if err != nil {
		return nil, err
	}
	if closed {
		resp.CardPaymentEnabled = false
	}
	resp.AudienceEnabled = audienceEnabled
	// Les médias ne sont envoyés que si le ruban est activé : inutile de faire
	// télécharger à une borne des visuels qu'elle n'affichera pas.
	if row.MarketingRibbonEnabled {
		resp.MarketingRibbon.Media = s.marketingMediaForKiosk(ctx, merchantID, row)
	}
	return resp, nil
}

func (s *Service) settingsResponse(ctx context.Context, merchantID string, row *KioskSettingsRow) (*KioskSettingsResponse, error) {
	// terminal_location_id vit dans stripe_accounts (pas kiosk_settings) : lu à
	// part, null si Terminal non activé pour ce merchant — jamais une erreur.
	terminalLocationID, err := s.repo.GetTerminalLocationID(ctx, merchantID)
	if err != nil {
		return nil, err
	}

	return &KioskSettingsResponse{
		FulfillmentDineIn:    row.FulfillmentDineIn,
		FulfillmentTakeAway:  row.FulfillmentTakeAway,
		ForceFulfillmentType: row.ForceFulfillmentType,
		PagerNumberRequired:  row.PagerNumberRequired,
		ShowAllergens:        row.ShowAllergens,
		InactivityTimeoutSec: row.InactivityTimeoutSec,
		UpsellEnabled:        row.UpsellEnabled,
		PayAtCounterEnabled:  row.PayAtCounterEnabled,
		CardPaymentEnabled:   row.CardPaymentEnabled,
		ShowPromoBadge:       row.ShowPromoBadge,
		LogoURL:              row.LogoURL,
		IdleImageURL:         row.IdleImageURL,
		IdleVideoURL:         row.IdleVideoURL,
		PrimaryColor:         row.PrimaryColor,
		MarketingRibbon: MarketingRibbonResponse{
			Enabled:                row.MarketingRibbonEnabled,
			DefaultDurationSeconds: marketingDefaultDuration(row),
			Media:                  []MarketingMediaResponse{},
		},
		BusinessName:       row.BusinessName,
		Currency:           row.Currency,
		Slug:               row.Slug,
		TerminalLocationID: terminalLocationID,
	}, nil
}

// GetDiscounts liste les promotions actives du merchant, valides à l'instant
// présent. La liste Discounts (bandeau promo) n'est pas filtrée par type de
// commande : GET /kiosk/discounts est aussi appelé depuis l'écran d'accueil,
// avant tout choix client. orderType ("IN"/"TAKE_AWAY", "" si inconnu) ne
// sert qu'au calcul de PromoProducts (badge promo des cartes produit).
func (s *Service) GetDiscounts(ctx context.Context, merchantID, orderType string) (*KioskDiscountsResponse, error) {
	tz, err := s.repo.GetMerchantTimezone(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	now := time.Now().In(helpers.MerchantLocation(ctx, tz))

	discounts, err := s.repo.GetDiscounts(ctx, merchantID, "", now)
	if err != nil {
		return nil, err
	}
	if discounts == nil {
		discounts = []KioskDiscount{}
	}

	discountIDs := make([]string, 0, len(discounts))
	for _, d := range discounts {
		discountIDs = append(discountIDs, d.DiscountID)
	}
	productsByDiscount, err := s.repo.GetDiscountProductIDs(ctx, discountIDs)
	if err != nil {
		return nil, err
	}

	return &KioskDiscountsResponse{
		Discounts:     discounts,
		PromoProducts: promoProducts(discounts, productsByDiscount, orderType),
	}, nil
}

// promoProducts retourne les produits à badger avec le titre de leur
// promotion, selon les mêmes règles d'éligibilité que orders.applyDiscounts :
//   - promotion automatique uniquement (discount_code NULL) : une remise sur
//     code ne s'applique pas sans saisie, le prix affiché ne baisse pas ;
//   - type de commande compatible (discount_order_type vide = tous) ;
//   - promotion ciblant des produits (discounts_products) : une remise sur
//     tout le panier concernerait tous les produits, le bandeau promo s'en
//     charge déjà.
//
// Un produit visé par plusieurs promotions porte la première dans l'ordre de
// discounts (prefered_order, priorité du pricing).
//
// Le badge signale une promotion en cours sur le produit, pas une remise
// garantie (minimum de commande, quantité, options) : le prix final reste
// celui calculé par le serveur au pricing.
func promoProducts(discounts []KioskDiscount, productsByDiscount map[string][]string, orderType string) []KioskPromoProduct {
	seen := make(map[string]bool)
	result := []KioskPromoProduct{}
	for _, d := range discounts {
		if !d.Available || d.DiscountCode != nil {
			continue
		}
		if orderType != "" && d.DiscountOrderType != "" && !strings.Contains(d.DiscountOrderType, orderType) {
			continue
		}
		for _, productID := range productsByDiscount[d.DiscountID] {
			if !seen[productID] {
				seen[productID] = true
				result = append(result, KioskPromoProduct{
					ProductID:    productID,
					DiscountID:   d.DiscountID,
					DiscountName: d.DiscountName,
				})
			}
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ProductID < result[j].ProductID })
	return result
}

// UpdateSettings applique un patch partiel sur les paramètres Kiosk du
// merchant (les champs nil ne sont pas modifiés).
func (s *Service) UpdateSettings(ctx context.Context, merchantID string, req UpdateKioskSettingsRequest) (*KioskSettingsResponse, error) {
	current, err := s.repo.GetKioskSettings(ctx, merchantID)
	if err != nil {
		return nil, err
	}

	if req.FulfillmentDineIn != nil {
		current.FulfillmentDineIn = *req.FulfillmentDineIn
	}
	if req.FulfillmentTakeAway != nil {
		current.FulfillmentTakeAway = *req.FulfillmentTakeAway
	}
	if req.ForceFulfillmentType != nil {
		current.ForceFulfillmentType = req.ForceFulfillmentType
	}
	if req.PagerNumberRequired != nil {
		current.PagerNumberRequired = *req.PagerNumberRequired
	}
	if req.ShowAllergens != nil {
		current.ShowAllergens = *req.ShowAllergens
	}
	if req.InactivityTimeoutSec != nil {
		current.InactivityTimeoutSec = *req.InactivityTimeoutSec
	}
	if req.UpsellEnabled != nil {
		current.UpsellEnabled = *req.UpsellEnabled
	}
	if req.PayAtCounterEnabled != nil {
		current.PayAtCounterEnabled = *req.PayAtCounterEnabled
	}
	if req.CardPaymentEnabled != nil {
		current.CardPaymentEnabled = *req.CardPaymentEnabled
	}
	if req.ShowPromoBadge != nil {
		current.ShowPromoBadge = *req.ShowPromoBadge
	}
	if req.PrimaryColor != nil {
		if err := validatePrimaryColor(req.PrimaryColor); err != nil {
			return nil, err
		}
		current.PrimaryColor = req.PrimaryColor
	}

	marketingChanged := false
	if req.MarketingRibbonEnabled != nil {
		current.MarketingRibbonEnabled = *req.MarketingRibbonEnabled
		marketingChanged = true
	}
	if req.MarketingDefaultDurationSeconds != nil {
		if !validMarketingDuration(*req.MarketingDefaultDurationSeconds) {
			return nil, models.ErrKioskSettingsInvalid
		}
		current.MarketingDefaultDurationSeconds = *req.MarketingDefaultDurationSeconds
		marketingChanged = true
	}

	if err := s.repo.UpsertSettings(ctx, current); err != nil {
		return nil, err
	}
	if marketingChanged {
		s.notifyMarketingChanged(merchantID)
	}

	return s.GetSettings(ctx, merchantID)
}

// validatePrimaryColor n'accepte que nil ou un hex couleur #RRGGBB —
// logo_url/idle_image_url ne passent jamais par UpdateSettings (voir
// UpdateKioskSettingsRequest), donc aucune validation équivalente n'est
// nécessaire ici pour ces champs.
var hexColorPattern = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

func validatePrimaryColor(color *string) error {
	if color == nil {
		return nil
	}
	if !hexColorPattern.MatchString(*color) {
		return models.ErrKioskInvalidColor
	}
	return nil
}

// SetLogoURL persiste l'URL du logo après upload R2 (voir AdminHandler) —
// upsert sur kiosk_settings, mêmes valeurs par défaut que GetSettings pour
// les champs non encore configurés.
func (s *Service) SetLogoURL(ctx context.Context, merchantID, url string) (*KioskSettingsResponse, error) {
	current, err := s.repo.GetKioskSettings(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	current.LogoURL = &url
	if err := s.repo.UpsertSettings(ctx, current); err != nil {
		return nil, err
	}
	return s.GetSettings(ctx, merchantID)
}

// SetIdleImageURL persiste l'URL de l'image de veille après upload R2.
func (s *Service) SetIdleImageURL(ctx context.Context, merchantID, url string) (*KioskSettingsResponse, error) {
	current, err := s.repo.GetKioskSettings(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	current.IdleImageURL = &url
	if err := s.repo.UpsertSettings(ctx, current); err != nil {
		return nil, err
	}
	return s.GetSettings(ctx, merchantID)
}

// SetIdleVideoURL persiste l'URL de la vidéo de veille après upload R2.
func (s *Service) SetIdleVideoURL(ctx context.Context, merchantID, url string) (*KioskSettingsResponse, error) {
	current, err := s.repo.GetKioskSettings(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	current.IdleVideoURL = &url
	if err := s.repo.UpsertSettings(ctx, current); err != nil {
		return nil, err
	}
	return s.GetSettings(ctx, merchantID)
}

// ClearIdleVideoURL retire la vidéo de veille des settings (champ mis à NULL).
func (s *Service) ClearIdleVideoURL(ctx context.Context, merchantID string) (*KioskSettingsResponse, error) {
	current, err := s.repo.GetKioskSettings(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	current.IdleVideoURL = nil
	if err := s.repo.UpsertSettings(ctx, current); err != nil {
		return nil, err
	}
	return s.GetSettings(ctx, merchantID)
}

// ---- Incrément 2 : menu, upsell, pricing, commandes ----

// GetMenu retourne le menu filtré sur is_available_on_kiosk, avec un ETag
// (MD5 du JSON sérialisé) permettant au handler de répondre 304 sur un
// If-None-Match identique.
//
// orderType (IN/TAKE_AWAY) adapte le prix affiché par produit — même
// vocabulaire et même principe que scannorder.ComputeGetMenu avec son
// paramètre deliveryType (internal/modules/scannorder/service.go), reçu
// directement depuis la query string sans traduction intermédiaire (à la
// différence de Pricing/CreateOrder qui restent sur le vocabulaire
// IN/TAKE_AWAY propre au Kiosk, traduit via kioskFulfillmentToOrderType).
// Une valeur absente ou inconnue ne fait pas échouer la requête : elle est
// normalisée en TAKE_AWAY (normalizeKioskOrderType, avant la clé de cache et
// l'ETag) ; le menu Kiosk n'a pas de notion de DELIVERY. orderType filtre
// aussi les produits indisponibles pour le mode (available_in /
// available_take_away) — docs/ORDER_TYPE_AVAILABILITY.md.
//
// La réponse est cachée dans Redis par merchantID + orderType (ETag inclus —
// le flux 304/If-None-Match du handler reste fonctionnel sur un hit), même
// pattern que scannorder.GetMenu. Invalidation active à chaque mutation du
// menu via redis.Client.InvalidateMerchantMenuCaches, TTL en filet de
// sécurité.
//
// Les produits hors créneau (disponibilités horaires) sont lus à chaque
// requête, jamais depuis le cache : leur empreinte suffixe la clé Redis, de
// sorte qu'un changement de créneau (ou d'une disponibilité dans le
// back-office) produit immédiatement un autre menu et un autre ETag, sans
// attendre le TTL.
func (s *Service) GetMenu(ctx context.Context, merchantID, orderType string) (*KioskMenuResponse, error) {
	orderType = normalizeKioskOrderType(orderType)
	unavailable, err := s.unavailableProductsNow(ctx, merchantID)
	if err != nil {
		return nil, err
	}

	// Si Redis est absent, direct BDD
	if s.redis == nil {
		return s.computeGetMenu(ctx, merchantID, orderType, unavailable)
	}

	log := logger.FromContext(ctx)
	cacheKey := fmt.Sprintf("%s%s:%s:%s", models.KioskMerchantMenu, merchantID, orderType, availabilities.UnavailabilityFingerprint(unavailable))

	// --- ÉTAPE 1 : Chercher dans Redis ---
	if cached, found := s.redis.Get(ctx, cacheKey); found {
		var menu KioskMenuResponse
		if err := json.Unmarshal([]byte(cached), &menu); err == nil {
			log.Info(fmt.Sprintf("🧠📖 Kiosk menu (%s) found in Redis cache 📖🧠", orderType))
			return &menu, nil
		}
	}

	log.Info(fmt.Sprintf("🧠🚫 Kiosk menu (%s) not found in Redis cache 🚫🧠", orderType))

	// --- ÉTAPE 2 : Appel BDD (calcul lourd) ---
	menu, err := s.computeGetMenu(ctx, merchantID, orderType, unavailable)
	if err != nil {
		return nil, err
	}

	// --- ÉTAPE 3 : Stocker dans Redis ---
	if serialized, err := json.Marshal(menu); err == nil {
		if saved := s.redis.Set(ctx, cacheKey, string(serialized), models.ScannorderKioskMerchantMenuTTL); !saved {
			log.Warn("Warning Redis Set (Kiosk menu): save failed")
		} else {
			log.Info("🧠📌 Kiosk menu saved in Redis cache 📌🧠")
		}
	}

	return menu, nil
}

func (s *Service) computeGetMenu(ctx context.Context, merchantID, orderType string, unavailable map[string]string) (*KioskMenuResponse, error) {
	rawMenu, err := s.menuService.GetMenuFromMerchantIdWithMarketing(ctx, merchantID)
	if err != nil {
		return nil, err
	}

	availability, err := s.repo.GetKioskProductAvailabilityMap(ctx, merchantID)
	if err != nil {
		return nil, err
	}

	categories := make([]KioskCategory, 0, len(rawMenu.ProductsTypes))
	for _, pt := range rawMenu.ProductsTypes {

		// Filtre is_available_on_kiosk + disponibilités horaires AVANT le
		// retrait des catégories vides : une catégorie dont tous les produits
		// sont hors créneau disparaît du menu.
		products := flattenKioskProducts(pt.Products, availability, unavailable, orderType)
		if len(products) == 0 {
			continue
		}

		categoryID := ""
		if pt.CategoryID != nil {
			categoryID = *pt.CategoryID
		}
		categoryImageURL := ""
		if pt.ImageURL != nil {
			categoryImageURL = *pt.ImageURL
		}

		categories = append(categories, KioskCategory{
			ID:        categoryID,
			Name:      pt.CategoryName,
			SortOrder: pt.Order,
			ImageURL:  categoryImageURL,
			Available: pt.Available,
			Products:  products,
		})
	}

	resp := &KioskMenuResponse{Categories: categories}
	// orderType préfixe le hash : deux modes dont les prix seraient identiques
	// produiraient sinon le même ETag, ce qui reste correct (contenu réellement
	// identique) mais on le rend explicite pour ne jamais dépendre de cette
	// coïncidence.
	if serialized, err := json.Marshal(categories); err == nil {
		sum := md5.Sum(append([]byte(orderType+"|"), serialized...))
		resp.ETag = fmt.Sprintf("%x", sum)
	}

	return resp, nil
}

// flattenKioskProducts reproduit la logique de scannorder.ComputeGetMenu :
// un groupe de produits non disponible est remplacé par ses sous-produits
// disponibles, sauf qu'ici la disponibilité regardée est is_available_on_kiosk
// (table products, colonne dédiée — migration 038) au lieu de
// is_available_on_sno. Implémenté ici plutôt que dans menuService pour ne
// jamais modifier ce module existant (voir docs/KIOSK_DECISIONS.md).
//
// unavailable (produits hors créneau horaire) est appliqué en plus : un
// produit ou un groupe hors créneau est retiré avec tous ses sous-produits.
// La disponibilité du mode orderType (déjà normalisé) est combinée à
// is_available_on_kiosk, comme dans scannorder.ComputeGetMenu.
//
// Le statut ne retire aucun produit ici, à la différence de ScanNOrder :
// not_available et out_of_stock restent listés avec available=false (carte
// grisée « Indisponible », voir isKioskProductOrderable). removed_from_menu est
// déjà exclu par menuService.
func flattenKioskProducts(products []models.ProductEntry, availability map[string]bool, unavailable map[string]string, orderType string) []KioskProduct {
	out := make([]KioskProduct, 0, len(products))

	var toAdd []models.ProductEntry
	for _, p := range products {
		if _, outOfSchedule := unavailable[p.ProductID]; outOfSchedule {
			continue
		}
		isGroup := p.IsProductGroup != nil && *p.IsProductGroup
		if !isGroup && availability[p.ProductID] && p.IsAvailableForOrderType(orderType) {
			out = append(out, mapProductEntryToKioskProduct(&p, orderType))
			continue
		}
		if len(p.SubProducts) > 0 {
			toAdd = append(toAdd, p.SubProducts...)
		}
	}

	for _, sp := range toAdd {
		if _, outOfSchedule := unavailable[sp.ProductID]; outOfSchedule {
			continue
		}
		if availability[sp.ProductID] && sp.IsAvailableForOrderType(orderType) {
			out = append(out, mapProductEntryToKioskProduct(&sp, orderType))
		}
	}

	return out
}

// normalizeKioskOrderType ramène le mode Kiosk à IN ou TAKE_AWAY. DINE_IN
// (vocabulaire fulfillment_type du pricing) vaut IN ; absent, inconnu ou
// DELIVERY (inexistant sur borne) → TAKE_AWAY, pour que les anciennes
// versions de l'app qui n'envoient pas le mode continuent de fonctionner.
func normalizeKioskOrderType(orderType string) string {
	if strings.EqualFold(strings.TrimSpace(orderType), "DINE_IN") {
		return models.OrderTypeIn
	}
	return models.NormalizeOrderType(orderType, models.OrderTypeIn, models.OrderTypeTakeAway)
}

// unavailableProductsNow retourne les produits du merchant hors créneau
// horaire à l'instant présent (product_id → nom).
func (s *Service) unavailableProductsNow(ctx context.Context, merchantID string) (map[string]string, error) {
	return s.availabilities.GetUnavailableProductsAt(ctx, merchantID, time.Now())
}

// cleanProductPricesForKiosk adapte le prix affiché au mode de commande Kiosk,
// même principe que scannorder.cleanProductPricesForSNO (internal/modules/
// scannorder/service.go) mais sans DELIVERY (inexistant sur Kiosk) et sans
// déréférencer un pointeur nil : si PriceTakeAway n'est pas configuré pour ce
// produit, on garde le prix de base (DINE_IN/"IN") plutôt que de paniquer.
func cleanProductPricesForKiosk(p *models.ProductEntry, orderType string) {
	if orderType == models.OrderTypeTakeAway && p.PriceTakeAway != nil {
		p.Price = *p.PriceTakeAway
	}
}

// isKioskProductOrderable indique si le statut du produit et de ses composants
// permet de le commander. Même règle que orders.GetUnavailableProducts, qui
// bloque le panier : sans elle, le client ne découvrirait la rupture qu'au
// panier. Un statut vide (non chargé par l'appelant) n'est pas bloquant.
func isKioskProductOrderable(p *models.ProductEntry) bool {
	switch strings.ToLower(strings.TrimSpace(p.Status)) {
	case "", "available", "1":
	default:
		return false
	}
	for _, c := range p.Components {
		switch c.Status {
		case "0", "out_of_stock", "not_available":
			return false
		}
	}
	return true
}

// Note historique (bug corrigé) : GetUpsellSuggestions exposait auparavant
// SuggestedItem.Product — un models.ProductEntry brut, seulement débarrassé
// de quelques champs internes/sensibles (ex-cleanProductForKiosk), jamais
// converti en KioskProduct — directement au client Kiosk. Product.fromJson
// côté Flutter attend le contrat KioskProduct (id/price_cents/
// available_on_kiosk), pas la forme ProductEntry (product_id/price, pas
// d'available_on_kiosk) : la conversion levait systématiquement une
// exception dès le premier champ, avalée silencieusement côté app — l'upsell
// ne s'affichait jamais. Toujours passer par mapProductEntryToKioskProduct
// ci-dessous, jamais exposer models.ProductEntry tel quel à un client.
func mapProductEntryToKioskProduct(p *models.ProductEntry, orderType string) KioskProduct {
	cleanProductPricesForKiosk(p, orderType)

	description := ""
	if p.Description != nil {
		description = *p.Description
	}
	imageURL := ""
	if p.ImageURL != nil {
		imageURL = *p.ImageURL
	}
	available := (p.Available == nil || *p.Available) && isKioskProductOrderable(p)

	allergens := make([]string, 0, len(p.Allergens))
	allergenDetails := make([]KioskAllergen, 0, len(p.Allergens))
	for _, a := range p.Allergens {
		allergens = append(allergens, a.Name)
		allergenDetails = append(allergenDetails, KioskAllergen{
			ID: a.ID, Name: a.Name, Code: a.Code, Icon: a.Icon, Color: a.Color,
		})
	}
	tags := make([]string, 0, len(p.Tags))
	tagDetails := make([]KioskTag, 0, len(p.Tags))
	for _, t := range p.Tags {
		tags = append(tags, t.Name)
		tagDetails = append(tagDetails, KioskTag{ID: t.ID, Name: t.Name, Color: t.Color})
	}
	components := make([]KioskProductComponent, 0, len(p.Components))
	for _, c := range p.Components {
		components = append(components, KioskProductComponent{ID: c.ComponentID, Name: c.Name})
	}

	var modifierGroups []KioskModifierGroup
	for _, attr := range p.Configuration.Attributes {
		options := make([]KioskModifierOption, 0, len(attr.Options))
		for _, opt := range attr.Options {
			imageURL := ""
			if opt.ImageURL != nil {
				imageURL = *opt.ImageURL
			}
			options = append(options, KioskModifierOption{
				ID:                      opt.ID,
				Title:                   opt.Title,
				ImageURL:                imageURL,
				ExtraPrice:              opt.ExtraPrice,
				MaxQuantity:             opt.MaxQuantity,
				ConfigurableAttributeID: attr.ID,
				Selected:                opt.Selected,
			})
		}
		modifierGroups = append(modifierGroups, KioskModifierGroup{
			ID:            attr.ID,
			Title:         attr.Title,
			MinOptions:    attr.MinOptions,
			MaxOptions:    attr.MaxOptions,
			AttributeType: attr.AttributeType,
			Options:       options,
		})
	}

	return KioskProduct{
		ID:                 p.ProductID,
		Name:               p.Name,
		Description:        description,
		PriceCents:         p.Price,
		PriceTakeAwayCents: p.PriceTakeAway,
		ImageURL:           imageURL,
		Available:          available,
		AvailableOnKiosk:   true,
		Allergens:          allergens,
		AllergenDetails:    allergenDetails,
		Tags:               tags,
		TagDetails:         tagDetails,
		ModifierGroups:     modifierGroups,
		IsPopular:          p.IsPopular,
		TVARate:            p.TVARate,
		// MaxQuantity : ProductEntry (internal/models/menu_models.go) n'a pas
		// de limite de quantité par produit côté commande — seul
		// ConfigurableOption.MaxQuantity existe (limite par option d'un
		// modificateur, déjà porté par KioskModifierOption.MaxQuantity).
		// Champ laissé nil tant qu'aucune colonne DB n'existe pour ça.
		MaxQuantity:  nil,
		DisplayOrder: p.DisplayOrder,
		Status:       p.Status,
		Components:   components,
	}
}

// GetProduct retourne le détail d'un produit, en rejetant explicitement les
// produits désactivés sur la borne (is_available_on_kiosk = FALSE), hors
// créneau horaire ou indisponibles pour le mode, même s'ils existent et sont visibles sur d'autres canaux. orderType (IN/
// TAKE_AWAY) suit la même convention que GetMenu — voir son commentaire pour
// le détail (équivalent du paramètre order_type de scannorder.GetProduct).
func (s *Service) GetProduct(ctx context.Context, merchantID, productID, orderType string) (*KioskProduct, error) {
	orderType = normalizeKioskOrderType(orderType)
	available, err := s.repo.GetAvailableKioskProductIDs(ctx, merchantID, orderType, []string{productID})
	if err != nil {
		return nil, err
	}
	if !available[productID] {
		return nil, models.ErrKioskProductUnavailable
	}
	unavailable, err := s.unavailableProductsNow(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	if _, outOfSchedule := unavailable[productID]; outOfSchedule {
		return nil, models.ErrKioskProductUnavailable
	}

	product, err := s.menuService.GetProductFromMerchantId(ctx, merchantID, productID)
	if err != nil {
		return nil, err
	}
	if product == nil {
		return nil, models.ErrKioskProductNotFound
	}

	mapped := mapProductEntryToKioskProduct(product, orderType)
	return &mapped, nil
}

// GetUpsellSuggestions délègue au service Apriori existant (upsell.Service,
// même moteur que orders.GetUpsell/scannorder.PostUpsell) puis filtre
// is_available_on_kiosk, les disponibilités horaires et l'appartenance au
// panier en cours, avant de plafonner à 3 suggestions. Réponse alignée sur /orders/upsell (POS) :
// *upsell.UpsellResult sérialisé directement, suggestions comprises — plus
// de DTO Kiosk dédié (voir docs/KIOSK_DECISIONS.md, homogénéisation upsell).
// fulfillmentType (IN/TAKE_AWAY) vient de KioskUpsellRequest.OrderType ;
// absent chez les anciennes versions de l'app → TAKE_AWAY (prix et filtre de
// disponibilité du mode), sans erreur.
func (s *Service) GetUpsellSuggestions(ctx context.Context, merchantID string, cartProductIDs []string, fulfillmentType string) (*KioskUpsellResult, error) {
	fulfillmentType = normalizeKioskOrderType(fulfillmentType)
	if len(cartProductIDs) == 0 {
		return &KioskUpsellResult{Suggestions: []KioskUpsellSuggestion{}, Source: upsell.SourceDisabled}, nil
	}

	cartProducts := make([]models.ProductEntry, 0, len(cartProductIDs))
	inCart := make(map[string]bool, len(cartProductIDs))
	for _, id := range cartProductIDs {
		qty := 1
		cartProducts = append(cartProducts, models.ProductEntry{ProductID: id, Quantity: &qty})
		inCart[id] = true
	}

	result, err := s.upsellService.GenerateUpsell(ctx, merchantID, cartProducts, fulfillmentType, upsell.ChannelKiosk)
	if err != nil {
		return &KioskUpsellResult{Suggestions: []KioskUpsellSuggestion{}, Source: "error_fallback"}, nil
	}

	candidateIDs := make([]string, 0, len(result.Suggestions))
	for _, sugg := range result.Suggestions {
		if !inCart[sugg.ProductID] {
			candidateIDs = append(candidateIDs, sugg.ProductID)
		}
	}

	available, err := s.repo.GetAvailableKioskProductIDs(ctx, merchantID, fulfillmentType, candidateIDs)
	if err != nil {
		return nil, err
	}
	unavailable, err := s.unavailableProductsNow(ctx, merchantID)
	if err != nil {
		return nil, err
	}

	// Pas de plafond propre à la borne : elle affiche autant de suggestions que
	// upsell_max_items (docs/UPSELL_COMPLETION.md, D8). Les filtres ci-dessous
	// sont un filet de sécurité : le moteur exclut déjà les produits hors
	// borne et hors créneau (D9), mais un résultat en cache peut dater de
	// jusqu'à 30 minutes.
	suggestions := make([]KioskUpsellSuggestion, 0, len(result.Suggestions))
	for _, sugg := range result.Suggestions {
		if _, outOfSchedule := unavailable[sugg.ProductID]; outOfSchedule {
			continue
		}
		if inCart[sugg.ProductID] || !available[sugg.ProductID] || sugg.Product == nil {
			continue
		}

		// mapProductEntryToKioskProduct applique aussi le collapse de prix
		// selon fulfillmentType : Price ci-dessous reprend le même prix
		// converti (plutôt que sugg.Price, celui posé par le moteur upsell à
		// la génération, non conscient du fulfillmentType) — une seule
		// source de vérité pour le prix affiché entre le champ racine et
		// product.price_cents, cohérent même une fois fulfillmentType
		// effectivement transmis par le client (dette documentée plus haut).
		kioskProduct := mapProductEntryToKioskProduct(sugg.Product, fulfillmentType)
		suggestions = append(suggestions, KioskUpsellSuggestion{
			ProductID: sugg.ProductID,
			Name:      sugg.Name,
			Price:     kioskProduct.PriceCents,
			ImageURL:  sugg.ImageURL,
			Product:   &kioskProduct,
		})
	}

	return &KioskUpsellResult{SuggestionID: result.SuggestionID, Suggestions: suggestions, Source: result.Source}, nil
}

// kioskFulfillmentToOrderType traduit le fulfillment_type Kiosk
// (DINE_IN/TAKE_AWAY) vers order_type ("IN"/"TAKE_AWAY"), la convention déjà
// utilisée par scannorder/orders. Distinct de orders.fulfillment_type
// (DELIVERY_BY_RESTAURANT, etc.), qui ne concerne que la livraison.
func kioskFulfillmentToOrderType(fulfillmentType string) (string, error) {
	switch fulfillmentType {
	case "DINE_IN":
		return "IN", nil
	case "TAKE_AWAY":
		return "TAKE_AWAY", nil
	default:
		return "", models.ErrKioskFulfillmentTypeInvalid
	}
}

// checkFulfillmentEnabled vérifie que le mode demandé est activé dans
// kiosk_settings pour ce merchant. orderType est déjà la valeur traduite
// ("IN"/"TAKE_AWAY", voir kioskFulfillmentToOrderType), pas le vocabulaire
// kiosk brut — pour rester cohérent avec models.OrderRequest.OrderType, seul
// champ que le service manipule désormais.
func checkFulfillmentEnabled(settings *KioskSettingsRow, orderType string) error {
	switch orderType {
	case "IN":
		if !settings.FulfillmentDineIn {
			return models.ErrKioskFulfillmentTypeDisabled
		}
	case "TAKE_AWAY":
		if !settings.FulfillmentTakeAway {
			return models.ErrKioskFulfillmentTypeDisabled
		}
	default:
		return models.ErrKioskFulfillmentTypeInvalid
	}
	return nil
}

// validateKioskProductAvailability vérifie que chaque produit du panier a
// is_available_on_kiosk = TRUE, est disponible pour le mode orderType
// (available_in / available_take_away, TAKE_AWAY si absent) et n'est pas hors
// créneau horaire. C'est une
// règle métier propre au canal Kiosk (un produit peut être vendable en
// salle/POS mais désactivé sur la borne), distincte du calcul de prix : on ne
// fait que filtrer, jamais recalculer un prix ou une TVA (laissé entièrement
// à ordersService.ComputePricing). Couvre aussi le panier composé juste avant
// la fin d'un créneau et validé juste après.
func (s *Service) validateKioskProductAvailability(ctx context.Context, merchantID, orderType string, products []models.OrderProductPayload) error {
	if len(products) == 0 {
		return models.ErrCartEmpty
	}

	productIDs := make([]string, 0, len(products))
	for _, p := range products {
		if p.Quantity <= 0 {
			return models.ErrInvalidInput
		}
		productIDs = append(productIDs, p.ProductID)
	}

	available, err := s.repo.GetAvailableKioskProductIDs(ctx, merchantID, normalizeKioskOrderType(orderType), productIDs)
	if err != nil {
		return err
	}
	unavailable, err := s.unavailableProductsNow(ctx, merchantID)
	if err != nil {
		return err
	}
	for _, id := range productIDs {
		if _, outOfSchedule := unavailable[id]; outOfSchedule || !available[id] {
			return models.ErrKioskProductUnavailable
		}
	}
	return nil
}

// ComputePricing prévisualise le total d'un panier (écran borne avant
// validation), sans créer de commande. Délègue entièrement à
// ordersService.ComputePricing — même contrat (models.PricingRequest /
// models.PricingResponse) que scannorder.GetPricingSNO. Seul ajout
// kiosk-spécifique : le filtre is_available_on_kiosk + disponibilités
// horaires (validateKioskProductAvailability).
func (s *Service) ComputePricing(ctx context.Context, req *models.PricingRequest) (*models.PricingResponse, error) {
	if req.Order == nil {
		return nil, models.ErrInvalidInput
	}
	if err := s.validateKioskProductAvailability(ctx, req.MerchantID, req.Order.OrderType, req.Order.Products); err != nil {
		return nil, err
	}

	req.Channel = models.ChannelKiosk
	return s.ordersService.ComputePricing(ctx, req)
}

// mapMerchantApprovalToKioskStatus traduit l'état d'une commande Kiosk en un
// statut lisible côté borne. Depuis l'homogénéisation merchant_approval =
// "ACCEPTED" immédiat pour toute commande Kiosk (carte ET comptoir, voir
// docs/KIOSK_DECISIONS.md), l'attente de paiement carte n'est plus visible
// sur merchant_approval — elle est portée par brand_status
// ("PENDING_CARD_PAYMENT" jusqu'à confirmation Terminal). Ce champ est donc
// vérifié en priorité, avant le switch sur merchant_approval.
//
// Le cas models.MerchantApprovalPendingCardPayment est conservé en fallback
// dans le switch pour les commandes déjà en base avant ce déploiement (créées
// par l'ancien code, merchant_approval="PENDING_CARD_PAYMENT" et
// brand_status="PENDING" par défaut) — sans ce fallback, une commande en
// transit au moment du déploiement serait mappée à tort sur "accepted".
//
// "pending_counter_payment" n'est PAS une nouvelle valeur stockée en base :
// c'est le nom Kiosk de la valeur existante "PENDING_APPROVAL" (voir
// docs/KIOSK_DECISIONS.md, incrément 2).
func mapMerchantApprovalToKioskStatus(order *models.Order) string {
	if order.State != nil && (*order.State == "CLOSED" || *order.State == "DONE") {
		return "closed"
	}
	if order.BrandStatus != nil && *order.BrandStatus == "PENDING_CARD_PAYMENT" {
		return "pending_card_payment"
	}
	switch order.MerchantApproval {
	case models.MerchantApprovalPendingApproval:
		return "pending_counter_payment"
	case models.MerchantApprovalPendingCardPayment: // fallback rétrocompat, voir doc ci-dessus
		return "pending_card_payment"
	case "ACCEPTED":
		return "accepted"
	default:
		return strings.ToLower(order.MerchantApproval)
	}
}

// isKioskCardPending indique si une commande Kiosk attend encore une
// confirmation de paiement carte. Source de vérité : brand_status =
// "PENDING_CARD_PAYMENT" (posé par CreateOrder, confirmé dès l'autorisation
// par stripe.StripeWebhookService.confirmTerminalPayment, déclenché par
// payment_intent.amount_capturable_updated — pas par la capture réelle,
// différée, voir docs/KIOSK_DECISIONS.md). Le fallback
// sur merchant_approval couvre les commandes créées par l'ancien code avant
// ce déploiement (merchant_approval="PENDING_CARD_PAYMENT",
// brand_status="PENDING") — même rationale que mapMerchantApprovalToKioskStatus.
func isKioskCardPending(order *models.Order) bool {
	if order.BrandStatus != nil && *order.BrandStatus == "PENDING_CARD_PAYMENT" {
		return true
	}
	return order.MerchantApproval == models.MerchantApprovalPendingCardPayment
}

// Modes de paiement acceptés par CreateOrder (champ payment_method du body).
const (
	kioskPaymentMethodCounter = "pay_at_counter"
	kioskPaymentMethodCard    = "card"
)

// CreateOrder crée une commande borne. merchant_approval = "ACCEPTED" est
// posé immédiatement dans tous les cas (carte ET comptoir) : le kiosk n'a
// jamais d'étape d'acceptation restaurateur, contrairement à scannorder
// (voir docs/KIOSK_DECISIONS.md, section "Bloquant identifié" +
// homogénéisation qui la débloque). L'attente de confirmation carte est
// portée par brand_status, pas par merchant_approval :
//   - "pay_at_counter" (ou vide, rétrocompatible) : comportement inchangé —
//     brand_status suit son défaut existant (setOrderDefaults pose 'PENDING'
//     puisque OnlinePayment=false), encaissement comptoir géré ensuite par
//     ConfirmCounterPayment.
//   - "card" : brand_status = "PENDING_CARD_PAYMENT" (écrit explicitement
//     ici — sans ça, setOrderDefaults appliquerait le même défaut 'PENDING'
//     que pay_at_counter, ce qui ferait apparaître la commande dans la liste
//     de commandes ouvertes AVANT confirmation du paiement carte, voir
//     internal/modules/orders/repository.go GetPendingOrderIDs). Le webhook
//     Stripe (payment_intent.succeeded card_present) fait ensuite transiter
//     brand_status vers "PENDING" — la commande part en cuisine une fois
//     cette transition faite, jamais avant.
//
// Aucun paiement en ligne (OnlinePayment=false, Payments=[]) dans les deux cas :
// le Terminal est encaissé hors bande, pas via un Checkout web. Idempotent via
// idempotencyKey (Redis, TTL 10 min, scope par borne) — transmis par le handler
// depuis le header HTTP "Idempotency-Key". Délègue le calcul de prix et la
// création à ordersService.ComputePricing / ordersLifeCycleSvc.CreateOrder,
// exactement comme scannorder.CreateOrderSNO.
func (s *Service) CreateOrder(ctx context.Context, req *models.RequestObject, kiosk AuthenticatedKiosk, idempotencyKey, paymentMethod string) (*models.CreateOrderResult, error) {
	idemKey := ""
	if idempotencyKey != "" {
		idemKey = fmt.Sprintf("kiosk:idempotency:%s:%s", kiosk.KioskID, idempotencyKey)
		if s.redis != nil {
			if cached, found := s.redis.Get(ctx, idemKey); found {
				var resp models.CreateOrderResult
				if err := json.Unmarshal([]byte(cached), &resp); err == nil {
					return &resp, nil
				}
			}
		}
	}

	settings, err := s.repo.GetKioskSettings(ctx, kiosk.MerchantID)
	if err != nil {
		return nil, err
	}
	if err := checkFulfillmentEnabled(settings, req.Order.OrderType); err != nil {
		return nil, err
	}

	// Le mode de paiement détermine uniquement la gate de configuration à
	// vérifier ici — merchant_approval est désormais toujours "ACCEPTED"
	// (posé plus bas), quel que soit le mode.
	switch paymentMethod {
	case kioskPaymentMethodCard:
		if !settings.CardPaymentEnabled {
			return nil, models.ErrKioskCardPaymentDisabled
		}
		// Fermé depuis le POS : bloque seulement les nouvelles commandes
		// carte, jamais un paiement déjà engagé sur une commande existante
		// (TerminalProcessPayment n'est volontairement pas concerné).
		closed, err := s.cardPaymentClosedNow(ctx, kiosk.MerchantID, settings)
		if err != nil {
			return nil, err
		}
		if closed {
			return nil, models.ErrKioskCardPaymentDisabled
		}
	case "", kioskPaymentMethodCounter:
		if !settings.PayAtCounterEnabled {
			return nil, models.ErrKioskPayAtCounterDisabled
		}
	default:
		return nil, models.ErrKioskPaymentMethodInvalid
	}

	req.MerchantID = kiosk.MerchantID
	if err := s.validateKioskProductAvailability(ctx, kiosk.MerchantID, req.Order.OrderType, req.Order.Products); err != nil {
		return nil, err
	}

	pricing, err := s.ordersService.ComputePricing(ctx, &models.PricingRequest{
		MerchantID: kiosk.MerchantID,
		Channel:    models.ChannelKiosk,
		Order:      &req.Order,
	})
	if err != nil {
		return nil, err
	}
	if pricing.Status != "success" {
		return nil, models.ErrInvalidInput
	}

	orderReq := pricing.OrderRequest.Order
	orderReq.MerchantApproval = "ACCEPTED"
	if paymentMethod == kioskPaymentMethodCard {
		// Écrit explicitement : sans ça, setOrderDefaults appliquerait le
		// défaut 'PENDING' (OnlinePayment=false), identique au comptoir, et
		// la commande apparaîtrait en cuisine avant confirmation du paiement.
		orderReq.BrandStatus = "PENDING_CARD_PAYMENT"
	}
	orderReq.CreatedBy = strPtr(kioskCreatedBy)
	orderReq.CashRegisterId = strPtr(kioskCashRegister)
	orderReq.OnlinePayment = false
	orderReq.IsSNO = false
	orderReq.Payments = []models.PaymentPayload{}

	newOrder, err := s.ordersLifeCycleSvc.CreateOrder(ctx, &models.RequestObject{
		MerchantID:         kiosk.MerchantID,
		Order:              *orderReq,
		UpsellSuggestionID: req.UpsellSuggestionID,
	})
	if err != nil {
		return nil, err
	}
	if newOrder.Status != "success" {
		return nil, models.ErrInvalidInput
	}

	if err := s.repo.SetKioskIDOnOrder(ctx, newOrder.OrderID, kiosk.KioskID); err != nil {
		return nil, err
	}

	if idemKey != "" && s.redis != nil {
		if serialized, err := json.Marshal(newOrder); err == nil {
			s.redis.Set(ctx, idemKey, string(serialized), 10*time.Minute)
		}
	}

	return newOrder, nil
}

func strPtr(s string) *string { return &s }

// ConfirmCounterPayment marque la commande comme encaissée au comptoir : le
// staff vient de prendre le paiement réel (espèces/CB), donc on fait
// transitionner merchant_approval de PENDING_APPROVAL vers ACCEPTED (voir
// OrdersLifeCycleService.SetOrderAccepted — même mécanisme que
// AcceptOrder/POS, appelé directement ici puisque le kiosk est authentifié
// par device, pas par middleware.UserFromContext). Génère ensuite le code de
// retrait et le QR à afficher à l'écran de la borne.
//
// notify contrôle l'envoi de la notification temps réel au POS : elle ne
// doit partir que quand c'est la PREMIÈRE notification exploitable pour cette
// commande. Pour une commande payée directement au comptoir, CreateOrder a
// déjà notifié le POS (merchant_approval="ACCEPTED" dès la création, voir
// orderReq.MerchantApproval plus haut) — renvoyer ici ferait doublonner le
// ticket (cf. docs/decisions.md, bug ticket x2 borne). Pour une commande
// carte basculée vers le comptoir (SwitchToCounterPayment), la notification
// de création avait brand_status="PENDING_CARD_PAYMENT" et a été filtrée
// côté POS (OrderNetworkManager) : celle envoyée ici est alors la seule que
// le POS reçoive jamais, donc SwitchToCounterPayment doit passer notify=true.
func (s *Service) ConfirmCounterPayment(ctx context.Context, orderID string, kiosk AuthenticatedKiosk, notify bool) (*CounterPaymentResponse, error) {
	orders, err := s.ordersService.ComputeGetOrder(ctx, kiosk.MerchantID, orderID)
	if err != nil {
		return nil, err
	}
	if orders == nil || len(orders.Orders) == 0 {
		return nil, models.ErrKioskOrderNotFound
	}
	order := orders.Orders[0]

	if order.MerchantApproval == "PENDING_APPROVAL" {
		if _, err := s.ordersLifeCycleSvc.SetOrderAccepted(ctx, kioskCreatedBy, kiosk.MerchantID, orderID); err != nil {
			return nil, err
		}
		order.MerchantApproval = "ACCEPTED"
	}

	pickupCode := ""
	if order.OrderNum != nil {
		pickupCode = *order.OrderNum
	}

	trackingURL, err := s.orderTrackingURL(ctx, kiosk.MerchantID, &order)
	if err != nil {
		return nil, err
	}
	qrPayload := trackingURL
	if qrPayload == "" {
		qrPayload = fmt.Sprintf("KIOSK:%s:%s", order.OrderID, pickupCode)
	}

	resp := &CounterPaymentResponse{
		OrderID:       order.OrderID,
		DisplayNumber: pickupCode,
		Status:        mapMerchantApprovalToKioskStatus(&order),
		PickupCode:    pickupCode,
		QRPayload:     qrPayload,
	}

	if notify && s.notificationSvc != nil {
		_ = s.notificationSvc.SendNotificationAsync(kiosk.MerchantID, order.OrderID, notification.NotificationTypeOrderUpdate)
	}

	return resp, nil
}

// CancelKioskOrder annule une commande borne tant qu'elle n'est pas encore
// passée en préparation (toujours PENDING_APPROVAL). Utilise
// OrdersLifeCycleService.DeleteOrder directement (pas SetOrderDeleted, qui
// exige un user humain via middleware.UserFromContext — inadapté à un
// device). deletion_reason_id n'est pas une FK stricte dans ce projet (voir
// OrdersLifeCycleRepository.DeleteOrderLocal) : une valeur littérale dédiée
// suffit, sans dépendre d'une ligne deletion_reasons pré-configurée par
// chaque merchant.
func (s *Service) CancelKioskOrder(ctx context.Context, orderID string, kiosk AuthenticatedKiosk) error {
	orderResp, err := s.ordersService.ComputeGetOrder(ctx, kiosk.MerchantID, orderID)
	if err != nil {
		return err
	}
	if orderResp == nil || len(orderResp.Orders) == 0 {
		return models.ErrKioskOrderNotFound
	}
	order := orderResp.Orders[0]

	// Deux statuts sont annulables depuis la borne : une commande en attente de
	// paiement comptoir (merchant_approval=PENDING_APPROVAL, cas du switch
	// carte->comptoir en cours de finalisation) et une commande en attente de
	// paiement carte (brand_status=PENDING_CARD_PAYMENT — merchant_approval est
	// "ACCEPTED" dans ce cas, plus discriminant depuis l'homogénéisation, voir
	// docs/KIOSK_DECISIONS.md). Toute commande déjà encaissée/acceptée
	// (brand_status=PENDING et plus, CLOSED, ...) ne l'est pas.
	cardPending := isKioskCardPending(&order)
	if order.MerchantApproval != models.MerchantApprovalPendingApproval && !cardPending {
		return models.ErrKioskOrderNotCancellable
	}

	// Commande en attente de paiement carte : annuler d'abord le PaymentIntent
	// Stripe actif associé, sinon un PaymentIntent orphelin pourrait être capturé
	// plus tard par erreur (client qui présente sa carte après l'annulation).
	// Best-effort (comme SwitchToCounterPayment) : un échec Stripe ne doit pas
	// empêcher l'annulation de la commande côté borne. CancelActivePaymentIntentForOrder
	// est un no-op s'il n'existe aucun PaymentIntent actif.
	if cardPending && s.terminal != nil {
		if err := s.terminal.CancelActivePaymentIntentForOrder(ctx, kiosk.MerchantID, orderID); err != nil {
			logger.FromContext(ctx).Warn("kiosk cancel order: cancel active payment intent failed: " + err.Error())
		}
	}

	return s.ordersLifeCycleSvc.DeleteOrder(ctx, models.DenyOrderInput{
		OrderID:            orderID,
		MerchantID:         kiosk.MerchantID,
		UserID:             kioskCreatedBy,
		DeletionReasonID:   "KIOSK_CUSTOMER_CANCELLED",
		DeletionReasonType: "kiosk",
		DeletionComment:    "Annulée depuis la borne",
	})
}

// GetKioskOrder retourne le statut de suivi d'une commande pour la borne qui
// l'a créée (le scoping marchand vient toujours de kiosk.MerchantID, jamais
// d'un paramètre client).
func (s *Service) GetKioskOrder(ctx context.Context, orderID string, kiosk AuthenticatedKiosk) (*KioskOrderResponse, error) {
	orderResp, err := s.ordersService.ComputeGetOrder(ctx, kiosk.MerchantID, orderID)
	if err != nil {
		return nil, err
	}
	if orderResp == nil || len(orderResp.Orders) == 0 {
		return nil, models.ErrKioskOrderNotFound
	}
	order := orderResp.Orders[0]

	displayNumber := ""
	if order.OrderNum != nil {
		displayNumber = *order.OrderNum
	}
	fulfillmentType := ""
	if order.OrderType != nil {
		fulfillmentType = *order.OrderType
	}

	trackingURL, err := s.orderTrackingURL(ctx, kiosk.MerchantID, &order)
	if err != nil {
		return nil, err
	}

	return &KioskOrderResponse{
		OrderID:         order.OrderID,
		DisplayNumber:   displayNumber,
		Status:          mapMerchantApprovalToKioskStatus(&order),
		FulfillmentType: fulfillmentType,
		TotalCents:      order.TTC,
		CreatedAt:       time.Unix(order.CreationDate, 0).UTC().Format(time.RFC3339),
		TrackingURL:     trackingURL,
	}, nil
}

// orderTrackingURL construit le lien de suivi ScanNOrder d'une commande borne
// ({SCANNORDER_BASE_URL}/restaurant/{slug}/order/{id public}). "" si le
// marchand n'a pas de QR principal ou si la commande n'a pas d'id public.
func (s *Service) orderTrackingURL(ctx context.Context, merchantID string, order *models.Order) (string, error) {
	slug, err := s.repo.getMerchantSlug(ctx, merchantID)
	if err != nil {
		return "", err
	}
	return helpers.ScanNOrderOrderURL(s.cfg.ScanNOrderBaseURL, helpers.SafeString(slug), helpers.SafeString(order.PublicID)), nil
}

// ---- Paiement carte (Stripe Terminal) ----

// mapTerminalError traduit les sentinelles de l'infra Stripe Terminal vers les
// erreurs Kiosk exposées au client (mapping HTTP via SendErrorJSON).
func mapTerminalError(err error) error {
	switch {
	case errors.Is(err, stripeclient.ErrNoStripeAccount):
		return models.ErrKioskTerminalNotConfigured
	case errors.Is(err, stripeclient.ErrTerminalPaymentIntentConflict):
		return models.ErrKioskTerminalPaymentConflict
	case errors.Is(err, stripeclient.ErrTerminalLocationNotConfigured):
		return models.ErrKioskTerminalLocationNotConfigured
	case errors.Is(err, stripeclient.ErrTerminalReaderNotFound):
		return models.ErrKioskTerminalReaderNotFound
	case errors.Is(err, stripeclient.ErrTerminalReaderLocationMismatch):
		return models.ErrKioskTerminalReaderLocationMismatch
	case errors.Is(err, stripeclient.ErrTerminalReaderOffline):
		return models.ErrKioskTerminalReaderOffline
	case errors.Is(err, stripeclient.ErrTerminalReaderBusy):
		return models.ErrKioskTerminalReaderBusy
	case errors.Is(err, stripeclient.ErrTerminalPaymentIntentNotFoundForOrder):
		return models.ErrKioskTerminalPaymentNotFound
	default:
		return err
	}
}

// GetTerminalConnectionToken retourne un secret de connexion Stripe Terminal
// scopé au compte connecté du merchant. Gate sur card_payment_enabled : inutile
// d'appairer un lecteur si le paiement carte est désactivé pour ce merchant.
func (s *Service) GetTerminalConnectionToken(ctx context.Context, kiosk AuthenticatedKiosk) (*TerminalConnectionTokenResponse, error) {
	if s.terminal == nil {
		return nil, models.ErrKioskTerminalNotConfigured
	}

	settings, err := s.repo.GetKioskSettings(ctx, kiosk.MerchantID)
	if err != nil {
		return nil, err
	}
	if !settings.CardPaymentEnabled {
		return nil, models.ErrKioskCardPaymentDisabled
	}

	secret, err := s.terminal.CreateConnectionToken(ctx, kiosk.MerchantID)
	if err != nil {
		return nil, mapTerminalError(err)
	}
	return &TerminalConnectionTokenResponse{Secret: secret}, nil
}

// CreateTerminalPaymentIntent crée un PaymentIntent card_present pour une
// commande en attente de paiement carte. La commande doit appartenir au merchant
// et être en PENDING_CARD_PAYMENT. Le montant est re-lu depuis orders.TTC
// (jamais depuis le client) ; amount_cents fourni par la borne n'est accepté que
// s'il correspond, sinon la requête est rejetée (défense en profondeur).
func (s *Service) CreateTerminalPaymentIntent(ctx context.Context, kiosk AuthenticatedKiosk, orderID string, amountCents int64) (*TerminalPaymentIntentResponse, error) {
	if s.terminal == nil {
		return nil, models.ErrKioskTerminalNotConfigured
	}

	order, err := s.getKioskOrder(ctx, kiosk.MerchantID, orderID)
	if err != nil {
		return nil, err
	}
	if !isKioskCardPending(order) {
		return nil, models.ErrKioskOrderNotCardPending
	}
	if amountCents != int64(order.TTC) {
		return nil, models.ErrKioskAmountMismatch
	}

	variableFees, fixedFees, err := s.repo.GetKioskFees(ctx, kiosk.MerchantID)
	if err != nil {
		return nil, err
	}

	clientSecret, piID, err := s.terminal.CreateTerminalPaymentIntent(ctx, kiosk.MerchantID, orderID, int64(order.TTC), variableFees, fixedFees)
	if err != nil {
		return nil, mapTerminalError(err)
	}
	return &TerminalPaymentIntentResponse{ClientSecret: clientSecret, PaymentIntentID: piID}, nil
}

// CancelTerminalPaymentIntent annule un PaymentIntent en cours (abandon/timeout
// côté borne). La commande reste en PENDING_CARD_PAYMENT : le client peut
// relancer un paiement carte ou basculer vers la caisse
// (SwitchToCounterPayment). Le scoping merchant est appliqué côté infra (le
// mapping stripe_payments est résolu via une jointure orders, voir
// docs/KIOSK_DECISIONS.md).
func (s *Service) CancelTerminalPaymentIntent(ctx context.Context, kiosk AuthenticatedKiosk, paymentIntentID string) error {
	if s.terminal == nil {
		return models.ErrKioskTerminalNotConfigured
	}
	if err := s.terminal.CancelTerminalPaymentIntent(ctx, kiosk.MerchantID, paymentIntentID); err != nil {
		return mapTerminalError(err)
	}
	return nil
}

// ---- Paiement carte server-driven (docs/TERMINAL_SERVER_DRIVEN_CONTRACT.md) ----

// toReaderDTO/toReaderDTOs convertissent stripeclient.ReaderInfo vers la DTO
// exposée par le contrat.
func toReaderDTO(r stripeclient.ReaderInfo) ReaderDTO {
	return ReaderDTO{ID: r.ID, Label: r.Label, SerialNumber: r.SerialNumber, Status: r.Status}
}

func toCardPresentDTO(c *stripeclient.CardPresentDetails) *CardPresentDTO {
	if c == nil {
		return nil
	}
	return &CardPresentDTO{
		Brand:                    c.Brand,
		Last4:                    c.Last4,
		ApplicationPreferredName: c.ApplicationPreferredName,
		DedicatedFileName:        c.DedicatedFileName,
		AuthorizationCode:        c.AuthorizationCode,
	}
}

func toPaymentStatusResponse(p *stripeclient.PaymentStatus) *TerminalPaymentStatusResponse {
	return &TerminalPaymentStatusResponse{
		OrderID:         p.OrderID,
		PaymentIntentID: p.PaymentIntentID,
		Status:          p.Status,
		FailureCode:     p.FailureCode,
		FailureMessage:  p.FailureMessage,
		CardPresent:     toCardPresentDTO(p.CardPresent),
	}
}

// ListTerminalReaders liste les readers de la location Stripe du merchant.
func (s *Service) ListTerminalReaders(ctx context.Context, kiosk AuthenticatedKiosk) (*ReadersResponse, error) {
	if s.terminal == nil {
		return nil, models.ErrKioskTerminalNotConfigured
	}
	readers, err := s.terminal.ListReaders(ctx, kiosk.MerchantID)
	if err != nil {
		return nil, mapTerminalError(err)
	}
	dtos := make([]ReaderDTO, 0, len(readers))
	for _, r := range readers {
		dtos = append(dtos, toReaderDTO(r))
	}
	return &ReadersResponse{Readers: dtos}, nil
}

// PairTerminalReader valide (compte connecté + terminal_location_id, voir
// stripeclient.GetReaderForPairing) puis persiste l'appairage sur la borne
// courante (par enrollment, pas par merchant — décision actée). Une
// violation de l'index unique partiel (ce reader déjà appairé à un autre
// kiosk du merchant, migration 146) est mappée vers
// models.ErrKioskTerminalReaderAlreadyPaired plutôt que de laisser remonter
// l'erreur SQL brute.
func (s *Service) PairTerminalReader(ctx context.Context, kiosk AuthenticatedKiosk, readerID string) (*ReaderResponse, error) {
	if s.terminal == nil {
		return nil, models.ErrKioskTerminalNotConfigured
	}
	reader, err := s.terminal.GetReaderForPairing(ctx, kiosk.MerchantID, readerID)
	if err != nil {
		return nil, mapTerminalError(err)
	}
	if err := s.repo.SetKioskReader(ctx, kiosk.KioskID, reader.ID, reader.Label, reader.SerialNumber); err != nil {
		if dbx.IsDuplicateEntry(err) {
			return nil, models.ErrKioskTerminalReaderAlreadyPaired
		}
		return nil, err
	}
	dto := toReaderDTO(*reader)
	return &ReaderResponse{Reader: &dto}, nil
}

// UnpairTerminalReader efface l'appairage de la borne courante.
func (s *Service) UnpairTerminalReader(ctx context.Context, kiosk AuthenticatedKiosk) error {
	return s.repo.ClearKioskReader(ctx, kiosk.KioskID)
}

// GetPairedTerminalReader retourne le reader appairé de la borne courante et
// son statut live, ou {"reader": null} si non appairé — jamais un 404
// (contrat explicite). Si le reader appairé n'existe plus côté Stripe
// (resource_missing, signalé par GetReaderStatus via (nil, nil)),
// l'appairage stale est effacé silencieusement avant de répondre.
func (s *Service) GetPairedTerminalReader(ctx context.Context, kiosk AuthenticatedKiosk) (*ReaderResponse, error) {
	if s.terminal == nil {
		return nil, models.ErrKioskTerminalNotConfigured
	}
	readerID, label, serial, found, err := s.repo.GetKioskReader(ctx, kiosk.KioskID)
	if err != nil {
		return nil, err
	}
	if !found {
		return &ReaderResponse{Reader: nil}, nil
	}

	status, err := s.terminal.GetReaderStatus(ctx, kiosk.MerchantID, readerID)
	if err != nil {
		return nil, mapTerminalError(err)
	}
	if status == nil {
		// resource_missing côté Stripe : appairage stale, effacé silencieusement.
		if err := s.repo.ClearKioskReader(ctx, kiosk.KioskID); err != nil {
			logger.FromContext(ctx).Warn("[kiosk terminal] ClearKioskReader failed after stale reader=" + readerID + ": " + err.Error())
		}
		return &ReaderResponse{Reader: nil}, nil
	}

	dto := ReaderDTO{ID: status.ID, Label: status.Label, SerialNumber: status.SerialNumber, Status: status.Status}
	if dto.Label == "" {
		dto.Label = label
	}
	if dto.SerialNumber == "" {
		dto.SerialNumber = serial
	}
	return &ReaderResponse{Reader: &dto}, nil
}

// ProcessTerminalPayment résout/réutilise le PaymentIntent de la commande et
// le dispatche sur le reader appairé de la borne courante
// (docs/TERMINAL_SERVER_DRIVEN_CONTRACT.md, section Dispatch).
// idempotencyKey vient du header HTTP Idempotency-Key (contrat : UUID par
// tap).
func (s *Service) ProcessTerminalPayment(ctx context.Context, kiosk AuthenticatedKiosk, orderID, idempotencyKey string) (*TerminalPaymentStatusResponse, error) {
	if s.terminal == nil {
		return nil, models.ErrKioskTerminalNotConfigured
	}
	order, err := s.getKioskOrder(ctx, kiosk.MerchantID, orderID)
	if err != nil {
		return nil, err
	}
	if !isKioskCardPending(order) {
		return nil, models.ErrKioskOrderNotCardPending
	}

	readerID, _, _, found, err := s.repo.GetKioskReader(ctx, kiosk.KioskID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, models.ErrKioskTerminalReaderNotPaired
	}

	variableFees, fixedFees, err := s.repo.GetKioskFees(ctx, kiosk.MerchantID)
	if err != nil {
		return nil, err
	}

	if _, _, err := s.terminal.ProcessPaymentIntentOnReader(ctx, kiosk.MerchantID, orderID, readerID, kiosk.KioskID, idempotencyKey, int64(order.TTC), variableFees, fixedFees); err != nil {
		return nil, mapTerminalError(err)
	}

	status, err := s.terminal.GetPaymentStatus(ctx, kiosk.MerchantID, orderID, &readerID)
	if err != nil {
		return nil, mapTerminalError(err)
	}
	return toPaymentStatusResponse(status), nil
}

// CancelTerminalPayment annule l'action reader en cours puis, seulement si
// cette annulation a réussi (ou s'il n'y avait aucune action), tente
// d'annuler le PaymentIntent lui-même (jamais si succeeded/processing/
// requires_capture). Retourne systématiquement l'état RÉEL après tentative —
// docs/TERMINAL_SERVER_DRIVEN_CONTRACT.md.
func (s *Service) CancelTerminalPayment(ctx context.Context, kiosk AuthenticatedKiosk, orderID string) (*TerminalPaymentStatusResponse, error) {
	if s.terminal == nil {
		return nil, models.ErrKioskTerminalNotConfigured
	}

	readerID, _, _, readerFound, err := s.repo.GetKioskReader(ctx, kiosk.KioskID)
	if err != nil {
		return nil, err
	}

	cancelActionSucceeded := true
	if readerFound {
		if err := s.terminal.CancelReaderAction(ctx, kiosk.MerchantID, readerID); err != nil {
			// Amendement explicite : si cancel_action échoue pour une autre
			// raison que "rien à annuler" (déjà géré en interne, retourne nil
			// dans ce cas), on NE touche PAS au PaymentIntent — on ne sait
			// plus avec certitude s'il a abouti entre-temps.
			cancelActionSucceeded = false
			logger.FromContext(ctx).Warn("[kiosk terminal] CancelReaderAction failed for order=" + orderID + " reader=" + readerID + ": " + err.Error())
		}
	}

	if cancelActionSucceeded {
		if _, err := s.terminal.CancelPaymentIntentIfCancelable(ctx, kiosk.MerchantID, orderID); err != nil {
			return nil, mapTerminalError(err)
		}
	}

	var readerIDPtr *string
	if readerFound {
		readerIDPtr = &readerID
	}
	status, err := s.terminal.GetPaymentStatus(ctx, kiosk.MerchantID, orderID, readerIDPtr)
	if err != nil {
		return nil, mapTerminalError(err)
	}
	return toPaymentStatusResponse(status), nil
}

// GetTerminalPaymentStatus — fallback de polling
// (docs/TERMINAL_SERVER_DRIVEN_CONTRACT.md), même chemin d'assemblage que
// ProcessTerminalPayment/CancelTerminalPayment.
func (s *Service) GetTerminalPaymentStatus(ctx context.Context, kiosk AuthenticatedKiosk, orderID string) (*TerminalPaymentStatusResponse, error) {
	if s.terminal == nil {
		return nil, models.ErrKioskTerminalNotConfigured
	}
	var readerIDPtr *string
	if readerID, _, _, found, err := s.repo.GetKioskReader(ctx, kiosk.KioskID); err != nil {
		return nil, err
	} else if found {
		readerIDPtr = &readerID
	}

	status, err := s.terminal.GetPaymentStatus(ctx, kiosk.MerchantID, orderID, readerIDPtr)
	if err != nil {
		return nil, mapTerminalError(err)
	}
	return toPaymentStatusResponse(status), nil
}

// PresentTestPaymentMethod (dev uniquement, docs/TERMINAL_SERVER_DRIVEN_CONTRACT.md) —
// simule la présentation d'une carte sur le reader appairé, pour tester le
// flux server-driven sans matériel réel. Gate sur StripeTestMode : 404 si la
// clé Stripe active n'est pas une clé de test.
func (s *Service) PresentTestPaymentMethod(ctx context.Context, kiosk AuthenticatedKiosk, orderID, outcome string) (*TerminalPaymentStatusResponse, error) {
	if !s.cfg.StripeTestMode {
		return nil, models.ErrKioskTerminalTestHelperUnavailable
	}
	if s.terminal == nil {
		return nil, models.ErrKioskTerminalNotConfigured
	}
	readerID, _, _, found, err := s.repo.GetKioskReader(ctx, kiosk.KioskID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, models.ErrKioskTerminalReaderNotPaired
	}

	if err := s.terminal.PresentTestPaymentMethod(ctx, kiosk.MerchantID, readerID, outcome); err != nil {
		return nil, mapTerminalError(err)
	}

	status, err := s.terminal.GetPaymentStatus(ctx, kiosk.MerchantID, orderID, &readerID)
	if err != nil {
		return nil, mapTerminalError(err)
	}
	return toPaymentStatusResponse(status), nil
}

// SwitchToCounterPayment bascule une commande du paiement carte vers le paiement
// caisse après échec/abandon, sans recréer de commande. Annule le PaymentIntent
// actif s'il en existe un, fait transiter brand_status de PENDING_CARD_PAYMENT
// vers PENDING (merchant_approval reste "ACCEPTED", déjà posé à la création —
// voir docs/KIOSK_DECISIONS.md), puis réutilise le flux ConfirmCounterPayment
// existant tel quel pour le code de retrait + QR + notification (son branchement
// sur merchant_approval=="PENDING_APPROVAL" ne s'active pas ici puisque ce champ
// est déjà "ACCEPTED", ce qui est correct : rien à ré-accepter).
func (s *Service) SwitchToCounterPayment(ctx context.Context, kiosk AuthenticatedKiosk, orderID string) (*CounterPaymentResponse, error) {
	order, err := s.getKioskOrder(ctx, kiosk.MerchantID, orderID)
	if err != nil {
		return nil, err
	}
	if !isKioskCardPending(order) {
		return nil, models.ErrKioskOrderNotCardPending
	}

	// Annulation best-effort du PaymentIntent actif : un échec ici (ex. PI déjà
	// annulé côté Stripe) ne doit pas empêcher le basculement vers la caisse.
	if s.terminal != nil {
		if err := s.terminal.CancelActivePaymentIntentForOrder(ctx, kiosk.MerchantID, orderID); err != nil {
			logger.FromContext(ctx).Warn("kiosk switch-to-counter: cancel active payment intent failed: " + err.Error())
		}
	}

	if _, err := s.repo.ConfirmKioskCardToCounterBrandStatus(ctx, kiosk.MerchantID, orderID); err != nil {
		return nil, err
	}
	// La commande est cachée dans Redis par ComputeGetOrder : on invalide pour
	// que ConfirmCounterPayment relise le brand_status="PENDING" fraîchement écrit.
	if s.redis != nil {
		s.redis.Delete(ctx, helpers.GetRedisOrderKey(kiosk.MerchantID, orderID))
	}

	// notify=true : c'est la seule notification que le POS reçoive jamais
	// pour cette commande (celle de CreateOrder avait brand_status
	// PENDING_CARD_PAYMENT et a été filtrée côté client, voir le commentaire
	// sur ConfirmCounterPayment).
	return s.ConfirmCounterPayment(ctx, orderID, kiosk, true)
}

// getKioskOrder factorise la récupération d'une commande scopée au merchant
// (jamais un paramètre client), utilisée par les flux Terminal.
func (s *Service) getKioskOrder(ctx context.Context, merchantID, orderID string) (*models.Order, error) {
	orderResp, err := s.ordersService.ComputeGetOrder(ctx, merchantID, orderID)
	if err != nil {
		return nil, err
	}
	if orderResp == nil || len(orderResp.Orders) == 0 {
		return nil, models.ErrKioskOrderNotFound
	}
	order := orderResp.Orders[0]
	return &order, nil
}

// ---- Access token : signé HMAC-SHA256, non persisté ----

func (s *Service) generateAccessToken(kioskID, merchantID string) (string, time.Time, error) {
	expiresAt := time.Now().UTC().Add(AccessTokenTTL)
	payload := fmt.Sprintf("%s|%s|%d", kioskID, merchantID, expiresAt.Unix())
	encodedPayload := base64.RawURLEncoding.EncodeToString([]byte(payload))
	signature := s.signPayload(encodedPayload)
	return encodedPayload + "." + signature, expiresAt, nil
}

func (s *Service) parseAccessToken(token string) (kioskID, merchantID string, expiresAt time.Time, err error) {
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return "", "", time.Time{}, errors.New("malformed access token")
	}
	encodedPayload, signature := parts[0], parts[1]

	expectedSignature := s.signPayload(encodedPayload)
	if !hmac.Equal([]byte(signature), []byte(expectedSignature)) {
		return "", "", time.Time{}, errors.New("invalid access token signature")
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(encodedPayload)
	if err != nil {
		return "", "", time.Time{}, err
	}

	fields := strings.SplitN(string(payloadBytes), "|", 3)
	if len(fields) != 3 {
		return "", "", time.Time{}, errors.New("malformed access token payload")
	}

	expiresUnix, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil {
		return "", "", time.Time{}, err
	}

	return fields[0], fields[1], time.Unix(expiresUnix, 0).UTC(), nil
}

func (s *Service) signPayload(encodedPayload string) string {
	h := hmac.New(sha256.New, []byte(s.cfg.Pepper))
	h.Write([]byte(encodedPayload))
	return fmt.Sprintf("%x", h.Sum(nil))
}

// generateEnrollmentCode produit un code d'enrôlement à afficher en
// back-office : 8 caractères alphanumériques majuscules, sans 0/O/1/I pour
// éviter les confusions de lecture sur l'écran de la borne.
func generateEnrollmentCode() (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	code := make([]byte, 8)
	for i, b := range raw {
		code[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(code), nil
}
