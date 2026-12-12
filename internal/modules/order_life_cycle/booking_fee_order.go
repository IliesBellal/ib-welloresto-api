package order_life_cycle

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/diagnostics"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/models"
	"welloresto-api/internal/utils/dbutils"
)

// Commande de frais d'une réservation (docs/reservation-empreinte.md §8) : un
// prélèvement réussi sur une empreinte bancaire devient une commande close,
// sans article, portant une ligne de frais no_show (lot C1) et un paiement
// Stripe de moyen models.BookingFeeMOP (sa propre ligne au Z). Elle suit le chemin des autres commandes (création, paiement scellé,
// clôture avec ticket) mais ni stock, ni fidélité, ni production, ni
// notification de commande. Jamais rouverte (fiscal.ReopenOrder).

// BookingFeeOrderInput : ce que le module d'empreinte connaît du prélèvement.
type BookingFeeOrderInput struct {
	MerchantID      string
	CustomerID      *string // client de la réservation
	BookingID       string
	FeeLabel        string // « Frais de non-présentation » / « Frais d'annulation tardive »
	AmountCents     int64
	PaymentIntentID string
	ActorUserID     string // auteur du prélèvement, ou models.StripeWebhookUserID
	CustomerEmail   *string
}

// ErrNoShowVATMissing : catégorie de TVA -2 absente ou désactivée. Aucun taux
// par défaut : la commande n'est pas créée et l'équipe est alertée.
var ErrNoShowVATMissing = errors.New("booking fee order: catégorie de TVA des frais de non-présentation absente ou désactivée")

// CreateBookingFeeOrder crée la commande de frais d'un prélèvement, ou renvoie
// celle qui existe déjà pour ce PaymentIntent (réponse et webhook peuvent
// arriver tous les deux). created dit si elle vient d'être créée.
func (s *OrdersLifeCycleService) CreateBookingFeeOrder(ctx context.Context, in BookingFeeOrderInput) (orderID string, created bool, err error) {
	if err := validateBookingFeeOrderInput(in); err != nil {
		return "", false, err
	}
	err = dbutils.RunInTxLocked(ctx, s.db, "booking-fee-order:"+in.PaymentIntentID, func(txCtx context.Context) error {
		existing, err := s.ordersLifeCycleRepo.bookingFeeOrderByIntent(txCtx, in.PaymentIntentID)
		if err != nil {
			return err
		}
		if existing != "" {
			orderID = existing
			return nil
		}
		rate, err := s.ordersLifeCycleRepo.noShowVATRate(txCtx)
		if err != nil {
			if errors.Is(err, ErrNoShowVATMissing) {
				diagnostics.Record(ctx, diagnostics.Event{
					Kind:        "no_show_vat_category_missing",
					Severity:    diagnostics.SeverityError,
					MerchantID:  in.MerchantID,
					SubjectType: "booking",
					SubjectID:   in.BookingID,
					Data:        map[string]any{"payment_intent_id": in.PaymentIntentID},
				})
			}
			return err
		}
		if orderID, err = s.insertBookingFeeOrder(txCtx, in, rate); err != nil {
			return err
		}
		created = true
		return s.closeFeeOnlyOrder(txCtx, in.MerchantID, orderID)
	})
	if err != nil {
		return "", false, err
	}
	return orderID, created, nil
}

func validateBookingFeeOrderInput(in BookingFeeOrderInput) error {
	switch {
	case strings.TrimSpace(in.MerchantID) == "":
		return fmt.Errorf("booking fee order: établissement manquant")
	case strings.TrimSpace(in.PaymentIntentID) == "":
		return fmt.Errorf("booking fee order: PaymentIntent manquant")
	case in.AmountCents <= 0:
		return fmt.Errorf("booking fee order: montant %d", in.AmountCents)
	case strings.TrimSpace(in.FeeLabel) == "":
		return fmt.Errorf("booking fee order: libellé vide")
	}
	return nil
}

