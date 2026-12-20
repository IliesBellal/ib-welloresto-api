package orders

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/infrastructure/redis"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/audit"
	"welloresto-api/internal/modules/notification"

	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
)

type OrdersService struct {
	ordersRepo           *OrdersRepository
	notificationsService *notification.NotificationService
	redis                *redis.Client
	sfGroup              singleflight.Group
	db                   *sql.DB
	auditService         audit.AuditService
}

func (s *OrdersService) ExistsByBrandOrderID(ctx context.Context, brand, brandOrderID string) (bool, error) {
	// Logique métier : on valide les entrées si nécessaire
	if brand == "" || brandOrderID == "" {
		return false, nil
	}

	// Appel au repository
	exists, err := s.ordersRepo.ExistsByBrandOrderID(ctx, brand, brandOrderID)
	if err != nil {
		// On log l'erreur mais on peut décider de retourner false
		// pour ne pas bloquer le flux en cas de pépin DB
		return false, fmt.Errorf("error checking order existence: %w", err)
	}

	return exists, nil
}

func NewOrdersService(ordersRepo *OrdersRepository, notificationsService *notification.NotificationService, redis *redis.Client, auditService audit.AuditService) *OrdersService {
	return &OrdersService{
		ordersRepo:           ordersRepo,
		notificationsService: notificationsService,
		redis:                redis,
		auditService:         auditService,
		db:                   ordersRepo.database, // On récupère la DB du repository pour les transactions

	}
}

func (s *OrdersService) logPricingStageError(ctx context.Context, stage string, err error, fields ...zap.Field) {
	if err == nil {
		return
	}

	logFields := []zap.Field{
		zap.String("pricing_stage", stage),
		zap.Error(err),
	}
	logFields = append(logFields, logger.DBFailureFields(s.db, err)...)
	logFields = append(logFields, fields...)

	logger.FromContext(ctx).Error("pricing dependency failed", logFields...)
}

/*
func (s *OrdersService) ReopenClosedOrder(ctx context.Context, orderID string) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}

	// user.MerchantID et user.UserID sont récupérés depuis le contexte

	return s.ordersRepo.ReopenClosedOrder(ctx, user.MerchantID, orderID, user.UserID)
}
*/
/*
Will use order life cycle module
func (s *OrdersService) AddPayment(ctx context.Context, orderID string, req *models.PaymentRequest) error {
	user, _ := middleware.UserFromContext(ctx)
	req.OrderID = orderID

	return dbutils.RunInTx(ctx, s.db, func(txCtx context.Context) error {
		// Pour un paiement, on peut auditer soit l'objet "Order" qui change de statut isPaid,
		// soit simplement le nouvel objet "Payment". Auditer l'Order est plus sûr.
		oldOrder, _ := s.ComputeGetOrder(txCtx, user.MerchantID, orderID)

		if err := s.ordersRepo.AddPayment(txCtx, user.MerchantID, user.UserID, req); err != nil {
			return err
		}

		newOrder, _ := s.ComputeGetOrder(txCtx, user.MerchantID, orderID)

		return s.auditService.LogChange(txCtx, models.ActionPaymentAdded, models.ResourcePayment, orderID, oldOrder, newOrder)
	})
}
*/
// GetPendingOrderIDs : Service pour récupérer uniquement les identifiants des commandes en cours
func (s *OrdersService) GetPendingOrderIDs(ctx context.Context, app string) ([]string, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	return s.ordersRepo.GetPendingOrderIDs(ctx, user.MerchantID, app)
}

// GetOrdersByIDs : Service pour récupérer les objets commandes complets à partir d'une liste d'IDs
func (s *OrdersService) GetOrdersByIDs(ctx context.Context, orderIDs []string) ([]models.Order, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	if len(orderIDs) == 0 {
		return []models.Order{}, nil
	}

	return s.ordersRepo.GetOrdersByIDs(ctx, user.MerchantID, orderIDs)
}

