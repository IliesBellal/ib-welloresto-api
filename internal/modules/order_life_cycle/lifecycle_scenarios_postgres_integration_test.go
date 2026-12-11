//go:build postgres_integration

package order_life_cycle

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/audit"
	authpkg "welloresto-api/internal/modules/auth"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/modules/bookings"
	"welloresto-api/internal/modules/customers"
	"welloresto-api/internal/modules/notification"
	"welloresto-api/internal/modules/orders"
	"welloresto-api/internal/modules/receipt"

	"go.uber.org/zap"
)

// Scénarios du cycle de vie complet d'une commande, au niveau du service
// (mêmes points d'entrée que les routes /orders/... de la caisse), contre un
// vrai Postgres : création, remises, récompenses de fidélité, clients,
// réservations, paiements, production, clôture, réouverture, annulation,
// refus, remboursement et cloisonnement entre établissements.
//
// Catalogue des scénarios, résultats et anomalies trouvées :
// docs/tests-cycle-de-vie-commande.md. Chaque sous-test porte le numéro du
// scénario (Sxx) du document. Un sous-test qui échoue signale une anomalie du
// code : il décrit le comportement attendu, pas le comportement actuel —
// sauf ceux marqués « comportement actuel », qui figent un comportement
// discutable en attendant une décision.
//
//	DB_DIALECT=postgres POSTGRES_URL=... go test -tags postgres_integration \
//	  ./internal/modules/order_life_cycle/ -run TestOrderLifecycleScenarios -v

const scenStaffID = "999999"

type scenEnv struct {
	db         *sql.DB
	ctx        context.Context
	siret      string
	merchantID string
	staff      context.Context
	device     string
	registerID string
	prodA      string // 10,00 €
	prodB      string // 5,00 €
	prodOOS    string // en rupture
	discountID string // remise produit (discount_id_new)
	legacyDisc string // discounts.discount_id (format historique non numérique)
	repo       *OrdersLifeCycleRepository
	svc        *OrdersLifeCycleService
	seq        int
}

func newScenEnv(t *testing.T, db *sql.DB, siret string) *scenEnv {
	t.Helper()
	ctx := context.Background()
	e := &scenEnv{db: db, ctx: ctx, siret: siret, device: "itest-" + siret + "-dev"}

	cleanupFor := func(mid string) {
		_, _ = db.ExecContext(ctx, `DELETE FROM device_link WHERE device_id LIKE $1`, "itest-"+siret+"%")
		if mid == "" {
			return
		}
		for _, q := range []string{
			`DELETE FROM discount_redemptions WHERE order_id IN (SELECT order_id FROM orders WHERE merchant_id = $1)`,
			`DELETE FROM discount_redemptions WHERE merchant_id = $1`,
			`DELETE FROM booking_events WHERE merchant_id = $1`,
			`DELETE FROM booked_location WHERE booking_id IN (SELECT booking_id FROM bookings WHERE merchant_id = $1)`,
			`DELETE FROM bookings WHERE merchant_id = $1`,
			`DELETE FROM customer_loyalty_progress_order WHERE loyalty_program_id IN (SELECT id FROM customer_loyalty_programs WHERE merchant_id = $1)`,
			`DELETE FROM customer_rewards WHERE customer_id::text IN (SELECT customer_id::text FROM customer WHERE merchant_id = $1)`,
			`DELETE FROM customer_loyalty_progress WHERE loyalty_program_id IN (SELECT id FROM customer_loyalty_programs WHERE merchant_id = $1)`,
			`DELETE FROM customer_loyalty_program_reward_products WHERE loyalty_program_id IN (SELECT id FROM customer_loyalty_programs WHERE merchant_id = $1)`,
			`DELETE FROM customer_loyalty_programs WHERE merchant_id = $1`,
			`DELETE FROM receipts WHERE order_id IN (SELECT order_id FROM orders WHERE merchant_id = $1)`,
			`DELETE FROM receipts WHERE merchant_id = $1`,
			`DELETE FROM audit_logs WHERE merchant_id = $1`,
			`DELETE FROM diagnostic_events WHERE merchant_id = $1`,
			`DELETE FROM restaurant_ticket WHERE merchant_id = $1`,
			`DELETE FROM stripe_payments WHERE order_id IN (SELECT order_id FROM orders WHERE merchant_id = $1)`,
			`DELETE FROM payments WHERE order_id IN (SELECT order_id FROM orders WHERE merchant_id = $1)`,
			`DELETE FROM payments WHERE merchant_id = $1`,
			`DELETE FROM order_item_remakes WHERE merchant_id = $1`,
			`DELETE FROM order_comments WHERE order_id IN (SELECT order_id FROM orders WHERE merchant_id = $1)`,
			`DELETE FROM order_item_configuration WHERE order_item_id IN (SELECT order_item_id FROM orderitems WHERE merchant_id = $1)`,
			`DELETE FROM extra WHERE merchant_id = $1`,
			`DELETE FROM without WHERE merchant_id = $1`,
			`DELETE FROM orderitems WHERE merchant_id = $1`,
			`DELETE FROM order_location WHERE order_id IN (SELECT order_id FROM orders WHERE merchant_id = $1)`,
			`DELETE FROM qrcodes WHERE merchant_id = $1`,
			`DELETE FROM orders WHERE merchant_id = $1`,
			`DELETE FROM customer WHERE merchant_id = $1`,
			`DELETE FROM discounts_products WHERE discount_id_new IN (SELECT discount_id_new FROM discounts WHERE merchant_id = $1)`,
			`DELETE FROM discounts WHERE merchant_id = $1`,
			`DELETE FROM products WHERE merchant_Id = $1`,
			`DELETE FROM locations WHERE merchant_id = $1`,
			`DELETE FROM cash_registers WHERE merchant_id = $1`,
			`DELETE FROM merchant_parameters WHERE merchant_id = $1`,
			`DELETE FROM merchant WHERE id::text = $1`,
		} {
			_, _ = db.ExecContext(ctx, q, mid)
		}
	}
	var oldID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM merchant WHERE siret = $1 LIMIT 1`, siret).Scan(&oldID); err == nil {
		cleanupFor(strconv.FormatInt(oldID, 10))
	} else {
		cleanupFor("")
	}

	var mid int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
		VALUES ('ITest Scenarios', 'a', '1', 's', '75001', 'Paris', $1, 'https://x', '06', $2, 'UTC')
		RETURNING id`, siret, "mtok-"+siret).Scan(&mid); err != nil {
		t.Fatalf("seed merchant: %v", err)
	}
	e.merchantID = strconv.FormatInt(mid, 10)
	t.Cleanup(func() { cleanupFor(e.merchantID) })

	e.mustExec(t, "params", `INSERT INTO merchant_parameters (merchant_id, last_menu_update, cash_register_required_for_ordering) VALUES ($1, now(), true)`, e.merchantID)
	e.prodA = e.id(t, "product A", `INSERT INTO products (merchant_Id, name, price, category, status) VALUES ($1, 'itest-scen-A', 1000, 'c', '1') RETURNING product_id`, e.merchantID)
	e.prodB = e.id(t, "product B", `INSERT INTO products (merchant_Id, name, price, category, status) VALUES ($1, 'itest-scen-B', 500, 'c', '1') RETURNING product_id`, e.merchantID)
	e.prodOOS = e.id(t, "product OOS", `INSERT INTO products (merchant_Id, name, price, category, status) VALUES ($1, 'itest-scen-OOS', 700, 'c', 'out_of_stock') RETURNING product_id`, e.merchantID)
	e.registerID = e.openRegister(t, e.device)
	e.legacyDisc = "itest-disc-" + siret
	e.discountID = e.id(t, "discount", `
		INSERT INTO discounts (discount_id, merchant_id, discount_name, discount_desc, discount_value, discount_unit, valid_from, discounted_quantity, is_cumulative, is_time_limited, available, enabled)
		VALUES ($1, $2, 'ITest -20%', 'd', 20, 'PERCENTAGE', now(), 1, false, false, true, true)
		RETURNING discount_id_new`, e.legacyDisc, e.merchantID)

	custoRepo := customers.NewCustomerRepository(db)
	e.repo = NewOrdersLifeCycleRepository(db, custoRepo)
	auditSvc := audit.NewAuditService(audit.NewAuditRepository(db))
	notifSvc := notification.NewNotificationService(notification.NewNotificationRepository(db), nil, nil, nil)
	ordersSvc := orders.NewOrdersService(orders.NewOrdersRepository(db, orders.NewOrdersFetcher(db)), notifSvc, nil, auditSvc)
	bookingsSvc := bookings.NewBookingsService(bookings.NewBookingsRepository(db, zap.NewNop()), db, nil, nil,
		bookingevents.NewRepository(db), notifSvc, nil, zap.NewNop())
	e.svc = NewOrdersLifeCycleService(e.repo, nil, nil, nil, nil, zap.NewNop(), notifSvc,
		customers.NewCustomersService(custoRepo, auditSvc), nil, auditSvc, ordersSvc,
		receipt.NewReceiptService(receipt.NewReceiptRepository(db)), db, nil, nil, nil, nil, bookingsSvc)
	e.staff = middleware.WithUser(ctx, &authpkg.UserLoginRow{UserID: scenStaffID, MerchantID: e.merchantID})
	return e
}

// --- outils ----------------------------------------------------------------

func (e *scenEnv) mustExec(t *testing.T, label, q string, args ...any) {
	t.Helper()
	if _, err := e.db.ExecContext(e.ctx, q, args...); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
}

