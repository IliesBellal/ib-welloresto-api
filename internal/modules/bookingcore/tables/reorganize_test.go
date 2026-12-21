package tables

import (
	"math/rand"
	"reflect"
	"strconv"
	"testing"
	"time"
)

// Une rangée T1 – T2 – T3 de tables de 2, voisines deux à deux.
func row() ([]Table, []Combination) {
	return []Table{
			{ID: "1", Seats: 2, Floor: "A", Rank: 0}, {ID: "2", Seats: 2, Floor: "A", Rank: 1}, {ID: "3", Seats: 2, Floor: "A", Rank: 2},
		}, []Combination{
			{ID: 12, TableIDs: []string{"1", "2"}, Seats: 4},
			{ID: 23, TableIDs: []string{"2", "3"}, Seats: 4},
		}
}

func req4() Request { return Request{Party: 4, Start: at(1, 0), End: at(2, 30), Online: true} }

func TestReorganizeMovesOneBooking(t *testing.T) {
	tb, combos := row()
	busy := []Busy{{TableIDs: []string{"2"}, Start: at(1, 0), End: at(2, 30), Party: 2, Ref: "m", Movable: true}}
	if _, ok := Place(tb, combos, busy, req4()); ok {
		t.Fatal("Place devrait échouer : T2 coupe la rangée")
	}
	plan, ok := Reorganize(tb, combos, busy, req4(), ReorgLimits{})
	if !ok {
		t.Fatal("réorganisation attendue")
	}
	want := Plan{
		Placement: Placement{TableIDs: []string{"1", "2"}, CombinationID: ptr(12)},
		Moves:     []Move{{Ref: "m", From: []string{"2"}, To: []string{"3"}}},
	}
	if !reflect.DeepEqual(plan, want) {
		t.Fatalf("plan = %+v, want %+v", plan, want)
	}
}

func ptr(v int64) *int64 { return &v }

func TestReorganizeGuards(t *testing.T) {
	tb, combos := row()
	base := Busy{TableIDs: []string{"2"}, Start: at(1, 0), End: at(2, 30), Party: 2, Ref: "m", Movable: true}

	t.Run("non déplaçable", func(t *testing.T) {
		b := base
		b.Movable = false
		if _, ok := Reorganize(tb, combos, []Busy{b}, req4(), ReorgLimits{}); ok {
			t.Fatal("réservation du personnel ou du jour même déplacée")
		}
	})
	t.Run("reste dans sa salle", func(t *testing.T) {
		other := append([]Table{{ID: "9", Seats: 2, Floor: "B"}}, tb...)
		busy := []Busy{base,
			{TableIDs: []string{"1"}, Start: at(1, 0), End: at(2, 30), Party: 2, Ref: "x"},
			{TableIDs: []string{"3"}, Start: at(1, 0), End: at(2, 30), Party: 2, Ref: "y"}}
		if _, ok := Reorganize(other, combos, busy, req4(), ReorgLimits{}); ok {
			t.Fatal("déplacée dans une autre salle")
		}
	})
	t.Run("table fermée ce jour-là", func(t *testing.T) {
		b := base
		b.Closed = map[string]bool{"1": true, "3": true}
		if _, ok := Reorganize(tb, combos, []Busy{b}, req4(), ReorgLimits{}); ok {
			t.Fatal("déplacée sur une table fermée")
		}
	})
	t.Run("table réservée au passage", func(t *testing.T) {
		walk := []Table{{ID: "1", Seats: 2, Floor: "A", WalkInOnly: true}, tb[1], {ID: "3", Seats: 2, Floor: "A", WalkInOnly: true}}
		if _, ok := Reorganize(walk, combos, []Busy{base}, req4(), ReorgLimits{}); ok {
			t.Fatal("déplacée sur une table réservée au passage")
		}
	})
	t.Run("libre pendant toute sa durée", func(t *testing.T) {
		long := base
		long.End = at(4, 0) // déborde après la demande
		busy := []Busy{long,
			// T1 et T3 libres pendant la demande, pas après.
			{TableIDs: []string{"1"}, Start: at(3, 0), End: at(4, 0), Party: 2, Ref: "x"},
			{TableIDs: []string{"3"}, Start: at(3, 0), End: at(4, 0), Party: 2, Ref: "y"}}
		if _, ok := Reorganize(tb, combos, busy, req4(), ReorgLimits{}); ok {
			t.Fatal("déplacée sur une table prise plus tard")
		}
	})
	t.Run("budget épuisé", func(t *testing.T) {
		if _, ok := Reorganize(tb, combos, []Busy{base}, req4(), ReorgLimits{MaxNodes: 1}); ok {
			t.Fatal("résultat malgré le budget épuisé")
		}
	})
}

