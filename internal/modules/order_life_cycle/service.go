package order_life_cycle

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/infrastructure/redis"
	stripeclient "welloresto-api/internal/infrastructure/stripe"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/audit"
	"welloresto-api/internal/modules/customers"
	"welloresto-api/internal/modules/deliveroo"
	"welloresto-api/internal/modules/delivery_sessions"
	"welloresto-api/internal/modules/notification"
	"welloresto-api/internal/modules/pos/accounting"
	"welloresto-api/internal/modules/receipt"
	"welloresto-api/internal/modules/stocks"
	"welloresto-api/internal/modules/ubereats"
	"welloresto-api/internal/modules/upsell"
	"welloresto-api/internal/utils/dbutils"
	receiptUtils "welloresto-api/internal/utils/receipt"

	"welloresto-api/internal/infrastructure/mailer"
	"welloresto-api/internal/safego"

	"go.uber.org/zap"
)

// orderFetcher est le sous-ensemble de orders.OrdersService utilisé par ce service. Permet de
// substituer un fake dans les tests sans dépendre de la requête SQL complète d'OrdersRepository.
type orderFetcher interface {
	ComputeGetOrder(ctx context.Context, merchantID, orderID string) (*models.PendingOrdersResponse, error)
}

// merchantHeaderProvider est le sous-ensemble de accounting.AccountingRepository utilisé par ce
// service (en-tête merchant pour la génération de la facture PDF).
type merchantHeaderProvider interface {
	GetMerchantHeader(ctx context.Context, merchantID string) (*accounting.MerchantHeader, error)
}

// bookingAutoTransitioner est le sous-ensemble de bookings.BookingsService utilisé par les hooks
// automatiques commande -> réservation (CreateOrder, UpdateOrder) et seated->completed
// (DeliverOrder). Permet de substituer un fake dans les tests sans dépendre des dépendances
// lourdes de BookingsService.
type bookingAutoTransitioner interface {
	AttachOrderToBooking(ctx context.Context, merchantID, orderID string, locationIDs []string) error
	AutoCompleteForOrder(ctx context.Context, merchantID, orderID string) error
}

type OrdersLifeCycleService struct {
	db                   *sql.DB
	auditService         audit.AuditService
	ordersLifeCycleRepo  *OrdersLifeCycleRepository
	ordersService        orderFetcher
	deliverySessionsRepo *delivery_sessions.DeliverySessionsRepository
	uberSvc              *ubereats.UberEatsService
	deliverooSvc         *deliveroo.DeliverooService
	log                  *zap.Logger
	notificationsService *notification.NotificationService
	stripeManager        *stripeclient.StripeManager
	upsellTracker        *upsell.Tracker
	customersService     *customers.CustomersService
	redis                *redis.Client
	receiptService       receipt.ReceiptService
	stocksRepo           *stocks.StocksRepository
	accountingRepo       merchantHeaderProvider
	mailerService        mailer.Service
	bookingsSvc          bookingAutoTransitioner
	// Envoi automatique des factures des commandes en ligne (cf. SetOnlineInvoices).
	invoiceOutbound invoiceOutboundRecorder
	invoiceBrands   invoiceBrandResolver
	// scannorderBaseURL : page de retour du client après un paiement par QR code
	// de la caisse (cf. SetScanNOrderBaseURL).
	scannorderBaseURL string
}

func NewOrdersLifeCycleService(ordersRepo *OrdersLifeCycleRepository, stripeSvc *stripeclient.StripeManager, uberSvc *ubereats.UberEatsService, deliverooSvc *deliveroo.DeliverooService, deliverySessionsRepo *delivery_sessions.DeliverySessionsRepository, log *zap.Logger, notificationsService *notification.NotificationService, customersService *customers.CustomersService, redis *redis.Client, auditService audit.AuditService, orders orderFetcher, receiptService receipt.ReceiptService, db *sql.DB, stocksRepo *stocks.StocksRepository, upsellTracker *upsell.Tracker, accountingRepo merchantHeaderProvider, mailerService mailer.Service, bookingsSvc bookingAutoTransitioner) *OrdersLifeCycleService {
	return &OrdersLifeCycleService{
		ordersLifeCycleRepo:  ordersRepo,
		deliverySessionsRepo: deliverySessionsRepo,
		uberSvc:              uberSvc,
		deliverooSvc:         deliverooSvc,
		log:                  log,
		notificationsService: notificationsService,
		stripeManager:        stripeSvc,
		upsellTracker:        upsellTracker,
		customersService:     customersService,
		redis:                redis,
		receiptService:       receiptService,
		auditService:         auditService,
		db:                   db,
		ordersService:        orders,
		stocksRepo:           stocksRepo,
		accountingRepo:       accountingRepo,
		mailerService:        mailerService,
		bookingsSvc:          bookingsSvc,
	}
}

// Helper de type défini pour passer tes fonctions métiers
type OrderMutationFunc func(txCtx context.Context) error

func (s *OrdersLifeCycleService) ExecuteOrderMutation(ctx context.Context, MerchantID, UserID, orderID, action, resourceType string, sendNotification bool, work OrderMutationFunc) error {
	log := logger.FromContext(ctx)

	err := dbutils.RunInTx(ctx, s.db, func(txCtx context.Context) error {
		// 1. Snapshot AVANT
		var oldOrder interface{}
		oldOrders, errBefore := s.ordersService.ComputeGetOrder(txCtx, MerchantID, orderID)
		if errBefore == nil && len(oldOrders.Orders) > 0 {
			oldOrder = oldOrders.Orders[0]
		}

		// 4. Nettoyage Cache Redis (dans la transaction)
		if s.redis != nil {
			key := helpers.GetRedisOrderKey(MerchantID, orderID)
			s.redis.Delete(txCtx, key) // Note: ctx ou txCtx, Redis s'en fiche un peu, mais Delete est synchrone
			log.Info("🧠🚫 Order deleted from Redis cache 🚫🧠 (key: " + key + ")")
		}

		// 2. Exécution de l'action métier
		if err := work(txCtx); err != nil {
			return err
		}

		// 3. Snapshot APRÈS
		var newOrder interface{}
		newOrders, errAfter := s.ordersService.ComputeGetOrder(txCtx, MerchantID, orderID)
		if errAfter == nil && len(newOrders.Orders) > 0 {
			newOrder = newOrders.Orders[0]
		}

		// 5. Enregistrement Audit sécurisé (Chaîné)
		return s.auditService.LogChange(txCtx, MerchantID, UserID, action, resourceType, orderID, oldOrder, newOrder)
	})

	if err != nil {
		return err // Si la tx échoue, on retourne l'erreur (Rollback automatique)
	}

	// --- 6. ACTIONS POST-COMMIT (Effets de bord) ---
	if sendNotification {
		s.notificationsService.SendNotificationAsync(MerchantID, orderID, notification.NotificationTypeOrderUpdate)
	}

	return nil
}

func (s *OrdersLifeCycleService) OrderStillOpen(ctx context.Context, orderID string) (bool, error) {
	return s.ordersLifeCycleRepo.OrderStillOpen(ctx, orderID)
}

