package orders

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/fiscal"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/distributiontime"
)

type OrdersRepository struct {
	database      *sql.DB
	ordersFetcher *OrdersFetcher
}

func NewOrdersRepository(db *sql.DB, ordersF *OrdersFetcher) *OrdersRepository {
	return &OrdersRepository{
		database:      db,
		ordersFetcher: ordersF}
}

// ==================================================================================
// PUBLIC METHODS
// ==================================================================================

// GetPendingOrderIDs : Récupère uniquement les IDs des commandes répondant aux critères (Requête légère)
func (r *OrdersRepository) GetPendingOrderIDs(ctx context.Context, merchantID, app string) ([]string, error) {
	// 1. Construction de la clause WHERE complexe
	// PENDING_CARD_PAYMENT (commande Kiosk en attente de confirmation carte
	// Terminal) est exclue au même titre que ONLINE_PAYMENT_PENDING (commande
	// ScanNOrder en attente de Checkout Stripe) : merchant_approval="ACCEPTED"
	// est posé immédiatement pour ces commandes (voir docs/KIOSK_DECISIONS.md),
	// donc seul ce filtre backend les tient hors de la liste envoyée au
	// POS/back-office tant que le paiement n'est pas confirmé — sans lui, une
	// commande carte non payée apparaîtrait en préparation cuisine avant même
	// que le client ait présenté sa carte.
	criteria := " AND ((o.state IN ('OPEN') AND o.brand_status NOT IN('ONLINE_PAYMENT_PENDING', 'PENDING_CARD_PAYMENT'))) "

	// Ajout filtre spécifique à l'application
	if app == "1" || app == "WR_DELIVERY" {
		criteria += " AND o.order_type = 'DELIVERY' AND o.fulfillment_type = 'DELIVERY_BY_RESTAURANT' "
	} else if app == "2" || app == "WR_WAITER" {
		criteria += " AND o.order_type NOT IN ('DELIVERY','TAKE_AWAY') "
	}

	// 2. Requête pour récupérer UNIQUEMENT les IDs
	qIDs := `SELECT o.order_id
             FROM orders o
             WHERE o.merchant_id = ? ` + criteria

	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, qIDs, merchantID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch pending order ids: %w", err)
	}
	defer rows.Close()

	var orderIDs []string
	for rows.Next() {
		var oid string
		if err := rows.Scan(&oid); err != nil {
			return nil, err
		}
		orderIDs = append(orderIDs, oid)
	}

	return orderIDs, nil
}

// GetOrdersByIDs : Appelle le constructeur lourd (FetchAndBuild) uniquement pour les IDs fournis
func (r *OrdersRepository) GetOrdersByIDs(ctx context.Context, merchantID string, orderIDs []string) ([]models.Order, error) {
	if len(orderIDs) == 0 {
		return []models.Order{}, nil
	}

	// ========================================================================
	// ÉTAPE : Construction du filtre OPTIMISÉ (IN), en placeholders `?`
	// ========================================================================
	// Le filtre qui rend les sous-requêtes de FetchAndBuildOrders instantanées
	filterOptimized := InFilter("o.order_id", orderIDs)

	orders, err := r.ordersFetcher.FetchAndBuildOrders(ctx, merchantID, filterOptimized, "", "")
	if err != nil {
		return nil, fmt.Errorf("failed to fetch and build orders by ids: %w", err)
	}

	return orders, nil
}

func (r *OrdersRepository) GetOrder(ctx context.Context, merchantID string, orderID string) (*models.PendingOrdersResponse, error) {
	// Filtre strict sur l'MerchantID
	filter := NewFilter(" AND o.order_id = ? ", orderID)

	orders, err := r.ordersFetcher.FetchAndBuildOrders(ctx, merchantID, filter, "", "")
	if err != nil {
		return nil, err
	}
	if len(orders) == 0 {
		return nil, sql.ErrNoRows
	}

	return &models.PendingOrdersResponse{Orders: orders}, nil
}

func (r *OrdersRepository) GetOrders(ctx context.Context, merchantID string, req *models.OrderRequest) ([]models.Order, error) {
	// Filtre strict sur l'MerchantID
	ids, err := r.GetOrdersBasic(ctx, merchantID, req)
	if err != nil {
		return nil, err
	}

	if len(ids) == 0 {
		return []models.Order{}, nil
	}

	// build IN (...)
	filter := InFilter("o.order_id", ids)

	orders, err := r.ordersFetcher.FetchAndBuildOrders(ctx, merchantID, filter, "", "")
	if err != nil {
		return nil, err
	}
	if len(orders) == 0 {
		return nil, sql.ErrNoRows
	}

	return orders, nil
}

func (r *OrdersRepository) GetOrdersBasic(ctx context.Context, merchantID string, req *models.OrderRequest) ([]string, error) {

	where := " WHERE o.merchant_id = ? "
	args := []interface{}{merchantID}

	// Filtre order_id
	if req.OrderID != nil {
		where += " AND o.order_id = ? "
		args = append(args, *req.OrderID)
	}

	// Filtre customer_id
	if req.Customer != nil && req.Customer.CustomerID != nil {
		where += " AND o.customer_id = ? "
		args = append(args, req.Customer.CustomerID)
	}

	query := `
        SELECT o.order_id
        FROM orders o
        ` + where + `
        ORDER BY o.creation_date DESC
        LIMIT 10
    `

	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}

	return out, nil
}

// historyFilter porte la clause de selection de l'historique. La liste paginee
// et les agregats du resume DOIVENT tous deux passer par ici : c'est ce qui
// garantit qu'un filtre ajoute plus tard s'applique aux deux, sans divergence
// silencieuse entre les commandes affichees et les totaux annonces.
type historyFilter struct {
	From  string
	Where string
	Args  []interface{}
}

// argsWith retourne une copie des arguments completee par extra. Le caller ne
// doit pas append() directement sur Args : plusieurs requetes partagent le
// filtre et se marcheraient dessus si le tableau sous-jacent etait reutilise.
func (f historyFilter) argsWith(extra ...interface{}) []interface{} {
	out := make([]interface{}, 0, len(f.Args)+len(extra))
	out = append(out, f.Args...)
	out = append(out, extra...)
	return out
}