func (s *OrdersService) GetPendingOrders(ctx context.Context, app string) (*models.PendingOrdersResponse, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	log := logger.FromContext(ctx)

	// 1. Récupération des IDs
	ids, err := s.GetPendingOrderIDs(ctx, app)
	if err != nil || len(ids) == 0 {
		return &models.PendingOrdersResponse{Orders: []models.Order{}}, err
	}

	var finalOrders = make([]models.Order, 0, len(ids))
	var missingIDs []string
	var cacheResults = make(map[string]models.Order)

	// 2. Tentative depuis Redis (On attend bien un modèle Order)
	for _, id := range ids {
		if s.redis != nil {
			key := helpers.GetRedisOrderKey(user.MerchantID, id)
			val, found := s.redis.Get(ctx, key)

			if found {
				var order models.Order
				errUnmarshal := json.Unmarshal([]byte(val), &order)

				if errUnmarshal == nil && order.OrderID != "" {
					log.Info("🧠🙋🏻‍♂️ Order found and parsed from Redis 🙋🏻‍♂️🧠 (key: " + key + ")")
					cacheResults[id] = order
					continue
				} else if errUnmarshal != nil {
					log.Warn("Failed to unmarshal Redis data, falling back to DB", zap.Error(errUnmarshal), zap.String("val", val))
				} else {
					log.Warn("Redis data unmarshaled to empty struct, falling back to DB", zap.String("val", val))
				}
			}
		}
		missingIDs = append(missingIDs, id)
	}

	// 3. Récupération DB pour les manquants
	if len(missingIDs) > 0 {
		dbOrders, err := s.GetOrdersByIDs(ctx, missingIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch missing orders from db: %w", err)
		}

		// 4. Stockage dans Redis (avec la MÊME clé structurée)
		for _, o := range dbOrders {
			cacheResults[o.OrderID] = o
			if s.redis != nil {
				// Utilisation exclusive du helper pour la clé !
				key := helpers.GetRedisOrderKey(user.MerchantID, o.OrderID)
				jsonData, _ := json.Marshal(o)
				_ = s.redis.Set(ctx, key, string(jsonData), 10*time.Minute) // J'ai aligné le TTL à 10 min, à adapter
				log.Info("🧠📌 Order saved in Redis cache 📌🧠 (key: " + key + ")")
			}
		}
	}

	// 5. Reconstruction dans l'ordre
	for _, id := range ids {
		if order, exists := cacheResults[id]; exists {
			finalOrders = append(finalOrders, order)
		}
	}

	return &models.PendingOrdersResponse{
		Orders: finalOrders,
	}, nil
}

func (s *OrdersService) ComputeGetOrder(ctx context.Context, merchantID, orderID string) (*models.PendingOrdersResponse, error) {
	key := helpers.GetRedisOrderKey(merchantID, orderID)
	log := logger.FromContext(ctx)

	// 1. TENTATIVE RAPIDE : On cherche un *models.Order* pur dans Redis
	if s.redis != nil {
		val, found := s.redis.Get(ctx, key)
		if found {
			var order models.Order
			if err := json.Unmarshal([]byte(val), &order); err == nil && order.OrderID != "" {
				log.Info("🧠🙋🏻‍♂️ Order found in Redis cache 🙋🏻‍♂️🧠 (key: " + key + ")")
				// On reconstruit le wrapper de réponse à la volée
				return &models.PendingOrdersResponse{
					Orders: []models.Order{order},
				}, nil
			}
		}
	}

	// 2. PROTECTION SINGLEFLIGHT
	res, err, _ := s.sfGroup.Do(key, func() (interface{}, error) {
		// 3. DOUBLE-CHECK Redis
		if s.redis != nil {
			valInner, foundInner := s.redis.Get(ctx, key)
			if foundInner {
				var orderInner models.Order
				if err := json.Unmarshal([]byte(valInner), &orderInner); err == nil && orderInner.OrderID != "" {
					log.Info("🧠🙋🏻‍♂️ Order found in Redis cache (SF) 🙋🏻‍♂️🧠 (key: " + key + ")")
					return &models.PendingOrdersResponse{
						Orders: []models.Order{orderInner},
					}, nil
				}
			}
		}

		// 4. APPEL RÉEL (DATABASE)
		resp, err := s.ordersRepo.GetOrder(ctx, merchantID, orderID)
		if err != nil {
			return nil, err
		}

		// 5. MISE EN CACHE DE L'ENTITÉ PURE : On extrait l'Order du wrapper pour le stocker
		if resp != nil && len(resp.Orders) > 0 && s.redis != nil {
			orderToCache := resp.Orders[0] // On isole la commande
			jsonData, _ := json.Marshal(orderToCache)
			_ = s.redis.Set(ctx, key, string(jsonData), 10*time.Minute)
			log.Info("🧠📌 Order saved in Redis cache 📌🧠 (key: " + key + ")")
		}

		return resp, nil
	})

	if err != nil {
		return nil, err
	}

	return res.(*models.PendingOrdersResponse), nil
}

func (s *OrdersService) GetOrder(ctx context.Context, orderID string) (*models.PendingOrdersResponse, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	return s.ComputeGetOrder(ctx, user.MerchantID, orderID)

}

