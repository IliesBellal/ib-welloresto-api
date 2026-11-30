package orders

import (
	"testing"

	"welloresto-api/internal/models"
)

// Réductions de fidélité en montant ou en % réparties dans le prix des lignes
// (C7, D12 de docs/fidelite-parcours-et-cadeaux.md).

func orderReward(id, rewardType string, value int) *models.DBReward {
	return &models.DBReward{RewardID: id, RewardType: rewardType, RewardValue: intPtr(value)}
}

func taxedUnit(productID string, price int, rate float64) models.OrderProductPayload {
	p := unit(productID, price)
	p.TvaRate = rate
	return p
}

func withOption(p models.OrderProductPayload, extra int) models.OrderProductPayload {
	p.Config = &models.ProductConfiguration{Attributes: []models.ConfigurationAttribute{{
		ID:      "attr",
		Options: []models.ConfigurationOption{{ID: "opt", ExtraPrice: extra, Selected: true}},
	}}}
	return p
}

func sharesOf(products []models.OrderProductPayload) (shares []int, total int) {
	for _, p := range products {
		s := 0
		if p.RewardDiscount != nil {
			s = *p.RewardDiscount
		}
		shares = append(shares, s)
		total += s
	}
	return shares, total
}

// stripeTotal reproduit les lignes de Stripe Checkout
// (stripe.CreateCheckoutSession) : prix après remise + options payantes, par
// quantité.
func stripeTotal(products []models.OrderProductPayload) int {
	total := 0
	for _, p := range products {
		unit := p.Price
		if p.DiscountedPrice != nil {
			unit = *p.DiscountedPrice
		}
		if p.Config != nil {
			for _, a := range p.Config.Attributes {
				for _, o := range a.Options {
					if o.Selected && o.ExtraPrice > 0 {
						unit += o.ExtraPrice
					}
				}
			}
		}
		total += unit * p.Quantity
	}
	return total
}

func TestApplyRewards_FixedDiscountSpreadProrataAcrossVATRates(t *testing.T) {
	// Pizza 10 € à 10 %, vin 20 € à 20 % : 3 € de réduction → 1 € et 2 €.
	// Le taux de 20 % n'est pas privilégié.
	products := []models.OrderProductPayload{taxedUnit("pizza", 1000, 10), taxedUnit("vin", 2000, 20)}
	req := newPricingReq("IN")
	summary := (&OrdersService{}).applyRewards(req, products, []*models.DBReward{orderReward("5", "fixed_discount", 300)})

	shares, total := sharesOf(products)
	if total != 300 || shares[0] != 100 || shares[1] != 200 {
		t.Fatalf("shares = %v (total %d), want [100 200]", shares, total)
	}
	if *products[0].DiscountedPrice != 900 || *products[1].DiscountedPrice != 1800 {
		t.Fatalf("prices = %d / %d, want 900 / 1800", *products[0].DiscountedPrice, *products[1].DiscountedPrice)
	}
	for _, p := range products {
		if p.RewardID == nil || *p.RewardID != "5" {
			t.Fatalf("every unit with a share must carry the reward, got %+v", p)
		}
	}
	if len(req.Order.Payments) != 0 {
		t.Fatalf("no REWARD payment any more, got %+v", req.Order.Payments)
	}
	if len(req.Order.UsedRewards) != 1 || req.Order.UsedRewards[0].RewardID != "5" {
		t.Fatalf("used_rewards = %+v, want [5]", req.Order.UsedRewards)
	}
	if len(summary) != 1 || !summary[0].Applied || summary[0].RewardValue == nil || *summary[0].RewardValue != 300 {
		t.Fatalf("summary must report the applied reduction with its value, got %+v", summary)
	}
}

