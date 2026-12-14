package tables

import (
	"sort"
	"time"
)

// Table : une table réservable (places > 0). WalkInOnly : réservée au
// passage, jamais choisie pour un placement automatique ou en ligne.
type Table struct {
	ID         string
	Seats      int
	WalkInOnly bool
}

// Combination : groupe actif de tables (table_combinations, enabled).
type Combination struct {
	ID       int64
	TableIDs []string
	Seats    int
}

// Busy : une occupation existante (réservation active ou commande ouverte).
// TableIDs vide : réservation sans table (« à placer »), placée d'abord.
type Busy struct {
	TableIDs []string
	Start    time.Time
	End      time.Time
	Party    int
	Ref      string // booking_id ou order_id, pour les journaux
}

// Request : réservation à placer sur [Start ; End[. Online : site public ou
// placement automatique, qui excluent les tables réservées au passage ; le
// personnel (Online = false) peut tout choisir.
type Request struct {
	Party  int
	Start  time.Time
	End    time.Time
	Online bool
}

// Placement : tables choisies (triées) ; CombinationID si c'est un groupe.
type Placement struct {
	TableIDs      []string
	CombinationID *int64
}

// freeHorizon : plage libre comptée de part et d'autre quand rien n'est
// réservé avant ou après (départage seulement).
const freeHorizon = 24 * time.Hour

// Place renvoie le placement choisi pour req, ou ok = false. Déterministe :
// même entrée, même sortie, quel que soit l'ordre des listes.
//
//  1. Tables occupées : celles des Busy qui chevauchent [Start ; End[.
//  2. Les Busy sans table qui chevauchent sont placés d'abord (du plus grand
//     groupe au plus petit) par la même règle ; sans place, ils sont ignorés
//     (déjà « à placer »).
//  3. La plus petite table libre qui suffit ; sinon le plus petit groupe dont
//     toutes les tables sont libres. À places égales : la plage libre autour
//     du créneau la plus courte (moins de trous dans le service), puis
//     l'identifiant le plus petit.
func Place(tables []Table, combos []Combination, busy []Busy, req Request) (Placement, bool) {
	if req.Party <= 0 || !req.End.After(req.Start) {
		return Placement{}, false
	}
	byID := make(map[string]Table, len(tables))
	for _, t := range tables {
		if t.Seats > 0 && t.ID != "" {
			if _, dup := byID[t.ID]; !dup {
				byID[t.ID] = t
			}
		}
	}
	taken := map[string]bool{}
	var unplaced []Busy
	for _, b := range busy {
		if !(b.Start.Before(req.End) && req.Start.Before(b.End)) {
			continue
		}
		if len(b.TableIDs) == 0 {
			if b.Party > 0 {
				unplaced = append(unplaced, b)
			}
			continue
		}
		for _, id := range b.TableIDs {
			taken[id] = true
		}
	}
	sort.SliceStable(unplaced, func(i, j int) bool {
		if unplaced[i].Party != unplaced[j].Party {
			return unplaced[i].Party > unplaced[j].Party
		}
		if !unplaced[i].Start.Equal(unplaced[j].Start) {
			return unplaced[i].Start.Before(unplaced[j].Start)
		}
		return lessID(unplaced[i].Ref, unplaced[j].Ref)
	})

	c := chooser{tables: byID, combos: sortedCombos(combos), taken: taken}
	for _, u := range unplaced {
		if p, ok := c.choose(Request{Party: u.Party, Start: req.Start, End: req.End, Online: req.Online}, nil); ok {
			for _, id := range p.TableIDs {
				taken[id] = true
			}
		}
	}
	windows := freeWindows(busy, req)
	return c.choose(req, windows)
}

type chooser struct {
	tables map[string]Table
	combos []Combination
	taken  map[string]bool
}

type window struct{ prevEnd, nextStart time.Time }

// freeWindows : pour chaque table, fin de l'occupation précédente et début
// de la suivante autour de req.
func freeWindows(busy []Busy, req Request) map[string]window {
	w := map[string]window{}
	for _, b := range busy {
		for _, id := range b.TableIDs {
			cur, ok := w[id]
			if !ok {
				cur = window{req.Start.Add(-freeHorizon), req.End.Add(freeHorizon)}
			}
			if !b.End.After(req.Start) && b.End.After(cur.prevEnd) {
				cur.prevEnd = b.End
			}
			if !b.Start.Before(req.End) && b.Start.Before(cur.nextStart) {
				cur.nextStart = b.Start
			}
			w[id] = cur
		}
	}
	return w
}

// span : plage libre commune aux tables ids.
func span(ids []string, windows map[string]window, req Request) time.Duration {
	prev, next := req.Start.Add(-freeHorizon), req.End.Add(freeHorizon)
	for _, id := range ids {
		if w, ok := windows[id]; ok {
			if w.prevEnd.After(prev) {
				prev = w.prevEnd
			}
			if w.nextStart.Before(next) {
				next = w.nextStart
			}
		}
	}
	return next.Sub(prev)
}

type candidate struct {
	ids   []string
	seats int
	span  time.Duration
	combo *int64
}

func (a candidate) better(b candidate) bool {
	if a.seats != b.seats {
		return a.seats < b.seats
	}
	if a.span != b.span {
		return a.span < b.span
	}
	if a.combo != nil && b.combo != nil && *a.combo != *b.combo {
		return *a.combo < *b.combo
	}
	return lessIDs(a.ids, b.ids)
}

func (c chooser) usable(t Table, req Request) bool {
	return !c.taken[t.ID] && !(req.Online && t.WalkInOnly)
}

func (c chooser) choose(req Request, windows map[string]window) (Placement, bool) {
	var best *candidate
	for _, t := range c.tables {
		if t.Seats < req.Party || !c.usable(t, req) {
			continue
		}
		cand := candidate{ids: []string{t.ID}, seats: t.Seats, span: span([]string{t.ID}, windows, req)}
		if best == nil || cand.better(*best) {
			best = &cand
		}
	}
	if best == nil {
		for i := range c.combos {
			combo := c.combos[i]
			if combo.Seats < req.Party || !c.comboUsable(combo, req) {
				continue
			}
			id := combo.ID
			cand := candidate{ids: combo.TableIDs, seats: combo.Seats, span: span(combo.TableIDs, windows, req), combo: &id}
			if best == nil || cand.better(*best) {
				best = &cand
			}
		}
	}
	if best == nil {
		return Placement{}, false
	}
	ids := append([]string(nil), best.ids...)
	sort.Slice(ids, func(i, j int) bool { return lessID(ids[i], ids[j]) })
	return Placement{TableIDs: ids, CombinationID: best.combo}, true
}

// comboUsable : 2 tables au moins, toutes connues, distinctes et libres.
func (c chooser) comboUsable(combo Combination, req Request) bool {
	if len(combo.TableIDs) < 2 {
		return false
	}
	seen := map[string]bool{}
	for _, id := range combo.TableIDs {
		t, ok := c.tables[id]
		if !ok || seen[id] || !c.usable(t, req) {
			return false
		}
		seen[id] = true
	}
	return true
}

// sortedCombos : groupes valides (places > 0), triés par identifiant, tables
// triées : l'ordre d'entrée ne change pas le résultat.
func sortedCombos(combos []Combination) []Combination {
	out := make([]Combination, 0, len(combos))
	for _, c := range combos {
		if c.Seats <= 0 {
			continue
		}
		ids := append([]string(nil), c.TableIDs...)
		sort.Slice(ids, func(i, j int) bool { return lessID(ids[i], ids[j]) })
		c.TableIDs = ids
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