func (s *OrdersService) GetOrders(ctx context.Context, req *models.OrderRequest) ([]models.Order, error) {
	// Récupérer l'utilisateur depuis le contexte
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	return s.ordersRepo.GetOrders(ctx, user.MerchantID, req)
}

func (s *OrdersService) GetHistory(ctx context.Context, req models.OrderHistoryRequest) (*models.OrderHistoryData, error) {
	// Récupérer l'utilisateur depuis le contexte
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	orders, totalItems, totalRevenue, page, limit, err := s.ordersRepo.GetHistory(ctx, user.MerchantID, req)
	if err != nil {
		return nil, err
	}

	// Le resume est recalcule a chaque page. C'est volontairement le cas le
	// plus simple : la valeur est identique d'une page a l'autre (meme filtre),
	// et le cout tient en deux agregats sur la periode. En echange, un
	// rechargement apres remboursement ou reouverture renvoie toujours des
	// chiffres a jour, quelle que soit la page demandee.
	summary, err := s.ordersRepo.GetHistorySummary(ctx, user.MerchantID, req)
	if err != nil {
		return nil, err
	}

	totalPages := 0
	if totalItems > 0 {
		totalPages = int(math.Ceil(float64(totalItems) / float64(limit)))
	}

	var avgBasket float64
	if totalItems > 0 {
		avgBasket = float64(totalRevenue) / float64(totalItems)
	}

	return &models.OrderHistoryData{
		Metadata: models.OrderHistoryMetadata{
			PaginationMetadata: models.PaginationMetadata{
				TotalItems:  totalItems,
				TotalPages:  totalPages,
				CurrentPage: page,
				Limit:       limit,
			},
			TotalRevenue: totalRevenue,
			AvgBasket:    avgBasket,
			Summary:      summary,
		},
		Orders: orders,
	}, nil
}

func (s *OrdersService) GetPayments(ctx context.Context, orderID string) ([]models.Payment, error) {
	// Récupérer l'utilisateur depuis le contexte (vérification d'authentification)
	_, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	return s.ordersRepo.GetPaymentsForOrder(ctx, orderID)
}

