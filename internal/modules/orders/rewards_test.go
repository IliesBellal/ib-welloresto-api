package orders

import (
	"testing"
	"time"

	"welloresto-api/internal/models"
)

// Règles des récompenses au calcul du prix (docs/fidelite-parcours-et-cadeaux.md §4).

func freeProduct(id string, productIDs ...string) *models.DBReward {
	return &models.DBReward{RewardID: id, RewardType: "free_product", RewardValue: intPtr(10), ProductIDs: productIDs}
}

func unit(productID string, price int) models.OrderProductPayload {
	return models.OrderProductPayload{ProductID: productID, Quantity: 1, Price: price}
}

func promoUnit(productID string, price, discounted int, discountID string) models.OrderProductPayload {
	p := unit(productID, price)
	p.DiscountedPrice = intPtr(discounted)
	p.DiscountID = &discountID
	return p
}

func newPricingReq(orderType string) *models.PricingRequest {
	return &models.PricingRequest{Order: &models.OrderRequest{OrderType: orderType}}
}

// rewardedIndexes renvoie les positions des unités qui portent une récompense.
func rewardedIndexes(products []models.OrderProductPayload) []int {
	var out []int
	for i, p := range products {
		if p.RewardID != nil {
			out = append(out, i)
		}
	}
	return out
}

func TestApplyRewards_FreeProductIsZeroWhateverRewardValue(t *testing.T) {
	for _, value := range []*int{nil, intPtr(0), intPtr(10), intPtr(450)} {
		rw := freeProduct("1", "7")
		rw.RewardValue = value
		products := []models.OrderProductPayload{unit("7", 450)}
		(&OrdersService{}).applyRewards(newPricingReq("IN"), products, []*models.DBReward{rw})
		if products[0].RewardID == nil || products[0].DiscountedPrice == nil || *products[0].DiscountedPrice != 0 {
			t.Fatalf("reward_value=%v: the unit must be free (0), got %+v", value, products[0])
		}
	}
}

func TestApplyRewards_FreeProductCheapestUnitWhateverCartOrder(t *testing.T) {
	carts := [][]models.OrderProductPayload{
		{unit("7", 650), unit("8", 450), unit("9", 550)},
		{unit("9", 550), unit("7", 650), unit("8", 450)},
		{unit("8", 450), unit("9", 550), unit("7", 650)},
	}
	for _, products := range carts {
		(&OrdersService{}).applyRewards(newPricingReq("IN"), products, []*models.DBReward{freeProduct("1", "7", "8", "9")})
		idx := rewardedIndexes(products)
		if len(idx) != 1 || products[idx[0]].ProductID != "8" {
			t.Fatalf("the cheapest eligible unit (product 8) must be free, got %+v", products)
		}
	}
}

func TestApplyRewards_FreeProductTieBrokenByProductID(t *testing.T) {
	for _, products := range [][]models.OrderProductPayload{
		{unit("12", 500), unit("3", 500)},
		{unit("3", 500), unit("12", 500)},
	} {
		(&OrdersService{}).applyRewards(newPricingReq("IN"), products, []*models.DBReward{freeProduct("1", "3", "12")})
		idx := rewardedIndexes(products)
		if len(idx) != 1 || products[idx[0]].ProductID != "3" {
			t.Fatalf("same price: the lowest product id (3, numeric order) must be chosen, got %+v", products)
		}
	}
}

func TestApplyRewards_FreeProductPrefersUnitWithoutPromotion(t *testing.T) {
	// Le dessert 8 est en promotion à 200 : la récompense va au dessert 9
	// (500), sans promotion, même s'il est plus cher.
	products := []models.OrderProductPayload{promoUnit("8", 450, 200, "promo-1"), unit("9", 500)}
	(&OrdersService{}).applyRewards(newPricingReq("IN"), products, []*models.DBReward{freeProduct("1", "8", "9")})
	if products[1].RewardID == nil || *products[1].DiscountedPrice != 0 {
		t.Fatalf("the unit without promotion must be free, got %+v", products[1])
	}
	if products[0].RewardID != nil || *products[0].DiscountedPrice != 200 || *products[0].DiscountID != "promo-1" {
		t.Fatalf("the promoted unit must keep its promotion, got %+v", products[0])
	}
}