func buildHistoryFilter(merchantID string, req models.OrderHistoryRequest) historyFilter {
	fromClause := " FROM orders o LEFT JOIN customer c ON o.customer_id = c.customer_id "
	where := " WHERE o.merchant_id = ? AND o.state = 'CLOSED' "
	args := []interface{}{merchantID}

	if req.DateFrom != nil && req.DateTo != nil {
		where += " AND o.creation_date BETWEEN ? AND ? "
		args = append(args, *req.DateFrom, *req.DateTo)
	}

	if req.CustomerID != nil {
		customerID := strings.TrimSpace(*req.CustomerID)
		if customerID != "" {
			where += " AND o.customer_id = ? "
			args = append(args, customerID)
		}
	}

	if req.OrderNum != nil {
		where += " AND o.order_num = ? "
		args = append(args, *req.OrderNum)
	}

	if req.Search != nil {
		searchTerm := strings.TrimSpace(*req.Search)
		if searchTerm != "" {
			likeTerm := "%" + searchTerm + "%"
			// o.order_num : le numéro affiché (« #42 », de 0 à 99 puis il
			// repart à zéro). Comparé exactement : en partiel, « 4 » ramènerait
			// aussi 14, 24, 40 à 49… Un « # » saisi est ignoré. -1 : jamais trouvé.
			orderNum := -1
			if n, err := strconv.Atoi(strings.TrimPrefix(searchTerm, "#")); err == nil {
				orderNum = n
			}
			// c.customer_id et o.order_id sont des colonnes integer : le
			// COALESCE(x, '') MySQL les coerçait en texte, Postgres exige un
			// cast explicite (castChar, dialecte-dépendant).
			where += `
				AND (
					LOWER(COALESCE(c.customer_name, '')) LIKE LOWER(?)
					OR LOWER(COALESCE(c.customer_first_name, '')) LIKE LOWER(?)
					OR LOWER(COALESCE(c.customer_last_name, '')) LIKE LOWER(?)
					OR LOWER(COALESCE(` + castChar("c.customer_id") + `, '')) LIKE LOWER(?)
					OR LOWER(COALESCE(c.customer_code, '')) LIKE LOWER(?)
					OR LOWER(COALESCE(o.brand_order_num, '')) LIKE LOWER(?)
					OR LOWER(COALESCE(` + castChar("o.order_id") + `, '')) LIKE LOWER(?)
					OR o.order_num = ?
				)
			`
			args = append(args, likeTerm, likeTerm, likeTerm, likeTerm, likeTerm, likeTerm, likeTerm, orderNum)
		}
	}

	if len(req.Channel) > 0 {
		placeholders := make([]string, len(req.Channel))
		for i, v := range req.Channel {
			placeholders[i] = "?"
			args = append(args, strings.ToUpper(v))
		}
		where += fmt.Sprintf(" AND o.brand IN (%s) ", strings.Join(placeholders, ","))
	}

	if len(req.OrderType) > 0 {
		placeholders := make([]string, len(req.OrderType))
		for i, v := range req.OrderType {
			placeholders[i] = "?"
			args = append(args, strings.ToUpper(v))
		}
		where += fmt.Sprintf(" AND o.order_type IN (%s) ", strings.Join(placeholders, ","))
	}

	if len(req.Status) > 0 {
		placeholders := make([]string, len(req.Status))
		for i, v := range req.Status {
			placeholders[i] = "?"
			args = append(args, strings.ToUpper(v))
		}
		where += fmt.Sprintf(" AND o.brand_status IN (%s) ", strings.Join(placeholders, ","))
	}

	return historyFilter{From: fromClause, Where: where, Args: args}
}

func (r *OrdersRepository) GetHistory(ctx context.Context, merchantID string, req models.OrderHistoryRequest) ([]models.Order, int, int64, int, int, error) {

	// =========================
	// 1️⃣ BUILD WHERE + ARGS
	// =========================
	filter := buildHistoryFilter(merchantID, req)

	// =========================
	// 2️⃣ PAGINATION (IDS ONLY)
	// =========================
	limit := 50
	if req.Limit != nil && *req.Limit > 0 {
		limit = *req.Limit
	}

	page := 1
	if req.Page != nil && *req.Page > 0 {
		page = *req.Page
	}

	countQuery := `
		SELECT COUNT(*), COALESCE(SUM(o.price), 0)
	` + filter.From + filter.Where

	var totalItems int
	var totalRevenue int64
	if err := dbx.GetDB(ctx, r.database).QueryRowContext(ctx, countQuery, filter.Args...).Scan(&totalItems, &totalRevenue); err != nil {
		return nil, 0, 0, page, limit, err
	}

	offset := (page - 1) * limit

	// =========================
	// 3️⃣ FETCH ORDER IDS
	// =========================
	query := `
		SELECT o.order_id
	` + filter.From + filter.Where + `
		ORDER BY o.creation_date DESC
		LIMIT ? OFFSET ?
	`

	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, query, filter.argsWith(limit, offset)...)
	if err != nil {
		return nil, 0, 0, page, limit, err
	}
	defer rows.Close()

	var orderIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, 0, 0, page, limit, err
		}
		orderIDs = append(orderIDs, id)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, 0, page, limit, err
	}

	if len(orderIDs) == 0 {
		return []models.Order{}, totalItems, totalRevenue, page, limit, nil
	}

	// =========================
	// 4️⃣ BUILD IN (...) FILTER
	// =========================
	whereFilter := InFilter("o.order_id", orderIDs)

	orderBy := " ORDER BY o.creation_date DESC "

	// =========================
	// 5️⃣ FETCH FULL ORDERS
	// =========================
	orders, err := r.ordersFetcher.FetchAndBuildOrders(
		ctx,
		merchantID,
		whereFilter,
		orderBy,
		"",
	)
	if err != nil {
		return nil, 0, 0, page, limit, err
	}

	// 6️⃣ RÉOUVERTURE POSSIBLE (lot C conformité caisse) : la caisse masque le
	// bouton quand fiscal.ReopenOrder refuserait (journée clôturée, paiement
	// dans un registre fermé). Une requête pour la page.
	reopenable, err := fiscal.ReopenableOrders(ctx, dbx.GetDB(ctx, r.database), orderIDs)
	if err != nil {
		return nil, 0, 0, page, limit, err
	}
	for i := range orders {
		if ok, found := reopenable[orders[i].OrderID]; found {
			canReopen := ok
			orders[i].CanReopen = &canReopen
		}
	}

	return orders, totalItems, totalRevenue, page, limit, nil
}