/*
	func (s *OrdersService) DisablePayment(ctx context.Context, paymentID string) error {
		// Récupérer l'utilisateur depuis le contexte (vérification d'authentification)
		_, err := middleware.UserFromContext(ctx)
		if err != nil {
			return err
		}

		return s.ordersRepo.DisablePayment(ctx, paymentID)
	}

	func (s *OrdersService) SetDistributedProducts(ctx context.Context, req *models.SetDistributedProductsRequest) (map[string]interface{}, error) {
		user, err := middleware.UserFromContext(ctx)
		if err != nil {
			return nil, err
		}

		err = s.ordersRepo.SetDistributedProducts(ctx, user.UserID, user.MerchantID, req)
		if err != nil {
			return map[string]interface{}{
				"status": "-2",
				"error":  err.Error(),
			}, nil
		}

		return map[string]interface{}{"status": "1"}, nil
	}
*/
func (s *OrdersService) ComputePricing(ctx context.Context, req *models.PricingRequest) (*models.PricingResponse, error) {
	// --- Step 0: Init totals ---
	req.Order.TTC = 0
	req.Order.TVA = 0
	req.Order.HT = 0

	// --- Step 1: Load merchant info ---
	merchant, err := s.ordersRepo.GetMerchantPricingInfo(ctx, req.MerchantID)
	if err != nil || merchant == nil {
		return nil, err
	}

	// timezone conversion (UTC en repli si le fuseau est invalide, jamais nil)
	now := time.Now().UTC()
	loc := helpers.MerchantLocation(ctx, merchant.Timezone)
	merchantTime := now.In(loc)

	// 1 = lundi, ..., 7 = dimanche (1-7 standard)
	req.DayOfWeek = int(merchantTime.Weekday())
	if req.DayOfWeek == 0 {
		req.DayOfWeek = 7
	}
	req.Time = merchantTime.Format("2006-01-02 15:04:05")
	req.Order.Currency = merchant.Currency

	// --- Step 1bis: If no products ---
	if len(req.Order.Products) == 0 {
		/*
			return &models.PricingResponse{
				Status:       "success",
				OrderRequest: req,
			}, nil

		*/
	}

	// --- Step 2: Check product availability ---
	unavailable, err := s.ordersRepo.GetUnavailableProducts(ctx, req)
	if err != nil {
		return nil, err
	}
	if len(unavailable) > 0 {
		return &models.PricingResponse{
			Status:             "success",
			OrderRequest:       req,
			UnavailableProduct: unavailable,
		}, nil
	}

	// --- Step 3: Load product prices + TVA ---
	dbProducts, err := s.ordersRepo.GetProductsForPricing(ctx, req)
	if err != nil {
		return nil, err
	}

	// --- Step 4: Expand products and compute base total ---
	selectedProducts, countProducts, baseTotal := s.buildSelectedProducts(req, dbProducts)

	// --- Step 5: Apply option price overrides ---
	if err := s.applyConfigurationOptionPrices(ctx, selectedProducts); err != nil {
		return nil, err
	}

	// --- Step 6: Load discount structures ---
	discounts, discountProducts, discountOptions, err := s.loadDiscountStructures(ctx, req)
	if err != nil {
		// Chargement dégradé (docs/promotions-moteur-chantier.md § 14, G1) :
		// une panne de lecture des promotions ne doit pas empêcher la prise de
		// commande. L'erreur est déjà journalisée par loadDiscountStructures ;
		// le pricing continue au prix du catalogue.
		logger.FromContext(ctx).Warn("pricing continue sans promotion", zap.String("merchant_id", req.MerchantID))
		discounts, discountProducts, discountOptions = nil, nil, nil
	}

	// --- Step 7: Apply discounts (jamais bloquant : panique ou résultat
	// incohérent = prix du catalogue) ---
	_ = s.applyDiscountsSafe(ctx, req, selectedProducts, discounts, discountProducts, discountOptions, baseTotal)

	// --- Step 8: Load rewards ---
	rewards, err := s.ordersRepo.GetRewards(ctx, req)
	if err != nil {
		// Même principe que les promotions : sans récompense, le pricing continue.
		s.logPricingStageError(ctx, "load_rewards", err, zap.String("merchant_id", req.MerchantID))
		rewards = nil
	}

	// --- Step 9: Apply rewards ---
	customerRewards := s.applyRewards(req, selectedProducts, rewards)

	// --- Step 10: Group identical products ---
	finalProducts := s.groupProducts(selectedProducts)

	// --- Step 11: Compute TTC/TVA/HT ---
	// On récupère le taux de TVA max ici
	maxTVARate := s.computeTotals(req, finalProducts)

	// --- Step 12: Apply delivery rules ---
	// On passe le taux max
	s.applyDeliveryRules(req, merchant, maxTVARate)

	// --- Step 13: Estimated distribution time ---
	estimatedTime, _ := s.ordersRepo.GetEstimatedDistributionTime(ctx, req, countProducts)

	// --- Step 14: Annonce « la prochaine fois » (jamais bloquant) ---
	var nextRewards []models.NextReward
	if outlook, err := s.ordersRepo.GetLoyaltyOutlook(ctx, req); err != nil {
		s.logPricingStageError(ctx, "load_loyalty_outlook", err, zap.String("merchant_id", req.MerchantID))
	} else if len(outlook) > 0 {
		nextRewards = computeNextRewards(outlook, req.Order.OrderType, req.Order.TTC)
	}

	// --- Final response ---
	return &models.PricingResponse{
		Status:                      "success",
		OrderRequest:                req,
		EstimatedDistributionTime:   estimatedTime,
		IsOrderable:                 req.IsOrderable,
		NotOrderableReason:          req.NotOrderableReason,
		MinimumCartForDeliveryOrder: float64(req.MinimumCartForDeliveryOrder),
		CustomerRewards:             customerRewards,
		NextRewards:                 nextRewards,
	}, nil
}

func (s *OrdersService) GetPricing(ctx context.Context, req *models.PricingRequest) (*models.PricingResponse, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	req.MerchantID = user.MerchantID
	// Seul point d'entrée du pricing de la caisse (POST /orders/pricing, derrière
	// l'authentification) : la borne et ScanNOrder appellent ComputePricing
	// directement, avec leur propre canal.
	req.Channel = models.ChannelPOS

	return s.ComputePricing(ctx, req)
}

