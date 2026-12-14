package bookingcore

import (
	"testing"
	"time"

	"welloresto-api/internal/modules/bookingcore/tables"
)

func slot(from, to string, available bool) ComputedSlot {
	return ComputedSlot{DateFrom: "2026-12-20 " + from, DateTo: "2026-12-20 " + to, Available: available}
}

func at(clock string) time.Time {
	t, _ := time.ParseInLocation(slotLayout, "2026-12-20 "+clock, time.UTC)
	return t
}

func TestFilterSlotsByTables(t *testing.T) {
	snap := &TableSnapshot{
		Tables: []tables.Table{{ID: "1", Seats: 4}, {ID: "2", Seats: 2, WalkInOnly: true}},
		Busy:   []tables.Busy{{TableIDs: []string{"1"}, Start: at("19:00:00"), End: at("20:30:00"), Party: 4}},
	}
	slots := []ComputedSlot{
		slot("18:00:00", "19:30:00", true), // table 1 prise à 19:00
		slot("20:30:00", "22:00:00", true), // libre
		slot("21:00:00", "22:30:00", false),
		{DateFrom: "mauvais", DateTo: "format", Available: true},
	}

	got, fellBack := FilterSlotsByTables(slots, snap, 3, true, false)
	if fellBack {
		t.Fatal("repli inattendu")
	}
	want := []bool{false, true, false, true}
	for i, s := range got {
		if s.Available != want[i] {
			t.Fatalf("créneau %d : %v, want %v", i, s.Available, want[i])
		}
	}
	if !slots[0].Available {
		t.Fatal("créneaux d'origine modifiés")
	}

	// Personnel : la table réservée au passage compte.
	if got, _ := FilterSlotsByTables(slots[:1], snap, 2, false, false); !got[0].Available {
		t.Fatal("table réservée au passage refusée au personnel")
	}
	if got, _ := FilterSlotsByTables(slots[:1], snap, 2, true, false); got[0].Available {
		t.Fatal("table réservée au passage proposée en ligne")
	}
	// Surréservation : le plafond en couverts suffit.
	if got, _ := FilterSlotsByTables(slots[:1], snap, 3, true, true); !got[0].Available {
		t.Fatal("surréservation ignorée")
	}
	// Mode couverts.
	if got, _ := FilterSlotsByTables(slots[:1], nil, 3, true, false); !got[0].Available {
		t.Fatal("sans jeu de données, créneaux inchangés")
	}
}

func TestSafePlace(t *testing.T) {
	snap := &TableSnapshot{Tables: []tables.Table{{ID: "1", Seats: 4}}}
	p, ok, fellBack := SafePlace(snap, tables.Request{Party: 2, Start: at("19:00:00"), End: at("20:00:00")})
	if !ok || fellBack || p.TableIDs[0] != "1" {
		t.Fatalf("got %+v %v %v", p, ok, fellBack)
	}
	if _, ok, fellBack := SafePlace(nil, tables.Request{Party: 2}); ok || !fellBack {
		t.Fatal("sans jeu de données : repli attendu")
	}
}

func TestTablesFit(t *testing.T) {
	snap := &TableSnapshot{
		Tables: []tables.Table{{ID: "1", Seats: 2}, {ID: "2", Seats: 2}, {ID: "3", Seats: 6}},
		Busy:   []tables.Busy{{TableIDs: []string{"3"}, Start: at("19:00:00"), End: at("20:00:00")}},
	}
	req := tables.Request{Party: 4, Start: at("19:30:00"), End: at("21:00:00")}
	cases := []struct {
		ids  []string
		want bool
	}{
		{[]string{"1", "2"}, true},
		{[]string{"1"}, false}, // trop petite
		{[]string{"3"}, false}, // occupée
		{[]string{"9"}, false}, // disparue
		{nil, false},
	}
	for _, c := range cases {
		if got := tablesFit(snap, c.ids, req); got != c.want {
			t.Fatalf("%v : %v, want %v", c.ids, got, c.want)
		}
	}
}
