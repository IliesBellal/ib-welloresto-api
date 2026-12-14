package tables

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"
)

// TableGeom : une table du plan publié. X, Y : coin haut-gauche avant
// rotation ; Angle en degrés, autour du centre (conventions du back-office,
// src/lib/floorplan/types.ts).
type TableGeom struct {
	ID      string
	FloorID string
	Seats   int
	X, Y    float64
	W, H    float64
	Angle   float64
}

// ObstacleGeom : un obstacle du plan. X, Y : centre (différent des tables).
type ObstacleGeom struct {
	FloorID string
	Type    string
	X, Y    float64
	W, H    float64
	Angle   float64
}

// ComputedCombination : 2 ou 3 tables voisines d'une même salle.
type ComputedCombination struct {
	LocationIDs []string // triés
	FloorID     string
	Seats       int // somme des places
}

const (
	// MaxCombinations : combinaisons gardées, les plus petites d'abord.
	MaxCombinations = 200
	// MaxTablesPerFloor : au-delà, le plan n'est pas utilisé (§7).
	MaxTablesPerFloor = 300
	// maxNeighbors : voisines retenues par table pour les triplets (les plus
	// proches) ; borne le calcul même sur un plan où tout se touche.
	maxNeighbors = 12
)

// blocking : obstacles qui séparent deux tables. Les fenêtres ne bloquent
// pas ; un type inconnu non plus (ancien ou nouveau catalogue).
var blocking = map[string]bool{
	"wall": true, "bar": true, "stairs": true, "pillar": true,
	"cash_register": true, "door": true, "plant": true,
}

// Result : combinaisons calculées. TooManyTables : une salle dépasse
// MaxTablesPerFloor, la liste est vide et le plan ne sert pas au placement.
type Result struct {
	Combinations  []ComputedCombination
	TooManyTables bool
}

type geomTable struct {
	TableGeom
	q quad
}

// ComputeCombinations : toutes les paires de tables voisines et tous les
// triplets en chaîne (A–B et B–C voisines), au plus MaxCombinations, les plus
// petites en places d'abord. ctx est vérifié entre les salles (délai du
// recalcul, §4.2) : son erreur est renvoyée telle quelle.
func ComputeCombinations(ctx context.Context, tables []TableGeom, obstacles []ObstacleGeom) (Result, error) {
	floors := map[string][]geomTable{}
	ids := map[string]bool{}
	for _, t := range tables {
		if t.Seats <= 0 || t.W <= 0 || t.H <= 0 || !finite(t.X, t.Y, t.W, t.H, t.Angle) || ids[t.ID] {
			continue
		}
		ids[t.ID] = true
		q := rotatedRect(t.X+t.W/2, t.Y+t.H/2, t.W, t.H, t.Angle)
		floors[t.FloorID] = append(floors[t.FloorID], geomTable{TableGeom: t, q: q})
	}
	walls := map[string][]quad{}
	for _, o := range obstacles {
		if !blocking[o.Type] || o.W <= 0 || o.H <= 0 || !finite(o.X, o.Y, o.W, o.H, o.Angle) {
			continue
		}
		walls[o.FloorID] = append(walls[o.FloorID], rotatedRect(o.X, o.Y, o.W, o.H, o.Angle))
	}

	floorIDs := make([]string, 0, len(floors))
	for id, list := range floors {
		if len(list) > MaxTablesPerFloor {
			return Result{TooManyTables: true}, nil
		}
		floorIDs = append(floorIDs, id)
	}
	sort.Slice(floorIDs, func(i, j int) bool { return lessID(floorIDs[i], floorIDs[j]) })

	var all []ComputedCombination
	for _, floorID := range floorIDs {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		all = append(all, floorCombinations(floorID, floors[floorID], walls[floorID])...)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Seats != all[j].Seats {
			return all[i].Seats < all[j].Seats
		}
		return lessIDs(all[i].LocationIDs, all[j].LocationIDs)
	})
	if len(all) > MaxCombinations {
		all = all[:MaxCombinations]
	}
	return Result{Combinations: all}, nil
}

func floorCombinations(floorID string, list []geomTable, walls []quad) []ComputedCombination {
	sort.Slice(list, func(i, j int) bool { return lessID(list[i].ID, list[j].ID) })
	type near struct {
		idx  int
		dist float64
	}
	neighbors := make([][]near, len(list))
	for i := range list {
		for j := i + 1; j < len(list); j++ {
			d, ok := adjacent(list[i], list[j], walls)
			if !ok {
				continue
			}
			neighbors[i] = append(neighbors[i], near{j, d})
			neighbors[j] = append(neighbors[j], near{i, d})
		}
	}

	seen := map[string]bool{}
	var out []ComputedCombination
	add := func(idx ...int) {
		ids := make([]string, len(idx))
		seats := 0
		for k, i := range idx {
			ids[k] = list[i].ID
			seats += list[i].Seats
		}
		sort.Slice(ids, func(a, b int) bool { return lessID(ids[a], ids[b]) })
		key := strings.Join(ids, ",")
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, ComputedCombination{LocationIDs: ids, FloorID: floorID, Seats: seats})
	}

	for i := range list {
		ns := neighbors[i]
		for _, n := range ns {
			if n.idx > i {
				add(i, n.idx)
			}
		}
		// Triplets en chaîne autour de i (table du milieu), parmi ses voisines
		// les plus proches.
		sort.Slice(ns, func(a, b int) bool {
			if ns[a].dist != ns[b].dist {
				return ns[a].dist < ns[b].dist
			}
			return ns[a].idx < ns[b].idx
		})
		if len(ns) > maxNeighbors {
			ns = ns[:maxNeighbors]
		}
		for a := 0; a < len(ns); a++ {
			for b := a + 1; b < len(ns); b++ {
				add(ns[a].idx, i, ns[b].idx)
			}
		}
	}
	return out
}

// adjacent : écart entre les deux tables au plus la moitié du plus petit côté
// de la plus petite (règle relative : le plan n'est pas à l'échelle), et
// aucun obstacle bloquant sur le segment entre leurs centres.
func adjacent(a, b geomTable, walls []quad) (float64, bool) {
	small := a
	if b.W*b.H < a.W*a.H {
		small = b
	}
	limit := math.Min(small.W, small.H) / 2
	d := gap(a.q, b.q)
	if math.IsNaN(d) || d > limit {
		return 0, false
	}
	ca, cb := a.q.center(), b.q.center()
	for _, w := range walls {
		if segmentCrosses(ca, cb, w) {
			return 0, false
		}
	}
	return d, true
}

// lessID : ordre des identifiants, numérique quand les deux sont des nombres
// (identifiants de la base), sinon alphabétique.
func lessID(a, b string) bool {
	na, ea := strconv.ParseInt(a, 10, 64)
	nb, eb := strconv.ParseInt(b, 10, 64)
	if ea == nil && eb == nil {
		return na < nb
	}
	if (ea == nil) != (eb == nil) {
		return ea == nil
	}
	return a < b
}

func lessIDs(a, b []string) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return lessID(a[i], b[i])
		}
	}
	return len(a) < len(b)
}
