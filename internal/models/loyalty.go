package models

import (
	"strings"
	"time"
)

// Règles de fidélité partagées par le calcul du prix (orders), la création
// de commande (order_life_cycle) et l'émission des récompenses (customers).
// Décisions : docs/fidelite-parcours-et-cadeaux.md (D4, D6).

// RewardValidity est la durée de validité d'une récompense émise par un
// programme de fidélité (D6). Les récompenses émises avant cette règle n'ont
// pas de date de fin (expires_at NULL, D5).
const RewardValidity = 90 * 24 * time.Hour

// RewardExpiry renvoie la date de fin d'une récompense émise à now.
func RewardExpiry(now time.Time) time.Time {
	return now.UTC().Add(RewardValidity)
}

// FreeProductUnitStrategy choisit l'unité offerte par une récompense
// « produit offert » quand plusieurs unités du panier sont éligibles.
type FreeProductUnitStrategy string

const (
	// FreeProductUnitCheapest offre l'unité éligible la moins chère (D4),
	// comme les promotions.
	FreeProductUnitCheapest FreeProductUnitStrategy = "cheapest"
	// FreeProductUnitMostExpensive offre l'unité éligible la plus chère.
	// Prévue pour un futur réglage (par programme, récompense ou
	// établissement) : rien ne la sélectionne aujourd'hui.
	FreeProductUnitMostExpensive FreeProductUnitStrategy = "most_expensive"
)

// DefaultFreeProductUnitStrategy est la règle appliquée tant qu'aucun réglage
// ne la choisit (D4).
const DefaultFreeProductUnitStrategy = FreeProductUnitCheapest

// RewardAllowsOrderType dit si une récompense dont les types de commande
// autorisés sont rawOrderTypes (« IN TAKE_AWAY DELIVERY », séparés par des
// espaces ou des virgules) s'applique au type orderType. Vide = tous les
// types. Comparaison par mot entier : « IN » ne doit pas correspondre à un
// type qui le contiendrait.
func RewardAllowsOrderType(rawOrderTypes, orderType string) bool {
	allowed := strings.FieldsFunc(strings.ToUpper(rawOrderTypes), func(r rune) bool {
		return r == ' ' || r == ',' || r == ';'
	})
	if len(allowed) == 0 {
		return true
	}
	want := strings.ToUpper(strings.TrimSpace(orderType))
	for _, t := range allowed {
		if t == want {
			return true
		}
	}
	return false
}