func (e *scenEnv) id(t *testing.T, label, q string, args ...any) string {
	t.Helper()
	var id int64
	if err := e.db.QueryRowContext(e.ctx, q, args...).Scan(&id); err != nil {
		t.Fatalf("seed %s: %v", label, err)
	}
	return strconv.FormatInt(id, 10)
}

func (e *scenEnv) count(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := e.db.QueryRowContext(e.ctx, q, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", q, err)
	}
	return n
}

func (e *scenEnv) openRegister(t *testing.T, device string) string {
	t.Helper()
	return e.id(t, "cash register", `
		INSERT INTO cash_registers (merchant_id, cash_desk_id, device_id, user_id, cash_fund, start_date, closure_comment)
		VALUES ($1, 1, $2, $3, 0, now(), '') RETURNING cash_register_id`, e.merchantID, device, scenStaffID)
}

func (e *scenEnv) closeRegister(t *testing.T, registerID string) {
	t.Helper()
	e.mustExec(t, "close register", `UPDATE cash_registers SET closed = TRUE, end_date = now() WHERE cash_register_id = $1`, registerID)
}

func (e *scenEnv) newCustomer(t *testing.T, name string) string {
	t.Helper()
	e.seq++
	return e.id(t, "customer", `
		INSERT INTO customer (merchant_id, customer_name, customer_tel, customer_brand)
		VALUES ($1, $2, $3, 'WELLO_RESTO') RETURNING customer_id`,
		e.merchantID, name, fmt.Sprintf("+3360%07d", e.seq*7919%10000000))
}

func (e *scenEnv) newTable(t *testing.T, name string) string {
	t.Helper()
	return e.id(t, "table", `INSERT INTO locations (merchant_id, location_name, seats) VALUES ($1, $2, 4) RETURNING location_id`, e.merchantID, name)
}

// newBooking : réservation confirmée sur une table, qui commence dans
// startInMinutes (négatif = déjà commencée), pour customerID.
func (e *scenEnv) newBooking(t *testing.T, customerID, tableID string, startInMinutes int) string {
	t.Helper()
	e.seq++
	id := e.id(t, "booking", `
		INSERT INTO bookings (booking_number, merchant_id, party_size, customer_id, booking_date_from, booking_date_to, booking_duration, created_by, status)
		VALUES ($1, $2, 2, $3, now() + make_interval(mins => $4), now() + make_interval(mins => $4 + 120), 120, 'itest', 'confirmed')
		RETURNING booking_id`, e.bookingNumber(), e.merchantID, customerID, startInMinutes)
	e.mustExec(t, "booked_location", `INSERT INTO booked_location (booking_id, location_id) VALUES ($1, $2)`, id, tableID)
	return id
}

// bookingNumber : 6 caractères au plus (bookings.booking_number varchar(6)).
func (e *scenEnv) bookingNumber() string {
	mid, _ := strconv.Atoi(e.merchantID)
	return fmt.Sprintf("Q%05d", (mid*97+e.seq)%100000)
}

func (e *scenEnv) newLoyaltyProgram(t *testing.T, id string) {
	t.Helper()
	e.mustExec(t, "loyalty program", `
		INSERT INTO customer_loyalty_programs
			(id, merchant_id, name, description, type, target_value, target_order_type, reward_type, reward_value, rewards_order_type, enabled, available)
		VALUES ($1, $2, 'itest', 'itest', 'orders_count', 5, 'IN TAKE_AWAY DELIVERY', 'free_product', 0, 'IN TAKE_AWAY DELIVERY', true, true)`,
		id, e.merchantID)
	e.mustExec(t, "loyalty program product", `
		INSERT INTO customer_loyalty_program_reward_products (id, product_id, loyalty_program_id) VALUES ($1, $2, $3)`,
		id+"-p", e.prodA, id)
}

func (e *scenEnv) newFreeProductReward(t *testing.T, customerID, programID string) string {
	t.Helper()
	return e.id(t, "reward", `
		INSERT INTO customer_rewards (customer_id, loyalty_program_id, reward_type, reward_order_type, reward_value, creation_date)
		VALUES ($1, $2, 'free_product', 'IN TAKE_AWAY DELIVERY', 0, now()) RETURNING reward_id`, customerID, programID)
}

func line(productID string, qty, price int) models.OrderProductPayload {
	return models.OrderProductPayload{ProductID: productID, ProductName: "itest", Quantity: qty, Price: price}
}

func discounted(p models.OrderProductPayload, discountID string, unitPrice int) models.OrderProductPayload {
	d := discountID
	p.DiscountID = &d
	p.DiscountedPrice = &unitPrice
	return p
}

// total : TTC envoyé par la caisse (le serveur ne le recalcule pas, cf.
// PrepareCreateOrder) = somme des lignes (prix remisé, suppléments) × quantité.
func total(products []models.OrderProductPayload) int {
	sum := 0
	for _, p := range products {
		unit := p.Price
		if p.DiscountedPrice != nil {
			unit = *p.DiscountedPrice
		}
		for _, x := range p.Extra {
			unit += x.Price
		}
		sum += unit * p.Quantity
	}
	return sum
}

// request : commande caisse sur place, totaux cohérents avec les lignes.
func (e *scenEnv) request(products ...models.OrderProductPayload) *models.RequestObject {
	device := e.device
	ttc := total(products)
	return &models.RequestObject{
		DeviceID: &device,
		Order: models.OrderRequest{
			OrderType: "IN", TTC: ttc, HT: ttc * 10 / 11, TVA: ttc - ttc*10/11,
			Products: products,
		},
	}
}

func (e *scenEnv) createErr(ctx context.Context, req *models.RequestObject) (*models.CreateOrderResult, error) {
	return e.svc.PrepareCreateOrder(ctx, req)
}

func (e *scenEnv) create(t *testing.T, req *models.RequestObject) string {
	t.Helper()
	res, err := e.createErr(e.staff, req)
	if err != nil || res == nil || res.Status != "success" {
		t.Fatalf("PrepareCreateOrder = (%+v, %v)", res, err)
	}
	return res.OrderID
}

// update : modification caisse (POST /orders/{id}/update), payload complet.
func (e *scenEnv) update(ctx context.Context, orderID string, req *models.RequestObject) error {
	oid := orderID
	req.Order.OrderID = &oid
	return e.svc.PrepareUpdateOrder(ctx, req)
}

func (e *scenEnv) mustUpdate(t *testing.T, orderID string, req *models.RequestObject) {
	t.Helper()
	if err := e.update(e.staff, orderID, req); err != nil {
		t.Fatalf("PrepareUpdateOrder(%s): %v", orderID, err)
	}
}

func (e *scenEnv) payErr(ctx context.Context, orderID string, amount int, mop string) (*models.Payment, error) {
	return e.svc.AddPayment(ctx, orderID, &models.PaymentRequest{DeviceID: e.device, MOP: mop, Amount: amount})
}

func (e *scenEnv) pay(t *testing.T, orderID string, amount int, mop string) string {
	t.Helper()
	p, err := e.payErr(e.staff, orderID, amount, mop)
	if err != nil || p == nil {
		t.Fatalf("AddPayment(%d %s) = (%+v, %v)", amount, mop, p, err)
	}
	return p.PaymentID
}

func (e *scenEnv) closeOrder(t *testing.T, orderID string) {
	t.Helper()
	if err := e.svc.SetDelivered(e.staff, orderID); err != nil {
		t.Fatalf("SetDelivered(%s): %v", orderID, err)
	}
}

type itemRow struct {
	ID          string
	ProductID   string
	Quantity    int
	BasePrice   int
	Price       int
	DiscountID  sql.NullString
	RewardID    sql.NullString
	Distributed bool
	DistQty     int
	ProdStatus  sql.NullString
}

func (e *scenEnv) items(t *testing.T, orderID string) []itemRow {
	t.Helper()
	rows, err := e.db.QueryContext(e.ctx, `
		SELECT order_item_id::text, product_id::text, quantity, COALESCE(base_price, 0), price, discount_id::text, reward_id::text,
		       COALESCE(isDistributed, FALSE), COALESCE(distributed_quantity, 0), production_status
		FROM orderitems WHERE order_id = $1 ORDER BY order_item_id`, orderID)
	if err != nil {
		t.Fatalf("read items: %v", err)
	}
	defer rows.Close()
	var out []itemRow
	for rows.Next() {
		var r itemRow
		if err := rows.Scan(&r.ID, &r.ProductID, &r.Quantity, &r.BasePrice, &r.Price, &r.DiscountID, &r.RewardID,
			&r.Distributed, &r.DistQty, &r.ProdStatus); err != nil {
			t.Fatalf("scan item: %v", err)
		}
		out = append(out, r)
	}
	return out
}

// keep : ligne existante renvoyée telle quelle par la caisse.
func keep(r itemRow) models.OrderProductPayload {
	p := line(r.ProductID, r.Quantity, r.BasePrice)
	id := r.ID
	p.OrderItemID = &id
	if r.DiscountID.Valid {
		d, unit := r.DiscountID.String, r.Price
		p.DiscountID, p.DiscountedPrice = &d, &unit
	}
	if r.RewardID.Valid {
		rid, unit := r.RewardID.String, r.Price
		p.RewardID, p.DiscountedPrice = &rid, &unit
	}
	return p
}

type orderRow struct {
	State       string
	BrandStatus string
	Approval    string
	IsPaid      bool
	Distributed bool
	Price       int
	CustomerID  sql.NullString
	DeliveredOn sql.NullTime
}

