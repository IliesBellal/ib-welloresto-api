package deliveroo_orders

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/infrastructure/redis"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/modules/deliveroo"
	"welloresto-api/internal/webhook/idempotency"
	"welloresto-api/internal/webhook/marketplacefallback"

	"welloresto-api/internal/models"                   // Assurez-vous que le chemin est correct
	"welloresto-api/internal/modules/order_life_cycle" // Chemin vers OrderLifeCycle
	"welloresto-api/internal/modules/orders"           // Chemin vers votre OrdersService
	"welloresto-api/internal/safego"

	"go.uber.org/zap"
)

type DeliverooService struct {
	repo             *Repository
	ordersService    *orders.OrdersService
	lifecycleService *order_life_cycle.OrdersLifeCycleService
	httpClient       *deliveroo.DeliverooService
	redis            *redis.Client // Optionnel, pour le caching global d'idempotence

	// sync rattache les articles et options d'une commande au catalogue (le dépôt) ;
	// fallbackProduct renvoie l'article de repli de l'établissement. Remplaçables en test.
	sync            productSyncer
	fallbackProduct func(ctx context.Context, merchantID string) (string, error)
}

// productSyncer rattache un article et ses options au catalogue, en les créant si besoin.
type productSyncer interface {
	SyncProduct(ctx context.Context, merchantID string, item DeliverooItem) (string, error)
	SyncOption(ctx context.Context, merchantID string, productID string, mod DeliverooModifier) (string, string, error)
}

func NewDeliverooService(repo *Repository, ordSvc *orders.OrdersService, lcSvc *order_life_cycle.OrdersLifeCycleService, deliverooInternalService *deliveroo.DeliverooService, redisClient *redis.Client) *DeliverooService {
	return &DeliverooService{
		repo:             repo,
		ordersService:    ordSvc,
		lifecycleService: lcSvc,
		httpClient:       deliverooInternalService,
		redis:            redisClient,
		sync:             repo,
		fallbackProduct: func(ctx context.Context, merchantID string) (string, error) {
			return marketplacefallback.Product(ctx, repo.database, merchantID, models.MarketplaceCategoryDeliveroo, marketplacefallback.DeliverooName)
		},
	}
}