func TestApplyRewards_PercentDiscountAfterFreeProduct(t *testing.T) {
	// Dessert offert, puis –10 % sur ce que le client paie encore (30 €).
	free := freeProduct("1", "dessert")
	free.MaxRewardsPerOrder = 0
	percent := orderReward("2", "percent_discount", 10)
	products := []models.OrderProductPayload{taxedUnit("pizza", 1000, 10), taxedUnit("vin", 2000, 20), taxedUnit("dessert", 500, 10)}
	req := newPricingReq("IN")
	(&OrdersService{}).applyRewards(req, products, []*models.DBReward{free, percent})

	if *products[2].DiscountedPrice != 0 || *products[2].RewardID != "1" || products[2].RewardDiscount != nil {
		t.Fatalf("the dessert must be free and get no share, got %+v", products[2])
	}
	shares, total := sharesOf(products)
	if total != 300 || shares[0] != 100 || shares[1] != 200 {
		t.Fatalf("10%% of 30 € must be 3 € spread 1/2, got %v (total %d)", shares, total)
	}
	if len(req.Order.UsedRewards) != 2 {
		t.Fatalf("both rewards must be used, got %+v", req.Order.UsedRewards)
	}
}

func TestApplyRewards_OrderRewardKeepsPromotion(t *testing.T) {
	products := []models.OrderProductPayload{promoUnit("8", 1000, 800, "promo-1"), unit("9", 800)}
	(&OrdersService{}).applyRewards(newPricingReq("IN"), products, []*models.DBReward{orderReward("5", "fixed_discount", 160)})
	p := products[0]
	if *p.DiscountedPrice != 720 || *p.RewardDiscount != 80 || *p.RewardID != "5" {
		t.Fatalf("promoted unit must lose its share on top of the promotion, got %+v", p)
	}
	if p.DiscountID == nil || *p.DiscountID != "promo-1" {
		t.Fatalf("the promotion must stay on the line, got %v", p.DiscountID)
	}
	if *products[1].DiscountedPrice != 720 {
		t.Fatalf("second unit = %d, want 720", *products[1].DiscountedPrice)
	}
}

func TestApplyRewards_OrderRewardNeverReducesPaidOptions(t *testing.T) {
	t.Run("formule à 0 € avec options payantes : aucune part", func(t *testing.T) {
		products := []models.OrderProductPayload{withOption(unit("formule", 0), 900), unit("cafe", 300)}
		(&OrdersService{}).applyRewards(newPricingReq("IN"), products, []*models.DBReward{orderReward("5", "fixed_discount", 300)})
		if products[0].RewardDiscount != nil || products[0].DiscountedPrice != nil {
			t.Fatalf("a 0 € base cannot absorb a share, got %+v", products[0])
		}
		if *products[1].DiscountedPrice != 0 || *products[1].RewardDiscount != 300 {
			t.Fatalf("the coffee must absorb the whole reduction, got %+v", products[1])
		}
	})
	t.Run("part plafonnée au prix de base, le reste va aux autres", func(t *testing.T) {
		// Poids 1000 / 1000 → 300 / 300, mais l'unité 1 ne vaut que 100 hors option.
		products := []models.OrderProductPayload{withOption(unit("a", 100), 900), unit("b", 1000)}
		(&OrdersService{}).applyRewards(newPricingReq("IN"), products, []*models.DBReward{orderReward("5", "fixed_discount", 600)})
		shares, total := sharesOf(products)
		if total != 600 || shares[0] != 100 || shares[1] != 500 {
			t.Fatalf("shares = %v (total %d), want [100 500]", shares, total)
		}
		if *products[0].DiscountedPrice != 0 || *products[1].DiscountedPrice != 500 {
			t.Fatalf("no negative price, options untouched; got %d / %d", *products[0].DiscountedPrice, *products[1].DiscountedPrice)
		}
	})
}

func TestApplyRewards_OrderRewardExactToTheCentAndStripeMatchesTTC(t *testing.T) {
	s := &OrdersService{}
	req := newPricingReq("TAKE_AWAY")
	units := []models.OrderProductPayload{
		withOption(taxedUnit("menu", 333, 10), 150),
		withOption(taxedUnit("menu", 333, 10), 150),
		withOption(taxedUnit("menu", 333, 10), 150),
		taxedUnit("biere", 450, 20),
	}
	s.applyRewards(req, units, []*models.DBReward{orderReward("5", "fixed_discount", 101)})
	if _, total := sharesOf(units); total != 101 {
		t.Fatalf("the reduction must be exact to the cent, got %d", total)
	}

	lines := s.groupProducts(units)
	s.computeTotals(req, lines)
	want := 3*(333+150) + 450 - 101
	if req.Order.TTC != want {
		t.Fatalf("TTC = %d, want %d", req.Order.TTC, want)
	}
	if got := stripeTotal(req.Order.Products); got != req.Order.TTC {
		t.Fatalf("Stripe Checkout lines = %d, TTC = %d: they must match", got, req.Order.TTC)
	}
	menus := 0
	for _, l := range req.Order.Products {
		if l.ProductID == "menu" {
			menus++
		}
	}
	if menus < 2 {
		t.Fatalf("identical units with different shares must stay on separate lines, got %+v", req.Order.Products)
	}
}