func (s *OrdersService) buildSelectedProducts(req *models.PricingRequest, dbProducts []models.DBProduct) ([]models.OrderProductPayload, int, int) {
	out := []models.OrderProductPayload{}
	total := 0
	count := 0

	// index products by id
	index := map[string]models.DBProduct{}
	for _, p := range dbProducts {
		index[p.ProductID] = p
	}

	orderType := strings.ToUpper(req.Order.OrderType)
	if orderType == "1" || orderType == "DELIVERY" {
		req.Order.OrderType = "DELIVERY"
	} else if orderType == "0" || orderType == "IN" {
		req.Order.OrderType = "IN"
	} else {
		req.Order.OrderType = "TAKE_AWAY"
	}

	for _, p := range req.Order.Products {
		dbp := index[p.ProductID]
		if p.Quantity <= 0 {
			continue
		}

		var price int
		var tva float64

		switch req.Order.OrderType {
		case "DELIVERY":
			price = dbp.PriceDelivery
			tva = dbp.TVARateDelivery
		case "TAKE_AWAY":
			price = dbp.PriceTakeAway
			tva = dbp.TVARateTakeAway
		default:
			price = dbp.Price
			tva = dbp.TVARateIn
		}

		for i := 0; i < p.Quantity; i++ {
			selected := models.OrderProductPayload{
				ProductID:       p.ProductID,
				ProductName:     dbp.Name,
				Quantity:        1,
				Comment:         p.Comment,
				Price:           price,
				TvaRate:         tva,
				Extra:           p.Extra,
				Without:         p.Without,
				Config:          p.Config,
				Description:     p.Description,
				DiscountID:      nil,
				DiscountedPrice: nil,
				OrderedDate:     req.Time,
				IsUpsell:        p.IsUpsell,
			}
			out = append(out, selected)
			count++
		}
		total += price * p.Quantity
	}

	return out, count, total
}

func (s *OrdersService) applyConfigurationOptionPrices(ctx context.Context, products []models.OrderProductPayload) error {

	// Collect option IDs
	optIDs := map[string]bool{}
	for _, p := range products {
		if p.Config == nil || p.Config.Attributes == nil {
			continue
		}
		for _, attr := range p.Config.Attributes {
			for _, opt := range attr.Options {
				optIDs[opt.ID] = true
			}
		}
	}

	if len(optIDs) == 0 {
		return nil
	}

	ids := make([]string, 0, len(optIDs))
	for id := range optIDs {
		ids = append(ids, id)
	}

	// Repo fetch
	priceMap, err := s.ordersRepo.GetConfigurationOptionPrices(ctx, ids)
	if err != nil {
		s.logPricingStageError(ctx, "load_configuration_option_prices", err,
			zap.Int("configuration_option_count", len(ids)),
		)
		return err
	}

	// Apply prices to products — écriture par index : `for _, opt := range`
	// modifiait une copie de l'option (ConfigurationOption est une valeur), le
	// prix officiel lu en base n'était jamais appliqué et le pricing gardait
	// le prix d'option envoyé par le client.
	for i := range products {
		p := &products[i]

		if p.Config == nil || p.Config.Attributes == nil {
			continue
		}

		for ai := range p.Config.Attributes {
			options := p.Config.Attributes[ai].Options
			for oi := range options {
				if val, ok := priceMap[options[oi].ID]; ok {
					options[oi].ExtraPrice = val
				}
			}
		}
	}

	return nil
}

func (s *OrdersService) loadDiscountStructures(ctx context.Context, req *models.PricingRequest) ([]*models.DBDiscount, map[string]map[string]*models.DiscountProductInfo, map[string]map[string][]models.DiscountOptionInfo, error) {
	pricingFields := []zap.Field{
		zap.String("merchant_id", req.MerchantID),
		zap.String("order_type", req.Order.OrderType),
		zap.Int("product_count", len(req.Order.Products)),
		zap.Bool("discount_code_present", req.DiscountCode != ""),
	}

	discounts, err := s.ordersRepo.GetDiscounts(ctx, req)
	if err != nil {
		s.logPricingStageError(ctx, "load_discounts", err, pricingFields...)
		return nil, nil, nil, err
	}

	dp, err := s.ordersRepo.GetDiscountProducts(ctx, req.MerchantID)
	if err != nil {
		s.logPricingStageError(ctx, "load_discount_products", err, pricingFields...)
		return nil, nil, nil, err
	}

	do, err := s.ordersRepo.GetDiscountProductOptions(ctx, req.MerchantID)
	if err != nil {
		s.logPricingStageError(ctx, "load_discount_product_options", err, pricingFields...)
		return nil, nil, nil, err
	}

	return discounts, dp, do, nil
}


const (
	minOrderUnitQuantity = "QTY"
	minOrderUnitCurrency = "CURRENCY"
)

// normalizeMinOrderUnit ramène min_order_unit à la convention du pricing :
// le back-office écrit "QUANTITY"/"EUR" (discounts.MinOrderUnitQuantity et
// sélecteur "€"), les données historiques "QTY"/"CURRENCY". Sans cette
// normalisation, aucun minimum saisi dans le back-office n'était appliqué.
// Toute autre valeur (vide/NULL) = pas de condition de minimum.
func normalizeMinOrderUnit(unit string) string {
	switch strings.ToUpper(strings.TrimSpace(unit)) {
	case "QTY", "QUANTITY":
		return minOrderUnitQuantity
	case "CURRENCY", "EUR":
		return minOrderUnitCurrency
	default:
		return ""
	}
}

