package orders

import (
	"sort"
	"strconv"
	"strings"

	"welloresto-api/internal/helpers"
	"welloresto-api/internal/models"
)

// Règles des récompenses de fidélité au calcul du prix.
// Référence : docs/fidelite-parcours-et-cadeaux.md §4 (décisions D3, D4, D7).

// onlinePaymentMinimum : montant minimal (centimes) qu'une commande ScanNOrder
// doit garder après ses récompenses. Elle est payée par Stripe Checkout, dont
// le montant minimal de paiement en euros est 0,50 €. Une commande à 0 €
// passerait par le parcours « sans paiement » de Stripe, que le webhook de
// ScanNOrder ne gère pas.
const onlinePaymentMinimum = 50

// isOrderLevelReward dit si une récompense est une réduction sur le total
// (montant ou pourcentage), par opposition au produit offert.
func isOrderLevelReward(rewardType string) bool {
	switch rewardType {
	case "fixed_discount", "percent_discount", "percentage_discount":
		return true
	}
	return false
}

// rewardCanApply dit si applyRewards sait appliquer une récompense de ce type.
func rewardCanApply(rewardType string) bool {
	return rewardType == "free_product" || isOrderLevelReward(rewardType)
}

// unitAmount : ce que coûte une unité du panier (centimes) — prix après
// promotion, suppléments et options payantes, comme computeTotals l'additionne
// (tout au taux de TVA de la ligne).
func unitAmount(p models.OrderProductPayload) int {
	amount := effectiveUnitPrice(p)
	for _, e := range p.Extra {
		amount += e.Price
	}
	if p.Config != nil {
		for _, a := range p.Config.Attributes {
			for _, o := range a.Options {
				if o.Selected {
					amount += o.ExtraPrice
				}
			}
		}
	}
	return amount
}

// cartAmount : montant des unités du panier (une unité par ligne, découpées
// par buildSelectedProducts), hors frais de livraison.
func cartAmount(products []models.OrderProductPayload) int {
	total := 0
	for _, p := range products {
		qty := p.Quantity
		if qty <= 0 {
			qty = 1
		}
		total += unitAmount(p) * qty
	}
	return total
}

// allocateOrderReward répartit une réduction en montant ou en pourcentage
// (centimes) sur les unités du panier, au prorata de ce que coûte chaque
// unité (unitAmount) : chaque taux de TVA en reçoit sa part, comme les
// remises de caisse (fiscal.BuildTaxDetails, CGI art. 267) et les promotions
// des plateformes (marketplacepromo). Aucun taux n'est privilégié.
//
// La part d'une unité est plafonnée à son prix après promotion : les
// suppléments et options payantes ne sont jamais réduits, et aucun prix ne
// devient négatif. Ce qu'une unité plafonnée ne peut pas absorber est
// réparti, au même prorata, sur les autres. Au centime près par la méthode du
// plus grand reste (helpers.AllocateLargestRemainder) : la somme des parts
// vaut le montant, sauf si les unités ne peuvent pas l'absorber (la somme est
// alors leur capacité).
func allocateOrderReward(products []models.OrderProductPayload, amount int) []int {
	shares := make([]int, len(products))
	if amount <= 0 {
		return shares
	}
	active := make([]int, 0, len(products))
	for i, p := range products {
		if p.RewardID == nil && effectiveUnitPrice(p) > 0 && unitAmount(p) > 0 {
			active = append(active, i)
		}
	}
	remaining := int64(amount)
	for remaining > 0 && len(active) > 0 {
		weights := make([]int64, len(active))
		for k, i := range active {
			weights[k] = int64(unitAmount(products[i]))
		}
		alloc := helpers.AllocateLargestRemainder(remaining, weights)
		if alloc == nil {
			break
		}
		overflow := false
		for k, i := range active {
			if alloc[k] > int64(effectiveUnitPrice(products[i])) {
				overflow = true
				break
			}
		}
		if !overflow {
			for k, i := range active {
				shares[i] = int(alloc[k])
			}
			return shares
		}
		// Les unités dont la part dépasse le prix reçoivent leur prix entier ;
		// le reste est réparti à nouveau sur les autres.
		next := active[:0:0]
		for k, i := range active {
			if capacity := int64(effectiveUnitPrice(products[i])); alloc[k] >= capacity {
				shares[i] = int(capacity)
				remaining -= capacity
			} else {
				next = append(next, i)
			}
		}
		active = next
	}
	return shares
}