func (s *OrdersLifeCycleService) DeleteOrder(ctx context.Context, in models.DenyOrderInput) error {
	log := logger.FromContext(ctx)

	orderStillOpen, err := s.ordersLifeCycleRepo.OrderStillOpen(ctx, in.OrderID)
	if err != nil {
		return nil
	}
	if !orderStillOpen {
		s.notificationsService.SendNotificationAsync(in.MerchantID, in.OrderID, notification.NotificationTypeOrderUpdate)
		return nil
	}

	// 1 — Local DB operations, dans une même transaction (celle de l'appelant
	// s'il en a une) : appelée hors transaction (webhooks, borne,
	// Scan'n'Order), une erreur au milieu laissait une commande annulée avec
	// ses paiements encore actifs (lot A conformité caisse, solution C).
	if err := dbutils.RunInTx(ctx, s.db, func(txCtx context.Context) error {
		// Paiements d'abord (lot C conformité caisse) : vérifie, sous verrou,
		// que la commande est encore ouverte et qu'aucun paiement n'est dans
		// un registre fermé, et les annule ; la clôture suit, puis la trace
		// d'audit de chaque paiement.
		return s.ordersLifeCycleRepo.CancelOrderPayments(txCtx, in.MerchantID, in.OrderID,
			paymentCancelSource(in.UserID), in.UserID, orderCancelReason("Annulation de la commande", in.DeletionReasonID, in.DeletionComment),
			func(txCtx context.Context, hasSaleReceipt bool) error {
				// Commande rouverte après une vente : avoir de cette vente (R2).
				if hasSaleReceipt {
					if err := s.receiptService.CancelSaleReceipt(txCtx, in.MerchantID, in.OrderID); err != nil {
						return fmt.Errorf("cancel sale receipt: %w", err)
					}
				}

				if err := s.ordersLifeCycleRepo.DeleteOrderLocal(
					txCtx,
					in.OrderID,
					in.DeletionReasonID,
					in.DeletionComment,
					in.UserID,
				); err != nil {
					return err
				}

				// Reactivate rewards
				if err := s.customersService.ReactivateRewards(txCtx, in.OrderID); err != nil {
					return fmt.Errorf("reactivate rewards: %w", err)
				}

				// Delete QR
				if err := s.ordersLifeCycleRepo.DeleteQRCode(txCtx, in.OrderID); err != nil {
					return err
				}

				// Clear bookings
				return s.ordersLifeCycleRepo.ClearBookings(txCtx, in.OrderID)
			})
	}); err != nil {
		return err
	}
	if s.redis != nil {
		key := helpers.GetRedisOrderKey(in.MerchantID, in.OrderID)
		s.redis.Delete(ctx, key)
		log.Info("🧠🚫 Order deleted from Redis cache 🚫🧠 (key: " + key + ")")
	}

	// Send notif
	// disabled because it is sent somewher else
	//s.notificationsService.SendNotificationAsync(in.MerchantID, in.OrderID, notification.NotificationTypeOrderUpdate)

	// Integration
	brand, err := s.ordersLifeCycleRepo.GetOrderBrand(ctx, in.OrderID)
	if err != nil {
		return err
	}

	switch brand {
	case models.BrandUberEats:
		// Le délai naît dans la goroutine : créé ici, il était annulé dès le
		// retour de la fonction, avant l'appel à Uber.
		safego.Go("orders.uber_cancel", func() {
			ctxTimeout, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_ = s.uberSvc.CancelOrder(ctxTimeout, in.MerchantID, in.OrderID, in.DeletionReasonID, in.DeletionReasonType, in.DeletionComment)
		})

	case models.BrandDeliveroo:
		// Eviter de rappeler l'api quand c'est une suppression par webhook
		if in.UserID != "WEBHOOK_DELIVEROO" {
			in_changed := models.DenyOrderRequest{
				DeletionComment:    in.DeletionComment,
				DeletionReasonType: in.DeletionReasonType,
				DeletionReasonID:   in.DeletionReasonID,
			}
			safego.Go("orders.deliveroo_cancel", func() {
				ctxTimeout, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				if err := s.deliverooSvc.CancelOrder(ctxTimeout, in.UserID, in.OrderID, in_changed); err != nil {
					s.log.Error("deliveroo cancel failed", zap.String("order_id", in.OrderID), zap.Error(err))
				}
			})
		}
	}

	return nil
}

func (s *OrdersLifeCycleService) SetOrderDeleted(ctx context.Context, in models.DenyOrderInput) error {
	// Comme in nécessite MerchantID et UserID avant exécution
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}
	in.MerchantID = user.MerchantID
	in.UserID = user.UserID

	return s.ExecuteOrderMutation(ctx, user.MerchantID, user.UserID, in.OrderID, models.ActionOrderDelete, models.ResourceOrder, true, func(txCtx context.Context) error {
		// Pareil, DeleteOrder doit bien utiliser le txCtx
		return s.DeleteOrder(txCtx, in)
	})
}

func (s *OrdersLifeCycleService) HandlerFiscalReceiptGeneration(ctx context.Context, merchantID, orderID string) error {

	// 2) --- Récupération des données complètes ---
	fullOrders, err := s.ordersService.ComputeGetOrder(ctx, merchantID, orderID)
	if err != nil {
		return fmt.Errorf("failed to fetch order details for receipt: %w", err)
	}

	fullOrder := fullOrders.Orders[0] // On suppose que la commande existe et qu'on a un seul résultat

	// 3) --- Construction des Snapshots ---
	paymentsSnap := receiptUtils.BuildPaymentsSnapshot(fullOrder.Payments)

	// 4) --- Génération du Reçu Fiscal ---
	if err := s.receiptService.GenerateFiscalReceipt(ctx, &fullOrder, paymentsSnap); err != nil {
		return fmt.Errorf("failed to generate fiscal receipt: %w", err)
	}

	return nil
}

func (s *OrdersLifeCycleService) DeliverOrder(ctx context.Context, UserID, MerchantID, orderID string) error {

	// 1) Mettre la commande en Delivered (local DB updates) et émettre son
	// ticket, dans une même transaction (celle de l'appelant s'il en a une) :
	// appelée hors transaction (tâche de clôture automatique), la commande
	// pouvait rester clôturée sans ticket si l'émission échouait (lot A
	// conformité caisse, solution C).
	// orderMeta contient Brand, BrandOrderID, etc.
	var orderMeta *DeliveredOrderMetadata
	err := dbutils.RunInTx(ctx, s.db, func(txCtx context.Context) error {
		var err error
		if orderMeta, err = s.ordersLifeCycleRepo.SetDeliveredLocal(txCtx, orderID); err != nil {
			return err
		}
		if err := s.HandlerFiscalReceiptGeneration(txCtx, MerchantID, orderID); err != nil {
			logger.FromContext(ctx).Error(err.Error())
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}

	// Déduction des stocks des composants consommés par la commande.
	// Non-bloquant : si la déduction échoue (recette absente, composant inconnu, etc.),
	// la fermeture de commande n'est pas annulée.
	if s.stocksRepo != nil {
		if stockErr := s.stocksRepo.ConsumeOrderStock(ctx, MerchantID, UserID, orderID); stockErr != nil {
			logger.FromContext(ctx).Error("stock consumption failed on order close",
				zap.String("order_id", orderID),
				zap.Error(stockErr),
			)
		}
	}

	// Déduction des stocks des ingrédients liés aux options sélectionnées
	// (ex. "Extra fromage"). Indépendante de la déduction ci-dessus : l'échec
	// de l'une n'empêche jamais l'autre, ni la fermeture de la commande.
	if s.stocksRepo != nil {
		if optionsStockErr := s.stocksRepo.ConsumeOrderOptionsStock(ctx, MerchantID, UserID, orderID); optionsStockErr != nil {
			logger.FromContext(ctx).Warn("stock consumption for selected options failed on order close",
				zap.String("order_id", orderID),
				zap.Error(optionsStockErr),
			)
		}
	}

	// Pont automatique seated -> completed : fire-and-forget, ne doit jamais
	// affecter la fermeture de la commande (cf. bookingAutoTransitioner).
	if s.bookingsSvc != nil {
		if hookErr := s.bookingsSvc.AutoCompleteForOrder(ctx, MerchantID, orderID); hookErr != nil {
			logger.FromContext(ctx).Error("booking auto-complete hook failed",
				zap.String("order_id", orderID),
				zap.Error(hookErr),
			)
		}
	}

	// 5) Handle integration (Deliveroo, UberEats, etc.)
	switch orderMeta.Brand {
	case models.BrandUberEats:
		mID, oID := MerchantID, orderID
		safego.Go("orders.uber_byoc_delivered", func() {
			ctxTimeout, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := s.uberSvc.UberEatsBYOCStatusUpdate(ctxTimeout, mID, oID, ubereats.StatusBYOCDelivered); err != nil {
				s.log.Error("uber BYOC delivered status update failed", zap.String("order_id", oID), zap.Error(err))
			}
		})
		return nil

	case models.BrandDeliveroo:
		if orderMeta.BrandOrderID != nil {
			brandOrderID := *orderMeta.BrandOrderID
			safego.Go("orders.deliveroo_collected", func() { _ = s.deliverooSvc.SetCollected(brandOrderID) })
		}
		return nil

	default:
		return nil
	}
}

func (s *OrdersLifeCycleService) SetDelivered(ctx context.Context, orderID string) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}

	orderStillOpen, err := s.ordersLifeCycleRepo.OrderStillOpen(ctx, orderID)
	if err != nil {
		return err
	}
	if !orderStillOpen {
		s.notificationsService.SendNotificationAsync(user.MerchantID, orderID, notification.NotificationTypeOrderUpdate)
		return nil
	}

	return s.ExecuteOrderMutation(ctx, user.MerchantID, user.UserID, orderID, models.ActionOrderClose, models.ResourceOrder, true, func(txCtx context.Context) error {
		if err := s.customersService.ProcessOrderLoyalty(txCtx, orderID); err != nil {
			return err
		}
		return s.DeliverOrder(txCtx, user.UserID, user.MerchantID, orderID)
	})
}