// optionsMatch vérifie si un produit (sp) satisfait les contraintes d'options d'une promotion.
// Si `promoOptions` est nil ou vide, on considère que la promotion n'impose rien -> true.
// Chaque option marquée obligatoire doit être sélectionnée — y compris quand
// le produit n'a aucune configuration (auparavant « rien à vérifier » : une
// option obligatoire se contournait en ne choisissant aucune option).
func (s *OrdersService) optionsMatch(sp models.OrderProductPayload, promoOptions []models.DiscountOptionInfo) bool {
	// rien à vérifier
	if len(promoOptions) == 0 {
		return true
	}

	// construire set des options sélectionnées (quantity > 0 ou Selected)
	selected := make(map[string]bool)
	if sp.Config != nil {
		for _, attr := range sp.Config.Attributes {
			for _, opt := range attr.Options {
				// on considère sélection si Quantity > 0 ou Selected == true
				if opt.Quantity > 0 || opt.Selected {
					selected[opt.ID] = true
				}
			}
		}
	}

	// vérifier uniquement les options marquées comme obligatoires dans promoOptions
	for _, req := range promoOptions {
		if req.IsOptionMandatory {
			if _, ok := selected[req.OptionID]; !ok {
				return false
			}
		}
	}

	return true
}

func (s *OrdersService) generateProductKey(p models.OrderProductPayload) string {

	extraJSON, _ := json.Marshal(p.Extra)
	withoutJSON, _ := json.Marshal(p.Without)
	configJSON, _ := json.Marshal(p.Config)

	discountID := ""
	if p.DiscountID != nil {
		discountID = *p.DiscountID
	}

	// Une unité offerte par une récompense ne fusionne jamais avec une unité
	// payante du même produit (ni avec celle d'une autre récompense).
	rewardID := ""
	if p.RewardID != nil {
		rewardID = "|reward:" + *p.RewardID
	}
	// Deux unités d'un même produit qui reçoivent une part différente d'une
	// réduction de fidélité restent sur deux lignes : c'est la seule façon
	// d'être exact au centime (ticket, TVA, Stripe Checkout).
	if p.RewardDiscount != nil {
		rewardID += "|share:" + strconv.Itoa(*p.RewardDiscount)
	}

	raw := p.ProductID +
		discountID +
		rewardID +
		string(extraJSON) +
		string(withoutJSON) +
		string(configJSON) +
		strconv.FormatBool(p.IsUpsell)

	//hash := md5.Sum([]byte(raw))

	return raw //hex.EncodeToString(hash[:])
}

// applyPromoOptionPrices applique à l'unité remisée les prix d'options propres
// à la promotion (discounts_products_options.new_price, ex. supplément offert).
// La configuration est copiée avant modification : les unités d'une même
// ligne partagent le même pointeur Config (buildSelectedProducts), une unité
// non remisée doit garder le prix d'option normal. Remplace
// applyDiscountedOptionsPrice/optionsMatchPromotion, jamais appelées.
func applyPromoOptionPrices(sp *models.OrderProductPayload, promoOptions []models.DiscountOptionInfo) {
	if sp.Config == nil || len(promoOptions) == 0 {
		return
	}
	prices := make(map[string]int)
	for _, opt := range promoOptions {
		if opt.NewPrice != nil {
			prices[opt.OptionID] = *opt.NewPrice
		}
	}
	if len(prices) == 0 {
		return
	}

	cfg := &models.ProductConfiguration{Attributes: make([]models.ConfigurationAttribute, len(sp.Config.Attributes))}
	for ai, attr := range sp.Config.Attributes {
		attr.Options = append([]models.ConfigurationOption(nil), attr.Options...)
		for oi := range attr.Options {
			if np, ok := prices[attr.Options[oi].ID]; ok {
				attr.Options[oi].ExtraPrice = np
			}
		}
		cfg.Attributes[ai] = attr
	}
	sp.Config = cfg
}

