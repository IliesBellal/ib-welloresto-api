package scannorder

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"welloresto-api/internal/config"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/infrastructure/redis"
	stripeclient "welloresto-api/internal/infrastructure/stripe"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/availabilities"
	"welloresto-api/internal/modules/delivery_sessions"
	"welloresto-api/internal/modules/deliverytime"
	"welloresto-api/internal/modules/menu"
	"welloresto-api/internal/modules/order_life_cycle"
	"welloresto-api/internal/modules/orders"
	"welloresto-api/internal/modules/upsell"

	"go.uber.org/zap"
)

type Service struct {
	repo                   *Repository
	menu                   *menu.MenuService
	orderingService        *orders.OrdersService
	orderLifeCycleSvc      *order_life_cycle.OrdersLifeCycleService
	deliverySessionService *delivery_sessions.DeliverySessionsService
	StripeManager          *stripeclient.StripeManager
	cfg                    config.ScanNOrderConfig
	redis                  *redis.Client
	upsellService          *upsell.Service
	availabilities         ScheduleAvailability
	audience               *audienceGuard
	// tableCalls : appels des tables (module tableordering), posé par
	// SetTableCalls ; nil = appels indisponibles.
	tableCalls TableCalls
}

// ScheduleAvailability expose les produits masqués par une disponibilité
// horaire (module availabilities) à un instant donné — implémenté par
// *availabilities.AvailabilitiesService, interface pour les tests.
type ScheduleAvailability interface {
	GetUnavailableProductsAt(ctx context.Context, merchantID string, at time.Time) (map[string]string, error)
}

func NewService(config config.ScanNOrderConfig, r *Repository, m *menu.MenuService, o *orders.OrdersService, manager *stripeclient.StripeManager, redis *redis.Client, orderLifeCycleSvc *order_life_cycle.OrdersLifeCycleService, upsellService *upsell.Service, deliverySessionService *delivery_sessions.DeliverySessionsService, availabilitiesSvc ScheduleAvailability) *Service {
	return &Service{cfg: config, repo: r, menu: m, orderingService: o, StripeManager: manager, redis: redis, orderLifeCycleSvc: orderLifeCycleSvc, upsellService: upsellService, deliverySessionService: deliverySessionService, availabilities: availabilitiesSvc, audience: newAudienceGuard()}
}

// StatusRewardUnavailable : une récompense de fidélité de la commande vient
// d'être utilisée par une autre commande (models.ErrRewardUnavailable). Le
// front recalcule la commande et affiche le nouveau total.
const StatusRewardUnavailable = "reward_unavailable"

// ErrMerchantUnavailable : le QR ne correspond à aucun établissement servable
// (inconnu ou expiré). Le handler la traduit en 404.
var ErrMerchantUnavailable = errors.New("merchant_unavailable")

// isClientGone : la requête a été abandonnée par le client (onglet fermé,
// rechargement, fetch annulé). L'erreur remontée par la base n'a alors rien
// d'un incident serveur (« context canceled » pendant le dial/TLS).
func isClientGone(ctx context.Context, err error) bool {
	return err != nil && (ctx.Err() != nil || errors.Is(err, context.Canceled))
}

// logMerchantLookupFailure journalise l'échec de la résolution QR → merchant
// au bon niveau : annulation client = debug, QR inconnu = warn, tout le reste
// (base injoignable, timeout…) = error.
func logMerchantLookupFailure(ctx context.Context, log *zap.Logger, msg, qr string, err error) {
	switch {
	case isClientGone(ctx, err):
		log.Debug(msg+": request canceled by client", zap.String("qr_code", qr))
	case err == nil || errors.Is(err, sql.ErrNoRows):
		log.Warn(msg+": merchant not found for QR code", zap.String("qr_code", qr))
	default:
		log.Error(msg+": merchant lookup failed", zap.String("qr_code", qr), zap.Error(err))
	}
}

// unavailableProductsNow retourne les produits du merchant hors créneau
// horaire à l'instant présent (product_id → nom).
func (s *Service) unavailableProductsNow(ctx context.Context, merchantID string) (map[string]string, error) {
	return s.availabilities.GetUnavailableProductsAt(ctx, merchantID, time.Now())
}

// withoutOutOfScheduleProducts retire d'une liste les produits hors créneau.
func withoutOutOfScheduleProducts(products []models.ProductEntry, unavailable map[string]string) []models.ProductEntry {
	if len(unavailable) == 0 {
		return products
	}
	kept := make([]models.ProductEntry, 0, len(products))
	for _, p := range products {
		if _, outOfSchedule := unavailable[p.ProductID]; !outOfSchedule {
			kept = append(kept, p)
		}
	}
	return kept
}

func (s *Service) GetMerchant(ctx context.Context, qr string) (*MerchantResponse, error) {
	// Si Redis n'est pas configuré, on court direct à la BDD
	if s.redis == nil {
		return s.computeGetMerchant(ctx, qr)
	}

	log := logger.FromContext(ctx)

	// Clé préfixée par merchantID pour rendre le cache invalidable par merchant.
	// Le QR reste en suffixe d'unicité : la réponse contient des données propres
	// au QR (location, order_id, appel serveur…), deux tables du même merchant
	// ne doivent jamais partager une entrée de cache.
	merchantID, _, err := s.repo.GetMerchantIDAndTZFromQR(ctx, qr)
	if err != nil || merchantID == "" {
		// QR inconnu/expiré : computeGetMerchant renverra le statut adapté
		return s.computeGetMerchant(ctx, qr)
	}
	cacheKey := models.ScannorderMerchant + merchantID + ":" + qr

	// --- ÉTAPE 1 : Chercher dans Redis ---
	cached, found := s.redis.Get(ctx, cacheKey)

	if found {
		// Cache hit !
		var merchant MerchantResponse
		if err := json.Unmarshal([]byte(cached), &merchant); err == nil {
			log.Info("🧠🏪 Merchant found in Redis cache 🏪🧠")
			return &merchant, nil
		}
	}

	log.Info("🧠🚫 Merchant not found in Redis cache 🚫🧠")

	// --- ÉTAPE 2 : Appel BDD (la logique lourde) ---
	merchant, err := s.computeGetMerchant(ctx, qr)
	if err != nil {
		return nil, err // Si la BDD échoue, là c'est un vrai problème
	}

	if merchant == nil {
		return nil, nil
	}

	// Seule une réponse « success » est mise en cache : un statut d'échec
	// (QR inconnu/expiré) ne doit pas masquer l'établissement pendant le TTL.
	if merchant.Status != "success" {
		return merchant, nil
	}

	// --- ÉTAPE 3 : Stocker dans Redis pour la prochaine fois ---
	serialized, err := json.Marshal(merchant)
	if err == nil {
		// TTL volontairement court (models.ScannorderMerchantTTL) : ce cache inclut
		// le statut ouvert/fermé et le prep time, qui ne sont invalidés activement
		// nulle part encore — le TTL est la seule limite à la péremption pour l'instant.
		if saved := s.redis.Set(ctx, cacheKey, string(serialized), models.ScannorderMerchantTTL); !saved {
			log.Warn("Warning Redis Set (Merchant): " + err.Error())
		} else {
			log.Info("🧠📌 Merchant saved in Redis cache 📌🧠")
		}
	}

	return merchant, nil
}

func (s *Service) computeGetMerchant(ctx context.Context, qr string) (*MerchantResponse, error) {
	row, err := s.repo.GetMerchantByQR(ctx, qr)
	if err != nil {
		// Seul « aucune ligne » veut dire QR inconnu. Toute autre erreur
		// (annulation client, base injoignable…) est remontée : la déguiser en
		// no_merchant_found la ferait mettre en cache par GetMerchant.
		if errors.Is(err, sql.ErrNoRows) {
			return &MerchantResponse{Status: "no_merchant_found"}, nil
		}
		return nil, err
	}

	// Expiration des QR temporaires (table / serveur, 2 h) ; le QR principal
	// est permanent (qrCodeExpired).
	if qrCodeExpired(row, time.Now()) {
		return &MerchantResponse{
			Status: "qr_code_expired",
		}, nil
	}

	// QR de table inutilisable (révoqué, table retirée, note close) : jamais
	// servi comme le QR principal. Statut d'échec, jamais mis en cache.
	if tableUnavailable(row) {
		return &MerchantResponse{Status: StatusTableUnavailable}, nil
	}

	// Carte masquée par l'établissement : rien n'est servi. Statut d'échec,
	// donc jamais mis en cache par GetMerchant.
	if !row.StorefrontEnabled {
		return &MerchantResponse{Status: StatusStorefrontDisabled}, nil
	}

	suspended, err := s.repo.IsMerchantSuspended(ctx, row.MerchantID)
	if err != nil {
		return nil, err
	}

	status, err := s.GetMerchantStatus(ctx, row.MerchantID)
	if err != nil {
		return nil, err
	}
	// 1. Calculer le temps de préparation effectif
	prepMinutes := s.GetEffectivePrepMinutes(ctx, row)

	// Moyenne de trajet livraison (cron UpdateAverageDeliveryTime) — affichée
	// par ScanNOrder avant que l'adresse du client ne permette un calcul OSRM
	// précis. nil si pas encore assez de données pour ce marchand.
	var avgDeliverySeconds *int
	if seconds, found, err := deliverytime.AverageSeconds(ctx, s.repo.database, row.MerchantID); err == nil && found {
		avgDeliverySeconds = &seconds
	}

	resp := &MerchantResponse{
		Status: "success",
		Merchant: &MerchantData{
			MerchantID:             row.MerchantID,
			BusinessName:           row.FullName,
			Currency:               row.Currency,
			Phone:                  *row.Phone,
			Status:                 status,
			PreparationTime:        prepMinutes,
			AverageDeliverySeconds: avgDeliverySeconds,

			OrderTypes: OrderTypes{
				TakeawayEnabled:   row.TakeawayEnabled,
				TakeawayAvailable: row.TakeawayAvailable,
				DeliveryEnabled:   row.DeliveryEnabled,
				DeliveryAvailable: row.DeliveryAvailable,
				InEnabled:         row.InEnabled,
				InAvailable:       row.InAvailable,
			},

			PaymentTypes: PaymentTypes{
				Cash:   false,
				Online: true,
			},
			AdvanceOrdersEnabled:  row.EnableAdvanceOrders,
			OnlineOrderingEnabled: onlineOrderingEnabled(row, suspended),
		},
	}
	// Mapping des sous-structures refactorisées
	resp.Merchant.Address = Address{
		Address: row.Address,
		Lat:     row.Lat,
		Lng:     row.Lng,
	}

	resp.Merchant.Design = MerchantDesign{
		PrimaryColor: row.PrimaryColor,
		TextColor:    row.TextColor,
		LogoURL:      row.LogoURL,
		BannerURL:    row.BannerURL,
	}

	resp.Merchant.Fee = MerchantFees{
		DeliveryFees:      row.DeliveryFees,
		DeliveryFeesLimit: row.DeliveryFeesLimit,
	}
	resp.Merchant.MinimumOrderAmount = row.MinimumCartForDeliveryOrder

	// Horaires de livraison : un échec de lecture ne doit pas empêcher
	// d'afficher la carte ; CreateOrderSNO refait le contrôle de toute façon.
	resp.Merchant.DeliveryOpenNow = true
	if deliveryHours, err := s.repo.GetDeliveryHours(ctx, row.MerchantID); err != nil {
		logger.FromContext(ctx).Warn("GetDeliveryHours failed", zap.Error(err))
	} else {
		resp.Merchant.DeliveryHours = weeklyDeliveryHours(deliveryHours)
		now := time.Now().In(helpers.MerchantLocation(ctx, row.Timezone))
		resp.Merchant.DeliveryOpenNow = isDeliveryOpenAt(deliveryHours, now)
	}

	resp.Merchant.QRCode.MenuOnly = row.MenuOnly
	resp.Merchant.QRCode.UserID = row.UserID
	resp.Merchant.QRCode.LastWaiterCall = row.LastWaiterCall
	resp.Merchant.QRCode.OrderID = row.OrderID
	resp.Merchant.QRCode.LocationID = row.LocationID
	resp.Merchant.QRCode.LocationName = row.LocationName
	if isTableQR(row) && row.LocationID != nil {
		table := newMerchantTable(row)
		table.OnlinePayment = tableOnlinePayment(row, suspended)
		resp.Merchant.Table = table
	}

	// Données de référencement : un échec ne doit pas bloquer la commande, la
	// page reste servie sans elles.
	if seo, err := s.repo.GetMerchantSEOInfo(ctx, row.MerchantID); err != nil {
		logger.FromContext(ctx).Warn("GetMerchantSEOInfo failed", zap.Error(err))
	} else {
		applyMerchantSEO(resp.Merchant, seo, s.cfg.ReservationBaseURL)
	}

	return resp, nil
}