// AssertOrderFullyPaid renvoie *models.OrderNotFullyPaidError si la commande
// n'est pas integralement encaissee, nil sinon. Une commande deja close passe
// toujours (SetDelivered est alors un no-op idempotent).
//
// Pre-controle consultatif destine aux clotures multi-commandes, qui veulent
// savoir avant d'ecrire quoi que ce soit si toutes les commandes passeront.
// Le controle qui fait foi reste celui de SetDeliveredLocal, execute sous
// verrou de ligne dans la transaction de cloture.
func (s *OrdersLifeCycleService) AssertOrderFullyPaid(ctx context.Context, orderID string) error {
	orderStillOpen, err := s.ordersLifeCycleRepo.OrderStillOpen(ctx, orderID)
	if err != nil {
		return err
	}
	if !orderStillOpen {
		return nil
	}

	price, paidAmount, err := s.ordersLifeCycleRepo.GetOrderPaymentBalance(ctx, orderID)
	if err != nil {
		return err
	}
	if paidAmount != price {
		return &models.OrderNotFullyPaidError{
			OrderID:    orderID,
			PaidAmount: paidAmount,
			Price:      price,
		}
	}

	return nil
}

func (s *OrdersLifeCycleService) SetDeliveredExternal(ctx context.Context, MerchantID, UserID, orderID string) error {
	// La confirmation de livraison d'une plateforme (Uber Eats) arrive souvent
	// après la clôture en caisse. Une commande déjà close n'est ni reclôturée
	// ni rechaînée, et ne reçoit pas de second ticket (lot A conformité
	// caisse, C10) : avant, sa clôture était réécrite et un second ticket de
	// vente émis.
	orderStillOpen, err := s.ordersLifeCycleRepo.OrderStillOpen(ctx, orderID)
	if err != nil {
		return err
	}
	if !orderStillOpen {
		return nil
	}
	return s.ExecuteOrderMutation(ctx, MerchantID, UserID, orderID, models.ActionOrderClose, models.ResourceOrder, true, func(txCtx context.Context) error {
		if err := s.customersService.ProcessOrderLoyalty(txCtx, orderID); err != nil {
			return err
		}
		return s.DeliverOrder(txCtx, UserID, MerchantID, orderID)
	})
}

func (s *OrdersLifeCycleService) ReopenClosedOrder(ctx context.Context, orderID string) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}

	orderStillOpen, err := s.ordersLifeCycleRepo.OrderStillOpen(ctx, orderID)
	if err != nil {
		return err
	}
	if orderStillOpen {
		s.notificationsService.SendNotificationAsync(user.MerchantID, orderID, notification.NotificationTypeOrderUpdate)
		return nil
	}

	return s.ExecuteOrderMutation(ctx, user.MerchantID, user.UserID, orderID, models.ActionOrderReopen, models.ResourceOrder, true, func(txCtx context.Context) error {
		user, _ := middleware.UserFromContext(txCtx)
		return s.ordersLifeCycleRepo.ReopenClosedOrder(txCtx, user.MerchantID, orderID, user.UserID)
	})
}

func (s *OrdersLifeCycleService) AddPayment(ctx context.Context, orderID string, req *models.PaymentRequest) (*models.Payment, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	orderStillOpen, err := s.ordersLifeCycleRepo.OrderStillOpen(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if !orderStillOpen {
		s.notificationsService.SendNotificationAsync(user.MerchantID, orderID, notification.NotificationTypeOrderUpdate)
		return nil, nil
	}

	req.OrderID = orderID

	activeRegister, err := s.ordersLifeCycleRepo.GetActiveCashRegisterID(ctx, user.MerchantID, req.DeviceID)
	if err != nil && req.CashRegisterID == nil {
		return nil, err
	}

	payment := models.Payment{
		OrderID:        req.OrderID,
		MerchantID:     user.MerchantID,
		UserID:         user.UserID,
		CashRegisterID: activeRegister,
		MOP:            req.MOP,
		Amount:         req.Amount,
		OperationType:  models.OperationTypeSale,
		Comment:        &req.Comment,
		Code:           &req.Code,
	}
	if req.CustomerID != nil && *req.CustomerID > 0 {
		payment.AttachCustomerID = *req.CustomerID
	}

	paymentID, err := s.CreatePaymentAndReturnID(ctx, payment)
	if err != nil {
		return nil, err
	}

	// Charger l'objet payment complet
	pmt, err := s.ordersLifeCycleRepo.GetPayment(ctx, payment.OrderID, paymentID)
	if err != nil {
		return nil, err
	}
	return pmt, nil
}

// Nouvelle méthode pour créer un paiement et retourner son ID
func (s *OrdersLifeCycleService) CreatePaymentAndReturnID(ctx context.Context, payment models.Payment) (int64, error) {
	var paymentID int64
	err := s.ExecuteOrderMutation(ctx, payment.MerchantID, payment.UserID, payment.OrderID, models.ActionPaymentAdded, models.ResourcePayment, true, func(txCtx context.Context) error {
		var err error
		paymentID, err = s.ordersLifeCycleRepo.AddPaymentAndReturnID(txCtx, payment)
		return err
	})
	if err == nil {
		s.checkOrderConsistency(ctx, payment.MerchantID, payment.UserID, payment.OrderID, consistencyStagePayment)
	}
	return paymentID, err
}

func (s *OrdersLifeCycleService) CreatePayment(ctx context.Context, payment models.Payment) error {
	err := s.ExecuteOrderMutation(ctx, payment.MerchantID, payment.UserID, payment.OrderID, models.ActionPaymentAdded, models.ResourcePayment, true, func(txCtx context.Context) error {
		return s.ordersLifeCycleRepo.AddPayment(txCtx, payment)
	})
	if err == nil {
		s.checkOrderConsistency(ctx, payment.MerchantID, payment.UserID, payment.OrderID, consistencyStagePayment)
	}
	return err
}

func (s *OrdersLifeCycleService) CreatePaymentNoNotification(ctx context.Context, payment models.Payment) error {
	err := s.ExecuteOrderMutation(ctx, payment.MerchantID, payment.UserID, payment.OrderID, models.ActionPaymentAdded, models.ResourcePayment, false, func(txCtx context.Context) error {
		return s.ordersLifeCycleRepo.AddPayment(txCtx, payment)
	})
	if err == nil {
		s.checkOrderConsistency(ctx, payment.MerchantID, payment.UserID, payment.OrderID, consistencyStagePayment)
	}
	return err
}

func (s *OrdersLifeCycleService) GetPayments(ctx context.Context, orderID string) ([]models.Payment, error) {
	// Vérifier l'authentification (récupérer l'utilisateur depuis le contexte)
	_, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	return s.ordersLifeCycleRepo.GetPaymentsForOrder(ctx, orderID)
}

// GetOrderReceipts renvoie les tickets fiscaux figés d'une commande de
// l'établissement de l'utilisateur (models.ErrNotFound sinon).
func (s *OrdersLifeCycleService) GetOrderReceipts(ctx context.Context, orderID string) (*receipt.OrderReceipts, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	return s.receiptService.GetOrderReceipts(ctx, user.MerchantID, orderID)
}

// DisablePayment annule un paiement depuis la caisse (DELETE
// /orders/{id}/payments/{payment_id}) : aide à l'encaissement, possible
// seulement sur une commande ouverte et un registre ouvert (lot C conformité
// caisse, R4), avec sa trace au journal d'audit (R5). Sinon : refus explicite
// (models.ErrPaymentOrderClosed, models.ErrPaymentRegisterClosed) ; seul le
// remboursement reste possible.
func (s *OrdersLifeCycleService) DisablePayment(ctx context.Context, orderID, paymentID string) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}

	log := logger.FromContext(ctx)

	// 1) Récupérer les informations du paiement
	paymentIntID, err := strconv.ParseInt(paymentID, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid payment_id format: %w", err)
	}

	payment, err := s.ordersLifeCycleRepo.GetPayment(ctx, orderID, paymentIntID)
	if err != nil {
		return fmt.Errorf("failed to fetch payment: %w", err)
	}

	// 2) Vérifier qu'il ne s'agit pas d'un paiement DELIVEROO ou UBER_EATS (non annulable externalement)
	if payment.MOP == models.PaymentDeliveroo || payment.MOP == models.PaymentUberEats {
		return models.ErrCannotDisableExternalPayments
	}

	// 3) Annuler le paiement (contrôles, enabled = false, journal d'audit)
	cancelled, err := s.ordersLifeCycleRepo.CancelPayment(ctx, user.MerchantID, orderID, paymentID, paymentCancelSource(user.UserID), user.UserID)
	if err != nil {
		return err
	}

	// 4) Paiement Stripe effectivement annulé : remboursement ou annulation
	// côté Stripe, après le commit (un refus ne déclenche plus rien).
	if cancelled && payment.MOP == models.PaymentStripe && payment.IntentID != nil && payment.AccountID != nil {
		refund := stripeclient.RefundRequest{IntentID: *payment.IntentID, AccountID: *payment.AccountID}
		safego.Go("orders.stripe_refund_or_cancel", func() { s.stripeManager.RefundOrCancelAsync(refund) })
	}

	if s.redis != nil {
		key := helpers.GetRedisOrderKey(user.MerchantID, orderID)
		s.redis.Delete(ctx, key)
		log.Info("🧠🚫 Order deleted from Redis cache 🚫🧠 (key: " + key + ")")
	}

	s.notificationsService.SendNotificationAsync(user.MerchantID, orderID, notification.NotificationTypeOrderUpdate)

	return nil
}