// markOrderRewardShare retire share du prix de l'unité et l'attribue à la
// récompense. Une promotion de l'unité reste dans DiscountID ; pendant la
// transition (models.RewardLineInDiscountID), une unité sans promotion répète
// aussi la récompense dans discount_id pour les caisses qui ne lisent pas
// reward_id.
func markOrderRewardShare(p *models.OrderProductPayload, rewardID string, share int) {
	price := effectiveUnitPrice(*p) - share
	p.DiscountedPrice = &price
	s := share
	p.RewardDiscount = &s
	rid := rewardID
	p.RewardID = &rid
	if models.RewardLineInDiscountID && p.DiscountID == nil {
		did := rewardID
		p.DiscountID = &did
	}
}

// sortRewardsByPriority range les récompenses dans l'ordre où applyRewards
// les essaie :
//  1. celles déjà consommées par la commande en cours de modification (la
//     ligne offerte le reste) ;
//  2. celle qui expire le plus tôt, les récompenses sans date de fin en
//     dernier ;
//  3. la plus ancienne ;
//  4. l'identifiant, pour un résultat stable.
func sortRewardsByPriority(rewards []*models.DBReward) {
	sort.SliceStable(rewards, func(i, j int) bool {
		a, b := rewards[i], rewards[j]
		if a.AppliedToOrder != b.AppliedToOrder {
			return a.AppliedToOrder
		}
		switch {
		case a.ExpiresAt != nil && b.ExpiresAt == nil:
			return true
		case a.ExpiresAt == nil && b.ExpiresAt != nil:
			return false
		case a.ExpiresAt != nil && b.ExpiresAt != nil && !a.ExpiresAt.Equal(*b.ExpiresAt):
			return a.ExpiresAt.Before(*b.ExpiresAt)
		}
		ac, bc := "", ""
		if a.CreationDate != nil {
			ac = *a.CreationDate
		}
		if b.CreationDate != nil {
			bc = *b.CreationDate
		}
		if ac != bc {
			return ac < bc
		}
		return idLess(a.RewardID, b.RewardID)
	})
}

// idLess compare deux identifiants : numériquement s'ils sont tous deux des
// entiers, sinon comme des chaînes.
func idLess(a, b string) bool {
	ai, aErr := strconv.ParseInt(strings.TrimSpace(a), 10, 64)
	bi, bErr := strconv.ParseInt(strings.TrimSpace(b), 10, 64)
	if aErr == nil && bErr == nil {
		return ai < bi
	}
	return a < b
}

// effectiveUnitPrice : prix de base de l'unité après promotion, hors
// suppléments et options (qui restent payants sur une unité offerte).
func effectiveUnitPrice(p models.OrderProductPayload) int {
	if p.DiscountedPrice != nil {
		return *p.DiscountedPrice
	}
	return p.Price
}

// pickFreeProductUnit choisit l'unité offerte par une récompense « produit
// offert » parmi les unités du panier (une unité par ligne, découpées par
// buildSelectedProducts). Renvoie -1 si aucune n'est éligible.
//
// Éligible : produit de la récompense, pas déjà offert par une autre
// récompense. Les unités sans promotion passent d'abord ; s'il n'y en a pas,
// une unité en promotion est choisie et la récompense y remplace la
// promotion. Dans chaque groupe, la stratégie choisit d'après le prix après
// promotion ; à prix égal, l'identifiant du produit puis la position
// départagent : le choix ne dépend pas de l'ordre des produits, à contenu
// égal.
func pickFreeProductUnit(products []models.OrderProductPayload, productIDs []string, strategy models.FreeProductUnitStrategy) int {
	if len(productIDs) == 0 {
		return -1
	}
	eligible := make(map[string]bool, len(productIDs))
	for _, id := range productIDs {
		eligible[strings.TrimSpace(id)] = true
	}

	better := func(i, j int) bool { // l'unité i est-elle préférable à j ?
		pi, pj := effectiveUnitPrice(products[i]), effectiveUnitPrice(products[j])
		if pi != pj {
			if strategy == models.FreeProductUnitMostExpensive {
				return pi > pj
			}
			return pi < pj
		}
		if products[i].ProductID != products[j].ProductID {
			return idLess(products[i].ProductID, products[j].ProductID)
		}
		return i < j
	}

	for _, inPromotion := range []bool{false, true} {
		best := -1
		for i := range products {
			p := &products[i]
			if p.RewardID != nil || !eligible[strings.TrimSpace(p.ProductID)] {
				continue
			}
			if (p.DiscountedPrice != nil) != inPromotion {
				continue
			}
			if best < 0 || better(i, best) {
				best = i
			}
		}
		if best >= 0 {
			return best
		}
	}
	return -1
}

// markFreeProductUnit offre l'unité : prix 0, identifiant de récompense sur
// la ligne. Une promotion éventuelle est remplacée (une ligne porte une
// récompense ou une remise, jamais les deux). Pendant la transition
// (models.RewardLineInDiscountID), discount_id répète l'identifiant de la
// récompense pour les caisses qui ne lisent pas reward_id, avec son propre
// pointeur.
func markFreeProductUnit(p *models.OrderProductPayload, rewardID string) {
	zero := 0
	p.DiscountedPrice = &zero
	rid := rewardID
	p.RewardID = &rid
	if models.RewardLineInDiscountID {
		did := rewardID
		p.DiscountID = &did
	} else {
		p.DiscountID = nil
	}
}