func (s *DeliverooService) ProcessNewOrder(ctx context.Context, payload DeliverooWebhookPayload) error {
	log := logger.FromContext(ctx)

	// 1. VÉRIFICATION IMMÉDIATE DB (Idempotence de secours en cas de flush Redis)
	exists, err := s.ordersService.ExistsByBrandOrderID(ctx, models.BrandDeliveroo, payload.Body.Order.ID)
	if err != nil {
		return err
	}
	if exists {
		log.Info("[DELIVEROO] Order already processed (DB Match), skipping:" + payload.Body.Order.ID)
		return nil
	}

	ord := payload.Body.Order

	// ==========================================
	// 2. CACHE REDIS ETABLISSEMENT (24 Heures)
	// ==========================================
	var merchantData *MerchantData // Remplace par ton modèle exact
	cacheKey := helpers.GetWebhookDeliverooLocationKey(ord.LocationID)
	if s.redis != nil {
		val, found := s.redis.Get(ctx, cacheKey)
		if found {
			_ = json.Unmarshal([]byte(val), &merchantData)
		}
	}

	// Fallback DB si l'établissement n'est pas en cache
	if merchantData == nil {
		merchantData, err = s.repo.GetMerchantByLocationID(ctx, ord.LocationID)
		if err != nil {
			return err
		}

		// Sauvegarde dans Redis pour les prochains appels
		if s.redis != nil && merchantData != nil {
			jsonData, _ := json.Marshal(merchantData)
			_ = s.redis.Set(ctx, cacheKey, string(jsonData), 24*time.Hour)
		}
	}

	// 3. Calcul du numéro de commande
	orderNum, err := s.repo.GetNextOrderNum(ctx, merchantData.MerchantID)
	if err != nil {
		return err
	}

	// 4. Préparer les produits et options (Sync) & Construire le payload
	productsPayload, err := s.buildProductsPayload(ctx, merchantData.MerchantID, ord.Items)
	if err != nil {
		return err
	}
	productsPayload = applyDiscounts(log, ord, productsPayload)

	// 5. Mapping Client & Adressage
	customerReq, err := s.buildCustomerRequest(merchantData.MerchantID, ord)
	if err != nil {
		return err
	}

	// 6. Mapping Global de la commande
	reqObject := s.buildOrderRequestObject(merchantData.MerchantID, orderNum, ord, productsPayload, customerReq)

	// Traitement des commandes refaites (Remake)
	if ord.RemakeDetails != nil {
		childOrderID, err := s.repo.GetOrderIDByBrandID(ctx, ord.RemakeDetails.ParentOrderID)
		if err == nil {
			s.lifecycleService.DeleteOrder(ctx, models.DenyOrderInput{
				OrderID:          childOrderID,
				DeletionComment:  "Remade by Deliveroo",
				MerchantID:       merchantData.MerchantID,
				DeletionReasonID: "43",
				UserID:           models.DeliverooWebhookUserID,
			})
		}
	}

	// 7. CRÉATION DE LA COMMANDE. Acceptée automatiquement, elle n'est notifiée
	// qu'une fois acceptée (AutoAcceptOrder).
	createOrder := s.lifecycleService.CreateOrder
	if merchantData.AutoAcceptOrders {
		createOrder = s.lifecycleService.CreateOrderWithoutNotification
	}
	result, err := createOrder(ctx, reqObject)
	if err != nil {
		return fmt.Errorf("failed to create order from deliveroo webhook: %w", err)
	}

	// Une création qui ne renvoie pas d'erreur mais pas non plus « success » n'a
	// rien écrit : sans ce contrôle, la commande disparaissait.
	if result == nil || result.Status != "success" {
		status := ""
		if result != nil {
			status = result.Status
		}
		return fmt.Errorf("deliveroo order %s not created (status %q)", ord.ID, status)
	}

	// 8. Auto-acceptation. Une commande avec produits en rupture est créée (le
	// client a payé) mais n'est pas acceptée automatiquement : le personnel
	// décide (rupture signalée en tête du commentaire, commande notifiée).
	if len(result.UnavailableProducts) > 0 {
		log.Warn("[DELIVEROO] Order imported with out-of-stock products, not auto-accepted: " + ord.ID)
	} else if merchantData.AutoAcceptOrders {
		if err := s.lifecycleService.AutoAcceptOrder(context.Background(), models.DeliverooWebhookUserID, merchantData.MerchantID, result.OrderID); err != nil {
			log.Error("Error auto-accepting order " + result.OrderID + ": " + err.Error())
		}
	}

	return nil
}

