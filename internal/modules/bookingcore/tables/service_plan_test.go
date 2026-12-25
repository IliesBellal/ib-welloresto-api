package tables

import (
	"math/rand"
	"reflect"
	"strconv"
	"testing"
	"time"
)

func item(ref string, party int, fromHour, toHour int) ServiceItem {
	return ServiceItem{Ref: ref, Party: party, Start: at(fromHour, 0), End: at(toHour, 0)}
}

func TestPlanServiceFillsWithoutMovingAnyone(t *testing.T) {
	tb, combos := row()
	busy := []Busy{{TableIDs: []string{"2"}, Start: at(1, 0), End: at(3, 0), Party: 2, Ref: "auto", Movable: true}}
	items := []ServiceItem{item("couple", 2, 1, 3), item("quatre", 4, 1, 3)}

	fill := PlanService(tb, combos, busy, items, FillBestFit, false, ReorgLimits{})
	if len(fill.Moved) != 0 || !reflect.DeepEqual(fill.Unplaced, []string{"quatre"}) || len(fill.Placed) != 1 {
		t.Fatalf("remplissage = %+v, want couple placé, quatre sans table, personne déplacé", fill)
	}
}

func TestPlanServiceReorganizes(t *testing.T) {
	tb, combos := row()
	busy := []Busy{{TableIDs: []string{"2"}, Start: at(1, 0), End: at(3, 0), Party: 2, Ref: "auto", Movable: true}}
	plan := PlanService(tb, combos, busy, []ServiceItem{item("quatre", 4, 1, 3)}, FillBestFit, true, ReorgLimits{})
	if len(plan.Unplaced) != 0 || !reflect.DeepEqual(plan.Placed["quatre"].TableIDs, []string{"1", "2"}) ||
		!reflect.DeepEqual(plan.Placed["auto"].TableIDs, []string{"3"}) || !reflect.DeepEqual(plan.Moved["auto"], []string{"2"}) {
		t.Fatalf("plan = %+v", plan)
	}

	busy[0].Movable = false // table choisie par l'équipe
	plan = PlanService(tb, combos, busy, []ServiceItem{item("quatre", 4, 1, 3)}, FillBestFit, true, ReorgLimits{})
	if len(plan.Placed) != 0 || len(plan.Moved) != 0 || !reflect.DeepEqual(plan.Unplaced, []string{"quatre"}) {
		t.Fatalf("une table choisie par l'équipe a bougé : %+v", plan)
	}
}

func TestPlanServiceTwoSeatings(t *testing.T) {
	tb := []Table{{ID: "1", Seats: 4, Floor: "A"}}
	plan := PlanService(tb, nil, nil, []ServiceItem{item("a", 4, 1, 3), item("b", 4, 3, 5)}, FillBestFit, false, ReorgLimits{})
	if len(plan.Placed) != 2 || len(plan.Unplaced) != 0 {
		t.Fatalf("deux services sur la même table attendus : %+v", plan)
	}
}

// Salles et réservations tirées au hasard : jamais deux groupes sur la même
// table en même temps, assez de places, tables de l'équipe intactes, et une
// réorganisation ne laisse jamais plus de monde sans table.
func TestPlanServiceRandomRooms(t *testing.T) {
	deadline := time.Now().Add(20 * time.Second)
	for seed := int64(0); seed < 200 && time.Now().Before(deadline); seed++ {
		rng := rand.New(rand.NewSource(seed))
		var tb []Table
		seats := map[string]int{}
		for i := 1; i <= 4+rng.Intn(5); i++ {
			id := strconv.Itoa(i)
			seats[id] = 2 * (1 + rng.Intn(3))
			tb = append(tb, Table{ID: id, Seats: seats[id], Floor: "A", Rank: i})
		}
		combos := []Combination{{ID: 1, TableIDs: []string{"1", "2"}, Seats: seats["1"] + seats["2"]}}
		var items []ServiceItem
		for i := 0; i < 3+rng.Intn(7); i++ {
			start := 1 + rng.Intn(4)
			items = append(items, item("r"+strconv.Itoa(i), 1+rng.Intn(7), start, start+2))
		}
		staff := Busy{TableIDs: []string{"3"}, Start: at(2, 0), End: at(4, 0), Party: 2, Ref: "staff"}
		fill := PlanService(tb, combos, []Busy{staff}, items, FillBestFit, false, ReorgLimits{MaxNodes: 3000})
		reorg := PlanService(tb, combos, []Busy{staff}, items, FillBestFit, true, ReorgLimits{MaxNodes: 3000})
		if len(reorg.Unplaced) > len(fill.Unplaced) {
			t.Fatalf("seed %d : la réorganisation laisse plus de monde sans table", seed)
		}
		for _, plan := range []ServicePlan{fill, reorg} {
			if len(plan.Placed)+len(plan.Unplaced) != len(items) {
				t.Fatalf("seed %d : réservation perdue : %+v", seed, plan)
			}
			used := []Busy{staff}
			for _, it := range items {
				p, ok := plan.Placed[it.Ref]
				if !ok {
					continue
				}
				total := 0
				for _, id := range p.TableIDs {
					total += seats[id]
				}
				if total < it.Party {
					t.Fatalf("seed %d : %s (%d pers.) sur %v", seed, it.Ref, it.Party, p.TableIDs)
				}
				for _, b := range used {
					if !(b.Start.Before(it.End) && it.Start.Before(b.End)) {
						continue
					}
					for _, x := range b.TableIDs {
						for _, y := range p.TableIDs {
							if x == y {
								t.Fatalf("seed %d : table %s prise deux fois (%s et %s)", seed, x, b.Ref, it.Ref)
							}
						}
					}
				}
				used = append(used, Busy{TableIDs: p.TableIDs, Start: it.Start, End: it.End, Ref: it.Ref})
			}
		}
	}
}