// insertBookingFeeOrder : commande, ligne de frais et paiement, dans la
// transaction de l'appelant.
func (s *OrdersLifeCycleService) insertBookingFeeOrder(ctx context.Context, in BookingFeeOrderInput, rate float64) (string, error) {
	ht, tva := bookingFeeHTVA(in.AmountCents, rate)
	createdBy := models.ReservationCashRegisterID
	register := models.ReservationCashRegisterID
	req := &models.RequestObject{
		MerchantID: in.MerchantID,
		Order: models.OrderRequest{
			Brand:          models.BrandWelloResto,
			OrderType:      orderTypeIn,
			CreatedBy:      &createdBy,
			CashRegisterId: &register,
			TTC:            int(in.AmountCents),
			HT:             int(ht),
			TVA:            int(tva),
		},
	}
	result, err := s.ordersLifeCycleRepo.CreateOrder(ctx, req)
	if err != nil {
		return "", fmt.Errorf("booking fee order: création: %w", err)
	}
	if result == nil || result.OrderID == "" {
		return "", fmt.Errorf("booking fee order: création sans commande")
	}
	orderID := result.OrderID

	if in.CustomerID != nil && strings.TrimSpace(*in.CustomerID) != "" {
		if err := s.ordersLifeCycleRepo.LinkCustomerToOrder(ctx, orderID, *in.CustomerID, in.MerchantID); err != nil {
			return "", err
		}
	}

	tvaID := models.TVACategoryNoShowID
	if _, err := s.ordersLifeCycleRepo.InsertOrderFee(ctx, orderID, in.MerchantID, models.OrderFee{
		Type:    models.OrderFeeTypeNoShow,
		Label:   in.FeeLabel,
		Amount:  in.AmountCents,
		TVAID:   &tvaID,
		TVARate: &rate,
	}); err != nil {
		return "", fmt.Errorf("booking fee order: ligne de frais: %w", err)
	}

	pi := in.PaymentIntentID
	if _, err := s.ordersLifeCycleRepo.addPaymentAndReturnID(ctx, models.Payment{
		OrderID:         orderID,
		MerchantID:      in.MerchantID,
		UserID:          in.ActorUserID,
		CashRegisterID:  models.ReservationCashRegisterID,
		MOP:             models.BookingFeeMOP,
		Amount:          int(in.AmountCents),
		OperationType:   models.OperationTypeSale,
		PaymentIntentID: &pi,
		CustomerEmail:   in.CustomerEmail,
	}); err != nil {
		return "", fmt.Errorf("booking fee order: paiement: %w", err)
	}
	// Prélèvement hors session déjà réussi (capture automatique) : sans ce
	// statut, le cron CapturePayments (tasks/payments.go) tenterait de le
	// capturer 12 h plus tard. Le webhook payment_intent.succeeded écrit le
	// même statut.
	if err := s.ordersLifeCycleRepo.markIntentCaptured(ctx, pi); err != nil {
		return "", fmt.Errorf("booking fee order: statut du paiement: %w", err)
	}
	return orderID, nil
}

// closeFeeOnlyOrder : les deux seules étapes de DeliverOrder utiles à une
// commande de frais (clôture locale et ticket fiscal), dans la transaction de
// l'appelant. Ni stock, ni réservation, ni plateforme.
func (s *OrdersLifeCycleService) closeFeeOnlyOrder(ctx context.Context, merchantID, orderID string) error {
	if _, err := s.ordersLifeCycleRepo.SetDeliveredLocal(ctx, orderID); err != nil {
		return fmt.Errorf("booking fee order: clôture: %w", err)
	}
	if err := s.HandlerFiscalReceiptGeneration(ctx, merchantID, orderID); err != nil {
		return fmt.Errorf("booking fee order: ticket: %w", err)
	}
	return nil
}

// bookingFeeHTVA : HT arrondi au centime le plus proche, TVA = TTC − HT.
func bookingFeeHTVA(amount int64, rate float64) (ht, tva int64) {
	ht = int64(helpers.RoundToNearestInt(float64(amount) / (1 + rate/100)))
	return ht, amount - ht
}

// RefundBookingFeeOrder émet l'avoir d'un remboursement (ou d'un litige perdu)
// d'une commande de frais : paiement négatif models.BookingFeeMOP sur la
// sentinelle RESERVATION, sans PaymentIntent (les webhooks de remboursement ne
// le confondent pas avec la vente), puis ticket d'avoir. Dans la transaction de l'appelant, qui
// garantit qu'un même remboursement Stripe n'est enregistré qu'une fois (le
// module d'empreinte tient le cumul remboursé sous verrou).
func (s *OrdersLifeCycleService) RefundBookingFeeOrder(ctx context.Context, merchantID, orderID string, amountCents int64, stripeRefundRef, userID string) error {
	if amountCents <= 0 {
		return fmt.Errorf("booking fee refund: montant %d", amountCents)
	}
	return dbutils.RunInTx(ctx, s.db, func(txCtx context.Context) error {
		original, err := s.receiptService.GetSaleReceiptByOrderID(txCtx, orderID)
		if err != nil {
			return models.ErrReceiptNotFound
		}
		if int64(original.TotalTTC) < amountCents {
			return models.ErrRefoundMustBeLowerThanOriginalReceipt
		}
		comment := fmt.Sprintf("Remboursement Stripe %s. Réf facture: %s", strings.TrimSpace(stripeRefundRef), original.ReceiptNumber)
		if _, err := s.ordersLifeCycleRepo.addPaymentAndReturnID(txCtx, models.Payment{
			OrderID:        orderID,
			MerchantID:     merchantID,
			UserID:         userID,
			CashRegisterID: models.ReservationCashRegisterID,
			MOP:            models.BookingFeeMOP,
			Amount:         -int(amountCents),
			OperationType:  models.OperationTypeRefund,
			Comment:        &comment,
		}); err != nil {
			return fmt.Errorf("booking fee refund: paiement: %w", err)
		}
		if err := s.receiptService.GenerateRefundReceipt(txCtx, merchantID, orderID, original, -int(amountCents), models.BookingFeeMOP); err != nil {
			return fmt.Errorf("booking fee refund: avoir: %w", err)
		}
		return nil
	})
}

