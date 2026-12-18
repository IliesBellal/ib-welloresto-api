package order_life_cycle

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"welloresto-api/internal/customeraccount"
	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/diagnostics"
	"welloresto-api/internal/fiscal"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/customers"
	"welloresto-api/internal/modules/deliverytime"
	"welloresto-api/internal/modules/deliveryzone"
	"welloresto-api/internal/modules/distributiontime"
	"welloresto-api/internal/userids"
	"welloresto-api/internal/utils/dbutils"

	"go.uber.org/zap"
)

type OrdersLifeCycleRepository struct {
	database  *sql.DB
	custoRepo *customers.CustomersRepository
}

type OrderIntegrationInfo struct {
	MerchantID   string
	Brand        string
	BrandOrderID string
}

func NewOrdersLifeCycleRepository(db *sql.DB, custoRepo *customers.CustomersRepository) *OrdersLifeCycleRepository {
	return &OrdersLifeCycleRepository{
		database:  db,
		custoRepo: custoRepo,
	}
}

// LinkCustomerToOrder rattache un client à une commande (écrase le client déjà rattaché s'il y en a un)
func (r *OrdersLifeCycleRepository) LinkCustomerToOrder(ctx context.Context, orderID, customerID, merchantID string) error {
	db := dbx.GetDB(ctx, r.database)

	_, err := db.ExecContext(ctx, `
		UPDATE orders
		SET customer_id = ?
		WHERE order_id = ? AND merchant_id = ?
	`, customerID, orderID, merchantID)
	if err != nil {
		return fmt.Errorf("link customer to order failed: %w", err)
	}

	return nil
}

// ReopenClosedOrder rouvre une commande close (lot C conformité caisse, R1) :
// refusée si elle est scellée par sa clôture journalière ou si l'un de ses
// paiements est dans un registre fermé (fiscal.ReopenOrder). Une commande
// déjà ouverte est un no-op.
func (r *OrdersLifeCycleRepository) ReopenClosedOrder(ctx context.Context, merchantID, orderID, userID string) error {
	log := logger.FromContext(ctx)

	reopened, err := fiscal.ReopenOrder(ctx, r.database, merchantID, orderID)
	if err != nil {
		log.Error(err.Error())
		return err
	}
	if !reopened {
		return nil
	}

	// Une commande réouverte pour correction (prix, produits...) sort du
	// périmètre "comptée" tant qu'elle n'est pas reclôturée : sans ce retrait,
	// une reclôture avec un prix corrigé ne ferait qu'ajouter le nouveau
	// montant sans jamais retirer l'ancien (PROMPT 26 Phase 1 — double
	// comptage confirmé sur staging via audit_logs : 62 réouvertures, 39
	// commandes closes plus d'une fois). La reclôture recrédite proprement
	// via ApplyOrderToCustomerStats. No-op si la commande n'était pas comptée.
	if err := r.custoRepo.ReverseOrderFromCustomerStats(ctx, orderID); err != nil {
		log.Error(err.Error())
		return fmt.Errorf("reverse customer stats on reopen failed: %w", err)
	}
	return nil
}

func (r *OrdersLifeCycleRepository) GetActiveCashRegisterID(ctx context.Context, merchantID, deviceID string) (string, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	var cashRegisterID sql.NullString
	err := db.QueryRowContext(ctx, `
		SELECT cr.cash_register_id
		FROM cash_registers cr
		WHERE cr.device_id = ?
		AND cr.merchant_id = ?
		AND cr.end_date IS NULL
	`, deviceID, merchantID).Scan(&cashRegisterID)

	if err == sql.ErrNoRows {
		err = db.QueryRowContext(ctx, `
			SELECT cr.cash_register_id
			FROM cash_registers cr
			INNER JOIN device_link dl on dl.on_behalf_of = cr.device_id
			WHERE dl.device_id = ?
			AND cr.merchant_id = ?
			AND cr.end_date IS NULL
		`, deviceID, merchantID).Scan(&cashRegisterID)

		if err == sql.ErrNoRows {
			var linkedDevice string
			linkErr := db.QueryRowContext(ctx, `
				SELECT on_behalf_of FROM device_link WHERE device_id = ?
			`, deviceID).Scan(&linkedDevice)

			if linkErr == nil {
				return "", models.ErrLinkedDeviceRegisterClosed
			}
			if linkErr != sql.ErrNoRows {
				log.Error("Error checking device_link: " + linkErr.Error())
				return "", linkErr
			}

			return "", models.ErrNoCashRegisterOpen
		}
	}

	if err != nil {
		log.Error("Error finding cash register: " + err.Error())
		return "", err
	}

	return cashRegisterID.String, nil
}

// Nouvelle version qui retourne l'ID du paiement créé.
//
// Ouvre sa propre transaction (ou rejoint celle de l'appelant) : le verrou
// fiscal de l'établissement n'a d'effet que dans une transaction, et cette
// fonction est appelée de partout, y compris hors transaction (paiements
// saisis à la création de commande) — solution C du lot A conformité caisse.
func (r *OrdersLifeCycleRepository) AddPaymentAndReturnID(ctx context.Context, payment models.Payment) (int64, error) {
	var paymentID int64
	err := dbutils.RunInTx(ctx, r.database, func(txCtx context.Context) error {
		var err error
		paymentID, err = r.addPaymentAndReturnID(txCtx, payment)
		return err
	})
	return paymentID, err
}

func (r *OrdersLifeCycleRepository) addPaymentAndReturnID(ctx context.Context, payment models.Payment) (int64, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	// 1. Vérification du montant (Paiement total déjà effectué ?)
	var totalPrice, alreadyPaid int
	err := db.QueryRowContext(ctx, `
		SELECT o.price, COALESCE(SUM(p.amount),0)
		FROM orders o
		LEFT JOIN payments p ON p.order_id = o.order_id AND p.enabled = TRUE
		WHERE o.order_id = ?
		GROUP BY o.order_id
	`, payment.OrderID).Scan(&totalPrice, &alreadyPaid)

	if err != nil {
		log.Error("Error checking payment status: " + err.Error())
		return 0, fmt.Errorf("failed to check order payment status: %w", err)
	}

	if (alreadyPaid >= totalPrice && payment.OperationType == models.OperationTypeSale) || alreadyPaid+payment.Amount > totalPrice {
		return 0, &models.OrderNotFullyPaidError{
			OrderID:    payment.OrderID,
			PaidAmount: alreadyPaid,
			Price:      totalPrice,
		}
	}

	// 1bis. Paiement sur le compte client (docs/customer-accounts.md) : le
	// client de la commande est débité (recrédité pour un remboursement,
	// montant négatif). Le verrou de son compte est pris avant la chaîne des
	// paiements ; un débit ne doit pas dépasser son solde disponible (avance +
	// plafond d'ardoise).
	var accountCustomer *int64
	if payment.MOP == models.AccountMOP {
		if payment.AttachCustomerID > 0 {
			if err := customeraccount.AttachOrderCustomer(ctx, db, payment.MerchantID, payment.OrderID, payment.AttachCustomerID); err != nil {
				return 0, err
			}
		}
		customerID, err := customeraccount.OrderCustomer(ctx, db, payment.MerchantID, payment.OrderID)
		if err != nil {
			return 0, err
		}
		if err := customeraccount.Lock(ctx, payment.MerchantID, customerID); err != nil {
			return 0, err
		}
		if payment.Amount > 0 {
			if err := customeraccount.CheckDebit(ctx, db, payment.MerchantID, customerID, int64(payment.Amount)); err != nil {
				return 0, err
			}
		}
		accountCustomer = &customerID
	}

	// 2. Chaînage fiscal (lot A conformité caisse) : verrou de l'établissement,
	// puis dernier paiement chaîné. Les paiements sans empreinte (antérieurs à
	// la chaîne) sont ignorés : ils faisaient redémarrer la chaîne à vide.
	if err := fiscal.LockChain(ctx, fiscal.ChainPayments, payment.MerchantID); err != nil {
		return 0, err
	}
	var prevHash sql.NullString
	if err := db.QueryRowContext(ctx, `
		SELECT hash FROM payments
		WHERE merchant_id = ? AND hash IS NOT NULL
		ORDER BY payment_date DESC, payment_id DESC LIMIT 1
	`, payment.MerchantID).Scan(&prevHash); err != nil && err != sql.ErrNoRows {
		return 0, fmt.Errorf("read previous payment hash: %w", err)
	}
	prev := fiscal.PrevOrGenesis(prevHash.String)

	now := fiscal.Now()
	sealed, err := fiscal.NewPaymentPayload(payment.MerchantID, payment.OrderID, payment.Amount, payment.MOP,
		string(payment.OperationType), now, payment.UserID, payment.Comment, accountCustomer)
	if err != nil {
		return 0, err
	}
	newHash, signature, err := fiscal.Seal(fiscal.ChainPayments, prev, sealed)
	if err != nil {
		return 0, err
	}

	// cash_register_id vide -> NULL : un paiement sans caisse (ex. borne Kiosk /
	// Stripe Terminal) ne rattache pas d'identifiant de caisse. Les appelants
	// existants passent toujours une valeur non vide (caisse réelle,
	// ScanNOrderCashRegisterID, ...), donc leur comportement est inchangé.
	cashRegisterID := sql.NullString{String: payment.CashRegisterID, Valid: payment.CashRegisterID != ""}

	// net_amount est initialisé à amount (valeur provisoire, avant réception des
	// frais réels Stripe) pour TOUS les paiements, sans toucher aucun appelant :
	// il est recalculé à amount - fee par le webhook charge.captured qui
	// renseigne déjà payments.fee (voir internal/webhook/stripe, UpdateFees).
	// 3. Insérer le paiement avec son hash
	paymentID, err := db.InsertReturningID(ctx, `
	INSERT INTO payments
	(merchant_id, cash_register_id, order_id, amount, net_amount, mop, comment, payment_date, user_id, status_check, previous_hash, hash, signature, operation_type, hash_version, customer_id)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`, "payment_id", payment.MerchantID, cashRegisterID, payment.OrderID, payment.Amount, payment.Amount, payment.MOP, payment.Comment, now, payment.UserID, payment.StatusCheck, prev, newHash, signature, payment.OperationType, fiscal.HashVersion, accountCustomer)

	if err != nil {
		log.Error("Error inserting payment: " + err.Error())
		return 0, err
	}

	// 4. Ticket restaurant (TR)
	if payment.MOP == models.TicketRestoMOP {
		// On suppose que Code est un champ dans ta struct Payment, à adapter si besoin
		_, err = db.ExecContext(ctx, `
			INSERT INTO restaurant_ticket (merchant_id, payment_id, barcode)
			VALUES (?, ?, ?)
		`, payment.MerchantID, paymentID, payment.Code)
		if err != nil {
			log.Error("Error inserting TR: " + err.Error())
			return 0, err
		}
	} else if payment.MOP == models.StripeMOP || (payment.PaymentIntentID != nil && *payment.PaymentIntentID != "") {
		// La ligne stripe_payments est aussi requise pour les encaissements
		// Stripe Terminal (borne Kiosk), enregistrés en MOP 'KIOSK' (distinct de
		// 'CB' depuis docs/KIOSK_DECISIONS.md, "Distinction MOP borne (KIOSK) vs
		// carte bancaire (CB)") : sans elle, le webhook charge.captured ne peut
		// pas retrouver le paiement pour écrire fee/net_amount, ni le refund le
		// désactiver. Ce branchement est volontairement gardé par
		// PaymentIntentID != "" plutôt que par MOP == 'STRIPE', donc insensible
		// à la valeur exacte du MOP borne.
		//
		// Un paiement Terminal a déjà pré-créé cette ligne (order_id,
		// payment_intent_id, payment_id=NULL) à la création du PaymentIntent —
		// voir stripeclient.TerminalPaymentStore.CreateMapping,
		// docs/KIOSK_DECISIONS.md, "Retrait de Redis du mapping
		// order_id/payment_intent_id". On complète cette même ligne par UPDATE
		// plutôt que d'en insérer une seconde : le Checkout web ne pré-crée
		// jamais de ligne pour son payment_intent_id, donc cet UPDATE affecte
		// toujours 0 lignes pour ce flux et retombe sur l'INSERT existant
		// (comportement strictement inchangé pour Checkout).
		mappingCompleted := false
		if payment.PaymentIntentID != nil && *payment.PaymentIntentID != "" {
			res, updErr := db.ExecContext(ctx,
				`UPDATE stripe_payments SET payment_id = ? WHERE payment_intent_id = ? AND payment_id IS NULL`,
				paymentID, *payment.PaymentIntentID)
			if updErr != nil {
				log.Error("Error completing stripe_payments mapping: " + updErr.Error())
				return 0, updErr
			}
			if n, _ := res.RowsAffected(); n > 0 {
				mappingCompleted = true
			}
		}

		if !mappingCompleted {
			// success_key est NOT NULL sans défaut (MySQL non-strict insérait '') :
			// '' explicite pour la parité Postgres — sans quoi cette insertion
			// échouerait silencieusement (l'erreur était auparavant écrasée par le
			// refresh isPaid plus bas, corrigé ici : on retourne l'erreur
			// immédiatement) et le webhook charge.captured ne retrouverait jamais
			// le paiement.
			query := `INSERT INTO stripe_payments(order_id, payment_id, payment_intent_id, checkout_session_id, customer_email, success_key, stripe_session_date)
					VALUES(?, ?, ?, ?, ?, '', ` + dbx.UTCNow() + `)`
			if _, insErr := db.ExecContext(ctx, query, payment.OrderID, paymentID, payment.PaymentIntentID, payment.CheckoutSessionID, payment.CustomerEmail); insErr != nil {
				log.Error("Error inserting stripe_payments: " + insErr.Error())
				return 0, insErr
			}
		}
	}

	// 5. Mettre à jour orders.isPaid
	// UPDATE multi-table MySQL -> UPDATE ... FROM (cible SET non qualifiée)
	refreshPaid := `
		UPDATE orders o
		INNER JOIN (
			SELECT order_id, SUM(amount) AS paid
			FROM payments
			WHERE enabled = TRUE AND order_id = ?
			GROUP BY order_id
		) p ON p.order_id = o.order_id
		SET o.isPaid = (o.price <= p.paid)
		WHERE o.order_id = ?
	`
	if dbx.ActiveDialect() == dbx.Postgres {
		refreshPaid = `
		UPDATE orders
		SET isPaid = (orders.price <= p.paid)
		FROM (
			SELECT order_id, SUM(amount) AS paid
			FROM payments
			WHERE enabled = TRUE AND order_id = ?
			GROUP BY order_id
		) p
		WHERE p.order_id = orders.order_id AND orders.order_id = ?
	`
	}
	_, err = db.ExecContext(ctx, refreshPaid, payment.OrderID, payment.OrderID)

	return paymentID, err
}

// AddPayment inserts a payment and discards the generated ID (for backward compatibility)
func (r *OrdersLifeCycleRepository) AddPayment(ctx context.Context, payment models.Payment) error {
	_, err := r.AddPaymentAndReturnID(ctx, payment)
	return err
}

func (r *OrdersLifeCycleRepository) GetPaymentsForOrder(ctx context.Context, orderID string) ([]models.Payment, error) {
	db := dbx.GetDB(ctx, r.database)

	q := `
		SELECT order_id, payment_id, mop, amount, payment_date, enabled
		FROM payments
		WHERE order_id = ?
		ORDER BY payment_date ASC
	`

	rows, err := db.QueryContext(ctx, q, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	payments := []models.Payment{}

	for rows.Next() {
		var p models.Payment
		var paymentDate sql.NullTime

		err := rows.Scan(&p.OrderID, &p.PaymentID, &p.MOP, &p.Amount, &paymentDate, &p.Enabled)
		if err != nil {
			return nil, err
		}

		if paymentDate.Valid {
			p.PaymentDate = helpers.NullTimePtr(paymentDate).UTC().Unix()
		}

		payments = append(payments, p)
	}

	return payments, nil
}

func (r *OrdersLifeCycleRepository) GetPayment(ctx context.Context, orderID string, paymentID int64) (*models.Payment, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	q := `
		SELECT p.order_id, p.payment_id, p.mop, p.amount, p.payment_date, p.enabled, sp.payment_intent_id, sa.account_id
		FROM payments p
		LEFT JOIN stripe_payments sp on sp.payment_id = p.payment_id
		LEFT JOIN stripe_accounts sa on sa.merchant_id = p.merchant_id
		WHERE p.order_id = ? AND p.payment_id = ?
	`

	var p models.Payment
	var paymentDate sql.NullTime

	err := db.QueryRowContext(ctx, q, orderID, paymentID).Scan(
		&p.OrderID, &p.PaymentID, &p.MOP, &p.Amount, &paymentDate, &p.Enabled, &p.IntentID, &p.AccountID,
	)

	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("payment not found: order_id=%s, payment_id=%d", orderID, paymentID)
		}
		log.Error(err.Error())
		return nil, err
	}

	if paymentDate.Valid {
		p.PaymentDate = helpers.NullTimePtr(paymentDate).UTC().Unix()
	}

	return &p, nil
}

// CancelPayment annule un paiement d'une commande ouverte (conformité caisse,
// lot C, R4/R5) via fiscal.CancelPayment : contrôles, enabled = false,
// commande repassée non payée (comme avant le lot C) et entrée au journal
// d'audit, dans la transaction de l'appelant ou la sienne. cancelled vaut
// false si le paiement était déjà annulé (no-op).
func (r *OrdersLifeCycleRepository) CancelPayment(ctx context.Context, merchantID, orderID, paymentID, source, userID string) (cancelled bool, err error) {
	done, err := fiscal.CancelPayment(ctx, r.database, fiscal.PaymentCancellation{
		MerchantID: merchantID, OrderID: orderID, PaymentID: paymentID, Source: source, UserID: userID,
		MarkOrderUnpaid: true,
	})
	return done != nil, err
}

// CancelOrderPayments annule tous les paiements actifs d'une commande qu'on
// annule ou refuse (fiscal.CancelOrderPayments), puis appelle closeOrder pour
// la clore, puis écrit le journal. Vérifie aussi, paiements ou non, que la
// commande est encore ouverte (models.ErrOrderClosed sinon).
func (r *OrdersLifeCycleRepository) CancelOrderPayments(ctx context.Context, merchantID, orderID, source, userID, reason string, closeOrder func(ctx context.Context, hasSaleReceipt bool) error) error {
	_, err := fiscal.CancelOrderPayments(ctx, r.database, fiscal.PaymentCancellation{
		MerchantID: merchantID, OrderID: orderID, Source: source, UserID: userID, Reason: reason,
	}, closeOrder)
	return err
}