// applyRewards applique les récompenses du client (chargées et triées par
// GetRewards) au panier, dont les unités sont déjà découpées
// (buildSelectedProducts) et les promotions déjà appliquées. Renvoie le
// résumé des récompenses pour la réponse (customer_rewards).
//
// Règles (docs/fidelite-parcours-et-cadeaux.md §4 et §9) :
//   - produit offert : une unité par récompense, à 0 €, choisie par
//     pickFreeProductUnit (la moins chère, d'abord hors promotion, D4). Rien
//     n'est ajouté au panier : sans produit éligible, la récompense reste
//     disponible et figure non appliquée dans le résumé ;
//   - réduction en montant ou en pourcentage : une par commande, calculée
//     après les produits offerts et répartie dans le prix des unités au
//     prorata de leur montant (allocateOrderReward, D12) ; plus de paiement
//     REWARD. Le total, la TVA de chaque taux, les lignes Stripe Checkout et
//     le montant du terminal restent ainsi cohérents ;
//   - le minimum de commande se calcule sur ce que le client paie encore ;
//     sur ScanNOrder, la commande garde au moins onlinePaymentMinimum
//     (paiement Stripe) ;
//   - au plus max_rewards_per_order récompenses, dans l'ordre de GetRewards.
func (s *OrdersService) applyRewards(req *models.PricingRequest, products []models.OrderProductPayload, rewards []*models.DBReward) []models.PricingCustomerReward {
	req.Order.UsedRewards = []*models.UsedReward{}
	applied := map[string]bool{}

	floor := 0
	if req.IsSNO {
		floor = onlinePaymentMinimum
	}
	cart := cartAmount(products)
	rewarded := 0 // retiré du panier par les récompenses déjà appliquées
	usedRewardsCount := 0
	orderLevelApplied := false

	for _, rwd := range rewards {
		if rwd == nil {
			continue
		}
		if !models.RewardAllowsOrderType(rwd.RewardOrderType, req.Order.OrderType) {
			continue
		}
		if rwd.MaxRewardsPerOrder > 0 && usedRewardsCount >= rwd.MaxRewardsPerOrder {
			continue
		}
		toPay := cart - rewarded

		switch {
		case rwd.RewardType == "free_product":
			idx := pickFreeProductUnit(products, rwd.ProductIDs, models.DefaultFreeProductUnitStrategy)
			if idx < 0 {
				continue
			}
			left := toPay - effectiveUnitPrice(products[idx])
			if left < rwd.MinOrderValue || left < floor || left < 0 {
				continue
			}
			rewarded += effectiveUnitPrice(products[idx])
			markFreeProductUnit(&products[idx], rwd.RewardID)

		case isOrderLevelReward(rwd.RewardType):
			if orderLevelApplied || rwd.RewardValue == nil || *rwd.RewardValue <= 0 {
				continue
			}
			if toPay <= 0 || toPay < rwd.MinOrderValue {
				continue
			}
			amount := *rwd.RewardValue
			if rwd.RewardType != "fixed_discount" {
				amount = toPay * (*rwd.RewardValue) / 100
			}
			if rwd.MaxDiscountValue != nil && *rwd.MaxDiscountValue > 0 && amount > *rwd.MaxDiscountValue {
				amount = *rwd.MaxDiscountValue
			}
			if amount > toPay-floor {
				amount = toPay - floor
			}
			if amount <= 0 {
				continue
			}
			shares := allocateOrderReward(products, amount)
			total := 0
			for i, share := range shares {
				if share > 0 {
					markOrderRewardShare(&products[i], rwd.RewardID, share)
					total += share
				}
			}
			if total == 0 {
				continue
			}
			rewarded += total
			orderLevelApplied = true

		default:
			continue
		}

		usedRewardsCount++
		applied[rwd.RewardID] = true
		req.Order.UsedRewards = append(req.Order.UsedRewards, &models.UsedReward{RewardID: rwd.RewardID})
	}

	return customerRewardsSummary(rewards, applied)
}


func (s *OrdersService) groupProducts(products []models.OrderProductPayload) []models.OrderProductPayload {
	out := []models.OrderProductPayload{}
	index := map[string]int{}

	for _, p := range products {
		key := s.generateProductKey(p)

		if idx, ok := index[key]; ok {
			out[idx].Quantity++
		} else {
			index[key] = len(out)
			out = append(out, p)
		}
	}
	return out
}

// optionUnits : nombre de fois qu'une option sélectionnée est facturée par
// unité de produit. Les lignes enregistrées, le ticket et la TVA comptent
// order_item_configuration.quantity × extra_price : une option prise ×7
// n'était facturée qu'une fois (commande 41948 : 7 suppléments à 3,00 €
// facturés 3,00 €, H3 de docs/DIAGNOSTIC_EVENTS.md). Le client qui envoie
// price_option_quantity (caisse) est tarifé comme ses lignes ; sans lui (borne,
// ScanNOrder, caisse antérieure), une fois, comme avant : son propre total
// (garde-fou de la caisse, lignes Stripe) compte encore l'option une fois.
func optionUnits(req *models.PricingRequest, o models.ConfigurationOption) int {
	if req.PriceOptionQuantity && o.Quantity > 1 {
		return o.Quantity
	}
	return 1
}