// bookingFeeOrderByIntent : commande dont un paiement de vente actif porte ce
// PaymentIntent ("" sinon).
func (r *OrdersLifeCycleRepository) bookingFeeOrderByIntent(ctx context.Context, paymentIntentID string) (string, error) {
	var orderID sql.NullString
	err := dbx.GetDB(ctx, r.database).QueryRowContext(ctx, `
		SELECT CAST(p.order_id AS TEXT)
		FROM stripe_payments sp
		INNER JOIN payments p ON p.payment_id = sp.payment_id
		WHERE sp.payment_intent_id = ? AND p.enabled = TRUE AND p.operation_type = ?
		ORDER BY p.payment_id
		LIMIT 1`, paymentIntentID, models.OperationTypeSale).Scan(&orderID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("booking fee order: recherche du paiement %s: %w", paymentIntentID, err)
	}
	return orderID.String, nil
}

func (r *OrdersLifeCycleRepository) markIntentCaptured(ctx context.Context, paymentIntentID string) error {
	_, err := dbx.GetDB(ctx, r.database).ExecContext(ctx,
		`UPDATE stripe_payments SET payment_intent_status = 'CAPTURED' WHERE payment_intent_id = ?`, paymentIntentID)
	return err
}

// noShowVATRate : taux de la catégorie -2, active.
func (r *OrdersLifeCycleRepository) noShowVATRate(ctx context.Context) (float64, error) {
	var rate float64
	err := dbx.GetDB(ctx, r.database).QueryRowContext(ctx, `
		SELECT tva_rate FROM tva_categories WHERE tva_id = ? AND enabled = TRUE`,
		models.TVACategoryNoShowID).Scan(&rate)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoShowVATMissing
	}
	if err != nil {
		return 0, fmt.Errorf("booking fee order: taux de TVA: %w", err)
	}
	return rate, nil
}

// BookingFeeReceipt : ticket PDF d'une commande de frais, joint à l'e-mail
// envoyé au client après le prélèvement (docs/reservation-empreinte.md §8.4).
type BookingFeeReceipt struct {
	PDF           []byte
	FileName      string
	ReceiptNumber string
	MerchantName  string
}

// BookingFeeReceiptPDF construit le ticket PDF d'une commande de frais close,
// comme la facture envoyée depuis la caisse (orderInvoicePDF), sans contexte
// HTTP.
func (s *OrdersLifeCycleService) BookingFeeReceiptPDF(ctx context.Context, merchantID, orderID, customerID, customerName string) (*BookingFeeReceipt, error) {
	orders, err := s.ordersService.ComputeGetOrder(ctx, merchantID, orderID)
	if err != nil {
		return nil, err
	}
	if orders == nil || len(orders.Orders) == 0 {
		return nil, models.ErrNotFound
	}
	order := orders.Orders[0]
	inv, err := s.orderInvoicePDF(ctx, merchantID, orderID, &order, customerID, customerName)
	if err != nil {
		return nil, err
	}
	return &BookingFeeReceipt{PDF: inv.PDF, FileName: inv.FileName, ReceiptNumber: inv.ReceiptNumber, MerchantName: inv.MerchantName}, nil
}

// JournalBookingFeeReceipt inscrit l'envoi du ticket dans le journal des
// factures (outbound_messages, domaine order_invoice) : la tâche des factures
// en ligne n'envoie pas une seconde facture pour cette commande.
func (s *OrdersLifeCycleService) JournalBookingFeeReceipt(ctx context.Context, orderID, to, messageID string) error {
	return s.journalOrderInvoice(ctx, orderID, to, messageID)
}