func (s *OrdersLifeCycleService) SetDistributedProducts(ctx context.Context, req *models.SetDistributedProductsRequest) (map[string]interface{}, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	orderStillOpen, err := s.ordersLifeCycleRepo.OrderStillOpen(ctx, req.OrderID)
	if err != nil {
		return nil, err
	}
	if !orderStillOpen {
		s.notificationsService.SendNotificationAsync(user.MerchantID, req.OrderID, notification.NotificationTypeOrderUpdate)
		return map[string]interface{}{"status": "0"}, nil
	}

	log := logger.FromContext(ctx)

	err = s.ordersLifeCycleRepo.SetDistributedProducts(ctx, user.UserID, user.MerchantID, req)
	if err != nil {
		return map[string]interface{}{
			"status": "-2",
			"error":  err.Error(),
		}, nil
	}
	if s.redis != nil {
		key := helpers.GetRedisOrderKey(user.MerchantID, req.OrderID)
		s.redis.Delete(ctx, key)
		log.Info("🧠🚫 Order deleted from Redis cache 🚫🧠 (key: " + key + ")")
	}

	// Notify
	s.notificationsService.SendNotificationAsync(user.MerchantID, req.OrderID, notification.NotificationTypeOrderUpdate)

	// 3 → Async integrations
	brand, err := s.ordersLifeCycleRepo.GetOrderBrand(ctx, req.OrderID)
	if err != nil {
		return nil, err
	}

	switch brand {
	case models.BrandUberEats, models.BrandDeliveroo:
		s.platformReadyAsync(brand, user.UserID, user.MerchantID, req.OrderID)
	}

	return map[string]interface{}{"status": "1"}, nil
}

func (s *OrdersLifeCycleService) BackToProduction(ctx context.Context, orderID string, req *models.BackToProductionRequest) (map[string]interface{}, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	reason, err := normalizeRemakeReason(req.Reason)
	if err != nil {
		return nil, err
	}
	if len(req.Products) == 0 {
		return nil, fmt.Errorf("%w: products vide", models.ErrInvalidInput)
	}
	for _, p := range req.Products {
		if strings.TrimSpace(p.OrderItemID) == "" || p.Quantity < 0 {
			return nil, fmt.Errorf("%w: produit invalide", models.ErrInvalidInput)
		}
	}

	log := logger.FromContext(ctx)

	err = s.ordersLifeCycleRepo.MarkProductsBackToProduction(ctx, user.UserID, user.MerchantID, orderID, req.Products, reason)
	if err != nil {
		return nil, err
	}
	if s.redis != nil {
		key := helpers.GetRedisOrderKey(user.MerchantID, orderID)
		s.redis.Delete(ctx, key)
		log.Info("🧠🚫 Order deleted from Redis cache 🚫🧠 (key: " + key + ")")
	}

	// Les écrans de production des autres appareils rechargent la commande.
	s.notificationsService.SendNotificationAsync(user.MerchantID, orderID, notification.NotificationTypeOrderUpdate)

	return map[string]interface{}{
		"status": "1",
	}, nil
}

// normalizeRemakeReason : motif optionnel ; vide = aucun motif, sinon il doit
// appartenir à models.RemakeReasons.
func normalizeRemakeReason(reason *string) (*string, error) {
	if reason == nil {
		return nil, nil
	}
	value := strings.ToUpper(strings.TrimSpace(*reason))
	if value == "" {
		return nil, nil
	}
	if !models.RemakeReasons[value] {
		return nil, fmt.Errorf("%w: motif %q inconnu", models.ErrInvalidInput, value)
	}
	return &value, nil
}

func (s *OrdersLifeCycleService) SetOrderAccepted(ctx context.Context, UserID, MerchantID, orderID string) (*models.HandlerDefaultResponseModelSet, error) {
	log := logger.FromContext(ctx)
	accept_order := &models.HandlerDefaultResponseModelSet{}

	// 1) Get brand and merchant (we need merchant id to call integrators)
	orderMeta, err := s.ordersLifeCycleRepo.GetOrderBrandAndMerchant(ctx, orderID)
	if err != nil {
		log.Error("WEBHOOK DELIVEROO - " + err.Error())
		accept_order.Status = "error"
		return accept_order, err
	}

	// 2) Update local order immediately (set OPEN, PENDING, ACCEPTED as in PHP).
	// Commande close : acceptation ignorée, sans appel aux plateformes (lot C
	// conformité caisse, une acceptation ne rouvre jamais une commande).
	applied, err := s.ordersLifeCycleRepo.SetOrderAcceptedLocal(ctx, orderID)
	if err != nil {
		accept_order.Status = "error"
		return accept_order, err
	}
	if !applied {
		log.Warn("acceptation ignorée : commande close", zap.String("order_id", orderID), zap.String("user_id", UserID))
		accept_order.Status = "success"
		return accept_order, nil
	}
	if s.redis != nil {
		key := helpers.GetRedisOrderKey(MerchantID, orderID)
		s.redis.Delete(ctx, key)
		log.Info("🧠🚫 Order deleted from Redis cache 🚫🧠 (key: " + key + ")")
	}

	// 3) If brand is external, call integration ASYNC
	brand := orderMeta.Brand
	switch brand {
	case models.BrandUberEats:
		// call Uber Eats integration async
		log.Info("Async Call Uber Eats")
		mID, oID := MerchantID, orderID
		safego.Go("orders.uber_accept", func() {
			ctxTimeout, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			acceptErr := s.uberSvc.AcceptOrder(ctxTimeout, mID, oID)
			if acceptErr != nil {
				s.log.Error("uber accept failed", zap.String("order_id", oID), zap.Error(acceptErr))
			}
			s.finishPlatformAcceptance(mID, oID, acceptErr)
		})
	case models.BrandDeliveroo:
		if UserID != models.DeliverooWebhookUserID {
			mID, oID := MerchantID, orderID
			safego.Go("orders.deliveroo_accept", func() {
				ctxTimeout, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				if err := s.deliverooSvc.AcceptOrder(ctxTimeout, mID, oID); err != nil {
					s.log.Error("deliveroo accept failed", zap.String("order_id", oID), zap.Error(err))
				}

				s.notificationsService.SendNotificationAsync(mID, oID, notification.NotificationTypeOrderUpdate)
			})

		} else {
			s.notificationsService.SendNotificationAsync(MerchantID, orderID, notification.NotificationTypeOrderUpdate)
		}
	default:
		// Internal order — nothing else to do
		s.notificationsService.SendNotificationAsync(MerchantID, orderID, notification.NotificationTypeOrderUpdate)
	}

	accept_order.Status = "success"
	return accept_order, err
}

// finishPlatformAcceptance conclut l'acceptation d'une commande Uber Eats une
// fois la réponse d'Uber connue : c'est le seul moment où les appareils sont
// prévenus (docs/acceptation-auto-commandes-plateformes.md). Refusée par Uber,
// la commande revient dans les commandes à accepter. Le cache Redis est vidé
// après l'écriture et avant la notification, sinon la caisse relirait la
// version d'avant. Contexte neuf : celui de l'appel Uber peut avoir expiré.
func (s *OrdersLifeCycleService) finishPlatformAcceptance(merchantID, orderID string, acceptErr error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if acceptErr != nil {
		if _, err := s.ordersLifeCycleRepo.RevertOrderAcceptedLocal(ctx, orderID); err != nil {
			s.log.Error("revert of local acceptance failed", zap.String("order_id", orderID), zap.Error(err))
		}
	}
	if s.redis != nil {
		s.redis.Delete(ctx, helpers.GetRedisOrderKey(merchantID, orderID))
	}
	s.notificationsService.SendNotificationAsync(merchantID, orderID, notification.NotificationTypeOrderUpdate)
}

