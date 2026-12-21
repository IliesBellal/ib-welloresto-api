package tables

import (
	"sort"
	"time"
)

// Table : une table réservable (places > 0). WalkInOnly : réservée au
// passage, jamais choisie pour un placement automatique ou en ligne.
// MinCovers : groupe minimum en ligne et au placement automatique (0 = aucun ;
// le personnel peut passer outre). Rank : place dans l'ordre de priorité
// (salle puis table, plus petit = d'abord), utilisé par FillPriority.
type Table struct {
	ID         string
	Seats      int
	WalkInOnly bool
	MinCovers  int
	Rank       int
	Floor      string // salle : une réservation déplacée y reste (Reorganize)
}

// FillMode : type de remplissage (docs/reservation-tables-v2.md §3).
type FillMode string

const (
	// FillBestFit (défaut) : le moins de places vides, puis le moins de
	// tables, puis ce qui laisse le plus de combinaisons libres, puis le moins
	// de trous dans le service.
	FillBestFit FillMode = "best_fit"
	// FillAvoidJoining : une table seule d'abord ; une combinaison seulement
	// si aucune table seule ne suffit.
	FillAvoidJoining FillMode = "avoid_joining"
	// FillPriority : la première table de l'ordre de priorité qui suffit ;
	// sinon la première combinaison (selon sa table la mieux classée).
	FillPriority FillMode = "priority"
)

// ParseFillMode : valeur connue, ou FillBestFit.
func ParseFillMode(v string) FillMode {
	switch FillMode(v) {
	case FillAvoidJoining, FillPriority:
		return FillMode(v)
	}
	return FillBestFit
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
	// Movable : réservation que Reorganize peut déplacer (placée
	// automatiquement, pas le jour même ; décidé par l'appelant). Closed :
	// ses tables fermées ce jour-là.
	Movable bool
	Closed  map[string]bool
}

// Request : réservation à placer sur [Start ; End[. Online : site public ou
// placement automatique, qui excluent les tables réservées au passage et
// respectent le minimum de couverts ; le personnel (Online = false) peut tout
// choisir. Closed : tables fermées à la réservation ce jour-là, jamais
// choisies (le personnel y place à la main). Fill : type de remplissage.
type Request struct {
	Party  int
	Start  time.Time
	End    time.Time
	Online bool
	Closed map[string]bool
	Fill   FillMode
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
//  3. Le choix dépend de req.Fill (FillMode) ; à égalité, la plage libre
//     autour du créneau la plus courte (moins de trous dans le service),
//     puis l'identifiant le plus petit.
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
		if p, ok := c.choose(Request{Party: u.Party, Start: req.Start, End: req.End, Online: req.Online, Closed: req.Closed, Fill: req.Fill}, nil); ok {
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
	ids        []string
	seats      int
	span       time.Duration
	combo      *int64
	freeCombos int // combinaisons encore libres si on prend ces tables (FillBestFit)
	rank       int // meilleure place dans l'ordre de priorité (FillPriority)
}

func (a candidate) single() bool { return a.combo == nil }

// better : a passe-t-il avant b pour le type de remplissage fill ?
func (a candidate) better(b candidate, fill FillMode) bool {
	switch fill {
	case FillAvoidJoining:
		if a.single() != b.single() {
			return a.single()
		}
	case FillPriority:
		if a.single() != b.single() {
			return a.single()
		}
		if a.rank != b.rank {
			return a.rank < b.rank
		}
	}
	if a.seats != b.seats {
		return a.seats < b.seats // moins de places vides
	}
	if len(a.ids) != len(b.ids) {
		return len(a.ids) < len(b.ids)
	}
	if fill == FillBestFit && a.freeCombos != b.freeCombos {
		return a.freeCombos > b.freeCombos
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
	if c.taken[t.ID] || req.Closed[t.ID] {
		return false
	}
	return !req.Online || (!t.WalkInOnly && req.Party >= t.MinCovers)
}

func (c chooser) choose(req Request, windows map[string]window) (Placement, bool) {
	var cands []candidate
	for _, t := range c.tables {
		if t.Seats < req.Party || !c.usable(t, req) {
			continue
		}
		cands = append(cands, candidate{ids: []string{t.ID}, seats: t.Seats, span: span([]string{t.ID}, windows, req), rank: t.Rank})
	}
	for i := range c.combos {
		combo := c.combos[i]
		if combo.Seats < req.Party || !c.comboUsable(combo, req) {
			continue
		}
		id := combo.ID
		cands = append(cands, candidate{ids: combo.TableIDs, seats: combo.Seats, span: span(combo.TableIDs, windows, req),
			combo: &id, rank: c.bestRank(combo.TableIDs)})
	}
	if len(cands) == 0 {
		return Placement{}, false
	}
	fill := ParseFillMode(string(req.Fill))
	if fill == FillBestFit {
		for i := range cands {
			cands[i].freeCombos = c.freeCombosWithout(cands[i].ids, req)
		}
	}
	best := cands[0]
	for _, cand := range cands[1:] {
		if cand.better(best, fill) {
			best = cand
		}
	}
	ids := append([]string(nil), best.ids...)
	sort.Slice(ids, func(i, j int) bool { return lessID(ids[i], ids[j]) })
	return Placement{TableIDs: ids, CombinationID: best.combo}, true
}

// bestRank : meilleure place des tables ids dans l'ordre de priorité.
func (c chooser) bestRank(ids []string) int {
	best := 0
	for i, id := range ids {
		if r := c.tables[id].Rank; i == 0 || r < best {
			best = r
		}
	}
	return best
}

// freeCombosWithout : combinaisons encore utilisables si les tables ids sont
// prises (départage de FillBestFit : garder de quoi accueillir un grand
// groupe plus tard).
func (c chooser) freeCombosWithout(ids []string, req Request) int {
	used := make(map[string]bool, len(ids))
	for _, id := range ids {
		used[id] = true
	}
	n := 0
	for _, combo := range c.combos {
		if !c.comboUsable(combo, req) {
			continue
		}
		free := true
		for _, id := range combo.TableIDs {
			if used[id] {
				free = false
				break
			}
		}
		if free {
			n++
		}
	}
	return n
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
