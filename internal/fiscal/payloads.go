package fiscal

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/models"
	"welloresto-api/internal/orderfees"
)

// Charges utiles v2, une par chaîne. Elles contiennent les données que le
// BOI-TVA-DECLA-30-10-30 §50 exige d'inaltérer, dans la représentation que la
// base restitue : identifiants numériques en entiers, horodatages FormatTime,
// jsonb passés par Canonical. Les colonnes qui changent légitimement après le
// scellement en sont exclues (voir le brief du lot A, phase 3) :
//   - orders : state, brand_status et les colonnes de service (mises à jour
//     par les plateformes après la clôture) ;
//   - orderitems : reward_id (récompense « produit offert » de la ligne) ;
//   - payments : enabled (état dérivé), cash_register_id (rattaché au registre
//     à sa fermeture), collected_by (livreur ayant encaissé en main propre,
//     renseigné à la livraison), fee, net_amount, status_check (écrits par
//     Stripe) ;
//   - cash_registers : enclosed, closed_by, closure_comment et les relevés
//     cash_registers_custom_items (saisis après la fermeture).

// PaymentPayload scelle un paiement à son insertion.
type PaymentPayload struct {
	MerchantID    string  `json:"merchant_id"`
	OrderID       int64   `json:"order_id"`
	Amount        int64   `json:"amount"`
	MOP           string  `json:"mop"`
	OperationType string  `json:"operation_type"`
	PaymentDate   string  `json:"payment_date"`
	UserID        string  `json:"user_id"`
	Comment       *string `json:"comment"`
	// CustomerID : client débité par un paiement sur son compte (mop
	// ACCOUNT). Absent de la charge des autres paiements, dont l'empreinte
	// reste ainsi celle d'avant le compte client.
	CustomerID *int64 `json:"customer_id,omitempty"`
}

// NewPaymentPayload : customerID ne sert qu'aux paiements sur le compte client
// (nil sinon).
func NewPaymentPayload(merchantID, orderID string, amount int, mop, operationType string, paymentDate time.Time, userID string, comment *string, customerID *int64) (PaymentPayload, error) {
	oid, err := parseID("order_id", orderID)
	if err != nil {
		return PaymentPayload{}, err
	}
	return PaymentPayload{
		MerchantID: merchantID, OrderID: oid, Amount: int64(amount), MOP: mop,
		OperationType: operationType, PaymentDate: FormatTime(paymentDate), UserID: userID, Comment: comment,
		CustomerID: customerID,
	}, nil
}

// AccountOperationPayload scelle un mouvement de compte client à son
// insertion (chaîne customer_account_operations). Comme pour un paiement,
// l'identifiant (attribué par la base à l'insertion) n'en fait pas partie.
type AccountOperationPayload struct {
	MerchantID     string  `json:"merchant_id"`
	CustomerID     int64   `json:"customer_id"`
	OperationType  string  `json:"operation_type"`
	Amount         int64   `json:"amount"`
	MOP            *string `json:"mop"`
	Comment        *string `json:"comment"`
	UserID         string  `json:"user_id"`
	CashRegisterID *string `json:"cash_register_id"`
	OperationDate  string  `json:"operation_date"`
}

// ReceiptPayload scelle un ticket ou un avoir, détail compris.
type ReceiptPayload struct {
	MerchantID    string          `json:"merchant_id"`
	ReceiptNumber string          `json:"receipt_number"`
	OrderID       int64           `json:"order_id"`
	CreatedAt     string          `json:"created_at"`
	TotalTTC      int64           `json:"total_ttc"`
	TotalHT       int64           `json:"total_ht"`
	TaxDetails    json.RawMessage `json:"tax_details"`
	Items         json.RawMessage `json:"items"`
	Payments      json.RawMessage `json:"payments"`
}