const (
	labelTypeMOP       = "mop"
	labelTypeOrderType = "order_type"

	// summaryLabelLang fige la langue des libelles du resume.
	// TODO(i18n) : brancher sur la langue du marchand (table
	// merchant_translation_languages) quand le multilingue sera active.
	summaryLabelLang = "FR"

	// summaryScope restreint le perimetre du resume par rapport a celui de la
	// liste : une commande annulee ou a prix nul reste affichee (le POS a un
	// filtre « supprimees ») mais ne doit peser ni dans le CA ni dans le
	// nombre de couverts. C'est pourquoi OrdersCount et TotalItems different.
	// DENIED (refus ou delai d'acceptation depasse Uber Eats) et
	// DELIVERY_FAILED / DELIVERY_CANCELED sont aussi des commandes sans vente :
	// leurs paiements sont desactives, elles ne doivent pas peser dans le CA.
	summaryScope = " AND upper(o.brand_status) NOT IN ('CANCELED','DELETED','DENIED','DELIVERY_CANCELED','DELIVERY_FAILED') AND o.price > 0 "
)

// GetHistorySummary agrege TOUTE la periode filtree, sans pagination, pour que
// le POS affiche le resume de la journee des la premiere page.
//
// Le filtre est celui de GetHistory (buildHistoryFilter), restreint par
// summaryScope. Les libelles sont resolus apres agregation, jamais par une
// jointure : voir loadLabels.
func (r *OrdersRepository) GetHistorySummary(ctx context.Context, merchantID string, req models.OrderHistoryRequest) (models.OrderHistorySummary, error) {
	filter := buildHistoryFilter(merchantID, req)
	where := filter.Where + summaryScope
	db := dbx.GetDB(ctx, r.database)

	summary := models.OrderHistorySummary{
		ByChannel: []models.ChannelSummaryRow{},
		ByPayment: []models.PaymentSummaryRow{},
	}

	labels, err := r.loadLabels(ctx, labelTypeMOP, labelTypeOrderType)
	if err != nil {
		return summary, err
	}

	// --- 1) Ventilation par canal (marque x type de commande) ---------------
	// Les totaux globaux sont derives de ces lignes plutot que recalcules par
	// une requete distincte : le total affiche ne peut donc pas diverger de la
	// somme des sections.
	//
	// GROUP BY sur les expressions completes (et non sur des positions
	// ordinales) : seule forme acceptee sans reserve par MySQL comme par
	// Postgres.
	channelQuery := `
		SELECT COALESCE(o.brand, 'WELLO_RESTO'),
		       COALESCE(o.order_type, ''),
		       COUNT(*),
		       COALESCE(SUM(o.price), 0),
		       COALESCE(SUM(o.places_settings), 0)
	` + filter.From + where + `
		GROUP BY COALESCE(o.brand, 'WELLO_RESTO'), COALESCE(o.order_type, '')
		ORDER BY COALESCE(o.brand, 'WELLO_RESTO'), COALESCE(o.order_type, '')
	`

	channelRows, err := db.QueryContext(ctx, channelQuery, filter.Args...)
	if err != nil {
		return summary, err
	}
	defer channelRows.Close()

	for channelRows.Next() {
		var row models.ChannelSummaryRow
		var covers int64
		if err := channelRows.Scan(&row.Brand, &row.OrderType, &row.OrdersCount, &row.Total, &covers); err != nil {
			return summary, err
		}

		row.OrderTypeLabel = resolveLabel(labels, labelTypeOrderType, row.OrderType)
		summary.ByChannel = append(summary.ByChannel, row)

		summary.OrdersCount += row.OrdersCount
		summary.TotalRevenue += row.Total
		summary.CoversCount += covers
	}
	if err := channelRows.Err(); err != nil {
		return summary, err
	}

	// --- 2) Ventilation par moyen de paiement ------------------------------
	// SUM(p.amount) est deja NET : un remboursement est stocke comme un
	// paiement de montant negatif portant le meme mop (ProcessRefund). La
	// seconde somme isole cette part pour pouvoir l'afficher, car elle seule
	// explique l'ecart entre TotalRevenue (somme des TTC, inchangee par un
	// remboursement) et la somme des paiements.
	//
	// Le nombre de paiements exclut les remboursements, mais garde les lignes
	// dont operation_type est NULL (paiements anterieurs a cette colonne).
	//
	// Le LEFT JOIN customer est indispensable : la branche Search du filtre
	// reference des colonnes de c.
	paymentFrom := ` FROM payments p
		INNER JOIN orders o ON o.order_id = p.order_id
		LEFT JOIN customer c ON o.customer_id = c.customer_id `

	paymentQuery := `
		SELECT p.mop,
		       COALESCE(SUM(p.amount), 0),
		       COALESCE(SUM(CASE WHEN p.operation_type = 'REFUND' THEN p.amount ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN p.operation_type = 'REFUND' THEN 0 ELSE 1 END), 0)
	` + paymentFrom + where + `
		  AND p.enabled = TRUE
		GROUP BY p.mop
		ORDER BY p.mop
	`

	paymentRows, err := db.QueryContext(ctx, paymentQuery, filter.Args...)
	if err != nil {
		return summary, err
	}
	defer paymentRows.Close()

	for paymentRows.Next() {
		var row models.PaymentSummaryRow
		var refunds int64
		if err := paymentRows.Scan(&row.MOP, &row.Total, &refunds, &row.PaymentsCount); err != nil {
			return summary, err
		}

		row.Label = resolveLabel(labels, labelTypeMOP, row.MOP)
		summary.ByPayment = append(summary.ByPayment, row)
		summary.RefundsTotal += refunds
	}
	if err := paymentRows.Err(); err != nil {
		return summary, err
	}

	return summary, nil
}

// loadLabels charge les libelles demandes dans une map indexee "type|valeur".
//
// La resolution se fait ici, en Go, et non par un JOIN dans les requetes
// d'agregat, pour deux raisons :
//
//   - la table labels n'a qu'une PK sur id, rien n'y garantit l'unicite de
//     (label_value, label_type, lang) ; un doublon multiplierait les lignes
//     agregees et fausserait silencieusement les SUM ;
//   - l'INNER JOIN pratique ailleurs (accounting, reports) fait disparaitre du
//     resultat toute ligne dont le code n'a pas de libelle. Acceptable pour un
//     export comptable, pas pour un total qui doit se reconcilier a l'ecran.
func (r *OrdersRepository) loadLabels(ctx context.Context, labelTypes ...string) (map[string]string, error) {
	out := map[string]string{}
	if len(labelTypes) == 0 {
		return out, nil
	}

	placeholders := make([]string, len(labelTypes))
	args := make([]interface{}, 0, len(labelTypes)+1)
	args = append(args, summaryLabelLang)
	for i, labelType := range labelTypes {
		placeholders[i] = "?"
		args = append(args, labelType)
	}

	query := fmt.Sprintf(`
		SELECT label_type, label_value, label
		FROM labels
		WHERE lang = ? AND label_type IN (%s)
		ORDER BY id
	`, strings.Join(placeholders, ","))

	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var labelType, labelValue, label string
		if err := rows.Scan(&labelType, &labelValue, &label); err != nil {
			return nil, err
		}
		// ORDER BY id + ecrasement : en presence d'un doublon, c'est la ligne
		// la plus recente qui gagne, de facon deterministe.
		out[labelType+"|"+labelValue] = label
	}

	return out, rows.Err()
}