func TestApplyRewards_FreeProductReplacesPromotionWhenOnlyPromotedUnits(t *testing.T) {
	products := []models.OrderProductPayload{promoUnit("8", 450, 300, "promo-1"), promoUnit("8", 450, 300, "promo-1"), unit("5", 900)}
	(&OrdersService{}).applyRewards(newPricingReq("IN"), products, []*models.DBReward{freeProduct("1", "8")})
	idx := rewardedIndexes(products)
	if len(idx) != 1 || idx[0] != 0 {
		t.Fatalf("one promoted unit must become free, got %+v", products)
	}
	p := products[0]
	if *p.DiscountedPrice != 0 {
		t.Fatalf("free unit must be 0, got %d", *p.DiscountedPrice)
	}
	if models.RewardLineInDiscountID {
		if p.DiscountID == nil || *p.DiscountID != "1" {
			t.Fatalf("transition: discount_id must carry the reward, not the promotion, got %v", p.DiscountID)
		}
	} else if p.DiscountID != nil {
		t.Fatalf("a reward line must not keep the promotion, got %q", *p.DiscountID)
	}
	if *products[1].DiscountedPrice != 300 || *products[1].DiscountID != "promo-1" {
		t.Fatalf("the other promoted unit must keep its promotion, got %+v", products[1])
	}
}

func TestApplyRewards_MinimumOrderExcludesFreeUnit(t *testing.T) {
	cases := []struct {
		name     string
		products []models.OrderProductPayload
		min      int
		want     bool
	}{
		{"only the free product", []models.OrderProductPayload{unit("7", 600)}, 500, false},
		{"paid part below minimum", []models.OrderProductPayload{unit("7", 600), unit("5", 400)}, 500, false},
		{"paid part reaches minimum", []models.OrderProductPayload{unit("7", 600), unit("5", 500)}, 500, true},
		{"no minimum", []models.OrderProductPayload{unit("7", 600)}, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rw := freeProduct("1", "7")
			rw.MinOrderValue = tc.min
			req := newPricingReq("TAKE_AWAY")
			summary := (&OrdersService{}).applyRewards(req, tc.products, []*models.DBReward{rw})
			got := len(rewardedIndexes(tc.products)) == 1
			if got != tc.want {
				t.Fatalf("applied = %v, want %v (%+v)", got, tc.want, tc.products)
			}
			if len(summary) != 1 || summary[0].Applied != tc.want {
				t.Fatalf("summary must report applied=%v, got %+v", tc.want, summary)
			}
			if got && (len(req.Order.UsedRewards) != 1 || req.Order.UsedRewards[0].RewardID != "1") {
				t.Fatalf("used_rewards must list the reward, got %+v", req.Order.UsedRewards)
			}
			if !got && len(req.Order.UsedRewards) != 0 {
				t.Fatalf("an unapplied reward must not be used, got %+v", req.Order.UsedRewards)
			}
		})
	}
}

func TestApplyRewards_OrderTypeMatchesWholeWords(t *testing.T) {
	rw := freeProduct("1", "7")
	rw.RewardOrderType = "TAKE_AWAY DELIVERY"
	products := []models.OrderProductPayload{unit("7", 500)}
	(&OrdersService{}).applyRewards(newPricingReq("IN"), products, []*models.DBReward{rw})
	if products[0].RewardID != nil {
		t.Fatal("a TAKE_AWAY/DELIVERY reward must not apply to an IN order")
	}
	(&OrdersService{}).applyRewards(newPricingReq("TAKE_AWAY"), products, []*models.DBReward{rw})
	if products[0].RewardID == nil {
		t.Fatal("the reward must apply to a TAKE_AWAY order")
	}
}

func TestApplyRewards_OrderLevelRewardsSuspended(t *testing.T) {
	if orderLevelRewardsEnabled {
		t.Skip("order-level rewards enabled: covered by their own tests")
	}
	for _, typ := range []string{"fixed_discount", "percent_discount", "percentage_discount"} {
		rw := &models.DBReward{RewardID: "1", RewardType: typ, RewardValue: intPtr(300)}
		req := newPricingReq("TAKE_AWAY")
		products := []models.OrderProductPayload{unit("7", 1500)}
		summary := (&OrdersService{}).applyRewards(req, products, []*models.DBReward{rw})
		if len(req.Order.UsedRewards) != 0 {
			t.Fatalf("%s must not be consumed while suspended, got %+v", typ, req.Order.UsedRewards)
		}
		if len(req.Order.Payments) != 0 {
			t.Fatalf("%s must not add a REWARD payment while suspended, got %+v", typ, req.Order.Payments)
		}
		if len(summary) != 0 {
			t.Fatalf("%s must not be offered while suspended, got %+v", typ, summary)
		}
	}
}

func TestApplyRewards_MaxRewardsPerOrder(t *testing.T) {
	a, b := freeProduct("1", "7"), freeProduct("2", "7")
	a.MaxRewardsPerOrder, b.MaxRewardsPerOrder = 1, 1
	products := []models.OrderProductPayload{unit("7", 500), unit("7", 500)}
	req := newPricingReq("IN")
	summary := (&OrdersService{}).applyRewards(req, products, []*models.DBReward{a, b})
	if len(rewardedIndexes(products)) != 1 || len(req.Order.UsedRewards) != 1 || req.Order.UsedRewards[0].RewardID != "1" {
		t.Fatalf("only the first reward may apply, got products=%+v used=%+v", products, req.Order.UsedRewards)
	}
	if !summary[0].Applied || summary[1].Applied {
		t.Fatalf("summary must report the first applied and the second available, got %+v", summary)
	}
}