// AutoAcceptOrder accepte automatiquement une commande de plateforme créée par
// CreateOrderWithoutNotification. SetOrderAccepted notifie les appareils une
// fois l'acceptation tranchée ; s'il échoue avant (erreur base), la commande,
// restée à accepter, n'a été notifiée nulle part : on la notifie ici pour
// qu'elle apparaisse en caisse.
func (s *OrdersLifeCycleService) AutoAcceptOrder(ctx context.Context, userID, merchantID, orderID string) error {
	if _, err := s.SetOrderAccepted(ctx, userID, merchantID, orderID); err != nil {
		s.notificationsService.SendNotificationAsync(merchantID, orderID, notification.NotificationTypeOrderUpdate)
		return err
	}
	return nil
}

func (s *OrdersLifeCycleService) AcceptOrder(ctx context.Context, orderID string) (*models.HandlerDefaultResponseModelSet, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return &models.HandlerDefaultResponseModelSet{}, err
	}

	orderStillOpen, err := s.ordersLifeCycleRepo.OrderStillOpen(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if !orderStillOpen {
		return nil, models.ErrOrderClosed
	}

	return s.SetOrderAccepted(ctx, user.UserID, user.MerchantID, orderID)
}

func (s *OrdersLifeCycleService) StartDelivery(ctx context.Context, orderID string, userID string) (map[string]any, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return map[string]interface{}{"status": "0", "error": err.Error()}, err
	}

	orderStillOpen, err := s.ordersLifeCycleRepo.OrderStillOpen(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if !orderStillOpen {
		s.notificationsService.SendNotificationAsync(user.MerchantID, orderID, notification.NotificationTypeOrderUpdate)
		return nil, models.ErrOrderClosed
	}

	log := logger.FromContext(ctx)

	// 1) Update Wello DB
	integrationInfo, err := s.ordersLifeCycleRepo.MarkOrderAsDeliveryStarted(ctx, orderID, userID)
	if err != nil {
		return map[string]interface{}{"status": "0", "error": err.Error()}, err
	}
	if s.redis != nil {
		key := helpers.GetRedisOrderKey(user.MerchantID, orderID)
		s.redis.Delete(ctx, key)
		log.Info("🧠🚫 Order deleted from Redis cache 🚫🧠 (key: " + key + ")")
	}

	// 2) Send realtime update
	//s.notifier.SendOrderUpdate(integrationInfo.MerchantID, orderID)

	// 3) Branch Uber Eats / Deliveroo asynchronously
	switch integrationInfo.Brand {
	case models.BrandUberEats:
		mID, oID := integrationInfo.MerchantID, orderID
		safego.Go("orders.uber_byoc_started", func() {
			ctxTimeout, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := s.uberSvc.UberEatsBYOCStatusUpdate(ctxTimeout, mID, oID, ubereats.StatusBYOCStarted); err != nil {
				s.log.Error("uber BYOC started status update failed", zap.String("order_id", oID), zap.Error(err))
			}
		})

	case models.BrandDeliveroo:
		// Une seule goroutine : l'ancienne goroutine imbriquée recevait un délai
		// déjà annulé par la goroutine qui la lançait.
		brandOrderID := integrationInfo.BrandOrderID
		safego.Go("orders.deliveroo_start_delivery", func() {
			ctxTimeout, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := s.deliverooSvc.StartDeliverooDelivery(ctxTimeout, brandOrderID); err != nil {
				s.log.Error("deliveroo start delivery failed", zap.String("order_id", orderID), zap.Error(err))
			}
		})
	}

	return map[string]interface{}{"status": "1"}, nil
}

func (s *OrdersLifeCycleService) SetOrderDenied(ctx context.Context, OrderID string, in models.DenyOrderRequest) error {
	log := logger.FromContext(ctx)

	// 1) Get brand and merchant (we need merchant id to call integrators)
	orderMeta, err := s.ordersLifeCycleRepo.GetOrderBrandAndMerchant(ctx, OrderID)
	if err != nil {
		return err
	}

	// 2) Update local order immediately and update payments, dans une même
	// transaction (celle de l'appelant s'il en a une) : le refus n'était
	// jamais transactionnel (lot A conformité caisse, solution C).
	err = dbutils.RunInTx(ctx, s.db, func(txCtx context.Context) error {
		// Paiements d'abord, comme DeleteOrder : refuse une commande déjà
		// close (models.ErrOrderClosed, que le webhook Stripe ignore) — ce
		// chemin n'avait aucun contrôle hors de la route caisse.
		return s.ordersLifeCycleRepo.CancelOrderPayments(txCtx, in.MerchantID, OrderID,
			paymentCancelSource(in.UserID), in.UserID, orderCancelReason("Refus de la commande", in.DeletionReasonID, in.DeletionComment),
			func(txCtx context.Context, hasSaleReceipt bool) error {
				// Commande rouverte après une vente : avoir de cette vente (R2).
				if hasSaleReceipt {
					if err := s.receiptService.CancelSaleReceipt(txCtx, in.MerchantID, OrderID); err != nil {
						return fmt.Errorf("cancel sale receipt: %w", err)
					}
				}
				return s.ordersLifeCycleRepo.DenyOrderLocal(txCtx,
					OrderID,
					in.DeletionReasonID,
					in.DeletionComment,
					in.UserID,
				)
			})
	})
	if err != nil {
		return err
	}
	if s.redis != nil {
		key := helpers.GetRedisOrderKey(in.MerchantID, OrderID)
		s.redis.Delete(ctx, key)
		log.Info("🧠🚫 Order deleted from Redis cache 🚫🧠 (key: " + key + ")")
	}

	// 3) If brand is external, call integration ASYNC
	brand := orderMeta.Brand
	merchantID := orderMeta.MerchantID
	switch brand {
	case models.BrandUberEats:
		// call Uber Eats integration async
		mID, oID := merchantID, OrderID
		safego.Go("orders.uber_deny", func() {
			ctxTimeout, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := s.uberSvc.DenyOrder(ctxTimeout, mID, oID, in.DeletionReasonID, in.DeletionReasonType, in.DeletionComment); err != nil {
				s.log.Error("uber deny failed", zap.String("order_id", oID), zap.Error(err))
			}

			s.notificationsService.SendNotificationAsync(in.MerchantID, oID, notification.NotificationTypeOrderUpdate)
		})
	case models.BrandDeliveroo:
		oID := OrderID
		safego.Go("orders.deliveroo_deny", func() {
			ctxTimeout, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := s.deliverooSvc.DenyOrder(ctxTimeout, oID, in); err != nil {
				s.log.Error("deliveroo deny failed", zap.String("order_id", oID), zap.Error(err))
			}

			s.notificationsService.SendNotificationAsync(in.MerchantID, oID, notification.NotificationTypeOrderUpdate)
		})
	default:
		// Internal order — nothing else to do
		s.notificationsService.SendNotificationAsync(in.MerchantID, OrderID, notification.NotificationTypeOrderUpdate)
	}

	return nil
}

func (s *OrdersLifeCycleService) DenyOrder(ctx context.Context, OrderID string, in models.DenyOrderRequest) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}

	orderStillOpen, err := s.ordersLifeCycleRepo.OrderStillOpen(ctx, OrderID)
	if err != nil {
		return err
	}
	if !orderStillOpen {
		s.notificationsService.SendNotificationAsync(in.MerchantID, OrderID, notification.NotificationTypeOrderUpdate)
		return nil
	}

	in.UserID = user.UserID
	in.MerchantID = user.MerchantID

	return s.SetOrderDenied(ctx, OrderID, in)
}

func (s *OrdersLifeCycleService) SetReadyForDistribution(ctx context.Context, in models.ReadyForDistributionInput) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}
	log := logger.FromContext(ctx)

	orderStillOpen, err := s.ordersLifeCycleRepo.OrderStillOpen(ctx, in.OrderID)
	if err != nil {
		return err
	}
	if !orderStillOpen {
		s.notificationsService.SendNotificationAsync(in.MerchantID, in.OrderID, notification.NotificationTypeOrderUpdate)
		return nil
	}

	in.UserID = user.UserID
	in.MerchantID = user.MerchantID

	// 1 → Wello local update
	if err := s.ordersLifeCycleRepo.SetReadyForDistribution(ctx, in.OrderID, in.MerchantID); err != nil {
		return err
	}
	if s.redis != nil {
		key := helpers.GetRedisOrderKey(in.MerchantID, in.OrderID)
		s.redis.Delete(ctx, key)
		log.Info("🧠🚫 Order deleted from Redis cache 🚫🧠 (key: " + key + ")")
	}

	// 2 → Send notif
	s.notificationsService.SendNotificationAsync(in.MerchantID, in.OrderID, notification.NotificationTypeOrderUpdate)

	// 3 → Async integrations
	brand, err := s.ordersLifeCycleRepo.GetOrderBrand(ctx, in.OrderID)
	if err != nil {
		return err
	}

	switch brand {
	case models.BrandUberEats, models.BrandDeliveroo:
		s.platformReadyAsync(brand, in.UserID, in.MerchantID, in.OrderID)
	}

	return nil
}