func NewReceiptPayload(merchantID, receiptNumber, orderID string, createdAt time.Time, totalTTC, totalHT int, taxDetails, items, payments []byte) (ReceiptPayload, error) {
	oid, err := parseID("order_id", orderID)
	if err != nil {
		return ReceiptPayload{}, err
	}
	p := ReceiptPayload{
		MerchantID: merchantID, ReceiptNumber: receiptNumber, OrderID: oid,
		CreatedAt: FormatTime(createdAt), TotalTTC: int64(totalTTC), TotalHT: int64(totalHT),
	}
	if p.TaxDetails, err = Canonical(taxDetails); err != nil {
		return ReceiptPayload{}, err
	}
	if p.Items, err = Canonical(items); err != nil {
		return ReceiptPayload{}, err
	}
	if p.Payments, err = Canonical(payments); err != nil {
		return ReceiptPayload{}, err
	}
	return p, nil
}

// AuditLogPayload scelle une entrée du journal d'audit, état avant compris.
type AuditLogPayload struct {
	ID           string          `json:"id"`
	MerchantID   string          `json:"merchant_id"`
	UserID       string          `json:"user_id"`
	Action       string          `json:"action"`
	ResourceType string          `json:"resource_type"`
	ResourceID   string          `json:"resource_id"`
	CreatedAt    string          `json:"created_at"`
	OldValues    json.RawMessage `json:"old_values"`
	NewValues    json.RawMessage `json:"new_values"`
}

func NewAuditLogPayload(id, merchantID, userID, action, resourceType, resourceID string, createdAt time.Time, oldValues, newValues []byte) (AuditLogPayload, error) {
	p := AuditLogPayload{
		ID: id, MerchantID: merchantID, UserID: userID, Action: action,
		ResourceType: resourceType, ResourceID: resourceID, CreatedAt: FormatTime(createdAt),
	}
	var err error
	if p.OldValues, err = Canonical(oldValues); err != nil {
		return AuditLogPayload{}, err
	}
	if p.NewValues, err = Canonical(newValues); err != nil {
		return AuditLogPayload{}, err
	}
	return p, nil
}

// OrderLinePayload est une ligne de commande à sa clôture.
type OrderLinePayload struct {
	OrderItemID int64    `json:"order_item_id"`
	ProductID   int64    `json:"product_id"`
	Quantity    int64    `json:"quantity"`
	BasePrice   *int64   `json:"base_price"`
	Price       int64    `json:"price"`
	TVARate     *float64 `json:"tva_rate"`
	DiscountID  *int64   `json:"discount_id"`
}

// OrderClosurePayload scelle une commande à sa clôture (vente, annulation ou
// refus).
type OrderClosurePayload struct {
	MerchantID         string             `json:"merchant_id"`
	OrderID            int64              `json:"order_id"`
	OrderType          *string            `json:"order_type"`
	Price              int64              `json:"price"`
	HT                 int64              `json:"ht"`
	TVA                int64              `json:"tva"`
	DeliveryFees       int64              `json:"delivery_fees"`
	CartDiscountAmount int64              `json:"cart_discount_amount"`
	DeliveredOn        string             `json:"delivered_on"`
	Lines              []OrderLinePayload `json:"lines"`
	// Fees : frais autres que la livraison (order_fees, lot C1 de
	// docs/lignes-de-frais.md), triés par id ; la livraison reste dans
	// DeliveryFees. Absent du JSON sans tel frais : l'empreinte d'une commande
	// sans frais, donc de toute commande d'avant le lot, est inchangée à
	// l'octet près (HashVersion n'est pas incrémenté).
	Fees []OrderFeePayload `json:"fees,omitempty"`
}

// OrderFeePayload est une ligne de frais scellée avec sa commande. TVARate
// est le taux figé sur la ligne, jamais celui de la catégorie : l'empreinte
// ne doit pas dépendre d'un taux modifiable.
type OrderFeePayload struct {
	ID      int64    `json:"id"`
	Type    string   `json:"type"`
	Label   string   `json:"label"`
	Amount  int64    `json:"amount"`
	TVARate *float64 `json:"tva_rate"`
}