// Deux déplacements en chaîne quand un seul ne suffit pas, et jamais deux
// quand un suffit.
func TestReorganizeFewestMoves(t *testing.T) {
	tb := []Table{
		{ID: "1", Seats: 2, Floor: "A"}, {ID: "2", Seats: 2, Floor: "A"}, {ID: "3", Seats: 2, Floor: "A"}, {ID: "4", Seats: 4, Floor: "A"},
	}
	combos := []Combination{{ID: 12, TableIDs: []string{"1", "2"}, Seats: 4}, {ID: 23, TableIDs: []string{"2", "3"}, Seats: 4}}
	slot := func(id, ref string, party int) Busy {
		return Busy{TableIDs: []string{id}, Start: at(1, 0), End: at(2, 30), Party: party, Ref: ref, Movable: true}
	}
	// Groupe de 6 impossible ; groupe de 4 : T4 prise par un couple,
	// T2 prise par un couple. Un seul déplacement suffit (T2 → T1 ou T3).
	busy := []Busy{slot("4", "big", 2), slot("2", "mid", 2)}
	plan, ok := Reorganize(tb, combos, busy, Request{Party: 4, Start: at(1, 0), End: at(2, 30), Online: true}, ReorgLimits{})
	if !ok || len(plan.Moves) != 1 {
		t.Fatalf("plan = %+v (%v), want 1 déplacement", plan, ok)
	}
	// T1, T2, T3 prises par des couples, T4 par un groupe de 4 : il faut
	// libérer deux tables voisines → deux couples sur… rien. Impossible.
	busy = []Busy{slot("1", "a", 2), slot("2", "b", 2), slot("3", "c", 2), slot("4", "d", 4)}
	if _, ok := Reorganize(tb, combos, busy, Request{Party: 4, Start: at(1, 0), End: at(2, 30), Online: true}, ReorgLimits{}); ok {
		t.Fatal("salle pleine : aucun plan possible")
	}
	// Chaîne : le couple de T4 doit aller en T1, puis le couple de T2 ne
	// gêne plus ; demande de 4 sur T4 ? Non : sur T4 directement en
	// déplaçant le couple de T4 vers T1 (1 déplacement).
	busy = []Busy{slot("4", "d", 2), slot("2", "b", 2), slot("3", "c", 2)}
	plan, ok = Reorganize(tb, combos, busy, Request{Party: 4, Start: at(1, 0), End: at(2, 30), Online: true}, ReorgLimits{})
	if !ok || len(plan.Moves) != 1 || plan.Moves[0].Ref != "d" || !reflect.DeepEqual(plan.Moves[0].To, []string{"1"}) {
		t.Fatalf("plan = %+v (%v)", plan, ok)
	}
	// Deux déplacements obligatoires : T1 tenue par le personnel, la
	// demande ne peut prendre que T2 + T3, chacune occupée par un couple ;
	// T5 et T6 (salle A, hors rangée) les accueillent.
	tb2 := append(append([]Table(nil), tb[:3]...), Table{ID: "5", Seats: 2, Floor: "A"}, Table{ID: "6", Seats: 2, Floor: "A"})
	fixed := slot("1", "x", 2)
	fixed.Movable = false
	busy = []Busy{fixed, slot("2", "b", 2), slot("3", "c", 2)}
	plan, ok = Reorganize(tb2, combos, busy, Request{Party: 4, Start: at(1, 0), End: at(2, 30), Online: true}, ReorgLimits{})
	if !ok || len(plan.Moves) != 2 || !reflect.DeepEqual(plan.Placement.TableIDs, []string{"2", "3"}) {
		t.Fatalf("deux déplacements attendus : %+v (%v)", plan, ok)
	}
}

