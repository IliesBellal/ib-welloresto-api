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

// Parcours de récompenses (programme de type « journey »,
// docs/fidelite-parcours-et-cadeaux.md §10) : des étapes ordonnées, chacune
// atteinte après ordersRequired[k] commandes de plus que la précédente. La
// progression du client (customer_loyalty_progress.current_value) compte ses
// commandes. En boucle, le parcours recommence après la dernière étape ;
// sinon il s'arrête.

// JourneyMaxIterations borne le parcours des paliers (avancement manuel
// démesuré).
const JourneyMaxIterations = 10000

func journeyCumulative(ordersRequired []int) ([]int, int) {
	cum := make([]int, len(ordersRequired))
	total := 0
	for i, n := range ordersRequired {
		if n < 1 {
			n = 1
		}
		total += n
		cum[i] = total
	}
	return cum, total
}

// JourneyStepsReached renvoie, dans l'ordre, les étapes (indice à partir de 0)
// atteintes quand la progression passe de oldValue à newValue.
func JourneyStepsReached(ordersRequired []int, loop bool, oldValue, newValue int) []int {
	cum, total := journeyCumulative(ordersRequired)
	if total == 0 || newValue <= oldValue {
		return nil
	}
	if oldValue < 0 {
		oldValue = 0
	}
	var out []int
	for v, n := oldValue+1, 0; v <= newValue && n < JourneyMaxIterations; v, n = v+1, n+1 {
		if !loop && v > total {
			break
		}
		r := ((v - 1) % total) + 1
		for k, c := range cum {
			if c == r {
				out = append(out, k)
				break
			}
		}
	}
	return out
}

// JourneyNextStep renvoie l'étape (indice à partir de 0) que vise le client
// dont la progression vaut value, et le nombre de commandes qu'il lui reste
// pour l'atteindre (1 = sa prochaine commande). ok vaut false quand un
// parcours sans boucle est terminé.
func JourneyNextStep(ordersRequired []int, loop bool, value int) (step, remaining int, ok bool) {
	cum, total := journeyCumulative(ordersRequired)
	if total == 0 {
		return 0, 0, false
	}
	if value < 0 {
		value = 0
	}
	if !loop && value >= total {
		return 0, 0, false
	}
	r := value % total
	for k, c := range cum {
		if c > r {
			return k, c - r, true
		}
	}
	return 0, 0, false
}
