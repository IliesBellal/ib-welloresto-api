package tables

import (
	"sort"
	"time"
)

// Réorganisation (docs/reservation-tables-v2.md §4) : quand Place ne trouve
// rien, déplacer d'autres réservations pour libérer des tables. Garde-fous
// (ceux de l'appelant : Busy.Movable) et règles du moteur :
//   - seules les Busy.Movable bougent, chacune au plus une fois ;
//   - une réservation déplacée reste dans sa salle, sur des tables libres
//     pendant toute sa durée, ni fermées ce jour-là, ni réservées au
//     passage, ni sous leur minimum de couverts ;
//   - le moins de déplacements possible (recherche par profondeur
//     croissante), sans plafond autre que le budget de calcul ;
//   - budget épuisé : ok = false (comportement d'avant : « à placer » ou
//     créneau non proposé).

// Move : une réservation déplacée.
type Move struct {
	Ref           string
	From          []string
	To            []string
	CombinationID *int64
}

// Plan : placement de la demande et déplacements qui le permettent.
type Plan struct {
	Placement Placement
	Moves     []Move
}

// ReorgLimits : budget de la recherche. Zéro : valeurs par défaut.
type ReorgLimits struct {
	Deadline time.Time
	MaxNodes int
}

// DefaultReorgNodes : essais de placement au plus pour une demande.
const DefaultReorgNodes = 50000

type reorgItem struct {
	busy  Busy
	pos   []string // tables actuelles (vide : en cours de déplacement)
	moved bool
	combo *int64
	floor map[string]bool // salles d'origine
}

type reorg struct {
	tables  map[string]Table
	combos  []Combination
	items   []*reorgItem // la demande est le dernier
	fill    FillMode
	lim     ReorgLimits
	nodes   int
	aborted bool
}

// Reorganize cherche le placement de req qui déplace le moins de
// réservations. Déterministe. ok = false : rien trouvé dans le budget.
func Reorganize(tables []Table, combos []Combination, busy []Busy, req Request, lim ReorgLimits) (Plan, bool) {
	if req.Party <= 0 || !req.End.After(req.Start) {
		return Plan{}, false
	}
	if lim.MaxNodes <= 0 {
		lim.MaxNodes = DefaultReorgNodes
	}
	r := &reorg{tables: map[string]Table{}, combos: sortedCombos(combos), fill: req.Fill, lim: lim}
	for _, t := range tables {
		if t.Seats > 0 && t.ID != "" {
			if _, dup := r.tables[t.ID]; !dup {
				r.tables[t.ID] = t
			}
		}
	}
	sorted := make([]Busy, 0, len(busy))
	movable := 0
	for _, b := range busy {
		if len(b.TableIDs) == 0 {
			continue // « à placer » : déjà signalée, n'occupe rien
		}
		sorted = append(sorted, b)
		if b.Movable {
			movable++
		}
	}
	if movable == 0 {
		return Plan{}, false
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		if !sorted[i].Start.Equal(sorted[j].Start) {
			return sorted[i].Start.Before(sorted[j].Start)
		}
		return lessID(sorted[i].Ref, sorted[j].Ref)
	})
	for _, b := range sorted {
		it := &reorgItem{busy: b, pos: append([]string(nil), b.TableIDs...), floor: map[string]bool{}}
		sort.Slice(it.pos, func(i, j int) bool { return lessID(it.pos[i], it.pos[j]) })
		for _, id := range b.TableIDs {
			if t, ok := r.tables[id]; ok {
				it.floor[t.Floor] = true
			}
		}
		r.items = append(r.items, it)
	}
	self := &reorgItem{busy: Busy{Start: req.Start, End: req.End, Party: req.Party, Closed: req.Closed}}
	r.items = append(r.items, self)
	selfIdx := len(r.items) - 1

	for k := 1; k <= movable && !r.aborted; k++ {
		if r.solve([]int{selfIdx}, k, req.Online) {
			plan := Plan{Placement: Placement{TableIDs: self.pos, CombinationID: self.combo}}
			for _, it := range r.items[:selfIdx] {
				if it.moved {
					from := append([]string(nil), it.busy.TableIDs...)
					sort.Slice(from, func(i, j int) bool { return lessID(from[i], from[j]) })
					plan.Moves = append(plan.Moves, Move{Ref: it.busy.Ref, From: from, To: it.pos, CombinationID: it.combo})
				}
			}
			return plan, true
		}
	}
	return Plan{}, false
}