// applyMerchantSEO reporte sur la réponse merchant l'adresse découpée et les
// champs de référencement. Les champs texte vides restent nil.
func applyMerchantSEO(m *MerchantData, seo *MerchantSEORow, reservationBaseURL string) {
	m.Address.City = seo.City
	m.Address.ZipCode = seo.ZipCode
	m.Address.Country = seo.Country
	m.Description = nonEmpty(seo.SEODescription)
	m.Cuisines = helpers.ParseScanNOrderCuisines(seo.SEOCuisineType)
	if len(m.Cuisines) > 0 {
		labels := make([]string, len(m.Cuisines))
		for i, c := range m.Cuisines {
			labels[i] = c.Label
		}
		m.CuisineType = nonEmpty(strings.Join(labels, ", "))
	}
	m.SameAs = helpers.ScanNOrderSameAs(seo.GoogleMapsURL, seo.SEOLinks, seo.WebSite)
	if seo.ReservationCode != nil && reservationBaseURL != "" {
		reservationURL := strings.TrimRight(reservationBaseURL, "/") + "/restaurant/" + url.PathEscape(*seo.ReservationCode)
		m.ReservationURL = &reservationURL
	}
	m.SEO = &MerchantSEO{
		Title:         nonEmpty(seo.SEOTitle),
		CanonicalSlug: seo.MainSlug,
		Indexable:     seo.StorefrontEnabled && !seo.Blocked && seo.MainSlug != nil,
	}
	if seo.FranchiseName != nil && seo.FranchiseSlug != nil {
		m.Franchise = &MerchantFranchise{Name: *seo.FranchiseName, Slug: *seo.FranchiseSlug}
	}
}