func TestApplyRewards_OrderRewardLimits(t *testing.T) {
	cart := func() []models.OrderProductPayload {
		return []models.OrderProductPayload{unit("a", 1000), unit("b", 2000)}
	}
	t.Run("plafond de réduction", func(t *testing.T) {
		rw := orderReward("5", "percent_discount", 50)
		rw.MaxDiscountValue = intPtr(500)
		products := cart()
		(&OrdersService{}).applyRewards(newPricingReq("IN"), products, []*models.DBReward{rw})
		if _, total := sharesOf(products); total != 500 {
			t.Fatalf("50%% capped at 5 € must give 500, got %d", total)
		}
	})
	t.Run("minimum de commande non atteint", func(t *testing.T) {
		rw := orderReward("5", "fixed_discount", 300)
		rw.MinOrderValue = 5000
		products := cart()
		req := newPricingReq("IN")
		(&OrdersService{}).applyRewards(req, products, []*models.DBReward{rw})
		if _, total := sharesOf(products); total != 0 || len(req.Order.UsedRewards) != 0 {
			t.Fatalf("below minimum: nothing applied, got %d / %+v", total, req.Order.UsedRewards)
		}
	})
	t.Run("une seule réduction par commande", func(t *testing.T) {
		a, b := orderReward("5", "fixed_discount", 300), orderReward("6", "percent_discount", 10)
		products := cart()
		req := newPricingReq("IN")
		summary := (&OrdersService{}).applyRewards(req, products, []*models.DBReward{a, b})
		if len(req.Order.UsedRewards) != 1 || req.Order.UsedRewards[0].RewardID != "5" {
			t.Fatalf("only the first reduction may apply, got %+v", req.Order.UsedRewards)
		}
		if len(summary) != 2 || summary[1].Applied {
			t.Fatalf("the second reduction stays available, got %+v", summary)
		}
	})
	t.Run("caisse : la réduction peut couvrir toute la commande", func(t *testing.T) {
		products := []models.OrderProductPayload{unit("a", 300)}
		req := newPricingReq("IN")
		(&OrdersService{}).applyRewards(req, products, []*models.DBReward{orderReward("5", "fixed_discount", 500)})
		if *products[0].DiscountedPrice != 0 {
			t.Fatalf("POS order may be fully covered, got %d", *products[0].DiscountedPrice)
		}
	})
	t.Run("ScanNOrder : la commande garde le minimum Stripe", func(t *testing.T) {
		products := []models.OrderProductPayload{unit("a", 300)}
		req := newPricingReq("TAKE_AWAY")
		req.IsSNO = true
		(&OrdersService{}).applyRewards(req, products, []*models.DBReward{orderReward("5", "fixed_discount", 500)})
		if *products[0].DiscountedPrice != onlinePaymentMinimum {
			t.Fatalf("SNO order must keep %d, got %d", onlinePaymentMinimum, *products[0].DiscountedPrice)
		}
	})
	t.Run("ScanNOrder : pas de produit offert qui laisserait moins que le minimum", func(t *testing.T) {
		products := []models.OrderProductPayload{unit("7", 600)}
		req := newPricingReq("TAKE_AWAY")
		req.IsSNO = true
		(&OrdersService{}).applyRewards(req, products, []*models.DBReward{freeProduct("1", "7")})
		if products[0].RewardID != nil {
			t.Fatalf("a free product leaving 0 € on SNO must not apply, got %+v", products[0])
		}
	})
}