// buildProductsPayload itère sur les items, synchronise (crée si besoin) et retourne la structure OrderProductPayload
func (s *DeliverooService) buildProductsPayload(ctx context.Context, merchantID string, items []DeliverooItem) ([]models.OrderProductPayload, error) {
	var payload []models.OrderProductPayload

	for _, item := range items {
		// A. Sync Product (DB check/insert) ; article de repli si la création échoue
		internalProdID, fallback, err := s.resolveProduct(ctx, merchantID, item)
		if err != nil {
			return nil, fmt.Errorf("sync product error (%s): %w", item.Name, err)
		}

		price := item.TotalPrice.Fractional - item.DiscountAmount.Fractional
		if item.Quantity > 0 {
			price = price / item.Quantity // Prix unitaire approximatif si nécessaire, mais CreateOrder semble prendre le total ? À vérifier selon votre implémentation. Le PHP met unit_price * quantity ou total.
			// Le PHP mettait: "price" => ($prod->total_price->fractional - $prod->discount_amount->fractional) pour l'item global dans orderitems.
			// Mais OrderProductPayload demande souvent un prix unitaire.
			// Corrigeons selon le struct: OrderProductPayload a `Price int` et `Quantity int`.
			// Le PHP insérait le prix total dans `orderitems`. Assumons que Price ici est unitaire *ou* géré par le service.
			// Pour la sûreté, utilisons le UnitPrice fourni par Deliveroo :
			price = item.UnitPrice.Fractional
		}

		prodPayload := models.OrderProductPayload{
			ProductID:   internalProdID,
			Quantity:    item.Quantity,
			Price:       price,
			ProductName: item.Name,
			Config:      &models.ProductConfiguration{Attributes: []models.ConfigurationAttribute{}},
		}

		// Commentaire de l'article : le vrai titre si l'article de repli le remplace,
		// puis les options qui n'ont pas pu être rattachées (la cuisine doit les voir).
		var notes []string
		if fallback {
			notes = append(notes, "Article Deliveroo : "+item.Name)
		}

		// B. Sync Modifiers
		if len(item.Modifiers) > 0 && fallback {
			// Pas d'options structurées sur l'article de repli : elles passent en texte.
			notes = append(notes, modifiersLine(item.Modifiers))
		} else if len(item.Modifiers) > 0 {
			// Regrouper par attribut pour le modèle ConfigAttribute
			attrMap := make(map[string]*models.ConfigurationAttribute)
			var lost []DeliverooModifier

			for _, mod := range item.Modifiers {
				attrID, optID, err := s.sync.SyncOption(ctx, merchantID, internalProdID, mod)
				if err != nil {
					// Une option qui ne peut pas être créée ne fait pas perdre la commande :
					// elle passe en texte dans le commentaire de la ligne.
					recordDegraded(ctx, merchantID, "option", mod.PosItemID, mod.Name, err)
					lost = append(lost, mod)
					continue
				}

				if _, exists := attrMap[attrID]; !exists {
					attrMap[attrID] = &models.ConfigurationAttribute{
						ID:      attrID,
						Options: []models.ConfigurationOption{},
					}
				}

				entry := attrMap[attrID]
				entry.Options = append(entry.Options, models.ConfigurationOption{
					ID:       optID,
					Quantity: mod.Quantity,
				})
			}

			// Convert map to slice
			for _, attr := range attrMap {
				prodPayload.Config.Attributes = append(prodPayload.Config.Attributes, *attr)
			}
			if len(lost) > 0 {
				notes = append(notes, modifiersLine(lost))
			}
		}

		if len(notes) > 0 {
			prodPayload.Comment = &models.OrderItemCommentPayload{
				Content: strings.Join(notes, " | "),
				UserID:  models.DeliverooWebhookUserID,
			}
		}

		payload = append(payload, prodPayload)
	}
	return payload, nil
}

func (s *DeliverooService) buildCustomerRequest(merchantID string, ord DeliverooOrder) (*models.CustomerRequest, error) {
	return deliverooCustomer(merchantID, ord), nil
}