func (r *OrdersLifeCycleRepository) SetDistributedProducts(ctx context.Context, userID string, merchantID string, req *models.SetDistributedProductsRequest) error {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	// 1. Préparation des outils de compatibilité
	now := time.Now().UTC()
	orderID := req.OrderID

	// 2. Mise à jour des items — le rebind des placeholders est géré par dbx
	// (l'ancien hack formatQuery/isPostgres est retiré). isDistributed est
	// boolean en cible : littéraux TRUE/FALSE et paramètres bool Go.
	for _, p := range req.Products {
		_, _ = db.ExecContext(ctx, `
			UPDATE orderitems
			SET isDistributed = TRUE,
			    distributed_quantity = quantity,
			    ready_for_distribution_quantity = quantity,
			    remake_quantity = 0,
			    distributed_on = ?
			WHERE order_id = ? AND order_item_id = ?`, now, orderID, p.OrderItemID)
	}

	// 3. Calcul de l'état global
	var countNotDistributed int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM orderitems WHERE order_id = ? AND isDistributed = FALSE`, orderID).Scan(&countNotDistributed)
	if err != nil {
		log.Error(err.Error())
		return err
	}

	orderFullyDistributed := countNotDistributed == 0

	// 4. UPDATE ORDER : Une seule fois après la boucle
	_, err = db.ExecContext(ctx, `
		UPDATE orders
		SET isDistributed = ?,
		    delivered_on = CASE
		        WHEN ? = FALSE OR order_type = 'DELIVERY' THEN delivered_on
		        ELSE ?
		    END,
		    brand_status = CASE
		        WHEN order_type = 'DELIVERY' AND ? = TRUE THEN 'READY_FOR_HANDOFF'
		        WHEN order_type = 'TAKE_AWAY' AND ? = TRUE THEN 'READY_FOR_TAKE_AWAY'
		        WHEN ? = FALSE THEN 'PENDING'
		        ELSE 'DONE'
		    END,
		    last_update = ?
		WHERE order_id = ? AND merchant_id = ?`,
		orderFullyDistributed,
		orderFullyDistributed,
		now,
		orderFullyDistributed,
		orderFullyDistributed,
		orderFullyDistributed,
		now,
		orderID,
		merchantID,
	)
	if err != nil {
		log.Error(err.Error())
		return err
	}

	// 5. Récupération de la marque pour notification
	var brand sql.NullString
	err = db.QueryRowContext(ctx, `SELECT brand FROM orders WHERE order_id = ?`, orderID).Scan(&brand)
	if err != nil {
		log.Error(err.Error())
		return err
	}

	return nil
}

// MarkProductsBackToProduction renvoie en production des unités déjà servies
// (plat tombé, erreur, réclamation) sans toucher à la vente : aucune ligne
// n'est créée, seule distributed_quantity baisse de n. La production affiche
// quantity - distributed_quantity, donc exactement les n unités à refaire ;
// la prochaine distribution (SetDistributedProducts) remet la ligne à
// quantity. remake_quantity porte le badge « REFAIRE » côté production et
// chaque renvoi est historisé dans order_item_remakes (motif, auteur).
//
// Seules les commandes OPEN sont acceptées (V1 — la réouverture d'une
// commande clôturée suivie d'un retour en production est documentée dans
// docs/order-lifecycle.md). Une quantité demandée supérieure aux unités
// servies est ramenée à celles-ci (données client périmées) ; si aucune
// unité n'est finalement renvoyée, ErrInvalidInput.
func (r *OrdersLifeCycleRepository) MarkProductsBackToProduction(ctx context.Context, userID, merchantID, orderID string, products []models.DistributedProduct, reason *string) error {
	return dbutils.RunInTx(ctx, r.database, func(txCtx context.Context) error {
		db := dbx.GetDB(txCtx, r.database)

		var state string
		err := db.QueryRowContext(txCtx, `
			SELECT state FROM orders
			WHERE order_id = ? AND merchant_id = ?
			FOR UPDATE`, orderID, merchantID).Scan(&state)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: order %s", models.ErrNotFound, orderID)
		}
		if err != nil {
			return fmt.Errorf("back to production: lock order: %w", err)
		}
		if state != "OPEN" {
			return models.ErrOrderClosed
		}

		sentBack := 0
		for _, p := range products {
			var productID string
			var distributed int
			err := db.QueryRowContext(txCtx, `
				SELECT product_id, distributed_quantity FROM orderitems
				WHERE order_id = ? AND order_item_id = ? AND merchant_id = ?
				FOR UPDATE`, orderID, p.OrderItemID, merchantID).Scan(&productID, &distributed)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: order_item %s", models.ErrNotFound, p.OrderItemID)
			}
			if err != nil {
				return fmt.Errorf("back to production: lock order item: %w", err)
			}

			n := p.Quantity
			if n <= 0 || n > distributed {
				n = distributed
			}
			if n == 0 {
				continue
			}

			remaining := distributed - n
			if _, err := db.ExecContext(txCtx, `
				UPDATE orderitems
				SET distributed_quantity = ?,
				    ready_for_distribution_quantity = ?,
				    remake_quantity = remake_quantity + ?,
				    isDistributed = FALSE,
				    production_status = 'TODO',
				    production_status_done_quantity = 0
				WHERE order_id = ? AND order_item_id = ? AND merchant_id = ?`,
				remaining, remaining, n, orderID, p.OrderItemID, merchantID); err != nil {
				return fmt.Errorf("back to production: update order item: %w", err)
			}

			if _, err := db.ExecContext(txCtx, `
				INSERT INTO order_item_remakes (merchant_id, order_id, order_item_id, product_id, quantity, reason, created_by)
				VALUES (?, ?, ?, ?, ?, ?, ?)`,
				merchantID, orderID, p.OrderItemID, productID, n, reason, userID); err != nil {
				return fmt.Errorf("back to production: insert remake: %w", err)
			}
			sentBack += n
		}

		if sentBack == 0 {
			return fmt.Errorf("%w: aucune unité servie à renvoyer", models.ErrInvalidInput)
		}

		// La commande redescend « en préparation » (cuisine, CDS) seulement
		// depuis un état « prête / servie » : une livraison en route ou une
		// commande plateforme dans un autre état garde son brand_status.
		if _, err := db.ExecContext(txCtx, `
			UPDATE orders
			SET isDistributed = FALSE,
			    brand_status = CASE
			        WHEN brand_status IN ('READY_FOR_HANDOFF', 'READY_FOR_TAKE_AWAY', 'DONE') THEN 'PENDING'
			        ELSE brand_status
			    END,
			    last_update = `+dbx.UTCNow()+`
			WHERE order_id = ? AND merchant_id = ?`, orderID, merchantID); err != nil {
			return fmt.Errorf("back to production: update order: %w", err)
		}

		return nil
	})
}

func (r *OrdersLifeCycleRepository) GetOrderBrandAndMerchant(ctx context.Context, orderID string) (*models.OrderMeta, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	const q = `
		SELECT o.brand, o.merchant_id, o.brand_order_id, o.creation_date
		FROM orders o
		WHERE o.order_id = ?
		LIMIT 1;
	`
	row := db.QueryRowContext(ctx, q, orderID)
	var m models.OrderMeta
	var merchantID sql.NullString
	var brand sql.NullString
	var brandOrder sql.NullString
	var creation sql.NullTime

	if err := row.Scan(&brand, &merchantID, &brandOrder, &creation); err != nil {
		log.Error(err.Error())
		return nil, fmt.Errorf("get order meta: %w", err)
	}
	if brand.Valid {
		m.Brand = brand.String
	}
	if merchantID.Valid {
		m.MerchantID = merchantID.String
	}
	if brandOrder.Valid {
		m.BrandOrderID = brandOrder.String
	}
	if creation.Valid {
		m.CreationDate = creation.Time
	}
	return &m, nil
}

// SetOrderAcceptedLocal : mirrors PHP update: state = 'OPEN', brand_status = 'PENDING', merchant_approval = 'ACCEPTED', last_update = UTC_TIMESTAMP.
// Jamais sur une commande close (lot C conformité caisse) : une acceptation
// tardive ou rejouée (webhooks Deliveroo, Uber, Stripe) la rouvrait sans
// trace. applied vaut false si la commande est close (ou inconnue).
func (r *OrdersLifeCycleRepository) SetOrderAcceptedLocal(ctx context.Context, orderID string) (applied bool, err error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	q := `
		UPDATE orders
		SET last_update = ` + dbx.UTCNow() + `,
		    state = 'OPEN',
		    brand_status = 'PENDING',
		    merchant_approval = 'ACCEPTED'
		WHERE order_id = ? AND state NOT IN ('CLOSED', 'DONE');
	`
	res, err := db.ExecContext(ctx, q, orderID)
	if err != nil {
		log.Error(err.Error())
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// RevertOrderAcceptedLocal annule l'acceptation locale de SetOrderAcceptedLocal
// quand la plateforme l'a refusée : la commande revient dans les commandes à
// accepter. Ne touche qu'une commande restée exactement dans l'état posé par
// SetOrderAcceptedLocal (une annulation reçue entre-temps l'emporte).
func (r *OrdersLifeCycleRepository) RevertOrderAcceptedLocal(ctx context.Context, orderID string) (reverted bool, err error) {
	db := dbx.GetDB(ctx, r.database)

	q := `
		UPDATE orders
		SET last_update = ` + dbx.UTCNow() + `,
		    merchant_approval = 'PENDING_APPROVAL'
		WHERE order_id = ? AND state = 'OPEN' AND brand_status = 'PENDING' AND merchant_approval = 'ACCEPTED';
	`
	res, err := db.ExecContext(ctx, q, orderID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// olcResponsible reproduit la coercition MySQL non-strict d'un user_id vers la
// colonne integer orders.responsible : non numérique -> 0 (les user_id de prod
// sont numériques ; Postgres rejetterait une chaîne arbitraire).
func olcResponsible(userID *string) interface{} {
	if userID == nil {
		return nil
	}
	if _, err := strconv.Atoi(strings.TrimSpace(*userID)); err != nil {
		return 0
	}
	return *userID
}

func (r *OrdersLifeCycleRepository) MarkOrderAsDeliveryStarted(ctx context.Context, orderID string, userID string) (*OrderIntegrationInfo, error) {
	// ?user_id= du livreur, choisi dans une liste chargée côté POS : un
	// ancien "user-<uuid>" est traduit vers l'id actuel (chantier ids
	// entiers, étape 3).
	userID = userids.Resolve(ctx, r.database, userID)
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	// Update order
	_, err := db.ExecContext(ctx, `
		UPDATE orders
		SET last_update = `+dbx.UTCNow()+`,
			brand_status = 'EN_ROUTE_TO_DROPOFF',
			delivery_start = `+dbx.UTCNow()+`,
			responsible = ?
		WHERE order_id = ?
	`, olcResponsible(&userID), orderID)
	if err != nil {
		log.Error(err.Error())
		return nil, err
	}

	// Load integration info
	row := db.QueryRowContext(ctx, `
		SELECT o.merchant_id, o.brand, o.brand_order_id
		FROM orders o
		WHERE o.order_id = ?
	`, orderID)

	var info OrderIntegrationInfo
	err = row.Scan(&info.MerchantID, &info.Brand, &info.BrandOrderID)
	if err != nil {
		log.Error(err.Error())
		return nil, err
	}

	return &info, nil
}

// DenyOrderLocal ouvre sa propre transaction (ou rejoint celle de l'appelant) :
// la clôture et la remise à disposition des récompenses sont atomiques. La
// commande n'est plus scellée ici : sa clôture journalière la scelle
// (fiscal.CloseDueDays, lot B conformité caisse) ; delivered_on la rattache à
// son jour.
func (r *OrdersLifeCycleRepository) DenyOrderLocal(ctx context.Context, orderID, deletionReasonID, comment, userID string) error {
	return dbutils.RunInTx(ctx, r.database, func(txCtx context.Context) error {
		return r.denyOrderLocal(txCtx, orderID, deletionReasonID, comment, userID)
	})
}

func (r *OrdersLifeCycleRepository) denyOrderLocal(ctx context.Context, orderID, deletionReasonID, comment, userID string) error {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	closedAt := fiscal.Now()
	_, err := db.ExecContext(ctx, `
        UPDATE orders
        SET last_update = ?,
            brand_status = 'DENIED',
            merchant_approval = 'DENIED',
            state = 'CLOSED',
            delivered_on = ?,
            deletion_reason_id = ?,
            deletion_comment = ?,
            cancelled_by_type = ?
        WHERE order_id = ?`,
		closedAt, closedAt, deletionReasonID, comment, classifyCancelledByType(userID), orderID,
	)
	if err != nil {
		log.Error(err.Error())
		return err
	}

	_, err = db.ExecContext(ctx, `
        UPDATE customer_rewards
        SET is_used = false,
            usage_date = null,
            used_on_order_id = null
        WHERE used_on_order_id = ?`,
		orderID,
	)
	if err != nil {
		log.Error(err.Error())
		return err
	}

	return nil
}

func (r *OrdersLifeCycleRepository) GetOrderBrand(ctx context.Context, orderID string) (string, error) {
	db := dbx.GetDB(ctx, r.database)

	var brand string
	err := db.QueryRowContext(ctx, `
        SELECT brand
        FROM orders
        WHERE order_id = ? LIMIT 1`,
		orderID,
	).Scan(&brand)
	return brand, err
}

func (r *OrdersLifeCycleRepository) SetReadyForDistribution(ctx context.Context, orderID, merchantID string) error {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	// Update orders
	_, err := db.ExecContext(ctx, `
        UPDATE orders
        SET 
            brand_status = CASE 
                WHEN order_type = 'DELIVERY' THEN 'READY_FOR_HANDOFF'
                WHEN order_type = 'TAKE_AWAY' THEN 'READY_FOR_TAKE_AWAY'
                ELSE brand_status
            END,
            last_update = `+dbx.UTCNow()+`
        WHERE order_id = ? AND merchant_id = ?`,
		orderID, merchantID,
	)
	if err != nil {
		log.Error(err.Error())
		return err
	}

	// Update items
	_, err = db.ExecContext(ctx, `
        UPDATE orderitems
        SET ready_for_distribution_quantity = quantity
        WHERE order_id = ? AND merchant_id = ?`,
		orderID, merchantID,
	)
	if err != nil {
		log.Error(err.Error())
		return err
	}

	return nil
}

func (r *OrdersLifeCycleRepository) OrderStillOpen(ctx context.Context, orderID string) (bool, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	var count int
	err := db.QueryRowContext(ctx, `
        SELECT COUNT(*)
        FROM orders
        WHERE order_id = ? AND state = 'OPEN'`,
		orderID,
	).Scan(&count)
	if err != nil {
		log.Error(err.Error())
		return false, err
	}

	return count > 0, nil
}

// DeleteOrderLocal ouvre sa propre transaction (ou rejoint celle de
// l'appelant). Scellement : par la clôture journalière (cf. DenyOrderLocal).
func (r *OrdersLifeCycleRepository) DeleteOrderLocal(ctx context.Context, orderID string, reasonID string, comment string, userID string) error {
	return dbutils.RunInTx(ctx, r.database, func(txCtx context.Context) error {
		return r.deleteOrderLocal(txCtx, orderID, reasonID, comment, userID)
	})
}

func (r *OrdersLifeCycleRepository) deleteOrderLocal(ctx context.Context, orderID string, reasonID string, comment string, userID string) error {
	db := dbx.GetDB(ctx, r.database)

	closedAt := fiscal.Now()
	_, err := db.ExecContext(ctx, `
        UPDATE orders
        SET deletion_reason_id = ?,
            deletion_comment = ?,
            last_update = ?,
            state = 'CLOSED',
            brand_status = 'CANCELED',
            delivered_on = ?,
            cancelled_by_type = ?
        WHERE order_id = ?`,
		reasonID, comment, closedAt, closedAt, classifyCancelledByType(userID), orderID,
	)
	if err != nil {
		return err
	}

	// Une commande annulée après avoir déjà été comptée (livrée, puis annulée
	// a posteriori — le cas le plus fréquemment oublié, PROMPT 26 Phase 1) ne
	// doit plus contribuer aux compteurs client. No-op si la commande n'était
	// pas comptée (annulée avant clôture, ou déjà annulée).
	return r.custoRepo.ReverseOrderFromCustomerStats(ctx, orderID)
}

// GetOrderPaymentBalance retourne le prix de la commande et le total encaisse
// (paiements actifs). Lecture seule, sans FOR UPDATE : c'est un pre-controle
// consultatif, pas la barriere fiscale.
//
// La barriere, elle, reste le meme controle execute sous verrou de ligne au
// debut de SetDeliveredLocal : cette fonction sert seulement a repondre "cette
// commande passera-t-elle ?" avant d'entamer une cloture multi-commandes, pour
// eviter de fermer la moitie d'une tournee puis d'echouer.
func (r *OrdersLifeCycleRepository) GetOrderPaymentBalance(ctx context.Context, orderID string) (price int, paidAmount int, err error) {
	db := dbx.GetDB(ctx, r.database)

	if err = db.QueryRowContext(ctx, `
		SELECT price FROM orders WHERE order_id = ?
	`, orderID).Scan(&price); err != nil {
		return 0, 0, err
	}

	if err = db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(amount), 0)
		FROM payments
		WHERE order_id = ?
		  AND enabled = TRUE
	`, orderID).Scan(&paidAmount); err != nil {
		return 0, 0, err
	}

	return price, paidAmount, nil
}

// SetDeliveredLocal ouvre sa propre transaction (ou rejoint celle de
// l'appelant) ; DeliverOrder l'appelle dans la transaction qui écrit aussi le
// ticket. Scellement : par la clôture journalière (cf. DenyOrderLocal).
func (r *OrdersLifeCycleRepository) SetDeliveredLocal(ctx context.Context, orderID string) (*DeliveredOrderMetadata, error) {
	var meta *DeliveredOrderMetadata
	err := dbutils.RunInTx(ctx, r.database, func(txCtx context.Context) error {
		var err error
		meta, err = r.setDeliveredLocal(txCtx, orderID)
		return err
	})
	return meta, err
}