func nonEmpty(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

// GetSitemap liste les pages établissement référençables (QR principaux).
func (s *Service) GetSitemap(ctx context.Context) (*SitemapResponse, error) {
	entries, err := s.repo.GetSitemapEntries(ctx)
	if err != nil {
		return nil, err
	}
	franchises, err := s.repo.GetSitemapFranchises(ctx)
	if err != nil {
		return nil, err
	}
	return &SitemapResponse{Merchants: entries, Franchises: franchises}, nil
}

// GetEffectivePrepMinutes renvoie le temps de préparation annoncé au client :
// le temps de base (manuel ou calculé), augmenté du temps d'attente
// supplémentaire temporaire encore actif.
//
// row.ExtraPrepMinutes vaut déjà 0 dès que l'échéance est dépassée (filtrage
// SQL, cf. snoActiveExtraPrepMinutes) : rien à purger, le supplément cesse de
// s'appliquer de lui-même.
func (s *Service) GetEffectivePrepMinutes(ctx context.Context, row *models.MerchantRow) int {
	base := s.computeBasePrepMinutes(ctx, row)

	if row.ExtraPrepMinutes > 0 {
		return base + row.ExtraPrepMinutes
	}
	return base
}

// computeBasePrepMinutes porte le calcul historique du temps de préparation,
// hors supplément temporaire.
func (s *Service) computeBasePrepMinutes(ctx context.Context, row *models.MerchantRow) int {
	if row.PrepTimeMode == "MANUAL" {
		return row.PrepTime
	}

	// Mode AUTO : on utilise ta logique de procédure stockée
	// Note : On adapte ComputeEstimatedReady pour obtenir juste le délai
	estimatedReadyStr, err := s.orderLifeCycleSvc.ComputeEstimatedReady(ctx, row.MerchantID)
	if err != nil || estimatedReadyStr == "" {
		return row.PrepTime // Fallback sur le temps manuel si l'auto échoue
	}

	// Calcul de la différence entre "maintenant" et "EstimatedReady"
	readyTime, err := time.Parse("2006-01-02 15:04:05", estimatedReadyStr)
	if err != nil {
		return row.PrepTime
	}

	diff := time.Until(readyTime)
	if diff < 0 {
		return 0
	}

	return int(diff.Minutes())
}

func (s *Service) GetMenu(ctx context.Context, qr string, deliveryType string) (*MenuResponse, error) {
	merchant, err := s.GetMerchant(ctx, qr) // On s'assure que le merchant est valide et que le QR n'est pas expiré
	if err != nil {
		return nil, err
	}
	// QR inconnu ou expiré : GetMerchant répond sans Merchant.
	if merchant == nil || merchant.Merchant == nil {
		return nil, ErrMerchantUnavailable
	}

	// Type absent/inconnu → TAKE_AWAY, normalisé avant la clé de cache
	// (docs/ORDER_TYPE_AVAILABILITY.md).
	deliveryType = models.NormalizeOrderType(deliveryType)

	// Produits hors créneau horaire : lus à chaque requête, jamais depuis le
	// cache — leur empreinte suffixe la clé Redis (voir kiosk.GetMenu).
	unavailable, err := s.unavailableProductsNow(ctx, merchant.Merchant.MerchantID)
	if err != nil {
		return nil, err
	}

	// Si Redis est absent, direct BDD
	if s.redis == nil {
		return s.ComputeGetMenu(ctx, qr, deliveryType, unavailable)
	}

	log := logger.FromContext(ctx)
	// Clé par merchantID + deliveryType + empreinte des produits hors créneau
	// (le menu est identique pour tous les QR d'un merchant) — invalidable via
	// InvalidateMerchantMenuCaches (motif merchantID:*)
	cacheKey := fmt.Sprintf("%s%s:%s:%s", models.ScannorderMerchantMenu, merchant.Merchant.MerchantID, deliveryType, availabilities.UnavailabilityFingerprint(unavailable))

	// --- ÉTAPE 1 : Chercher dans Redis ---
	cached, found := s.redis.Get(ctx, cacheKey)

	if found {
		var menu MenuResponse
		if err := json.Unmarshal([]byte(cached), &menu); err == nil {
			log.Info(fmt.Sprintf("🧠📖 Menu (%s) found in Redis cache 📖🧠", deliveryType))
			return &menu, nil
		}
	}

	log.Info(fmt.Sprintf("🧠🚫 Menu (%s) not found in Redis cache 🚫🧠", deliveryType))

	// --- ÉTAPE 2 : Appel BDD (Calcul lourd) ---
	menu, err := s.ComputeGetMenu(ctx, qr, deliveryType, unavailable)
	if err != nil {
		return nil, err
	}

	if menu == nil {
		return nil, nil
	}

	// Un menu sans contenu (marchand introuvable) n'est jamais mis en cache.
	if menu.Menu == nil {
		return menu, nil
	}

	// --- ÉTAPE 3 : Stocker dans Redis ---
	serialized, err := json.Marshal(menu)
	if err == nil {
		// TTL court (filet de sécurité) : l'invalidation active se fait via
		// InvalidateMerchantMenuCaches à chaque mutation du menu
		if saved := s.redis.Set(ctx, cacheKey, string(serialized), models.ScannorderKioskMerchantMenuTTL); !saved {
			log.Warn("Warning Redis Set (Menu): " + err.Error())
		} else {
			log.Info("🧠📌 Menu saved in Redis cache 📌🧠")
		}
	}

	return menu, nil
}

// ComputeGetMenu construit le menu SNO. unavailable (produits hors créneau
// horaire) est appliqué avec is_available_on_sno, avant le retrait des
// catégories vides : un produit ou un groupe hors créneau est retiré avec
// tous ses sous-produits. La disponibilité du mode deliveryType (available_in/
// take_away/delivery) est combinée à is_available_on_sno : un parent
// indisponible pour le mode laisse ses sous-produits être évalués un à un.
func (s *Service) ComputeGetMenu(ctx context.Context, qr string, deliveryType string, unavailable map[string]string) (*MenuResponse, error) {

	merchantID, tz, err := s.repo.GetMerchantIDAndTZFromQR(ctx, qr)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err != nil || merchantID == "" {
		return &MenuResponse{Status: "-1", Error: "Merchant not found"}, nil
	}

	now := time.Now().In(helpers.MerchantLocation(ctx, tz))

	rawMenu, err := s.menu.GetMenuFromMerchantIdWithMarketing(ctx, merchantID)
	if err != nil {
		return nil, err
	}

	menu := &MenuData{
		OrderType:    deliveryType,
		ProductTypes: rawMenu.ProductsTypes,
	}

	filtered := []models.ProductCategory{}

	for _, pt := range menu.ProductTypes {
		products := pt.Products
		finalProducts := []models.ProductEntry{}
		var toAdd []models.ProductEntry

		// --- ÉTAPE 1 : Sélection et extraction (SANS nettoyage) ---
		for _, p := range products {
			if _, outOfSchedule := unavailable[p.ProductID]; outOfSchedule {
				continue
			}
			// On vérifie si le produit principal doit être affiché tel quel
			isGroup := p.IsProductGroup != nil && *p.IsProductGroup
			isAvailable := p.IsAvailableOnSNO != nil && *p.IsAvailableOnSNO && p.IsAvailableForOrderType(deliveryType) && !p.IsHiddenByStatus()

			if !isGroup && isAvailable {
				finalProducts = append(finalProducts, p)
			} else {
				// Si c'est un groupe non disponible ou un produit simple avec des sous-produits,
				// on récupère les enfants pour les traiter plus tard
				if len(p.SubProducts) > 0 {
					toAdd = append(toAdd, p.SubProducts...)
				}
			}
		}

		// On traite les sous-produits extraits
		for _, sp := range toAdd {
			if _, outOfSchedule := unavailable[sp.ProductID]; outOfSchedule {
				continue
			}
			// On ne garde le sous-produit que s'il est disponible (canal + mode)
			if sp.IsAvailableOnSNO != nil && *sp.IsAvailableOnSNO && sp.IsAvailableForOrderType(deliveryType) && !sp.IsHiddenByStatus() {
				finalProducts = append(finalProducts, sp)
			}
		}

		// --- ÉTAPE 2 : Nettoyage final ---
		// Maintenant que finalProducts contient exactement ce qu'on veut renvoyer,
		// on peut nettoyer sans crainte de casser la logique de filtrage.
		for i := range finalProducts {
			s.cleanProductForSNO(&finalProducts[i], deliveryType)
		}

		// Si on a des produits, on ajoute la catégorie au menu filtré
		if len(finalProducts) > 0 {
			pt.Products = finalProducts
			filtered = append(filtered, pt)
		}
	}

	menu.ProductTypes = filtered
	menu.LoyaltyPrograms, _ = s.repo.GetLoyaltyPrograms(ctx, merchantID, deliveryType)
	menu.Discounts, _ = s.repo.GetDiscounts(ctx, merchantID, deliveryType, now)

	return &MenuResponse{
		Status: "1",
		Menu:   menu,
	}, nil
}

func (s *Service) GetMerchantStatus(ctx context.Context, merchantID string) (*MerchantStatus, error) {

	// On récupère timezone pour reproduire PHP
	_, tz, err := s.repo.GetMerchantIDAndTZFromMerchantID(ctx, merchantID)
	if err != nil {
		return nil, err
	}

	now := time.Now().In(helpers.MerchantLocation(ctx, tz))

	dow := helpers.ISOWeekday(now)
	currentTime := now.Format("15:04:05")

	return s.repo.GetMerchantStatus(ctx, merchantID, dow, currentTime)
}

// resolveOrderCustomer résout le client d'une commande ScanNOrder, au calcul
// en direct comme à la création (CreateOrderSNO s'appuie sur GetPricingSNO) :
// les récompenses affichées sont donc celles de la commande enregistrée.
//
//   - Sur place, le client de la réservation en cours sur la table (QR de
//     table) passe en premier ; sans réservation, c'est le téléphone saisi au
//     paiement, comme à emporter. Avant, une commande sur place sans
//     réservation n'avait pas de client (ni fidélité, ni statistiques) alors
//     que le téléphone était demandé.
//   - Le client saisi est retrouvé par son téléphone parmi les fiches de
//     l'établissement. Un échec de recherche fait échouer la requête plutôt
//     que de risquer un doublon de fiche.
func (s *Service) resolveOrderCustomer(ctx context.Context, req *models.PricingRequest, merchantID string) error {
	if req.Order.OrderType == "IN" {
		bookingCustomer, err := s.repo.GetCustomerFromQR(ctx, req.QRCode)
		if err != nil {
			// Non bloquant, comme avant : on retombe sur le client saisi.
			logger.FromContext(ctx).Warn("SNO: booking customer lookup failed", zap.Error(err))
		} else if bookingCustomer != nil {
			req.Order.Customer = bookingCustomer
		}
	}
	if req.Order.Customer == nil {
		return nil
	}
	req.Order.Customer.MerchantID = &merchantID
	customer, err := s.repo.GetCustomerByPhone(ctx, *req.Order.Customer)
	if err != nil {
		// Ne JAMAIS continuer avec un lookup échoué : le risque est de
		// créer un nouveau client alors qu'il existe déjà (doublon
		// silencieux). On échoue la requête plutôt que de deviner.
		logger.FromContext(ctx).Error("SNO: customer phone lookup failed", zap.Error(err))
		return fmt.Errorf("customer_lookup_failed: %w", err)
	}
	req.Order.Customer = customer
	return nil
}

func (s *Service) GetPricingSNO(ctx context.Context, req *models.PricingRequest) (*models.PricingResponse, error) {

	// 🔹 1. Récupérer merchant via QR
	merchant, err := s.repo.GetMerchantByQR(ctx, req.QRCode) // déjà fait dans endpoint précédent
	if err != nil || merchant == nil {
		return &models.PricingResponse{
			Status: "qr_code_expired",
		}, nil
	}

	// 🔹 1bis. Mode de commande proposé par le marchand (cf. isOrderTypeEnabled)
	if req.Order == nil || !isOrderTypeEnabled(merchant, req.Order.OrderType) {
		orderType := ""
		if req.Order != nil {
			orderType = req.Order.OrderType
		}
		logger.FromContext(ctx).Warn("SNO pricing: order type not enabled for merchant",
			zap.String("merchant_id", merchant.MerchantID),
			zap.String("order_type", orderType),
		)
		return &models.PricingResponse{
			Status: StatusOrderTypeNotAvailable,
		}, nil
	}

	// 🔹 2. Delivery zone check
	if req.Order.OrderType == "DELIVERY" &&
		req.Order.Customer != nil {

		inZone := s.CustomerInDeliveryZone(*merchant, *req.Order.Customer) // placeholder
		req.IsInDeliveryZone = inZone.InZone
	}

	// 🔹 3. Enrich customer (resolveOrderCustomer)
	if err := s.resolveOrderCustomer(ctx, req, merchant.MerchantID); err != nil {
		return nil, err
	}

	// 🔹 4. 🔒 SECURITY: Validate and clean prices before transmission
	if err := s.validateAndCleanPricingPayload(ctx, req, merchant); err != nil {
		log := logger.FromContext(ctx)
		log.Error("Price validation failed - potential fraud attempt", zap.Error(err))
		return &models.PricingResponse{
			Status: "pricing_validation_failed",
		}, nil
	}

	// 🔹 4bis. Disponibilités horaires + disponibilité du mode de commande :
	// même forme de réponse que le contrôle de disponibilité de
	// ordersService.ComputePricing (status "success" + unavailable_products,
	// sans prix) — CreateOrderSNO refuse alors la commande
	// ("unavailable_products").
	outOfSchedule, err := s.outOfScheduleCartProducts(ctx, merchant.MerchantID, req.Order)
	if err != nil {
		return nil, err
	}
	notForOrderType, err := s.orderTypeUnavailableCartProducts(ctx, merchant.MerchantID, req.Order, outOfSchedule)
	if err != nil {
		return nil, err
	}
	if unavailable := append(outOfSchedule, notForOrderType...); len(unavailable) > 0 {
		req.MerchantID = merchant.MerchantID
		req.IsSNO = true
		return &models.PricingResponse{
			Status:             "success",
			OrderRequest:       req,
			UnavailableProduct: unavailable,
		}, nil
	}

	// 🔹 5. Timezone logic (IDENTIQUE PHP)
	now := time.Now().In(helpers.MerchantLocation(ctx, merchant.Timezone))

	req.MerchantID = merchant.MerchantID
	req.IsSNO = true
	req.Channel = models.ChannelSNO
	// 1 = lundi, ..., 7 = dimanche (1-7 standard)
	req.DayOfWeek = helpers.ISOWeekday(now)
	req.Time = now.Format("2006-01-02 15:04:05")

	pricing, err := s.orderingService.ComputePricing(ctx, req)
	if err != nil {
		return nil, err
	}
	if pricing == nil {
		// ComputePricing renvoie (nil, nil) quand les infos de pricing du
		// marchand sont introuvables : erreur explicite plutôt que panique.
		return nil, fmt.Errorf("pricing unavailable for merchant %s", merchant.MerchantID)
	}

	pricing.IsOrderable = pricing.OrderRequest.IsOrderable
	if pricing.OrderRequest.Order != nil && pricing.OrderRequest.Order.OrderType == "DELIVERY" {
		pricing.IsOrderable = pricing.OrderRequest.IsOrderable && pricing.OrderRequest.IsInDeliveryZone
		if !pricing.OrderRequest.IsInDeliveryZone {
			pricing.NotOrderableReason = "out_of_delivery_zone"
		}
	}
	pricing.OrderRequest.IsSNO = true
	pricing.OrderRequest.Order.IsPaid = false
	if req.Order.Customer != nil {
		pricing.CustomerMarketingConsent = req.Order.Customer.KnownMarketingConsent
	}

	// 🔹 6. Appel module ORDERING (prices now sanitized)
	return pricing, nil
}

// outOfScheduleCartProducts liste les produits du panier hors créneau horaire,
// au format UnavailableProductInfo du pricing (status "out_of_schedule").
func (s *Service) outOfScheduleCartProducts(ctx context.Context, merchantID string, order *models.OrderRequest) ([]models.UnavailableProductInfo, error) {
	if order == nil || len(order.Products) == 0 {
		return nil, nil
	}
	unavailable, err := s.unavailableProductsNow(ctx, merchantID)
	if err != nil {
		return nil, err
	}

	var result []models.UnavailableProductInfo
	seen := make(map[string]bool)
	for _, p := range order.Products {
		name, outOfSchedule := unavailable[p.ProductID]
		if !outOfSchedule || seen[p.ProductID] {
			continue
		}
		seen[p.ProductID] = true
		productID, _ := strconv.ParseInt(p.ProductID, 10, 64)
		result = append(result, models.UnavailableProductInfo{
			ProductID: productID,
			Name:      name,
			Status:    models.UnavailableStatusOutOfSchedule,
		})
	}
	return result, nil
}

// orderTypeUnavailableCartProducts liste les produits du panier indisponibles
// pour le mode de la commande (available_in/take_away/delivery à FALSE), au
// format UnavailableProductInfo (status "not_available_for_order_type"). Le
// mode vide/inconnu retombe sur TAKE_AWAY. Les produits déjà signalés
// (alreadyReported, ex. hors créneau) ne sont pas répétés.
func (s *Service) orderTypeUnavailableCartProducts(ctx context.Context, merchantID string, order *models.OrderRequest, alreadyReported []models.UnavailableProductInfo) ([]models.UnavailableProductInfo, error) {
	if order == nil || len(order.Products) == 0 {
		return nil, nil
	}

	seen := make(map[string]bool, len(alreadyReported))
	for _, p := range alreadyReported {
		seen[strconv.FormatInt(p.ProductID, 10)] = true
	}
	productIDs := make([]string, 0, len(order.Products))
	for _, p := range order.Products {
		if !seen[p.ProductID] {
			productIDs = append(productIDs, p.ProductID)
		}
	}

	notAvailable, err := s.repo.GetProductsNotAvailableForOrderType(ctx, merchantID, models.NormalizeOrderType(order.OrderType), productIDs)
	if err != nil {
		return nil, err
	}

	var result []models.UnavailableProductInfo
	for _, id := range productIDs {
		name, ko := notAvailable[id]
		if !ko || seen[id] {
			continue
		}
		seen[id] = true
		productID, _ := strconv.ParseInt(id, 10, 64)
		result = append(result, models.UnavailableProductInfo{
			ProductID: productID,
			Name:      name,
			Status:    models.UnavailableStatusNotAvailableForOrderType,
		})
	}
	return result, nil
}

// validateAndCleanPricingPayload ensures all prices come from the database
// This is a critical security function that prevents client-side price manipulation
func (s *Service) validateAndCleanPricingPayload(ctx context.Context, req *models.PricingRequest, merchant *models.MerchantRow) error {
	log := logger.FromContext(ctx)

	if req.Order == nil || len(req.Order.Products) == 0 {
		return nil
	}

	// --- STEP 1: Collect all product and option IDs from payload ---
	productIDs := make([]string, 0)
	optionIDs := make(map[string]bool)

	for _, product := range req.Order.Products {
		productIDs = append(productIDs, product.ProductID)

		// Collect option IDs from configuration
		if product.Config != nil && product.Config.Attributes != nil {
			for _, attr := range product.Config.Attributes {
				for _, opt := range attr.Options {
					optionIDs[opt.ID] = true
				}
			}
		}
	}

	// --- STEP 2: Fetch official prices from database ---
	officialProductPrices, err := s.repo.GetProductPricesForSNO(ctx, merchant.MerchantID, productIDs)
	if err != nil {
		log.Error("Failed to fetch official product prices", zap.Error(err))
		return fmt.Errorf("pricing_fetch_failed: %w", err)
	}

	// Validate all products exist in database
	for _, productID := range productIDs {
		if _, exists := officialProductPrices[productID]; !exists {
			log.Warn("SECURITY: Client sent invalid product ID",
				zap.String("product_id", productID),
				zap.String("merchant_id", merchant.MerchantID),
			)
			return fmt.Errorf("invalid_product_id: %s", productID)
		}
	}

	// Options (if any)
	optIDList := make([]string, 0, len(optionIDs))
	for id := range optionIDs {
		optIDList = append(optIDList, id)
	}

	officialOptions := make(map[string]SNOConfigurationOption)
	if len(optIDList) > 0 {
		officialOptions, err = s.repo.GetConfigurationOptionsForSNO(ctx, optIDList)
		if err != nil {
			log.Error("Failed to fetch official option prices", zap.Error(err))
			return fmt.Errorf("option_pricing_fetch_failed: %w", err)
		}

		// Validate all options exist in database
		for _, optionID := range optIDList {
			if _, exists := officialOptions[optionID]; !exists {
				log.Warn("SECURITY: Client sent invalid configuration option ID",
					zap.String("option_id", optionID),
					zap.String("merchant_id", merchant.MerchantID),
				)
				return fmt.Errorf("invalid_option_id: %s", optionID)
			}
		}
	}

	// --- STEP 3: OVERWRITE payload prices with database values ---
	orderType := req.Order.OrderType

	for i := range req.Order.Products {
		product := &req.Order.Products[i]

		// Overwrite product price based on order type and database values
		officialPrices := officialProductPrices[product.ProductID]
		switch orderType {
		case "DELIVERY":
			product.Price = int(officialPrices["price_delivery"])
		case "TAKE_AWAY":
			product.Price = int(officialPrices["price_take_away"])
		default: // "IN"
			product.Price = int(officialPrices["price"])
		}

		log.Debug("Product price normalized from database",
			zap.String("product_id", product.ProductID),
			zap.String("order_type", orderType),
			zap.Int("official_price", product.Price),
		)

		// Overwrite configuration option prices with database values. The client only
		// sends option IDs: the title is filled here so that downstream consumers (Stripe
		// Checkout line description) can display the chosen options.
		if product.Config != nil && product.Config.Attributes != nil {
			for _, attr := range product.Config.Attributes {
				for i, opt := range attr.Options {
					if official, exists := officialOptions[opt.ID]; exists {
						attr.Options[i].ExtraPrice = official.ExtraPrice
						if official.Title != "" {
							title := official.Title
							attr.Options[i].Label = &title
						}

						log.Debug("Option price normalized from database",
							zap.String("option_id", opt.ID),
							zap.Int("official_extra_price", official.ExtraPrice),
						)
					}
				}
			}
		}
	}

	return nil
}

// resolveOrderRef convertit l'id reçu sur une route publique ScanNOrder en
// order_id interne. Phase 2 (docs/SCANNORDER_PUBLIC_ORDER_ID.md, D1) : seul
// l'id public est accepté — l'id interne, séquentiel, permettait de lire ou
// d'annuler la commande d'un autre client en parcourant les numéros. Un id
// interne, un id public inconnu, ou appartenant à un autre marchand que celui
// du QR code, renvoie models.ErrNotFound, sans requête pour l'id interne.
func (s *Service) resolveOrderRef(ctx context.Context, qr, orderRef string) (string, error) {
	if !helpers.IsOrderPublicID(orderRef) {
		return "", models.ErrNotFound
	}
	orderID, err := s.repo.GetOrderIDByPublicID(ctx, qr, orderRef)
	if err != nil {
		return "", err
	}
	if orderID == "" {
		return "", models.ErrNotFound
	}
	return orderID, nil
}

// GetOrderSNO renvoie la commande désignée par orderRef (id public, ou id
// interne pendant la phase 1) pour la page de suivi ScanNOrder.
func (s *Service) GetOrderSNO(ctx context.Context, qr, orderRef string) (*PublicSNOOrder, error) {
	orderID, err := s.resolveOrderRef(ctx, qr, orderRef)
	if err != nil {
		return nil, err
	}
	return s.getOrderSNOByID(ctx, qr, orderID)
}

func (s *Service) getOrderSNOByID(ctx context.Context, qr, orderID string) (*PublicSNOOrder, error) {
	log := logger.FromContext(ctx)

	// 🔹 1. Récupérer merchant via QR
	merchant, err := s.repo.GetMerchantByQR(ctx, qr) // déjà fait dans endpoint précédent
	if err != nil || merchant == nil {
		return nil, err
	}

	// 🔹 1. Appel OrderLifeCycle (comme PHP require_once)
	response, err := s.orderingService.ComputeGetOrder(ctx, merchant.MerchantID, orderID)
	if err != nil {
		log.Error("ComputeGetOrder", zap.Error(err))
		return nil, err
	}
	if response == nil || len(response.Orders) == 0 {
		return nil, models.ErrNotFound
	}

	order := response.Orders[0]
	// The internal delivery_session (which lists every other customer of the tour) must
	// never be serialized on this public endpoint. Drop it from the embedded order; the
	// GDPR-safe projection is attached separately below.
	order.DeliverySession = nil
	publicOrder := &PublicSNOOrder{Order: &order}

	// 🔹 2. Chercher delivery session
	deliverySessionID, err := s.repo.GetDeliverySessionByOrderID(ctx, orderID)
	if err != nil {
		log.Error("GetDeliverySessionByOrderID", zap.String("order_id", orderID), zap.Error(err))
		return nil, err
	}

	// 🔹 3. Si session trouvée → enrichir avec la projection publique filtrée (RGPD)
	if deliverySessionID != nil {
		log.Info("Order linked to delivery session",
			zap.String("order_id", orderID),
			zap.String("delivery_session_id", *deliverySessionID),
		)

		session, err := s.deliverySessionService.FetchDeliverySession(ctx, merchant.MerchantID, *deliverySessionID)
		if err != nil {
			log.Error("FetchDeliverySession", zap.String("delivery_session_id", *deliverySessionID), zap.Error(err))
			return nil, err
		}

		publicOrder.DeliverySession = toPublicDeliverySession(session, orderID)
	}

	return publicOrder, nil
}

// deliveryStopTerminalStatuses are the per-stop FSM states that mean a stop is already
// served (no longer ahead of the caller). Mirrors the terminal set used by the delivery
// session repository.
var deliveryStopTerminalStatuses = map[string]struct{}{
	"delivered": {},
	"failed":    {},
	"canceled":  {},
}

// toPublicDeliverySession maps the internal (merchant-facing) delivery session to the
// GDPR-safe projection exposed to the SNO tracking client. It exposes only the delivery
// man's first name + live position, the session status, and a non-identifying rank of the
// caller's own stop in the tour. No other customer's data is ever copied out.
func toPublicDeliverySession(session *models.DeliverySession, currentOrderID string) *PublicDeliverySession {
	if session == nil {
		return nil
	}

	pub := &PublicDeliverySession{
		DeliverySessionID: session.DeliverySessionID,
		Status:            session.Status,
		DeliveryMan: PublicDeliveryMan{
			FirstName: session.DeliveryMan.FirstName,
			Lat:       session.DeliveryMan.Lat,
			Lng:       session.DeliveryMan.Lng,
			Status:    session.DeliveryMan.Status,
		},
	}

	// session.Orders is ordered by delivery priority ASC. We only expose counts derived
	// from it — never the orders themselves.
	if total := len(session.Orders); total > 0 {
		pub.TotalStops = &total

		stopsBefore := 0
		for _, o := range session.Orders {
			if o.OrderID == currentOrderID {
				sb := stopsBefore
				pub.StopsBeforeYou = &sb
				break
			}
			// Count stops still to be served ahead of the caller (non-terminal).
			if o.DeliveryStop == nil {
				stopsBefore++
				continue
			}
			if _, terminal := deliveryStopTerminalStatuses[o.DeliveryStop.Status]; !terminal {
				stopsBefore++
			}
		}
	}

	return pub
}

func (s *Service) CancelOrderSNO(ctx context.Context, qr, orderRef string) (map[string]interface{}, error) {
	log := logger.FromContext(ctx)

	// 1️⃣ Merchant depuis QR
	merchantID, err := s.repo.GetMerchantIDByQR(ctx, qr)
	if err != nil {
		return nil, err
	}
	if merchantID == nil {
		return map[string]interface{}{"status": "cannot_retrieve_merchant"}, nil
	}

	// 2️⃣ Récupérer commande (id public -> id interne pour toute la suite)
	orderID, err := s.resolveOrderRef(ctx, qr, orderRef)
	if err != nil {
		return nil, err
	}
	orderResp, err := s.getOrderSNOByID(ctx, qr, orderID)
	if err != nil {
		return nil, err
	}
	if orderResp == nil {
		return map[string]interface{}{
			"status": "cannot_retrieve_order",
			"order":  orderRef,
		}, nil
	}

	// 3️⃣ Vérifier état terminal
	state := fmt.Sprintf("%v", orderResp.State)
	if state == "CLOSED" || state == "DONE" {
		return map[string]interface{}{"status": "order_closed"}, nil
	}

	// 4️⃣ Garde merchant_approval : bloquer si le restaurant a déjà accepté
	if orderResp.MerchantApproval == "ACCEPTED" {
		return nil, models.ErrOrderAlreadyAccepted
	}

	// 5️⃣ Garde temporelle : bloquer après 60 secondes
	if time.Now().Unix()-time.Unix(orderResp.CreationDate, 0).Unix() > 60 {
		return nil, models.ErrTooLateToDeleteOrder
	}

	// 6️⃣ Récupérer le paiement Stripe s'il existe (non-bloquant si absent)
	var stripeIntentID, stripeAccountID string
	for _, p := range orderResp.Payments {
		if p.MOP == models.PaymentStripe && p.Enabled {
			stripeIntentID, stripeAccountID, err = s.repo.GetStripePaymentForOrder(ctx, orderID)
			if err != nil {
				// Non-bloquant : commande annulée même si lecture Stripe échoue.
				// Risque accepté : remboursement silencieusement absent — monitorer via logs.
				log.Error("CancelOrderSNO: stripe payment lookup failed, proceeding without refund",
					zap.String("order_id", orderID), zap.Error(err))
			}
			break
		}
	}

	// 7️⃣ Annulation DB complète (rewards, QR, payments, cache, intégrations)
	if err := s.orderLifeCycleSvc.DeleteOrder(ctx, models.DenyOrderInput{
		OrderID:            orderID,
		MerchantID:         *merchantID,
		UserID:             "SNO_CUSTOMER",
		DeletionReasonID:   "SNO_CUSTOMER_CANCELLED",
		DeletionReasonType: "scannorder",
		DeletionComment:    "Annulée par le client ScanNOrder",
	}); err != nil {
		return nil, err
	}

	// 8️⃣ Remboursement Stripe asynchrone (déclenché après succès de l'annulation DB)
	if stripeIntentID != "" && stripeAccountID != "" {
		s.StripeManager.RefundOrCancelAsync(stripeclient.RefundRequest{
			IntentID:  stripeIntentID,
			AccountID: stripeAccountID,
		})
	}

	return map[string]interface{}{"status": "cancelled"}, nil
}

func (s *Service) CreateOrderSNO(ctx context.Context, req *models.PricingRequest) (models.CreateOrderResult, error) {
	log := logger.FromContext(ctx)

	// 1️⃣ Merchant via QR
	merchant, err := s.repo.GetMerchantByQR(ctx, req.QRCode)
	if err != nil {
		log.Error("GetMerchantByQR", zap.Error(err))
		return models.CreateOrderResult{Status: "error_001"}, err
	}
	if merchant == nil {
		log.Error("GetMerchantByQR - no merchant found for qr " + req.QRCode)
		return models.CreateOrderResult{Status: "qr_code_expired"}, nil
	}

	req.Merchant = merchant
	req.MerchantID = merchant.MerchantID

	// LOT B B2b-2 (§7.5) : Scan&Order est un "canal en ligne" — coupé pour
	// un marchand suspended. Vérifié ici, avant tout le reste, pour ne
	// jamais construire une commande pour un marchand qui ne doit plus en
	// recevoir en ligne.
	suspended, err := s.repo.IsMerchantSuspended(ctx, req.MerchantID)
	if err != nil {
		log.Error("IsMerchantSuspended", zap.Error(err))
		return models.CreateOrderResult{Status: "error_003"}, err
	}
	if suspended {
		return models.CreateOrderResult{Status: "merchant_suspended"}, nil
	}

	// QR de table : la note de la table, sans Stripe
	// (docs/commande-a-table.md).
	if isTableQR(merchant) {
		return s.createTableOrderSNO(ctx, req)
	}

	// Carte consultable sans compte Stripe (docs/scannorder-carte-sans-stripe.md),
	// mais aucune commande sans encaissement possible : refus avant toute
	// écriture. Sans ce contrôle, une commande sur place ou programmée (qui
	// échappent à la vérification d'ouverture) était insérée puis le checkout
	// déréférençait un AccountID nil.
	if !onlineOrderingEnabled(merchant, suspended) {
		return models.CreateOrderResult{Status: StatusOnlineOrderingUnavailable}, nil
	}

	// Mode de commande proposé par le marchand — avant la vérif d'ouverture,
	// que IN contourne (cf. isOrderTypeEnabled).
	if req.Order == nil || !isOrderTypeEnabled(merchant, req.Order.OrderType) {
		orderType := ""
		if req.Order != nil {
			orderType = req.Order.OrderType
		}
		log.Warn("SNO create order: order type not enabled for merchant",
			zap.String("merchant_id", merchant.MerchantID),
			zap.String("order_type", orderType),
		)
		return models.CreateOrderResult{Status: StatusOrderTypeNotAvailable}, nil
	}

	order := req.Order
	orderType := order.OrderType

	// 2️⃣ Vérif POS ouvert (sauf IN)
	if order.EstimatedReady == "" && orderType != "IN" {
		now := time.Now().In(helpers.MerchantLocation(ctx, merchant.Timezone))

		req.DayOfWeek = helpers.ISOWeekday(now)
		// 1 = lundi, ..., 7 = dimanche (1-7 standard)
		req.Time = now.Format("2006-01-02 15:04:05")

		status, err := s.repo.GetMerchantStatus(ctx, req.MerchantID, req.DayOfWeek, req.Time)
		if err != nil {
			log.Error("GetMerchantStatus", zap.Error(err))
			return models.CreateOrderResult{Status: "error_002"}, err
		}
		if !status.IsOpen {
			return models.CreateOrderResult{Status: "pos_closed"}, nil
		}
	}

	// 3️⃣ SWITCH TYPE COMMANDE (LOGIQUE PHP IDENTIQUE)

	switch orderType {

	case "IN":
		// Le client (réservation en cours sur la table, sinon téléphone saisi)
		// est résolu par GetPricingSNO, appelé plus bas : la commande prend le
		// client du calcul de prix. Avant, le client saisi était remplacé par
		// celui de la réservation, ou par aucun.

		booking, _ := s.repo.GetBooking(ctx, req.QRCode)
		if booking != nil {
			order.BookingID = &booking.BookingID
		}

		order.MerchantApproval = "ACCEPTED"
		order.BrandStatus = "PENDING"

		/*
			if merchant.LocationID != "" {
				append(order.Locations, models.OrderLocation{
					LocationID: merchant.LocationID,
				})
			}

		*/

	case "DELIVERY":
		// Horaires de livraison (delivery_hours) : propres à ScanNOrder, le POS
		// et les autres canaux ne les appliquent pas (cf. delivery_hours.go).
		deliveryHours, err := s.repo.GetDeliveryHours(ctx, merchant.MerchantID)
		if err != nil {
			log.Error("GetDeliveryHours", zap.Error(err))
			return models.CreateOrderResult{Status: "error_005"}, err
		}
		now := time.Now().In(helpers.MerchantLocation(ctx, merchant.Timezone))
		if !isDeliveryOpenAt(deliveryHours, deliveryRequestedAt(order, now)) {
			return models.CreateOrderResult{Status: StatusDeliveryClosed}, nil
		}

		zone_result := s.CustomerInDeliveryZone(*merchant, *order.Customer)
		if !zone_result.InZone {
			return models.CreateOrderResult{Status: "address_too_far",
				Message: "Address located at " + strconv.Itoa(int(zone_result.DistanceMeters)) + "m from merchant (limited at " + strconv.Itoa(int(merchant.DeliveryDistanceLimit)) + "m for merchant " + merchant.MerchantID + ")"}, nil
		}

		order.OnlinePayment = true
		order.MerchantApproval = "PENDING_APPROVAL"

		// TODO nettoyage client
		// 🔥 Nettoyage EXACT PHP
		/*
			customer := order.Customer
			delete(customer, "customer_id")
			delete(customer, "customer_door_number")
			delete(customer, "customer_floor_number")
			delete(customer, "customer_additional_address")
			delete(customer, "customer_business_name")
			delete(customer, "customer_birthdate")
			delete(customer, "customer_additional_info")
			delete(customer, "customer_temporary_address")
			delete(customer, "customer_temporary_lat")
			delete(customer, "customer_temporary_lng")
			delete(customer, "customer_temporary_door_number")
			delete(customer, "customer_temporary_floor_number")
			delete(customer, "customer_temporary_additional_address")
		*/

		fallthrough

	case "TAKE_AWAY":
		if order.Customer.Tel != nil {
			order.Customer.MerchantID = &merchant.MerchantID
			customer, err := s.repo.GetCustomerByPhone(ctx, *order.Customer)
			if err != nil {
				// Même garde qu'en pricing (GetPricingSNO) : un lookup client
				// qui échoue ne doit jamais être traité comme "client
				// inconnu" silencieusement, sous peine de recréer un
				// doublon pour un client existant.
				log.Error("CreateOrderSNO: customer phone lookup failed", zap.Error(err))
				return models.CreateOrderResult{Status: "error_customer_lookup"}, err
			}
			order.Customer = customer
		}

		order.OnlinePayment = true
		order.MerchantApproval = "PENDING_APPROVAL"
	}

	// 3️⃣bis Client bloqué par le marchand (docs/CUSTOMER_BLOCKING.md) : refus
	// générique, sans rien révéler. Contrôle limité à la CRÉATION de commande :
	// le pricing (GetPricingSNO, appelé en direct pendant la composition du
	// panier) ne doit jamais répondre en erreur à un client bloqué. Placé avant
	// le pricing et avant tout paiement Stripe ; un lookup en échec n'est jamais
	// traité comme "non bloqué".
	if orderTypeChecksBlockedCustomer(orderType) {
		blocked, err := s.repo.IsCustomerBlocked(ctx, merchant.MerchantID, order.Customer)
		if err != nil {
			log.Error("CreateOrderSNO: blocked customer lookup failed", zap.Error(err))
			return models.CreateOrderResult{Status: "error_customer_block_lookup"}, err
		}
		if blocked {
			// Journal interne uniquement (jamais renvoyé au client).
			log.Warn("SNO order refused: customer blocked by merchant",
				zap.String("merchant_id", merchant.MerchantID),
				zap.String("order_type", orderType),
			)
			return models.CreateOrderResult{Status: StatusOrderUnavailable}, nil
		}
	}

	// 4️⃣ PRICING
	pricingResp, err := s.GetPricingSNO(ctx, req)
	if err != nil {
		log.Error("GetPricingSNO", zap.Error(err))
		return models.CreateOrderResult{Status: "error_003"}, err
	}

	if pricingResp.Status != "success" {
		return models.CreateOrderResult{Status: pricingResp.Status}, nil
	}

	// Le pricing répond "success" même quand des produits sont indisponibles
	// (liste UnavailableProduct non vide). Sans cette garde, un produit
	// 'not_available' passait jusqu'à la création (validateProductAvailability
	// ne bloque que 'out_of_stock') et pouvait être commandé et payé via SNO.
	// Même statut que le gate de order_life_cycle pour un traitement front unifié.
	if len(pricingResp.UnavailableProduct) > 0 {
		names := make([]string, 0, len(pricingResp.UnavailableProduct))
		for _, p := range pricingResp.UnavailableProduct {
			names = append(names, p.Name)
		}
		return models.CreateOrderResult{
			Status:  "unavailable_products",
			Message: strings.Join(names, ", "),
		}, nil
	}

	// Minimum de commande en livraison (cf. minimumCartNotReached).
	if minimumCartNotReached(pricingResp) {
		log.Warn("SNO order refused: minimum cart for delivery not reached",
			zap.String("merchant_id", merchant.MerchantID),
			zap.Int("ttc", pricingResp.OrderRequest.Order.TTC),
			zap.Int("minimum", pricingResp.OrderRequest.MinimumCartForDeliveryOrder),
		)
		return models.CreateOrderResult{Status: StatusMinimumCartNotReached}, nil
	}

	orderReq := pricingResp.OrderRequest
	order = orderReq.Order

	// 5️⃣ Champs internes
	var ScannorderOwner = "SCANNORDER"
	order.CreatedBy = &ScannorderOwner
	order.IsSNO = true
	order.Payments = []models.PaymentPayload{}
	order.CashRegisterId = &ScannorderOwner

	// 5️⃣bis Suites (sur place) : répartition selon l'étape des catégories, la
	// première suite part tout de suite, les suivantes au délai Scan&Order de
	// l'établissement (0 = réclamées depuis la caisse). Non bloquant : en cas
	// d'échec, tout part tout de suite comme avant.
	if order.OrderType == "IN" && s.orderLifeCycleSvc != nil {
		delay := s.orderLifeCycleSvc.SnoCourseDelayMinutes(ctx, orderReq.Merchant.MerchantID)
		if err := s.orderLifeCycleSvc.AssignCoursesFromCategories(ctx, orderReq.Merchant.MerchantID, order, delay); err != nil {
			log.Warn("SNO course assignment failed, order sent at once", zap.Error(err))
			order.Courses = nil
			for i := range order.Products {
				order.Products[i].Course = nil
			}
		}
	}

	// 6️⃣ Création commande BDD
	newOrder, err := s.orderLifeCycleSvc.CreateOrder(ctx, &models.RequestObject{
		MerchantID:         orderReq.Merchant.MerchantID,
		Order:              *orderReq.Order,
		UpsellSuggestionID: req.UpsellSuggestionID,
	})
	if err != nil {
		if errors.Is(err, models.ErrRewardUnavailable) {
			// Récompense de fidélité utilisée entre-temps par une autre
			// commande (détecté avant toute écriture) : le front recalcule.
			log.Warn("SNO order refused: loyalty reward no longer available", zap.Error(err))
			return models.CreateOrderResult{Status: StatusRewardUnavailable}, nil
		}
		log.Error("CreateOrder", zap.Error(err))
		return models.CreateOrderResult{Status: "error_003"}, err
	}

	if newOrder.Status == "1" || newOrder.Status == "success" {
		s.recordOrderAttribution(ctx, req, orderReq.Merchant.MerchantID, newOrder.OrderID)
	}

	if (newOrder.Status == "1" || newOrder.Status == "success") && newOrder.Action == "payment" {

		order.OrderID = &newOrder.OrderID
		order.PublicID = &newOrder.PublicID
		req.CheckoutSessionType = "full_order"

		checkout, err := s.StripeManager.CreateCheckoutSession(stripeclient.CheckoutSessionRequestObject{
			Order:               order,
			Merchant:            merchant,
			QRCode:              req.QRCode,
			CheckoutSessionType: req.CheckoutSessionType,
			BaseURL:             s.cfg.SNORedirectBaseURL,
		})

		if err != nil {
			log.Error("CreateOrder", zap.Error(err))
			return models.CreateOrderResult{Status: "error_004"}, err
		}

		newOrder.CheckoutSession = &models.WRCheckoutSession{
			Status:      "success",
			RedirectURL: checkout.URL,
			URL:         checkout.URL,
		}
	}

	return *newOrder, nil
}

func (s *Service) CustomerInDeliveryZone(merchant models.MerchantRow, customer models.CustomerRequest) DeliveryZoneResult {
	if customer.Lat == nil || customer.Lng == nil {
		return DeliveryZoneResult{
			InZone: false,
		}
	}
	const earthRadius = 6371000.0 // mètres

	lat1 := merchant.Lat * math.Pi / 180
	lon1 := merchant.Lng * math.Pi / 180
	lat2 := *customer.Lat * math.Pi / 180
	lon2 := *customer.Lng * math.Pi / 180

	dLat := lat2 - lat1
	dLon := lon2 - lon1

	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1)*math.Cos(lat2)*
			math.Sin(dLon/2)*math.Sin(dLon/2)

	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	distanceMeters := earthRadius * c
	distanceKm := distanceMeters / 1000

	return DeliveryZoneResult{
		InZone:         merchant.DeliveryDistanceLimit >= distanceMeters,
		DistanceMeters: distanceMeters,
		DistanceKm:     distanceKm,
		EstimatedFee:   int(merchant.DeliveryFees),
	}
}