// Propriétés sur des entrées aléatoires : un plan trouvé est valide (aucun
// chevauchement, réservations fixes intactes, salle gardée, places
// suffisantes) et déterministe.
func TestReorganizeRandomPlansAreValid(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	found := 0
	for n := 0; n < 400; n++ {
		var tb []Table
		for i := 1; i <= 3+rng.Intn(6); i++ {
			tb = append(tb, Table{ID: strconv.Itoa(i), Seats: 2 + 2*rng.Intn(3), Floor: string(rune('A' + rng.Intn(2)))})
		}
		var combos []Combination
		for i := 0; i+1 < len(tb); i++ {
			if tb[i].Floor == tb[i+1].Floor && rng.Intn(2) == 0 {
				combos = append(combos, Combination{ID: int64(i + 100), TableIDs: []string{tb[i].ID, tb[i+1].ID}, Seats: tb[i].Seats + tb[i+1].Seats})
			}
		}
		var busy []Busy
		for i := 0; i < rng.Intn(7); i++ {
			tt := tb[rng.Intn(len(tb))]
			s := at(rng.Intn(3), 15*rng.Intn(4))
			b := Busy{TableIDs: []string{tt.ID}, Start: s, End: s.Add(90 * time.Minute), Party: 1 + rng.Intn(tt.Seats), Ref: "b" + strconv.Itoa(i), Movable: rng.Intn(3) > 0}
			overlap := false
			for _, o := range busy {
				if o.TableIDs[0] == tt.ID && o.Start.Before(b.End) && b.Start.Before(o.End) {
					overlap = true
				}
			}
			if !overlap {
				busy = append(busy, b)
			}
		}
		req := Request{Party: 2 + rng.Intn(6), Start: at(1, 0), End: at(2, 30), Online: true}
		plan, ok := Reorganize(tb, combos, busy, req, ReorgLimits{})
		if !ok {
			continue
		}
		found++
		again, _ := Reorganize(tb, combos, busy, req, ReorgLimits{})
		if !reflect.DeepEqual(plan, again) {
			t.Fatalf("non déterministe : %+v / %+v", plan, again)
		}
		checkPlan(t, tb, busy, req, plan)
	}
	if found == 0 {
		t.Fatal("aucun plan trouvé sur 400 essais")
	}
}

func checkPlan(t *testing.T, tb []Table, busy []Busy, req Request, plan Plan) {
	t.Helper()
	byID := map[string]Table{}
	for _, x := range tb {
		byID[x.ID] = x
	}
	moved := map[string]Move{}
	for _, m := range plan.Moves {
		moved[m.Ref] = m
	}
	type occ struct {
		ids        []string
		start, end time.Time
		party      int
	}
	var all []occ
	for _, b := range busy {
		ids := b.TableIDs
		if m, ok := moved[b.Ref]; ok {
			if !b.Movable {
				t.Fatalf("%s déplacée sans être déplaçable", b.Ref)
			}
			if byID[m.To[0]].Floor != byID[b.TableIDs[0]].Floor {
				t.Fatalf("%s change de salle", b.Ref)
			}
			ids = m.To
		}
		all = append(all, occ{ids, b.Start, b.End, b.Party})
	}
	all = append(all, occ{plan.Placement.TableIDs, req.Start, req.End, req.Party})
	for i, a := range all {
		seats := 0
		for _, id := range a.ids {
			seats += byID[id].Seats
		}
		if seats < a.party {
			t.Fatalf("occupation %d : %d places pour %d", i, seats, a.party)
		}
		for j := i + 1; j < len(all); j++ {
			b := all[j]
			if !(a.start.Before(b.end) && b.start.Before(a.end)) {
				continue
			}
			for _, x := range a.ids {
				for _, y := range b.ids {
					if x == y {
						t.Fatalf("table %s prise deux fois : %+v", x, plan)
					}
				}
			}
		}
	}
}
