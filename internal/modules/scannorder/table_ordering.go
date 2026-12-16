package scannorder

// Commande à table (docs/commande-a-table.md) : un QR de table crée ou
// complète la note de la table. Pas de Stripe, pas d'identité demandée ;
// refusée caisse fermée ou hors horaires.

import (
	"context"
	"errors"
	"strings"
	"time"

	"welloresto-api/internal/helpers"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/order_life_cycle"

	"go.uber.org/zap"
)

// StatusTableUnavailable : QR de table révoqué, table retirée du plan ou note
// du QR de caisse close.
const StatusTableUnavailable = order_life_cycle.StatusTableUnavailable

// tableOrderApproval : création d'une note par un QR imprimé « à accepter »
// quand l'établissement l'a choisi ; tout le reste est accepté d'office.
func tableOrderApproval(m *models.MerchantRow) string {
	if m != nil && m.QRPrinted && !m.TablePrintedAutoAccept {
		return "PENDING_APPROVAL"
	}
	return "ACCEPTED"
}

func (s *Service) createTableOrderSNO(ctx context.Context, req *models.PricingRequest) (models.CreateOrderResult, error) {
	log := logger.FromContext(ctx)
	merchant := req.Merchant

	if tableUnavailable(merchant) {
		return models.CreateOrderResult{Status: StatusTableUnavailable}, nil
	}
	// Carte masquée : rien ne se commande, même à table.
	if !merchant.StorefrontEnabled {
		return models.CreateOrderResult{Status: StatusStorefrontDisabled}, nil
	}
	if req.Order == nil || len(req.Order.Products) == 0 {
		return models.CreateOrderResult{Status: "error_cart_empty"}, nil
	}
	if s.orderLifeCycleSvc == nil {
		return models.CreateOrderResult{Status: "error_003"}, errors.New("order lifecycle service missing")
	}

	// Sur place, toujours : le mode envoyé par le front n'est pas lu.
	order := req.Order
	order.OrderType = models.OrderTypeIn
	order.EstimatedReady = ""
	order.IsScheduled = false

	// Caisse fermée ou hors horaires : cuisine fermée, on demande au serveur.
	now := time.Now().In(helpers.MerchantLocation(ctx, merchant.Timezone))
	req.DayOfWeek = helpers.ISOWeekday(now)
	req.Time = now.Format("2006-01-02 15:04:05")
	status, err := s.repo.GetMerchantStatus(ctx, req.MerchantID, req.DayOfWeek, req.Time)
	if err != nil {
		log.Error("GetMerchantStatus", zap.Error(err))
		return models.CreateOrderResult{Status: "error_002"}, err
	}
	if !status.IsOpen {
		return models.CreateOrderResult{Status: "pos_closed"}, nil
	}

	pricingResp, err := s.GetPricingSNO(ctx, req)
	if err != nil {
		log.Error("GetPricingSNO (table)", zap.Error(err))
		return models.CreateOrderResult{Status: "error_003"}, err
	}
	if pricingResp.Status != "success" {
		return models.CreateOrderResult{Status: pricingResp.Status}, nil
	}
	if len(pricingResp.UnavailableProduct) > 0 {
		names := make([]string, 0, len(pricingResp.UnavailableProduct))
		for _, p := range pricingResp.UnavailableProduct {
			names = append(names, p.Name)
		}
		return models.CreateOrderResult{Status: "unavailable_products", Message: strings.Join(names, ", ")}, nil
	}

	orderReq := pricingResp.OrderRequest
	order = orderReq.Order
	scannorderOwner := "SCANNORDER"
	order.CreatedBy = &scannorderOwner
	order.IsSNO = true
	order.Payments = []models.PaymentPayload{}
	order.CashRegisterId = &scannorderOwner
	order.OnlinePayment = false
	order.MerchantApproval = tableOrderApproval(merchant)
	order.BrandStatus = "PENDING"

	delay := s.orderLifeCycleSvc.SnoCourseDelayMinutes(ctx, merchant.MerchantID)
	result, appended, err := s.orderLifeCycleSvc.CreateOrAppendTableOrder(ctx, order_life_cycle.TableOrderInput{
		Request: &models.RequestObject{
			MerchantID:         merchant.MerchantID,
			Order:              *order,
			UpsellSuggestionID: req.UpsellSuggestionID,
		},
		LocationID:         *merchant.LocationID,
		OrderID:            merchant.QROrderID,
		CourseDelayMinutes: delay,
	})
	if err != nil {
		if errors.Is(err, models.ErrRewardUnavailable) {
			return models.CreateOrderResult{Status: StatusRewardUnavailable}, nil
		}
		return models.CreateOrderResult{Status: "error_003"}, err
	}
	if result == nil {
		return models.CreateOrderResult{Status: "error_003"}, errors.New("table order: empty result")
	}
	if result.Status != "success" && result.Status != "1" {
		return *result, nil
	}
	result.Appended = appended

	s.recordOrderAttribution(ctx, req, merchant.MerchantID, result.OrderID)

	// QR de caisse affiché avant l'ouverture de la note : il s'y attache,
	// pour la suivre (changement de table) et disparaître avec elle.
	if !merchant.QRPrinted && merchant.QROrderID == nil {
		if err := s.repo.AttachQRToOrder(ctx, req.QRCode, result.OrderID); err != nil {
			log.Warn("attach table QR to note failed", zap.String("order_id", result.OrderID), zap.Error(err))
		}
	}
	return *result, nil
}