// CheckDeliveryZone vérifie si un client est dans la zone de livraison
// et retourne les informations de livraison (frais minima, frais de livraison)
func (s *Service) CheckDeliveryZone(ctx context.Context, qrCode string, req *DeliveryCheckRequest) (*DeliveryCheckResponse, error) {
	log := logger.FromContext(ctx)

	log.Info("CheckDeliveryZone called", zap.String("qr_code", qrCode), zap.Float64("lat", req.Lat), zap.Float64("lng", req.Lng))

	// 1️⃣ Retrieve merchant from QR code
	merchant, err := s.repo.GetMerchantByQR(ctx, qrCode)
	if err != nil {
		log.Error("GetMerchantByQR failed", zap.Error(err))
		return &DeliveryCheckResponse{
			Status:  "error",
			Message: "Failed to retrieve merchant information",
		}, err
	}

	if merchant == nil {
		log.Warn("QR code expired or invalid", zap.String("qr_code", qrCode))
		return &DeliveryCheckResponse{
			Status:  "qr_code_expired",
			Message: "QR code is expired or invalid",
		}, nil
	}

	// 2️⃣ Convert the delivery check request coordinates to CustomerRequest format
	customer := models.CustomerRequest{
		Lat: &req.Lat,
		Lng: &req.Lng,
	}

	// 3️⃣ Check if customer is in delivery zone
	zoneResult := s.CustomerInDeliveryZone(*merchant, customer)

	log.Info("Delivery zone check result",
		zap.Bool("in_zone", zoneResult.InZone),
		zap.Float64("distance_km", zoneResult.DistanceKm),
		zap.Float64("distance_limit_km", merchant.DeliveryDistanceLimit/1000),
		zap.Int("estimated_fee", zoneResult.EstimatedFee),
	)

	// 4️⃣ Prepare response based on zone check
	if !zoneResult.InZone {
		return &DeliveryCheckResponse{
			Status:                  "out_of_delivery_zone",
			Message:                 "Désolé, nous ne livrons pas encore dans cette zone.",
			DistanceKm:              zoneResult.DistanceKm,
			DeliveryDistanceLimitKm: merchant.DeliveryDistanceLimit / 1000,
		}, nil
	}

	// 5️⃣ Extract minimum cart amount and delivery fees from merchant data
	// Minimum de commande = minimum_cart_for_delivery_order (même valeur que
	// MinimumOrderAmount de la fiche marchand et que le contrôle du pricing).
	// delivery_fees_limit est le seuil de livraison OFFERTE, pas un minimum.
	minOrderAmount := merchant.MinimumCartForDeliveryOrder
	deliveryFee := zoneResult.EstimatedFee

	return &DeliveryCheckResponse{
		Status:                  "in_delivery_zone",
		MinOrderAmount:          minOrderAmount,
		DeliveryFee:             deliveryFee,
		DistanceKm:              zoneResult.DistanceKm,
		DeliveryDistanceLimitKm: merchant.DeliveryDistanceLimit / 1000,
	}, nil
}