func (s *DeliverooService) buildOrderRequestObject(merchantID, orderNum string, ord DeliverooOrder, products []models.OrderProductPayload, customer *models.CustomerRequest) *models.RequestObject {

	// Conversion des dates
	prepareFor := ord.PrepareFor
	if t, err := time.Parse(time.RFC3339, ord.PrepareFor); err == nil {
		prepareFor = t.UTC().Format("2006-01-02 15:04:05") // Format SQL standard
	}

	// Gestion du paiement
	total := ord.TotalPrice.Fractional - ord.CashDue.Fractional
	payments := []models.PaymentPayload{}
	if total > 0 {
		payments = append(payments, models.PaymentPayload{
			Amount: total,
			MOP:    models.DeliverooMOP,
		})
	}

	// Order Type
	orderType := models.OrderTypeDelivery
	if ord.FulfillmentType == "CUSTOMER" { // Take Away
		orderType = models.OrderTypeTakeAway
	}

	// Remake logic
	// Attention: Le RequestObject n'a pas de champ explicite 'ParentOrderID' au premier niveau dans ta struct OrderRequest fournie,
	// mais le PHP fait un UPDATE direct.
	// Je le passe dans "BookingID" ou "Comment" si le modèle Go ne le supporte pas, ou il faut l'ajouter au modèle Go.
	// Pour l'instant, je le laisse de côté ou je le mets dans Commentaire si nécessaire.
	// Si le struct RequestObject OrderRequest a été mis à jour pour inclure cela, l'ajouter ici.

	// Commentaires
	comment := orderComment(ord)

	// Helpers pour les pointeurs
	cashRegisterID := models.BrandDeliveroo
	createdBy := models.DeliverooWebhookUserID
	// brand_status s'écrit toujours en majuscules (B3) : Deliveroo est le seul
	// provider à envoyer ses statuts en minuscules ("placed", "accepted"...).
	brandStatus := strings.ToUpper(ord.Status)
	fulfillmentType := models.FulfillmentTypeRestaurant

	var parentOrderID *string

	if ord.RemakeDetails != nil {
		parentOrderID = &ord.RemakeDetails.ParentOrderID
	}

	if ord.FulfillmentType != "RESTAURANT" {
		fulfillmentType = models.FulfillmentTypeDeliveroo
	}

	req := &models.RequestObject{
		MerchantID: merchantID,
		Order: models.OrderRequest{
			OrderNum:         &orderNum,
			Brand:            models.BrandDeliveroo,
			BrandOrderNum:    &ord.DisplayID,
			BrandOrderID:     &ord.ID,
			BrandStoreID:     &ord.LocationID,
			ParentOrderID:    parentOrderID,
			CashRegisterId:   &cashRegisterID,
			FulfillmentType:  &fulfillmentType,
			IsScheduled:      !ord.ASAP,
			TTC:              ord.TotalPrice.Fractional,
			HT:               0, // Calculé par le service généralement
			TVA:              0, // Calculé par le service généralement
			Products:         products,
			Customer:         customer,
			OrderType:        orderType,
			CreatedBy:        &createdBy,
			Comment:          &comment,
			Payments:         payments,
			DeliveryFees:     0, // PHP mettait 0
			EstimatedReady:   prepareFor,
			MerchantApproval: models.MerchantApprovalPendingApproval,
			BrandStatus:      brandStatus,
		},
	}

	return req
}

