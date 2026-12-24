package bookingcore

import (
	"testing"
	"time"

	"welloresto-api/internal/modules/bookingcore/tables"
)

func day(s string) time.Time {
	d, _ := time.Parse("2006-01-02", s)
	return d
}

func TestClosureActiveOn(t *testing.T) {
	end := day("2027-03-31")
	winter := Closure{From: day("2026-11-01"), To: &end, Yearly: true}
	today := day("2026-12-21")
	todayOnly := Closure{From: today, To: &today}
	openEnded := Closure{From: day("2026-12-21")}
	cases := []struct {
		name string
		c    Closure
		day  string
		want bool
	}{
		{"hiver : en décembre", winter, "2026-12-21", true},
		{"hiver : en janvier de l'année suivante", winter, "2027-01-15", true},
		{"hiver : le 31 mars", winter, "2027-03-31", true},
		{"hiver : en avril", winter, "2027-04-01", false},
		{"hiver : l'année d'après", winter, "2028-02-10", true},
		{"hiver : avant la première fois", winter, "2026-02-10", false},
		{"pour aujourd'hui", todayOnly, "2026-12-21", true},
		{"pour aujourd'hui : le lendemain", todayOnly, "2026-12-22", false},
		{"sans limite", openEnded, "2030-01-01", true},
		{"sans limite : la veille", openEnded, "2026-12-20", false},
		{"annuelle sans fin : jamais", Closure{From: today, Yearly: true}, "2026-12-21", false},
	}
	for _, c := range cases {
		if got := c.c.ActiveOn(day(c.day)); got != c.want {
			t.Fatalf("%s : %v, want %v", c.name, got, c.want)
		}
	}
}

func TestClosedOnAndOpenSeats(t *testing.T) {
	paris, _ := time.LoadLocation("Europe/Paris")
	d := day("2026-12-21")
	snap := &TableSnapshot{
		Tables:   []tables.Table{{ID: "1", Seats: 2}, {ID: "2", Seats: 4}, {ID: "3", Seats: 6}},
		Floors:   map[string]string{"1": "salle", "2": "terrasse", "3": "terrasse"},
		Closures: []Closure{{FloorID: "terrasse", From: d, To: &d}},
		Loc:      paris,
	}
	// 23:30 UTC le 21 = 00:30 le 22 à Paris : la terrasse rouvre.
	if c := snap.ClosedOn(time.Date(2026, 12, 21, 23, 30, 0, 0, time.UTC)); len(c) != 0 {
		t.Fatalf("lendemain (heure de Paris) : %v", c)
	}
	evening := time.Date(2026, 12, 21, 19, 0, 0, 0, time.UTC)
	if c := snap.ClosedOn(evening); !c["2"] || !c["3"] || c["1"] {
		t.Fatalf("terrasse fermée attendue : %v", c)
	}
	if n := snap.OpenSeats(evening); n != 2 {
		t.Fatalf("places ouvertes = %d, want 2", n)
	}
	// Ni en ligne ni pour le personnel, le moteur ne propose la terrasse.
	for _, online := range []bool{true, false} {
		if _, ok, _ := SafePlace(snap, snap.Request(3, evening, evening.Add(time.Hour), online)); ok {
			t.Fatalf("placé sur une table fermée (online=%v)", online)
		}
	}
	// Une table fermée seule.
	snap.Closures = []Closure{{TableID: "1", From: d}}
	if c := snap.ClosedOn(evening); !c["1"] || len(c) != 1 {
		t.Fatalf("table 1 seule : %v", c)
	}
}

func TestTablesFitStrict(t *testing.T) {
	snap := &TableSnapshot{Tables: []tables.Table{{ID: "1", Seats: 2}, {ID: "2", Seats: 2}, {ID: "3", Seats: 6, MinCovers: 5}}}
	req := tables.Request{Party: 4, Start: at("19:30:00"), End: at("21:00:00"), Closed: map[string]bool{"1": true}}
	// Table fermée ou sous son minimum : plus bonne pour une attribution
	// automatique, gardée pour le choix du personnel.
	if tablesFit(snap, []string{"1", "2"}, req, true) || !tablesFit(snap, []string{"1", "2"}, req, false) {
		t.Fatal("table fermée : refusée en automatique seulement")
	}
	if tablesFit(snap, []string{"3"}, req, true) || !tablesFit(snap, []string{"3"}, req, false) {
		t.Fatal("minimum de couverts : refusé en automatique seulement")
	}
}
