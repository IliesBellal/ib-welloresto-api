package orders

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/deliveryzone"
	"welloresto-api/internal/orderfees"

	"go.uber.org/zap"
)

type OrdersFetcher struct {
	database *sql.DB
}

func NewOrdersFetcher(db *sql.DB) *OrdersFetcher {
	return &OrdersFetcher{
		database: db}
}

// castChar retourne un cast texte de expr selon le dialecte, pour les
// jointures entre colonnes integer et varchar que MySQL coerçait
// implicitement (Postgres exige le cast, et sa syntaxe CHAR nu signifie
// char(1) — d'où TEXT côté PG).
func castChar(expr string) string {
	if dbx.ActiveDialect() == dbx.Postgres {
		return "CAST(" + expr + " AS TEXT)"
	}
	return "CAST(" + expr + " AS CHAR)"
}

// frozenProductVATRateSQL renvoie le taux d'une ligne pour un type de service
// (IN, DELIVERY, TAKE_AWAY) tel que renvoyé aux clients (tva_rate_in /
// _delivery / _take_away) : pour une commande close, le taux figé sur la ligne
// à la vente (migration 164) remplace celui du produit pour le type de la
// commande — une facture ou un ticket réédité garde ainsi son taux même si le
// catalogue a changé depuis. Une commande ouverte garde les taux du produit :
// la caisse recalcule elle-même ses totaux à partir des trois taux quand on
// change le type de service, et le taux figé sera recalculé à l'enregistrement.
// categoryAlias est l'alias de tva_categories joint sur la catégorie produit
// du type donné ; "IN" couvre tout type autre que DELIVERY et TAKE_AWAY, comme
// la dérivation des rapports (models.OrderItemTVAIDSQL).
func frozenProductVATRateSQL(serviceType, categoryAlias string) string {
	typeMatches := "o.order_type = '" + serviceType + "'"
	if serviceType == "IN" {
		typeMatches = "COALESCE(o.order_type, '') NOT IN ('DELIVERY', 'TAKE_AWAY')"
	}
	return "CASE WHEN o.state = 'CLOSED' AND oi.tva_rate IS NOT NULL AND " + typeMatches +
		" THEN oi.tva_rate ELSE " + categoryAlias + ".tva_rate END"
}