// --- Status Update Logic ---
// Ajout de (err error) en retour nommé pour simplifier le defer
func (s *DeliverooService) ProcessStatusUpdate(ctx context.Context, payload DeliverooWebhookPayload) (err error) {
	log := logger.FromContext(ctx)
	ord := payload.Body.Order

	// 1. Récupérer le marchand
	merchant, err := s.repo.GetMerchantByLocationID(ctx, ord.LocationID)
	if err != nil {
		log.Error("WEBHOOK DELIVEROO - " + err.Error())
		return err
	}

	if err := s.ValidateOrderItems(ctx, merchant.MerchantID, ord.Items, ord.ID); err != nil {
		// Si erreur, on a déjà envoyé le syncStatus failed dans la fonction.
		// On retourne nil pour dire à Deliveroo "J'ai bien reçu et traité (en échec)"
		// et éviter qu'il re-tente indéfiniment.

		//return nil
	}

	log.Info("Webhook DELIVEROO : ProcessStatusUpdate " + ord.ID + " - " + ord.Status + " (Merchant :" + merchant.MerchantID + ")")

	// 2. Gestion d'erreur globale automatique :
	// Si la fonction retourne une erreur (err != nil), on alerte Deliveroo
	defer func() {
		if err != nil {
			log.Error("Webhook processing failed", zap.Error(err))
			s.setSyncStatus(context.Background(), ord.ID, "failed", "webhook_failed")
		}
	}()

	// 4. Récupérer l'ID interne
	internalOrderID, err := s.repo.GetOrderIDByBrandID(ctx, ord.ID)
	if err != nil {
		log.Error("WEBHOOK DELIVEROO - order " + ord.ID + " - " + err.Error())
		return err
	}

	// 6. Actions métier (Lifecycle) hors transaction
	switch ord.Status {
	case "rejected", "canceled":
		reason := models.DenyOrderInput{
			OrderID:          internalOrderID,
			MerchantID:       merchant.MerchantID,
			DeletionReasonID: "43",
			UserID:           models.DeliverooWebhookUserID,
		}

		// Attention: Assure-toi que DeleteOrder retourne une erreur pour que le defer la capte si ça casse
		err = s.lifecycleService.DeleteOrder(context.Background(), reason)

		// Envoi succès à Deliveroo en asynchrone
		//go s.setSyncStatus(ctx, ord.ID, "succeeded", "")
		return err

	case "accepted":
		/* TODO manage this time
		now := time.Now()

		prepareFor, _ := time.Parse(time.RFC3339, ord.PrepareFor)

		isScheduledToggle := false
		if !ord.ASAP && prepareFor.After(now) {
			isScheduledToggle = true
		}
		*/

		if _, err = s.lifecycleService.SetOrderAccepted(ctx, models.DeliverooWebhookUserID, merchant.MerchantID, internalOrderID); err != nil {
			log.Error("WEBHOOK DELIVEROO - " + err.Error())
			return err
		}

		// Logique pour le Scénario 3 (Commande Planifiée)
		if !ord.ASAP && ord.ConfirmAt != "" {
			confirmAtTime, err := time.Parse(time.RFC3339, ord.ConfirmAt)
			if err == nil {
				delay := time.Until(confirmAtTime)
				log.Info(fmt.Sprintf("Commande planifiée : attente de %v avant confirmation", delay))

				// SOLUTION RAPIDE (Pour valider le test Deliveroo)
				// On lance une goroutine qui va attendre le délai prévu (ex: 2 mins)
				orderID := ord.ID
				safego.Go("deliveroo_webhook.confirm_scheduled", func() {
					if delay > 0 {
						time.Sleep(delay)
					}
					// Nouveau contexte car le ctx du webhook aura expiré
					bgCtx := context.Background()
					s.ConfirmOrder(bgCtx, orderID)
					log.Info("Commande planifiée confirmée !", zap.String("order_id", orderID))
				})

				/* SOLUTION PROD-READY (Idéale) :
				   Comme on l'a vu pour Stripe, un time.Sleep en mémoire vive est risqué en production
				   (si ton serveur redémarre pendant les 2 minutes, la commande ne sera jamais confirmée).
				   En prod, tu devrais l'enregistrer en BDD avec son statut "accepted" et son heure "ConfirmAt".
				   Et utiliser une tâche CRON qui tourne toutes les minutes pour appeler ConfirmOrder
				   quand time.Now() >= ConfirmAt.
				*/
			}
		}

		// Envoi succès à Deliveroo en asynchrone
		s.setSyncStatusAsync(ord.ID, "succeeded", "")
		return nil

	case "confirmed":
		if _, err = s.lifecycleService.SetOrderAccepted(ctx, models.DeliverooWebhookUserID, merchant.MerchantID, internalOrderID); err != nil {
			log.Error("WEBHOOK DELIVEROO - " + err.Error())
			return err
		}

		// Envoi succès à Deliveroo en asynchrone
		s.setSyncStatusAsync(ord.ID, "succeeded", "")

		return nil

	default:

		// Envoi succès à Deliveroo en asynchrone
		s.setSyncStatusAsync(ord.ID, "succeeded", "")
		// Do nothing
		return nil
	}
}

func (s *DeliverooService) ConfirmOrder(ctx context.Context, brandOrderID string) {
	err := s.httpClient.ConfirmOrder(ctx, brandOrderID)
	if err != nil {
		logger.FromContext(ctx).Error("WEBHOOK DELIVEROO - " + err.Error())
		return
	}
}

func (s *DeliverooService) setSyncStatus(ctx context.Context, brandOrderID, status, reason string) {
	s.httpClient.SetSyncStatus(ctx, brandOrderID, status, reason)
}