// GetLoyaltyProgress renvoie la progression fidélité du client que l'appareil
// reconnaît par son téléphone (mémorisé après une commande). Même règle de
// reconnaissance que le calcul du prix (D9) ; aucun nom, aucune coordonnée
// n'est renvoyé. Numéro inconnu : Recognized faux.
func (s *Service) GetLoyaltyProgress(ctx context.Context, qrCode, tel string) (*LoyaltyProgressResponse, error) {
	empty := &LoyaltyProgressResponse{Programs: []LoyaltyProgramProgress{}, Rewards: []LoyaltyAvailableReward{}}
	tel = strings.TrimSpace(tel)
	if tel == "" {
		return empty, nil
	}
	merchantID, _, err := s.repo.GetMerchantIDAndTZFromQR(ctx, qrCode)
	if err != nil || merchantID == "" {
		logMerchantLookupFailure(ctx, logger.FromContext(ctx), "GetLoyaltyProgress", qrCode, err)
		return empty, nil
	}
	customerID, err := s.repo.loyaltyCustomerID(ctx, merchantID, tel)
	if err != nil {
		return nil, err
	}
	if customerID == "" {
		return empty, nil
	}
	programs, err := s.repo.GetLoyaltyPrograms(ctx, merchantID, "")
	if err != nil {
		return nil, err
	}
	values, err := s.repo.GetLoyaltyProgressValues(ctx, customerID)
	if err != nil {
		return nil, err
	}
	rewards, err := s.repo.GetAvailableLoyaltyRewards(ctx, merchantID, customerID, time.Now())
	if err != nil {
		return nil, err
	}
	resp := &LoyaltyProgressResponse{Recognized: true, Programs: []LoyaltyProgramProgress{}, Rewards: []LoyaltyAvailableReward{}}
	for _, p := range programs {
		resp.Programs = append(resp.Programs, loyaltyProgress(p, values[p.ID]))
	}
	if rewards != nil {
		resp.Rewards = rewards
	}
	return resp, nil
}