// Retourne le taux de TVA max trouvé (pour les frais de livraison)
func (s *OrdersService) computeTotals(req *models.PricingRequest, products []models.OrderProductPayload) float64 {
	req.Order.Products = products
	// Réinitialisation (Step 0 du PHP)
	req.Order.TTC = 0
	req.Order.TVA = 0
	req.Order.HT = 0

	var maxTVARate float64 = 0

	for i := range req.Order.Products {
		// Utilisation d'un pointeur pour pouvoir mettre à jour les sous-totaux dans le slice si besoin,
		// bien que ici on ne modifie que les totaux globaux.
		p := &req.Order.Products[i]

		// 1. Déterminer le prix unitaire TTC effectif
		unitTTC := p.Price
		if p.DiscountedPrice != nil {
			unitTTC = *p.DiscountedPrice
		}

		qty := p.Quantity
		tvaRate := p.TvaRate

		// Tracking du taux max pour la livraison
		if tvaRate > maxTVARate {
			maxTVARate = tvaRate
		}

		// --- CALCUL PRODUIT (Logique PHP) ---
		// $product_ttc = round($unit_ttc * $qty, 2);
		lineTTC := unitTTC * qty // Int * Int

		// $product_ht = round($product_ttc / (1 + $tvaRate / 100), 2);
		lineHT := helpers.RoundToNearestInt(float64(lineTTC) / (1 + tvaRate/100))

		// $product_tva = round($product_ttc - $product_ht, 2);
		lineTVA := lineTTC - lineHT

		req.Order.TTC += lineTTC
		req.Order.HT += lineHT
		req.Order.TVA += lineTVA

		// --- CALCUL EXTRAS ---
		if p.Extra != nil {
			for _, e := range p.Extra {
				if e.Price != 0 {
					extraTTC := e.Price * qty
					extraHT := helpers.RoundToNearestInt(float64(extraTTC) / (1 + tvaRate/100))
					extraTVA := extraTTC - extraHT

					req.Order.TTC += extraTTC
					req.Order.HT += extraHT
					req.Order.TVA += extraTVA
				}
			}
		}

		// --- CALCUL OPTIONS / CONFIG ---
		if p.Config != nil && p.Config.Attributes != nil {
			for _, a := range p.Config.Attributes {
				for _, o := range a.Options {
					if o.Selected && o.ExtraPrice != 0 {
						optTTC := o.ExtraPrice * optionUnits(req, o) * qty
						optHT := helpers.RoundToNearestInt(float64(optTTC) / (1 + tvaRate/100))
						optTVA := optTTC - optHT

						req.Order.TTC += optTTC
						req.Order.HT += optHT
						req.Order.TVA += optTVA
					}
				}
			}
		}
	}

	return maxTVARate
}

func (s *OrdersService) applyDeliveryRules(req *models.PricingRequest, merchant *models.MerchantPricingInfo, maxTVARate float64) {
	req.MinimumCartForDeliveryOrder = merchant.MinimumCartForDeliveryOrder
	req.IsOrderable = true

	// Règle d'éligibilité (Minimum de commande)
	if req.Order.OrderType == "DELIVERY" &&
		req.IsSNO && // Supposons que IsSNO est défini ailleurs ou passé dans le contexte
		req.Order.TTC < merchant.MinimumCartForDeliveryOrder {
		req.IsOrderable = false
		req.NotOrderableReason = "minimum_cart_for_delivery_not_reached"
	}

	// Calcul des frais (Logique PHP)
	// if ($order_type === "DELIVERY" && $TTC < $limit)
	if req.Order.OrderType == "DELIVERY" && req.Order.TTC < merchant.DeliveryFeesLimit {

		deliveryTTC := merchant.DeliveryFees

		// HT/TVA de la livraison au taux le plus élevé du panier : les frais
		// suivent le taux de ce qui est livré, le plus élevé pour une commande
		// à plusieurs taux (décision d'Ilies du 2026-12-12,
		// docs/reservation-empreinte.md §16.5). Le même taux est figé sur la
		// commande (order_life_cycle.freezeOrderVAT) et repris par le ticket.
		deliveryHT := helpers.RoundToNearestInt(float64(deliveryTTC) / (1 + maxTVARate/100))
		deliveryTVA := deliveryTTC - deliveryHT

		req.Order.DeliveryFees = deliveryTTC

		req.Order.TTC += deliveryTTC
		req.Order.HT += deliveryHT
		req.Order.TVA += deliveryTVA

	} else {
		req.Order.DeliveryFees = 0
	}
}