// solve place pending[0], puis les réservations qu'il déplace, avec au plus
// left nouveaux déplacements.
func (r *reorg) solve(pending []int, left int, online bool) bool {
	if len(pending) == 0 {
		return true
	}
	x := pending[0]
	it := r.items[x]
	isSelf := x == len(r.items)-1
	for _, c := range r.candidates(it, isSelf, online) {
		r.nodes++
		if r.nodes > r.lim.MaxNodes || (r.nodes%256 == 0 && !r.lim.Deadline.IsZero() && time.Now().After(r.lim.Deadline)) {
			r.aborted = true
			return false
		}
		conf, ok := r.conflicts(x, c.ids)
		if !ok || len(conf) > left {
			continue
		}
		it.pos, it.combo = c.ids, c.combo
		saved := make([][]string, len(conf))
		for i, ci := range conf {
			saved[i] = r.items[ci].pos
			r.items[ci].pos, r.items[ci].moved = nil, true
		}
		next := append(append([]int(nil), pending[1:]...), conf...)
		if r.solve(next, left-len(conf), online) {
			return true
		}
		for i, ci := range conf {
			r.items[ci].pos, r.items[ci].moved, r.items[ci].combo = saved[i], false, nil
		}
		it.pos, it.combo = nil, nil
		if r.aborted {
			return false
		}
	}
	return false
}

// conflicts : réservations placées qui gênent ids pendant la durée de x ;
// ok = false si l'une d'elles ne peut pas bouger.
func (r *reorg) conflicts(x int, ids []string) ([]int, bool) {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	a := r.items[x].busy
	var out []int
	for i, it := range r.items {
		if i == x || len(it.pos) == 0 || !(it.busy.Start.Before(a.End) && a.Start.Before(it.busy.End)) {
			continue
		}
		hit := false
		for _, id := range it.pos {
			if want[id] {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		// La demande et les réservations déjà déplacées ne rebougent pas.
		if !it.busy.Movable || it.moved || i == len(r.items)-1 {
			return nil, false
		}
		out = append(out, i)
	}
	return out, true
}

// candidates : tables et combinaisons possibles pour it, triées (type de
// remplissage pour la demande, le moins de places vides pour une
// réservation déplacée).
func (r *reorg) candidates(it *reorgItem, isSelf, online bool) []candidate {
	party := it.busy.Party
	ok := func(t Table) bool {
		if it.busy.Closed[t.ID] {
			return false
		}
		if !isSelf && len(it.floor) > 0 && !it.floor[t.Floor] {
			return false
		}
		strict := online || !isSelf // une réservation déplacée suit les règles en ligne
		return !strict || (!t.WalkInOnly && party >= t.MinCovers)
	}
	var out []candidate
	ids := make([]string, 0, len(r.tables))
	for id := range r.tables {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return lessID(ids[i], ids[j]) })
	for _, id := range ids {
		t := r.tables[id]
		if t.Seats >= party && ok(t) {
			out = append(out, candidate{ids: []string{id}, seats: t.Seats, rank: t.Rank})
		}
	}
	for i := range r.combos {
		combo := r.combos[i]
		if combo.Seats < party {
			continue
		}
		good := true
		best := -1
		for _, id := range combo.TableIDs {
			t, exists := r.tables[id]
			if !exists || !ok(t) {
				good = false
				break
			}
			if best < 0 || t.Rank < best {
				best = t.Rank
			}
		}
		if good {
			cid := combo.ID
			out = append(out, candidate{ids: combo.TableIDs, seats: combo.Seats, combo: &cid, rank: best})
		}
	}
	fill := FillBestFit
	if isSelf {
		fill = r.fill
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].better(out[j], fill) })
	return out
}