func TestApplyRewards_TwoRewardsOfferTwoDifferentUnits(t *testing.T) {
	products := []models.OrderProductPayload{unit("7", 500), unit("7", 500), unit("7", 500)}
	(&OrdersService{}).applyRewards(newPricingReq("IN"), products, []*models.DBReward{freeProduct("1", "7"), freeProduct("2", "7")})
	idx := rewardedIndexes(products)
	if len(idx) != 2 || *products[idx[0]].RewardID == *products[idx[1]].RewardID {
		t.Fatalf("two rewards must free two different units, got %+v", products)
	}
}

func TestApplyRewards_SummaryOffersRewardWithoutEligibleProduct(t *testing.T) {
	expires := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	rw := freeProduct("1", "7", "8")
	rw.ExpiresAt = &expires
	products := []models.OrderProductPayload{unit("5", 900)}
	summary := (&OrdersService{}).applyRewards(newPricingReq("IN"), products, []*models.DBReward{rw})
	if len(summary) != 1 {
		t.Fatalf("summary must list the reward, got %+v", summary)
	}
	s := summary[0]
	if s.Applied || s.RewardType != "free_product" || len(s.ProductIDs) != 2 || s.ExpiresAt == nil || !s.ExpiresAt.Equal(expires) {
		t.Fatalf("summary must offer the reward with its products and expiry, got %+v", s)
	}
	if s.RewardValue != nil {
		t.Fatalf("a free product has no meaningful value, got %d", *s.RewardValue)
	}
	if products[0].RewardID != nil || products[0].DiscountedPrice != nil {
		t.Fatalf("nothing may be added or changed in the cart, got %+v", products)
	}
}

func TestPickFreeProductUnit_MostExpensiveStrategy(t *testing.T) {
	products := []models.OrderProductPayload{unit("7", 650), unit("8", 450), unit("9", 550)}
	if idx := pickFreeProductUnit(products, []string{"7", "8", "9"}, models.FreeProductUnitMostExpensive); idx != 0 {
		t.Fatalf("most_expensive must pick product 7, got index %d", idx)
	}
	if idx := pickFreeProductUnit(products, nil, models.FreeProductUnitCheapest); idx != -1 {
		t.Fatalf("no product list: nothing eligible, got index %d", idx)
	}
}

func TestSortRewardsByPriority(t *testing.T) {
	d := func(day int) *time.Time { v := time.Date(2027, 1, day, 0, 0, 0, 0, time.UTC); return &v }
	s := func(v string) *string { return &v }
	rewards := []*models.DBReward{
		{RewardID: "10", CreationDate: s("2026-01-01")},                  // sans date de fin, ancienne
		{RewardID: "2", ExpiresAt: d(20), CreationDate: s("2026-06-01")}, // expire plus tard
		{RewardID: "3", ExpiresAt: d(5), CreationDate: s("2026-06-01")},  // expire d'abord
		{RewardID: "9", CreationDate: s("2026-01-01")},                   // même date que 10 : id
		{RewardID: "7", ExpiresAt: d(30), AppliedToOrder: true},          // déjà sur la commande
	}
	sortRewardsByPriority(rewards)
	want := []string{"7", "3", "2", "9", "10"}
	for i, id := range want {
		if rewards[i].RewardID != id {
			got := make([]string, len(rewards))
			for j, r := range rewards {
				got[j] = r.RewardID
			}
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

func TestGenerateProductKey_RewardUnitNeverMergesWithPaidUnit(t *testing.T) {
	s := &OrdersService{}
	paid := unit("7", 500)
	free := unit("7", 500)
	markFreeProductUnit(&free, "1")
	if s.generateProductKey(paid) == s.generateProductKey(free) {
		t.Fatal("a free unit must not be grouped with a paid unit of the same product")
	}
	other := unit("7", 500)
	markFreeProductUnit(&other, "2")
	if s.generateProductKey(free) == s.generateProductKey(other) {
		t.Fatal("units of two different rewards must not be grouped")
	}
}

func TestRewardAllowsOrderType(t *testing.T) {
	cases := []struct {
		raw, orderType string
		want           bool
	}{
		{"", "IN", true},
		{"IN TAKE_AWAY DELIVERY", "IN", true},
		{"TAKE_AWAY DELIVERY", "IN", false},
		{"take_away,delivery", "DELIVERY", true},
		{"TAKE_AWAY", "take_away", true},
	}
	for _, tc := range cases {
		if got := models.RewardAllowsOrderType(tc.raw, tc.orderType); got != tc.want {
			t.Fatalf("RewardAllowsOrderType(%q, %q) = %v, want %v", tc.raw, tc.orderType, got, tc.want)
		}
	}
}