// resolveLabel retombe sur le code brut faute de libelle : une ligne du resume
// ne doit jamais s'afficher sans texte.
func resolveLabel(labels map[string]string, labelType, value string) string {
	if label := strings.TrimSpace(labels[labelType+"|"+value]); label != "" {
		return label
	}
	return value
}

func (r *OrdersRepository) GetPaymentsForOrder(ctx context.Context, orderID string) ([]models.Payment, error) {
	q := `
		SELECT order_id, payment_id, mop, amount, payment_date, enabled
		FROM payments
		WHERE order_id = ?
		ORDER BY payment_date ASC
	`

	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, q, orderID)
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

// ValidateProducts: check which products are blocked (return slice of product ids that are blocked)
func (r *OrdersRepository) ValidateProducts(ctx context.Context, tx *sql.Tx, merchantID int64, productIDs []int64) ([]int64, error) {
	if len(productIDs) == 0 {
		return nil, nil
	}
	placeholders := make([]string, len(productIDs))
	args := make([]interface{}, 0, len(productIDs)+1)
	for i, id := range productIDs {
		placeholders[i] = "?"
		args = append(args, id)
	}
	// merchant id as first arg — converti en string : products.merchant_Id est
	// une colonne varchar, pgx refuse d'y lier un int64 (MySQL coerçait).
	args = append([]interface{}{strconv.FormatInt(merchantID, 10)}, args...)
	// products.status / components.status sont des varchar : le `= 0` MySQL
	// coerçait toute valeur non numérique en 0 (donc « bloqué ») — Postgres
	// refuse la comparaison int/varchar. Traduit avec l'énumération explicite
	// des statuts bloquants déjà utilisée par GetUnavailableProducts ; seul le
	// cas pathologique d'un statut non numérique inconnu diverge (MySQL le
	// comptait bloqué, l'énumération non).
	query := fmt.Sprintf(`
SELECT DISTINCT p.product_id
FROM products p
LEFT JOIN (
    SELECT DISTINCT r.product_id
    FROM requires rq
    INNER JOIN recipes r ON r.recipe_id = rq.recipe_id
    INNER JOIN components c ON rq.component_id = c.component_id AND c.status IN ('0','out_of_stock','not_available') AND rq.enabled = true
) a ON a.product_id = p.product_id
WHERE p.merchant_id = ?
AND p.product_id IN (%s)
AND (CASE WHEN a.product_id IS NOT NULL THEN '0' ELSE p.status END) IN ('0','out_of_stock','not_available')
`, strings.Join(placeholders, ","))
	rows, err := dbx.Wrap(tx).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var blocked []int64
	for rows.Next() {
		var pid int64
		if err := rows.Scan(&pid); err != nil {
			return nil, err
		}
		blocked = append(blocked, pid)
	}
	return blocked, nil
}

func (r *OrdersRepository) GetMerchantPricingInfo(ctx context.Context, MerchantID string) (*models.MerchantPricingInfo, error) {
	// mp.merchant_id est varchar face au PK integer merchant.id — cast requis
	// en Postgres (MySQL coerçait), même pattern que le module auth.
	q := `
		SELECT m.timezone, mp.currency, COALESCE(mp.delivery_fees,0) as delivery_fees,
			   COALESCE(mp.delivery_fees_limit,0) as delivery_fees_limit,
			   COALESCE(mp.minimum_cart_for_delivery_order,0) as minimum_cart_for_delivery_order,
			   (SELECT tc.tva_rate FROM tva_categories tc WHERE tc.tva_id = -1) AS delivery_fees_tva_rate
		FROM merchant m
		JOIN merchant_parameters mp ON mp.merchant_id = ` + castChar("m.id") + `
		WHERE m.id = ? LIMIT 1;
		`
	var cfg models.MerchantPricingInfo
	var deliveryRate sql.NullFloat64
	row := dbx.GetDB(ctx, r.database).QueryRowContext(ctx, q, MerchantID)
	if err := row.Scan(&cfg.Timezone, &cfg.Currency, &cfg.DeliveryFees, &cfg.DeliveryFeesLimit, &cfg.MinimumCartForDeliveryOrder, &deliveryRate); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	if deliveryRate.Valid {
		cfg.DeliveryFeesTVARate = &deliveryRate.Float64
	}
	return &cfg, nil
}

func (r *OrdersRepository) GetUnavailableProducts(ctx context.Context, req *models.PricingRequest) ([]models.UnavailableProductInfo, error) {
	// Si aucun produit dans la requête, on retourne un tableau vide
	if len(req.Order.Products) == 0 {
		return []models.UnavailableProductInfo{}, nil
	}

	// 1. Extraction des IDs pour la clause IN
	productIDs := make([]interface{}, 0, len(req.Order.Products))
	for _, p := range req.Order.Products {
		productIDs = append(productIDs, p.ProductID)
	}

	// Génération des placeholders (?,?,?)
	placeholders := strings.TrimRight(strings.Repeat("?,", len(productIDs)), ",")

	// 2. La Query (Identique au PHP)
	// Le HAVING sans GROUP BY sur l'alias `status` (tolérance MySQL) est
	// remplacé par une sous-requête filtrée en WHERE — valide dans les deux
	// dialectes, même résultat.
	query := fmt.Sprintf(`
       SELECT product_id, name, status FROM (
           SELECT
               p.product_id,
               p.name,
               CASE
                   WHEN a.product_id IS NOT NULL THEN 'out_of_stock' -- Composant manquant = Indisponible (changer par "missing_component")
                   ELSE p.status                        -- Sinon statut du produit
               END as status
           FROM products p
           LEFT JOIN (
               SELECT DISTINCT r.product_id
               FROM requires rq
               INNER JOIN recipes r ON r.recipe_id = rq.recipe_id
               INNER JOIN components c ON rq.component_id = c.component_id
                   AND c.status IN ('0','out_of_stock','not_available') -- Composant inactif/épuisé ('not_available' = valeur écrite par le toggle POS)
                   AND rq.enabled = TRUE -- Recette active
           ) a ON a.product_id = p.product_id
           WHERE p.merchant_id = ?
           AND p.product_id IN (%s)
       ) filtered
       WHERE status NOT IN ('available','1')
    `, placeholders)

	// 3. Préparation des arguments (MerchantID + Liste des ProductIDs)
	args := make([]interface{}, 0, len(productIDs)+1)
	args = append(args, req.MerchantID)
	args = append(args, productIDs...)

	// 4. Exécution
	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// 5. Mapping des résultats
	results := []models.UnavailableProductInfo{}

	for rows.Next() {
		var info models.UnavailableProductInfo
		// Scan doit correspondre à l'ordre du SELECT : product_id, name, status
		if err := rows.Scan(&info.ProductID, &info.Name, &info.Status); err != nil {
			return nil, err
		}
		results = append(results, info)
	}

	// Vérification d'erreurs post-itération
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return results, nil
}

