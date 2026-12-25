package tables

import (
	"sort"
	"time"
)

// Placement d'un service entier (docs/reservation-backoffice.md §3) : le
// bouton « Placement automatique » du plan de table.

// ServiceItem : réservation à placer. Closed : tables fermées ce jour-là.
type ServiceItem struct {
	Ref    string
	Party  int
	Start  time.Time
	End    time.Time
	Closed map[string]bool
}

// ServicePlan : placements par réservation, réservations déplacées (tables
// d'avant) et réservations restées sans table.
type ServicePlan struct {
	Placed   map[string]Placement
	Moved    map[string][]string
	Unplaced []string
}

// PlanService place items sur les tables libres, du plus grand groupe au plus
// petit : les grands groupes ont le moins de solutions. Les occupations de busy
// ne bougent pas, sauf avec reorganize : pour chaque réservation restée sans
// table, le moins possible de réservations Busy.Movable sont déplacées
// (Reorganize). Personne ne perd sa table. Déterministe.
func PlanService(tables []Table, combos []Combination, busy []Busy, items []ServiceItem, fill FillMode, reorganize bool, lim ReorgLimits) ServicePlan {
	plan := ServicePlan{Placed: map[string]Placement{}, Moved: map[string][]string{}}
	// Les réservations sans table de busy n'occupent rien : celles à placer
	// sont dans items, les autres ne sont pas du service.
	current := make([]Busy, 0, len(busy)+len(items))
	original := map[string][]string{}
	for _, b := range busy {
		if len(b.TableIDs) > 0 {
			current = append(current, b)
			original[b.Ref] = b.TableIDs
		}
	}
	sorted := append([]ServiceItem(nil), items...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Party != sorted[j].Party {
			return sorted[i].Party > sorted[j].Party
		}
		if !sorted[i].Start.Equal(sorted[j].Start) {
			return sorted[i].Start.Before(sorted[j].Start)
		}
		return lessID(sorted[i].Ref, sorted[j].Ref)
	})
	place := func(it ServiceItem, p Placement) {
		plan.Placed[it.Ref] = p
		current = append(current, Busy{TableIDs: p.TableIDs, Start: it.Start, End: it.End, Party: it.Party,
			Ref: it.Ref, Closed: it.Closed, Movable: true})
	}
	request := func(it ServiceItem) Request {
		return Request{Party: it.Party, Start: it.Start, End: it.End, Online: true, Closed: it.Closed, Fill: fill}
	}

	var left []ServiceItem
	for _, it := range sorted {
		if p, ok := Place(tables, combos, current, request(it)); ok {
			place(it, p)
			continue
		}
		left = append(left, it)
	}
	for _, it := range left {
		if reorganize {
			if sub, ok := Reorganize(tables, combos, current, request(it), lim); ok {
				for _, m := range sub.Moves {
					for i := range current {
						if current[i].Ref == m.Ref {
							current[i].TableIDs = m.To
						}
					}
					if _, isNew := plan.Placed[m.Ref]; isNew {
						plan.Placed[m.Ref] = Placement{TableIDs: m.To, CombinationID: m.CombinationID}
						continue
					}
					plan.Placed[m.Ref] = Placement{TableIDs: m.To, CombinationID: m.CombinationID}
					plan.Moved[m.Ref] = original[m.Ref]
				}
				place(it, sub.Placement)
				continue
			}
		}
		plan.Unplaced = append(plan.Unplaced, it.Ref)
	}
	// Déplacée puis revenue à ses tables : rien à écrire.
	for ref, from := range plan.Moved {
		if sameIDSet(from, plan.Placed[ref].TableIDs) {
			delete(plan.Moved, ref)
			delete(plan.Placed, ref)
		}
	}
	return plan
}

func sameIDSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]bool{}
	for _, id := range a {
		seen[id] = true
	}
	for _, id := range b {
		if !seen[id] {
			return false
		}
	}
	return true
}