// customerRewardsSummary décrit pour la réponse du calcul de prix les
// récompenses du client, appliquées ou non.
func customerRewardsSummary(rewards []*models.DBReward, applied map[string]bool) []models.PricingCustomerReward {
	out := make([]models.PricingCustomerReward, 0, len(rewards))
	for _, rw := range rewards {
		if rw == nil || !rewardCanApply(rw.RewardType) {
			continue
		}
		item := models.PricingCustomerReward{
			RewardID:   rw.RewardID,
			RewardType: rw.RewardType,
			ExpiresAt:  rw.ExpiresAt,
			Applied:    applied[rw.RewardID],
		}
		if rw.RewardType == "free_product" {
			item.ProductIDs = append([]string{}, rw.ProductIDs...)
		} else {
			item.RewardValue = rw.RewardValue
		}
		out = append(out, item)
	}
	return out
}

// loyaltyOutlookStep : étape d'un parcours, pour l'annonce.
type loyaltyOutlookStep struct {
	Label          string
	OrdersRequired int
	RewardType     string
	RewardValue    int
	ValidityDays   int
	ProductIDs     []string
}

// loyaltyOutlook : programme de l'établissement et progression du client,
// pour l'annonce « la prochaine fois » (OrdersRepository.GetLoyaltyOutlook).
type loyaltyOutlook struct {
	ID          string
	Name        string
	Type        string // orders_count, total_spent, products_count, journey
	TargetValue int
	OrderTypes  string
	RewardType  string
	RewardValue int
	ProductIDs  []string
	Loop        bool
	Current     int
	Steps       []loyaltyOutlookStep
}

// computeNextRewards calcule, pour chaque programme qui compte cette commande,
// ce qu'elle fera gagner une fois clôturée, ou ce qu'il restera ensuite avant
// la prochaine récompense. Même incrément que
// CustomersRepository.UpdateLoyaltyFromOrder : 1 par commande (orders_count,
// journey), le montant payé (total_spent). products_count n'est pas annoncé.
func computeNextRewards(programs []loyaltyOutlook, orderType string, ttc int) []models.NextReward {
	defaultValidity := int(models.RewardValidity.Hours() / 24)
	out := []models.NextReward{}
	for _, p := range programs {
		if !models.RewardAllowsOrderType(p.OrderTypes, orderType) {
			continue
		}
		old := p.Current
		switch p.Type {
		case "journey":
			if len(p.Steps) == 0 {
				continue
			}
			required := make([]int, len(p.Steps))
			for i, st := range p.Steps {
				required[i] = st.OrdersRequired
			}
			nr := models.NextReward{ProgramID: p.ID, ProgramName: p.Name, RemainingUnit: "orders", Steps: len(p.Steps)}
			var step int
			if reached := models.JourneyStepsReached(required, p.Loop, old, old+1); len(reached) > 0 {
				step = reached[len(reached)-1]
				nr.Earned = true
			} else {
				next, remaining, ok := models.JourneyNextStep(required, p.Loop, old+1)
				if !ok {
					continue // parcours terminé
				}
				step, nr.Remaining = next, remaining
			}
			st := p.Steps[step]
			nr.Step = step + 1
			nr.Label = st.Label
			if nr.Label == "" {
				nr.Label = p.Name
			}
			nr.RewardType = st.RewardType
			if st.RewardType != "free_product" {
				v := st.RewardValue
				nr.RewardValue = &v
			}
			nr.ProductIDs = st.ProductIDs
			nr.ValidityDays = st.ValidityDays
			out = append(out, nr)

		case "orders_count", "total_spent":
			if p.TargetValue <= 0 {
				continue
			}
			inc, unit := 1, "orders"
			if p.Type == "total_spent" {
				inc, unit = ttc, "cents"
			}
			if inc <= 0 {
				continue
			}
			nv := old + inc
			nr := models.NextReward{
				ProgramID: p.ID, ProgramName: p.Name, Label: p.Name, RemainingUnit: unit,
				RewardType: p.RewardType, ProductIDs: p.ProductIDs, ValidityDays: defaultValidity,
			}
			if p.RewardType != "free_product" {
				v := p.RewardValue
				nr.RewardValue = &v
			}
			if nv/p.TargetValue > old/p.TargetValue {
				nr.Earned = true
			} else {
				nr.Remaining = p.TargetValue - nv%p.TargetValue
			}
			out = append(out, nr)
		}
	}
	return out
}