func (e *scenEnv) order(t *testing.T, orderID string) orderRow {
	t.Helper()
	var o orderRow
	if err := e.db.QueryRowContext(e.ctx, `
		SELECT COALESCE(state, ''), COALESCE(brand_status, ''), COALESCE(merchant_approval, ''), COALESCE(isPaid, FALSE),
		       COALESCE(isDistributed, FALSE), price, customer_id::text, delivered_on
		FROM orders WHERE order_id = $1`, orderID).
		Scan(&o.State, &o.BrandStatus, &o.Approval, &o.IsPaid, &o.Distributed, &o.Price, &o.CustomerID, &o.DeliveredOn); err != nil {
		t.Fatalf("read order %s: %v", orderID, err)
	}
	return o
}

func (e *scenEnv) ordersCount(t *testing.T) int {
	return e.count(t, `SELECT count(*) FROM orders WHERE merchant_id = $1`, e.merchantID)
}

func (e *scenEnv) receiptsSum(t *testing.T, orderID string) (n, sum int) {
	t.Helper()
	if err := e.db.QueryRowContext(e.ctx, `SELECT count(*), COALESCE(SUM(total_ttc), 0) FROM receipts WHERE order_id = $1`, orderID).Scan(&n, &sum); err != nil {
		t.Fatalf("read receipts: %v", err)
	}
	return n, sum
}

func (e *scenEnv) customerStats(t *testing.T, customerID string) (nbOrders, totalSpent int) {
	t.Helper()
	if err := e.db.QueryRowContext(e.ctx, `
		SELECT COALESCE(customer_nb_orders, 0), COALESCE(customer_total_spent, 0) FROM customer WHERE customer_id = $1`, customerID).
		Scan(&nbOrders, &totalSpent); err != nil {
		t.Fatalf("read customer stats: %v", err)
	}
	return nbOrders, totalSpent
}

func (e *scenEnv) cancel(t *testing.T, orderID string) {
	t.Helper()
	if err := e.svc.SetOrderDeleted(e.staff, models.DenyOrderInput{OrderID: orderID, DeletionReasonID: "1", DeletionComment: "itest"}); err != nil {
		t.Fatalf("SetOrderDeleted(%s): %v", orderID, err)
	}
}

// noPanic exécute fn et transforme une panique en échec lisible.
func noPanic(t *testing.T, label string, fn func() error) (err error) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s : panique au lieu d'une erreur : %v", label, r)
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return fn()
}

// --- scénarios -------------------------------------------------------------