// GetLoyaltyPrograms retrieves active loyalty programs for the QR code's merchant
func (s *Service) GetLoyaltyPrograms(ctx context.Context, qrCode string, deliveryType string) (*LoyaltyProgramsResponse, error) {
	log := logger.FromContext(ctx)

	log.Info("GetLoyaltyPrograms called", zap.String("qr_code", qrCode), zap.String("delivery_type", deliveryType))

	// 1️⃣ Get merchant ID from QR code
	merchantID, _, err := s.repo.GetMerchantIDAndTZFromQR(ctx, qrCode)
	if err != nil || merchantID == "" {
		logMerchantLookupFailure(ctx, log, "GetLoyaltyPrograms", qrCode, err)
		return &LoyaltyProgramsResponse{
			LoyaltyPrograms: []LoyaltyProgram{},
		}, nil
	}

	// 2️⃣ If no deliveryType provided, default to "DELIVERY"
	if deliveryType == "" {
		deliveryType = "DELIVERY"
	}

	log.Debug("Retrieving loyalty programs", zap.String("merchant_id", merchantID), zap.String("delivery_type", deliveryType))

	// 3️⃣ Retrieve loyalty programs from repository
	loyaltyPrograms, err := s.repo.GetLoyaltyPrograms(ctx, merchantID, deliveryType)
	if err != nil {
		log.Error("GetLoyaltyPrograms repo error", zap.Error(err))
		return nil, err
	}

	// 4️⃣ Return empty array if nil
	if loyaltyPrograms == nil {
		loyaltyPrograms = []LoyaltyProgram{}
	}

	log.Info("GetLoyaltyPrograms success", zap.Int("count", len(loyaltyPrograms)))

	return &LoyaltyProgramsResponse{
		LoyaltyPrograms: loyaltyPrograms,
	}, nil
}