func (r *OrdersRepository) GetProductsForPricing(ctx context.Context, req *models.PricingRequest) ([]models.DBProduct, error) {
	if len(req.Order.Products) == 0 {
		return []models.DBProduct{}, nil
	}

	productIDs := make([]string, 0)
	for _, p := range req.Order.Products {
		productIDs = append(productIDs, p.ProductID)
	}

	placeholders := strings.TrimRight(strings.Repeat("?,", len(productIDs)), ",")

	query := fmt.Sprintf(`
		SELECT 
		    p.product_id,
		    p.name,
		    p.price,
		    p.price_take_away,
		    p.price_delivery,
		    tva_in.tva_rate AS tva_rate_in,
		    tva_delivery.tva_rate AS tva_rate_delivery,
		    tva_take_away.tva_rate AS tva_rate_take_away
		FROM products p
		INNER JOIN tva_categories tva_in ON tva_in.tva_id = p.tva_in_id
		INNER JOIN tva_categories tva_delivery ON tva_delivery.tva_id = p.tva_delivery_id
		INNER JOIN tva_categories tva_take_away ON tva_take_away.tva_id = p.tva_take_away_id
		WHERE p.merchant_id = ?
		AND p.product_id IN (%s)
	`, placeholders)

	args := []interface{}{req.MerchantID}
	for _, id := range productIDs {
		args = append(args, id)
	}

	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, query, args...)
	if err != nil {
		logger.FromContext(ctx).Error(err.Error())
		return nil, err
	}
	defer rows.Close()

	out := []models.DBProduct{}

	for rows.Next() {
		p := models.DBProduct{}
		err := rows.Scan(
			&p.ProductID,
			&p.Name,
			&p.Price,
			&p.PriceTakeAway,
			&p.PriceDelivery,
			&p.TVARateIn,
			&p.TVARateDelivery,
			&p.TVARateTakeAway,
		)
		if err != nil {
			logger.FromContext(ctx).Error(err.Error())
			return nil, err
		}
		out = append(out, p)
	}

	return out, nil
}

// pricingLocalTime lit req.Time ("2006-01-02 15:04:05", heure locale du
// merchant, posée par ComputePricing).
//
// Les promotions sont évaluées dans le calendrier et à l'heure de mur du
// merchant, jamais à l'horloge UTC de la base — même convention que les
// disponibilités horaires produits (module availabilities) :
//   - créneaux discounts_schedules (« 12h–14h le lundi », été comme hiver) :
//     jour et heure locaux, intervalle [début, fin[ ; une fin à 00:00 signifie
//     « jusqu'à minuit » (ex. 19:00–00:00) ;
//   - dates de validité (« du 1er au 31 octobre ») : le back-office les stocke
//     à minuit UTC de la date choisie ; comparées en dates calendaires à la
//     date locale, fin incluse (avant : comparées à l'instant, la promotion
//     démarrait à 1–2 h du matin et s'arrêtait à 1–2 h le dernier jour).
func pricingLocalTime(reqTime string) (time.Time, error) {
	t, err := time.Parse("2006-01-02 15:04:05", reqTime)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid pricing time %q: %w", reqTime, err)
	}
	return t, nil
}

// GetDiscounts charge les promotions actives à l'instant de req (heure locale
// du merchant), par ordre de priorité (prefered_order).
//
//   - discount_order_type NULL = tous les modes (commentaire du schéma, valeur
//     écrite par le back-office quand aucun mode n'est coché) : lu via
//     COALESCE, un NULL scanné dans une string faisait échouer tout le
//     pricing du merchant tant que la promotion était active ;
//   - min_order_unit, nullable, même traitement ; min_order_value
//     (double precision) est lu en float64 puis arrondi ;
//   - enabled = FALSE (promotion supprimée dans le back-office) exclue, comme
//     les listes ScanNOrder/Kiosk — elle continuait sinon à s'appliquer ;
//   - créneaux désactivés ignorés, et une promotion n'est renvoyée qu'une
//     fois même si plusieurs créneaux correspondent (la jointure dupliquait
//     la ligne, et une promotion cumulable s'appliquait alors plusieurs fois).
func (r *OrdersRepository) GetDiscounts(ctx context.Context, req *models.PricingRequest) ([]*models.DBDiscount, error) {
	localTime, err := pricingLocalTime(req.Time)
	if err != nil {
		return nil, err
	}
	localDate := localTime.Format("2006-01-02")
	clock := localTime.Format("15:04:05")

	// discount_id renvoyé = discount_id_new en texte (chantier ids entiers,
	// étape 2) : le POS le renvoie tel quel dans orderitems.discount_id
	// (integer). L'ancien varchar valait "discount-<uuid>" pour toute
	// promotion créée depuis le Sprint 2 (hotfix 22P02 du 2026-10-19). Les
	// trois requêtes du pricing (ici, GetDiscountProducts,
	// GetDiscountProductOptions) doivent rester sur la même clé : la map des
	// produits est indexée par cette valeur.
	query := fmt.Sprintf(`
		SELECT
			d.discount_id_new::text,
			COALESCE(d.discount_order_type, ''),
			d.discount_code,
			d.discount_name,
			d.discount_desc,
			d.discount_value,
			d.discount_unit,
			d.min_order_value,
			COALESCE(d.min_order_unit, ''),
			d.max_discount_value,
			d.max_discount_unit,
			d.discounted_quantity,
			d.is_cumulative,
			d.available,
			d.prefered_order
		FROM discounts d
		LEFT JOIN discounts_schedules ds ON ds.discount_id_new = d.discount_id_new AND ds.enabled = TRUE
		WHERE d.merchant_id = ?
		  AND %[1]s <= ?
		  AND (d.valid_to IS NULL OR %[2]s >= ?)
		  AND ((ds.available_from <= ? AND (ds.available_to > ? OR ds.available_to = '00:00:00') AND ds.day_of_week = ?)
		       OR NOT d.is_time_limited)
		  AND d.available = TRUE
		  AND d.enabled = TRUE
		ORDER BY d.prefered_order ASC, d.discount_id_new ASC
	`, dbx.UTCDate("d.valid_from"), dbx.UTCDate("d.valid_to"))

	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, query, req.MerchantID, localDate, localDate, clock, clock, req.DayOfWeek)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*models.DBDiscount
	seen := map[string]bool{}

	for rows.Next() {
		var d models.DBDiscount
		var minOrderValue float64
		err := rows.Scan(
			&d.DiscountID,
			&d.DiscountOrderType,
			&d.DiscountCode,
			&d.DiscountName,
			&d.DiscountDesc,
			&d.DiscountValue,
			&d.DiscountUnit,
			&minOrderValue,
			&d.MinOrderUnit,
			&d.MaxDiscountValue,
			&d.MaxDiscountUnit,
			&d.DiscountedQuantity,
			&d.IsCumulative,
			&d.Available,
			&d.PreferredOrder,
		)
		if err != nil {
			return nil, err
		}
		if seen[d.DiscountID] {
			continue
		}
		seen[d.DiscountID] = true
		d.MinOrderValue = int(math.Round(minOrderValue))

		out = append(out, &d)
	}

	return out, rows.Err()
}