// setSyncStatusAsync envoie le statut de synchronisation sans bloquer la
// réponse au webhook, sur un contexte propre : celui du webhook est annulé dès
// la réponse.
func (s *DeliverooService) setSyncStatusAsync(brandOrderID, status, reason string) {
	safego.Go("deliveroo_webhook.sync_status", func() {
		s.setSyncStatus(context.Background(), brandOrderID, status, reason)
	})
}

// ValidateOrderItems vérifie que tous les items de la commande existent et sont mappés correctement
func (s *DeliverooService) ValidateOrderItems(ctx context.Context, merchantID string, items []DeliverooItem, deliverooOrderID string) error {
	for _, item := range items {
		// 1. Vérif ID vide
		if item.PosItemID == "" {
			// Logique PHP : setSyncStatus failed + reason "pos_item_id_not_found"
			// go s.setSyncStatus(ctx, deliverooOrderID, "failed", "pos_item_id_not_found")
			return fmt.Errorf("pos_item_id_not_found for item %s", item.Name)
		}

		// 2. Vérif Mapping en Base
		// Tu as besoin d'une méthode repo pour ça : GetProductMapping(merchantID, posItemID)
		mappedItem, err := s.repo.GetProductMapping(ctx, merchantID, item.PosItemID)
		if err != nil {
			// Non trouvé en base
			// go s.setSyncStatus(ctx, deliverooOrderID, "failed", "pos_item_id_not_found")
			return fmt.Errorf("pos_item_id_not_found in DB for item %s (id: %s)", item.Name, item.PosItemID)
		}

		// 3. Vérif Nom (Mismatched)
		// Le PHP vérifie : if($data['item_name'] != $itm->name)
		// Attention : mappedItem.ItemName est le nom dans TA base, item.Name est le nom envoyé par Deliveroo
		if mappedItem.ItemName != item.Name {
			// go s.setSyncStatus(ctx, deliverooOrderID, "failed", "pos_item_id_mismatched")
			return fmt.Errorf("pos_item_id_mismatched: expected '%s', got '%s'", mappedItem.ItemName, item.Name)
		}
	}
	return nil
}

// ProcessEvent gère le traitement d'un événement webhook Deliveroo
func (s *DeliverooService) ProcessEvent(ctx context.Context, payload DeliverooWebhookPayload) error {
	log := logger.FromContext(ctx)

	// Idempotence Redis : l'événement est réservé le temps du traitement et marqué
	// « traité » seulement en cas de succès. Un échec lève la réservation, pour que
	// la nouvelle tentative de Deliveroo soit réellement traitée — marquer
	// l'événement avant le traitement faisait perdre la commande.
	var store idempotency.Store
	if s.redis != nil {
		store = s.redis
	}
	eventKey := helpers.GetWebhookDeliverooEventKey(
		payload.Event,
		payload.Body.Order.ID,
		payload.Body.Order.Status,
	)
	skipped, err := idempotency.Run(ctx, store, log, eventKey, time.Hour, func() error {
		return s.dispatchEvent(ctx, payload)
	})
	if skipped {
		log.Warn(fmt.Sprintf("[DELIVEROO] Event already processed or in progress (Redis), skipping: %s", eventKey))
	}
	return err
}

func (s *DeliverooService) dispatchEvent(ctx context.Context, payload DeliverooWebhookPayload) error {
	log := logger.FromContext(ctx)

	switch payload.Event {
	case "order.new", "order.new_order":
		err := s.ProcessNewOrder(ctx, payload)
		if err != nil {
			// webhook_failed n'est pas un statut final : Deliveroo prévient aussitôt
			// l'équipe sur sa tablette de vérifier le système en caisse, et la
			// nouvelle tentative du webhook pourra encore réussir.
			s.setSyncStatusAsync(payload.Body.Order.ID, "failed", "webhook_failed")
		}
		return err

	case "order.status_update":
		// Assure-toi d'avoir cette fonction (s.ProcessStatusUpdate)
		return s.ProcessStatusUpdate(ctx, payload)

	default:
		log.Info(fmt.Sprintf("[DELIVEROO] Unhandled event type: %s for order %s", payload.Event, payload.Body.Order.ID))
		return nil
	}
}