// loadOrderFeePayloads lit, en une requête, les frais hors livraison des
// commandes retenues par where (alias o = orders), par commande. Rien sans
// la table order_fees (migration 238) : comportement d'avant le lot.
func loadOrderFeePayloads(ctx context.Context, db *dbx.DB, where string, args ...interface{}) (map[int64][]OrderFeePayload, error) {
	if !orderfees.Available(ctx, db) {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `
		SELECT f.order_id, f.id, f.fee_type, f.label, f.amount, f.tva_rate
		FROM order_fees f
		INNER JOIN orders o ON o.order_id = f.order_id
		WHERE `+where+` AND `+models.OtherOrderFeesSQL("f")+`
		ORDER BY f.order_id, f.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("fiscal: load order fees: %w", err)
	}
	defer rows.Close()
	out := map[int64][]OrderFeePayload{}
	for rows.Next() {
		var orderID int64
		var f OrderFeePayload
		var rate sql.NullFloat64
		if err := rows.Scan(&orderID, &f.ID, &f.Type, &f.Label, &f.Amount, &rate); err != nil {
			return nil, fmt.Errorf("fiscal: scan order fee: %w", err)
		}
		if rate.Valid {
			f.TVARate = &rate.Float64
		}
		out[orderID] = append(out[orderID], f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("fiscal: load order fees: %w", err)
	}
	return out, nil
}

// LoadOrderClosure lit l'en-tête et les lignes d'une commande. deliveredOn est
// sa date de clôture. Même charge utile que le chargement groupé des clôtures
// journalières (loadDayOrderClosures), dont l'empreinte de chaque commande
// est tirée.
func LoadOrderClosure(ctx context.Context, db *dbx.DB, orderID string, deliveredOn time.Time) (OrderClosurePayload, error) {
	p, err := loadOrderClosure(ctx, db, orderID)
	if err != nil {
		return OrderClosurePayload{}, err
	}
	p.DeliveredOn = FormatTime(deliveredOn)
	return p, nil
}

// loadOrderClosure lit en-tête et lignes en une seule requête (un seul aller-
// retour : la clôture est sur le chemin de chaque encaissement final).
func loadOrderClosure(ctx context.Context, db *dbx.DB, orderID string) (OrderClosurePayload, error) {
	query := `
		SELECT o.merchant_id, o.order_id, o.order_type, o.price, o.ht, o.tva, o.delivery_fees, o.cart_discount_amount,
		       oi.order_item_id, oi.product_id, oi.quantity, oi.base_price, oi.price, oi.tva_rate, oi.discount_id
		FROM orders o
		LEFT JOIN orderitems oi ON oi.order_id = o.order_id
		WHERE o.order_id = ?
		ORDER BY oi.order_item_id`
	rows, err := db.QueryContext(ctx, query, orderID)
	if err != nil {
		return OrderClosurePayload{}, fmt.Errorf("fiscal: load order %s: %w", orderID, err)
	}
	defer rows.Close()

	p := OrderClosurePayload{Lines: []OrderLinePayload{}}
	found := false
	for rows.Next() {
		var (
			orderType                              sql.NullString
			itemID, productID, quantity, linePrice sql.NullInt64
			basePrice, discountID                  sql.NullInt64
			tvaRate                                sql.NullFloat64
		)
		if err := rows.Scan(&p.MerchantID, &p.OrderID, &orderType, &p.Price, &p.HT, &p.TVA, &p.DeliveryFees, &p.CartDiscountAmount,
			&itemID, &productID, &quantity, &basePrice, &linePrice, &tvaRate, &discountID); err != nil {
			return OrderClosurePayload{}, fmt.Errorf("fiscal: scan order %s: %w", orderID, err)
		}
		found = true
		p.OrderType = nil
		if orderType.Valid {
			p.OrderType = &orderType.String
		}
		if !itemID.Valid {
			continue // commande sans ligne
		}
		l := OrderLinePayload{OrderItemID: itemID.Int64, ProductID: productID.Int64, Quantity: quantity.Int64, Price: linePrice.Int64}
		if basePrice.Valid {
			l.BasePrice = &basePrice.Int64
		}
		if tvaRate.Valid {
			l.TVARate = &tvaRate.Float64
		}
		if discountID.Valid {
			l.DiscountID = &discountID.Int64
		}
		p.Lines = append(p.Lines, l)
	}
	if err := rows.Err(); err != nil {
		return OrderClosurePayload{}, fmt.Errorf("fiscal: load order %s: %w", orderID, err)
	}
	rows.Close() // libère la connexion (transaction) avant la requête des frais
	if !found {
		return OrderClosurePayload{}, fmt.Errorf("fiscal: load order %s: %w", orderID, sql.ErrNoRows)
	}
	fees, err := loadOrderFeePayloads(ctx, db, "o.order_id = ?", orderID)
	if err != nil {
		return OrderClosurePayload{}, err
	}
	p.Fees = fees[p.OrderID]
	return p, nil
}

// CashRegisterItemPayload est une ligne du Z (moyen de paiement, montant).
type CashRegisterItemPayload struct {
	MOP    string `json:"mop"`
	Amount int64  `json:"amount"`
}

// CashRegisterClosurePayload scelle la fermeture d'un registre de caisse.
type CashRegisterClosurePayload struct {
	CashRegisterID int64                     `json:"cash_register_id"`
	MerchantID     string                    `json:"merchant_id"`
	StartDate      string                    `json:"start_date"`
	EndDate        string                    `json:"end_date"`
	CashFund       int64                     `json:"cash_fund"`
	FinalCashFund  int64                     `json:"final_cash_fund"`
	Items          []CashRegisterItemPayload `json:"items"`
}

// LoadCashRegisterClosure lit un registre et les lignes de son Z (déjà
// insérées dans la transaction). endDate et finalCashFund sont les valeurs que
// l'appelant s'apprête à écrire avec l'empreinte.
func LoadCashRegisterClosure(ctx context.Context, db *dbx.DB, cashRegisterID string, endDate time.Time, finalCashFund int) (CashRegisterClosurePayload, error) {
	p := CashRegisterClosurePayload{EndDate: FormatTime(endDate), FinalCashFund: int64(finalCashFund), Items: []CashRegisterItemPayload{}}
	var startDate time.Time
	if err := db.QueryRowContext(ctx, `
		SELECT cash_register_id, merchant_id, start_date, cash_fund
		FROM cash_registers WHERE cash_register_id = ?`, cashRegisterID).
		Scan(&p.CashRegisterID, &p.MerchantID, &startDate, &p.CashFund); err != nil {
		return CashRegisterClosurePayload{}, fmt.Errorf("fiscal: load cash register %s: %w", cashRegisterID, err)
	}
	p.StartDate = FormatTime(startDate)

	rows, err := db.QueryContext(ctx, `
		SELECT mop, amount FROM cash_registers_items
		WHERE cash_register_id = ? ORDER BY mop, amount`, cashRegisterID)
	if err != nil {
		return CashRegisterClosurePayload{}, fmt.Errorf("fiscal: load cash register items %s: %w", cashRegisterID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var it CashRegisterItemPayload
		if err := rows.Scan(&it.MOP, &it.Amount); err != nil {
			return CashRegisterClosurePayload{}, fmt.Errorf("fiscal: scan cash register item %s: %w", cashRegisterID, err)
		}
		p.Items = append(p.Items, it)
	}
	return p, rows.Err()
}

func parseID(field, s string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("fiscal: invalid %s %q: %w", field, s, err)
	}
	return id, nil
}