func (r *OrdersLifeCycleRepository) setDeliveredLocal(ctx context.Context, orderID string) (*DeliveredOrderMetadata, error) {
	db := dbx.GetDB(ctx, r.database)

	// 0.1 Lock order row (et métadonnées, lues dans la même requête)
	const qLockOrder = `
		SELECT price, brand, brand_order_id, merchant_id, fulfillment_type
		FROM orders
		WHERE order_id = ?
		FOR UPDATE
		`

	var price int
	meta := &DeliveredOrderMetadata{}
	if err := db.QueryRowContext(ctx, qLockOrder, orderID).Scan(&price, &meta.Brand, &meta.BrandOrderID, &meta.MerchantID, &meta.FulfillmentType); err != nil {
		return nil, err
	}

	const qSumPayments = `
SELECT COALESCE(SUM(amount), 0)
FROM payments
WHERE order_id = ?
  AND enabled = TRUE
`

	var paidAmount int
	if err := db.QueryRowContext(ctx, qSumPayments, orderID).
		Scan(&paidAmount); err != nil {
		return nil, err
	}

	if paidAmount != price {
		return nil, &models.OrderNotFullyPaidError{
			OrderID:    orderID,
			PaidAmount: paidAmount,
			Price:      price,
		}
	}

	// 1) Clôture : delivered_on rattache la commande à sa clôture journalière
	closedAt := fiscal.Now()
	qUpd := `
    UPDATE orders
    SET last_update = ?,
        brand_status = 'CLOSED',
        state = 'CLOSED',
        isPaid = TRUE,
        isDistributed = TRUE,
        delivered_on = ?
    WHERE order_id = ?
    `
	if _, err := db.ExecContext(ctx, qUpd, closedAt, closedAt, orderID); err != nil {
		return nil, err
	}

	// 3) QR de table de la note (jamais les QR imprimés, cf. deleteOrderQRCodesSQL)
	if _, err := db.ExecContext(ctx, deleteOrderQRCodesSQL(), orderID); err != nil {
		return nil, err
	}

	// Historique : cette etape ecrivait autrefois `UPDATE bookings SET
	// status = '0' WHERE order_id = ?` directement ici. bookings.order_id
	// n'etant renseigne par aucun chemin de code Go, cette ligne n'a jamais
	// matche la moindre ligne en production. Le pont seated -> completed
	// est desormais gere par OrdersLifeCycleService.DeliverOrder via
	// bookingsSvc.AutoCompleteForOrder (transition via bookingcore,
	// booking_events, notification POS).

	// 5) Close delivery_session if last order
	qCloseDS := `
		UPDATE delivery_session ds
		JOIN delivery_session_order dso ON dso.delivery_session_id = ds.id
		SET ds.status = 'done'
		WHERE dso.order_id = ?
		  AND NOT EXISTS (
			  SELECT 1
			  FROM delivery_session_order dso_other
			  JOIN orders o_other ON o_other.order_id = dso_other.order_id
			  WHERE dso_other.delivery_session_id = ds.id
			    AND dso_other.order_id <> ?
			    AND o_other.state = 'OPEN'
		  )
	`
	if dbx.ActiveDialect() == dbx.Postgres {
		qCloseDS = `
		UPDATE delivery_session ds
		SET status = 'done'
		FROM delivery_session_order dso
		WHERE dso.delivery_session_id = ds.id
		  AND dso.order_id = ?
		  AND NOT EXISTS (
			  SELECT 1
			  FROM delivery_session_order dso_other
			  JOIN orders o_other ON o_other.order_id = dso_other.order_id
			  WHERE dso_other.delivery_session_id = ds.id
			    AND dso_other.order_id <> ?
			    AND o_other.state = 'OPEN'
		  )
	`
	}
	if _, err := db.ExecContext(ctx, qCloseDS, orderID, orderID); err != nil {
		return nil, err
	}

	// 6) Update orderitems (distributed)
	// UPDATE ... LEFT JOIN MySQL (le delay peut manquer) : côté PG le délai
	// est résolu par sous-requête corrélée, même résultat ; isDistributed est
	// boolean en cible (CASE TRUE/FALSE).
	qUpdItems := `
	UPDATE orderitems oi
	LEFT JOIN delays d ON oi.delay_id = d.id
	SET 
		isDistributed = CASE WHEN ready_for_distribution_quantity >= quantity OR ready_for_distribution_quantity = 0 THEN TRUE ELSE FALSE END,
		distributed_quantity = CASE WHEN ready_for_distribution_quantity = 0 THEN quantity ELSE ready_for_distribution_quantity END,
		ready_for_distribution_quantity = CASE WHEN ready_for_distribution_quantity = 0 THEN quantity ELSE ready_for_distribution_quantity END,
		distributed_on = UTC_TIMESTAMP()
	WHERE order_id = ?
	  AND oi.distributed_on IS NULL
	  AND TIMESTAMPADD(SECOND, IFNULL(d.duration,0), oi.ordered_on) <= UTC_TIMESTAMP()
	`
	if dbx.ActiveDialect() == dbx.Postgres {
		qUpdItems = `
	UPDATE orderitems
	SET
		isDistributed = CASE WHEN ready_for_distribution_quantity >= quantity OR ready_for_distribution_quantity = 0 THEN TRUE ELSE FALSE END,
		distributed_quantity = CASE WHEN ready_for_distribution_quantity = 0 THEN quantity ELSE ready_for_distribution_quantity END,
		ready_for_distribution_quantity = CASE WHEN ready_for_distribution_quantity = 0 THEN quantity ELSE ready_for_distribution_quantity END,
		distributed_on = now()
	WHERE order_id = ?
	  AND distributed_on IS NULL
	  AND ordered_on + COALESCE((SELECT d.duration FROM delays d WHERE d.id = orderitems.delay_id), 0) * INTERVAL '1 second' <= now()
	`
	}
	if _, err := db.ExecContext(ctx, qUpdItems, orderID); err != nil {
		return nil, err
	}

	/*
		if err := tx.Commit(); err != nil {
			return nil, err
		}
	*/

	return meta, nil
}

// Delete QR codes
func (r *OrdersLifeCycleRepository) DeleteQRCode(ctx context.Context, orderID string) error {
	db := dbx.GetDB(ctx, r.database)

	_, err := db.ExecContext(ctx, deleteOrderQRCodesSQL(), orderID)
	return err
}

// deleteOrderQRCodesSQL : QR de table qui disparaissent avec la note
// (clôture, suppression) — docs/commande-a-table.md §3. Le QR affiché par la
// caisse et lié à la note (où qu'elle soit), et les QR non liés des tables de
// la note (ancienne caisse). Jamais un QR imprimé, ni un QR lié à une autre
// note, ni un QR sans table (principal, flyers).
func deleteOrderQRCodesSQL() string {
	if dbx.ActiveDialect() == dbx.Postgres {
		return `
        DELETE FROM qrcodes qr
        USING orders o
        WHERE o.order_id = ? AND qr.merchant_id = o.merchant_id
          AND qr.location_id IS NOT NULL AND NOT qr.printed
          AND (qr.order_id = o.order_id
               OR (qr.order_id IS NULL AND qr.location_id IN (
                   SELECT ol.location_id FROM order_location ol WHERE ol.order_id = o.order_id)))`
	}
	return `
        DELETE qr
        FROM qrcodes qr
        INNER JOIN orders o ON o.merchant_id = qr.merchant_id
        WHERE o.order_id = ?
          AND qr.location_id IS NOT NULL AND qr.printed = FALSE
          AND (qr.order_id = o.order_id
               OR (qr.order_id IS NULL AND qr.location_id IN (
                   SELECT ol.location_id FROM order_location ol WHERE ol.order_id = o.order_id)))`
}

// Clear bookings
func (r *OrdersLifeCycleRepository) ClearBookings(ctx context.Context, orderID string) error {
	db := dbx.GetDB(ctx, r.database)

	_, err := db.ExecContext(ctx, `
        UPDATE bookings
        SET order_id = NULL
        WHERE order_id = ?`,
		orderID,
	)
	return err
}

func (r *OrdersLifeCycleRepository) UpdateProductionStatus(ctx context.Context, merchantID string, req *UpdateProductionStatusRequest) ([]string, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	// Collect unique order IDs
	orderIDMap := make(map[string]bool)
	for _, product := range req.Products {
		orderIDMap[product.OrderID] = true
	}

	// Update each product's production status
	for _, product := range req.Products {
		stmt, err := db.PrepareContext(ctx, `
			UPDATE orderitems
			SET production_status = ?,
			    production_status_done_quantity = CASE
			        WHEN ? = 'DONE' THEN quantity
			        ELSE ready_for_distribution_quantity
			    END,
				isDistributed = CASE
			        WHEN ? = 'DONE' THEN TRUE
			        ELSE FALSE
			    END
			WHERE order_item_id = ? AND order_id = ?
		`)
		if err != nil {
			log.Error(err.Error())
			return nil, fmt.Errorf("prepare statement failed: %w", err)
		}
		defer stmt.Close()

		_, err = stmt.ExecContext(ctx,
			product.ProductionStatus,
			product.ProductionStatus,
			product.ProductionStatus,
			product.OrderItemID,
			product.OrderID,
		)
		if err != nil {
			log.Error(err.Error())
			return nil, fmt.Errorf("execute update failed for order_item_id %s: %w", product.OrderItemID, err)
		}
	}

	// Convert order ID map to slice
	affectedOrderIDs := make([]string, 0, len(orderIDMap))
	for orderID := range orderIDMap {
		affectedOrderIDs = append(affectedOrderIDs, orderID)
	}

	return affectedOrderIDs, nil
}

// computeOrderTotals recalcule TTC/HT/TVA côté serveur à partir des lignes du
// panier (produits + extras + frais de livraison) au lieu de faire confiance
// au total envoyé par le client (POS/kiosk) : bug trouvé en prod où
// orders.price divergeait silencieusement de la somme des lignes, sans aucun
// contrôle pour le détecter (cf.
// docs/diagnostic-rapport-comptable-croq-o-pizzas.sql, commandes closes avec
// price=0 mais des lignes facturées). Même formule que les rapports
// comptables (pos/accounting.GetTVAData) : extra ajouté au prix de la ligne
// avant multiplication par la quantité, HT arrondi à l'entier le plus proche.
//
// Un produit dont la catégorie de TVA n'existe pas dans tva_categories (bug
// de données distinct, même diagnostic) est compté au taux 0 avec un WARN —
// jamais en échec de la commande : mieux vaut un ticket qui sous-déclare une
// TVA que la caisse qui plante en plein service.
//
// DÉSACTIVÉE depuis le 2026-09-19 : les appels dans PrepareCreateOrder/
// PrepareUpdateOrder sont en commentaire (fonction conservée pour une
// réactivation éventuelle — voir docs/decisions.md).
//
// Quand elle est active, n'est appelée QUE depuis PrepareCreateOrder/PrepareUpdateOrder
// (service.go) — le seul point d'entrée exclusif au flux POS
// (POST /orders/create et /orders/{id}/update, derrière authMiddleware).
// CreateOrder/UpdateOrder ci-dessous sont aussi appelées directement par
// Kiosk, ScanNOrder et les webhooks Uber Eats/Deliveroo, qui restent hors
// périmètre : ces canaux ont leur propre total déjà facturé au client final
// (plateforme tierce ou app cliente), que notre mapping tva_categories interne
// n'a aucune garantie de reproduire fidèlement.
func (r *OrdersLifeCycleRepository) computeOrderTotals(ctx context.Context, merchantID, orderType string, products []models.OrderProductPayload, deliveryFees int) (ttcCents, htCents, tvaCents int, err error) {
	log := logger.FromContext(ctx)
	db := dbx.GetDB(ctx, r.database)

	if len(products) == 0 {
		return deliveryFees, deliveryFees, 0, nil
	}

	productIDs := make([]string, 0, len(products))
	seenProducts := make(map[string]struct{}, len(products))
	for _, p := range products {
		if _, ok := seenProducts[p.ProductID]; ok {
			continue
		}
		seenProducts[p.ProductID] = struct{}{}
		productIDs = append(productIDs, p.ProductID)
	}

	productPlaceholders := make([]string, len(productIDs))
	productArgs := make([]interface{}, len(productIDs))
	for i, id := range productIDs {
		productPlaceholders[i] = "?"
		productArgs[i] = id
	}

	type tvaTriple struct{ in, takeAway, delivery int64 }
	byProduct := make(map[string]tvaTriple, len(productIDs))

	rows, err := db.QueryContext(ctx, `
		SELECT product_id, tva_in_id, tva_take_away_id, tva_delivery_id
		FROM products WHERE product_id IN (`+strings.Join(productPlaceholders, ",")+`)
	`, productArgs...)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("computeOrderTotals: load products tva ids: %w", err)
	}
	for rows.Next() {
		var pid string
		var t tvaTriple
		if err := rows.Scan(&pid, &t.in, &t.takeAway, &t.delivery); err != nil {
			rows.Close()
			return 0, 0, 0, fmt.Errorf("computeOrderTotals: scan products tva ids: %w", err)
		}
		byProduct[pid] = t
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, 0, 0, fmt.Errorf("computeOrderTotals: iterate products tva ids: %w", err)
	}
	rows.Close()

	tvaIDSet := make(map[int64]struct{}, len(byProduct)*3+1)
	for _, t := range byProduct {
		tvaIDSet[t.in] = struct{}{}
		tvaIDSet[t.takeAway] = struct{}{}
		tvaIDSet[t.delivery] = struct{}{}
	}
	if deliveryFees != 0 {
		tvaIDSet[-1] = struct{}{}
	}

	tvaIDs := make([]int64, 0, len(tvaIDSet))
	for id := range tvaIDSet {
		tvaIDs = append(tvaIDs, id)
	}
	rates := make(map[int64]float64, len(tvaIDs))
	if len(tvaIDs) > 0 {
		ratePlaceholders := make([]string, len(tvaIDs))
		rateArgs := make([]interface{}, len(tvaIDs))
		for i, id := range tvaIDs {
			ratePlaceholders[i] = "?"
			rateArgs[i] = id
		}
		rateRows, err := db.QueryContext(ctx, `
			SELECT tva_id, tva_rate FROM tva_categories WHERE tva_id IN (`+strings.Join(ratePlaceholders, ",")+`)
		`, rateArgs...)
		if err != nil {
			return 0, 0, 0, fmt.Errorf("computeOrderTotals: load tva rates: %w", err)
		}
		for rateRows.Next() {
			var id int64
			var rate float64
			if err := rateRows.Scan(&id, &rate); err != nil {
				rateRows.Close()
				return 0, 0, 0, fmt.Errorf("computeOrderTotals: scan tva rates: %w", err)
			}
			rates[id] = rate
		}
		if err := rateRows.Err(); err != nil {
			rateRows.Close()
			return 0, 0, 0, fmt.Errorf("computeOrderTotals: iterate tva rates: %w", err)
		}
		rateRows.Close()
	}

	roundHT := func(ttc int, rate float64) int {
		if rate == 0 {
			return ttc
		}
		return int(math.Round(float64(ttc) * 100.0 / (100.0 + rate)))
	}

	for _, p := range products {
		finalPrice := p.Price
		if p.DiscountedPrice != nil {
			finalPrice = *p.DiscountedPrice
		}
		extraSum := 0
		for _, e := range p.Extra {
			if e != nil {
				extraSum += e.Price
			}
		}
		lineTTC := (finalPrice + extraSum) * p.Quantity
		ttcCents += lineTTC

		t, ok := byProduct[p.ProductID]
		var tvaID int64
		if ok {
			switch orderType {
			case "DELIVERY":
				tvaID = t.delivery
			case "TAKE_AWAY":
				tvaID = t.takeAway
			default:
				tvaID = t.in
			}
		}
		rate, rateFound := rates[tvaID]
		if !ok || !rateFound {
			log.Warn(fmt.Sprintf("computeOrderTotals: aucun taux de TVA pour product_id=%s order_type=%s (merchant %s) — compté à 0%%", p.ProductID, orderType, merchantID))
		}
		htCents += roundHT(lineTTC, rate)
	}

	if deliveryFees != 0 {
		ttcCents += deliveryFees
		htCents += roundHT(deliveryFees, rates[-1])
	}

	tvaCents = ttcCents - htCents
	return ttcCents, htCents, tvaCents, nil
}