func TestOrderLifecycleScenarios(t *testing.T) {
	db := pgtest.Open(t)
	e := newScenEnv(t, db, "siret-olc-scen")

	// ===================== Création =====================

	t.Run("S01 création caisse sur place complète", func(t *testing.T) {
		table := e.newTable(t, "T-S01")
		name, tel, comment := "Client S01", "+33611000001", "allergie arachide"
		p := line(e.prodA, 2, 1000)
		p.Extra = []*models.OrderExtraPayload{{ComponentID: "1", Price: 100}}
		p.Without = []*models.OrderWithoutPayload{{ComponentID: "2"}}
		p.Comment = &models.OrderItemCommentPayload{Content: "bien cuit"}
		req := e.request(p, line(e.prodB, 1, 500))
		req.Order.Customer = &models.CustomerRequest{Name: &name, Tel: &tel}
		req.Order.Comment = &comment
		req.Order.Locations = []models.OrderLocation{{LocationID: table}}
		o := e.create(t, req)

		got := e.order(t, o)
		if got.State != "OPEN" || got.BrandStatus != "PENDING" || got.Approval != "ACCEPTED" || got.IsPaid || got.Price != 2700 {
			t.Fatalf("commande créée = %+v, want OPEN/PENDING/ACCEPTED, non payée, 27,00 €", got)
		}
		if !got.CustomerID.Valid {
			t.Fatal("client non rattaché à la commande")
		}
		if n := len(e.items(t, o)); n != 2 {
			t.Fatalf("%d lignes, want 2", n)
		}
		byItem := `IN (SELECT order_item_id FROM orderitems WHERE order_id = $1)`
		if n := e.count(t, `SELECT count(*) FROM extra WHERE order_item_id `+byItem, o); n != 1 {
			t.Fatalf("%d supplément(s), want 1", n)
		}
		if n := e.count(t, `SELECT count(*) FROM without WHERE order_item_id `+byItem, o); n != 1 {
			t.Fatalf("%d « sans », want 1", n)
		}
		if n := e.count(t, `SELECT count(*) FROM order_comments WHERE order_id = $1`, o); n != 2 {
			t.Fatalf("%d commentaire(s), want 2 (commande + ligne)", n)
		}
		if n := e.count(t, `SELECT count(*) FROM order_location WHERE order_id = $1 AND location_id = $2`, o, table); n != 1 {
			t.Fatalf("table rattachée %d fois, want 1", n)
		}
		// extra.order_id / without.order_id : la création y écrit l'identifiant de
		// la ligne, la modification celui de la commande.
		if n := e.count(t, `SELECT count(*) FROM extra WHERE order_id = $1`, o); n != 1 {
			t.Errorf("extra.order_id ne contient pas la commande %s (%d ligne(s)) : la création y écrit order_item_id", o, n)
		}
	})

	t.Run("S02 produit en rupture : refusée sans rien écrire", func(t *testing.T) {
		before := e.ordersCount(t)
		res, err := e.createErr(e.staff, e.request(line(e.prodOOS, 1, 700)))
		if err != nil || res == nil || res.Status != "unavailable_products" {
			t.Fatalf("création = (%+v, %v), want unavailable_products", res, err)
		}
		if after := e.ordersCount(t); after != before {
			t.Fatalf("commandes %d -> %d : une commande a été écrite", before, after)
		}
	})

	t.Run("S03 sans appareil : refusée, ni commande ni client écrits", func(t *testing.T) {
		before, customersBefore := e.ordersCount(t), e.count(t, `SELECT count(*) FROM customer WHERE merchant_id = $1`, e.merchantID)
		name, tel := "Client S03", "+33611000003"
		req := e.request(line(e.prodA, 1, 1000))
		req.DeviceID = nil
		req.Order.Customer = &models.CustomerRequest{Name: &name, Tel: &tel}
		if _, err := e.createErr(e.staff, req); !errors.Is(err, models.ErrDeviceIDMissing) {
			t.Fatalf("création = %v, want ErrDeviceIDMissing", err)
		}
		if e.ordersCount(t) != before {
			t.Fatal("commande écrite malgré le refus")
		}
		if after := e.count(t, `SELECT count(*) FROM customer WHERE merchant_id = $1`, e.merchantID); after != customersBefore {
			t.Errorf("clients %d -> %d : fiche client créée alors que la commande est refusée", customersBefore, after)
		}
	})

	t.Run("S04 caisse fermée : refusée sans commande", func(t *testing.T) {
		before := e.ordersCount(t)
		req := e.request(line(e.prodA, 1, 1000))
		closedDevice := "itest-" + e.siret + "-nodev"
		req.DeviceID = &closedDevice
		if _, err := e.createErr(e.staff, req); !errors.Is(err, models.ErrNoCashRegisterOpen) {
			t.Fatalf("création = %v, want ErrNoCashRegisterOpen", err)
		}
		if e.ordersCount(t) != before {
			t.Fatal("commande écrite malgré la caisse fermée")
		}
	})

	t.Run("S05 commande à 0 € : payée d'emblée", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 0)))
		if !e.order(t, o).IsPaid {
			t.Fatal("commande à 0 € non payée")
		}
	})

	t.Run("S06 paiement saisi à la création", func(t *testing.T) {
		req := e.request(line(e.prodA, 1, 1000))
		req.Order.Payments = []models.PaymentPayload{{Amount: 1000, MOP: "ES"}}
		o := e.create(t, req)
		if got := e.order(t, o); !got.IsPaid {
			t.Fatalf("commande non payée après paiement à la création : %+v", got)
		}
		if e.count(t, `SELECT count(*) FROM payments WHERE order_id = $1 AND enabled AND hash IS NOT NULL`, o) != 1 {
			t.Fatal("paiement chaîné absent")
		}
	})

	t.Run("S07 paiement à la création refusé : pas de commande fantôme", func(t *testing.T) {
		before := e.ordersCount(t)
		req := e.request(line(e.prodA, 1, 1000))
		req.Order.Payments = []models.PaymentPayload{{Amount: 2000, MOP: "ES"}} // dépasse le total
		var notPaid *models.OrderNotFullyPaidError
		if _, err := e.createErr(e.staff, req); !errors.As(err, &notPaid) {
			t.Fatalf("création = %v, want OrderNotFullyPaidError", err)
		}
		if after := e.ordersCount(t); after != before {
			t.Errorf("commandes %d -> %d : la création a échoué mais la commande (et ses lignes) reste en base — création caisse non transactionnelle", before, after)
		}
	})

	t.Run("S08 récompense déjà utilisée : refusée sans commande", func(t *testing.T) {
		customer := e.newCustomer(t, "Client S08")
		e.newLoyaltyProgram(t, "itest-lp-s08-"+e.merchantID)
		reward := e.newFreeProductReward(t, customer, "itest-lp-s08-"+e.merchantID)
		free := func() models.OrderProductPayload {
			p, zero, rid := line(e.prodA, 1, 1000), 0, reward
			p.DiscountedPrice, p.RewardID = &zero, &rid
			return p
		}
		req := e.request(free(), line(e.prodB, 1, 500))
		req.Order.Customer = &models.CustomerRequest{CustomerID: &customer}
		e.create(t, req)

		before := e.ordersCount(t)
		req2 := e.request(free(), line(e.prodB, 1, 500))
		req2.Order.Customer = &models.CustomerRequest{CustomerID: &customer}
		if _, err := e.createErr(e.staff, req2); !errors.Is(err, models.ErrRewardUnavailable) {
			t.Fatalf("réutilisation = %v, want ErrRewardUnavailable", err)
		}
		if e.ordersCount(t) != before {
			t.Fatal("commande écrite malgré la récompense indisponible")
		}
	})

	t.Run("S09 numérotation des commandes", func(t *testing.T) {
		o1 := e.create(t, e.request(line(e.prodA, 1, 1000)))
		o2 := e.create(t, e.request(line(e.prodA, 1, 1000)))
		var n1, n2 int
		_ = db.QueryRow(`SELECT order_num FROM orders WHERE order_id = $1`, o1).Scan(&n1)
		_ = db.QueryRow(`SELECT order_num FROM orders WHERE order_id = $1`, o2).Scan(&n2)
		if n2 != n1%99+1 {
			t.Fatalf("order_num %d puis %d, want +1 (retour à 1 après 99)", n1, n2)
		}
	})

	// ===================== Remises =====================

	redemptions := func(t *testing.T, orderItemID string) (n, amount int) {
		t.Helper()
		if err := db.QueryRow(`SELECT count(*), COALESCE(SUM(amount_applied_cents), 0) FROM discount_redemptions WHERE order_item_id = $1`, orderItemID).Scan(&n, &amount); err != nil {
			t.Fatal(err)
		}
		return
	}

	t.Run("S10 remise produit à la création : liaison écrite", func(t *testing.T) {
		o := e.create(t, e.request(discounted(line(e.prodA, 1, 1000), e.discountID, 800)))
		it := e.items(t, o)[0]
		if it.DiscountID.String != e.discountID || it.Price != 800 || it.BasePrice != 1000 {
			t.Fatalf("ligne = %+v, want remise %s 10,00 -> 8,00", it, e.discountID)
		}
		if n, amount := redemptions(t, it.ID); n != 1 || amount != 200 {
			t.Fatalf("discount_redemptions = %d ligne(s), %d centimes, want 1 / 200", n, amount)
		}
	})

	t.Run("S11 remise sur une ligne de quantité 2 : montant pour les 2 unités", func(t *testing.T) {
		o := e.create(t, e.request(discounted(line(e.prodA, 2, 1000), e.discountID, 800)))
		it := e.items(t, o)[0]
		if _, amount := redemptions(t, it.ID); amount != 400 {
			t.Errorf("amount_applied_cents = %d, want 400 (2 × 2,00 €) : la remise d'une ligne n'est comptée que pour une unité dans les statistiques", amount)
		}
	})

	t.Run("S12 modification du prix remisé : liaison mise à jour", func(t *testing.T) {
		o := e.create(t, e.request(discounted(line(e.prodA, 1, 1000), e.discountID, 800)))
		it := e.items(t, o)[0]
		p := keep(it)
		unit := 900
		p.DiscountedPrice = &unit
		e.mustUpdate(t, o, e.request(p))
		if n, amount := redemptions(t, it.ID); n != 1 || amount != 100 {
			t.Fatalf("après modification : %d ligne(s), %d centimes, want 1 / 100", n, amount)
		}
	})

	t.Run("S13 remise retirée d'une ligne conservée : liaison supprimée", func(t *testing.T) {
		o := e.create(t, e.request(discounted(line(e.prodA, 1, 1000), e.discountID, 800)))
		it := e.items(t, o)[0]
		p := line(it.ProductID, 1, 1000)
		p.OrderItemID = &it.ID
		e.mustUpdate(t, o, e.request(p))
		if n, _ := redemptions(t, it.ID); n != 0 {
			t.Fatalf("liaison encore présente après retrait de la remise")
		}
		if e.items(t, o)[0].DiscountID.Valid {
			t.Fatal("discount_id encore posé sur la ligne")
		}
	})

	t.Run("S14 suppression d'une ligne remisée (commande 45539)", func(t *testing.T) {
		o := e.create(t, e.request(discounted(line(e.prodA, 1, 1000), e.discountID, 800), line(e.prodB, 1, 500)))
		its := e.items(t, o)
		var kept, removed itemRow
		for _, it := range its {
			if it.ProductID == e.prodB {
				kept = it
			} else {
				removed = it
			}
		}
		if err := e.update(e.staff, o, e.request(keep(kept))); err != nil {
			t.Fatalf("retrait de la ligne remisée refusé : %v", err)
		}
		if n := len(e.items(t, o)); n != 1 {
			t.Fatalf("%d lignes après retrait, want 1", n)
		}
		if n, _ := redemptions(t, removed.ID); n != 0 {
			t.Fatal("liaison de remise orpheline")
		}
		if got := e.order(t, o); got.Price != 500 {
			t.Fatalf("prix %d après retrait, want 500", got.Price)
		}
	})

	t.Run("S15 remplacement de toutes les lignes dont une remisée", func(t *testing.T) {
		o := e.create(t, e.request(discounted(line(e.prodA, 1, 1000), e.discountID, 800)))
		if err := e.update(e.staff, o, e.request(line(e.prodB, 2, 500))); err != nil {
			t.Fatalf("remplacement refusé : %v", err)
		}
		its := e.items(t, o)
		if len(its) != 1 || its[0].ProductID != e.prodB {
			t.Fatalf("lignes après remplacement = %+v", its)
		}
	})

	t.Run("S16 remise inconnue ignorée, remise au format historique convertie", func(t *testing.T) {
		unknown := line(e.prodA, 1, 1000)
		bogus, unit := "987654321", 900
		unknown.DiscountID, unknown.DiscountedPrice = &bogus, &unit
		legacy := discounted(line(e.prodB, 1, 500), e.legacyDisc, 400)
		o := e.create(t, e.request(unknown, legacy))
		for _, it := range e.items(t, o) {
			switch it.ProductID {
			case e.prodA:
				if it.DiscountID.Valid {
					t.Fatalf("remise inconnue conservée : %v", it.DiscountID)
				}
			case e.prodB:
				if it.DiscountID.String != e.discountID {
					t.Fatalf("remise historique %q non convertie : %v", e.legacyDisc, it.DiscountID)
				}
			}
		}
	})

	t.Run("S17 annulation d'une commande remisée", func(t *testing.T) {
		o := e.create(t, e.request(discounted(line(e.prodA, 1, 1000), e.discountID, 800)))
		e.cancel(t, o)
		if got := e.order(t, o); got.State != "CLOSED" || got.BrandStatus != "CANCELED" {
			t.Fatalf("après annulation = %+v", got)
		}
	})

	// ===================== Fidélité / récompenses =====================

	rewardState := func(t *testing.T, rewardID string) (used bool, onOrder string) {
		t.Helper()
		var on sql.NullString
		if err := db.QueryRow(`SELECT is_used, used_on_order_id::text FROM customer_rewards WHERE reward_id = $1`, rewardID).Scan(&used, &on); err != nil {
			t.Fatal(err)
		}
		return used, on.String
	}

	t.Run("S18 produit offert : consommé, rendu au retrait de la ligne, reconsommé", func(t *testing.T) {
		customer := e.newCustomer(t, "Client S18")
		lp := "itest-lp-s18-" + e.merchantID
		e.newLoyaltyProgram(t, lp)
		reward := e.newFreeProductReward(t, customer, lp)
		free := func() models.OrderProductPayload {
			p, zero, rid := line(e.prodA, 1, 1000), 0, reward
			p.DiscountedPrice, p.RewardID = &zero, &rid
			return p
		}
		req := e.request(free(), line(e.prodB, 1, 500))
		req.Order.Customer = &models.CustomerRequest{CustomerID: &customer}
		o := e.create(t, req)
		if used, on := rewardState(t, reward); !used || on != o {
			t.Fatalf("récompense après création = %v sur %q, want utilisée sur %s", used, on, o)
		}
		var paid itemRow
		for _, it := range e.items(t, o) {
			if !it.RewardID.Valid {
				paid = it
			}
		}
		upd := e.request(keep(paid))
		upd.Order.Customer = &models.CustomerRequest{CustomerID: &customer}
		e.mustUpdate(t, o, upd)
		if used, _ := rewardState(t, reward); used {
			t.Fatal("récompense non rendue après retrait de la ligne offerte")
		}
		upd2 := e.request(keep(paid), free())
		upd2.Order.Customer = &models.CustomerRequest{CustomerID: &customer}
		e.mustUpdate(t, o, upd2)
		if used, on := rewardState(t, reward); !used || on != o {
			t.Fatal("récompense non reconsommée quand la ligne offerte revient")
		}
	})

	freeOrder := func(t *testing.T, label string) (orderID, rewardID string) {
		t.Helper()
		customer := e.newCustomer(t, "Client "+label)
		lp := "itest-lp-" + label + "-" + e.merchantID
		e.newLoyaltyProgram(t, lp)
		rewardID = e.newFreeProductReward(t, customer, lp)
		p, zero, rid := line(e.prodA, 1, 1000), 0, rewardID
		p.DiscountedPrice, p.RewardID = &zero, &rid
		req := e.request(p, line(e.prodB, 1, 500))
		req.Order.Customer = &models.CustomerRequest{CustomerID: &customer}
		return e.create(t, req), rewardID
	}

	t.Run("S19 annulation : récompense rendue", func(t *testing.T) {
		o, reward := freeOrder(t, "s19")
		e.cancel(t, o)
		if used, _ := rewardState(t, reward); used {
			t.Fatal("récompense toujours utilisée après annulation")
		}
	})

	t.Run("S20 refus : récompense rendue", func(t *testing.T) {
		o, reward := freeOrder(t, "s20")
		if err := e.svc.DenyOrder(e.staff, o, models.DenyOrderRequest{DeletionReasonID: "1", DeletionComment: "itest"}); err != nil {
			t.Fatalf("DenyOrder: %v", err)
		}
		if got := e.order(t, o); got.State != "CLOSED" || got.BrandStatus != "DENIED" {
			t.Fatalf("après refus = %+v", got)
		}
		if used, _ := rewardState(t, reward); used {
			t.Fatal("récompense toujours utilisée après refus")
		}
	})

	t.Run("S21 clôture : récompense consommée, statistiques et fidélité créditées une fois", func(t *testing.T) {
		o, reward := freeOrder(t, "s21")
		e.pay(t, o, 500, "ES")
		e.closeOrder(t, o)
		if used, on := rewardState(t, reward); !used || on != o {
			t.Fatal("récompense rendue à la clôture")
		}
		customer := e.order(t, o).CustomerID.String
		if nb, spent := e.customerStats(t, customer); nb != 1 || spent != 500 {
			t.Fatalf("statistiques client = %d commande(s), %d centimes, want 1 / 500", nb, spent)
		}
	})

	// Progression du client sur un programme (les programmes des autres
	// scénarios, tous actifs, progressent aussi à chaque clôture).
	loyaltyProgress := func(t *testing.T, customerID, programID string) int {
		t.Helper()
		return e.count(t, `SELECT COALESCE(SUM(current_value), 0) FROM customer_loyalty_progress WHERE customer_id::text = $1 AND loyalty_program_id = $2`, customerID, programID)
	}

	t.Run("S22 réouverture puis reclôture : statistiques et fidélité non doublées", func(t *testing.T) {
		customer := e.newCustomer(t, "Client S22")
		lp := "itest-lp-s22-" + e.merchantID
		e.newLoyaltyProgram(t, lp)
		req := e.request(line(e.prodA, 1, 1000))
		req.Order.Customer = &models.CustomerRequest{CustomerID: &customer}
		o := e.create(t, req)
		e.pay(t, o, 1000, "ES")
		e.closeOrder(t, o)
		if p := loyaltyProgress(t, customer, lp); p != 1 {
			t.Fatalf("progression fidélité après clôture = %d, want 1", p)
		}
		if err := e.svc.ReopenClosedOrder(e.staff, o); err != nil {
			t.Fatalf("ReopenClosedOrder: %v", err)
		}
		if nb, _ := e.customerStats(t, customer); nb != 0 {
			t.Fatalf("statistiques non retirées à la réouverture : %d", nb)
		}
		e.closeOrder(t, o)
		if nb, spent := e.customerStats(t, customer); nb != 1 || spent != 1000 {
			t.Fatalf("statistiques après reclôture = %d / %d, want 1 / 1000", nb, spent)
		}
		if p := loyaltyProgress(t, customer, lp); p != 1 {
			t.Fatalf("progression fidélité doublée après reclôture : %d", p)
		}
	})

	t.Run("S23 réouverture puis annulation : fidélité retirée", func(t *testing.T) {
		customer := e.newCustomer(t, "Client S23")
		lp := "itest-lp-s23-" + e.merchantID
		e.newLoyaltyProgram(t, lp)
		req := e.request(line(e.prodA, 1, 1000))
		req.Order.Customer = &models.CustomerRequest{CustomerID: &customer}
		o := e.create(t, req)
		e.pay(t, o, 1000, "ES")
		e.closeOrder(t, o)
		if err := e.svc.ReopenClosedOrder(e.staff, o); err != nil {
			t.Fatalf("ReopenClosedOrder: %v", err)
		}
		e.cancel(t, o)
		if nb, spent := e.customerStats(t, customer); nb != 0 || spent != 0 {
			t.Fatalf("statistiques après annulation = %d / %d, want 0 / 0", nb, spent)
		}
		if p := loyaltyProgress(t, customer, lp); p != 0 {
			t.Errorf("progression fidélité = %d après annulation, want 0 : une commande annulée reste comptée dans la fidélité (et peut avoir déclenché une récompense)", p)
		}
	})

	// ===================== Clients =====================

	t.Run("S24 client existant : rattaché sans doublon", func(t *testing.T) {
		customer := e.newCustomer(t, "Client S24")
		before := e.count(t, `SELECT count(*) FROM customer WHERE merchant_id = $1`, e.merchantID)
		req := e.request(line(e.prodA, 1, 1000))
		req.Order.Customer = &models.CustomerRequest{CustomerID: &customer}
		o := e.create(t, req)
		if got := e.order(t, o).CustomerID.String; got != customer {
			t.Fatalf("client de la commande = %q, want %s", got, customer)
		}
		if after := e.count(t, `SELECT count(*) FROM customer WHERE merchant_id = $1`, e.merchantID); after != before {
			t.Fatalf("clients %d -> %d : doublon créé", before, after)
		}
	})

	t.Run("S25 modification sans client dans le payload (comportement actuel : client perdu)", func(t *testing.T) {
		customer := e.newCustomer(t, "Client S25")
		req := e.request(line(e.prodA, 1, 1000))
		req.Order.Customer = &models.CustomerRequest{CustomerID: &customer}
		o := e.create(t, req)
		e.mustUpdate(t, o, e.request(keep(e.items(t, o)[0])))
		if got := e.order(t, o).CustomerID; got.Valid {
			t.Fatalf("client conservé (%s) : le comportement a changé, mettre à jour le document", got.String)
		}
	})

	t.Run("S26 paiement sur compte client", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		if _, err := e.payErr(e.staff, o, 1000, models.AccountMOP); !errors.Is(err, models.ErrAccountCustomerRequired) {
			t.Fatalf("paiement compte sans client = %v, want ErrAccountCustomerRequired", err)
		}
		customer := e.newCustomer(t, "Client S26")
		req := e.request(line(e.prodA, 1, 1000))
		req.Order.Customer = &models.CustomerRequest{CustomerID: &customer}
		o2 := e.create(t, req)
		_, err := e.payErr(e.staff, o2, 1000, models.AccountMOP)
		if err != nil && strings.Contains(err.Error(), "does not exist") {
			t.Skipf("schéma incomplet sur cette base (migration 221, customer_account_settings) : %v", err)
		}
		if !errors.Is(err, models.ErrAccountInsufficientBalance) {
			t.Fatalf("paiement compte sans crédit = %v, want ErrAccountInsufficientBalance", err)
		}
		if e.count(t, `SELECT count(*) FROM payments WHERE order_id = $1`, o2) != 0 {
			t.Fatal("paiement écrit malgré le refus")
		}
	})

	// ===================== Réservations =====================

	bookingRow := func(t *testing.T, bookingID string) (status string, orderID sql.NullString) {
		t.Helper()
		if err := db.QueryRow(`SELECT status, order_id::text FROM bookings WHERE booking_id = $1`, bookingID).Scan(&status, &orderID); err != nil {
			t.Fatal(err)
		}
		return
	}

	t.Run("S27 commande sur la table d'une réservation : installée, client rattaché, terminée à la clôture", func(t *testing.T) {
		customer := e.newCustomer(t, "Client S27")
		table := e.newTable(t, "T-S27")
		booking := e.newBooking(t, customer, table, -10)
		req := e.request(line(e.prodA, 1, 1000))
		req.Order.Locations = []models.OrderLocation{{LocationID: table}}
		o := e.create(t, req)
		if status, on := bookingRow(t, booking); status != "seated" || on.String != o {
			t.Fatalf("réservation = %s / %v, want seated sur %s", status, on, o)
		}
		if got := e.order(t, o).CustomerID.String; got != customer {
			t.Fatalf("client de la réservation non rattaché : %q", got)
		}
		e.pay(t, o, 1000, "CB")
		e.closeOrder(t, o)
		if status, _ := bookingRow(t, booking); status != "completed" {
			t.Fatalf("réservation = %s après clôture, want completed", status)
		}
	})

	t.Run("S28 annulation de la commande d'une réservation installée", func(t *testing.T) {
		customer := e.newCustomer(t, "Client S28")
		table := e.newTable(t, "T-S28")
		booking := e.newBooking(t, customer, table, -10)
		req := e.request(line(e.prodA, 1, 1000))
		req.Order.Locations = []models.OrderLocation{{LocationID: table}}
		o := e.create(t, req)
		e.cancel(t, o)
		status, on := bookingRow(t, booking)
		if on.Valid {
			t.Fatalf("réservation encore liée à la commande annulée %s", on.String)
		}
		if status == "seated" {
			t.Errorf("réservation laissée « seated » sans commande : sans nouvelle commande sur la table, elle ne sera jamais terminée automatiquement")
		}
		// Lot B réservation (docs/reservation-client-commande.md) : une nouvelle
		// commande sur la table reprend la réservation installée sans commande.
		again := e.create(t, req)
		if status, on := bookingRow(t, booking); status != "seated" || on.String != again {
			t.Fatalf("nouvelle commande sur la table : réservation = %s / %v, want seated sur %s", status, on, again)
		}
	})

	t.Run("S29 réservation hors créneau ou autre table : non installée", func(t *testing.T) {
		customer := e.newCustomer(t, "Client S29")
		table, other := e.newTable(t, "T-S29"), e.newTable(t, "T-S29b")
		later := e.newBooking(t, customer, table, 300)
		req := e.request(line(e.prodA, 1, 1000))
		req.Order.Locations = []models.OrderLocation{{LocationID: table}}
		e.create(t, req)
		if status, _ := bookingRow(t, later); status != "confirmed" {
			t.Fatalf("réservation dans 5 h installée : %s", status)
		}
		now := e.newBooking(t, customer, other, -5)
		req2 := e.request(line(e.prodA, 1, 1000))
		req2.Order.Locations = []models.OrderLocation{{LocationID: table}}
		e.create(t, req2)
		if status, _ := bookingRow(t, now); status != "confirmed" {
			t.Fatalf("réservation d'une autre table installée : %s", status)
		}
	})

	t.Run("S30 le client de la réservation n'écrase pas celui de la commande", func(t *testing.T) {
		booker, walkIn := e.newCustomer(t, "Client S30 résa"), e.newCustomer(t, "Client S30 caisse")
		table := e.newTable(t, "T-S30")
		e.newBooking(t, booker, table, -10)
		req := e.request(line(e.prodA, 1, 1000))
		req.Order.Locations = []models.OrderLocation{{LocationID: table}}
		req.Order.Customer = &models.CustomerRequest{CustomerID: &walkIn}
		o := e.create(t, req)
		if got := e.order(t, o).CustomerID.String; got != walkIn {
			t.Fatalf("client de la commande = %s, want %s (saisi en caisse)", got, walkIn)
		}
	})

	// ===================== Paiements =====================

	t.Run("S31 paiements partiels, solde, sur-paiement refusé", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		e.pay(t, o, 400, "ES")
		if e.order(t, o).IsPaid {
			t.Fatal("payée après un acompte")
		}
		e.pay(t, o, 600, "CB")
		if !e.order(t, o).IsPaid {
			t.Fatal("non payée une fois soldée")
		}
		var notPaid *models.OrderNotFullyPaidError
		if _, err := e.payErr(e.staff, o, 100, "ES"); !errors.As(err, &notPaid) {
			t.Fatalf("sur-paiement = %v, want OrderNotFullyPaidError", err)
		}
	})

	t.Run("S32 titre-restaurant : code enregistré", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		p, err := e.svc.AddPayment(e.staff, o, &models.PaymentRequest{DeviceID: e.device, MOP: models.TicketRestoMOP, Amount: 900, Code: "TR-S32"})
		if err != nil || p == nil {
			t.Fatalf("paiement TR = (%+v, %v)", p, err)
		}
		if e.count(t, `SELECT count(*) FROM restaurant_ticket WHERE payment_id::text = $1 AND barcode = 'TR-S32'`, p.PaymentID) != 1 {
			t.Fatal("titre-restaurant non enregistré")
		}
	})

	t.Run("S33 annulation d'un paiement : commande non payée, journal", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		pid := e.pay(t, o, 1000, "ES")
		if err := e.svc.DisablePayment(e.staff, o, pid); err != nil {
			t.Fatalf("DisablePayment: %v", err)
		}
		if e.order(t, o).IsPaid {
			t.Fatal("toujours payée après annulation du paiement")
		}
		if e.count(t, `SELECT count(*) FROM payments WHERE payment_id::text = $1 AND enabled`, pid) != 0 {
			t.Fatal("paiement toujours actif")
		}
		if e.count(t, `SELECT count(*) FROM audit_logs WHERE merchant_id = $1 AND action = 'PAYMENT_CANCELLED' AND resource_id = $2`, e.merchantID, pid) != 1 {
			t.Fatal("annulation absente du journal d'audit")
		}
	})

	t.Run("S34 annulation d'un paiement d'une commande close : refusée", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		pid := e.pay(t, o, 1000, "ES")
		e.closeOrder(t, o)
		if err := e.svc.DisablePayment(e.staff, o, pid); !errors.Is(err, models.ErrPaymentOrderClosed) {
			t.Fatalf("DisablePayment(close) = %v, want ErrPaymentOrderClosed", err)
		}
	})

	t.Run("S35 paiement plateforme : non annulable en caisse", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		pid, err := e.repo.AddPaymentAndReturnID(e.ctx, models.Payment{
			MerchantID: e.merchantID, OrderID: o, Amount: 1000, MOP: models.PaymentUberEats, UserID: scenStaffID,
			OperationType: models.OperationTypeSale, CashRegisterID: "UBER_EATS",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.svc.DisablePayment(e.staff, o, strconv.FormatInt(pid, 10)); !errors.Is(err, models.ErrCannotDisableExternalPayments) {
			t.Fatalf("DisablePayment(UBER_EATS) = %v, want ErrCannotDisableExternalPayments", err)
		}
	})

	t.Run("S36 paiement de vente négatif ou nul : refusé", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		for _, amount := range []int{-500, 0} {
			if _, err := e.payErr(e.staff, o, amount, "ES"); err == nil {
				t.Errorf("paiement de vente de %d centimes accepté (négatif : remboursement déguisé, sans avoir ni droit POSRefund ; nul : ligne vide chaînée)", amount)
			}
		}
	})

	t.Run("S37 paiement sur une commande close : rien n'est écrit", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		e.pay(t, o, 1000, "ES")
		e.closeOrder(t, o)
		before := e.count(t, `SELECT count(*) FROM payments WHERE order_id = $1`, o)
		p, err := e.payErr(e.staff, o, 100, "ES")
		if err != nil || p != nil {
			t.Fatalf("paiement sur commande close = (%+v, %v), want (nil, nil)", p, err)
		}
		if e.count(t, `SELECT count(*) FROM payments WHERE order_id = $1`, o) != before {
			t.Fatal("paiement écrit sur une commande close")
		}
	})

	t.Run("S38 modification sans changement de prix d'une commande soldée : reste payée", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		e.pay(t, o, 1000, "ES")
		upd := e.request(keep(e.items(t, o)[0]))
		comment := "table près de la fenêtre"
		upd.Order.Comment = &comment
		e.mustUpdate(t, o, upd)
		if !e.order(t, o).IsPaid {
			t.Errorf("isPaid repassé à faux alors que la commande est toujours soldée (1000/1000) : la caisse l'affiche à encaisser")
		}
	})

	t.Run("S39 prix augmenté après paiement : clôture refusée jusqu'au complément", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		e.pay(t, o, 1000, "ES")
		e.mustUpdate(t, o, e.request(keep(e.items(t, o)[0]), line(e.prodB, 1, 500)))
		if got := e.order(t, o); got.IsPaid || got.Price != 1500 {
			t.Fatalf("après ajout = %+v, want 15,00 € non payée", got)
		}
		var notPaid *models.OrderNotFullyPaidError
		if err := e.svc.SetDelivered(e.staff, o); !errors.As(err, &notPaid) {
			t.Fatalf("clôture = %v, want OrderNotFullyPaidError", err)
		}
		e.pay(t, o, 500, "ES")
		e.closeOrder(t, o)
		if got := e.order(t, o); got.State != "CLOSED" {
			t.Fatalf("non close après complément : %+v", got)
		}
	})

	t.Run("S40 prix baissé sous le montant payé (comportement actuel : clôture refusée)", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000), line(e.prodB, 1, 500)))
		pid := e.pay(t, o, 1500, "ES")
		for _, it := range e.items(t, o) {
			if it.ProductID == e.prodA {
				e.mustUpdate(t, o, e.request(keep(it)))
			}
		}
		var notPaid *models.OrderNotFullyPaidError
		if err := e.svc.SetDelivered(e.staff, o); !errors.As(err, &notPaid) {
			t.Fatalf("clôture d'une commande trop payée = %v, want OrderNotFullyPaidError", err)
		}
		if err := e.svc.DisablePayment(e.staff, o, pid); err != nil {
			t.Fatal(err)
		}
		e.pay(t, o, 1000, "ES")
		e.closeOrder(t, o)
	})

	// ===================== Production / service =====================

	t.Run("S41 production terminée, prête, servie (à emporter)", func(t *testing.T) {
		req := e.request(line(e.prodA, 1, 1000), line(e.prodB, 2, 500))
		req.Order.OrderType = "TAKE_AWAY"
		o := e.create(t, req)
		its := e.items(t, o)
		var prods []ProductionStatusProduct
		var dist []models.DistributedProduct
		for _, it := range its {
			prods = append(prods, ProductionStatusProduct{OrderItemID: it.ID, OrderID: o, ProductionStatus: "DONE"})
			dist = append(dist, models.DistributedProduct{OrderItemID: it.ID})
		}
		if err := e.svc.UpdateProductionStatus(e.staff, &UpdateProductionStatusRequest{Products: prods}); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.SetReadyForDistribution(e.staff, models.ReadyForDistributionInput{OrderID: o}); err != nil {
			t.Fatal(err)
		}
		if got := e.order(t, o); got.BrandStatus != "READY_FOR_TAKE_AWAY" {
			t.Fatalf("après « prête » = %s, want READY_FOR_TAKE_AWAY", got.BrandStatus)
		}
		res, err := e.svc.SetDistributedProducts(e.staff, &models.SetDistributedProductsRequest{OrderID: o, Products: dist})
		if err != nil || res["status"] != "1" {
			t.Fatalf("SetDistributedProducts = (%v, %v)", res, err)
		}
		if got := e.order(t, o); !got.Distributed {
			t.Fatalf("commande non servie : %+v", got)
		}
	})

	t.Run("S42 retour en production : motif contrôlé", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 2, 1000)))
		it := e.items(t, o)[0]
		if _, err := e.svc.SetDistributedProducts(e.staff, &models.SetDistributedProductsRequest{OrderID: o, Products: []models.DistributedProduct{{OrderItemID: it.ID}}}); err != nil {
			t.Fatal(err)
		}
		bad := "CASSE"
		if _, err := e.svc.BackToProduction(e.staff, o, &models.BackToProductionRequest{Products: []models.DistributedProduct{{OrderItemID: it.ID, Quantity: 1}}, Reason: &bad}); !errors.Is(err, models.ErrInvalidInput) {
			t.Fatalf("motif inconnu = %v, want ErrInvalidInput", err)
		}
		good := "dropped"
		if _, err := e.svc.BackToProduction(e.staff, o, &models.BackToProductionRequest{Products: []models.DistributedProduct{{OrderItemID: it.ID, Quantity: 1}}, Reason: &good}); err != nil {
			t.Fatalf("retour en production : %v", err)
		}
		if got := e.items(t, o)[0]; got.DistQty != 1 || got.Distributed {
			t.Fatalf("ligne après retour = %+v, want 1 servie sur 2", got)
		}
	})

	t.Run("S43 modification après service : même quantité gardée servie, quantité augmentée à refaire", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 2, 1000)))
		it := e.items(t, o)[0]
		if _, err := e.svc.SetDistributedProducts(e.staff, &models.SetDistributedProductsRequest{OrderID: o, Products: []models.DistributedProduct{{OrderItemID: it.ID}}}); err != nil {
			t.Fatal(err)
		}
		e.mustUpdate(t, o, e.request(keep(e.items(t, o)[0])))
		if got := e.items(t, o)[0]; !got.Distributed {
			t.Fatalf("ligne servie remise en production par une modification sans changement : %+v", got)
		}
		p := keep(e.items(t, o)[0])
		p.Quantity = 3
		e.mustUpdate(t, o, e.request(p))
		if got := e.items(t, o)[0]; got.Distributed || got.ProdStatus.String != "CREATION" {
			t.Fatalf("quantité augmentée non remise en production : %+v", got)
		}
	})

	t.Run("S44 quantité réduite sous la quantité servie", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 3, 1000)))
		it := e.items(t, o)[0]
		if _, err := e.svc.SetDistributedProducts(e.staff, &models.SetDistributedProductsRequest{OrderID: o, Products: []models.DistributedProduct{{OrderItemID: it.ID}}}); err != nil {
			t.Fatal(err)
		}
		p := keep(e.items(t, o)[0])
		p.Quantity = 2
		e.mustUpdate(t, o, e.request(p))
		got := e.items(t, o)[0]
		if got.DistQty > got.Quantity {
			t.Errorf("distributed_quantity %d > quantity %d : la production affiche %d unité(s) à préparer", got.DistQty, got.Quantity, got.Quantity-got.DistQty)
		}
		if !got.Distributed {
			t.Errorf("ligne entièrement servie (2/2) remise en production (isDistributed=false, statut %s)", got.ProdStatus.String)
		}
	})

	t.Run("S45 départ en livraison d'une commande caisse", func(t *testing.T) {
		req := e.request(line(e.prodA, 1, 1000))
		req.Order.OrderType = "DELIVERY"
		o := e.create(t, req)
		if _, err := e.svc.StartDelivery(e.staff, o, scenStaffID); err != nil {
			t.Errorf("départ en livraison refusé : %v (brand_order_id NULL pour une commande Wello Resto)", err)
		}
		if got := e.order(t, o); got.BrandStatus != "EN_ROUTE_TO_DROPOFF" {
			t.Fatalf("brand_status = %s, want EN_ROUTE_TO_DROPOFF", got.BrandStatus)
		}
	})

	// ===================== Clôture =====================

	t.Run("S46 clôture d'une commande non soldée : refusée", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		e.pay(t, o, 300, "ES")
		var notPaid *models.OrderNotFullyPaidError
		if err := e.svc.SetDelivered(e.staff, o); !errors.As(err, &notPaid) || notPaid.PaidAmount != 300 || notPaid.Price != 1000 {
			t.Fatalf("clôture = %v, want OrderNotFullyPaidError 300/1000", err)
		}
		if got := e.order(t, o); got.State != "OPEN" {
			t.Fatalf("état %s après clôture refusée", got.State)
		}
		if n, _ := e.receiptsSum(t, o); n != 0 {
			t.Fatal("ticket émis pour une clôture refusée")
		}
	})

	t.Run("S47 clôture soldée : ticket, journal, commande servie", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000), line(e.prodB, 1, 500)))
		e.pay(t, o, 1500, "CB")
		e.closeOrder(t, o)
		got := e.order(t, o)
		if got.State != "CLOSED" || got.BrandStatus != "CLOSED" || !got.IsPaid || !got.Distributed || !got.DeliveredOn.Valid {
			t.Fatalf("après clôture = %+v", got)
		}
		if n, sum := e.receiptsSum(t, o); n != 1 || sum != 1500 {
			t.Fatalf("tickets = %d pour %d centimes, want 1 / 1500", n, sum)
		}
		if e.count(t, `SELECT count(*) FROM audit_logs WHERE merchant_id = $1 AND action = $2 AND resource_id = $3`, e.merchantID, models.ActionOrderClose, o) != 1 {
			t.Fatal("clôture absente du journal")
		}
	})

	t.Run("S48 double clôture : un seul ticket", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		e.pay(t, o, 1000, "ES")
		e.closeOrder(t, o)
		before := e.order(t, o).DeliveredOn
		e.closeOrder(t, o)
		if n, _ := e.receiptsSum(t, o); n != 1 {
			t.Fatalf("%d tickets après double clôture", n)
		}
		if after := e.order(t, o).DeliveredOn; !after.Time.Equal(before.Time) {
			t.Fatalf("delivered_on réécrit : %v -> %v", before.Time, after.Time)
		}
	})

	t.Run("S49 clôture rejouée sous verrou (double appui concurrent)", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		e.pay(t, o, 1000, "ES")
		e.closeOrder(t, o)
		// Les deux appuis ont passé OrderStillOpen avant que le premier ne
		// commite : le second arrive à SetDeliveredLocal sur une commande
		// close. Clôturée « hier » pour rendre un déplacement visible.
		e.mustExec(t, "antidate", `UPDATE orders SET delivered_on = now() - interval '1 day' WHERE order_id = $1`, o)
		before := e.order(t, o).DeliveredOn
		_, err := e.repo.SetDeliveredLocal(e.ctx, o)
		after := e.order(t, o).DeliveredOn
		if err == nil && !after.Time.Equal(before.Time) {
			t.Errorf("une clôture rejouée sur une commande close la redate (%v -> %v) : la vente change de jour fiscal", before.Time, after.Time)
		}
	})

	t.Run("S50 actions sur une commande close : sans effet ou refusées", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		e.pay(t, o, 1000, "ES")
		e.closeOrder(t, o)
		if err := e.update(e.staff, o, e.request(line(e.prodB, 5, 500))); err != nil {
			t.Fatalf("modification d'une commande close = %v, want nil (ignorée)", err)
		}
		if got := e.order(t, o); got.Price != 1000 || len(e.items(t, o)) != 1 {
			t.Fatalf("commande close modifiée : %+v", got)
		}
		if _, err := e.svc.AcceptOrder(e.staff, o); !errors.Is(err, models.ErrOrderClosed) {
			t.Fatalf("acceptation = %v, want ErrOrderClosed", err)
		}
		it := e.items(t, o)[0]
		if _, err := e.svc.BackToProduction(e.staff, o, &models.BackToProductionRequest{Products: []models.DistributedProduct{{OrderItemID: it.ID}}}); !errors.Is(err, models.ErrOrderClosed) {
			t.Fatalf("retour en production = %v, want ErrOrderClosed", err)
		}
		if res, _ := e.svc.SetDistributedProducts(e.staff, &models.SetDistributedProductsRequest{OrderID: o}); res["status"] != "0" {
			t.Fatalf("service d'une commande close = %v, want status 0", res)
		}
	})

	// ===================== Réouverture =====================

	t.Run("S51 réouverture, modification, reclôture : avoir puis nouveau ticket", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		e.pay(t, o, 1000, "ES")
		e.closeOrder(t, o)
		if err := e.svc.ReopenClosedOrder(e.staff, o); err != nil {
			t.Fatalf("ReopenClosedOrder: %v", err)
		}
		e.mustUpdate(t, o, e.request(keep(e.items(t, o)[0]), line(e.prodB, 1, 500)))
		e.pay(t, o, 500, "CB")
		e.closeOrder(t, o)
		if n, sum := e.receiptsSum(t, o); n != 3 || sum != 1500 {
			t.Fatalf("tickets = %d pour %d centimes, want 3 (vente, avoir, vente) / 1500", n, sum)
		}
	})

	t.Run("S52 réouverture puis reclôture sans changement : pas de nouveau ticket", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		e.pay(t, o, 1000, "ES")
		e.closeOrder(t, o)
		if err := e.svc.ReopenClosedOrder(e.staff, o); err != nil {
			t.Fatal(err)
		}
		e.closeOrder(t, o)
		if n, sum := e.receiptsSum(t, o); n != 1 || sum != 1000 {
			t.Fatalf("tickets = %d / %d, want 1 / 1000", n, sum)
		}
	})

	t.Run("S53 réouverture refusée : paiement sur un registre fermé", func(t *testing.T) {
		device := "itest-" + e.siret + "-s53"
		reg := e.openRegister(t, device)
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		if _, err := e.svc.AddPayment(e.staff, o, &models.PaymentRequest{DeviceID: device, MOP: "ES", Amount: 1000}); err != nil {
			t.Fatal(err)
		}
		e.closeOrder(t, o)
		e.closeRegister(t, reg)
		if err := e.svc.ReopenClosedOrder(e.staff, o); !errors.Is(err, models.ErrReopenPaymentRegisterClosed) {
			t.Fatalf("réouverture = %v, want ErrReopenPaymentRegisterClosed", err)
		}
		if e.order(t, o).State != "CLOSED" {
			t.Fatal("commande rouverte malgré le refus")
		}
	})

	// ===================== Annulation / refus =====================

	t.Run("S54 annulation d'une commande payée : paiements annulés, journal", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		e.pay(t, o, 1000, "ES")
		e.cancel(t, o)
		if got := e.order(t, o); got.State != "CLOSED" || got.BrandStatus != "CANCELED" || !got.DeliveredOn.Valid {
			t.Fatalf("après annulation = %+v", got)
		}
		if e.count(t, `SELECT count(*) FROM payments WHERE order_id = $1 AND enabled`, o) != 0 {
			t.Fatal("paiement encore actif")
		}
		if e.count(t, `SELECT count(*) FROM audit_logs WHERE merchant_id = $1 AND action = $2 AND resource_id = $3`, e.merchantID, models.ActionOrderDelete, o) != 1 {
			t.Fatal("annulation absente du journal")
		}
		if n, _ := e.receiptsSum(t, o); n != 0 {
			t.Fatal("ticket émis pour une commande annulée jamais vendue")
		}
	})

	t.Run("S55 refus d'une commande payée : paiements annulés", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		e.pay(t, o, 1000, "ES")
		if err := e.svc.DenyOrder(e.staff, o, models.DenyOrderRequest{DeletionReasonID: "1", DeletionComment: "itest"}); err != nil {
			t.Fatal(err)
		}
		if got := e.order(t, o); got.BrandStatus != "DENIED" || got.Approval != "DENIED" {
			t.Fatalf("après refus = %+v", got)
		}
		if e.count(t, `SELECT count(*) FROM payments WHERE order_id = $1 AND enabled`, o) != 0 {
			t.Fatal("paiement encore actif après refus")
		}
	})

	t.Run("S56 annulation d'une commande close : sans effet", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		e.pay(t, o, 1000, "ES")
		e.closeOrder(t, o)
		e.cancel(t, o)
		if got := e.order(t, o); got.BrandStatus != "CLOSED" {
			t.Fatalf("commande close annulée : %+v", got)
		}
		if e.count(t, `SELECT count(*) FROM payments WHERE order_id = $1 AND enabled`, o) != 1 {
			t.Fatal("paiement d'une commande close annulé")
		}
	})

	t.Run("S57 annulation refusée : paiement sur un registre fermé", func(t *testing.T) {
		device := "itest-" + e.siret + "-s57"
		reg := e.openRegister(t, device)
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		if _, err := e.svc.AddPayment(e.staff, o, &models.PaymentRequest{DeviceID: device, MOP: "ES", Amount: 400}); err != nil {
			t.Fatal(err)
		}
		e.closeRegister(t, reg)
		err := e.svc.SetOrderDeleted(e.staff, models.DenyOrderInput{OrderID: o, DeletionReasonID: "1", DeletionComment: "itest"})
		if !errors.Is(err, models.ErrOrderPaymentRegisterClosed) {
			t.Fatalf("annulation = %v, want ErrOrderPaymentRegisterClosed", err)
		}
		if got := e.order(t, o); got.State != "OPEN" {
			t.Fatalf("commande close malgré le refus : %+v", got)
		}
	})

	// ===================== Remboursements =====================

	refund := func(orderID string, amount int) error {
		return e.svc.ProcessRefund(e.staff, models.RefundRequest{OrderID: orderID, DeviceID: e.device, MOP: "ES", Amount: amount, Comment: "itest"})
	}
	closedOrder := func(t *testing.T) string {
		t.Helper()
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		e.pay(t, o, 1000, "ES")
		e.closeOrder(t, o)
		return o
	}

	t.Run("S58 remboursement partiel : paiement négatif et avoir", func(t *testing.T) {
		o := closedOrder(t)
		if err := refund(o, 300); err != nil {
			t.Fatalf("ProcessRefund: %v", err)
		}
		if e.count(t, `SELECT count(*) FROM payments WHERE order_id = $1 AND amount = -300 AND operation_type = 'REFUND'`, o) != 1 {
			t.Fatal("paiement de remboursement absent")
		}
		if n, sum := e.receiptsSum(t, o); n != 2 || sum != 700 {
			t.Fatalf("tickets = %d / %d, want 2 (vente, avoir) / 700", n, sum)
		}
	})

	t.Run("S59 remboursement supérieur au ticket : refusé", func(t *testing.T) {
		o := closedOrder(t)
		if err := refund(o, 1500); !errors.Is(err, models.ErrRefoundMustBeLowerThanOriginalReceipt) {
			t.Fatalf("ProcessRefund(1500) = %v, want ErrRefoundMustBeLowerThanOriginalReceipt", err)
		}
	})

	t.Run("S60 remboursements cumulés supérieurs au ticket : refusés", func(t *testing.T) {
		o := closedOrder(t)
		if err := refund(o, 800); err != nil {
			t.Fatal(err)
		}
		if err := refund(o, 800); err == nil {
			t.Errorf("second remboursement de 8,00 € accepté : 16,00 € remboursés sur une vente de 10,00 €")
		}
	})

	t.Run("S61 remboursement d'une commande sans ticket : refusé", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		if err := refund(o, 100); !errors.Is(err, models.ErrReceiptNotFound) {
			t.Fatalf("ProcessRefund(sans ticket) = %v, want ErrReceiptNotFound", err)
		}
	})

	// ===================== Cloisonnement entre établissements =====================

	b := newScenEnv(t, db, "siret-olc-scnb") // token "mtok-"+siret : varchar(20)

	t.Run("S62 paiement par un autre établissement : refusé", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		p, err := e.svc.AddPayment(b.staff, o, &models.PaymentRequest{DeviceID: b.device, MOP: "ES", Amount: 1000})
		if err == nil {
			t.Errorf("l'établissement B a encaissé %+v sur la commande %s de A", p, o)
		}
		if got := e.order(t, o); got.IsPaid {
			t.Errorf("commande de A marquée payée par un paiement de B")
		}
	})

	t.Run("S63 modification par un autre établissement : refusée sans panique", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		ctx, cancel := context.WithCancel(b.staff)
		err := noPanic(t, "PrepareUpdateOrder par B", func() error {
			return b.update(ctx, o, b.request(line(b.prodB, 9, 500)))
		})
		cancel() // libère la transaction laissée ouverte par une panique
		if err == nil {
			t.Errorf("modification de la commande de A par B acceptée")
		}
		if got := e.order(t, o); got.Price != 1000 || len(e.items(t, o)) != 1 {
			t.Fatalf("commande de A modifiée par B : %+v", got)
		}
	})

	t.Run("S64 production, service et livraison par un autre établissement : sans effet", func(t *testing.T) {
		req := e.request(line(e.prodA, 1, 1000))
		req.Order.OrderType = "DELIVERY"
		o := e.create(t, req)
		it := e.items(t, o)[0]
		_ = b.svc.UpdateProductionStatus(b.staff, &UpdateProductionStatusRequest{Products: []ProductionStatusProduct{{OrderItemID: it.ID, OrderID: o, ProductionStatus: "DONE"}}})
		if got := e.items(t, o)[0]; got.ProdStatus.String == "DONE" {
			t.Errorf("B a passé une ligne de A en production terminée")
		}
		_, _ = b.svc.SetDistributedProducts(b.staff, &models.SetDistributedProductsRequest{OrderID: o, Products: []models.DistributedProduct{{OrderItemID: it.ID}}})
		if got := e.items(t, o)[0]; got.DistQty != 0 {
			t.Errorf("B a marqué servie une ligne de A (distributed_quantity=%d)", got.DistQty)
		}
		_, _ = b.svc.StartDelivery(b.staff, o, scenStaffID)
		if got := e.order(t, o); got.BrandStatus == "EN_ROUTE_TO_DROPOFF" {
			t.Errorf("B a mis en livraison la commande de A")
		}
	})

	t.Run("S65 lecture des paiements par un autre établissement : refusée", func(t *testing.T) {
		o := e.create(t, e.request(line(e.prodA, 1, 1000)))
		e.pay(t, o, 1000, "ES")
		if ps, err := b.svc.GetPayments(b.staff, o); err == nil && len(ps) > 0 {
			t.Errorf("B lit les paiements de la commande %s de A : %+v", o, ps)
		}
	})

	t.Run("S66 annulation, réouverture, remboursement par un autre établissement : refusés", func(t *testing.T) {
		open := e.create(t, e.request(line(e.prodA, 1, 1000)))
		if err := b.svc.SetOrderDeleted(b.staff, models.DenyOrderInput{OrderID: open, DeletionReasonID: "1"}); err == nil {
			if got := e.order(t, open); got.State != "OPEN" {
				t.Errorf("B a annulé la commande de A")
			}
		}
		closed := closedOrder(t)
		if err := b.svc.ReopenClosedOrder(b.staff, closed); err == nil && e.order(t, closed).State != "CLOSED" {
			t.Errorf("B a rouvert la commande de A")
		}
		err := b.svc.ProcessRefund(b.staff, models.RefundRequest{OrderID: closed, DeviceID: b.device, MOP: "ES", Amount: 500, Comment: "itest"})
		if err == nil {
			t.Errorf("B a remboursé 5,00 € sur la commande %s de A (avoir émis dans la chaîne de B)", closed)
		}
	})
}