func (r *OrdersFetcher) FetchAndBuildOrders(ctx context.Context, merchantID string, whereFilters QueryFilter, orderByFilter, limitsFilters string) ([]models.Order, error) {

	// 1️⃣ Récupération dynamique de la DB ou de la Transaction depuis le
	// contexte, avec rebind des placeholders selon le dialecte (le SQL final —
	// fragments statiques + whereFilters.SQL — est rebindé d'un bloc à
	// l'exécution, cf. 02-security-fix-orders-builder.md).
	db := dbx.GetDB(ctx, r.database)

	// --- HELPER FUNCTIONS ---
	// Le helper utilise maintenant 'db' (qui peut être un *sql.DB ou un *sql.Tx)
	runQuery := func(step string, query string, args ...interface{}) (*sql.Rows, error) {
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, fmt.Errorf("%s query error: %w", step, err)
		}
		return rows, nil
	}

	// args pour les requêtes filtrées par whereFilters : merchantID d'abord (son `?`
	// apparaît toujours en premier dans le SQL), puis les args de whereFilters dans
	// l'ordre de leurs `?` respectifs.
	filteredArgs := func() []interface{} {
		args := make([]interface{}, 0, 1+len(whereFilters.Args))
		args = append(args, merchantID)
		args = append(args, whereFilters.Args...)
		return args
	}

	// --- 9. LOCATIONS ---
	locationsByOrderID := map[string][]models.Location{}
	{
		step := "locations"
		q := `SELECT ol.order_id, ol.location_id, l.location_name, l.location_desc
		FROM orders o
		INNER JOIN order_location ol on ol.order_id = o.order_id
		INNER JOIN locations l on l.merchant_id = o.merchant_id and l.location_id = ol.location_id
		-- LEFT JOIN delivery_session_order dso ON dso.order_id = o.order_id
		-- LEFT JOIN delivery_session ds ON ds.id = dso.delivery_session_id
		WHERE o.merchant_id = ? ` + whereFilters.SQL

		rows, err := runQuery(step, q, filteredArgs()...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var locationName, locationDesc, orderID, locationID sql.NullString
			if err := rows.Scan(&orderID, &locationID, &locationName, &locationDesc); err != nil {
				return nil, err
			}
			locationsByOrderID[orderID.String] = append(locationsByOrderID[orderID.String], models.Location{
				OrderID: &orderID.String, LocationID: locationID.String, LocationName: locationName.String, LocationDesc: helpers.NullStringToPtr(locationDesc),
			})
		}
	}

	// --- 3. COMPONENTS (Optimisation possible: filtrer par orderID si liste courte, sinon global) ---
	componentsMap := map[string][]models.ComponentUsage{}
	{
		step := "components"
		q := `
		SELECT r.product_id, c.component_id, c.name, c.component_price as price, c.status,
		rq.quantity, uomd.uom_desc
		FROM components c
		INNER JOIN requires rq ON c.component_id = rq.component_id AND rq.enabled IS TRUE
		INNER JOIN recipes r ON r.recipe_id = rq.recipe_id
		INNER JOIN unit_of_measure_desc uomd ON uomd.lang = 'FR' AND uomd.id = rq.unit_of_measure
		WHERE c.merchant_id = ? AND c.available = '1' AND rq.enabled IS TRUE`

		rows, err := runQuery(step, q, merchantID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var productID, name, uom, compID, status sql.NullString
			var price sql.NullInt64
			var qty sql.NullFloat64
			if err := rows.Scan(&productID, &compID, &name, &price, &status, &qty, &uom); err != nil {
				return nil, err
			}
			componentsMap[productID.String] = append(componentsMap[productID.String], models.ComponentUsage{
				ComponentID:   compID.String,
				Name:          name.String,
				ProductID:     productID.String,
				Price:         price.Int64,
				Quantity:      &qty.Float64,
				UnitOfMeasure: uom.String,
				Status:        status.String,
			})
		}
	}

	// --- 4. EXTRAS ---
	extrasMap := map[string][]models.OrderProductExtra{}
	{
		step := "extras"
		q := `
		SELECT e.order_item_id, e.id, e.order_id, e.product_id, ce.name, e.component_id, e.price
		FROM orders o
		INNER JOIN orderitems oi on o.order_id = oi.order_id and oi.merchant_id = o.merchant_id
		INNER JOIN extra e on e.order_item_id = oi.order_item_id
		INNER JOIN components ce on e.component_id = ce.component_id and ce.merchant_id = o.merchant_id
		-- LEFT JOIN delivery_session_order dso ON dso.order_id = o.order_id
		-- LEFT JOIN delivery_session ds ON ds.id = dso.delivery_session_id
		WHERE o.merchant_id = ? ` + whereFilters.SQL

		rows, err := runQuery(step, q, filteredArgs()...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var orderItemID, id, orderID, productID, compID, name sql.NullString
			var price sql.NullFloat64
			if err := rows.Scan(&orderItemID, &id, &orderID, &productID, &name, &compID, &price); err != nil {
				return nil, err
			}
			extrasMap[orderItemID.String] = append(extrasMap[orderItemID.String], models.OrderProductExtra{
				ID:          id.String,
				OrderItemID: orderItemID.String,
				OrderID:     orderID.String,
				ProductID:   productID.String,
				Name:        name.String,
				ComponentID: compID.String,
				Price:       price.Float64,
			})
		}
	}

	// --- 5. WITHOUTS ---
	withoutsMap := map[string][]models.OrderProductWithout{}
	{
		step := "withouts"
		q := `
		SELECT w.order_item_id, w.id, w.order_id, w.product_id, cw.name, w.component_id
		FROM orders o
		INNER JOIN orderitems oi on o.order_id = oi.order_id and oi.merchant_id = o.merchant_id
		INNER JOIN without w on w.order_item_id = oi.order_item_id
		INNER JOIN components cw on w.component_id = cw.component_id and cw.merchant_id = o.merchant_id
		-- LEFT JOIN delivery_session_order dso ON dso.order_id = o.order_id
		-- LEFT JOIN delivery_session ds ON ds.id = dso.delivery_session_id
		WHERE o.merchant_id = ? ` + whereFilters.SQL

		rows, err := runQuery(step, q, filteredArgs()...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var orderItemID, id, orderID, productID, compID, name sql.NullString
			if err := rows.Scan(&orderItemID, &id, &orderID, &productID, &name, &compID); err != nil {
				return nil, err
			}
			withoutsMap[orderItemID.String] = append(withoutsMap[orderItemID.String], models.OrderProductWithout{
				ID:          id.String,
				OrderItemID: orderItemID.String,
				OrderID:     orderID.String,
				ProductID:   productID.String,
				Name:        name.String,
				ComponentID: compID.String,
				Price:       0,
			})
		}
	}

	// --- 7. CLIENTS SNO ---
	/*
		snoClientsMap := map[string][]interface{}{}
		{
			step := "clientSNO"
			q := `
			SELECT DISTINCT ss.user_code, ss.user_name, oi.order_item_id, so.quantity
			FROM orderitems oi
			INNER JOIN session_orderitem so on so.order_item_id = oi.order_item_id
			INNER JOIN scannorder_session ss on so.user_code = ss.user_code
			INNER JOIN orders o ON o.order_id = oi.order_id
			-- LEFT JOIN delivery_session_order dso ON dso.order_id = o.order_id
			-- LEFT JOIN delivery_session ds ON ds.id = dso.delivery_session_id
			WHERE oi.merchant_id = ? ` + whereFilters + " " + orderByFilter

			rows, err := runQuery(step, q, merchantID)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			for rows.Next() {
				var userCode, userName, orderItemID sql.NullString
				var quantity sql.NullInt64
				if err := rows.Scan(&userCode, &userName, &orderItemID, &quantity); err != nil {
					return nil, err
				}
				clientObj := map[string]interface{}{"user_code": userCode.String, "user_name": userName.String, "quantity": quantity.Int64}
				snoClientsMap[orderItemID.String] = append(snoClientsMap[orderItemID.String], clientObj)
			}
		}*/

	// --- 11. CONFIG OPTIONS ---
	// --- Config Options ---
	type optKey struct {
		OrderItemID string
		AttrID      string
	}
	configurableOptionsMap := map[optKey][]models.ConfigurableOption{}
	{
		step := "configuration_attributes_options"
		q := `
		SELECT ca.id as configurable_attribute_id, oi.order_item_id, cao.id, cao.title, cao.extra_price,
		case when oic.id is null then false else true end as selected,
		COALESCE(oic.quantity, 0) as quantity, cao.max_quantity, cao.display_order
		FROM orders o
		INNER JOIN orderitems oi on oi.order_id = o.order_id
		INNER JOIN product_configurable_attribute pca on pca.product_id = ` + castChar("oi.product_id") + `
		INNER JOIN configurable_attributes ca on ` + castChar("ca.id") + ` = ` + castChar("pca.configurable_attribute_id") + `
		INNER JOIN configurable_attribute_options cao on ` + castChar("cao.configurable_attribute_id") + ` = ` + castChar("ca.id") + `
		LEFT JOIN order_item_configuration oic on oic.order_item_id = oi.order_item_id and cao.id = oic.configuration_attribute_option_id
		-- LEFT JOIN delivery_session_order dso ON dso.order_id = o.order_id
		-- LEFT JOIN delivery_session ds ON ds.id = dso.delivery_session_id
		WHERE o.merchant_id = ? ` + whereFilters.SQL

		rows, err := runQuery(step, q, filteredArgs()...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var attrID, orderItemID, id, title sql.NullString
			var extraPrice, displayOrder int
			var quantity, maxQuantity sql.NullInt64
			var selected sql.NullBool
			if err := rows.Scan(&attrID, &orderItemID, &id, &title, &extraPrice, &selected, &quantity, &maxQuantity, &displayOrder); err != nil {
				return nil, err
			}

			key := optKey{OrderItemID: orderItemID.String, AttrID: attrID.String}
			configurableOptionsMap[key] = append(configurableOptionsMap[key], models.ConfigurableOption{
				ID:                id.String,
				ConfigAttributeID: attrID.String,
				OrderItemID:       orderItemID.String,
				Title:             title.String,
				ExtraPrice:        extraPrice,
				Quantity:          int(quantity.Int64),
				MaxQuantity:       int(maxQuantity.Int64),
				Selected:          selected.Bool,
				DisplayOrder:      displayOrder,
			})
		}
		// Tri en Go plutôt qu'en SQL : le WHERE est composé par whereFilters.
		// Stable, pour garder l'ordre de lecture à rang égal.
		for _, opts := range configurableOptionsMap {
			sort.SliceStable(opts, func(i, j int) bool {
				if opts[i].DisplayOrder != opts[j].DisplayOrder {
					return opts[i].DisplayOrder < opts[j].DisplayOrder
				}
				// À rang égal : ordre de création (id numérique, donc longueur puis texte).
				if len(opts[i].ID) != len(opts[j].ID) {
					return len(opts[i].ID) < len(opts[j].ID)
				}
				return opts[i].ID < opts[j].ID
			})
		}
	}

	// --- 10. CONFIG ATTRIBUTES ---
	configurableAttributesMap := map[string][]models.ConfigurableAttribute{}
	{
		step := "configuration_attribute"
		q := `
		SELECT oi.order_item_id, ca.id, ca.title, ca.max_options, ca.attribute_type, pca.num_order
		FROM orders o
		INNER JOIN orderitems oi on oi.order_id = o.order_id
		INNER JOIN product_configurable_attribute pca on pca.product_id = ` + castChar("oi.product_id") + `
		INNER JOIN configurable_attributes ca on ` + castChar("ca.id") + ` = ` + castChar("pca.configurable_attribute_id") + `
		-- LEFT JOIN delivery_session_order dso ON dso.order_id = o.order_id
		-- LEFT JOIN delivery_session ds ON ds.id = dso.delivery_session_id
		WHERE o.merchant_id = ? ` + whereFilters.SQL

		rows, err := runQuery(step, q, filteredArgs()...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		type attributeWithOrder struct {
			attribute models.ConfigurableAttribute
			numOrder  int
		}
		attributesByOrderItem := map[string][]attributeWithOrder{}
		for rows.Next() {
			var id, orderItemID, title, attrType sql.NullString
			var maxOptions sql.NullInt64
			var numOrder sql.NullInt64
			if err := rows.Scan(&orderItemID, &id, &title, &maxOptions, &attrType, &numOrder); err != nil {
				return nil, err
			}

			key := optKey{OrderItemID: orderItemID.String, AttrID: id.String}
			opts := []models.ConfigurableOption{}
			if val, ok := configurableOptionsMap[key]; ok {
				opts = val
			}

			attributesByOrderItem[orderItemID.String] = append(attributesByOrderItem[orderItemID.String], attributeWithOrder{
				attribute: models.ConfigurableAttribute{
					ID:            id.String,
					OrderItemID:   orderItemID.String,
					AttributeType: attrType.String,
					Title:         title.String,
					MaxOptions:    int(maxOptions.Int64),
					Options:       opts,
				},
				numOrder: int(numOrder.Int64),
			})
		}
		// Tri en Go (même raison que pour les options ci-dessus) : préserve
		// l'ordre défini dans le back-office (product_configurable_attribute.num_order),
		// sinon les attributs ressortent dans l'ordre de lecture SQL, qui est arbitraire.
		for orderItemID, attrs := range attributesByOrderItem {
			sort.SliceStable(attrs, func(i, j int) bool {
				return attrs[i].numOrder < attrs[j].numOrder
			})
			for _, a := range attrs {
				configurableAttributesMap[orderItemID] = append(configurableAttributesMap[orderItemID], a.attribute)
			}
		}
	}

	// --- 8. ORDER COMMENTS ---
	commentsByOrderID := map[string][]models.OrderComment{}
	{
		step := "order_comment"
		q := `
		SELECT oc.id, oc.user_id, oc.content, oc.creation_date, oc.order_id, u.userName
		from order_comments oc
		inner join orders o on o.order_id = oc.order_id
		left join users u on u.user_id = oc.user_id
		-- LEFT JOIN delivery_session_order dso ON dso.order_id = o.order_id
		-- LEFT JOIN delivery_session ds ON ds.id = dso.delivery_session_id
		WHERE o.merchant_id = ? and oc.order_item_id is null ` + whereFilters.SQL + `
		ORDER BY oc.creation_date ASC, oc.id ASC`

		rows, err := runQuery(step, q, filteredArgs()...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id sql.NullInt64
			var content, userName, orderID, userID sql.NullString
			var creationDate sql.NullTime
			if err := rows.Scan(&id, &userID, &content, &creationDate, &orderID, &userName); err != nil {
				return nil, err
			}
			commentsByOrderID[orderID.String] = append(commentsByOrderID[orderID.String], models.OrderComment{
				OrderID: &orderID.String, UserName: helpers.NullStringToPtr(userName), Content: &content.String, CreationDate: helpers.NullTimePtr(creationDate),
			})
		}
	}

	// --- 6. PAYMENTS ---
	paymentsByOrderID := map[string][]models.Payment{}
	{
		step := "payments"
		q := `
		SELECT p.order_id, p.payment_id, p.mop, p.amount, p.payment_date, COALESCE(p.collected_by, rm.user_id, p.user_id), p.enabled, p.operation_type,
		       NULLIF(l.label, '') AS payment_label
		FROM payments p
		INNER JOIN orders o on o.order_id = p.order_id
		-- collected_by : livreur ayant encaissé en main propre (payments.collected_by).
		-- Paiement signé portant l'ancien "user-<uuid>" de son encaisseur
		-- (chaîne fiscale, jamais réécrit) : renvoyé avec son id actuel.
		LEFT JOIN user_id_remap rm ON rm.legacy_user_id = p.user_id
		LEFT JOIN labels l ON l.label_type = 'mop' AND l.label_value = p.mop AND l.lang = 'FR'
		-- LEFT JOIN delivery_session_order dso ON dso.order_id = o.order_id
		-- LEFT JOIN delivery_session ds ON ds.id = dso.delivery_session_id
		WHERE o.merchant_id = ? ` + whereFilters.SQL

		rows, err := runQuery(step, q, filteredArgs()...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var amount sql.NullInt64
			var mop, orderID, UserID, paymentID, operationType, label sql.NullString
			var paymentDate sql.NullTime
			var enabled sql.NullBool

			if err := rows.Scan(&orderID, &paymentID, &mop, &amount, &paymentDate, &UserID, &enabled, &operationType, &label); err != nil {
				return nil, err
			}
			paymentsByOrderID[orderID.String] = append(paymentsByOrderID[orderID.String],
				models.Payment{
					OrderID:       orderID.String,
					PaymentID:     paymentID.String,
					MOP:           mop.String,
					Label:         helpers.NullStringToPtr(label),
					Amount:        int(amount.Int64),
					PaymentDate:   helpers.NullTimePtr(paymentDate).UTC().Unix(),
					UserID:        UserID.String,
					Enabled:       enabled.Bool,
					OperationType: operationType.String,
				},
			)
		}
	}

	// --- 6bis. FRAIS (order_fees, docs/lignes-de-frais.md) ---
	// Une requête pour toutes les commandes lues ; rien sans la table
	// (migration 238).
	feesByOrderID := map[string][]models.OrderFee{}
	if orderfees.Available(ctx, db) {
		step := "fees"
		q := `
		SELECT f.order_id, f.id, f.fee_type, f.label, f.amount, f.tva_id,
		       ` + models.OrderFeeTVARateSQL("f", "tva_of") + `
		FROM orders o
		INNER JOIN order_fees f ON f.order_id = o.order_id
		LEFT JOIN tva_categories tva_of ON tva_of.tva_id = f.tva_id
		WHERE o.merchant_id = ? ` + whereFilters.SQL + `
		ORDER BY f.order_id, f.id`

		rows, err := runQuery(step, q, filteredArgs()...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var orderID string
			var fee models.OrderFee
			var tvaID sql.NullInt64
			var tvaRate sql.NullFloat64
			if err := rows.Scan(&orderID, &fee.ID, &fee.Type, &fee.Label, &fee.Amount, &tvaID, &tvaRate); err != nil {
				return nil, err
			}
			if tvaID.Valid {
				id := int(tvaID.Int64)
				fee.TVAID = &id
			}
			if tvaRate.Valid {
				fee.TVARate = &tvaRate.Float64
			}
			feesByOrderID[orderID] = append(feesByOrderID[orderID], fee)
		}
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("%s rows error: %w", step, err)
		}
	}

	// --- 2. PRODUCTS ---
	// On utilise le même filtre sur 'o' (orders) car on join dessus
	productsByOrderID := map[string][]models.ProductEntry{}
	{
		step := "products"
		// oi.isPaid / oi.isDistributed sont boolean en Postgres mais scannés en
		// NullInt64 côté Go — CASE 1/0 valide dans les deux dialectes.
		// oi.is_upsell doit être renvoyé : la caisse renvoie toutes les lignes
		// à chaque modification et l'upsert écrase is_upsell avec la valeur
		// reçue — sans ce champ, une ligne upsell repassait à false.
		q := `
		SELECT o.order_id, oi.quantity, oi.paid_quantity, oi.price, oi.product_id, p.name, p.product_desc, pc.categ_name, oi.order_item_id,
		       CASE WHEN oi.isPaid THEN 1 ELSE 0 END AS isPaid,
		       CASE WHEN oi.isDistributed THEN 1 ELSE 0 END AS isDistributed,
		       oi.ordered_on, oi.base_price, oi.discount_id, oi.reward_id, d.discount_name, oi.ready_for_distribution_quantity,
		       oi.distributed_quantity, ` + frozenProductVATRateSQL("IN", "tva_in") + ` as tva_rate_in, ` + frozenProductVATRateSQL("DELIVERY", "tva_delivery") + ` as tva_rate_delivery, ` + frozenProductVATRateSQL("TAKE_AWAY", "tva_take_away") + ` as tva_rate_take_away, oi.delay_id, oc.content, oc.user_id, oc.creation_date,
		p.price_take_away, p.price_delivery, p.image_url, oi.production_status, oi.production_status_done_quantity, p.production_color,
		p.available_in, p.available_take_away, p.available_delivery,
		       CASE WHEN oi.is_upsell THEN 1 ELSE 0 END AS is_upsell,
		       COALESCE(oi.remake_quantity, 0) AS remake_quantity,
		       oi.course
		FROM orders o
		INNER JOIN orderitems oi ON o.order_id = oi.order_id AND oi.merchant_id = o.merchant_id
		INNER JOIN products p ON oi.product_id = p.product_id AND oi.merchant_id = p.merchant_id
		LEFT JOIN productcateg pc ON pc.merchant_id = oi.merchant_id AND p.category = pc.merchant_categ_id
		INNER JOIN tva_categories tva_in ON tva_in.tva_id = p.tva_in_id
		INNER JOIN tva_categories tva_delivery ON tva_delivery.tva_id = p.tva_delivery_id
		INNER JOIN tva_categories tva_take_away ON tva_take_away.tva_id = p.tva_take_away_id
		LEFT JOIN discounts d ON d.discount_id_new = oi.discount_id
		LEFT JOIN order_comments oc ON oc.order_id = o.order_id AND oc.order_item_id = oi.order_item_id
		-- LEFT JOIN delivery_session_order dso ON dso.order_id = o.order_id
		-- LEFT JOIN delivery_session ds ON ds.id = dso.delivery_session_id
		WHERE oi.quantity > 0 AND o.merchant_id = ? ` + whereFilters.SQL

		rows, err := runQuery(step, q, filteredArgs()...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var quantity, paidQuantity, price, isPaid, isDistributed, basePrice, discountID, rewardID, readyForDistribution, distributedQuantity, priceTakeAway, priceDelivery, productionDoneQty, isUpsell, remakeQty, course sql.NullInt64
			var productID, name, productDesc, categName, orderItemID, discountName, delayID, commentContent, commentUserID, imageURL, productionStatus, productionColor, orderID sql.NullString
			var tvaIn, tvaDelivery, tvaTakeAway sql.NullFloat64
			var orderedOn, commentCreation sql.NullTime
			var availableIn, availableTakeAway, availableDelivery sql.NullBool

			scanErr := rows.Scan(
				&orderID, &quantity, &paidQuantity, &price, &productID, &name, &productDesc,
				&categName, &orderItemID, &isPaid, &isDistributed, &orderedOn, &basePrice,
				&discountID, &rewardID, &discountName, &readyForDistribution, &distributedQuantity,
				&tvaIn, &tvaDelivery, &tvaTakeAway, &delayID, &commentContent, &commentUserID,
				&commentCreation, &priceTakeAway, &priceDelivery, &imageURL, &productionStatus,
				&productionDoneQty, &productionColor, &availableIn, &availableTakeAway,
				&availableDelivery, &isUpsell, &remakeQty, &course,
			)

			if scanErr != nil {
				cols, _ := rows.Columns()

				fmt.Println("❌ SCAN FAILED")
				fmt.Println("➡️ Error:", scanErr)
				fmt.Println("➡️ Number of columns:", len(cols))
				fmt.Println("➡️ Columns returned by SQL:")
				for i, c := range cols {
					fmt.Printf("   [%02d] %s\n", i, c)
				}

				// Compare expected types vs actual
				debugTargets := []interface{}{
					&orderID, &quantity, &paidQuantity, &price, &productID, &name, &productDesc,
					&categName, &orderItemID, &isPaid, &isDistributed, &orderedOn, &basePrice,
					&discountID, &rewardID, &discountName, &readyForDistribution, &distributedQuantity,
					&tvaIn, &tvaDelivery, &tvaTakeAway, &delayID, &commentContent, &commentUserID,
					&commentCreation, &priceTakeAway, &priceDelivery, &imageURL, &productionStatus,
					&productionDoneQty, &productionColor, &availableIn, &availableTakeAway,
					&availableDelivery, &isUpsell, &remakeQty, &course,
				}

				fmt.Println("➡️ Types attendus par Go pour chaque champ :")
				for i, v := range debugTargets {
					fmt.Printf("   [%02d] %T (pointer to %T)\n", i, v, reflect.Indirect(reflect.ValueOf(v)).Interface())
				}

				return nil, fmt.Errorf("Scan failed: %w", scanErr)
			}

			var comment *models.OrderComment
			if commentContent.Valid {
				comment = &models.OrderComment{
					OrderID: &orderID.String, UserName: &commentUserID.String, Content: &commentContent.String, CreationDate: helpers.NullTimePtr(commentCreation),
				}
			} else {
				comment = nil
			}

			op := models.ProductEntry{
				OrderID:                      orderID.String,
				OrderItemID:                  orderItemID.String,
				OrderedOn:                    helpers.NullTimePtr(orderedOn).UTC().Unix(),
				ProductID:                    productID.String,
				ProductionStatus:             productionStatus.String,
				ProductionStatusDoneQuantity: int(productionDoneQty.Int64),
				Name:                         name.String,
				ImageURL:                     helpers.NullStringToPtr(imageURL),
				Category:                     helpers.NullStringToPtr(categName),
				CategoryID:                   helpers.NullStringToPtr(categName),
				Description:                  helpers.NullStringToPtr(productDesc),
				Quantity:                     helpers.IntPtr(int(quantity.Int64)),
				PaidQuantity:                 helpers.IntPtr(int(paidQuantity.Int64)),
				DistributedQuantity:          helpers.IntPtr(int(distributedQuantity.Int64)),
				ReadyForDistributionQuantity: helpers.IntPtr(int(readyForDistribution.Int64)),
				IsPaid:                       helpers.BoolPtr(isPaid.Int64 != 0),
				IsDistributed:                helpers.BoolPtr(isDistributed.Int64 != 0),
				IsUpsell:                     isUpsell.Int64 != 0,
				RemakeQuantity:               int(remakeQty.Int64),
				Course:                       nullInt64ToIntPtr(course),
				Price:                        unitBasePrice(basePrice, price),
				PriceTakeAway:               &priceTakeAway.Int64,
				PriceDelivery:                &priceDelivery.Int64,
				DiscountID:                   helpers.NullInt64ToPtr(discountID),
				RewardID:                     helpers.NullInt64ToPtr(rewardID),
				DiscountName:                 helpers.NullStringToPtr(discountName),
				DiscountedPrice:              lineDiscountedPrice(basePrice, price, discountID, rewardID),
				TVAIn:                        helpers.NullFloat64Ptr(tvaIn),
				TVADelivery:                  helpers.NullFloat64Ptr(tvaDelivery),
				TVATakeAway:                  helpers.NullFloat64Ptr(tvaTakeAway),
				AvailableIn:                  helpers.NullBoolToPtr(availableIn),
				AvailableTakeAway:            helpers.NullBoolToPtr(availableTakeAway),
				AvailableDelivery:            helpers.NullBoolToPtr(availableDelivery),
				ProductionColor:              helpers.NullStringToPtr(productionColor),
				Components:                   componentsMap[productID.String],
				Comment:                      comment,
			}

			// Initialiser Extra et Without avec les slices de la map
			if extras, ok := extrasMap[orderItemID.String]; ok && len(extras) > 0 {
				op.Extra = &extras
			}
			if withouts, ok := withoutsMap[orderItemID.String]; ok && len(withouts) > 0 {
				op.Without = &withouts
			}
			if op.Components == nil {
				op.Components = []models.ComponentUsage{}
			}

			if attrs, ok := configurableAttributesMap[orderItemID.String]; ok {
				op.Configuration.Attributes = attrs
			} else {
				op.Configuration.Attributes = []models.ConfigurableAttribute{}
			}

			productsByOrderID[orderID.String] = append(productsByOrderID[orderID.String], op)
		}
	}

	// --- 2bis. SUITES (order_courses, migration 212) ---
	coursesByOrderID := map[string][]models.OrderCourse{}
	{
		step := "courses"
		q := `
		SELECT oc.order_id, oc.course, oc.delay_minutes, oc.fire_at, oc.fired_at
		FROM order_courses oc
		INNER JOIN orders o ON o.order_id = oc.order_id
		WHERE o.merchant_id = ? ` + whereFilters.SQL + `
		ORDER BY oc.order_id, oc.course`

		rows, err := runQuery(step, q, filteredArgs()...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var orderID string
			var course int
			var delay sql.NullInt64
			var fireAt, firedAt sql.NullTime
			if err := rows.Scan(&orderID, &course, &delay, &fireAt, &firedAt); err != nil {
				return nil, err
			}
			coursesByOrderID[orderID] = append(coursesByOrderID[orderID], models.OrderCourse{
				Course:       course,
				DelayMinutes: nullInt64ToIntPtr(delay),
				FireAt:       nullTimeToUnixPtr(fireAt),
				FiredAt:      nullTimeToUnixPtr(firedAt),
			})
		}
	}

	// =====================================================
	// TEMP DELIVERY SESSIONS (AVANT HEADER)
	// =====================================================
	type deliverySessionTmp struct {
		SessionID string
		Priority  *int
	}

	deliverySessionsByOrderID := make(map[string]deliverySessionTmp)

	{
		step := "delivery_sessions_tmp"

		q := `
	SELECT
		dso.order_id,
		ds.id AS delivery_session_id,
		dso.priority
	FROM delivery_session_order dso
	INNER JOIN delivery_session ds
		ON ds.id = dso.delivery_session_id
		AND ds.status = 'active'
	WHERE ds.merchant_id = ?
	`

		rows, err := runQuery(step, q, merchantID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		for rows.Next() {
			var orderID string
			var sessionID sql.NullString
			var priority sql.NullInt64

			if err := rows.Scan(&orderID, &sessionID, &priority); err != nil {
				return nil, err
			}

			if sessionID.Valid {
				var p *int
				if priority.Valid {
					v := int(priority.Int64)
					p = &v
				}

				deliverySessionsByOrderID[orderID] = deliverySessionTmp{
					SessionID: sessionID.String,
					Priority:  p,
				}
			}
		}
	}

	// --- 12. CANCELLATION ---
	// Requête séparée plutôt que jointure dans le header : une ligne labels
	// dupliquée dupliquerait sinon la commande elle-même. Le nettoyage de
	// deletion_reason_id (guillemets parasites, codes non numériques) reprend
	// celui de analytics.reasonSubquerySelect.
	cancellationsByOrderID := map[string]*models.OrderCancellation{}
	{
		step := "cancellation"
		rawReasonID := `NULLIF(TRIM(BOTH '''' FROM o.deletion_reason_id), '')`
		q := `
		SELECT o.order_id, ` + rawReasonID + ` AS reason_id, o.deletion_comment,
		       COALESCE(l.label, dr.deletion_reason_desc) AS reason_label
		FROM orders o
		LEFT JOIN deletion_reasons dr ON ` + castChar("dr.deletion_reason_id") + ` = ` + rawReasonID + `
		LEFT JOIN labels l ON l.label_value = ` + castChar("dr.deletion_reason_id") + `
			AND l.label_type = 'deletion_reason' AND l.lang = 'FR'
		WHERE o.merchant_id = ? AND o.brand_status IN ('CANCELED', 'DENIED', 'DELETED') ` + whereFilters.SQL

		rows, err := runQuery(step, q, filteredArgs()...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var orderID, reasonID, comment, label sql.NullString
			if err := rows.Scan(&orderID, &reasonID, &comment, &label); err != nil {
				return nil, err
			}
			if _, seen := cancellationsByOrderID[orderID.String]; seen {
				continue
			}
			cancellation := &models.OrderCancellation{
				ReasonID: trimmedNullString(reasonID),
				Label:    trimmedNullString(label),
				Comment:  trimmedNullString(comment),
			}
			if cancellation.ReasonID == nil && cancellation.Label == nil && cancellation.Comment == nil {
				continue
			}
			cancellationsByOrderID[orderID.String] = cancellation
		}
	}

	// =====================================================
	// HEADER ORDERS
	// =====================================================
	var orders []models.Order
	var temporaryAddressZones []temporaryAddressZone
	{
		step := "header"
		// o.use_customer_temporary_address est boolean en Postgres mais scanné
		// en NullInt64 côté Go — CASE 1/0 portable.
		// La jointure du responsable ne porte plus que sur users.user_id (PK) :
		// la condition o.merchant_id = u.merchant_id s'appuyait sur la colonne
		// héritée users.merchant_id (nullable, mono-établissement) et faisait
		// disparaître le livreur de la commande pour tout compte rattaché à
		// plusieurs marchands. Le périmètre marchand reste garanti par le
		// WHERE o.merchant_id = ? ci-dessous.
		q := `
	SELECT
		o.order_id, o.order_num, o.order_type, o.state, o.scheduled,
		o.brand, o.merchant_id, o.brand_status, o.brand_order_id, o.brand_order_num,
		o.estimated_ready, o.delivery_travel_seconds, o.means_of_payement, o.price, o.TVA, o.HT,
		o.monnaie, o.cutlery_notes,
		o.isPaid, o.isDistributed, o.production_ready_at, o.production_ready_manual, o.delivery_arrival_at,
		o.merchant_approval, o.delivery_fees, o.last_update,
		o.fulfillment_type,
		CASE WHEN o.use_customer_temporary_address THEN 1 ELSE 0 END AS use_customer_temporary_address,
		o.creation_date, o.places_settings, o.pager_number, o.public_id,
		o.order_source, k.name AS kiosk_name,
		o.expected_mop, o.expected_tender_amount,

		c.customer_id, c.customer_name, c.customer_last_name, c.customer_first_name, c.customer_tel,
		c.customer_lat, c.customer_lng,
		c.customer_temporary_phone, c.customer_temporary_phone_code,
		c.customer_nb_orders, c.customer_zone_code,
		c.customer_address, c.customer_floor_number,
		c.customer_door_number, c.customer_additional_address,
		c.customer_business_name, c.customer_birthdate,
		c.customer_additional_info,
		c.customer_temporary_address, c.customer_temporary_lat,
		c.customer_temporary_lng, c.customer_temporary_floor_number,
		c.customer_temporary_door_number,
		c.advertising_consent, c.customer_brand,
		c.customer_temporary_additional_address,

		u.user_id, u.lat, u.lng, u.tel AS deliveryTel, u.userName,
	
		cr.cash_register_id, case when cr.end_date is null AND cr.cash_register_id is not null then false else true end as closed
	
	FROM orders o
	LEFT JOIN customer c ON o.customer_id = c.customer_id
	LEFT JOIN users u ON ` + castChar("o.responsible") + ` = u.user_id
    LEFT JOIN cash_registers cr on ` + castChar("cr.cash_register_id") + ` = o.cash_register_id
	LEFT JOIN kiosks k ON k.id = o.kiosk_id
	WHERE o.merchant_id = ? ` + whereFilters.SQL + " " + orderByFilter + " " + limitsFilters

		rows, err := runQuery(step, q, filteredArgs()...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		for rows.Next() {
			var ord models.Order

			var customerNbOrders, useCustomerTemporaryAddress,
				price, TVA, HT, deliveryFees, placesSettings, deliveryTravelSeconds, expectedTenderAmount sql.NullInt64

			var customerID, orderID, orderNum, orderType, state,
				brand, brandStatus, brandOrderID, brandOrderNum,
				meansOfPayment, monnaie, cutleryNotes,
				fulfillmentType, pagerNumber, merchantApproval, userID, customerBrand, merchantID sql.NullString

			var customerLat, customerLng, customerTemporaryLat,
				customerTemporaryLng, userLat, userLng sql.NullFloat64

			var lastUpdate, creationDate, estimatedReady, productionReadyAt, deliveryArrivalAt sql.NullTime
			var scheduled, isPaid, isDistributed, productionReadyManual, cashRegisterClosed, advertisingConsent sql.NullBool

			var cName, cLastName, cFirstName, cTel, cTempPhone, cTempPhoneCode, cZoneCode,
				cAddr, cFloor, cDoor, cAddAddr, cBusName, cBirth,
				cInfo, cTempAddr, cTempFloor, cTempDoor, cTempAddAddr sql.NullString

			var delTel, delUserName, cashRegisterID, publicID, orderSource, kioskName, expectedMOP sql.NullString

			if err := rows.Scan(
				&orderID, &orderNum, &orderType, &state, &scheduled,
				&brand, &merchantID, &brandStatus, &brandOrderID, &brandOrderNum,
				&estimatedReady, &deliveryTravelSeconds, &meansOfPayment, &price, &TVA, &HT,
				&monnaie, &cutleryNotes,
				&isPaid, &isDistributed, &productionReadyAt, &productionReadyManual, &deliveryArrivalAt,
				&merchantApproval, &deliveryFees, &lastUpdate,
				&fulfillmentType, &useCustomerTemporaryAddress,
				&creationDate, &placesSettings, &pagerNumber, &publicID,
				&orderSource, &kioskName,
				&expectedMOP, &expectedTenderAmount,

				&customerID, &cName, &cLastName, &cFirstName, &cTel, &customerLat, &customerLng,
				&cTempPhone, &cTempPhoneCode, &customerNbOrders, &cZoneCode,
				&cAddr, &cFloor, &cDoor, &cAddAddr, &cBusName, &cBirth,
				&cInfo,
				&cTempAddr, &customerTemporaryLat, &customerTemporaryLng,
				&cTempFloor, &cTempDoor, &advertisingConsent, &customerBrand, &cTempAddAddr,

				&userID, &userLat, &userLng, &delTel, &delUserName,

				&cashRegisterID, &cashRegisterClosed,
			); err != nil {
				return nil, err
			}

			// --- Mapping Order ---
			ord.OrderID = orderID.String
			ord.PublicID = helpers.NullStringToPtr(publicID)
			ord.MerchantID = &merchantID.String
			ord.OrderNum = helpers.NullStringToPtr(orderNum)
			ord.Brand = helpers.NullStringToPtr(brand)
			ord.BrandOrderID = helpers.NullStringToPtr(brandOrderID)
			ord.BrandOrderNum = helpers.NullStringToPtr(brandOrderNum)
			ord.BrandStatus = helpers.NullStringToPtr(brandStatus)
			ord.OrderType = helpers.NullStringToPtr(orderType)
			ord.CutleryNotes = helpers.NullStringToPtr(cutleryNotes)
			ord.State = helpers.NullStringToPtr(state)
			ord.Scheduled = scheduled.Bool
			ord.TTC = price.Int64
			ord.TVA = helpers.NullInt64ToPtr(TVA)
			ord.HT = helpers.NullInt64ToPtr(HT)
			ord.PlacesSettings = helpers.NullInt64ToPtr(placesSettings)
			ord.PagerNumber = helpers.NullStringToPtr(pagerNumber)
			ord.IsPaid = isPaid.Bool
			ord.IsDistributed = isDistributed.Bool
			ord.IsSNO = userID.String == "SCANNORDER"
			ord.EstimatedReady = helpers.NullTimeToNullUnixInt(estimatedReady)
			if deliveryTravelSeconds.Valid {
				seconds := int(deliveryTravelSeconds.Int64)
				ord.DeliveryTravelSeconds = &seconds
			}
			ord.ProductionReadyAt = helpers.NullTimeToNullUnixInt(productionReadyAt)
			ord.ProductionReadyManual = productionReadyManual.Bool
			ord.DeliveryArrivalAt = helpers.NullTimeToNullUnixInt(deliveryArrivalAt)
			ord.MerchantApproval = merchantApproval.String
			ord.DeliveryFees = helpers.NullInt64ToPtr(deliveryFees)
			ord.CreationDate = helpers.NullTimePtr(creationDate).UTC().Unix()
			ord.FulfillmentType = helpers.NullStringToPtr(fulfillmentType)
			ord.OrderSource = helpers.NullStringToPtr(orderSource)
			ord.KioskName = helpers.NullStringToPtr(kioskName)
			if expectedMOP.Valid && strings.TrimSpace(expectedMOP.String) != "" {
				ord.ExpectedPayment = &models.ExpectedPayment{MOP: expectedMOP.String}
				if expectedTenderAmount.Valid {
					tender := int(expectedTenderAmount.Int64)
					ord.ExpectedPayment.TenderAmount = &tender
				}
			}
			ord.LastUpdate = helpers.NullTimePtr(lastUpdate).UTC().Unix()

			// --- Delivery Session (ASSOCIATION TEMPORAIRE) ---
			if ds, ok := deliverySessionsByOrderID[orderID.String]; ok {
				ord.DeliverySessionID = &ds.SessionID
				if ds.Priority != nil {
					ord.DeliveryPriority = ds.Priority
				}
			}

			// --- Customer ---
			if customerID.Valid {
				var cust models.Customer
				cust.CustomerID = &customerID.String
				cust.CustomerName = helpers.NullStringToPtr(cName)
				cust.CustomerLastName = helpers.NullStringToPtr(cLastName)
				cust.CustomerFirstName = helpers.NullStringToPtr(cFirstName)
				cust.CustomerTel = helpers.NullStringToPtr(cTel)
				cust.CustomerTemporaryPhone = helpers.NullStringToPtr(cTempPhone)
				cust.CustomerTemporaryPhoneCode = helpers.NullStringToPtr(cTempPhoneCode)
				nb := int(customerNbOrders.Int64)
				cust.CustomerNbOrders = &nb
				cust.CustomerAdditionalInfo = helpers.NullStringToPtr(cInfo)
				cust.CustomerZoneCode = helpers.NullStringToPtr(cZoneCode)
				cust.AdvertisingConsent = &advertisingConsent.Bool
				cust.CustomerBrand = helpers.NullStringToPtr(customerBrand)
				cust.CustomerBusinessName = helpers.NullStringToPtr(cBusName)
				cust.CustomerBirthdate = helpers.NullStringToPtr(cBirth)

				if useCustomerTemporaryAddress.Int64 == 1 {
					// customer_zone_code est la zone de l'adresse habituelle : pour une
					// adresse ponctuelle, la zone est calculée après la lecture (voir
					// temporaryAddressZones plus bas).
					cust.CustomerZoneCode = nil
					if orderType.String == models.OrderTypeDelivery {
						temporaryAddressZones = append(temporaryAddressZones, temporaryAddressZone{
							index: len(orders),
							lat:   helpers.NullFloat64Ptr(customerTemporaryLat),
							lng:   helpers.NullFloat64Ptr(customerTemporaryLng),
						})
					}
					cust.CustomerAddress = helpers.NullStringToPtr(cTempAddr)
					cust.CustomerLat = helpers.NullFloat64Ptr(customerTemporaryLat)
					cust.CustomerLng = helpers.NullFloat64Ptr(customerTemporaryLng)
					cust.CustomerFloorNumber = helpers.NullStringToPtr(cTempFloor)
					cust.CustomerDoorNumber = helpers.NullStringToPtr(cTempDoor)
					cust.CustomerAdditionalAddress = helpers.NullStringToPtr(cTempAddAddr)
				} else {
					cust.CustomerAddress = helpers.NullStringToPtr(cAddr)
					cust.CustomerLat = helpers.NullFloat64Ptr(customerLat)
					cust.CustomerLng = helpers.NullFloat64Ptr(customerLng)
					cust.CustomerFloorNumber = helpers.NullStringToPtr(cFloor)
					cust.CustomerDoorNumber = helpers.NullStringToPtr(cDoor)
					cust.CustomerAdditionalAddress = helpers.NullStringToPtr(cAddAddr)
				}
				ord.Customer = &cust
			}

			if cashRegisterID.Valid {
				ord.CashRegister = &models.CashRegister{
					CashRegisterID: cashRegisterID.String,
					Closed:         cashRegisterClosed.Bool,
				}
			}

			// --- Attach Children ---
			if prods, ok := productsByOrderID[orderID.String]; ok {
				ord.Products = prods
			} else {
				ord.Products = []models.ProductEntry{}
			}
			ord.Courses = coursesByOrderID[orderID.String]
			if pay, ok := paymentsByOrderID[orderID.String]; ok {
				ord.Payments = pay
			} else {
				ord.Payments = []models.Payment{}
			}
			if comm, ok := commentsByOrderID[orderID.String]; ok {
				ord.Comment = selectLastOrderCommentContent(comm)
			} else {
				ord.Comment = nil
			}
			if loc, ok := locationsByOrderID[orderID.String]; ok {
				ord.Location = loc
			} else {
				ord.Location = []models.Location{}
			}
			ord.Cancellation = cancellationsByOrderID[orderID.String]
			if fees, ok := feesByOrderID[orderID.String]; ok {
				ord.Fees = fees
			} else {
				ord.Fees = []models.OrderFee{}
			}

			orders = append(orders, ord)
		}
	}

	// Zone des livraisons à adresse ponctuelle : calculée ici (lignes déjà
	// lues, la connexion est libre), la découpe n'étant lue que s'il y en a.
	// Jamais bloquant : sans découpe lisible, la zone reste vide.
	if len(temporaryAddressZones) > 0 {
		settings, err := deliveryzone.LoadSettings(ctx, r.database, merchantID)
		if err != nil {
			logger.FromContext(ctx).Warn("delivery zone settings not loaded", zap.String("merchant_id", merchantID), zap.Error(err))
		} else {
			for _, t := range temporaryAddressZones {
				p, ok := deliveryzone.ValidPoint(t.lat, t.lng)
				if !ok || orders[t.index].Customer == nil {
					continue
				}
				if code := settings.Code(p); code != "" {
					orders[t.index].Customer.CustomerZoneCode = &code
				}
			}
		}
	}

	// Nombre de réservations des clients : calculé depuis bookings (la colonne
	// customer_nb_bookings n'est jamais alimentée), en une requête pour toute
	// la liste. Jamais bloquant : en cas d'échec, le compteur reste à 0.
	r.attachCustomerBookingCounts(ctx, orders)

	return orders, nil
}

// attachCustomerBookingCounts renseigne Customer.CustomerNbBookings des
// commandes lues.
func (r *OrdersFetcher) attachCustomerBookingCounts(ctx context.Context, orders []models.Order) {
	seen := map[int64]struct{}{}
	ids := []int64{}
	for i := range orders {
		c := orders[i].Customer
		if c == nil || c.CustomerID == nil {
			continue
		}
		id, err := strconv.ParseInt(*c.CustomerID, 10, 64)
		if err != nil {
			continue
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return
	}

	counts, err := bookingcore.CustomerBookingCounts(ctx, dbx.GetDB(ctx, r.database), ids)
	if err != nil {
		logger.FromContext(ctx).Warn("customer booking counts not loaded", zap.Error(err))
	}
	for i := range orders {
		c := orders[i].Customer
		if c == nil || c.CustomerID == nil {
			continue
		}
		id, err := strconv.ParseInt(*c.CustomerID, 10, 64)
		if err != nil {
			continue
		}
		n := counts[id]
		c.CustomerNbBookings = &n
	}
}

// temporaryAddressZone repère une livraison à adresse ponctuelle dont la zone
// reste à calculer (index dans la liste des commandes lues).
type temporaryAddressZone struct {
	index    int
	lat, lng *float64
}

// trimmedNullString retourne nil pour un NULL ou une chaîne vide après trim.
func trimmedNullString(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	trimmed := strings.TrimSpace(value.String)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func selectLastOrderCommentContent(comments []models.OrderComment) *string {
	for idx := len(comments) - 1; idx >= 0; idx-- {
		comment := comments[idx]
		if comment.Content == nil {
			continue
		}

		content := *comment.Content
		if content == "" {
			continue
		}

		return &content
	}

	return nil
}

// unitBasePrice renvoie le prix unitaire avant remise (oi.base_price) pour
// `price` côté API ; `oi.price` est le prix final remisé, exposé via
// discounted_price. Repli sur oi.price pour les anciennes lignes sans
// base_price : la colonne est NOT NULL DEFAULT 0 (migration 001, sans backfill),
// donc « absent » vaut 0 et non NULL.
func unitBasePrice(basePrice, price sql.NullInt64) int64 {
	if basePrice.Valid && basePrice.Int64 > 0 {
		return basePrice.Int64
	}
	return price.Int64
}

// lineDiscountedPrice renvoie discounted_price, le prix payé de la ligne
// (oi.price), quand il diffère du prix de base : ligne remisée par une remise ou
// une récompense, mais aussi ligne Uber Eats / Deliveroo remisée par une
// promotion de la plateforme, qui n'a pas de discount_id (le webhook garde le
// prix de catalogue dans base_price et pose le prix payé dans price, cf.
// marketplacepromo). Sans cela le POS affichait ces lignes au prix avant promotion,
// et leur somme ne correspondait plus au total de la commande.
//
// `price` reste le prix de base (unitBasePrice) : le POS le renvoie comme prix de
// base quand il réenregistre la commande ; y mettre le prix payé écraserait
// base_price et effacerait la remise.
func lineDiscountedPrice(basePrice, price, discountID, rewardID sql.NullInt64) *int64 {
	paid := price.Int64
	if discountID.Valid || rewardID.Valid {
		return &paid
	}
	if basePrice.Valid && basePrice.Int64 > 0 && price.Valid && price.Int64 != basePrice.Int64 {
		return &paid
	}
	return nil
}

func nullInt64ToIntPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	i := int(v.Int64)
	return &i
}

func nullTimeToUnixPtr(v sql.NullTime) *int64 {
	if !v.Valid {
		return nil
	}
	u := v.Time.UTC().Unix()
	return &u
}
