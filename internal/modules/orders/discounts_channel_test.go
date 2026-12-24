package orders

import (
	"context"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"

	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/auth"
)

// TestGetPricing_POSChannel : POST /orders/pricing est le point d'entrée de la
// caisse. Il pose lui-même le canal POS — le client ne le choisit pas — et le
// pricing n'applique que les promotions « tous canaux » ou qui citent la
// caisse (docs/promotions-canaux.md).
func TestGetPricing_POSChannel(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()
	svc := &OrdersService{ordersRepo: NewOrdersRepository(db, nil)}

	mock.ExpectQuery(`FROM merchant m`).
		WillReturnRows(sqlmock.NewRows([]string{"timezone", "currency", "delivery_fees", "delivery_fees_limit", "minimum_cart_for_delivery_order"}).
			AddRow("Europe/Paris", "EUR", 300, 2000, 0))
	mock.ExpectQuery(`WHERE status NOT IN`).
		WillReturnRows(sqlmock.NewRows([]string{"product_id", "name", "status"}))
	mock.ExpectQuery(`FROM products p\s+INNER JOIN tva_categories`).
		WillReturnRows(sqlmock.NewRows([]string{"product_id", "name", "price", "price_take_away", "price_delivery", "tva_rate_in", "tva_rate_delivery", "tva_rate_take_away"}).
			AddRow("A", "Burger", 1000, 1000, 1100, 10.0, 5.5, 5.5))
	// Deux promotions non cumulables sur A : la première (borne seule, -50 %)
	// serait appliquée si le canal n'était pas filtré ; la seconde (caisse
	// seule, -20 %) doit l'être.
	mock.ExpectQuery(`COALESCE\(d\.discount_order_type, ''\)`).
		WillReturnRows(sqlmock.NewRows(discountColumns).
			AddRow("kiosk-only", "", nil, "Borne -50%", "desc", 50, "PERCENTAGE", 0.0, "", nil, nil, 1, false, true, 0, "KIOSK").
			AddRow("pos-only", "", nil, "Caisse -20%", "desc", 20, "PERCENTAGE", 0.0, "", nil, nil, 1, false, true, 1, "POS"))
	mock.ExpectQuery(`FROM discounts_products dp`).
		WillReturnRows(sqlmock.NewRows([]string{"discount_id", "product_id", "new_price"}).
			AddRow("kiosk-only", "A", nil).
			AddRow("pos-only", "A", nil))
	mock.ExpectQuery(`discounts_products_options`).
		WillReturnRows(sqlmock.NewRows([]string{"option_id", "product_id", "discount_id", "new_price", "is_option_mandatory"}))
	mock.ExpectQuery(`.+`).
		WillReturnRows(sqlmock.NewRows([]string{"seconds"}).AddRow(nil))

	req := &models.PricingRequest{
		Order: &models.OrderRequest{
			OrderType: "IN",
			Products:  []models.OrderProductPayload{{ProductID: "A", Quantity: 1}},
		},
	}
	ctx := middleware.WithUser(context.Background(), &auth.UserLoginRow{MerchantID: "42"})

	resp, err := svc.GetPricing(ctx, req)
	if err != nil {
		t.Fatalf("GetPricing: %v", err)
	}
	if req.Channel != models.ChannelPOS {
		t.Fatalf("Channel = %q, want %q", req.Channel, models.ChannelPOS)
	}
	if resp.Status != "success" {
		t.Fatalf("unexpected pricing response: %+v", resp)
	}
	order := resp.OrderRequest.Order
	if order.TTC != 800 {
		t.Fatalf("TTC = %d, want 800 (-20 %% de la promotion caisse, pas -50 %% de la promotion borne)", order.TTC)
	}
	if len(order.Products) != 1 || order.Products[0].DiscountID == nil || *order.Products[0].DiscountID != "pos-only" {
		t.Fatalf("A must be discounted by 'pos-only', got %+v", order.Products)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("expectations: %v", err)
	}
}
