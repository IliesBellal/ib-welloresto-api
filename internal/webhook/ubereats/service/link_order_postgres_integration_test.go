//go:build postgres_integration

package service

import (
	"strconv"
	"testing"

	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/orders"
)

// Commande 4EFF8 (établissement 244) de bout en bout : deux menus inconnus avec le groupe
// Uber « Boisson », déjà mappé et partagé. Après le mapping, la commande est écrite comme
// le fait la création (orderitems + order_item_configuration), puis relue par le même
// code que GET /orders/{id} : chaque ligne doit avoir sa boisson. Avant la correction,
// configuration.attributes était vide (aucun lien produit ↔ groupe).
func TestUberMapping_SharedGroupVisibleInOrder_Postgres(t *testing.T) {
	const merchantID = "itest-ue-link"
	s, count, exec, ctx := newMappingFixture(t, merchantID)

	cleanupOrders := func() {
		for _, q := range []string{
			`DELETE FROM order_item_configuration WHERE order_item_id IN (SELECT order_item_id FROM orderitems WHERE merchant_id = $1)`,
			`DELETE FROM orderitems WHERE merchant_id = $1`,
			`DELETE FROM orders WHERE merchant_id = $1`,
		} {
			_, _ = s.db.ExecContext(ctx, q, merchantID)
		}
	}
	cleanupOrders()
	t.Cleanup(cleanupOrders)

	// Groupe déjà mappé (identifiant numérique : valable avant et après la migration
	// 197), rattaché comme en prod à un autre produit par configurable_attributes.product_id.
	exec(`INSERT INTO products (merchant_id, name, price, category) VALUES ($1, 'itest-ue-seed', 0, 'UBER_EATS')`, merchantID)
	var seedProduct int
	if err := s.db.QueryRowContext(ctx, `SELECT product_id FROM products WHERE merchant_id = $1`, merchantID).Scan(&seedProduct); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO configurable_attributes (id, product_id, merchant_id, brand, name, title, max_options) VALUES ('9100021', $1, $2, 'UBER_EATS', 'ue_boisson', 'Boisson', 99)`, seedProduct, merchantID)
	exec(`INSERT INTO integration_uber_eats_attributes_mapping (merchant_id, configurable_attribute_id, modifier_group_id) VALUES ($1, '9100021', 'Boisson')`, merchantID)

	order := parseOrder(t, `{"cart": {"items": [
	  {"id": "itest-truffiere", "title": "Menu La Truffière", "quantity": 1, "price": {"unit_price": {"amount": 2190}},
	   "selected_modifier_groups": [{"id": "Boisson", "title": "Boisson", "selected_items": [
	     {"id": "itest-coca", "title": "Coca-Cola", "quantity": 1, "price": {"unit_price": {"amount": 0}}}]}]},
	  {"id": "itest-monsieur", "title": "Menu Le Monsieur", "quantity": 1, "price": {"unit_price": {"amount": 1790}},
	   "selected_modifier_groups": [{"id": "Boisson", "title": "Boisson", "selected_items": [
	     {"id": "itest-lipton", "title": "Lipton Ice Tea", "quantity": 1, "price": {"unit_price": {"amount": 0}}}]}]}]}}`)

	lines, err := s.mapUberItemsToOrderProducts(ctx, merchantID, order.Cart.Items)
	if err != nil || len(lines) != 2 {
		t.Fatalf("mapUberItemsToOrderProducts = (%+v, %v)", lines, err)
	}
	for _, l := range lines {
		if l.Config == nil || len(l.Config.Attributes) != 1 || len(l.Config.Attributes[0].Options) != 1 || l.Comment != nil {
			t.Fatalf("ligne %s = %+v, want une option structurée et aucun commentaire", l.ProductName, l)
		}
	}

	// Un lien par produit de la commande, désactivé (hors menus), aucun pour le produit d'amorce.
	if n := count(`SELECT count(*) FROM product_configurable_attribute WHERE configurable_attribute_id = '9100021' AND enabled = FALSE AND product_id IN ($1, $2)`,
		lines[0].ProductID, lines[1].ProductID); n != 2 {
		t.Fatalf("%d liens désactivés produit ↔ Boisson, want 2", n)
	}
	if n := count(`SELECT count(*) FROM product_configurable_attribute WHERE configurable_attribute_id = '9100021'`); n != 2 {
		t.Fatalf("%d liens au total, want 2", n)
	}

	// Deuxième commande identique : rien de plus (ON CONFLICT DO NOTHING).
	if _, err := s.mapUberItemsToOrderProducts(ctx, merchantID, order.Cart.Items); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM product_configurable_attribute WHERE configurable_attribute_id = '9100021'`); n != 2 {
		t.Fatalf("%d liens après une deuxième commande, want 2", n)
	}

	// Écriture de la commande comme la création (colonnes utiles à la lecture).
	var orderID int64
	if err := s.db.QueryRowContext(ctx, `
		INSERT INTO orders (merchant_id, order_num, brand, brand_status, order_type, state, price, TVA, HT, created_by, fulfillment_type)
		VALUES ($1, 98, 'UBER_EATS', 'CREATED', 'DELIVERY', 'OPEN', 3980, 0, 3980, $2, 'DELIVERY_BY_UBER')
		RETURNING order_id`, merchantID, models.UberEatsWebhookUserID).Scan(&orderID); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{} // order_item_id -> option attendue
	for i, l := range lines {
		var itemID int64
		if err := s.db.QueryRowContext(ctx, `
			INSERT INTO orderitems (order_id, product_id, merchant_id, quantity, price)
			VALUES ($1, $2, $3, 1, $4) RETURNING order_item_id`, orderID, l.ProductID, merchantID, l.Price).Scan(&itemID); err != nil {
			t.Fatal(err)
		}
		opt := l.Config.Attributes[0].Options[0]
		exec(`INSERT INTO order_item_configuration (order_item_id, configuration_attribute_id, configuration_attribute_option_id, quantity)
			VALUES ($1, $2, $3, $4)`, itemID, l.Config.Attributes[0].ID, opt.ID, opt.Quantity)
		want[strconv.FormatInt(itemID, 10)] = []string{"Coca-Cola", "Lipton Ice Tea"}[i]
	}

	// Relecture par le code de GET /orders/{id}.
	repo := orders.NewOrdersRepository(s.db, orders.NewOrdersFetcher(s.db))
	got, err := repo.GetOrdersByIDs(ctx, merchantID, []string{strconv.FormatInt(orderID, 10)})
	if err != nil || len(got) != 1 || len(got[0].Products) != 2 {
		t.Fatalf("GetOrdersByIDs = (%+v, %v)", got, err)
	}
	for _, p := range got[0].Products {
		if len(p.Configuration.Attributes) != 1 || p.Configuration.Attributes[0].Title != "Boisson" {
			t.Fatalf("ligne %s : configuration = %+v, want le groupe Boisson", p.Name, p.Configuration.Attributes)
		}
		var selected []string
		for _, o := range p.Configuration.Attributes[0].Options {
			if o.Selected {
				selected = append(selected, o.Title)
			}
		}
		if len(selected) != 1 || selected[0] != want[p.OrderItemID] {
			t.Fatalf("ligne %s : options choisies = %v, want [%s]", p.Name, selected, want[p.OrderItemID])
		}
	}
}