// platformReadyAsync signale à Uber Eats ou Deliveroo que la commande est
// prête, sans bloquer la réponse. Le délai naît dans la goroutine : créé par
// l'appelant, il était annulé dès son retour, avant l'appel à la plateforme.
func (s *OrdersLifeCycleService) platformReadyAsync(brand, userID, merchantID, orderID string) {
	safego.Go("orders.platform_ready", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var err error
		switch brand {
		case models.BrandUberEats:
			err = s.uberSvc.SetOrderReady(ctx, userID, merchantID, orderID, false)
		case models.BrandDeliveroo:
			err = s.deliverooSvc.ReadyForCollection(ctx, orderID)
		}
		if err != nil {
			s.log.Error("platform ready failed", zap.String("brand", brand), zap.String("order_id", orderID), zap.Error(err))
		}
	})
}

func (s *OrdersLifeCycleService) UpdateProductionStatus(ctx context.Context, req *UpdateProductionStatusRequest) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}
	log := logger.FromContext(ctx)

	// 1. Mise à jour en base de données
	affectedOrderIDs, err := s.ordersLifeCycleRepo.UpdateProductionStatus(ctx, user.MerchantID, req)
	if err != nil {
		return err
	}

	// 2. Invalidation du cache Redis (Déduplication)
	// On utilise un map pour ne traiter chaque OrderID qu'une seule fois
	processedIDs := make(map[string]bool)
	for _, aOrderID := range affectedOrderIDs {
		if !processedIDs[aOrderID] {
			// Suppression de la clé centralisée
			if s.redis != nil {
				key := helpers.GetRedisOrderKey(user.MerchantID, aOrderID)
				s.redis.Delete(ctx, key)
				log.Info("🧠🚫 Order deleted from Redis cache 🚫🧠 (key: " + key + ")")
			}
			processedIDs[aOrderID] = true
		}
	}

	// 3. Envoi des notifications
	// On boucle sur le map pour ne notifier qu'une fois par commande également
	for aOrderID := range processedIDs {
		s.notificationsService.SendNotificationAsync(user.MerchantID, aOrderID, notification.NotificationTypeOrderUpdate)
	}

	return nil
}

func (s *OrdersLifeCycleService) ProcessRefund(ctx context.Context, req models.RefundRequest) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}

	// On démarre la transaction (j'utilise ta structure ExecuteOrderMutation)
	return s.ExecuteOrderMutation(ctx, user.MerchantID, user.UserID, req.OrderID, models.ActionOrderRefund, models.ResourceOrder, true, func(txCtx context.Context) error {
		log := logger.FromContext(txCtx)

		// 1. Vérifier qu'un registre de caisse est bien OUVERT pour ce Device/Merchant
		activeRegister, err := s.ordersLifeCycleRepo.GetActiveCashRegisterID(txCtx, user.MerchantID, req.DeviceID)
		if err != nil {
			return err
		}

		// 2. Récupérer le reçu fiscal d'origine : le dernier ticket de vente,
		// pas un avoir (un second remboursement partiel échouait).
		originalReceipt, err := s.receiptService.GetSaleReceiptByOrderID(txCtx, req.OrderID)
		if err != nil {
			log.Error(err.Error())
			return models.ErrReceiptNotFound
		}

		if originalReceipt.TotalTTC < req.Amount {
			log.Error(fmt.Sprintf("Refund amount is greater than original receipt total for receipt %s : %d > %d", originalReceipt.ReceiptID, req.Amount, originalReceipt.TotalTTC))
			return models.ErrRefoundMustBeLowerThanOriginalReceipt
		}

		// 3. Créer le paiement négatif
		// On force le montant en négatif ici. C'est la garantie backend.
		refundAmount := -req.Amount
		comment := fmt.Sprintf("Remboursement. Réf facture: %s. Motif: %s", originalReceipt.ReceiptNumber, req.Comment)

		refundPayment := models.Payment{
			//PaymentID:     helpers.GeneratePrefixedID("PAY"),
			OrderID:        req.OrderID,
			MerchantID:     user.MerchantID,
			UserID:         user.UserID,
			CashRegisterID: activeRegister, // On l'attache au registre d'AUJOURD'HUI
			MOP:            req.MOP,
			Amount:         refundAmount,
			OperationType:  models.OperationTypeRefund,
			Comment:        &comment,
		}

		if err := s.ordersLifeCycleRepo.AddPayment(txCtx, refundPayment); err != nil {
			return fmt.Errorf("échec de l'insertion du paiement : %w", err)
		}

		// 4. Générer le Reçu d'Avoir (Credit Note)
		// On crée un reçu avec un total négatif qui annule comptablement la vente
		err = s.receiptService.GenerateRefundReceipt(txCtx, user.MerchantID, req.OrderID, originalReceipt, refundAmount, req.MOP)
		if err != nil {
			return fmt.Errorf("échec de la génération de l'avoir fiscal : %w", err)
		}

		// (Optionnel) 5. Mettre à jour le statut de la commande si c'est un remboursement total
		// Si Amount remboursé == TotalTTC de la commande, alors Order.Status = "REFUNDED"
		// Sinon, Order.Status = "PARTIALLY_REFUNDED"

		return nil
	})
}

func (s *OrdersLifeCycleService) CreateOrder(ctx context.Context, req *models.RequestObject) (*models.CreateOrderResult, error) {
	return s.createOrder(ctx, req, true)
}

// CreateOrderWithoutNotification crée une commande de plateforme acceptée
// automatiquement : aucune notification à la création, sinon la caisse
// l'affiche quelques secondes dans les commandes à accepter. Les appareils
// sont prévenus par AutoAcceptOrder, que l'appelant doit appeler ensuite.
func (s *OrdersLifeCycleService) CreateOrderWithoutNotification(ctx context.Context, req *models.RequestObject) (*models.CreateOrderResult, error) {
	return s.createOrder(ctx, req, false)
}

func (s *OrdersLifeCycleService) createOrder(ctx context.Context, req *models.RequestObject, notify bool) (*models.CreateOrderResult, error) {
	log := logger.FromContext(ctx)
	warnIgnoredFees(ctx, req)

	result, err := s.ordersLifeCycleRepo.CreateOrder(ctx, req)

	if err != nil {
		log.Error(err.Error())
	} else {
		s.afterOrderCreated(ctx, req, result, notify)
	}

	return result, err
}

// afterOrderCreated : suites d'une création réussie (notification, contrôle de
// cohérence, réservation de la table, suivi de l'upsell), hors transaction.
func (s *OrdersLifeCycleService) afterOrderCreated(ctx context.Context, req *models.RequestObject, result *models.CreateOrderResult, notify bool) {
	log := logger.FromContext(ctx)
	log.Info("🆕 New order created for merchant " + req.MerchantID + " : " + result.OrderID)
	// Une commande de plateforme avec produits en rupture n'est pas acceptée
	// automatiquement : le personnel doit la voir tout de suite, même si l'appelant
	// avait demandé de ne pas notifier (acceptation automatique).
	if notify || len(result.UnavailableProducts) > 0 {
		s.notificationsService.SendNotificationAsync(req.MerchantID, result.OrderID, notification.NotificationTypeOrderUpdate)
	}

	createdBy := ""
	if req.Order.CreatedBy != nil {
		createdBy = *req.Order.CreatedBy
	}
	s.checkOrderConsistency(ctx, req.MerchantID, createdBy, result.OrderID, consistencyStageCreate)

	// Réservation de la table : la commande lui est liée et reçoit son
	// client. Ne doit jamais affecter la création de la commande.
	s.attachOrderToBooking(ctx, bookingHookStageCreate, req.MerchantID, result.OrderID, orderRequestLocationIDs(req.Order.Locations))

	s.trackUpsell(ctx, req, result.OrderID)
}

