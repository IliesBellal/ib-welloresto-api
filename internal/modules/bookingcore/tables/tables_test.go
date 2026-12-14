package tables

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
)

// table : rectangle 60 × 60 (4 places) au coin (x, y), salle "1".
func table(id string, x, y float64) TableGeom {
	return TableGeom{ID: id, FloorID: "1", Seats: 4, X: x, Y: y, W: 60, H: 60}
}

func keys(r Result) []string {
	out := make([]string, len(r.Combinations))
	for i, c := range r.Combinations {
		out[i] = strings.Join(c.LocationIDs, "+")
	}
	return out
}

func compute(t *testing.T, tables []TableGeom, obstacles []ObstacleGeom) Result {
	t.Helper()
	r, err := ComputeCombinations(context.Background(), tables, obstacles)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestComputeCombinations(t *testing.T) {
	cases := []struct {
		name      string
		tables    []TableGeom
		obstacles []ObstacleGeom
		want      []string
	}{
		{"côte à côte", []TableGeom{table("1", 0, 0), table("2", 70, 0)}, nil, []string{"1+2"}},
		{"qui se touchent", []TableGeom{table("1", 0, 0), table("2", 60, 0)}, nil, []string{"1+2"}},
		{"éloignées", []TableGeom{table("1", 0, 0), table("2", 200, 0)}, nil, nil},
		{"juste au-delà de la demi-largeur", []TableGeom{table("1", 0, 0), table("2", 91, 0)}, nil, nil},
		{"séparées par un mur", []TableGeom{table("1", 0, 0), table("2", 80, 0)},
			[]ObstacleGeom{{FloorID: "1", Type: "wall", X: 70, Y: 30, W: 4, H: 100}}, nil},
		{"une fenêtre ne sépare pas", []TableGeom{table("1", 0, 0), table("2", 80, 0)},
			[]ObstacleGeom{{FloorID: "1", Type: "window", X: 70, Y: 30, W: 4, H: 100}}, []string{"1+2"}},
		{"mur dans une autre salle", []TableGeom{table("1", 0, 0), table("2", 80, 0)},
			[]ObstacleGeom{{FloorID: "2", Type: "wall", X: 70, Y: 30, W: 4, H: 100}}, []string{"1+2"}},
		{"salles différentes", []TableGeom{table("1", 0, 0), {ID: "2", FloorID: "2", Seats: 4, X: 70, W: 60, H: 60}}, nil, nil},
		{"table sans place", []TableGeom{table("1", 0, 0), {ID: "2", FloorID: "1", Seats: 0, X: 70, W: 60, H: 60}}, nil, nil},
		{"tournée à 45°", []TableGeom{table("1", 0, 0), {ID: "2", FloorID: "1", Seats: 4, X: 75, Y: 0, W: 60, H: 60, Angle: 45}}, nil, []string{"1+2"}},
		{"triplet en chaîne", []TableGeom{table("1", 0, 0), table("2", 70, 0), table("3", 140, 0)}, nil,
			[]string{"1+2", "2+3", "1+2+3"}},
		{"valeurs absurdes ignorées", []TableGeom{table("1", 0, 0), {ID: "2", FloorID: "1", Seats: 4, X: math.NaN(), W: 60, H: 60},
			{ID: "3", FloorID: "1", Seats: 4, X: 70, W: -60, H: 60}}, nil, nil},
		{"identifiant en double", []TableGeom{table("1", 0, 0), table("1", 70, 0)}, nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := keys(compute(t, c.tables, c.obstacles))
			if len(got) == 0 && len(c.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestComputeCombinationsSeatsAndOrder(t *testing.T) {
	big := TableGeom{ID: "10", FloorID: "1", Seats: 8, X: 70, Y: 0, W: 60, H: 60}
	r := compute(t, []TableGeom{table("2", 0, 0), big, table("9", 140, 0)}, nil)
	if r.Combinations[0].Seats != 12 || r.Combinations[len(r.Combinations)-1].Seats != 16 {
		t.Fatalf("ordre par places : %+v", r.Combinations)
	}
	// Identifiants numériques triés comme des nombres (2 avant 10).
	if got := strings.Join(r.Combinations[0].LocationIDs, "+"); got != "2+10" {
		t.Fatalf("tables %s, want 2+10", got)
	}
}

func TestComputeCombinationsLimits(t *testing.T) {
	// Grille serrée : plus de MaxCombinations, gardées les plus petites.
	var grid []TableGeom
	for i := 0; i < 15; i++ {
		for j := 0; j < 15; j++ {
			grid = append(grid, TableGeom{ID: fmt.Sprint(i*15 + j + 1), FloorID: "1", Seats: 2 + (i+j)%3, X: float64(i) * 65, Y: float64(j) * 65, W: 60, H: 60})
		}
	}
	r := compute(t, grid, nil)
	if len(r.Combinations) != MaxCombinations {
		t.Fatalf("%d combinaisons, want %d", len(r.Combinations), MaxCombinations)
	}
	for i := 1; i < len(r.Combinations); i++ {
		if r.Combinations[i].Seats < r.Combinations[i-1].Seats {
			t.Fatal("pas triées par places")
		}
	}

	var crowd []TableGeom
	for i := 0; i <= MaxTablesPerFloor; i++ {
		crowd = append(crowd, TableGeom{ID: fmt.Sprint(i + 1), FloorID: "1", Seats: 2, X: float64(i%20) * 50, Y: float64(i/20) * 50, W: 40, H: 40})
	}
	if r := compute(t, crowd, nil); !r.TooManyTables || len(r.Combinations) != 0 {
		t.Fatalf("plus de %d tables : %+v", MaxTablesPerFloor, r.TooManyTables)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ComputeCombinations(ctx, grid, nil); err == nil {
		t.Fatal("délai dépassé ignoré")
	}
}

var t0 = time.Date(2026, 12, 20, 19, 0, 0, 0, time.UTC)

func at(h, m int) time.Time { return t0.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }

func req(party int) Request {
	return Request{Party: party, Start: at(1, 0), End: at(2, 30), Online: true}
}

func TestPlace(t *testing.T) {
	two, four, six := Table{ID: "1", Seats: 2}, Table{ID: "2", Seats: 4}, Table{ID: "3", Seats: 6}
	combo := Combination{ID: 7, TableIDs: []string{"1", "2"}, Seats: 6}

	cases := []struct {
		name   string
		tables []Table
		combos []Combination
		busy   []Busy
		req    Request
		want   []string
		combo  bool
	}{
		{"plus petite table d'abord", []Table{six, four, two}, nil, nil, req(3), []string{"2"}, false},
		{"table occupée sautée", []Table{four, six}, nil,
			[]Busy{{TableIDs: []string{"2"}, Start: at(0, 30), End: at(1, 30), Party: 2}}, req(3), []string{"3"}, false},
		{"occupation qui finit au début : libre", []Table{four}, nil,
			[]Busy{{TableIDs: []string{"2"}, Start: at(-1, 0), End: at(1, 0), Party: 2}}, req(3), []string{"2"}, false},
		{"groupe seulement sans table seule", []Table{two, four}, []Combination{combo}, nil, req(5), []string{"1", "2"}, true},
		{"table seule préférée à un groupe plus petit", []Table{two, four, six}, []Combination{{ID: 8, TableIDs: []string{"1", "2"}, Seats: 5}}, nil,
			req(5), []string{"3"}, false},
		{"groupe dont une table est prise", []Table{two, four}, []Combination{combo},
			[]Busy{{TableIDs: []string{"1"}, Start: at(1, 0), End: at(2, 0), Party: 2}}, req(5), nil, false},
		{"réservée au passage exclue en ligne", []Table{{ID: "1", Seats: 4, WalkInOnly: true}, six}, nil, nil, req(3), []string{"3"}, false},
		{"réservée au passage permise au personnel", []Table{{ID: "1", Seats: 4, WalkInOnly: true}, six}, nil, nil,
			Request{Party: 3, Start: at(1, 0), End: at(2, 30)}, []string{"1"}, false},
		{"réservation sans table placée d'abord", []Table{four, six}, nil,
			[]Busy{{Start: at(1, 0), End: at(2, 0), Party: 4, Ref: "99"}}, req(3), []string{"3"}, false},
		{"rien", []Table{two}, nil, nil, req(3), nil, false},
		{"groupe vide", nil, nil, nil, req(0), nil, false},
		{"créneau à l'envers", []Table{six}, nil, nil, Request{Party: 2, Start: at(2, 0), End: at(1, 0)}, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, ok := Place(c.tables, c.combos, c.busy, c.req)
			if c.want == nil {
				if ok {
					t.Fatalf("placé sur %v, want rien", p.TableIDs)
				}
				return
			}
			if !ok || !reflect.DeepEqual(p.TableIDs, c.want) || (p.CombinationID != nil) != c.combo {
				t.Fatalf("got %+v (%v), want %v", p, ok, c.want)
			}
		})
	}
}

// À places égales, la table dont la plage libre est la plus courte : moins
// de trous dans le service.
func TestPlaceFewerGaps(t *testing.T) {
	tables := []Table{{ID: "1", Seats: 4}, {ID: "2", Seats: 4}}
	busy := []Busy{{TableIDs: []string{"2"}, Start: at(-1, 0), End: at(1, 0), Party: 2}}
	p, ok := Place(tables, nil, busy, req(4))
	if !ok || p.TableIDs[0] != "2" {
		t.Fatalf("got %v, want la table 2 (libérée juste avant)", p.TableIDs)
	}
}

func TestPlaceDeterministic(t *testing.T) {
	tables := []Table{{ID: "1", Seats: 4}, {ID: "2", Seats: 4}, {ID: "3", Seats: 2}, {ID: "4", Seats: 2}, {ID: "5", Seats: 6}}
	combos := []Combination{{ID: 1, TableIDs: []string{"3", "4"}, Seats: 4}, {ID: 2, TableIDs: []string{"1", "2"}, Seats: 8}}
	busy := []Busy{{TableIDs: []string{"1"}, Start: at(0, 0), End: at(1, 30)}, {Start: at(1, 0), End: at(2, 0), Party: 2, Ref: "a"}}
	want, _ := Place(tables, combos, busy, req(4))
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 50; i++ {
		rng.Shuffle(len(tables), func(a, b int) { tables[a], tables[b] = tables[b], tables[a] })
		rng.Shuffle(len(combos), func(a, b int) { combos[a], combos[b] = combos[b], combos[a] })
		rng.Shuffle(len(busy), func(a, b int) { busy[a], busy[b] = busy[b], busy[a] })
		if got, _ := Place(tables, combos, busy, req(4)); !reflect.DeepEqual(got, want) {
			t.Fatalf("essai %d : %+v, want %+v", i, got, want)
		}
	}
}

func FuzzComputeCombinations(f *testing.F) {
	f.Add(3, 0.0, 0.0, 60.0, 60.0, 45.0, 4, "wall", 70.0, 30.0, 4.0, 100.0)
	f.Add(0, math.NaN(), math.Inf(1), -1.0, 0.0, 720.0, -3, "", 0.0, 0.0, 0.0, 0.0)
	f.Fuzz(func(t *testing.T, n int, x, y, w, h, angle float64, seats int, kind string, ox, oy, ow, oh float64) {
		n = ((n % 40) + 40) % 40
		var list []TableGeom
		for i := 0; i < n; i++ {
			list = append(list, TableGeom{ID: fmt.Sprint(i % 7), FloorID: fmt.Sprint(i % 2), Seats: seats + i,
				X: x + float64(i)*w, Y: y, W: w, H: h, Angle: angle * float64(i)})
		}
		obstacles := []ObstacleGeom{{FloorID: "0", Type: kind, X: ox, Y: oy, W: ow, H: oh, Angle: angle}}
		r, err := ComputeCombinations(context.Background(), list, obstacles)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Combinations) > MaxCombinations {
			t.Fatalf("%d combinaisons", len(r.Combinations))
		}
		for _, c := range r.Combinations {
			if len(c.LocationIDs) < 2 || len(c.LocationIDs) > 3 || c.Seats <= 0 {
				t.Fatalf("combinaison invalide %+v", c)
			}
		}
	})
}

func FuzzPlace(f *testing.F) {
	f.Add(4, 3, int64(0), int64(90), int64(30), int64(60), 2, true)
	f.Add(-1, 0, int64(100), int64(-5), int64(0), int64(0), 0, false)
	f.Fuzz(func(t *testing.T, n, party int, start, length, busyStart, busyLength int64, busyParty int, online bool) {
		n = ((n % 30) + 30) % 30
		var list []Table
		var combos []Combination
		var busy []Busy
		for i := 0; i < n; i++ {
			list = append(list, Table{ID: fmt.Sprint(i % 9), Seats: (party + i) % 7, WalkInOnly: i%4 == 0})
			combos = append(combos, Combination{ID: int64(i % 5), TableIDs: []string{fmt.Sprint(i), fmt.Sprint(i + 1)}, Seats: i - 3})
			var ids []string
			if i%3 != 0 {
				ids = []string{fmt.Sprint(i % 9)}
			}
			busy = append(busy, Busy{TableIDs: ids, Start: t0.Add(time.Duration(busyStart+int64(i)) * time.Minute),
				End: t0.Add(time.Duration(busyStart+busyLength) * time.Minute), Party: busyParty + i})
		}
		r := Request{Party: party, Start: t0.Add(time.Duration(start) * time.Minute), End: t0.Add(time.Duration(start+length) * time.Minute), Online: online}
		p, ok := Place(list, combos, busy, r)
		if ok && len(p.TableIDs) == 0 {
			t.Fatal("placement sans table")
		}
	})
}
