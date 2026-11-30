//go:build postgres_integration

package order_life_cycle

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/models"
)

// Récompenses « produit offert » : orderitems.discount_id ne reçoit plus que
// des remises du marchand, orderitems.reward_id les récompenses
// (docs/ids-entiers-users-discounts-chantier.md, §9).
//
// Prérequis : migration 189 (orderitems.reward_id). Le test va jusqu'à
// l'INSERT réel dans orderitems puis discount_redemptions, comme
// legacy_discount_id_postgres_integration_test.go.
func TestResolveLineDiscounts_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	var hasColumn bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'orderitems' AND column_name = 'reward_id')`).Scan(&hasColumn); err != nil {
		t.Fatalf("check migration 189: %v", err)
	}
	if !hasColumn {
		t.Skip("migration 189 (orderitems.reward_id) non appliquée sur cette base")
	}

	// Identifiants fixes et très hauts : une récompense et une remise peuvent
	// porter le même numéro, il faut donc les maîtriser. Hors de portée des
	// séquences de la base de test.
	const (
		rewardOK          = 987001 // free_product disponible
		rewardOld         = 987002 // free_product, POS pas à jour (discount_id)
		rewardFixed       = 987004 // fixed_discount : réduction répartie sur plusieurs lignes
		rewardCollision   = 987003 // aussi une remise du marchand
		rewardUpdate      = 987005 // free_product rattachée à la commande (modification)
		rewardSolo        = 987006 // free_product, reward_id explicite sans écho
		rewardOtherClient = 987007 // free_product d'un autre client
		rewardElsewhere   = 987008 // free_product consommée par une autre commande
		rewardExpired     = 987009 // free_product expirée
		rewardWrongProd   = 987012 // free_product, déclarée sur un produit qu'elle n'offre pas
		discountMine      = 987010
		discountOther     = 987011
		programID         = "itest-rewardline-lp"
		customerID        = "itest-rewardline"
	)
	rewardIDs := []int{rewardOK, rewardOld, rewardFixed, rewardCollision, rewardUpdate, rewardSolo, rewardOtherClient, rewardElsewhere, rewardExpired, rewardWrongProd}

	cleanupFor := func(mid string) {
		for _, q := range []string{
			`DELETE FROM customer_rewards WHERE reward_id = ANY($1)`,
		} {
			_, _ = db.ExecContext(ctx, q, rewardIDs)
		}
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_program_reward_products WHERE loyalty_program_id = $1`, programID)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer_loyalty_programs WHERE id = $1`, programID)
		if mid == "" {
			return
		}
		for _, q := range []string{
			`DELETE FROM discount_redemptions WHERE merchant_id = $1`,
			`DELETE FROM orderitems WHERE merchant_id = $1`,
			`DELETE FROM orders WHERE merchant_id = $1`,
			`DELETE FROM discounts WHERE merchant_id = $1`,
			`DELETE FROM merchant WHERE id = $1`,
		} {
			_, _ = db.ExecContext(ctx, q, mid)
		}
	}

	seedMerchant := func(siret string) string {
		var oldID int64
		if err := db.QueryRowContext(ctx, `SELECT id FROM merchant WHERE siret = $1 LIMIT 1`, siret).Scan(&oldID); err == nil {
			cleanupFor(strconv.FormatInt(oldID, 10))
		}
		var id int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
			VALUES ('ITest RewardLine', 'a', '1', 's', '75001', 'Paris', $1, 'https://x', '06', $1, 'UTC')
			RETURNING id`, siret).Scan(&id); err != nil {
			t.Fatalf("seed merchant %s: %v", siret, err)
		}
		mid := strconv.FormatInt(id, 10)
		t.Cleanup(func() { cleanupFor(mid) })
		return mid
	}
	seedDiscount := func(idNew int, merchantID string) {
		if _, err := db.ExecContext(ctx, `
			INSERT INTO discounts (discount_id, discount_id_new, merchant_id, discount_name, discount_desc, discount_value, discount_unit, valid_from, discounted_quantity, is_cumulative, is_time_limited, available, enabled)
			VALUES ($1, $2, $3, 'ITest Reward', 'd', 20, 'PERCENTAGE', now(), 1, false, false, true, true)`,
			strconv.Itoa(idNew), idNew, merchantID); err != nil {
			t.Fatalf("seed discount %d: %v", idNew, err)
		}
	}
	// expires : expression SQL de expires_at.
	seedReward := func(id int, rewardType, customer string, usedOnOrder *string, expires string) {
		if _, err := db.ExecContext(ctx, `
			INSERT INTO customer_rewards (reward_id, customer_id, loyalty_program_id, reward_type, reward_value, creation_date, used_on_order_id, is_used, usage_date, expires_at)
			OVERRIDING SYSTEM VALUE
			VALUES ($1, $2, $3, $4, 500, now(), $5::integer, $5::integer IS NOT NULL, CASE WHEN $5::integer IS NOT NULL THEN now() END, `+expires+`)`,
			id, customer, programID, rewardType, usedOnOrder); err != nil {
			t.Fatalf("seed reward %d: %v", id, err)
		}
	}

	merchantID := seedMerchant("siret-rewardline")
	otherMerchantID := seedMerchant("siret-rewardline-o")
	seedDiscount(discountMine, merchantID)
	seedDiscount(discountOther, otherMerchantID)
	seedDiscount(rewardCollision, merchantID)

	// Programme de l'établissement : il offre les produits 1, 3, 4, 8, 13, 15.
	if _, err := db.ExecContext(ctx, `
		INSERT INTO customer_loyalty_programs (id, merchant_id, name, description, type, target_value, reward_type, reward_value)
		VALUES ($1, $2, 'itest', 'itest', 'orders_count', 5, 'free_product', 0)`, programID, merchantID); err != nil {
		t.Fatalf("seed program: %v", err)
	}
	for _, prod := range []string{"1", "3", "4", "8", "13", "15"} {
		if _, err := db.ExecContext(ctx, `
			INSERT INTO customer_loyalty_program_reward_products (id, product_id, loyalty_program_id) VALUES ($1, $2, $3)`,
			programID+"-"+prod, prod, programID); err != nil {
			t.Fatalf("seed program product %s: %v", prod, err)
		}
	}

	newOrder := func() string {
		var orderIntID int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO orders (merchant_id, order_num, brand_status, tva, ht, price, created_by)
			VALUES ($1, 1, 'ACCEPTED', 0, 800, 800, 'itest-rewardline-user')
			RETURNING order_id`, merchantID).Scan(&orderIntID); err != nil {
			t.Fatalf("seed order: %v", err)
		}
		return strconv.FormatInt(orderIntID, 10)
	}
	orderID, otherOrderID := newOrder(), newOrder()

	seedReward(rewardOK, "free_product", customerID, nil, "NULL")
	seedReward(rewardOld, "free_product", customerID, nil, "NULL")
	seedReward(rewardFixed, "fixed_discount", customerID, nil, "NULL")
	seedReward(rewardCollision, "free_product", customerID, nil, "NULL")
	seedReward(rewardUpdate, "free_product", customerID, &orderID, "NULL")
	seedReward(rewardSolo, "free_product", customerID, nil, "now() + interval '30 days'")
	seedReward(rewardOtherClient, "free_product", "itest-rewardline-other", nil, "NULL")
	seedReward(rewardElsewhere, "free_product", customerID, &otherOrderID, "NULL")
	seedReward(rewardExpired, "free_product", customerID, nil, "now() - interval '1 day'")
	seedReward(rewardWrongProd, "free_product", customerID, nil, "NULL")

	str := func(s string) *string { return &s }
	id := func(n int) *string { return str(strconv.Itoa(n)) }
	intp := func(n int) *int { return &n }
	repo := NewOrdersLifeCycleRepository(db, nil)

	type want struct{ discount, reward *string }
	check := func(label string, p models.OrderProductPayload, w want) {
		t.Helper()
		eq := func(a, b *string) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }
		if !eq(p.DiscountID, w.discount) || !eq(p.RewardID, w.reward) {
			dump := func(s *string) string {
				if s == nil {
					return "nil"
				}
				return *s
			}
			t.Fatalf("%s: discount_id/reward_id = %s/%s, want %s/%s", label, dump(p.DiscountID), dump(p.RewardID), dump(w.discount), dump(w.reward))
		}
	}

	// --- Création : orderID inconnu, les récompenses du client sont lues en base ---
	products := []models.OrderProductPayload{
		{ProductID: "1", RewardID: id(rewardOK), DiscountID: id(rewardOK)}, // 0. POS à jour (renvoie les deux)
		{ProductID: "2", DiscountID: id(discountMine)},                     // 1. remise du marchand
		{ProductID: "3", DiscountID: id(rewardOld)},                        // 2. POS pas à jour : reward dans discount_id
		{ProductID: "4", DiscountID: id(987099)},                           // 3. inconnu
		{ProductID: "5", DiscountID: id(discountOther)},                    // 4. remise d'un autre marchand
		{ProductID: "6", DiscountID: str("not-a-number")},                  // 5. ni legacy ni numérique
		{ProductID: "7", RewardID: str("abc")},                             // 6. reward_id invalide
		{ProductID: "8", DiscountID: id(rewardCollision)},                  // 7. remise ET récompense : reste une remise
		{ProductID: "9", DiscountID: id(rewardFixed)},                      // 8. réduction, POS pas à jour
		{ProductID: "10"}, // 9. rien
		{ProductID: "11", DiscountID: str("99999999999")},                                                               // 10. hors integer
		{ProductID: "12", Price: 500, RewardID: id(rewardFixed), DiscountID: id(rewardFixed), RewardDiscount: intp(50)}, // 11. réduction sur une 2e ligne
		{ProductID: "13", RewardID: id(rewardOK), DiscountID: id(discountMine)},                                         // 12. récompense déjà sur la ligne 0 : la remise reste
		{ProductID: "14", RewardID: id(987098), DiscountID: id(987098)},                                                 // 13. reward_id explicite inconnu
		{ProductID: "15", RewardID: id(rewardSolo)},                                                                     // 14. reward_id explicite valide, sans écho
		{ProductID: "2", RewardID: id(rewardWrongProd)},                                                                 // 15. produit non offert par le programme
		{ProductID: "1", RewardID: id(rewardOtherClient)},                                                               // 16. récompense d'un autre client
	}
	if err := repo.resolveLineDiscounts(ctx, merchantID, nil, customerID, products); err != nil {
		t.Fatalf("resolveLineDiscounts (create): %v", err)
	}
	check("0 POS à jour", products[0], want{nil, id(rewardOK)})
	check("1 remise du marchand", products[1], want{id(discountMine), nil})
	check("2 POS pas à jour", products[2], want{nil, id(rewardOld)})
	check("3 inconnu", products[3], want{nil, nil})
	check("4 autre marchand", products[4], want{nil, nil})
	check("5 non numérique", products[5], want{nil, nil})
	check("6 reward_id invalide", products[6], want{nil, nil})
	check("7 collision", products[7], want{id(rewardCollision), nil})
	check("8 réduction (discount_id)", products[8], want{nil, id(rewardFixed)})
	check("9 rien", products[9], want{nil, nil})
	check("10 hors integer", products[10], want{nil, nil})
	check("11 réduction sur plusieurs lignes", products[11], want{nil, id(rewardFixed)})
	if products[11].RewardDiscount == nil || *products[11].RewardDiscount != 50 {
		t.Fatalf("11: reward_discount must be kept, got %v", products[11].RewardDiscount)
	}
	if products[8].RewardDiscount != nil {
		t.Fatalf("8: no share sent, none kept, got %v", *products[8].RewardDiscount)
	}
	check("12 une récompense ne va que sur une ligne", products[12], want{id(discountMine), nil})
	check("13 reward_id explicite inconnu", products[13], want{nil, nil})
	check("14 reward_id explicite valide", products[14], want{nil, id(rewardSolo)})
	check("15 produit non offert", products[15], want{nil, nil})
	check("16 autre client", products[16], want{nil, nil})

	// --- Réduction sur une ligne en promotion : la promotion reste ; une part
	// sans réduction valable est retirée, une part trop grande plafonnée. ---
	mixed := []models.OrderProductPayload{
		{ProductID: "2", Price: 800, RewardID: id(rewardFixed), DiscountID: id(discountMine), RewardDiscount: intp(80)},
		{ProductID: "3", Price: 500, RewardID: id(rewardOld), RewardDiscount: intp(40)},      // produit offert : pas de part
		{ProductID: "4", Price: 300, DiscountID: id(discountMine), RewardDiscount: intp(30)}, // sans récompense
		{ProductID: "5", Price: 300, RewardID: id(rewardFixed), RewardDiscount: intp(900)},   // plafonnée au prix
	}
	if err := repo.resolveLineDiscounts(ctx, merchantID, nil, customerID, mixed); err != nil {
		t.Fatalf("resolveLineDiscounts (mixed): %v", err)
	}
	check("réduction + promotion", mixed[0], want{id(discountMine), id(rewardFixed)})
	if mixed[0].RewardDiscount == nil || *mixed[0].RewardDiscount != 80 {
		t.Fatalf("share on a promoted line must be kept, got %v", mixed[0].RewardDiscount)
	}
	if mixed[1].RewardDiscount != nil || mixed[2].RewardDiscount != nil {
		t.Fatalf("a share without a valid reduction must be dropped, got %v / %v", mixed[1].RewardDiscount, mixed[2].RewardDiscount)
	}
	if mixed[3].RewardDiscount == nil || *mixed[3].RewardDiscount != 300 {
		t.Fatalf("a share above the catalogue price must be capped, got %v", mixed[3].RewardDiscount)
	}

	// --- Sans client : aucune récompense ne peut aller sur une ligne. ---
	lone := []models.OrderProductPayload{{ProductID: "1", DiscountID: id(rewardOld)}, {ProductID: "3", RewardID: id(rewardOK)}}
	if err := repo.resolveLineDiscounts(ctx, merchantID, nil, "", lone); err != nil {
		t.Fatalf("resolveLineDiscounts (no customer): %v", err)
	}
	check("sans client (discount_id)", lone[0], want{nil, nil})
	check("sans client (reward_id)", lone[1], want{nil, nil})

	// --- Récompense du client utilisée ailleurs ou expirée : le client doit
	// recalculer (ErrRewardUnavailable), rien n'est écrit. ---
	for label, rid := range map[string]int{"utilisée par une autre commande": rewardElsewhere, "expirée": rewardExpired} {
		lines := []models.OrderProductPayload{{ProductID: "1", RewardID: id(rid)}}
		err := repo.resolveLineDiscounts(ctx, merchantID, nil, customerID, lines)
		if !errors.Is(err, models.ErrRewardUnavailable) {
			t.Fatalf("%s: want ErrRewardUnavailable, got %v", label, err)
		}
	}

	// --- Modification : la commande existe. La récompense déjà rattachée
	// (used_on_order_id) le reste ; une récompense disponible du client peut
	// être ajoutée ; une récompense consommée par une autre commande non. ---
	edit := []models.OrderProductPayload{
		{ProductID: "1", DiscountID: id(rewardUpdate)}, // rattachée, POS pas à jour
		{ProductID: "2", DiscountID: id(discountMine)},
		{ProductID: "4", RewardID: id(rewardOK)}, // disponible : ajoutée à la modification
	}
	if err := repo.resolveLineDiscounts(ctx, merchantID, &orderID, customerID, edit); err != nil {
		t.Fatalf("resolveLineDiscounts (update): %v", err)
	}
	check("modification : récompense rattachée", edit[0], want{nil, id(rewardUpdate)})
	check("modification : remise", edit[1], want{id(discountMine), nil})
	check("modification : récompense disponible ajoutée", edit[2], want{nil, id(rewardOK)})
	if err := repo.resolveLineDiscounts(ctx, merchantID, &orderID, customerID, []models.OrderProductPayload{{ProductID: "1", RewardID: id(rewardElsewhere)}}); !errors.Is(err, models.ErrRewardUnavailable) {
		t.Fatalf("modification : récompense d'une autre commande, want ErrRewardUnavailable, got %v", err)
	}

	// --- Écriture réelle : la ligne offerte n'a plus de discount_id, donc ni
	// valeur fiscale ni ligne discount_redemptions ; reward_id est enregistré. ---
	price := 0
	oid, err := repo.InsertOrderItem(ctx, &models.OrderItemInsert{
		OrderID:         orderID,
		ProductID:       "1",
		MerchantID:      merchantID,
		Quantity:        1,
		DiscountID:      products[0].DiscountID,
		RewardID:        products[0].RewardID,
		Price:           price,
		BasePrice:       500,
		DiscountedPrice: &price,
		CreatedBy:       "itest-rewardline-user",
	})
	if err != nil {
		t.Fatalf("InsertOrderItem (reward line): %v", err)
	}
	var gotDiscount, gotReward *int64
	if err := db.QueryRowContext(ctx, `SELECT discount_id, reward_id FROM orderitems WHERE order_item_id = $1`, oid).Scan(&gotDiscount, &gotReward); err != nil {
		t.Fatalf("read orderitems: %v", err)
	}
	if gotDiscount != nil || gotReward == nil || *gotReward != rewardOK {
		t.Fatalf("orderitems discount_id/reward_id = %v/%v, want NULL/%d", gotDiscount, gotReward, rewardOK)
	}
	var redemptions int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM discount_redemptions WHERE order_item_id = $1`, oid).Scan(&redemptions); err != nil {
		t.Fatalf("read discount_redemptions: %v", err)
	}
	if redemptions != 0 {
		t.Fatalf("a reward line must not create a discount_redemptions row, got %d", redemptions)
	}
}