func (r *OrdersRepository) GetDiscountProducts(ctx context.Context, merchantID string) (map[string]map[string]*models.DiscountProductInfo, error) {
	query := `
		SELECT dp.discount_id_new::text, dp.product_id, dp.new_price
		FROM discounts_products dp
		INNER JOIN discounts d ON d.discount_id_new = dp.discount_id_new
		WHERE d.merchant_id = ?
	`

	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, query, merchantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]map[string]*models.DiscountProductInfo{}

	for rows.Next() {
		var discountID, productID string
		var newPrice sql.NullInt64

		if err := rows.Scan(&discountID, &productID, &newPrice); err != nil {
			return nil, err
		}

		if _, exists := out[discountID]; !exists {
			out[discountID] = map[string]*models.DiscountProductInfo{}
		}

		// new_price NULL reste nil (pas de prix saisi), jamais 0 : un produit
		// d'une promotion NEWPRICE sans prix devenait sinon gratuit.
		var p *int
		if newPrice.Valid {
			v := int(newPrice.Int64)
			p = &v
		}

		out[discountID][productID] = &models.DiscountProductInfo{
			ProductID: productID,
			NewPrice:  p,
		}
	}

	return out, nil
}

// GetDiscountProductOptions charge les contraintes d'options des promotions
// (discounts_products_options), indexées discount_id → product_id → options.
//
// Pas de filtre horaire ici : la map n'est consultée que pour les promotions
// déjà retenues par GetDiscounts (créneaux, dates, suppression). L'ancienne
// jointure sur discounts_schedules, sans jour de la semaine, ne faisait que
// dupliquer les lignes.
//
// Bug corrigé : le Scan lisait option_id dans discountID et discount_id dans
// optionID (ordre du SELECT) — la map était indexée par option, aucune
// contrainte d'option n'était jamais trouvée par applyDiscounts.
func (r *OrdersRepository) GetDiscountProductOptions(ctx context.Context, merchantID string) (map[string]map[string][]models.DiscountOptionInfo, error) {
	query := `
		SELECT dpo.discount_id_new::text, dpo.product_id, dpo.option_id, dpo.new_price, dpo.is_option_mandatory
		FROM discounts_products_options dpo
		INNER JOIN discounts d ON d.discount_id_new = dpo.discount_id_new
		WHERE d.merchant_id = ?
		  AND d.available = TRUE
		  AND d.enabled = TRUE
	`

	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, query, merchantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]map[string][]models.DiscountOptionInfo{}

	for rows.Next() {
		var discountID, productID, optionID string
		var newPrice sql.NullInt64
		var mandatory sql.NullBool

		if err := rows.Scan(&discountID, &productID, &optionID, &newPrice, &mandatory); err != nil {
			return nil, err
		}

		if _, exists := out[discountID]; !exists {
			out[discountID] = map[string][]models.DiscountOptionInfo{}
		}

		var np *int
		if newPrice.Valid {
			v := int(newPrice.Int64)
			np = &v
		}

		out[discountID][productID] = append(out[discountID][productID], models.DiscountOptionInfo{
			OptionID:          optionID,
			IsOptionMandatory: mandatory.Bool,
			NewPrice:          np,
		})
	}

	return out, rows.Err()
}

// rewardSelectSQL : colonnes et jointure communes aux deux lectures de
// récompenses de GetRewards. L'établissement est celui de la récompense
// (COALESCE(cr.merchant_id, clp.merchant_id) : une récompense émise par
// l'ancien code pendant le déploiement n'a pas encore merchant_id).
//
// Une récompense porte sa propre configuration (migration 229) : minimum et
// plafond de la récompense, sinon ceux de son programme (récompenses émises
// avant). Une récompense créée à la main n'a pas de programme.
const rewardSelectSQL = `
	SELECT
	    cr.reward_id,
	    cr.reward_type,
	    cr.reward_order_type,
	    cr.reward_value,
	    COALESCE(cr.loyalty_program_id, ''),
	    cr.creation_date,
	    cr.is_used,
	    cr.expires_at,
	    COALESCE(cr.min_order_value, clp.min_order_value, 0) AS min_order_value,
	    COALESCE(cr.max_discount_value, clp.max_discount_value) AS max_discount_value,
	    COALESCE(clp.max_rewards_per_order, 0) AS max_rewards_per_order
	FROM customer_rewards cr
	LEFT JOIN customer_loyalty_programs clp ON clp.id = cr.loyalty_program_id
`

