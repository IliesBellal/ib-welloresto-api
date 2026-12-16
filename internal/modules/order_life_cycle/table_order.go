package order_life_cycle

// Note de table ScanNOrder (docs/commande-a-table.md) : tous les téléphones
// d'une table ajoutent leurs lignes à la commande ouverte de la table, la
// première commande la crée. Création et ajout sous verrou consultatif (table,
// puis note) : deux téléphones à quelques secondes d'écart ne créent jamais
// deux notes. L'ajout insère des lignes, il ne réécrit jamais la note.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/notification"
	"welloresto-api/internal/utils/dbutils"

	"go.uber.org/zap"
)

// StatusTableUnavailable : la note visée par le QR n'est plus ouverte (QR
// affiché par la caisse d'une note close).
const StatusTableUnavailable = "table_unavailable"

// openOrderStatesSQL : même définition de « commande ouverte sur la table »
// que le plan de salle (locations.GetLocations).
const openOrderStatesSQL = `o.state NOT IN ('DELETED','DONE','CANCELED','CLOSED')`

// TableOrderInput : commande d'un téléphone sur une table.
type TableOrderInput struct {
	Request    *models.RequestObject
	LocationID string
	// OrderID : note du QR affiché par la caisse (nil pour un QR imprimé, ou
	// un QR de caisse affiché avant l'ouverture de la note).
	OrderID *string
	// CourseDelayMinutes : délai Scan&Order des suites (0 = manuel).
	CourseDelayMinutes int
}

// CreateOrAppendTableOrder crée la note de la table ou y ajoute les lignes de
// la commande. appended = la note existait.
func (s *OrdersLifeCycleService) CreateOrAppendTableOrder(ctx context.Context, in TableOrderInput) (result *models.CreateOrderResult, appended bool, err error) {
	req := in.Request
	if req == nil || strings.TrimSpace(in.LocationID) == "" {
		return nil, false, fmt.Errorf("%w: table manquante", models.ErrInvalidInput)
	}
	req.Order.OrderType = orderTypeIn

	lockKey := "table_order:" + req.MerchantID + ":" + in.LocationID
	err = dbutils.RunInTxLocked(ctx, s.db, lockKey, func(txCtx context.Context) error {
		txCtx = dbutils.WithSavepoints(txCtx)

		orderID := ""
		if in.OrderID != nil && *in.OrderID != "" {
			open, err := s.ordersLifeCycleRepo.TableOrderOpen(txCtx, req.MerchantID, *in.OrderID)
			if err != nil {
				return err
			}
			if !open {
				result = &models.CreateOrderResult{Status: StatusTableUnavailable}
				return nil
			}
			orderID = *in.OrderID
		} else {
			id, err := s.ordersLifeCycleRepo.OpenTableOrderID(txCtx, req.MerchantID, in.LocationID)
			if err != nil {
				return err
			}
			orderID = id
		}

		if orderID == "" {
			if err := s.ordersLifeCycleRepo.planNewTableOrderCourses(txCtx, req, in.CourseDelayMinutes); err != nil {
				// Non bloquant, comme AssignCoursesFromCategories : tout part.
				logger.FromContext(ctx).Warn("table order course planning failed, order sent at once", zap.Error(err))
				req.Order.Courses = nil
				for i := range req.Order.Products {
					req.Order.Products[i].Course = nil
				}
			}
			req.Order.Locations = []models.OrderLocation{{LocationID: in.LocationID}}
			res, err := s.ordersLifeCycleRepo.CreateOrder(txCtx, req)
			if err != nil {
				return err
			}
			result = res
			return nil
		}

		// Deux tables réunies (ou un QR de caisse et l'autocollant) atteignent
		// la même note par des verrous de table différents : verrou de la note.
		if tx := dbutils.ExtractTx(txCtx); tx != nil {
			if _, err := tx.ExecContext(txCtx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "table_note:"+orderID); err != nil {
				return fmt.Errorf("lock table note: %w", err)
			}
		}
		res, err := s.ordersLifeCycleRepo.AppendOrderLines(txCtx, req, orderID, in.CourseDelayMinutes)
		if err != nil {
			return err
		}
		result = res
		appended = true
		return nil
	})
	if err != nil {
		if errors.Is(err, models.ErrRewardUnavailable) {
			return nil, false, err
		}
		logger.FromContext(ctx).Error("table order failed", zap.String("location_id", in.LocationID), zap.Error(err))
		return nil, false, err
	}
	if result == nil || (result.Status != "success" && result.Status != "1") {
		return result, false, nil
	}

	createdBy := ""
	if req.Order.CreatedBy != nil {
		createdBy = *req.Order.CreatedBy
	}
	if appended {
		if s.redis != nil {
			s.redis.Delete(ctx, helpers.GetRedisOrderKey(req.MerchantID, result.OrderID))
		}
		s.notificationsService.SendNotificationAsync(req.MerchantID, result.OrderID, notification.NotificationTypeOrderUpdate)
		s.checkOrderConsistency(ctx, req.MerchantID, createdBy, result.OrderID, consistencyStageUpdate)
		s.trackUpsell(ctx, req, result.OrderID)
		return result, true, nil
	}
	s.afterOrderCreated(ctx, req, result, true)
	return result, false, nil
}

