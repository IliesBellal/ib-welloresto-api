package main

import "sort"

// maxBrandIDLen : longueur de customer.customer_brand_id (varchar(50)).
const maxBrandIDLen = 50

// link : une observation « cette fiche client est celle du convive X d'Uber », lue dans
// le journal d'appels à travers une commande (orders.customer_id).
type link struct {
	customerID int64
	eaterID    string
}

// plan : ce que le rattrapage écrit, fiche par fiche.
type plan struct {
	// assign : fiche -> eater.id à écrire.
	assign map[int64]string
	// ambiguous : fiches dont les commandes portent plusieurs eater.id différents. On
	// n'écrit rien : on ne sait pas lequel est le bon (avant la correction, une fiche
	// ne devrait jamais en avoir plus d'un — une fiche par commande).
	ambiguous map[int64][]string
	// tooLong : fiches dont l'identifiant ne tient pas dans la colonne.
	tooLong map[int64]string
}

// buildPlan décide, pour chaque fiche, l'identifiant à écrire. Pure : aucune lecture
// ni écriture, donc testable sans base.
func buildPlan(links []link) plan {
	p := plan{
		assign:    map[int64]string{},
		ambiguous: map[int64][]string{},
		tooLong:   map[int64]string{},
	}

	seen := map[int64]map[string]struct{}{}
	for _, l := range links {
		if l.customerID == 0 || l.eaterID == "" {
			continue
		}
		if seen[l.customerID] == nil {
			seen[l.customerID] = map[string]struct{}{}
		}
		seen[l.customerID][l.eaterID] = struct{}{}
	}

	for customerID, ids := range seen {
		list := make([]string, 0, len(ids))
		for id := range ids {
			list = append(list, id)
		}
		sort.Strings(list)

		switch {
		case len(list) > 1:
			p.ambiguous[customerID] = list
		case len(list[0]) > maxBrandIDLen:
			p.tooLong[customerID] = list[0]
		default:
			p.assign[customerID] = list[0]
		}
	}
	return p
}