// trackUpsell : suivi de la suggestion d'upsell acceptée, au mieux — ne doit
// jamais affecter la réponse.
func (s *OrdersLifeCycleService) trackUpsell(ctx context.Context, req *models.RequestObject, orderID string) {
	if s.upsellTracker == nil || req.UpsellSuggestionID == nil || *req.UpsellSuggestionID == "" {
		return
	}
	logger.FromContext(ctx).Info("upsell tracking dispatched",
		zap.String("suggestion_id", *req.UpsellSuggestionID),
		zap.String("order_id", orderID),
	)

	finalProducts := make([]models.ProductEntry, 0, len(req.Order.Products))
	for _, p := range req.Order.Products {
		qty := p.Quantity
		finalProducts = append(finalProducts, models.ProductEntry{
			ProductID: p.ProductID,
			Name:      p.ProductName,
			Price:     int64(p.Price),
			Quantity:  &qty,
		})
	}

	s.upsellTracker.TrackAsync(
		ctx,
		*req.UpsellSuggestionID,
		req.MerchantID,
		orderID,
		finalProducts,
	)
}

// This function will add Merchant ID and User ID to the payload
//
// Seul point d'entrée du flux POS (route POST /orders/create, derrière
// authMiddleware) — Kiosk, ScanNOrder et les webhooks Uber Eats/Deliveroo
// appellent CreateOrder directement sans passer par ici.
//
// FEATURE DÉSACTIVÉE (2026-09-19) : le recalcul serveur de TTC/HT/TVA
// (computeOrderTotals, repository.go) est volontairement mis en commentaire
// ci-dessous. Décision : attendre la fin 2026 pour voir si le bug se
// reproduit et si le POS peut être corrigé à la source. Voir
// docs/decisions.md, « Recalcul serveur du prix POS — désactivé ». Pour
// réactiver : décommenter ce bloc ET celui de PrepareUpdateOrder, puis
// passer posRecomputeEnabled à true dans
// TestComputeOrderTotals_POSOnly_Postgres.
func (s *OrdersLifeCycleService) PrepareCreateOrder(ctx context.Context, req *models.RequestObject) (*models.CreateOrderResult, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	req.MerchantID = user.MerchantID
	req.Order.CreatedBy = &user.UserID

	// ttc, ht, tva, err := s.ordersLifeCycleRepo.computeOrderTotals(ctx, req.MerchantID, req.Order.OrderType, req.Order.Products, req.Order.DeliveryFees)
	// if err != nil {
	// 	s.log.Error("computeOrderTotals failure", zap.Error(err))
	// 	return nil, err
	// }
	// req.Order.TTC = ttc
	// req.Order.HT = ht
	// req.Order.TVA = tva

	return s.CreateOrder(ctx, req)
}

// This function will add Merchant_Id to the payload
//
// Même restriction au flux POS que PrepareCreateOrder ci-dessus, et même
// désactivation du recalcul (voir le commentaire de PrepareCreateOrder).
func (s *OrdersLifeCycleService) PrepareUpdateOrder(ctx context.Context, req *models.RequestObject) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}

	// Avant le test d'ouverture : la notification de commande déjà close en a
	// besoin pour atteindre les appareils de l'établissement.
	req.MerchantID = user.MerchantID

	orderStillOpen, err := s.ordersLifeCycleRepo.OrderStillOpen(ctx, *req.Order.OrderID)
	if err != nil {
		return err
	}
	if !orderStillOpen {
		s.notificationsService.SendNotificationAsync(req.MerchantID, *req.Order.OrderID, notification.NotificationTypeOrderUpdate)
		return nil
	}

	req.Order.CreatedBy = &user.UserID

	// ttc, ht, tva, err := s.ordersLifeCycleRepo.computeOrderTotals(ctx, req.MerchantID, req.Order.OrderType, req.Order.Products, req.Order.DeliveryFees)
	// if err != nil {
	// 	s.log.Error("computeOrderTotals failure", zap.Error(err))
	// 	return err
	// }
	// req.Order.TTC = ttc
	// req.Order.HT = ht
	// req.Order.TVA = tva

	return s.UpdateOrder(ctx, req)
}

func (s *OrdersLifeCycleService) UpdateOrder(ctx context.Context, req *models.RequestObject) error {
	log := logger.FromContext(ctx)
	warnIgnoredFees(ctx, req)

	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}

	req.MerchantID = user.MerchantID
	var oldLocationIDs []string

	// Tout ce qui est dans ce bloc est transactionnel !
	err = dbutils.RunInTx(ctx, s.db, func(txCtx context.Context) error {

		// 1. Récupérer l'état AVANT (utilise txCtx pour rester dans la transaction)
		oldOrders, _ := s.ordersService.ComputeGetOrder(txCtx, user.MerchantID, *req.Order.OrderID)
		oldOrder := oldOrders.Orders[0] // on suppose qu'il y a toujours une commande, à adapter si besoin
		oldLocationIDs = orderLocationIDs(oldOrder.Location)
		if err != nil {
			return err
		}

		// 2. Mettre à jour (utilise txCtx)
		if err := s.ordersLifeCycleRepo.UpdateOrder(txCtx, req); err != nil {
			return err
		}

		// Nettoyage Redis
		if s.redis != nil {
			key := helpers.GetRedisOrderKey(user.MerchantID, *req.Order.OrderID)
			s.redis.Delete(ctx, key)
			log.Info("🧠🚫 Order deleted from Redis cache 🚫🧠 (key: " + key + ")")
		}

		// 3. Récupérer l'état APRES
		// (ou construire le newOrder en mémoire si tu préfères éviter un SELECT)
		newOrders, err := s.ordersService.ComputeGetOrder(txCtx, user.MerchantID, *req.Order.OrderID)
		if err != nil {
			log.Error("failed to fetch updated order", zap.Error(err))
		}
		newOrder := newOrders.Orders[0] // on suppose qu'il y a toujours une commande, à adapter si besoin

		// 4. AUDIT : C'est dans la même transaction !
		err = s.auditService.LogChange(
			txCtx,
			user.MerchantID,
			user.UserID,
			models.ActionOrderUpdate,
			models.ResourceOrder,
			*req.Order.OrderID,
			oldOrder,
			newOrder,
		)
		if err != nil {
			return err // Si l'audit pète, ça fera un Rollback de tout le bloc !
		}

		return nil // Tout est bon, Commit !
	})

	if err != nil {
		log.Error("UpdateOrder transaction failed: " + err.Error())
		return err
	}

	// 5. Actions asynchrones / hors base de données (se font UNIQUEMENT si le commit a réussi)
	s.notificationsService.SendNotificationAsync(req.MerchantID, *req.Order.OrderID, notification.NotificationTypeOrderUpdate)
	s.checkOrderConsistency(ctx, req.MerchantID, user.UserID, *req.Order.OrderID, consistencyStageUpdate)

	// Commande déplacée sur d'autres tables : la réservation de la nouvelle
	// table la reçoit (si la commande n'en a pas déjà une).
	if newLocationIDs := orderRequestLocationIDs(req.Order.Locations); !sameIDSet(oldLocationIDs, newLocationIDs) {
		s.attachOrderToBooking(ctx, bookingHookStageUpdate, req.MerchantID, *req.Order.OrderID, newLocationIDs)
	}

	return nil
}

var invoiceEmailRegex = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

// maxBrevoAttachmentBytes correspond à la limite de 4 Mo annoncée par Brevo pour le payload
// "attachment", mesurée APRÈS encodage base64 (~33% d'inflation par rapport aux octets bruts).
const maxBrevoAttachmentBytes = 4 * 1024 * 1024

