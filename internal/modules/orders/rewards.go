package orders

import (
	"sort"
	"strconv"
	"strings"

	"welloresto-api/internal/models"
)

// Règles des récompenses de fidélité au calcul du prix.
// Référence : docs/fidelite-parcours-et-cadeaux.md §4 (décisions D3, D4, D7).

// orderLevelRewardsEnabled : les réductions en montant ou en pourcentage
// (fixed_discount, percent_discount) sont suspendues. Elles passent par un
// paiement REWARD ajouté à la commande, que ScanNOrder supprime avant
// l'encaissement (le client payait le plein tarif et perdait sa récompense)
// et que la caisse n'envoie pas. Tant que la remise n'est pas répartie sur
// les lignes (C7), elles ne sont ni appliquées ni consommées : le client les
// garde. Repasser à true avec ce chantier.
const orderLevelRewardsEnabled = false

// isOrderLevelReward dit si une récompense est une réduction sur le total
// (montant ou pourcentage), par opposition au produit offert.
func isOrderLevelReward(rewardType string) bool {
	switch rewardType {
	case "fixed_discount", "percent_discount", "percentage_discount":
		return true
	}
	return false
}

// rewardCanApply dit si une récompense de ce type peut être appliquée
// aujourd'hui par applyRewards.
func rewardCanApply(rewardType string) bool {
	if rewardType == "free_product" {
		return true
	}
	return orderLevelRewardsEnabled && isOrderLevelReward(rewardType)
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
// récompenses du client qui peuvent s'appliquer aujourd'hui, appliquées ou
// non (les réductions suspendues n'y figurent pas).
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