// GetDiscounts retrieves active discounts for the QR code's merchant
func (s *Service) GetDiscounts(ctx context.Context, qrCode string, deliveryType string) (*DiscountsResponse, error) {
	log := logger.FromContext(ctx)

	log.Info("GetDiscounts called", zap.String("qr_code", qrCode), zap.String("delivery_type", deliveryType))

	// 1️⃣ Get merchant ID and timezone from QR code
	merchantID, tz, err := s.repo.GetMerchantIDAndTZFromQR(ctx, qrCode)
	if err != nil || merchantID == "" {
		logMerchantLookupFailure(ctx, log, "GetDiscounts", qrCode, err)
		return &DiscountsResponse{
			Discounts: []Discount{},
		}, nil
	}

	// 2️⃣ If no deliveryType provided, default to "DELIVERY"
	if deliveryType == "" {
		deliveryType = "DELIVERY"
	}

	// 3️⃣ Get current day of week in merchant's timezone
	now := time.Now().In(helpers.MerchantLocation(ctx, tz))
	dow := helpers.ISOWeekday(now)

	log.Debug("Retrieving discounts", zap.String("merchant_id", merchantID), zap.String("delivery_type", deliveryType), zap.Int("day_of_week", dow))

	// 4️⃣ Retrieve discounts from repository
	discounts, err := s.repo.GetDiscounts(ctx, merchantID, deliveryType, now)
	if err != nil {
		log.Error("GetDiscounts repo error", zap.Error(err))
		return nil, err
	}

	// 5️⃣ Return empty array if nil
	if discounts == nil {
		discounts = []Discount{}
	}

	log.Info("GetDiscounts success", zap.Int("count", len(discounts)))

	return &DiscountsResponse{
		Discounts: discounts,
	}, nil
}