// SendInvoiceByEmail génère la facture PDF de la commande à partir du Receipt déjà figé (NF525,
// aucun recalcul) et l'envoie par email au client en pièce jointe via Brevo. Le client lié à la
// commande est résolu/créé/mis à jour et rattaché à la commande dans une transaction qui est
// commitée indépendamment du succès de l'envoi de l'email.
func (s *OrdersLifeCycleService) SendInvoiceByEmail(ctx context.Context, orderID string, req *SendInvoiceEmailRequest) (*SendInvoiceEmailResponse, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	email := strings.TrimSpace(req.Email)
	if email == "" || !invoiceEmailRegex.MatchString(email) {
		return nil, models.ErrInvoiceInvalidEmail
	}

	orders, err := s.ordersService.ComputeGetOrder(ctx, user.MerchantID, orderID)
	if err != nil {
		return nil, err
	}
	if orders == nil || len(orders.Orders) == 0 {
		return nil, models.ErrNotFound
	}
	order := orders.Orders[0]

	var customerID string
	var customerName string

	err = dbutils.RunInTx(ctx, s.db, func(txCtx context.Context) error {
		firstName := strings.TrimSpace(req.FirstName)
		lastName := strings.TrimSpace(req.LastName)

		var existing *models.Customer
		var lookupErr error

		if req.CustomerID != nil && strings.TrimSpace(*req.CustomerID) != "" {
			existing, lookupErr = s.customersService.GetCustomerByID(txCtx, user.MerchantID, *req.CustomerID)
			if lookupErr == sql.ErrNoRows {
				return models.ErrInvoiceCustomerNotFound
			}
			if lookupErr != nil {
				return lookupErr
			}
		} else {
			existing, lookupErr = s.customersService.FindCustomerByEmail(txCtx, user.MerchantID, email)
			if lookupErr != nil && lookupErr != sql.ErrNoRows {
				return lookupErr
			}
		}

		toUpsert := &models.Customer{MerchantID: user.MerchantID, CustomerEmail: &email}
		if firstName != "" {
			toUpsert.CustomerFirstName = &firstName
		}
		if lastName != "" {
			toUpsert.CustomerLastName = &lastName
		}

		var oldState interface{}
		if existing != nil {
			oldState = existing
			toUpsert.CustomerID = existing.CustomerID
		}

		newID, err := s.customersService.UpsertCustomer(txCtx, toUpsert)
		if err != nil {
			return fmt.Errorf("failed to upsert customer: %w", err)
		}

		if toUpsert.CustomerID != nil {
			customerID = *toUpsert.CustomerID
		} else if newID != nil {
			customerID = *newID
		}

		newState, err := s.customersService.GetCustomerByID(txCtx, user.MerchantID, customerID)
		if err != nil {
			return fmt.Errorf("failed to reload customer after upsert: %w", err)
		}

		if newState.CustomerFirstName != nil {
			customerName = *newState.CustomerFirstName
		}
		if newState.CustomerLastName != nil && *newState.CustomerLastName != "" {
			if customerName != "" {
				customerName += " "
			}
			customerName += *newState.CustomerLastName
		}

		if err := s.ordersLifeCycleRepo.LinkCustomerToOrder(txCtx, orderID, customerID, user.MerchantID); err != nil {
			return err
		}

		return s.auditService.LogChange(txCtx, user.MerchantID, user.UserID, models.ActionCustomerInvoiceLink, models.ResourceCustomer, customerID, oldState, newState)
	})

	if err != nil {
		return nil, err
	}

	// --- À partir d'ici, le client est lié et commité : un échec d'email n'annule rien. ---

	response := &SendInvoiceEmailResponse{
		CustomerID:  customerID,
		EmailSentTo: email,
	}

	inv, err := s.orderInvoicePDF(ctx, user.MerchantID, orderID, &order, customerID, customerName)
	if err != nil {
		return response, err
	}

	// Envoi tracé (outbound_messages, domaine order_invoice) quand le mailer
	// le permet : la tâche RunOnlineOrderInvoices ne renvoie pas une facture
	// déjà envoyée depuis la caisse.
	sender, tracked := s.mailerService.(onlineInvoiceMailer)
	if !tracked || s.invoiceOutbound == nil {
		if err := s.mailerService.SendInvoiceEmailToCustomer(email, customerName, inv.MerchantName, inv.ReceiptNumber, inv.PDF, inv.FileName); err != nil {
			return response, &EmailDeliveryError{Err: err}
		}
		return response, nil
	}
	messageID, err := s.sendOrderInvoiceMail(ctx, sender, user.MerchantID, email, customerName, inv)
	if err != nil {
		return response, &EmailDeliveryError{Err: err}
	}
	// Le mail est parti : un échec d'écriture ne change pas la réponse, au
	// pire la tâche automatique enverra une seconde fois la facture.
	if err := s.journalOrderInvoice(ctx, orderID, email, messageID); err != nil {
		logger.FromContext(ctx).Warn("invoice sent from POS but not journaled",
			zap.String("order_id", orderID), zap.Error(err))
	}

	return response, nil
}

// orderInvoice est la facture PDF d'une commande close, prête à envoyer.
type orderInvoice struct {
	PDF           []byte
	FileName      string
	ReceiptNumber string
	MerchantName  string
	OrderNum      string
}

// orderInvoicePDF construit la facture PDF d'une commande close à partir de son
// ticket de vente déjà figé (NF525, aucun recalcul). Partagée par l'envoi
// depuis la caisse (SendInvoiceByEmail) et l'envoi automatique des commandes
// en ligne (SendOnlineOrderInvoices).
func (s *OrdersLifeCycleService) orderInvoicePDF(ctx context.Context, merchantID, orderID string, order *models.Order, customerID, customerName string) (*orderInvoice, error) {
	// Ticket de vente et non avoir : un remboursement crée un reçu négatif plus
	// récent rattaché à la même commande.
	rcpt, err := s.receiptService.GetSaleReceiptByOrderID(ctx, orderID)
	if err != nil {
		return nil, fmt.Errorf("failed to load fiscal receipt for order %s: %w", orderID, err)
	}

	header, err := s.accountingRepo.GetMerchantHeader(ctx, merchantID)
	if err != nil {
		return nil, fmt.Errorf("failed to load merchant header: %w", err)
	}

	orderNum := ""
	if order.OrderNum != nil {
		orderNum = *order.OrderNum
	}

	customer := invoiceCustomerFromOrder(order, customerID, customerName)
	vatLines := computeInvoiceVATBreakdown(order, s.deliveryFeesVATRateForInvoice(ctx, order), int64(rcpt.TotalTTC), int64(rcpt.TotalHT))

	pdfBytes, err := buildInvoicePDF(rcpt, header, orderNum, customer, vatLines)
	if err != nil {
		return nil, fmt.Errorf("failed to build invoice PDF: %w", err)
	}

	// Estimation post-base64 (~33% d'inflation) pour respecter la limite Brevo de 4 Mo.
	if (len(pdfBytes)*4)/3 > maxBrevoAttachmentBytes {
		return nil, models.ErrInvoiceAttachmentTooLarge
	}

	return &orderInvoice{
		PDF:           pdfBytes,
		FileName:      fmt.Sprintf("facture-%s.pdf", rcpt.ReceiptNumber),
		ReceiptNumber: rcpt.ReceiptNumber,
		MerchantName:  header.MerchantName,
		OrderNum:      orderNum,
	}, nil
}

// invoiceCustomerFromOrder construit l'identité du client de la facture : le nom
// vient de la fiche que l'on vient de lier, la raison sociale et l'adresse de la
// fiche portée par la commande — uniquement s'il s'agit du même client, pour ne
// jamais imprimer l'adresse d'un autre.
func invoiceCustomerFromOrder(order *models.Order, customerID, customerName string) invoiceCustomer {
	customer := invoiceCustomer{Name: customerName}

	orderCustomer := order.Customer
	if orderCustomer == nil || orderCustomer.CustomerID == nil || *orderCustomer.CustomerID != customerID {
		return customer
	}

	if orderCustomer.CustomerBusinessName != nil {
		customer.BusinessName = *orderCustomer.CustomerBusinessName
	}
	addressParts := make([]string, 0, 2)
	for _, part := range []*string{orderCustomer.CustomerAddress, orderCustomer.CustomerAdditionalAddress} {
		if part != nil && strings.TrimSpace(*part) != "" {
			addressParts = append(addressParts, strings.TrimSpace(*part))
		}
	}
	customer.Address = strings.Join(addressParts, ", ")
	return customer
}

// deliveryFeesVATRateForInvoice ne charge le taux des frais de livraison que si la
// commande en porte. Un échec n'empêche pas l'envoi : la facture part simplement
// sans le détail de TVA par taux (cf. computeInvoiceVATBreakdown).
func (s *OrdersLifeCycleService) deliveryFeesVATRateForInvoice(ctx context.Context, order *models.Order) *float64 {
	if order.DeliveryFees == nil || *order.DeliveryFees <= 0 {
		return nil
	}
	rate, found, err := s.ordersLifeCycleRepo.GetDeliveryFeesVATRate(ctx, order.OrderID)
	if err != nil {
		logger.FromContext(ctx).Warn("invoice: delivery fees VAT rate unavailable, VAT breakdown omitted",
			zap.String("order_id", order.OrderID), zap.Error(err))
		return nil
	}
	if !found {
		return nil
	}
	return &rate
}

func (s *OrdersLifeCycleService) ComputeEstimatedReady(ctx context.Context, id string) (string, error) {
	// On utilise 3 produits comme base pour l'estimation, mais cette logique peut être ajustée selon les besoins réels
	return s.ordersLifeCycleRepo.ComputeEstimatedReady(ctx, id, 3)
}