// OpenTableOrderID : note ouverte de la table ("" si la table est libre).
func (s *OrdersLifeCycleService) OpenTableOrderID(ctx context.Context, merchantID, locationID string) (string, error) {
	return s.ordersLifeCycleRepo.OpenTableOrderID(ctx, merchantID, locationID)
}

// OpenTableOrderID : note ouverte de la table ("" si la table est libre).
func (r *OrdersLifeCycleRepository) OpenTableOrderID(ctx context.Context, merchantID, locationID string) (string, error) {
	db := dbx.GetDB(ctx, r.database)
	var orderID string
	err := db.QueryRowContext(ctx, `
		SELECT CAST(o.order_id AS TEXT)
		FROM order_location ol
		INNER JOIN orders o ON o.order_id = ol.order_id
		WHERE ol.location_id = CAST(? AS integer) AND o.merchant_id = ? AND `+openOrderStatesSQL+`
		ORDER BY o.creation_date DESC
		LIMIT 1`, locationID, merchantID).Scan(&orderID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("open table order: %w", err)
	}
	return orderID, nil
}

// TableOrderOpen : la note est encore ouverte (même définition que le plan de
// salle).
func (r *OrdersLifeCycleRepository) TableOrderOpen(ctx context.Context, merchantID, orderID string) (bool, error) {
	db := dbx.GetDB(ctx, r.database)
	var open bool
	err := db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM orders o
		               WHERE o.order_id = CAST(? AS integer) AND o.merchant_id = ? AND `+openOrderStatesSQL+`)`,
		orderID, merchantID).Scan(&open)
	if err != nil {
		return false, fmt.Errorf("table order open: %w", err)
	}
	return open, nil
}

// lineSteps : étape de catégorie de chaque ligne (nil = sans étape).
func (r *OrdersLifeCycleRepository) lineSteps(ctx context.Context, merchantID string, products []models.OrderProductPayload) ([]*int, error) {
	ids := make([]string, 0, len(products))
	for _, p := range products {
		ids = append(ids, p.ProductID)
	}
	byProduct, err := r.CourseStepsForProducts(ctx, merchantID, ids)
	if err != nil {
		return nil, err
	}
	steps := make([]*int, len(products))
	for i, p := range products {
		if st, ok := byProduct[p.ProductID]; ok {
			v := st
			steps[i] = &v
		}
	}
	return steps, nil
}

// applyTableCoursePlan écrit la suite de chaque ligne et les réglages des
// suites créées (S envoyée tout de suite, les autres au délai).
func applyTableCoursePlan(order *models.OrderRequest, plan TableCoursePlan, delayMinutes int) {
	for i := range order.Products {
		order.Products[i].Course = plan.Lines[i]
	}
	var delay *int
	if delayMinutes > 0 {
		d := delayMinutes
		delay = &d
	}
	settings := make([]models.OrderCoursePayload, 0, len(plan.NewCourses))
	for _, c := range plan.NewCourses {
		setting := models.OrderCoursePayload{Course: c, DelayMinutes: delay}
		if c == plan.FireNow {
			setting.DelayMinutes = nil
			setting.FireNow = true
		}
		settings = append(settings, setting)
	}
	order.Courses = &settings
}

func (r *OrdersLifeCycleRepository) planNewTableOrderCourses(ctx context.Context, req *models.RequestObject, delayMinutes int) error {
	steps, err := r.lineSteps(ctx, req.MerchantID, req.Order.Products)
	if err != nil {
		return err
	}
	applyTableCoursePlan(&req.Order, PlaceTableCourses(nil, steps), delayMinutes)
	return nil
}

// tableCourses : suites de la note et étapes de leurs lignes.
func (r *OrdersLifeCycleRepository) tableCourses(ctx context.Context, merchantID, orderID string) ([]TableCourse, error) {
	db := dbx.GetDB(ctx, r.database)
	rows, err := db.QueryContext(ctx, `
		SELECT course, fired_at IS NOT NULL FROM order_courses WHERE order_id = CAST(? AS integer)`, orderID)
	if err != nil {
		return nil, fmt.Errorf("table courses: %w", err)
	}
	byCourse := map[int]*TableCourse{}
	var order []int
	for rows.Next() {
		var c TableCourse
		if err := rows.Scan(&c.Course, &c.Fired); err != nil {
			rows.Close()
			return nil, err
		}
		cc := c
		byCourse[c.Course] = &cc
		order = append(order, c.Course)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	stepRows, err := db.QueryContext(ctx, `
		SELECT DISTINCT oi.course, pc.course_step
		FROM orderitems oi
		INNER JOIN products p ON p.product_id = oi.product_id
		INNER JOIN productcateg pc ON pc.merchant_categ_id = p.category AND pc.merchant_id = p.merchant_id
		WHERE oi.order_id = CAST(? AS integer) AND oi.course IS NOT NULL AND oi.quantity > 0
		  AND pc.course_step IS NOT NULL AND p.merchant_id = ?`, orderID, merchantID)
	if err != nil {
		return nil, fmt.Errorf("table course steps: %w", err)
	}
	for stepRows.Next() {
		var course, step int
		if err := stepRows.Scan(&course, &step); err != nil {
			stepRows.Close()
			return nil, err
		}
		if c, ok := byCourse[course]; ok {
			c.Steps = append(c.Steps, step)
		}
	}
	stepRows.Close()
	if err := stepRows.Err(); err != nil {
		return nil, err
	}

	out := make([]TableCourse, 0, len(order))
	for _, c := range order {
		out = append(out, *byCourse[c])
	}
	return out, nil
}

// AppendOrderLines ajoute les lignes d'une commande ScanNOrder à la note
// ouverte orderID (dans la transaction de l'appelant) : lignes et options
// insérées, totaux augmentés d'autant, suites placées (PlaceTableCourses).
// Rien d'existant n'est réécrit.
func (r *OrdersLifeCycleRepository) AppendOrderLines(ctx context.Context, req *models.RequestObject, orderID string, delayMinutes int) (*models.CreateOrderResult, error) {
	db := dbx.GetDB(ctx, r.database)
	if len(req.Order.Products) == 0 {
		return nil, models.ErrCartEmpty
	}

	unavailable, err := r.validateProductAvailability(ctx, req)
	if err != nil {
		return nil, err
	}
	if len(unavailable) > 0 {
		return &models.CreateOrderResult{Status: "unavailable_products"}, nil
	}

	var publicID, orderNum, customerID sql.NullString
	if err := db.QueryRowContext(ctx, `
		SELECT public_id, order_num, CAST(customer_id AS TEXT) FROM orders WHERE order_id = CAST(? AS integer) AND merchant_id = ?`,
		orderID, req.MerchantID).Scan(&publicID, &orderNum, &customerID); err != nil {
		return nil, fmt.Errorf("read table note: %w", err)
	}

	existing, err := r.tableCourses(ctx, req.MerchantID, orderID)
	if err != nil {
		return nil, err
	}
	steps, err := r.lineSteps(ctx, req.MerchantID, req.Order.Products)
	if err != nil {
		return nil, err
	}
	applyTableCoursePlan(&req.Order, PlaceTableCourses(existing, steps), delayMinutes)

	req.Order.OrderID = &orderID
	if err := r.resolveLineDiscounts(ctx, req.MerchantID, &orderID, customerID.String, req.Order.Products); err != nil {
		return nil, err
	}

	usedItems, optionCosts, err := r.insertOrderItems(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("append order items: %w", err)
	}
	if err := r.insertExtrasWithoutsConfigs(ctx, req, usedItems, optionCosts); err != nil {
		return nil, fmt.Errorf("append order item options: %w", err)
	}

	// Nouvelles lignes en cuisine : la note redescend « en préparation »
	// depuis « servie », comme un renvoi en production.
	if _, err := db.ExecContext(ctx, `
		UPDATE orders
		SET price = price + ?,
		    tva = tva + ?,
		    ht = ht + ?,
		    isDistributed = FALSE,
		    isPaid = (price + ? <= COALESCE((SELECT SUM(p.amount) FROM payments p
		                                     WHERE p.order_id = orders.order_id AND p.enabled = TRUE), 0)),
		    brand_status = CASE WHEN brand_status = 'DONE' THEN 'PENDING' ELSE brand_status END,
		    last_update = `+dbx.UTCNow()+`
		WHERE order_id = CAST(? AS integer)`,
		req.Order.TTC, req.Order.TVA, req.Order.HT, req.Order.TTC, orderID); err != nil {
		return nil, fmt.Errorf("append order totals: %w", err)
	}

	if comment := resolveOrderComment(&req.Order); comment != nil {
		if err := r.insertOrderComment(ctx, req); err != nil {
			logger.FromContext(ctx).Warn("append order comment failed", zap.String("order_id", orderID), zap.Error(err))
		}
	}

	if err := r.freezeOrderVAT(ctx, orderID); err != nil {
		return nil, fmt.Errorf("append freeze VAT: %w", err)
	}

	createdBy := ""
	if req.Order.CreatedBy != nil {
		createdBy = *req.Order.CreatedBy
	}
	if req.Order.Courses != nil {
		if err := r.SyncOrderCourses(ctx, req.MerchantID, orderID, *req.Order.Courses, createdBy); err != nil {
			return nil, err
		}
	}

	if err := r.consumeLineRewards(ctx, orderID, req.Order.Products, false, nil); err != nil {
		return nil, err
	}

	result := &models.CreateOrderResult{
		Status:   "success",
		OrderID:  orderID,
		PublicID: publicID.String,
		Action:   "get_order",
	}
	if orderNum.Valid {
		n := orderNum.String
		result.OrderNum = &n
	}
	return result, nil
}