// GetUpsell retrieves famous (upsell) products for the QR code's merchant, fully configured
// (attributes, options) so the frontend can open the product configuration modal directly.
// orderType (optionnel, TAKE_AWAY par défaut) filtre les produits indisponibles pour
// le mode et fixe le prix affiché.
func (s *Service) GetUpsell(ctx context.Context, qr, orderType string) (*UpsellResponse, error) {
	log := logger.FromContext(ctx)
	orderType = models.NormalizeOrderType(orderType)

	// Résolution QR → merchantID en amont : la clé de cache est indexée par
	// merchant (le contenu upsell est identique pour tous les QR du merchant),
	// ce qui la rend invalidable via InvalidateMerchantMenuCaches.
	merchantID, _, err := s.repo.GetMerchantIDAndTZFromQR(ctx, qr)
	if err != nil || merchantID == "" {
		logMerchantLookupFailure(ctx, log, "GetUpsell", qr, err)
		return &UpsellResponse{Products: []models.ProductEntry{}}, nil
	}

	upsell, err := s.getCachedUpsell(ctx, merchantID, orderType)
	if err != nil || upsell == nil {
		return upsell, err
	}

	// Filtre horaire appliqué après le cache (clé par merchant + mode, sans
	// empreinte) : la réponse en cache reste la liste complète du mode.
	unavailable, err := s.unavailableProductsNow(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	upsell.Products = withoutOutOfScheduleProducts(upsell.Products, unavailable)
	return upsell, nil
}

// getCachedUpsell lit la réponse upsell du merchant pour le mode orderType
// depuis Redis, ou la calcule et la met en cache.
func (s *Service) getCachedUpsell(ctx context.Context, merchantID, orderType string) (*UpsellResponse, error) {
	log := logger.FromContext(ctx)

	// Si Redis n'est pas configuré, on court direct à la BDD
	if s.redis == nil {
		return s.computeGetUpsell(ctx, merchantID, orderType)
	}

	// Suffixe ":<mode>" : prix et filtrage dépendent du mode. Invalidé par
	// InvalidateMerchantMenuCaches (motif merchantID:*).
	cacheKey := models.ScannorderMerchantUpsell + merchantID + ":" + orderType

	// --- ÉTAPE 1 : Chercher dans Redis ---
	cached, found := s.redis.Get(ctx, cacheKey)

	if found {
		var upsell UpsellResponse
		if err := json.Unmarshal([]byte(cached), &upsell); err == nil {
			log.Info("🧠🎯 Upsell found in Redis cache 🎯🧠")
			return &upsell, nil
		}
	}

	log.Info("🧠🚫 Upsell not found in Redis cache 🚫🧠")

	// --- ÉTAPE 2 : Appel BDD (calcul lourd : 1 GetProduct par produit populaire) ---
	upsell, err := s.computeGetUpsell(ctx, merchantID, orderType)
	if err != nil {
		return nil, err
	}

	if upsell == nil {
		return nil, nil
	}

	// --- ÉTAPE 3 : Stocker dans Redis ---
	// Invalidation active : toute mutation du menu purge cette clé via
	// redis.Client.InvalidateMerchantMenuCaches (appelé par menu.MenuService),
	// le TTL ne sert que de filet de sécurité.
	serialized, err := json.Marshal(upsell)
	if err == nil {
		if saved := s.redis.Set(ctx, cacheKey, string(serialized), models.ScannorderKioskMerchantMenuTTL); !saved {
			log.Warn("Warning Redis Set (Upsell): save failed")
		} else {
			log.Info("🧠📌 Upsell saved in Redis cache 📌🧠")
		}
	}

	return upsell, nil
}

// computeGetUpsell calcule la réponse upsell pour un merchant et un mode — la
// résolution QR → merchantID est faite en amont par GetUpsell (clé de cache
// par merchant + mode). Le filtre de mode passe avant cleanProductForSNO, qui
// efface les flags available_*.
func (s *Service) computeGetUpsell(ctx context.Context, merchantID, orderType string) (*UpsellResponse, error) {
	log := logger.FromContext(ctx)

	log.Debug("Retrieving upsell product IDs", zap.String("merchant_id", merchantID))

	// 1️⃣ Retrieve popular (is_popular = 1) product IDs from repository
	productIDs, err := s.repo.GetUpsellProducts(ctx, merchantID)
	if err != nil {
		log.Error("GetUpsellProducts repo error", zap.Error(err))
		return nil, err
	}

	// 2️⃣ Load each product fully configured, same as the product detail endpoint
	products := make([]models.ProductEntry, 0, len(productIDs))
	for _, productID := range productIDs {
		product, err := s.menu.GetProductFromMerchantId(ctx, merchantID, productID)
		if err != nil {
			// Un produit en erreur ne doit pas bloquer toute la réponse upsell
			log.Warn("GetUpsell: failed to load product, skipping", zap.String("product_id", productID), zap.Error(err))
			continue
		}
		if product == nil || !product.IsAvailableForOrderType(orderType) {
			continue
		}

		s.cleanProductForSNO(product, orderType)
		products = append(products, *product)
	}

	log.Info("GetUpsell success", zap.Int("count", len(products)))

	return &UpsellResponse{
		Products: products,
	}, nil
}

// PostUpsell generates cart-aware upsell suggestions (Apriori/LLM/featured fallback,
// same engine as POS/Kiosk) via upsell.Service.GenerateUpsell, then applies the SNO
// product cleanup (per-channel price collapsing, removal of internal fields) on top.
// Response shape mirrors GetUpsell ({products: [...]}) so the frontend can migrate
// from GET to POST without changing its parsing logic.
func (s *Service) PostUpsell(ctx context.Context, req *models.PricingRequest) (*UpsellResponse, error) {
	log := logger.FromContext(ctx)

	merchantID, _, err := s.repo.GetMerchantIDAndTZFromQR(ctx, req.QRCode)
	if err != nil || merchantID == "" {
		logMerchantLookupFailure(ctx, log, "PostUpsell", req.QRCode, err)
		return &UpsellResponse{Products: []models.ProductEntry{}}, nil
	}

	if req.Order == nil || len(req.Order.Products) == 0 {
		return &UpsellResponse{Products: []models.ProductEntry{}}, nil
	}

	cartProducts := make([]models.ProductEntry, 0, len(req.Order.Products))
	for _, p := range req.Order.Products {
		qty := p.Quantity
		cartProducts = append(cartProducts, models.ProductEntry{
			ProductID: p.ProductID,
			Name:      p.ProductName,
			Price:     int64(p.Price),
			Quantity:  &qty,
		})
	}

	result, err := s.upsellService.GenerateUpsell(ctx, merchantID, cartProducts, req.Order.OrderType, upsell.ChannelSNO)
	if err != nil {
		log.Error("PostUpsell: GenerateUpsell failed", zap.Error(err))
		return &UpsellResponse{Products: []models.ProductEntry{}}, nil
	}

	// Filtres horaire et mode de commande propres aux canaux SNO/Kiosk :
	// appliqués ici plutôt que dans upsell.Service, partagé avec le POS qui
	// n'en tient pas compte. Mode absent (anciennes versions) → TAKE_AWAY.
	orderType := models.NormalizeOrderType(req.Order.OrderType)
	unavailable, err := s.unavailableProductsNow(ctx, merchantID)
	if err != nil {
		log.Error("PostUpsell: schedule availability lookup failed", zap.Error(err))
		return &UpsellResponse{Products: []models.ProductEntry{}}, nil
	}

	products := make([]models.ProductEntry, 0, len(result.Suggestions))
	for _, sg := range result.Suggestions {
		if sg.Product == nil {
			// Best-effort enrichment failed upstream for this suggestion — skip it
			// rather than returning a product without configuration to the SNO client.
			continue
		}
		if _, outOfSchedule := unavailable[sg.ProductID]; outOfSchedule {
			continue
		}
		if !sg.Product.IsAvailableForOrderType(orderType) {
			continue
		}
		product := *sg.Product
		s.cleanProductForSNO(&product, orderType)
		products = append(products, product)
	}

	log.Info("PostUpsell success", zap.Int("count", len(products)), zap.String("source", result.Source))

	return &UpsellResponse{Products: products, SuggestionID: result.SuggestionID}, nil
}

// cleanProductPricesForSNO adapte le prix au mode. Prix du mode NULL en base →
// prix de base conservé (même repli que COALESCE(price_x, price) du pricing),
// plutôt qu'un déréférencement nil — TAKE_AWAY étant désormais le mode par
// défaut, un ancien client sans order_type passe par cette branche.
func (s *Service) cleanProductPricesForSNO(product *models.ProductEntry, deliveryType string) {
	switch deliveryType {
	case "DELIVERY":
		if product.PriceDelivery != nil {
			product.Price = *product.PriceDelivery
		}
	case "TAKE_AWAY":
		if product.PriceTakeAway != nil {
			product.Price = *product.PriceTakeAway
		}
	}

	product.PriceDelivery = nil
	product.PriceTakeAway = nil
	product.PriceDeliveroo = nil
	product.PriceUberEats = nil
}

// cleanProductForSNO nettoie et adapte un produit pour la réponse SNO
// - Modifie le prix selon le type de commande (DELIVERY/TAKE_AWAY)
// - Supprime les attributs non pertinents (prix alternatifs, couleurs, TVAs)
func (s *Service) cleanProductForSNO(product *models.ProductEntry, deliveryType string) {
	// 1️⃣ Adapter le prix selon le type de commande
	s.cleanProductPricesForSNO(product, deliveryType)

	// 2️⃣ Nettoyer les attributs non pertinents
	product.BgColor = nil
	product.Category = nil
	product.TVAIn = nil
	product.TVADelivery = nil
	product.TVATakeAway = nil
	product.IsAvailableOnSNO = nil
	product.IsProductGroup = nil
	product.SubProducts = nil
	product.SyncUberEats = nil
	product.SyncDeliveroo = nil
	product.MerchantID = nil
	product.IsAvailableOnSNO = nil
	product.Available = nil
	product.AvailableIn = nil
	product.AvailableDelivery = nil
	product.AvailableTakeAway = nil
	product.MarginPercent = nil
	product.FoodCostPercent = nil
	product.IsDistributed = nil
	product.ProductionColor = nil

}

func (s *Service) GetProduct(ctx context.Context, qr string, productID string, deliveryType string) (*models.ProductEntry, error) {
	log := logger.FromContext(ctx)

	// 1️⃣ Récupérer le merchantID depuis le QR code
	merchantID, _, err := s.repo.GetMerchantIDAndTZFromQR(ctx, qr)
	if err != nil || merchantID == "" {
		log.Error("GetProduct: Merchant not found from QR", zap.String("qr_code", qr), zap.Error(err))
		return nil, fmt.Errorf("merchant_not_found")
	}

	// 2️⃣ Récupérer le produit via le service menu
	product, err := s.menu.GetProductFromMerchantId(ctx, merchantID, productID)
	if err != nil {
		log.Error("GetProduct: Failed to fetch product", zap.String("merchant_id", merchantID), zap.String("product_id", productID), zap.Error(err))
		return nil, err
	}

	if product == nil {
		log.Warn("GetProduct: Product not found", zap.String("merchant_id", merchantID), zap.String("product_id", productID))
		return nil, fmt.Errorf("product_not_found")
	}

	// 3️⃣ Vérifier is_available_on_sno
	if product.IsAvailableOnSNO == nil || !*product.IsAvailableOnSNO {
		log.Warn("GetProduct: Product not available on SNO", zap.String("merchant_id", merchantID), zap.String("product_id", productID))
		return nil, fmt.Errorf("product_not_available_on_sno")
	}

	// 3️⃣bis Vérifier les disponibilités horaires — même erreur que ci-dessus
	// pour un traitement front identique.
	unavailable, err := s.unavailableProductsNow(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	if _, outOfSchedule := unavailable[productID]; outOfSchedule {
		log.Warn("GetProduct: Product out of schedule", zap.String("merchant_id", merchantID), zap.String("product_id", productID))
		return nil, fmt.Errorf("product_not_available_on_sno")
	}

	// 3️⃣ter Disponibilité du mode de commande (TAKE_AWAY si absent) — même
	// erreur, traitement front identique.
	deliveryType = models.NormalizeOrderType(deliveryType)
	if !product.IsAvailableForOrderType(deliveryType) {
		log.Warn("GetProduct: Product not available for order type", zap.String("merchant_id", merchantID), zap.String("product_id", productID), zap.String("delivery_type", deliveryType))
		return nil, fmt.Errorf("product_not_available_on_sno")
	}

	// 4️⃣ Nettoyer et adapter le produit pour SNO
	s.cleanProductForSNO(product, deliveryType)

	log.Info("GetProduct success", zap.String("merchant_id", merchantID), zap.String("product_id", productID), zap.String("delivery_type", deliveryType))

	return product, nil
}

func (s *Service) GetSlots(ctx context.Context, qr string) (*SlotsResponse, error) {
	log := logger.FromContext(ctx)

	// 1️⃣ Récupérer le merchant via QR code
	merchant, err := s.repo.GetMerchantByQR(ctx, qr)
	if err != nil {
		log.Error("GetSlots: Merchant retrieval failed", zap.String("qr_code", qr), zap.Error(err))
		return &SlotsResponse{
			Status: "qr_code_expired",
		}, nil
	}

	if merchant == nil {
		log.Warn("GetSlots: Merchant not found", zap.String("qr_code", qr))
		return &SlotsResponse{
			Status: "qr_code_expired",
		}, nil
	}

	// 2️⃣ Vérifier que les commandes avancées sont activées
	// Note: On suppose que EnableAdvanceOrders est une propriété du merchant récupéré
	// Si elle n'existe pas, vous pouvez hardcoder à true ou l'ajouter à la récupération du merchant
	if !merchant.EnableAdvanceOrders {
		log.Warn("GetSlots: Advance orders not enabled for merchant", zap.String("merchant_id", merchant.MerchantID))
		return &SlotsResponse{
			Status: "advance_orders_disabled",
			Error:  "Advanced orders are not enabled for this merchant",
		}, nil
	}

	// 3️⃣ Récupérer le temps de préparation effectif
	merchantRow := &models.MerchantRow{
		MerchantID:       merchant.MerchantID,
		Timezone:         merchant.Timezone,
		PrepTimeMode:     merchant.PrepTimeMode,
		PrepTime:         merchant.PrepTime,
		ExtraPrepMinutes: merchant.ExtraPrepMinutes,
	}
	prepMinutes := s.GetEffectivePrepMinutes(ctx, merchantRow)

	loc, err := time.LoadLocation(merchant.Timezone)
	if err != nil {
		log.Warn("GetSlots: Invalid merchant timezone, fallback to UTC", zap.String("merchant_id", merchant.MerchantID), zap.String("timezone", merchant.Timezone), zap.Error(err))
		loc = time.UTC
	}

	now := time.Now().In(loc)
	localDate := now.Format("2006-01-02")
	localTime := now.Format("15:04:05")

	// 4️⃣ Récupérer les slots disponibles
	availableSlots, err := s.repo.GetAvailableSlots(ctx, merchant.MerchantID, prepMinutes, localDate, localTime)
	if err != nil {
		log.Error("GetSlots: Failed to retrieve slots", zap.String("merchant_id", merchant.MerchantID), zap.Error(err))
		return nil, err
	}

	// 5️⃣ Retourner les slots
	if availableSlots == nil {
		availableSlots = make(map[string][]TimeSlot)
	}

	availableSlotsList := make([]SlotsByDate, 0, len(availableSlots))
	dates := make([]string, 0, len(availableSlots))
	for date := range availableSlots {
		dates = append(dates, date)
	}
	sort.Strings(dates)

	for _, date := range dates {
		availableSlotsList = append(availableSlotsList, SlotsByDate{
			Date:  date,
			Slots: availableSlots[date],
		})
	}

	log.Info("GetSlots success", zap.String("merchant_id", merchant.MerchantID), zap.Int("slot_count", len(availableSlots)))

	return &SlotsResponse{
		Status:         "1",
		AvailableSlots: availableSlotsList,
	}, nil
}