// CreateOrder crée la commande. Une commande Uber Eats ou Deliveroo l'est dans une
// transaction : tout ou rien. Sans elle, une panne après l'en-tête laissait une
// commande sans lignes ou sans paiement, que le contrôle de doublon empêchait
// ensuite de recréer. Les autres canaux (caisse, borne, Scan&Order) gardent leur
// comportement : leurs appelants ouvrent ou non leur propre transaction.
//
// Les étapes tolérantes (commentaires, coûts de revient, attribution de remise…)
// sont isolées par des points de sauvegarde (dbutils.WithSavepoints) pour que leur
// échec, jusqu'ici sans conséquence, n'invalide pas la transaction.
func (r *OrdersLifeCycleRepository) CreateOrder(ctx context.Context, req *models.RequestObject) (*models.CreateOrderResult, error) {
	if !models.IsMarketplaceBrand(req.Order.Brand) {
		return r.createOrder(ctx, req)
	}

	var result *models.CreateOrderResult
	err := dbutils.RunInTx(ctx, r.database, func(txCtx context.Context) error {
		var err error
		result, err = r.createOrder(dbutils.WithSavepoints(txCtx), req)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (r *OrdersLifeCycleRepository) createOrder(ctx context.Context, req *models.RequestObject) (*models.CreateOrderResult, error) {
	log := logger.FromContext(ctx)

	unavailable, err := r.validateProductAvailability(ctx, req)

	if err != nil {
		//tx.Rollback()
		log.Error("Error validating products availability - " + err.Error())
		return nil, err
	}
	var outOfStock []string
	if len(unavailable) > 0 {
		if !models.IsMarketplaceBrand(req.Order.Brand) {
			//tx.Rollback()
			return &models.CreateOrderResult{Status: "unavailable_products"}, nil
		}
		// Commande Uber Eats / Deliveroo : le client l'a déjà payée, la refuser en
		// silence la ferait disparaître (la plateforme croit l'avoir transmise).
		// On la crée, on signale la rupture en tête du commentaire, et c'est le
		// personnel qui décide (les webhooks ne l'acceptent pas automatiquement).
		outOfStock = unavailable
		req.Order.Comment = stockWarningComment(req.Order.Comment, req.Order.Products, unavailable)
		log.Warn("marketplace order contains out-of-stock products, created anyway",
			zap.String("brand", req.Order.Brand), zap.Strings("product_ids", unavailable))
	}

	if req.Order.Customer != nil {
		var customerID *string
		err := dbutils.Isolated(ctx, func() error {
			var upsertErr error
			customerID, upsertErr = r.upsertCustomer(ctx, req)
			return upsertErr
		})
		switch {
		case err == nil:
			req.Order.Customer.CustomerID = customerID
		case models.IsMarketplaceBrand(req.Order.Brand):
			// Le client d'une commande de plateforme n'est qu'un libellé (la plateforme
			// masque son identité) : son enregistrement ne doit pas faire perdre une
			// commande déjà payée. Elle est créée sans client, et son nom passe dans le
			// commentaire pour que le personnel reconnaisse la commande.
			log.Error("marketplace customer not saved, order created without customer", zap.String("brand", req.Order.Brand), zap.Error(err))
			diagnostics.Record(ctx, diagnostics.Event{
				Kind:        "marketplace_import_degraded",
				MerchantID:  req.MerchantID,
				SubjectType: strings.ToLower(req.Order.Brand) + "_customer",
				SubjectID:   helpers.SafeString(req.Order.BrandOrderID),
				Data:        map[string]any{"brand": req.Order.Brand, "what": "customer", "error": err.Error()},
			})
			req.Order.Comment = customerNoteComment(req.Order.Comment, req.Order.Customer)
			req.Order.Customer = nil
		default:
			//tx.Rollback()
			return nil, err
		}
	}

	// compute estimated ready if not provided
	estimatedReady := req.Order.EstimatedReady // string or empty
	if estimatedReady == "" {
		est, err := r.ComputeEstimatedReady(ctx, req.MerchantID, len(req.Order.Products))
		if err != nil {
			log.Error("Compute Estimated Ready warning : " + err.Error())
		}
		if est != "" {
			estimatedReady = est
			// Valeur auto-calculée (temps cuisine seul) : ne peut pas représenter
			// un choix de créneau client/staff, même si le payload demandait
			// is_scheduled=true — sinon resolveIsScheduled (plus bas) ne verrait
			// plus une valeur vide et laisserait scheduled=true persister avec une
			// date qui n'est pas une heure de livraison.
			req.Order.IsScheduled = false
		}
	}
	req.Order.EstimatedReady = estimatedReady

	// get next order number
	var orderNum string
	err = dbutils.Isolated(ctx, func() error {
		var numErr error
		orderNum, numErr = r.GetNextOrderNum(ctx, req.MerchantID)
		return numErr
	})
	if err != nil {
		log.Error("Cannot retrieve last order num: " + err.Error())
		orderNum = "0"
	}
	req.Order.OrderNum = &orderNum

	if req.DeviceID != nil && *req.DeviceID != "" {
		activeRegister, err := r.GetActiveCashRegisterID(ctx, req.MerchantID, *req.DeviceID)
		if err != nil {
			return nil, err
		}
		req.Order.CashRegisterId = &activeRegister
	} else if req.DeviceID == nil && req.Order.CashRegisterId != nil {
		// Vérifier que la commande vient d'Uber Eats, Deliveroo ou ScanNOrder afin d'éviter l'injection de commande non autorisée

	} else {
		return nil, models.ErrDeviceIDMissing
	}

	// TTC/HT/TVA ne sont PAS recalculés ici : computeOrderTotals est appelé en
	// amont, dans PrepareCreateOrder (service.go) — seul point d'entrée du
	// flux POS. CreateOrder est aussi appelée directement par Kiosk,
	// ScanNOrder et les webhooks Uber Eats/Deliveroo, qui doivent conserver
	// leur propre TTC/HT/TVA.
	r.setOrderDefaults(ctx, req)

	if err := r.resolveLineDiscounts(ctx, req.MerchantID, nil, requestCustomerID(req), req.Order.Products); err != nil {
		log.Error("resolveLineDiscounts failure " + err.Error())
		return nil, err
	}

	orderID, err := r.insertOrderBase(ctx, req)
	if err != nil {
		log.Error("insertOrderBase failure" + err.Error())
		return nil, err
	}
	req.Order.OrderID = &orderID

	usedItems, optionCosts, err := r.insertOrderItems(ctx, req)
	if err != nil {
		log.Error("insertOrderItems failure" + err.Error())
		return nil, err
	}

	// Supposons que tu aies ton objet req.Order disponible
	err = r.InsertOrderLocations(ctx, req.Order)
	if err != nil {
		return nil, err // Gérer l'erreur proprement
	}

	if err := r.insertExtrasWithoutsConfigs(ctx, req, usedItems, optionCosts); err != nil {
		//tx.Rollback()
		log.Error("insertExtrasWithoutsConfigs failure " + err.Error())
		return nil, err
	}

	// Suites (caisse et Scan&Order sur place) : non bloquant, la commande
	// existe déjà — une erreur laisse ses lignes partir tout de suite.
	if usesCourses(&req.Order) && req.Order.OrderType == orderTypeIn {
		createdBy := ""
		if req.Order.CreatedBy != nil {
			createdBy = *req.Order.CreatedBy
		}
		if err := r.SyncOrderCourses(ctx, req.MerchantID, orderID, *req.Order.Courses, createdBy); err != nil {
			log.Error("SyncOrderCourses failure at creation", zap.String("order_id", orderID), zap.Error(err))
		}
	}

	// Bloquant, volontairement : appelée dans une transaction par certains
	// appelants, une requête en échec y rendrait de toute façon toutes les
	// suivantes invalides. Seul échec plausible : migration 164 non appliquée
	// (elle doit l'être avant le déploiement du code).
	if err := r.freezeOrderVAT(ctx, orderID); err != nil {
		log.Error("freezeOrderVAT failure " + err.Error())
		return nil, err
	}

	if err := r.insertPayments(ctx, req); err != nil {
		//tx.Rollback()
		log.Error("insertPayments failure" + err.Error())
		return nil, err
	}

	// Consomme les récompenses de fidélité que portent les lignes de la
	// commande, contrôlées par resolveLineDiscounts. Tous les canaux passent
	// par CreateOrder (POS, borne, ScanNOrder, webhooks) ; used_rewards,
	// liste du client, n'est plus lu (la caisse l'envoyait vide : une
	// récompense appliquée en caisse n'était jamais consommée). Sans ça,
	// used_on_order_id ne vaut jamais rien et la restitution automatique en
	// cas d'annulation (CustomersRepository.ReactivateRewards,
	// DenyOrderLocal) n'a rien à retrouver.
	if err := r.consumeLineRewards(ctx, orderID, req.Order.Products, false, nil); err != nil {
		log.Error("consumeLineRewards failure " + err.Error())
		return nil, err
	}
	/*
		if err := tx.Commit(); err != nil {
			return nil, err
		}
	*/

	var action string

	if req.Order.OnlinePayment && (req.Order.Locations == nil || len(req.Order.Locations) == 0) {
		action = "payment"
	} else if req.Order.Locations == nil || len(req.Order.Locations) == 0 {
		action = "waiting"
	} else {
		action = "get_order"
	}

	return &models.CreateOrderResult{
		Status:              "success",
		OrderID:             orderID,
		PublicID:            helpers.SafeString(req.Order.PublicID),
		OrderNum:            &orderNum,
		Action:              action,
		UnavailableProducts: outOfStock,
	}, nil
}

// InsertOrderLocations insère toutes les locations liées à une commande en une seule requête (Bulk Insert).
func (r *OrdersLifeCycleRepository) InsertOrderLocations(ctx context.Context, order models.OrderRequest) error {
	// S'il n'y a pas de location, on ne fait rien (équivalent du sizeof > 0 en PHP)
	if len(order.Locations) == 0 {
		return nil
	}

	db := dbx.GetDB(ctx, r.database)

	// Préparation de la requête et des arguments
	valueStrings := make([]string, 0, len(order.Locations))
	valueArgs := make([]interface{}, 0, len(order.Locations)*2)

	for _, loc := range order.Locations {
		valueStrings = append(valueStrings, "(?, ?)")
		valueArgs = append(valueArgs, order.OrderID, loc.LocationID)
	}

	// Construction de la requête finale
	// Resultat: INSERT INTO order_location (order_id, location_id) VALUES (?, ?), (?, ?)...
	query := fmt.Sprintf("INSERT INTO order_location (order_id, location_id) VALUES %s", strings.Join(valueStrings, ","))

	// Exécution de la requête unique
	_, err := db.ExecContext(ctx, query, valueArgs...)
	if err != nil {
		logger.FromContext(ctx).Error("failed to bulk insert order locations", zap.Error(err))
		return err
	}

	return nil
}

// upsertCustomer calls the customer repository to create/update the customer and returns numeric MerchantID (nil if none)
func (r *OrdersLifeCycleRepository) upsertCustomer(ctx context.Context, req *models.RequestObject) (*string, error) {
	log := logger.FromContext(ctx)
	if req.Order.Customer == nil {
		log.Warn("customer is required")
		return nil, nil
	}

	// Convert our Order CustomerRequest to the models.Customer expected by CustomerRepository
	cust := &models.Customer{
		MerchantID: req.MerchantID,
	}
	if req.Order.Customer.CustomerID != nil {
		// CustomerRepository expects string id often; adapt if needed
		idStr := *req.Order.Customer.CustomerID
		cust.CustomerID = &idStr
	}
	if req.Order.Customer.Name != nil {
		cust.CustomerName = req.Order.Customer.Name
		cust.CustomerLastName = req.Order.Customer.Name
	} else if req.Order.Customer.FirstName != nil || req.Order.Customer.LastName != nil {
		cust.CustomerFirstName = req.Order.Customer.FirstName
		cust.CustomerLastName = req.Order.Customer.LastName

		fullName := strings.TrimSpace(fmt.Sprintf("%s %s", helpers.SafeString(req.Order.Customer.FirstName), helpers.SafeString(req.Order.Customer.LastName)))
		cust.CustomerName = &fullName
	}
	if req.Order.Customer.Tel != nil {
		cust.CustomerTel = req.Order.Customer.Tel
	}
	// Adresse de livraison, précisions comprises (porte, étage, complément) : sans
	// cette copie, porte / étage / complément étaient reçus puis jamais écrits sur
	// la fiche client, donc absents à la relecture. Une valeur vide n'écrase rien
	// (cf. extractFieldValue côté customers).
	//
	// « Adresse temporaire » (commande à adresse ponctuelle) : l'adresse vit dans les
	// colonnes customer_temporary_*, que la relecture de la commande utilise quand
	// use_customer_temporary_address est vrai. L'adresse habituelle du client n'est
	// alors pas touchée — avant, elle était écrasée par l'adresse ponctuelle, et la
	// relecture, qui lisait des colonnes temporaires restées vides, la renvoyait vide.
	if req.Order.UseCustomerTemporaryAddress {
		cust.CustomerTemporaryAddress = req.Order.Customer.Address
		cust.CustomerTemporaryDoorNumber = req.Order.Customer.DoorNumber
		cust.CustomerTemporaryFloorNumber = req.Order.Customer.FloorNumber
		cust.CustomerTemporaryAdditionalAddress = req.Order.Customer.Additional
		if req.Order.Customer.Lat != nil {
			lat := strconv.FormatFloat(*req.Order.Customer.Lat, 'f', -1, 64)
			cust.CustomerTemporaryLat = &lat
		}
		if req.Order.Customer.Lng != nil {
			lng := strconv.FormatFloat(*req.Order.Customer.Lng, 'f', -1, 64)
			cust.CustomerTemporaryLng = &lng
		}
	} else {
		cust.CustomerAddress = req.Order.Customer.Address
		cust.CustomerDoorNumber = req.Order.Customer.DoorNumber
		cust.CustomerFloorNumber = req.Order.Customer.FloorNumber
		cust.CustomerAdditionalAddress = req.Order.Customer.Additional
		if req.Order.Customer.Lat != nil {
			cust.CustomerLat = req.Order.Customer.Lat
		}
		if req.Order.Customer.Lng != nil {
			cust.CustomerLng = req.Order.Customer.Lng
		}
	}
	// Numéro temporaire et code pour l'appeler : seules les plateformes (Uber Eats,
	// Deliveroo) les envoient, l'application de caisse n'en envoie jamais.
	if req.Order.Customer.TemporaryPhone != nil {
		cust.CustomerTemporaryPhone = req.Order.Customer.TemporaryPhone
	}
	if req.Order.Customer.TemporaryPhoneCode != nil {
		cust.CustomerTemporaryPhoneCode = req.Order.Customer.TemporaryPhoneCode
	}
	if req.Order.Customer.CustomerBrand != "" {
		cust.CustomerBrand = &req.Order.Customer.CustomerBrand
	} else {
		brand := models.BrandWelloResto
		cust.CustomerBrand = &brand
	}
	cust.AdvertisingConsent = orderAdvertisingConsent(req.Order.Customer, *cust.CustomerBrand)

	// Client de plateforme (Uber Eats) : l'identifiant que la plateforme lui donne est
	// écrit sur la fiche, et sert à la retrouver quand il recommande — sans cela chaque
	// commande créait une nouvelle fiche (nom réduit au prénom et à l'initiale, numéro
	// temporaire), donc ni historique ni suivi de fidélité possible.
	if id := req.Order.Customer.BrandCustomerID; id != nil && *id != "" && models.IsMarketplaceBrand(*cust.CustomerBrand) {
		cust.CustomerBrandID = id
		if cust.CustomerID == nil {
			cust.CustomerID = r.findExistingBrandCustomer(ctx, req.MerchantID, *cust.CustomerBrand, *id)
		}
	}

	// A6b : acquisition_source n'est capté qu'à la création — seulement
	// lorsque CustomerID est absent, ce qui fait passer UpdateOrCreateCustomer
	// dans sa branche INSERT (elle exclut de toute façon cette colonne de sa
	// branche UPDATE, en ceinture et bretelles).
	if cust.CustomerID == nil {
		cust.AcquisitionSource = resolveOrderSource(req.Order.Brand, req.Order.CreatedBy)
	}

	newIDStr, err := r.custoRepo.UpdateOrCreateCustomer(ctx, cust)
	if err != nil {
		log.Error("Failed to create - update customer - " + err.Error())
		return nil, fmt.Errorf("failed to update/create customer: %w", err)
	}
	if newIDStr == nil {
		return nil, nil
	}
	r.refreshCustomerZone(ctx, req, *newIDStr)
	return newIDStr, nil
}

// findExistingBrandCustomer renvoie la fiche déjà enregistrée pour ce client de
// plateforme chez cet établissement, ou nil. Jamais bloquant : une erreur de
// recherche est journalisée et la commande crée une nouvelle fiche, comme avant —
// un doublon se fusionne ensuite (cmd/merge_duplicate_customers --by=brand-id), une
// commande payée perdue non. Point de sauvegarde pour que la transaction reste
// utilisable après une erreur.
func (r *OrdersLifeCycleRepository) findExistingBrandCustomer(ctx context.Context, merchantID, brand, brandCustomerID string) *string {
	var found *string
	err := dbutils.Isolated(dbutils.WithSavepoints(ctx), func() error {
		var findErr error
		found, findErr = r.custoRepo.FindCustomerIDByBrandID(ctx, merchantID, brand, brandCustomerID)
		return findErr
	})
	if err != nil {
		logger.FromContext(ctx).Warn("platform customer lookup failed, a new customer record will be created",
			zap.String("merchant_id", merchantID), zap.String("brand", brand), zap.Error(err))
		return nil
	}
	return found
}

// refreshCustomerZone recalcule la zone de livraison du client (customer_zone_code)
// depuis ses coordonnées enregistrées, que UpdateOrCreateCustomer vient de mettre
// à jour : à chaque commande en livraison à son adresse habituelle, et à toute
// commande qui modifie ces coordonnées (sinon la zone ne correspondrait plus à la
// position enregistrée). Création comme modification, tous flux confondus
// (caisse, ScanNOrder, borne, plateformes) : la zone suit un changement d'adresse
// ou de découpe. Une adresse ponctuelle (use_customer_temporary_address) ne touche
// ni les coordonnées ni la zone habituelles : la relecture de la commande calcule
// la zone de l'adresse ponctuelle (orders_fetcher_builder). Jamais bloquant : un
// échec est journalisé, la commande continue (point de sauvegarde pour que la
// transaction reste utilisable). Voir docs/zones-livraison.md.
func (r *OrdersLifeCycleRepository) refreshCustomerZone(ctx context.Context, req *models.RequestObject, customerID string) {
	if req.Order.UseCustomerTemporaryAddress || customerID == "" || req.Order.Customer == nil {
		return
	}
	writesCoordinates := req.Order.Customer.Lat != nil || req.Order.Customer.Lng != nil
	if req.Order.OrderType != models.OrderTypeDelivery && !writesCoordinates {
		return
	}
	err := dbutils.Isolated(dbutils.WithSavepoints(ctx), func() error {
		_, err := deliveryzone.RefreshCustomerZone(ctx, r.database, req.MerchantID, customerID)
		return err
	})
	if err != nil {
		logger.FromContext(ctx).Warn("delivery zone not refreshed",
			zap.String("merchant_id", req.MerchantID), zap.String("customer_id", customerID), zap.Error(err))
	}
}

func (r *OrdersLifeCycleRepository) validateProductAvailability(ctx context.Context, req *models.RequestObject) ([]string, error) {
	db := dbx.GetDB(ctx, r.database)

	if len(req.Order.Products) == 0 {
		return nil, nil
	}

	// Build product IDs and placeholders
	ids := make([]interface{}, 0, len(req.Order.Products))
	placeholders := make([]string, 0, len(req.Order.Products))

	for _, p := range req.Order.Products {
		ids = append(ids, p.ProductID)
		placeholders = append(placeholders, "?")
	}

	// JOIN placeholders: "?, ?, ?, ?"
	inClause := strings.Join(placeholders, ", ")

	// MySQL-compatible query
	query := fmt.Sprintf(`
        SELECT DISTINCT p.product_id
        FROM products p
        LEFT JOIN (
            SELECT DISTINCT r.product_id
            FROM requires rq
            INNER JOIN recipes r ON r.recipe_id = rq.recipe_id
            INNER JOIN components c
                   ON rq.component_id = c.component_id
                  AND c.status IN ('0','out_of_stock','not_available')
                  AND rq.enabled = TRUE
        ) a ON a.product_id = p.product_id
        WHERE p.product_id IN (%s)
          AND (CASE WHEN a.product_id IS NOT NULL THEN 'out_of_stock' ELSE p.status END) = 'out_of_stock'
    `, inClause)

	rows, err := db.QueryContext(ctx, query, ids...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var blocked []string
	for rows.Next() {
		var productID string
		if err := rows.Scan(&productID); err != nil {
			return nil, err
		}
		blocked = append(blocked, productID)
	}

	return blocked, rows.Err()
}

func (r *OrdersLifeCycleRepository) UpdateOrder(ctx context.Context, req *models.RequestObject) error {
	log := logger.FromContext(ctx)
	db := dbx.GetDB(ctx, r.database)

	if len(req.Order.Products) == 0 {
		return models.ErrCartEmpty
	}

	// Avant toute lecture des order_item_id (récompenses, lignes retirées,
	// upsert) : une ligne en double devient une ligne nouvelle.
	if dups := detachDuplicateOrderItemIDs(req.Order.Products); len(dups) > 0 {
		log.Warn("update with duplicated order_item_id: extra lines inserted as new lines",
			zap.String("order_id", *req.Order.OrderID), zap.Strings("order_item_ids", dups))
		userID := ""
		if req.Order.CreatedBy != nil {
			userID = *req.Order.CreatedBy
		}
		diagnostics.Record(ctx, diagnostics.Event{
			Kind: DiagnosticOrderDuplicateLineID, Severity: diagnostics.SeverityWarn,
			MerchantID: req.MerchantID, UserID: userID,
			SubjectType: "order", SubjectID: *req.Order.OrderID,
			Data: map[string]any{"order_item_ids": dups, "lines": len(req.Order.Products)},
		})
	}

	customerID := requestCustomerID(req)
	if customerID == "" {
		var err error
		if customerID, err = r.orderCustomerID(ctx, req.MerchantID, *req.Order.OrderID); err != nil {
			return fmt.Errorf("read order customer: %w", err)
		}
	}
	// Récompenses portées par les lignes avant la modification : seules
	// celles-là peuvent être rendues si plus aucune ligne ne les porte.
	rewardsOnLines, err := r.orderLineRewardIDs(ctx, *req.Order.OrderID)
	if err != nil {
		return fmt.Errorf("read order line rewards: %w", err)
	}
	if err := r.resolveLineDiscounts(ctx, req.MerchantID, req.Order.OrderID, customerID, req.Order.Products); err != nil {
		return err
	}

	// 2. Suppression des items retirés du panier et de tous leurs sous-éléments.
	//
	// STRATÉGIE : On calcule l'ensemble des order_item_id EXISTANTS envoyés dans le payload
	// (les nouveaux produits n'ont pas d'order_item_id). Tous les orderitems de cette commande
	// qui NE sont PAS dans cette liste sont considérés comme supprimés et doivent être retirés
	// de la DB, y compris leurs extras / withouts / configurations associés.
	if err := r.deleteRemovedOrderItems(ctx, req); err != nil {
		return fmt.Errorf("delete removed items failed: %w", err)
	}

	// Préparation des slices pour les Batch Inserts (évite les requêtes individuelles dans la boucle)
	var (
		extrasArgs    []interface{}
		withoutsArgs  []interface{}
		configsArgs   []interface{}
		customersArgs []interface{}
		// Options dont le prix nul a été remplacé par celui du catalogue
		// (mesure de H4, voir recordDefaultedOptionPrices).
		defaultedPrices []defaultedOptionPrice
	)

	// 3. Traitement des produits (boucle principale)
	//
	// Pour chaque produit du payload :
	//   - S'il a un order_item_id  → produit EXISTANT : on met à jour la quantité/prix (UPSERT)
	//     puis on supprime + réinsère ses sous-éléments (extras, withouts, configs).
	//   - S'il n'a pas d'order_item_id → produit NOUVEAU : on l'insère et on récupère son ID généré.
	// order_item_id est un integer identity : Postgres refuse une valeur
	// explicite sans OVERRIDING SYSTEM VALUE, et un id NULL n'est upsertable
	// dans aucun dialecte — les deux chemins (item existant / nouveau) sont
	// donc séparés côté PG, à comportement identique.
	upsertItemQuery := `
		INSERT INTO orderitems (order_item_id, order_id, product_id, merchant_id, quantity, discount_id, reward_id, reward_discount, base_price, price, delay_id, is_upsell, cost_price_unit, cost_price_reason, ordered_on)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, UTC_TIMESTAMP())
		ON DUPLICATE KEY UPDATE
			-- Remet isDistributed et le statut de production à zéro seulement si la
			-- quantité distribuée ne correspond plus à la nouvelle quantité commandée
			-- (ex: un serveur recommande un plat déjà partiellement servi) : la ligne
			-- redevient à produire pour la quantité restante.
			isDistributed = CASE WHEN distributed_quantity = VALUES(quantity) THEN isDistributed ELSE 0 END,
			production_status = CASE WHEN distributed_quantity = VALUES(quantity) THEN production_status ELSE 'CREATION' END,
			production_status_done_quantity = CASE WHEN distributed_quantity = VALUES(quantity) THEN production_status_done_quantity ELSE 0 END,
			quantity        = VALUES(quantity),
			base_price      = VALUES(base_price),
			price           = VALUES(price),
			discount_id     = VALUES(discount_id),
			reward_id       = VALUES(reward_id),
			reward_discount = VALUES(reward_discount),
			delay_id        = VALUES(delay_id),
			is_upsell       = VALUES(is_upsell),
			cost_price_unit   = VALUES(cost_price_unit),
			cost_price_reason = VALUES(cost_price_reason),
			ordered_on      = VALUES(ordered_on)`
	insertItemQuery := `
		INSERT INTO orderitems (order_id, product_id, merchant_id, quantity, discount_id, reward_id, reward_discount, base_price, price, delay_id, is_upsell, cost_price_unit, cost_price_reason, course, ordered_on)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ` + dbx.UTCNow() + `)`
	if dbx.ActiveDialect() == dbx.Postgres {
		upsertItemQuery = `
		INSERT INTO orderitems (order_item_id, order_id, product_id, merchant_id, quantity, discount_id, reward_id, reward_discount, base_price, price, delay_id, is_upsell, cost_price_unit, cost_price_reason, ordered_on)
		OVERRIDING SYSTEM VALUE
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, now())
		ON CONFLICT (order_item_id, order_id, product_id) DO UPDATE SET
			isDistributed = CASE WHEN orderitems.distributed_quantity = EXCLUDED.quantity THEN orderitems.isDistributed ELSE FALSE END,
			production_status = CASE WHEN orderitems.distributed_quantity = EXCLUDED.quantity THEN orderitems.production_status ELSE 'CREATION' END,
			production_status_done_quantity = CASE WHEN orderitems.distributed_quantity = EXCLUDED.quantity THEN orderitems.production_status_done_quantity ELSE 0 END,
			quantity        = EXCLUDED.quantity,
			base_price      = EXCLUDED.base_price,
			price           = EXCLUDED.price,
			discount_id     = EXCLUDED.discount_id,
			reward_id       = EXCLUDED.reward_id,
			reward_discount = EXCLUDED.reward_discount,
			delay_id        = EXCLUDED.delay_id,
			is_upsell       = EXCLUDED.is_upsell,
			cost_price_unit   = EXCLUDED.cost_price_unit,
			cost_price_reason = EXCLUDED.cost_price_reason,
			ordered_on      = EXCLUDED.ordered_on`
	}

	for i := range req.Order.Products {
		p := &req.Order.Products[i]

		// ── A. Upsert de l'item principal ─────────────────────────────────────────
		// Calcular le prix final : si discounted_price est fourni, l'utiliser, sinon utiliser price
		finalPrice := p.Price
		if p.DiscountedPrice != nil {
			finalPrice = *p.DiscountedPrice
		}

		// Recalculé à chaque écriture de la ligne (insert ou upsert), comme
		// price/base_price : la commande reste ouverte tant qu'elle n'est pas
		// payée/fermée, donc une modification de quantité/produit ici est
		// encore "la vente" au sens du lot B2, pas une réécriture a posteriori.
		costPriceUnit, costPriceReason := r.resolveOrderItemCost(ctx, req.MerchantID, p.ProductID, selectedOptionsOf(p.Config))

		if p.OrderItemID == nil {
			// Nouveau produit : insertion simple, ID auto-généré récupéré
			// (RETURNING côté PG, LastInsertId côté MySQL).
			newID, err := db.InsertReturningID(ctx, insertItemQuery, "order_item_id",
				req.Order.OrderID, p.ProductID, req.MerchantID,
				p.Quantity, p.DiscountID, p.RewardID, rewardDiscountOf(p), p.Price, finalPrice, p.DelayID, p.IsUpsell, costPriceUnit, costPriceReason,
				courseForInsert(&req.Order, p))
			if err != nil {
				return fmt.Errorf("product insert failed (product_id=%s): %w", p.ProductID, err)
			}
			if newID == 0 {
				return fmt.Errorf("unexpected: generated id is 0 for product_id=%s", p.ProductID)
			}
			p.OrderItemID = helpers.Int64ToStringPtr(newID)
		} else {
			if _, err := db.ExecContext(ctx, upsertItemQuery,
				p.OrderItemID, req.Order.OrderID, p.ProductID, req.MerchantID,
				p.Quantity, p.DiscountID, p.RewardID, rewardDiscountOf(p), p.Price, finalPrice, p.DelayID, p.IsUpsell, costPriceUnit, costPriceReason); err != nil {
				return fmt.Errorf("product upsert failed (product_id=%s): %w", p.ProductID, err)
			}
		}

		r.upsertOrderItemDiscountRedemption(ctx, *req.Order.OrderID, *p.OrderItemID, req.MerchantID, p.DiscountID, p.Price, finalPrice+rewardDiscountOf(p))

		// ── C. Nettoyage des sous-éléments de cet item ───────────────────────────
		// On supprime systématiquement extras / withouts / configs ET le commentaire
		// produit avant de les réinsérer selon l'état exact du payload.
		// Cela garantit qu'aucun résidu ne subsiste en base.
		for _, q := range []string{
			"DELETE FROM extra WHERE order_item_id = ?",
			"DELETE FROM without WHERE order_item_id = ?",
			"DELETE FROM order_item_configuration WHERE order_item_id = ?",
			// Supprime le commentaire lié à cet item (s'il existe) pour le réinsérer
			// proprement ci-dessous — ou le laisser absent si le payload n'en fournit pas.
			"DELETE FROM order_comments WHERE order_item_id = ?",
		} {
			if _, err := db.ExecContext(ctx, q, p.OrderItemID); err != nil {
				return fmt.Errorf("cleaning sub-items failed for order_item_id=%s: %w", *p.OrderItemID, err)
			}
		}

		// ── D. Commentaire de l'item ─────────────────────────────────────────────
		// Le DELETE ci-dessus a déjà nettoyé l'éventuel ancien commentaire.
		// On réinsère uniquement si le payload en fournit un.
		if p.Comment != nil && p.Comment.Content != "" {
			item := &models.OrderItemInsert{
				OrderID:     *req.Order.OrderID,
				OrderItemID: p.OrderItemID, // garanti non-nil à ce stade
				ProductID:   p.ProductID,
				MerchantID:  req.MerchantID,
				Quantity:    p.Quantity,
				DiscountID:  p.DiscountID,
				Price:       p.Price,
				DelayID:     p.DelayID,
				CreatedBy:   *req.Order.CreatedBy,
				Comment:     &p.Comment.Content,
			}
			if err := r.insertOrderItemComment(ctx, item); err != nil {
				// Non bloquant : on logue mais on ne fait pas échouer la transaction
				log.Warn("insertOrderItemComment failed", zap.String("order_item_id", *p.OrderItemID), zap.Error(err))
			}
		}

		// ── E. Accumulation des sous-éléments pour Batch Insert ──────────────────
		// On accumule TOUTES les valeurs dans des slices plates :
		// chaque groupe de N valeurs correspond à une ligne INSERT.

		// Extras (suppléments payants) — coûts résolus par ligne (pas de batch
		// pleine commande ici : UpdateOrder édite typiquement 1-2 lignes à la
		// fois, même asymmetrie que resolveOrderItemCost ci-dessus). Quantité
		// toujours 1 : voir insertExtrasWithoutsConfigs pour pourquoi.
		if len(p.Extra) > 0 {
			extraComponentIDs := make([]string, 0, len(p.Extra))
			for _, e := range p.Extra {
				extraComponentIDs = append(extraComponentIDs, e.ComponentID)
			}
			extraCosts := r.resolveExtraCostsBatch(ctx, req.MerchantID, extraComponentIDs)
			for _, e := range p.Extra {
				costPriceUnit, costPriceReason := freezeExtraCost(extraCosts, e.ComponentID, 1)
				extrasArgs = append(extrasArgs, p.OrderItemID, req.Order.OrderID, e.ComponentID, p.ProductID, req.MerchantID, e.Price, costPriceUnit, costPriceReason)
			}
		}

		// Withouts (exclusions d'ingrédients)
		for _, w := range p.Without {
			withoutsArgs = append(withoutsArgs, p.OrderItemID, req.Order.OrderID, w.ComponentID, p.ProductID, req.MerchantID)
		}

		// Configurations (options de personnalisation) — coûts résolus par
		// ligne, même raison que pour les extras ci-dessus.
		if p.Config != nil {
			var configOptionIDs []string
			for _, attr := range p.Config.Attributes {
				for _, opt := range attr.Options {
					configOptionIDs = append(configOptionIDs, opt.ID)
				}
			}
			lineOptionCosts := r.resolveOptionCostsBatch(ctx, req.MerchantID, configOptionIDs)
			for _, attr := range p.Config.Attributes {
				for _, opt := range attr.Options {
					costPriceUnit, costPriceReason := freezeOptionCost(lineOptionCosts, opt.ID, opt.Quantity)
					extraPrice := freezeOptionPrice(lineOptionCosts, req.Order.Brand, opt.ID, opt.ExtraPrice)
					if d, ok := optionPriceDefaulted(lineOptionCosts, req.Order.Brand, opt.ID, opt.ExtraPrice); ok {
						defaultedPrices = append(defaultedPrices, d)
					}
					configsArgs = append(configsArgs, p.OrderItemID, attr.ID, opt.ID, opt.Quantity, costPriceUnit, costPriceReason, extraPrice)
				}
			}
		}

		// Customers (session partagée) — décommentez si la fonctionnalité est activée
		// for _, c := range p.Customers {
		// 	customersArgs = append(customersArgs, c.UserCode, p.OrderItemID, c.Quantity)
		// }
	}

	recordDefaultedOptionPrices(ctx, req, consistencyStageUpdate, defaultedPrices)

	// 4. Batch Inserts des sous-éléments
	//
	// On génère une seule requête multi-valeurs par table, ce qui est significativement
	// plus rapide que N requêtes individuelles (1 aller-retour réseau au lieu de N).

	if len(extrasArgs) > 0 {
		if err := r.bulkInsert(ctx,
			"INSERT INTO extra (order_item_id, order_id, component_id, product_id, merchant_id, price, cost_price_unit, cost_price_reason) VALUES",
			8, extrasArgs); err != nil {
			return fmt.Errorf("bulk insert extras failed: %w", err)
		}
	}
	if len(withoutsArgs) > 0 {
		if err := r.bulkInsert(ctx,
			"INSERT INTO without (order_item_id, order_id, component_id, product_id, merchant_id) VALUES",
			5, withoutsArgs); err != nil {
			return fmt.Errorf("bulk insert withouts failed: %w", err)
		}
	}
	if len(configsArgs) > 0 {
		if err := r.bulkInsert(ctx,
			"INSERT INTO order_item_configuration (order_item_id, configuration_attribute_id, configuration_attribute_option_id, quantity, cost_price_unit, cost_price_reason, extra_price) VALUES",
			7, configsArgs); err != nil {
			return fmt.Errorf("bulk insert configs failed: %w", err)
		}
	}
	if len(customersArgs) > 0 {
		if err := r.bulkInsertWithSuffix(ctx,
			"INSERT INTO session_orderitem (user_code, order_item_id, quantity) VALUES",
			" ON DUPLICATE KEY UPDATE quantity=VALUES(quantity)",
			3, customersArgs); err != nil {
			return fmt.Errorf("bulk insert session_orderitem failed: %w", err)
		}
	}

	// 5. Calcul du temps estimé de préparation (si non fourni dans le payload)
	estimatedReady := req.Order.EstimatedReady
	if estimatedReady == "" {
		est, err := r.ComputeEstimatedReady(ctx, req.MerchantID, len(req.Order.Products))
		if err != nil {
			// Non bloquant : la commande peut être sauvegardée sans temps estimé
			log.Warn("ComputeEstimatedReady warning", zap.Error(err))
		}
		if est != "" {
			estimatedReady = est
			// Voir le même garde-fou dans CreateOrder : une valeur auto-calculée
			// ne peut pas représenter un choix de créneau client/staff.
			req.Order.IsScheduled = false
		}
	}
	req.Order.EstimatedReady = estimatedReady

	// 6. Upsert du client (si fourni)
	if req.Order.Customer != nil {
		customerID, err := r.upsertCustomer(ctx, req)
		if err != nil {
			return fmt.Errorf("upsert customer failed: %w", err)
		}
		req.Order.Customer.CustomerID = customerID
	}

	// 7. Mise à jour de la commande principale (prix, type, etc.)
	//
	// TTC/HT/TVA ne sont PAS recalculés ici : computeOrderTotals est appelé en
	// amont, dans PrepareUpdateOrder (service.go) — seul point d'entrée du
	// flux POS. Cette fonction est aussi appelée directement par Kiosk,
	// ScanNOrder et les webhooks Uber Eats/Deliveroo, qui doivent conserver
	// leur propre TTC/HT/TVA (cf. docs/decisions.md, restriction au POS).
	if err := r.updateOrderBase(ctx, req); err != nil {
		return fmt.Errorf("update order base failed: %w", err)
	}

	// Après updateOrderBase : le type de commande (dont dépend le taux) vient
	// d'être écrit. Bloquant, cf. CreateOrder.
	if err := r.freezeOrderVAT(ctx, *req.Order.OrderID); err != nil {
		return fmt.Errorf("freeze order VAT failed: %w", err)
	}

	// 8. Gestion des emplacements (table, salle…)
	// On supprime et réinsère entièrement pour refléter fidèlement le payload.
	if _, err := db.ExecContext(ctx, "DELETE FROM order_location WHERE order_id = ?", req.Order.OrderID); err != nil {
		return fmt.Errorf("delete order_location failed: %w", err)
	}
	if len(req.Order.Locations) > 0 {
		var locArgs []interface{}
		for _, loc := range req.Order.Locations {
			locArgs = append(locArgs, req.Order.OrderID, loc.LocationID)
		}
		if err := r.bulkInsert(ctx, "INSERT INTO order_location(order_id, location_id) VALUES", 2, locArgs); err != nil {
			return fmt.Errorf("bulk insert order_location failed: %w", err)
		}
	}

	// 9. Suites (seulement si le client les gère, cf. models.OrderRequest.Courses).
	// Après les lignes : les nouvelles ont reçu leur suite à l'insertion, les
	// existantes en changent ici si leur suite est encore en attente. Hors sur
	// place, la commande perd ses suites : tout part tout de suite.
	if usesCourses(&req.Order) {
		if req.Order.OrderType != orderTypeIn {
			if err := r.clearOrderCourses(ctx, *req.Order.OrderID); err != nil {
				return err
			}
		} else {
			if err := r.writeOrderItemCourses(ctx, *req.Order.OrderID, req.Order.Products); err != nil {
				return err
			}
			updatedBy := ""
			if req.Order.CreatedBy != nil {
				updatedBy = *req.Order.CreatedBy
			}
			if err := r.SyncOrderCourses(ctx, req.MerchantID, *req.Order.OrderID, *req.Order.Courses, updatedBy); err != nil {
				return err
			}
		}
	}

	// 10. Récompenses de fidélité : consomme celles des lignes ajoutées, rend
	// celles dont la ligne offerte a été retirée (avant, UpdateOrder ne
	// consommait ni ne rendait rien).
	if err := r.consumeLineRewards(ctx, *req.Order.OrderID, req.Order.Products, true, rewardsOnLines); err != nil {
		return err
	}

	// 11. Commit
	/*
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit failed: %w", err)
		}
	*/

	return nil
}

// rewardDiscountOf : part d'une réduction de fidélité retirée du prix
// unitaire de la ligne (orderitems.reward_discount), 0 sans réduction.
func rewardDiscountOf(p *models.OrderProductPayload) int {
	if p.RewardDiscount == nil || *p.RewardDiscount < 0 {
		return 0
	}
	return *p.RewardDiscount
}

// requestCustomerID : client de la commande tel que l'appelant l'a résolu
// (ScanNOrder par le téléphone, la caisse par sa recherche). Vide pour un
// nouveau client, qui n'a pas de récompense.
func requestCustomerID(req *models.RequestObject) string {
	if req.Order.Customer == nil || req.Order.Customer.CustomerID == nil {
		return ""
	}
	return strings.TrimSpace(*req.Order.Customer.CustomerID)
}

// orderLineRewardIDs : récompenses que portent les lignes enregistrées d'une
// commande (orderitems.reward_id).
func (r *OrdersLifeCycleRepository) orderLineRewardIDs(ctx context.Context, orderID string) ([]string, error) {
	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, `
		SELECT DISTINCT reward_id::text FROM orderitems WHERE order_id = ? AND reward_id IS NOT NULL`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// orderCustomerID lit le client enregistré d'une commande (vide si aucun).
func (r *OrdersLifeCycleRepository) orderCustomerID(ctx context.Context, merchantID, orderID string) (string, error) {
	var customerID sql.NullString
	err := dbx.GetDB(ctx, r.database).QueryRowContext(ctx, `
		SELECT CAST(customer_id AS CHAR(30)) FROM orders WHERE order_id = ? AND merchant_id = ?`,
		orderID, merchantID).Scan(&customerID)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(customerID.String), nil
}

// deleteRemovedOrderItems supprime de la base les orderitems qui ne figurent plus dans le
// payload (produits retirés du panier), ainsi que tous leurs sous-éléments associés
// (extras, withouts, configurations).
//
// Stratégie :
//   - On collecte les order_item_id EXISTANTS présents dans le payload (les nouveaux produits
//     n'en ont pas).
//   - On supprime dans `orderitems` tous les items de cette commande dont l'ID n'est PAS
//     dans cette liste. La suppression en cascade (via les DELETEs explicites ci-dessous)
//     nettoie aussi extra / without / order_item_configuration.
//
// Note : si le payload ne contient AUCUN item existant (mise à jour ne conservant aucun
// ancien produit), on supprime tous les anciens items.
// detachDuplicateOrderItemIDs : deux lignes d'une modification qui portent le
// même order_item_id faisaient deux upserts sur la même ligne, le second
// écrasant le premier (quantité, prix), et les suppléments et options des deux
// allaient sur la ligne restante. Le total envoyé, lui, comptait les deux :
// commandes 42912 (2 pizzas dont une avec supplément, une seule enregistrée)
// et 45696 (5 menus, un seul enregistré), H2 de docs/DIAGNOSTIC_EVENTS.md.
// La caisse produisait ces doublons en modifiant une unité d'une ligne de
// quantité > 1, ou quand le tarif séparait une ligne déjà enregistrée
// (promotion partielle, récompense).
//
// La première occurrence garde la ligne ; les suivantes perdent leur
// identifiant et sont insérées comme lignes nouvelles. Rien n'est refusé : les
// caisses pas encore mises à jour continuent d'envoyer ces doublons.
// Renvoie les identifiants trouvés en double (une fois chacun).
func detachDuplicateOrderItemIDs(products []models.OrderProductPayload) []string {
	seen := make(map[string]bool, len(products))
	reported := map[string]bool{}
	var dups []string
	for i := range products {
		p := &products[i]
		if p.OrderItemID == nil || strings.TrimSpace(*p.OrderItemID) == "" {
			continue
		}
		id := strings.TrimSpace(*p.OrderItemID)
		if !seen[id] {
			seen[id] = true
			continue
		}
		p.OrderItemID = nil
		if !reported[id] {
			reported[id] = true
			dups = append(dups, id)
		}
	}
	return dups
}

func (r *OrdersLifeCycleRepository) deleteRemovedOrderItems(ctx context.Context, req *models.RequestObject) error {
	db := dbx.GetDB(ctx, r.database)

	// Collecte des order_item_id existants fournis dans le payload
	keptIDs := make([]interface{}, 0, len(req.Order.Products))
	for _, p := range req.Order.Products {
		if p.OrderItemID != nil && *p.OrderItemID != "" {
			keptIDs = append(keptIDs, *p.OrderItemID)
		}
	}

	// Requête de suppression des orderitems retirés, avec nettoyage en cascade des sous-tables.
	//
	// On utilise une sous-requête pour identifier les IDs à supprimer, puis on supprime
	// dans chaque sous-table avant de supprimer dans orderitems (contraintes de clé étrangère).
	var (
		whereClause string
		args        []interface{}
	)

	args = append(args, req.Order.OrderID)

	if len(keptIDs) == 0 {
		// Aucun item conservé → on supprime tous les anciens items de cette commande
		whereClause = "WHERE oi.order_id = ?"
	} else {
		// On supprime uniquement les items absents du payload
		placeholders := strings.Repeat(",?", len(keptIDs))[1:] // "?,?,?"
		whereClause = "WHERE oi.order_id = ? AND oi.order_item_id NOT IN (" + placeholders + ")"
		args = append(args, keptIDs...)
	}

	// 1. Récupère les IDs des items à supprimer pour nettoyer les sous-tables.
	//    On le fait en une seule requête SELECT pour éviter de répéter la condition.
	rows, err := db.QueryContext(ctx,
		"SELECT oi.order_item_id FROM orderitems oi "+whereClause,
		args...)
	if err != nil {
		return fmt.Errorf("select removed order_item_ids failed: %w", err)
	}

	var removedIDs []interface{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("scan removed order_item_id failed: %w", err)
		}
		removedIDs = append(removedIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate removed order_item_ids failed: %w", err)
	}

	// Rien à supprimer → on sort immédiatement
	if len(removedIDs) == 0 {
		return nil
	}

	// 2. Nettoyage des sous-tables dans l'ordre (sous-éléments avant l'item parent)
	idPlaceholders := strings.Repeat(",?", len(removedIDs))[1:] // "?,?,?"
	subTables := []string{
		"DELETE FROM extra WHERE order_item_id IN (" + idPlaceholders + ")",
		"DELETE FROM without WHERE order_item_id IN (" + idPlaceholders + ")",
		"DELETE FROM order_item_configuration WHERE order_item_id IN (" + idPlaceholders + ")",
		"DELETE FROM session_orderitem WHERE order_item_id IN (" + idPlaceholders + ")",
		// La liaison commande×remise pointe sur la ligne (clé étrangère sans cascade) :
		// sans cette purge, retirer d'une commande une ligne remisée fait échouer toute la
		// modification en 23503.
		"DELETE FROM discount_redemptions WHERE order_item_id IN (" + idPlaceholders + ")",
		"DELETE FROM order_comments WHERE order_item_id IN (" + idPlaceholders + ")",
	}
	for _, q := range subTables {
		if _, err := db.ExecContext(ctx, q, removedIDs...); err != nil {
			return fmt.Errorf("delete sub-items for removed orderitems failed: %w", err)
		}
	}

	// 3. Suppression des items eux-mêmes
	delItemsQuery := "DELETE FROM orderitems WHERE order_item_id IN (" + idPlaceholders + ")"
	if _, err := db.ExecContext(ctx, delItemsQuery, removedIDs...); err != nil {
		return fmt.Errorf("delete removed orderitems failed: %w", err)
	}

	return nil
}

func (r *OrdersLifeCycleRepository) bulkInsert(ctx context.Context, queryPrefix string, numFields int, args []interface{}) error {
	return r.bulkInsertWithSuffix(ctx, queryPrefix, "", numFields, args)
}

func (r *OrdersLifeCycleRepository) bulkInsertWithSuffix(ctx context.Context, queryPrefix, querySuffix string, numFields int, args []interface{}) error {
	if len(args) == 0 {
		return nil
	}
	db := dbx.GetDB(ctx, r.database)

	numRows := len(args) / numFields
	placeholders := make([]string, 0, numRows)

	rowPlaceholder := "(" + strings.Repeat("?,", numFields)
	rowPlaceholder = rowPlaceholder[:len(rowPlaceholder)-1] + ")"

	for i := 0; i < numRows; i++ {
		placeholders = append(placeholders, rowPlaceholder)
	}

	query := fmt.Sprintf("%s %s %s", queryPrefix, strings.Join(placeholders, ","), querySuffix)

	_, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("bulk insert failed: %w", err)
	}
	return nil
}

// insertOrderBase inserts the orders row and returns orderID and orderNum
func (r *OrdersLifeCycleRepository) insertOrderBase(ctx context.Context, req *models.RequestObject) (orderID string, err error) {
	db := dbx.GetDB(ctx, r.database)

	var customer_id *string
	if req.Order.Customer != nil {
		customer_id = req.Order.Customer.CustomerID
	}
	PublicID := helpers.GeneratePrefixedID(helpers.OrderPublicIDPrefix)
	estimatedReady := normalizeEstimatedReady(req.Order.EstimatedReady)
	isScheduled := resolveIsScheduled(req.Order.IsScheduled, estimatedReady)
	deliveryTravelSeconds := r.resolveDeliveryTravelSeconds(ctx, req)
	productionReadyAt, productionReadyManual := resolveRequestProductionReadyAt(ctx, req,
		resolveProductionReadyAt(estimatedReady, isScheduled, deliveryTravelSeconds), nil)
	deliveryArrivalAt := resolveDeliveryArrivalAt(req.Order.OrderType, estimatedReady, isScheduled, deliveryTravelSeconds)
	orderSource := resolveOrderSource(req.Order.Brand, req.Order.CreatedBy)
	// Paiement annoncé : à la création, « absent » et « effacé » donnent le même
	// résultat (NULL).
	_, expectedMOP, expectedTender := resolveExpectedPayment(req.Order.ExpectedPayment)
	// default fields and estimated_ready handling simplified: use UTC_TIMESTAMP equivalent in SQL
	lastID, err := db.InsertReturningID(ctx, `
		INSERT INTO orders(public_id, brand, brand_order_id, brand_order_num, cash_register_id, merchant_id, customer_id, order_num, price, TVA, HT, merchant_approval, scheduled, creation_date,
		                   last_update, responsible, created_by, delivery_fees, estimated_ready, delivery_travel_seconds, production_ready_at, production_ready_manual, delivery_arrival_at, use_customer_temporary_address,
		                   brand_status, order_type, places_settings, pager_number, fulfillment_type, isPaid, brand_store_id, order_source, expected_mop, expected_tender_amount)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, `+dbx.UTCNow()+`, `+dbx.UTCNow()+`, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"order_id",
		PublicID, req.Order.Brand, req.Order.BrandOrderID, req.Order.BrandOrderNum, req.Order.CashRegisterId, req.MerchantID, customer_id, req.Order.OrderNum, req.Order.TTC, req.Order.TVA, req.Order.HT,
		req.Order.MerchantApproval, isScheduled,
		olcResponsible(req.Order.Responsible), req.Order.CreatedBy, req.Order.DeliveryFees, estimatedReady, deliveryTravelSeconds, productionReadyAt, productionReadyManual, deliveryArrivalAt,
		req.Order.UseCustomerTemporaryAddress, req.Order.BrandStatus, req.Order.OrderType, req.Order.PlacesSettings, req.Order.PagerNumber, req.Order.FulfillmentType, req.Order.IsPaid,
		req.Order.BrandStoreID, orderSource, expectedMOP, expectedTender,
	)
	if err != nil {
		return "no_order_created", err
	}
	req.Order.OrderID = helpers.Int64ToStringPtr(lastID)
	req.Order.PublicID = &PublicID

	if resolveOrderComment(&req.Order) != nil {
		err = dbutils.Isolated(ctx, func() error { return r.insertOrderComment(ctx, req) })

		if err != nil {
			logger.FromContext(ctx).Error(err.Error())
		}
	}

	return strconv.FormatInt(lastID, 10), nil
}

// GetNextOrderNum returns the next order_num following the PHP behaviour:
// - if last order_num is 99 or null -> return 1
// - otherwise last + 1
func (r *OrdersLifeCycleRepository) GetNextOrderNum(ctx context.Context, merchantID string) (string, error) {
	db := dbx.GetDB(ctx, r.database)
	var last sql.NullInt64

	err := db.QueryRowContext(ctx, `
		SELECT order_num
		FROM orders
		WHERE merchant_id = ?
		ORDER BY order_id DESC
		LIMIT 1
		`, merchantID).Scan(&last)

	// Toute erreur SQL sauf "aucune ligne"
	if err != nil && err != sql.ErrNoRows {
		return "1", err
	}

	// Si aucune commande trouvée → première valeur
	if !last.Valid {
		return "1", nil
	}

	// Cas spécifique si dernier = 99
	if last.Int64 == 99 {
		return "1", nil
	}

	// Valeur par défaut : incrémenter et convertir en string
	return strconv.FormatInt(last.Int64+1, 10), nil
}

func (r *OrdersLifeCycleRepository) ComputeEstimatedReady(ctx context.Context, merchantID string, productsCount int) (string, error) {
	// Comme avec l'ancien CALL, toute erreur SQL est avalée : estimated_ready
	// reste simplement vide.
	seconds, found, err := distributiontime.EstimatedSeconds(ctx, r.database, merchantID, productsCount)
	if err != nil || !found || seconds <= 0 {
		return "", nil
	}

	t := time.Now().UTC().Add(time.Duration(seconds) * time.Second)
	return t.Format(time.RFC3339), nil
}

// setOrderDefaults applique les règles métier par défaut (équivalent du bloc PHP)
func (r *OrdersLifeCycleRepository) setOrderDefaults(ctx context.Context, req *models.RequestObject) {
	//log := logger.FromContext(ctx)
	/*
		AJOUTER LES VALEURS PAR DEFAUT ICI

		// INSERT ORDER
		// Default values
		$order_object->order->is_scheduled = isset($order_object->order->is_scheduled) && $order_object->order->is_scheduled ? "1" : "0";
		$order_object->order->places_settings = $order_object->order->places_settings ?? 0;

	*/

	if req.Order.MerchantApproval == "" {
		req.Order.MerchantApproval = "ACCEPTED"
	}

	defaultFulfillmentType := "DELIVERY_BY_RESTAURANT"
	if req.Order.FulfillmentType == nil {
		req.Order.FulfillmentType = &defaultFulfillmentType
	} else if *req.Order.FulfillmentType == "" {
		req.Order.FulfillmentType = &defaultFulfillmentType
	}

	if req.Order.Brand == "" {
		req.Order.Brand = models.BrandWelloResto
	}

	// « Payée » ne se déduit plus des paiements annoncés dans la requête : ils
	// sont insérés après la commande (insertPayments) et peuvent échouer
	// (verrou fiscal, débit de compte client refusé…), ce qui laissait une
	// commande payée sans aucun paiement (commande 54523). AddPaymentAndReturnID
	// recalcule isPaid à partir des paiements réellement enregistrés ; seule une
	// commande à 0 € est payée d'emblée.
	req.Order.IsPaid = req.Order.TTC <= 0

	// PHP: $brand_status = ... ?? (($online_payment) ? "ONLINE_PAYMENT_PENDING" : "PENDING");
	if req.Order.BrandStatus == "" {
		// Note : Assure-toi que le champ OnlinePayment existe bien dans ton modèle Go
		if req.Order.OnlinePayment {
			req.Order.BrandStatus = "ONLINE_PAYMENT_PENDING"
		} else {
			req.Order.BrandStatus = "PENDING"
		}
	}

	//TODO
	// PHP: places_settings = ... ?? 0;
	// En Go, un int est par défaut à 0. Cette ligne est implicite,
	// mais on peut la garder si places_settings est un pointeur (*int).

	//TODO
	// PHP: is_scheduled = ... ? "1" : "0";
	// En Go, le booléen est "false" par défaut.
	// Le driver SQL convertira automatiquement le bool true/false en 1/0 (TINYINT) pour MySQL.
}

func normalizeEstimatedReady(value string) interface{} {
	if value == "" {
		return nil
	}

	// ISO 8601 (ex: "2026-04-26T18:00:00Z" ou "2026-04-26T20:00:00+02:00")
	// Format actuel — à conserver une fois la migration terminée.
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t.UTC()
	}

	// TODO: supprimer ce bloc une fois que tous les clients envoient de l'ISO 8601.
	// Unix timestamp (ex: "1777235400") — ancienne version.
	if unix, err := strconv.ParseInt(value, 10, 64); err == nil && unix > 1_000_000_000 {
		return time.Unix(unix, 0).UTC()
	}

	// Format non reconnu : on rejette plutôt que de laisser MySQL deviner la timezone.
	return nil
}

// resolveIsScheduled empêche l'état incohérent scheduled=true sans estimated_ready
// exploitable : sans date, l'app (OrderDto.scheduleDateTime) ne peut afficher la
// commande ni dans la liste principale ni dans la bannière programmée, elle
// devient invisible en production. On force donc scheduled=false dans ce cas.
func resolveIsScheduled(isScheduled bool, estimatedReady interface{}) bool {
	if isScheduled && estimatedReady == nil {
		return false
	}
	return isScheduled
}

// resolveDeliveryTravelSeconds returns the travel-time estimate to persist
// alongside estimated_ready. The POS (Google Maps) and ScanNOrder (OSRM)
// clients already compute this live when a delivery address is entered and
// send it in the payload — this function is only a fallback: when a delivery
// order has an address but the client didn't provide a value (older app
// version, failed live call, address added via a flow that doesn't recompute
// it), it falls back to the merchant's rolling average rather than silently
// storing nil, which would make the production deadline default back to the
// raw (wrong) estimated_ready. Non-delivery orders and delivery orders
// without an address get nil (no travel leg to subtract).
func (r *OrdersLifeCycleRepository) resolveDeliveryTravelSeconds(ctx context.Context, req *models.RequestObject) *int {
	// Le type de commande gagne toujours : un client qui n'a pas vidé son état
	// local (adresse saisie puis commande repassée en emporter/sur place, par
	// exemple) ne doit jamais faire persister un travel time pour un ordre non
	// livré.
	if req.Order.OrderType != models.OrderTypeDelivery {
		return nil
	}
	if req.Order.DeliveryTravelSeconds != nil {
		return req.Order.DeliveryTravelSeconds
	}
	if req.Order.Customer == nil || req.Order.Customer.Address == nil || *req.Order.Customer.Address == "" {
		return nil
	}
	seconds, found, err := deliverytime.AverageSeconds(ctx, r.database, req.MerchantID)
	if err != nil || !found {
		return nil
	}
	return &seconds
}

// resolveProductionReadyAt calcule la deadline cuisine, renseignée pour
// toute commande (livraison ou non) : estimated_ready est la date de
// livraison promise (heure choisie par le client/staff, livreur à la porte)
// pour une commande programmée, donc la deadline cuisine réelle est plus tôt
// de la durée du trajet ; pour une commande non programmée, estimated_ready
// EST déjà la deadline cuisine (ComputeEstimatedReady ne calcule que le temps
// de prépa, sans trajet) — aucun ajustement à faire. Repli sur estimated_ready
// tel quel si programmée mais trajet pas encore connu (commande non-livrée,
// ou adresse sans moyenne merchant disponible) : c'est la meilleure valeur
// disponible, jamais nil tant qu'une date existe.
//
// Commande programmée : on retire aussi platingBuffer (mise en assiette,
// packaging, préparation de la livraison), identique pour toutes — le trajet
// ne les contient pas. Commande non programmée : inchangée (estimated_ready y
// est déjà le temps de préparation, pas une promesse à rattraper).
func resolveProductionReadyAt(estimatedReady interface{}, scheduled bool, travelSeconds *int) interface{} {
	t, ok := estimatedReady.(time.Time)
	if !ok {
		return nil
	}
	if !scheduled {
		return t
	}
	t = t.Add(-platingBuffer)
	if travelSeconds != nil {
		t = t.Add(-time.Duration(*travelSeconds) * time.Second)
	}
	return t
}

// resolveDeliveryArrivalAt calcule l'heure d'arrivée livreur estimée,
// uniquement pour les commandes livraison (nil sinon — un NULL qui signifie
// "pas de livraison", pas une donnée manquante). Pour une commande
// programmée, estimated_ready EST par définition cette heure (le client/staff
// l'a choisie comme heure de livraison). Pour une commande non programmée,
// c'est estimated_ready (temps cuisine auto-calculé) + le trajet ; nil si le
// trajet n'est pas encore connu (rien de fiable à afficher).
func resolveDeliveryArrivalAt(orderType string, estimatedReady interface{}, scheduled bool, travelSeconds *int) interface{} {
	if orderType != models.OrderTypeDelivery {
		return nil
	}
	t, ok := estimatedReady.(time.Time)
	if !ok {
		return nil
	}
	if scheduled {
		return t
	}
	if travelSeconds == nil {
		return nil
	}
	return t.Add(time.Duration(*travelSeconds) * time.Second)
}

// IsCashRegisterRequiredForOrdering checks merchant parameter cash_register_required_for_ordering == 1
func (r *OrdersLifeCycleRepository) IsCashRegisterRequiredForOrdering(ctx context.Context, merchantID string) (bool, error) {
	db := dbx.GetDB(ctx, r.database)
	var required sql.NullString
	err := db.QueryRowContext(ctx, `
		SELECT mp.cash_register_required_for_ordering
		FROM merchant_parameters mp
		WHERE mp.merchant_id = ? LIMIT 1
		`, merchantID).Scan(&required)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		log := logger.FromContext(ctx)
		log.Error("IsCashRegisterRequiredForOrdering query failed", zap.Error(err))
		return false, err
	}
	// DB may store '1' as string or tinyint -> be permissive
	if required.Valid && (required.String == "1" || required.String == "true") {
		return true, nil
	}
	return false, nil
}

// insertOrderCommentinsertOrderItemComment inserts the order items comments
func (r *OrdersLifeCycleRepository) insertOrderItemComment(ctx context.Context, item *models.OrderItemInsert) error {
	db := dbx.GetDB(ctx, r.database)

	if item.Comment == nil {
		return nil
	}

	// order_comments n'a qu'une PK auto-incrémentée : l'ancien ON DUPLICATE ne
	// se déclenchait jamais (les appelants suppriment avant de réinsérer) —
	// INSERT simple, comportement identique.
	_, err := db.ExecContext(ctx, `
		INSERT INTO order_comments(order_id, order_item_id, user_id, content, creation_date)
		VALUES (?,?, ?,?,`+dbx.UTCNow()+`)`,
		item.OrderID, item.OrderItemID, item.CreatedBy, item.Comment,
	)
	return err
}

// insertOrderComment inserts the orders comments
func (r *OrdersLifeCycleRepository) insertOrderComment(ctx context.Context, req *models.RequestObject) (err error) {
	db := dbx.GetDB(ctx, r.database)

	resolvedComment := resolveOrderComment(&req.Order)
	if resolvedComment == nil {
		return nil
	}
	// default fields and estimated_ready handling simplified: use UTC_TIMESTAMP equivalent in SQL
	// Même clause ON DUPLICATE morte que insertOrderItemComment — INSERT simple.
	_, err = db.ExecContext(ctx, `
		INSERT INTO order_comments(order_id, user_id, content, creation_date)
		VALUES (?,?,?,`+dbx.UTCNow()+`)`,
		req.Order.OrderID, req.Order.CreatedBy, resolvedComment,
	)
	if err != nil {
		return err
	}
	return nil
}

func resolveOrderComment(order *models.OrderRequest) *string {
	if order.Comment == nil {
		return nil
	}

	content := strings.TrimSpace(*order.Comment)
	if content == "" {
		return nil
	}

	return &content
}

// updateOrderBase inserts the orders row and returns orderID and orderNum
func (r *OrdersLifeCycleRepository) updateOrderBase(ctx context.Context, req *models.RequestObject) (err error) {
	db := dbx.GetDB(ctx, r.database)

	var customerID *string
	if req.Order.Customer != nil {
		customerID = req.Order.Customer.CustomerID
	}

	estimatedReady := normalizeEstimatedReady(req.Order.EstimatedReady)
	isScheduled := resolveIsScheduled(req.Order.IsScheduled, estimatedReady)
	deliveryTravelSeconds := r.resolveDeliveryTravelSeconds(ctx, req)
	// Heure cuisine manuelle déjà enregistrée : gardée si le payload ne la
	// mentionne pas (caisse d'une version antérieure, borne, Scan&Order),
	// tant qu'elle reste cohérente avec la nouvelle heure calculée.
	existingManual, err := r.existingManualProductionReadyAt(ctx, req.Order.OrderID)
	if err != nil {
		return err
	}
	productionReadyAt, productionReadyManual := resolveRequestProductionReadyAt(ctx, req,
		resolveProductionReadyAt(estimatedReady, isScheduled, deliveryTravelSeconds), existingManual)
	deliveryArrivalAt := resolveDeliveryArrivalAt(req.Order.OrderType, estimatedReady, isScheduled, deliveryTravelSeconds)

	// Paiement annoncé : réécrit seulement si le payload le mentionne (champ
	// absent = annonce enregistrée conservée, cf. OrderRequest.ExpectedPayment).
	expectedSQL := ""
	var expectedArgs []interface{}
	if write, expectedMOP, expectedTender := resolveExpectedPayment(req.Order.ExpectedPayment); write {
		expectedSQL = ", expected_mop = ?, expected_tender_amount = ?"
		expectedArgs = []interface{}{expectedMOP, expectedTender}
	}

	// default fields and estimated_ready handling simplified: use UTC_TIMESTAMP equivalent in SQL
	args := []interface{}{
		req.Order.TTC,
		req.Order.TVA,
		req.Order.HT,
		req.Order.DeliveryFees,
		req.Order.UseCustomerTemporaryAddress,
		req.Order.OrderType,
		isScheduled,
		estimatedReady,
		deliveryTravelSeconds,
		productionReadyAt,
		productionReadyManual,
		deliveryArrivalAt,
		req.Order.PlacesSettings,
		customerID,
	}
	args = append(args, expectedArgs...)
	args = append(args, req.Order.OrderID)
	_, err = db.ExecContext(ctx, `
		UPDATE orders
			SET
			    price = ?,
			    tva = ?,
			    ht = ?,
				isDistributed = FALSE,
				isPaid = FALSE,
				last_update = `+dbx.UTCNow()+`,
				delivery_fees = ?,
				use_customer_temporary_address = ?,
				order_type = ?,
				scheduled = ?,
				estimated_ready = ?,
				delivery_travel_seconds = ?,
				production_ready_at = ?,
				production_ready_manual = ?,
				delivery_arrival_at = ?,
				places_settings = ?,
				customer_id = ?`+expectedSQL+`
			WHERE order_id = ?`,
		args...,
	)
	if err != nil {
		return err
	}

	// Commentaire de commande : on supprime systématiquement l'ancien puis on réinsère
	// uniquement si le payload en fournit un. Cela permet de supprimer un commentaire
	// existant lorsque le client l'efface (payload avec comment = nil ou vide).
	if _, err := db.ExecContext(ctx,
		"DELETE FROM order_comments WHERE order_id = ? AND order_item_id IS NULL",
		req.Order.OrderID); err != nil {
		return fmt.Errorf("delete order comment failed: %w", err)
	}
	if resolveOrderComment(&req.Order) != nil {
		if err := r.insertOrderComment(ctx, req); err != nil {
			return fmt.Errorf("insert order comment failed: %w", err)
		}
	}

	return nil
}

// insertOrderItems inserts each orderitem and returns list of UsedItem (order_item_id + qty)
// insertOrderItems also returns the batched optionCosts map (PROMPT 11, §3):
// insertExtrasWithoutsConfigs reuses it to freeze order_item_configuration
// rows without re-querying configurable_attribute_options a second time.
func (r *OrdersLifeCycleRepository) insertOrderItems(ctx context.Context, req *models.RequestObject) ([]models.UsedItem, map[string]optionCostEntry, error) {
	// Coûts résolus pour toutes les lignes en un seul aller-retour batché
	// plutôt qu'un par ligne (~2 requêtes par ligne sinon) : voir
	// docs/decisions.md, impact mesuré sur staging.
	var costResults []lineCostResult
	var optionCosts map[string]optionCostEntry
	dbutils.Shield(ctx, func() {
		costResults, optionCosts = r.resolveOrderItemCostsForOrder(ctx, req.MerchantID, req.Order.Products)
	})

	used := make([]models.UsedItem, 0, len(req.Order.Products))
	for i, p := range req.Order.Products {
		if p.Quantity == 0 {
			continue
		}

		// Calcul du prix final : si discounted_price est fourni, l'utiliser, sinon utiliser price
		finalPrice := p.Price
		if p.DiscountedPrice != nil {
			finalPrice = *p.DiscountedPrice
		}

		costPriceUnit, costPriceReason := costResults[i].costPriceUnit, costResults[i].costPriceReason

		item := &models.OrderItemInsert{
			OrderID:         *req.Order.OrderID,
			ProductID:       p.ProductID,
			MerchantID:      req.MerchantID,
			Quantity:        p.Quantity,
			DiscountID:      p.DiscountID,
			RewardID:        p.RewardID,
			RewardDiscount:  rewardDiscountOf(&p),
			Price:           finalPrice,        // Final price to apply
			BasePrice:       p.Price,           // Original price before discounts
			DiscountedPrice: p.DiscountedPrice, // Discounted price (optional)
			DelayID:         p.DelayID,
			CreatedBy:       *req.Order.CreatedBy,
			IsUpsell:        p.IsUpsell,
			CostPriceUnit:   costPriceUnit,
			CostPriceReason: costPriceReason,
			Course:          courseForInsert(&req.Order, &req.Order.Products[i]),
		}
		if p.Comment != nil && p.Comment.Content != "" {
			item.Comment = &p.Comment.Content
		}
		oid, err := r.InsertOrderItem(ctx, item)

		if err != nil {
			return nil, nil, err
		}

		used = append(used, models.UsedItem{OrderItemID: strconv.FormatInt(oid, 10), Quantity: p.Quantity})
	}
	return used, optionCosts, nil
}

// InsertOrderItem inserts a single orderitem and returns its id
func (r *OrdersLifeCycleRepository) InsertOrderItem(ctx context.Context, item *models.OrderItemInsert) (int64, error) {
	db := dbx.GetDB(ctx, r.database)

	lastID, err := db.InsertReturningID(ctx, `
		INSERT INTO orderitems (order_id, product_id, merchant_id, quantity, discount_id, reward_id, reward_discount, base_price, price, ordered_on, delay_id, is_upsell, cost_price_unit, cost_price_reason, course)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, `+dbx.UTCNow()+`, ?, ?, ?, ?, ?)
		`, "order_item_id", item.OrderID, item.ProductID, item.MerchantID, item.Quantity, item.DiscountID, item.RewardID, item.RewardDiscount, item.BasePrice, item.Price, item.DelayID, item.IsUpsell, item.CostPriceUnit, item.CostPriceReason, item.Course)
	if err != nil {
		return 0, err
	}
	item.OrderItemID = helpers.Int64ToStringPtr(lastID)

	// Étapes tolérantes de la ligne (commentaire, attribution de remise) : leur
	// échec est journalisé sans faire échouer la commande. Un seul point de
	// sauvegarde pour les deux (actif seulement à la création d'une commande de
	// plateforme, voir CreateOrder) : l'échec de l'un n'invalide pas la transaction.
	dbutils.Shield(ctx, func() {
		if err := r.insertOrderItemComment(ctx, item); err != nil {
			// Non bloquant : on logue mais on ne fait pas échouer la création de commande.
			log := logger.FromContext(ctx)
			log.Warn("insertOrderItemComment failed", zap.String("order_item_id", *item.OrderItemID), zap.Error(err))
		}

		r.upsertOrderItemDiscountRedemption(ctx, item.OrderID, *item.OrderItemID, item.MerchantID, item.DiscountID, item.BasePrice, item.Price+item.RewardDiscount)
	})

	return lastID, nil
}

// upsertOrderItemDiscountRedemption tient discount_redemptions à jour pour UNE
// ligne de commande (PROMPT 21 Phase 3 — table de liaison commande×remise).
// price est le prix après la promotion seule : l'appelant y rajoute la part
// d'une réduction de fidélité (orderitems.reward_discount), qui n'est pas la
// promotion.
// Non bloquant : une erreur ici ne doit jamais faire échouer l'écriture de la
// ligne de commande elle-même, seulement être loguée.
//
// Efface la ligne de liaison (le cas échéant) si la remise a été retirée ou
// si le prix n'est finalement plus remisé (édition d'une commande ouverte) ;
// sinon upsert avec is_reconstructed=false — y compris pour "graduer" une
// ligne reconstituée rétroactivement (migration 119) si une commande fermée
// est rouverte puis réellement réécrite par ce chemin.
func (r *OrdersLifeCycleRepository) upsertOrderItemDiscountRedemption(ctx context.Context, orderID, orderItemID, merchantID string, discountID *string, basePrice, price int) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	if discountID == nil || basePrice == price {
		if _, err := db.ExecContext(ctx, `
			DELETE FROM discount_redemptions WHERE order_item_id = ? AND scope = 'PRODUCT_LINE'
		`, orderItemID); err != nil {
			log.Warn("discount_redemptions delete failed", zap.String("order_item_id", orderItemID), zap.Error(err))
		}
		return
	}

	discountIDNew, err := strconv.Atoi(*discountID)
	if err != nil {
		// Non convertible en entier : orderitems.discount_id est une colonne
		// integer — un "discount-<uuid>" (Sprint 2) n'y a structurellement
		// jamais pu être écrit (PROMPT 21 Phase 1), rien à faire ici.
		return
	}

	if _, err := db.ExecContext(ctx, `
		INSERT INTO discount_redemptions (scope, discount_id, order_id, order_item_id, merchant_id, amount_applied_cents, is_reconstructed)
		VALUES ('PRODUCT_LINE', ?, ?, ?, ?, ?, false)
		ON CONFLICT (order_item_id) WHERE scope = 'PRODUCT_LINE' DO UPDATE SET
			discount_id = EXCLUDED.discount_id,
			amount_applied_cents = EXCLUDED.amount_applied_cents,
			is_reconstructed = false
	`, discountIDNew, orderID, orderItemID, merchantID, basePrice-price); err != nil {
		log.Warn("discount_redemptions upsert failed", zap.String("order_item_id", orderItemID), zap.Error(err))
	}
}

// resolveLegacyDiscountIDs remplace, dans les lignes du payload, un
// discount_id au format legacy "discount-<uuid>" par la clé entière
// discounts.discount_id_new avant toute écriture dans orderitems.discount_id
// (colonne integer). Hotfix 2026-10-19 : le pricing (orders.GetDiscounts)
// renvoie encore discounts.discount_id (varchar), donc "discount-<uuid>" pour
// toute promotion créée depuis le Sprint 2 — la création/édition de commande
// échouait en 22P02. Voir docs/decisions.md.
//
// Un discount_id déjà numérique n'est jamais touché. Une valeur introuvable
// pour ce merchant (ou vide) est remise à nil : la ligne garde le prix
// envoyé, seule l'attribution de la remise est perdue — plutôt que de
// bloquer la vente en caisse. Une erreur SQL est remontée : on est dans la
// transaction de la commande, qui serait de toute façon invalide ensuite.
func (r *OrdersLifeCycleRepository) resolveLegacyDiscountIDs(ctx context.Context, merchantID string, products []models.OrderProductPayload) error {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	resolved := map[string]*string{}
	for i := range products {
		p := &products[i]
		if p.DiscountID == nil {
			continue
		}
		legacyID := strings.TrimSpace(*p.DiscountID)
		if _, err := strconv.Atoi(legacyID); err == nil {
			continue
		}

		newID, ok := resolved[legacyID]
		if !ok && legacyID != "" {
			var discountIDNew int64
			err := db.QueryRowContext(ctx, `
				SELECT discount_id_new FROM discounts WHERE discount_id = ? AND merchant_id = ?
			`, legacyID, merchantID).Scan(&discountIDNew)
			switch {
			case err == nil:
				newID = helpers.Int64ToStringPtr(discountIDNew)
			case errors.Is(err, sql.ErrNoRows):
				log.Warn("legacy discount_id not found, discount attribution dropped",
					zap.String("discount_id", legacyID), zap.String("product_id", p.ProductID))
			default:
				return fmt.Errorf("resolve legacy discount_id %q: %w", legacyID, err)
			}
		}
		resolved[legacyID] = newID
		p.DiscountID = newID
	}
	return nil
}

// resolveLineDiscounts normalise, avant toute écriture dans orderitems,
// l'attribution de chaque ligne : orderitems.discount_id ne reçoit qu'une
// remise du marchand (discounts.discount_id_new), orderitems.reward_id qu'une
// récompense de fidélité « produit offert » (customer_rewards.reward_id).
//
// Les deux étaient mélangés dans discount_id : un reward_id prenait le nom et
// l'attribution d'une remise sans rapport, entrait dans la charge utile
// fiscale signée comme une remise, et violait la clé étrangère de
// discount_redemptions (aucune remise ne porte ce numéro).
//
// Par ligne, dans l'ordre :
//  1. reward_id fourni (POS à jour) : conservé, discount_id vidé ;
//  2. discount_id numérique d'une remise du marchand : conservé ;
//  3. discount_id numérique d'une récompense « produit offert » valable pour
//     cette ligne (voir plus bas) : très ancienne caisse (avant le build 141)
//     qui renvoie l'identifiant de récompense dans discount_id — déplacé dans
//     reward_id. Filet de sécurité : l'API ne l'y met plus depuis le retrait
//     de RewardLineInDiscountID (docs/fidelite-parcours-et-cadeaux.md §11.5) ;
//  4. tout autre identifiant : attribution abandonnée (log), la ligne garde
//     son prix. Un discount_id inconnu faisait échouer l'écriture de
//     discount_redemptions, dans la transaction de la commande.
//
// Un identifiant à la fois remise du marchand et récompense de cette commande
// reste une remise (cas 2) : sans reward_id, les deux ne se distinguent pas.
// Il est loggé.
//
// Une récompense est valable sur une ligne si elle est de type « produit
// offert », d'un programme de l'établissement, appartient au client de la
// commande (customerID), offre le produit de la ligne, et soit est déjà
// consommée par cette commande (modification), soit est encore disponible
// (non utilisée, non expirée). La décision ne dépend plus de used_rewards,
// liste envoyée par le client que la caisse laissait vide : c'est
// consumeLineRewards qui consomme ensuite les récompenses des lignes.
// Une récompense du client pour ce produit mais utilisée par une autre
// commande ou expirée entre-temps donne ErrRewardUnavailable (le client
// recalcule) ; toute autre déclaration est abandonnée (log). Une récompense
// ne va que sur une ligne.
//
// Résout aussi, en premier, les "discount-<uuid>" legacy
// (resolveLegacyDiscountIDs). orderID est nil à la création (la commande
// n'existe pas encore).
func (r *OrdersLifeCycleRepository) resolveLineDiscounts(ctx context.Context, merchantID string, orderID *string, customerID string, products []models.OrderProductPayload) error {
	if err := r.resolveLegacyDiscountIDs(ctx, merchantID, products); err != nil {
		return err
	}
	log := logger.FromContext(ctx)

	// Identifiants à contrôler en base. Un reward_id explicite et un discount_id
	// numérique sont tous deux des déclarations du client : ni l'un ni l'autre
	// n'est cru sans vérification.
	var rewardClaims, discountClaims []string
	seenReward, seenDiscount := map[string]bool{}, map[string]bool{}
	claim := func(set map[string]bool, list *[]string, id string) {
		if !set[id] {
			set[id] = true
			*list = append(*list, id)
		}
	}
	for i := range products {
		p := &products[i]
		if p.RewardID != nil {
			id, ok := lineKeyID(*p.RewardID)
			if !ok {
				log.Warn("invalid reward_id dropped", zap.String("reward_id", *p.RewardID), zap.String("product_id", p.ProductID))
				p.RewardID = nil
			} else {
				p.RewardID = &id
				claim(seenReward, &rewardClaims, id)
				// Une caisse qui renvoie aussi l'identifiant de récompense dans
				// discount_id (ancienne réponse de l'API) : ce n'est pas une remise.
				if p.DiscountID != nil {
					if d, ok := lineKeyID(*p.DiscountID); ok && d == id {
						p.DiscountID = nil
					}
				}
			}
		}
		if p.DiscountID == nil {
			continue
		}
		id, ok := lineKeyID(*p.DiscountID)
		if !ok {
			log.Warn("invalid discount_id dropped", zap.String("discount_id", *p.DiscountID), zap.String("product_id", p.ProductID))
			p.DiscountID = nil
			continue
		}
		p.DiscountID = &id
		claim(seenDiscount, &discountClaims, id)
	}
	if len(rewardClaims) == 0 && len(discountClaims) == 0 {
		return nil
	}

	db := dbx.GetDB(ctx, r.database)
	var discountIDs map[string]bool
	if len(discountClaims) > 0 {
		var err error
		discountIDs, err = queryIDSet(ctx, db, `
			SELECT discount_id_new::text FROM discounts WHERE merchant_id = ? AND discount_id_new = ANY(?)`,
			merchantID, discountClaims)
		if err != nil {
			return fmt.Errorf("resolve discount_id: %w", err)
		}
	}

	claims, err := r.loadLineRewardClaims(ctx, merchantID, orderID, customerID, append(append([]string{}, rewardClaims...), discountClaims...))
	if err != nil {
		return fmt.Errorf("resolve reward_id: %w", err)
	}
	onLine := map[string]bool{} // produit offert déjà attribué à une ligne
	status := func(id string, p *models.OrderProductPayload) lineRewardStatus {
		if onLine[id] {
			return lineRewardDrop
		}
		return claims[id].statusFor(p.ProductID)
	}
	// Un produit offert ne va que sur une ligne, sans remise ; une réduction
	// en montant ou en % se répartit sur plusieurs lignes et garde leur
	// promotion.
	exclusive := func(id string) bool { return claims[id].isFreeProduct() }

	for i := range products {
		p := &products[i]
		if p.RewardID != nil {
			id := *p.RewardID
			switch status(id, p) {
			case lineRewardOK:
				if !exclusive(id) {
					break // réduction : la promotion éventuelle reste ci-dessous
				}
				onLine[id] = true
				if p.Quantity > 1 {
					log.Warn("reward line with quantity > 1: a reward frees one unit",
						zap.String("reward_id", id), zap.String("product_id", p.ProductID), zap.Int("quantity", p.Quantity))
				}
				// Un produit offert est une récompense OU une remise, jamais les deux.
				p.DiscountID = nil
				p.RewardDiscount = nil
				continue
			case lineRewardUnavailable:
				log.Warn("reward_id no longer available for this order",
					zap.String("reward_id", id), zap.String("product_id", p.ProductID))
				return fmt.Errorf("reward %s: %w", id, models.ErrRewardUnavailable)
			default:
				log.Warn("reward_id not valid for this line, dropped",
					zap.String("reward_id", id), zap.String("product_id", p.ProductID))
				p.RewardID = nil
			}
		}
		if p.DiscountID == nil {
			continue
		}
		id := *p.DiscountID
		switch {
		case p.RewardID != nil && *p.RewardID == id:
			p.DiscountID = nil // écho de la récompense, déjà traitée
		case discountIDs[id]:
			if claims[id].statusFor(p.ProductID) == lineRewardOK {
				log.Warn("discount_id is both a merchant discount and a reward of this order, kept as discount",
					zap.String("discount_id", id), zap.String("product_id", p.ProductID))
			}
		default:
			switch status(id, p) {
			case lineRewardOK:
				if p.RewardID != nil {
					// La ligne porte déjà une récompense : celle-ci est abandonnée.
					p.DiscountID = nil
					break
				}
				if exclusive(id) {
					onLine[id] = true
				}
				p.RewardID, p.DiscountID = &id, nil
			case lineRewardUnavailable:
				log.Warn("reward (sent as discount_id) no longer available for this order",
					zap.String("discount_id", id), zap.String("product_id", p.ProductID))
				return fmt.Errorf("reward %s: %w", id, models.ErrRewardUnavailable)
			default:
				log.Warn("unknown discount_id, discount attribution dropped",
					zap.String("discount_id", id), zap.String("product_id", p.ProductID))
				p.DiscountID = nil
			}
		}
	}
	// Part de réduction : seulement sur une ligne qui porte une réduction en
	// montant ou en %, entre 0 et le prix de catalogue de la ligne.
	for i := range products {
		p := &products[i]
		if p.RewardDiscount == nil {
			continue
		}
		if p.RewardID == nil || claims[*p.RewardID] == nil || claims[*p.RewardID].isFreeProduct() || *p.RewardDiscount <= 0 {
			p.RewardDiscount = nil
			continue
		}
		if *p.RewardDiscount > p.Price {
			v := p.Price
			p.RewardDiscount = &v
		}
	}
	return nil
}

// lineRewardStatus : ce que peut faire une ligne d'une récompense déclarée.
type lineRewardStatus int

const (
	lineRewardDrop        lineRewardStatus = iota // pas valable : abandonnée
	lineRewardOK                                  // va sur la ligne
	lineRewardUnavailable                         // du client, mais utilisée ailleurs ou expirée
)

// lineRewardClaim : récompense déclarée par une ligne, lue en base pour le
// client et l'établissement de la commande.
type lineRewardClaim struct {
	rewardType  string
	onThisOrder bool            // déjà consommée par la commande modifiée
	available   bool            // non utilisée, non expirée
	products    map[string]bool // produits offerts par son programme
}

func (c *lineRewardClaim) isFreeProduct() bool {
	return c != nil && c.rewardType == "free_product"
}

// statusFor : un produit offert doit offrir le produit de la ligne ; une
// réduction en montant ou en % vaut pour toute ligne.
func (c *lineRewardClaim) statusFor(productID string) lineRewardStatus {
	if c == nil {
		return lineRewardDrop
	}
	switch c.rewardType {
	case "free_product":
		if !c.products[strings.TrimSpace(productID)] {
			return lineRewardDrop
		}
	case "fixed_discount", "percent_discount", "percentage_discount":
	default:
		return lineRewardDrop
	}
	if c.onThisOrder || c.available {
		return lineRewardOK
	}
	return lineRewardUnavailable
}

// loadLineRewardClaims lit les récompenses parmi ids qui appartiennent à
// customerID et à merchantID ; produits offerts : ceux de la récompense, sinon
// ceux de son programme. Sans client,
// aucune : une ligne ne peut porter une récompense que pour le client de la
// commande.
func (r *OrdersLifeCycleRepository) loadLineRewardClaims(ctx context.Context, merchantID string, orderID *string, customerID string, ids []string) (map[string]*lineRewardClaim, error) {
	out := map[string]*lineRewardClaim{}
	customerID = strings.TrimSpace(customerID)
	if len(ids) == 0 || customerID == "" {
		return out, nil
	}
	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, `
		SELECT cr.reward_id::text,
		       cr.reward_type,
		       COALESCE(cr.used_on_order_id = ?, FALSE),
		       (cr.is_used = FALSE AND cr.usage_date IS NULL AND cr.revoked_at IS NULL
		        AND (cr.expires_at IS NULL OR cr.expires_at > `+dbx.UTCNow()+`)),
		       COALESCE(
		           (SELECT string_agg(crp.product_id, ',') FROM customer_reward_products crp WHERE crp.reward_id = cr.reward_id),
		           (SELECT string_agg(clprp.product_id, ',') FROM customer_loyalty_program_reward_products clprp WHERE clprp.loyalty_program_id = cr.loyalty_program_id),
		           '')
		FROM customer_rewards cr
		LEFT JOIN customer_loyalty_programs clp ON clp.id = cr.loyalty_program_id
		WHERE cr.reward_id = ANY(?)
		  AND COALESCE(cr.merchant_id, clp.merchant_id) = ?
		  AND cr.customer_id = ?`,
		orderID, ids, merchantID, customerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, products string
		c := &lineRewardClaim{products: map[string]bool{}}
		if err := rows.Scan(&id, &c.rewardType, &c.onThisOrder, &c.available, &products); err != nil {
			return nil, err
		}
		for _, pid := range strings.Split(products, ",") {
			if pid = strings.TrimSpace(pid); pid != "" {
				c.products[pid] = true
			}
		}
		out[id] = c
	}
	return out, rows.Err()
}

// consumeLineRewards consomme, pour la commande orderID, les récompenses que
// portent ses lignes (déjà contrôlées par resolveLineDiscounts) : marquées
// utilisées et rattachées à la commande, ce qui permet leur restitution en
// cas d'annulation (CustomersRepository.ReactivateRewards). Une réduction
// portée par plusieurs lignes n'est consommée qu'une fois.
//
// En modification (release), rend aussi les récompenses que la commande avait
// consommées et qu'aucune ligne ne porte plus : un produit offert, ou une
// réduction que portaient des lignes avant la modification (wasOnLines). Une
// réduction consommée par une ancienne commande via un paiement REWARD (aucune
// ligne ne la porte) n'est jamais rendue ici.
//
// Une récompense utilisée par une autre commande entre le contrôle et
// l'écriture donne ErrRewardUnavailable.
func (r *OrdersLifeCycleRepository) consumeLineRewards(ctx context.Context, orderID string, products []models.OrderProductPayload, release bool, wasOnLines []string) error {
	db := dbx.GetDB(ctx, r.database)
	ids := make([]string, 0)
	seen := map[string]bool{}
	for _, p := range products {
		if p.RewardID == nil || seen[*p.RewardID] {
			continue
		}
		seen[*p.RewardID] = true
		ids = append(ids, *p.RewardID)
	}
	for _, id := range ids {
		res, err := db.ExecContext(ctx, `
			UPDATE customer_rewards
			SET is_used = TRUE, usage_date = COALESCE(usage_date, `+dbx.UTCNow()+`), used_on_order_id = ?
			WHERE reward_id = ?
			  AND (used_on_order_id = ? OR (is_used = FALSE AND usage_date IS NULL))`,
			orderID, id, orderID)
		if err != nil {
			return fmt.Errorf("consume reward %s: %w", id, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("reward %s: %w", id, models.ErrRewardUnavailable)
		}
	}
	if !release {
		return nil
	}
	if _, err := db.ExecContext(ctx, `
		UPDATE customer_rewards
		SET is_used = FALSE, usage_date = NULL, used_on_order_id = NULL
		WHERE used_on_order_id = ?
		  AND (reward_type = 'free_product' OR reward_id::text = ANY(?))
		  AND NOT (reward_id::text = ANY(?))`, orderID, append([]string{}, wasOnLines...), ids); err != nil {
		return fmt.Errorf("release removed rewards: %w", err)
	}
	return nil
}

// lineKeyID valide un identifiant de remise ou de récompense reçu d'un client
// avant de le passer à Postgres : entier positif tenant dans une colonne
// integer. Toute autre valeur ferait échouer la requête (22P02, 22003) et
// donc la commande.
func lineKeyID(raw string) (string, bool) {
	id := strings.TrimSpace(raw)
	n, err := strconv.ParseInt(id, 10, 32)
	if err != nil || n <= 0 {
		return "", false
	}
	return strconv.FormatInt(n, 10), true
}

// queryIDSet exécute une requête dont la première colonne est un identifiant
// texte et renvoie l'ensemble des valeurs lues.
func queryIDSet(ctx context.Context, db *dbx.DB, query string, args ...interface{}) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// insertExtrasWithoutsConfigs does bulk inserts for extras, withouts, configurations
//
// optionCosts is the batch already resolved by insertOrderItems (PROMPT 11,
// §3) — reused here to freeze order_item_configuration.cost_price_unit
// without a second configurable_attribute_options query for the same order.
// extras have no such existing batch (extras never rolled into
// orderitems.cost_price_unit — only options do, per lot 1), so their
// components are resolved once here via resolveExtraCostsBatch.
func (r *OrdersLifeCycleRepository) insertExtrasWithoutsConfigs(ctx context.Context, req *models.RequestObject, items []models.UsedItem, optionCosts map[string]optionCostEntry) error {
	// Build maps from product iteration to order_item ids; we used ordering to match the order of products to items
	// Simpler approach: while inserting items we could have returned corresponding mapping; for now assume order preserved.
	extras := []models.ExtraInsert{}
	withouts := []models.WithoutInsert{}
	configs := []models.ConfigInsert{}
	var defaultedPrices []defaultedOptionPrice // mesure de H4

	var allExtraComponentIDs []string
	for _, p := range req.Order.Products {
		for _, e := range p.Extra {
			allExtraComponentIDs = append(allExtraComponentIDs, e.ComponentID)
		}
	}
	var extraCosts map[string]extraCostEntry
	dbutils.Shield(ctx, func() {
		extraCosts = r.resolveExtraCostsBatch(ctx, req.MerchantID, allExtraComponentIDs)
	})

	itemIdx := 0
	for _, p := range req.Order.Products {
		if p.Quantity == 0 {
			continue
		}
		if itemIdx >= len(items) {
			return fmt.Errorf("internal mapping error: items length mismatch")
		}
		oid := items[itemIdx].OrderItemID
		// extras — quantity is always 1: extra.quantity has no column in the
		// incoming payload (models.OrderExtraPayload carries only
		// ComponentID/Price) and this write path never sets it explicitly,
		// relying on the DB default (see migration 116).
		for _, e := range p.Extra {
			costPriceUnit, costPriceReason := freezeExtraCost(extraCosts, e.ComponentID, 1)
			extras = append(extras, models.ExtraInsert{
				OrderID:         items[itemIdx].OrderItemID, // in DB extra has order_id and order_item_id; we'll provide both
				OrderItemID:     oid,
				ComponentID:     e.ComponentID,
				ProductID:       p.ProductID,
				MerchantID:      req.MerchantID,
				Price:           e.Price,
				CostPriceUnit:   costPriceUnit,
				CostPriceReason: costPriceReason,
			})
		}
		// withouts
		for _, w := range p.Without {
			withouts = append(withouts, models.WithoutInsert{
				OrderID:     items[itemIdx].OrderItemID,
				OrderItemID: oid,
				ComponentID: w.ComponentID,
				ProductID:   p.ProductID,
				MerchantID:  req.MerchantID,
			})
		}
		// configs
		if p.Config != nil {
			for _, attr := range p.Config.Attributes {
				for _, opt := range attr.Options {
					costPriceUnit, costPriceReason := freezeOptionCost(optionCosts, opt.ID, opt.Quantity)
					if d, ok := optionPriceDefaulted(optionCosts, req.Order.Brand, opt.ID, opt.ExtraPrice); ok {
						defaultedPrices = append(defaultedPrices, d)
					}
					configs = append(configs, models.ConfigInsert{
						OrderItemID:     oid,
						AttributeID:     attr.ID,
						OptionID:        opt.ID,
						Quantity:        opt.Quantity,
						CostPriceUnit:   costPriceUnit,
						CostPriceReason: costPriceReason,
						ExtraPrice:      freezeOptionPrice(optionCosts, req.Order.Brand, opt.ID, opt.ExtraPrice),
					})
				}
			}
		}
		itemIdx++
	}

	recordDefaultedOptionPrices(ctx, req, consistencyStageCreate, defaultedPrices)

	if len(extras) > 0 {
		if err := r.BulkInsertExtras(ctx, extras); err != nil {
			return err
		}
	}
	if len(withouts) > 0 {
		if err := r.BulkInsertWithouts(ctx, withouts); err != nil {
			return err
		}
	}
	if len(configs) > 0 {
		if err := r.BulkInsertConfigs(ctx, configs); err != nil {
			return err
		}
	}
	return nil
}

// BulkInsertExtras performs multi-value insert for extras
func (r *OrdersLifeCycleRepository) BulkInsertExtras(ctx context.Context, list []models.ExtraInsert) error {
	db := dbx.GetDB(ctx, r.database)
	if len(list) == 0 {
		return nil
	}
	parts := make([]string, 0, len(list))
	args := make([]interface{}, 0, len(list)*8)
	for _, e := range list {
		parts = append(parts, "(?, ?, ?, ?, ?, ?, ?, ?)")
		args = append(args, e.OrderID, e.OrderItemID, e.ComponentID, e.ProductID, e.MerchantID, e.Price, e.CostPriceUnit, e.CostPriceReason)
	}
	query := "INSERT INTO extra (order_id, order_item_id, component_id, product_id, merchant_id, price, cost_price_unit, cost_price_reason) VALUES " + strings.Join(parts, ",")
	_, err := db.ExecContext(ctx, query, args...)
	return err
}

func (r *OrdersLifeCycleRepository) BulkInsertWithouts(ctx context.Context, list []models.WithoutInsert) error {
	db := dbx.GetDB(ctx, r.database)

	if len(list) == 0 {
		return nil
	}
	parts := make([]string, 0, len(list))
	args := make([]interface{}, 0, len(list)*5)
	for _, e := range list {
		parts = append(parts, "(?, ?, ?, ?, ?)")
		args = append(args, e.OrderID, e.OrderItemID, e.ComponentID, e.ProductID, e.MerchantID)
	}
	query := "INSERT INTO without (order_id, order_item_id, component_id, product_id, merchant_id) VALUES " + strings.Join(parts, ",")
	_, err := db.ExecContext(ctx, query, args...)
	return err
}

func (r *OrdersLifeCycleRepository) BulkInsertConfigs(ctx context.Context, list []models.ConfigInsert) error {
	db := dbx.GetDB(ctx, r.database)

	if len(list) == 0 {
		return nil
	}
	parts := make([]string, 0, len(list))
	args := make([]interface{}, 0, len(list)*7)
	for _, c := range list {
		parts = append(parts, "(?, ?, ?, ?, ?, ?, ?)")
		args = append(args, c.OrderItemID, c.AttributeID, c.OptionID, c.Quantity, c.CostPriceUnit, c.CostPriceReason, c.ExtraPrice)
	}
	query := "INSERT INTO order_item_configuration (order_item_id, configuration_attribute_id, configuration_attribute_option_id, quantity, cost_price_unit, cost_price_reason, extra_price) VALUES " + strings.Join(parts, ",")
	_, err := db.ExecContext(ctx, query, args...)
	return err
}

// insertPayments inserts payments
func (r *OrdersLifeCycleRepository) insertPayments(ctx context.Context, req *models.RequestObject) error {
	for _, p := range req.Order.Payments {
		pi := &models.Payment{
			MerchantID:     req.MerchantID,
			CashRegisterID: *req.Order.CashRegisterId,
			OrderID:        *req.Order.OrderID,
			Amount:         p.Amount,
			MOP:            p.MOP,
			UserID:         *req.Order.CreatedBy,
			OperationType:  models.OperationTypeSale,
		}
		if err := r.AddPayment(ctx, *pi); err != nil {
			return err
		}
	}
	return nil
}

// freezeOrderVAT fige sur chaque ligne de la commande la catégorie et le taux
// de TVA du produit pour le type de commande en cours, et sur la commande le
// taux des frais de livraison (le plus élevé des lignes, à défaut celui de la
// catégorie -1) — cf. docs/TVA_FIGEE_LIGNES_COMMANDE.md. Appelée après toute écriture des lignes
// (CreateOrder, UpdateOrder) : recalcule toutes les lignes d'un coup, ce qui
// couvre un changement de type de commande (le taux en dépend).
//
// Une commande close garde ses valeurs : seules les lignes d'une commande non
// close, ou encore vides, sont (re)figées. Une ligne dont le produit ou la
// catégorie est introuvable est remise à NULL plutôt que de garder un taux
// devenu faux ; les lectures retombent alors sur le produit.
func (r *OrdersLifeCycleRepository) freezeOrderVAT(ctx context.Context, orderID string) error {
	db := dbx.GetDB(ctx, r.database)

	if _, err := db.ExecContext(ctx, `
		UPDATE orderitems oi
		SET tva_id = v.tva_id,
		    tva_rate = v.tva_rate,
		    tva_reconstructed = FALSE
		FROM (
			SELECT oi2.order_item_id, tc.tva_id, tc.tva_rate
			FROM orderitems oi2
			INNER JOIN orders o ON o.order_id = oi2.order_id
			LEFT JOIN products p ON p.product_id = oi2.product_id
			LEFT JOIN tva_categories tc ON tc.tva_id = CASE
					WHEN o.order_type = 'DELIVERY' THEN p.tva_delivery_id
					WHEN o.order_type = 'TAKE_AWAY' THEN p.tva_take_away_id
					ELSE p.tva_in_id
				END
			WHERE oi2.order_id = ?
			  AND (COALESCE(o.state, '') <> 'CLOSED' OR oi2.tva_id IS NULL)
		) v
		WHERE oi.order_item_id = v.order_item_id`, orderID); err != nil {
		return fmt.Errorf("freeze order items VAT: %w", err)
	}

	// Frais de livraison : les frais d'un restaurant qui livre ses plats suivent
	// le taux de ce qui est livré ; commande à plusieurs taux, le plus élevé
	// (décision d'Ilies du 2026-12-12, docs/reservation-empreinte.md §16.5),
	// comme applyDeliveryRules au calcul du prix. Sans ligne au taux connu, la
	// catégorie -1. Mêmes taux de ligne que le ticket (receipt.GetOrderSaleLines).
	if _, err := db.ExecContext(ctx, `
		UPDATE orders
		SET delivery_fees_tva_rate = COALESCE(
		        (SELECT MAX(`+models.OrderItemTVARateSQL("oi", "tva")+`)
		         FROM orderitems oi
		         INNER JOIN orders o ON o.order_id = oi.order_id
		         LEFT JOIN products p ON p.product_id = oi.product_id
		         LEFT JOIN tva_categories tva ON tva.tva_id = `+models.OrderItemTVAIDSQL("oi", "o", "p")+`
		         WHERE oi.order_id = ?),
		        (SELECT tva_rate FROM tva_categories WHERE tva_id = -1)),
		    delivery_fees_tva_reconstructed = FALSE
		WHERE order_id = ?
		  AND (COALESCE(state, '') <> 'CLOSED' OR delivery_fees_tva_rate IS NULL)`, orderID, orderID); err != nil {
		return fmt.Errorf("freeze delivery fees VAT: %w", err)
	}
	return nil
}

// GetDeliveryFeesVATRate renvoie le taux de TVA appliqué aux frais de
// livraison d'une commande : celui figé sur la commande à la vente (migration
// 164), à défaut celui de la catégorie -1 (même convention que le rapport
// comptable). found=false si la commande n'existe pas ou si aucun taux n'est
// connu.
func (r *OrdersLifeCycleRepository) GetDeliveryFeesVATRate(ctx context.Context, orderID string) (rate float64, found bool, err error) {
	db := dbx.GetDB(ctx, r.database)

	var nullable sql.NullFloat64
	err = db.QueryRowContext(ctx, `
		SELECT `+models.DeliveryFeesTVARateSQL("o", "tva_fees")+`
		FROM orders o
		LEFT JOIN tva_categories tva_fees ON tva_fees.tva_id = -1
		WHERE o.order_id = ?`, orderID).Scan(&nullable)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("GetDeliveryFeesVATRate: %w", err)
	}
	if !nullable.Valid {
		return 0, false, nil
	}
	return nullable.Float64, true, nil
}