// GetRewards renvoie les récompenses applicables au calcul de prix. Elles
// sont lues en base par le serveur pour le client de la commande, sur tous
// les canaux, sans réglage (automatically_add_customer_rewards est supprimé,
// D3 de docs/fidelite-parcours-et-cadeaux.md). Une liste envoyée par la
// caisse ou le front (CustomerRequest.AvailableRewards) est ignorée.
//
//  1. Celles que le client peut encore utiliser : non utilisées, non
//     expirées, d'un programme de l'établissement de la commande.
//  2. Celles déjà consommées par la commande en cours de MODIFICATION, qui y
//     restent applicables au recalcul (appliedRewardIDs). Sans ce cas,
//     modifier une commande dont le produit offert est déjà consommé le
//     refaisait payer au plein tarif.
//
// Rien pour une commande Uber Eats ou Deliveroo, ni sans client identifié.
// L'ordre de sortie est celui dans lequel applyRewards les essaie
// (sortRewardsByPriority).
func (r *OrdersRepository) GetRewards(ctx context.Context, req *models.PricingRequest) ([]*models.DBReward, error) {
	if req.Order == nil || req.Order.Customer == nil || models.IsMarketplaceBrand(req.Order.Brand) {
		return []*models.DBReward{}, nil
	}
	if req.Order.Customer.CustomerID == nil || strings.TrimSpace(*req.Order.Customer.CustomerID) == "" {
		return []*models.DBReward{}, nil
	}
	customerID := strings.TrimSpace(*req.Order.Customer.CustomerID)
	db := dbx.GetDB(ctx, r.database)

	outMap := map[string]*models.DBReward{}
	collect := func(rows *sql.Rows, appliedToOrder bool) error {
		defer rows.Close()
		for rows.Next() {
			rw := &models.DBReward{}
			var maxDiscountValue sql.NullInt64
			var expiresAt sql.NullTime
			if err := rows.Scan(
				&rw.RewardID,
				&rw.RewardType,
				&rw.RewardOrderType,
				&rw.RewardValue,
				&rw.LoyaltyProgramID,
				&rw.CreationDate,
				&rw.IsUsed,
				&expiresAt,
				&rw.MinOrderValue,
				&maxDiscountValue,
				&rw.MaxRewardsPerOrder,
			); err != nil {
				return err
			}
			if maxDiscountValue.Valid {
				v := int(maxDiscountValue.Int64)
				rw.MaxDiscountValue = &v
			}
			if expiresAt.Valid {
				t := expiresAt.Time.UTC()
				rw.ExpiresAt = &t
			}
			rw.AppliedToOrder = appliedToOrder
			rw.ProductIDs = []string{}
			outMap[rw.RewardID] = rw
		}
		return rows.Err()
	}

	// 1. Récompenses encore utilisables (hors celles que le client garde pour
	// plus tard : ExcludedRewardIDs).
	rows, err := db.QueryContext(ctx, rewardSelectSQL+fmt.Sprintf(`
		WHERE cr.customer_id = ?
		  AND COALESCE(cr.merchant_id, clp.merchant_id) = ?
		  AND cr.is_used = FALSE
		  AND cr.usage_date IS NULL
		  AND cr.revoked_at IS NULL
		  AND (cr.expires_at IS NULL OR cr.expires_at > %s)
		  AND NOT (cr.reward_id::text = ANY(?))
	`, dbx.UTCNow()), customerID, req.MerchantID, excludedRewardIDs(req.Order.Customer))
	if err != nil {
		logger.FromContext(ctx).Error(err.Error())
		return nil, err
	}
	if err := collect(rows, false); err != nil {
		logger.FromContext(ctx).Error(err.Error())
		return nil, err
	}

	// 2. Récompenses déjà consommées par la commande en cours de modification.
	applied, err := r.appliedRewardIDs(ctx, req, customerID)
	if err != nil {
		logger.FromContext(ctx).Error(err.Error())
		return nil, err
	}
	if len(applied) > 0 {
		rows, err := db.QueryContext(ctx, rewardSelectSQL+`
			WHERE cr.reward_id = ANY(?)
			  AND cr.customer_id = ?
			  AND COALESCE(cr.merchant_id, clp.merchant_id) = ?
			  AND NOT (cr.reward_id::text = ANY(?))
		`, applied, customerID, req.MerchantID, excludedRewardIDs(req.Order.Customer))
		if err != nil {
			logger.FromContext(ctx).Error(err.Error())
			return nil, err
		}
		if err := collect(rows, true); err != nil {
			logger.FromContext(ctx).Error(err.Error())
			return nil, err
		}
	}

	if len(outMap) == 0 {
		return []*models.DBReward{}, nil
	}

	// Produits offerts : ceux de la récompense, sinon ceux de son programme
	// (récompenses émises avant la migration 229).
	ids := make([]string, 0, len(outMap))
	for id := range outMap {
		ids = append(ids, id)
	}
	rows2, err := db.QueryContext(ctx, `
		SELECT crp.reward_id::text, crp.product_id
		FROM customer_reward_products crp
		WHERE crp.reward_id::text = ANY(?)
		UNION
		SELECT cr.reward_id::text, clprp.product_id
		FROM customer_rewards cr
		JOIN customer_loyalty_program_reward_products clprp ON clprp.loyalty_program_id = cr.loyalty_program_id
		WHERE cr.reward_id::text = ANY(?)
		  AND NOT EXISTS (SELECT 1 FROM customer_reward_products x WHERE x.reward_id = cr.reward_id)
		ORDER BY 2
	`, ids, ids)
	if err != nil {
		logger.FromContext(ctx).Error(err.Error())
		return nil, err
	}
	defer rows2.Close()

	for rows2.Next() {
		var rewardID, productID string
		if err := rows2.Scan(&rewardID, &productID); err != nil {
			logger.FromContext(ctx).Error(err.Error())
			return nil, err
		}
		if rw := outMap[rewardID]; rw != nil {
			rw.ProductIDs = append(rw.ProductIDs, productID)
		}
	}
	if err := rows2.Err(); err != nil {
		return nil, err
	}

	out := make([]*models.DBReward, 0, len(outMap))
	for _, rw := range outMap {
		out = append(out, rw)
	}
	sortRewardsByPriority(out)
	return out, nil
}

// GetLoyaltyOutlook lit les programmes de fidélité de l'établissement qui
// comptent les commandes (enabled, comme CustomersRepository.
// UpdateLoyaltyFromOrder), la progression du client et, pour un parcours, ses
// étapes : de quoi calculer l'annonce « la prochaine fois »
// (computeNextRewards). Rien sans client, ni pour Uber Eats et Deliveroo.
func (r *OrdersRepository) GetLoyaltyOutlook(ctx context.Context, req *models.PricingRequest) ([]loyaltyOutlook, error) {
	if req.Order == nil || req.Order.Customer == nil || req.Order.Customer.CustomerID == nil || models.IsMarketplaceBrand(req.Order.Brand) {
		return nil, nil
	}
	customerID := strings.TrimSpace(*req.Order.Customer.CustomerID)
	if customerID == "" {
		return nil, nil
	}
	db := dbx.GetDB(ctx, r.database)
	rows, err := db.QueryContext(ctx, `
		SELECT p.id, COALESCE(p.name, ''), COALESCE(p.type, ''), COALESCE(p.target_value, 0),
		       COALESCE(p.target_order_type, ''), COALESCE(p.reward_type, ''), COALESCE(p.reward_value, 0),
		       COALESCE(p.journey_end, 'loop'), COALESCE(pr.current_value, 0)
		FROM customer_loyalty_programs p
		LEFT JOIN customer_loyalty_progress pr ON pr.loyalty_program_id = p.id AND pr.customer_id = ?
		WHERE p.merchant_id = ? AND p.enabled = TRUE
		ORDER BY p.id`, customerID, req.MerchantID)
	if err != nil {
		return nil, err
	}
	var out []loyaltyOutlook
	index := map[string]int{}
	for rows.Next() {
		var p loyaltyOutlook
		var end string
		if err := rows.Scan(&p.ID, &p.Name, &p.Type, &p.TargetValue, &p.OrderTypes, &p.RewardType, &p.RewardValue, &end, &p.Current); err != nil {
			rows.Close()
			return nil, err
		}
		p.Loop = end != "stop"
		index[p.ID] = len(out)
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	ids := make([]string, 0, len(out))
	for _, p := range out {
		ids = append(ids, p.ID)
	}

	prodRows, err := db.QueryContext(ctx, `
		SELECT loyalty_program_id, product_id FROM customer_loyalty_program_reward_products
		WHERE loyalty_program_id = ANY(?) ORDER BY product_id`, ids)
	if err != nil {
		return nil, err
	}
	for prodRows.Next() {
		var pid, product string
		if err := prodRows.Scan(&pid, &product); err != nil {
			prodRows.Close()
			return nil, err
		}
		out[index[pid]].ProductIDs = append(out[index[pid]].ProductIDs, product)
	}
	prodRows.Close()

	stepRows, err := db.QueryContext(ctx, `
		SELECT s.loyalty_program_id, s.label, s.orders_required, s.reward_type, s.reward_value, s.validity_days,
		       COALESCE((SELECT string_agg(sp.product_id, ',' ORDER BY sp.product_id) FROM customer_loyalty_program_step_products sp WHERE sp.step_id = s.id), '')
		FROM customer_loyalty_program_steps s
		WHERE s.loyalty_program_id = ANY(?)
		ORDER BY s.loyalty_program_id, s.position`, ids)
	if err != nil {
		return nil, err
	}
	defer stepRows.Close()
	for stepRows.Next() {
		var pid, products string
		var st loyaltyOutlookStep
		if err := stepRows.Scan(&pid, &st.Label, &st.OrdersRequired, &st.RewardType, &st.RewardValue, &st.ValidityDays, &products); err != nil {
			return nil, err
		}
		for _, p := range strings.Split(products, ",") {
			if p = strings.TrimSpace(p); p != "" {
				st.ProductIDs = append(st.ProductIDs, p)
			}
		}
		out[index[pid]].Steps = append(out[index[pid]].Steps, st)
	}
	return out, stepRows.Err()
}

// excludedRewardIDs : récompenses que le client garde pour plus tard
// (CustomerRequest.ExcludedRewardIDs), jamais nil (paramètre de ANY).
func excludedRewardIDs(c *models.CustomerRequest) []string {
	out := []string{}
	if c == nil {
		return out
	}
	for _, id := range c.ExcludedRewardIDs {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, id)
		}
	}
	return out
}

// appliedRewardIDs renvoie les récompenses déjà consommées par la commande
// que la requête est en train de recalculer et portées par ses lignes
// (produit offert, ou réduction répartie sur les lignes).
//
// Le POS n'envoie pas l'identifiant de la commande au recalcul, mais l'
// order_item_id de ses lignes déjà enregistrées : la base dit alors quelle
// récompense chacune porte (orderitems.reward_id). Rien n'est cru sur parole :
// la ligne doit appartenir au marchand, la récompense doit avoir été
// consommée par la commande de cette ligne et appartenir au client de la
// commande. Une réduction d'une ancienne commande, passée par un paiement
// REWARD, n'est portée par aucune ligne : elle n'est pas reprise (le
// recalcul ne doit pas la doubler).
func (r *OrdersRepository) appliedRewardIDs(ctx context.Context, req *models.PricingRequest, customerID string) ([]string, error) {
	itemIDs := positiveIntIDs(req.Order.Products)
	if len(itemIDs) == 0 {
		return nil, nil
	}
	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, `
		SELECT DISTINCT oi.reward_id::text
		FROM orderitems oi
		INNER JOIN customer_rewards cr ON cr.reward_id = oi.reward_id AND cr.used_on_order_id = oi.order_id
		WHERE oi.order_item_id = ANY(?)
		  AND oi.merchant_id = ?
		  AND cr.customer_id = ?
	`, itemIDs, req.MerchantID, customerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// positiveIntIDs extrait les order_item_id numériques (entiers strictement
// positifs tenant dans un integer) des lignes d'une requête : toute autre
// valeur ferait échouer la requête SQL (22P02, 22003) et donc le calcul de prix.
func positiveIntIDs(products []models.OrderProductPayload) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range products {
		if p.OrderItemID == nil {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(*p.OrderItemID), 10, 32)
		if err != nil || n <= 0 {
			continue
		}
		id := strconv.FormatInt(n, 10)
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
func (r *OrdersRepository) GetEstimatedDistributionTime(ctx context.Context, req *models.PricingRequest, count int) (int, error) {
	sec, _, err := distributiontime.EstimatedSeconds(ctx, r.database, req.MerchantID, count)
	if err != nil {
		logger.FromContext(ctx).Error(err.Error())
		return 0, err
	}

	return sec, nil
}

func (r *OrdersRepository) GetConfigurationOptionPrices(ctx context.Context, optionIDs []string) (map[string]int, error) {

	if len(optionIDs) == 0 {
		return map[string]int{}, nil
	}

	placeholders := strings.TrimRight(strings.Repeat("?,", len(optionIDs)), ",")
	query := fmt.Sprintf(`
        SELECT id, extra_price
        FROM configurable_attribute_options
        WHERE id IN (%s)
    `, placeholders)

	args := make([]interface{}, len(optionIDs))
	for i, id := range optionIDs {
		args[i] = id
	}

	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]int{}

	for rows.Next() {
		var (
			id    string
			price int
		)
		if err := rows.Scan(&id, &price); err != nil {
			return nil, err
		}
		out[id] = price
	}

	return out, nil
}

func (r *OrdersRepository) ExistsByBrandOrderID(ctx context.Context, brand, brandOrderID string) (bool, error) {
	var exists bool
	db := dbx.GetDB(ctx, r.database)

	// La requête SELECT 1 est très légère pour la DB
	query := `
		SELECT EXISTS(
			SELECT 1 
			FROM orders 
			WHERE brand = ? 
			  AND brand_order_id = ?
		)
	`

	err := db.QueryRowContext(ctx, query, brand, brandOrderID).Scan(&exists)
	if err != nil {
		return false, err
	}

	return exists, nil
}
