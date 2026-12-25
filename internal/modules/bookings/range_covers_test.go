package bookings

import (
	"testing"
	"time"
)

// Horaires à l'heure du restaurant, fenêtre en UTC : la première heure du
// service était refusée, et une arrivée proche de la dernière heure aussi.
func TestRangeCovers(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	last := "21:30:00"
	dinner := TimeRange{HourFrom: "19:00:00", HourTo: "23:00:00", LastBookingTime: &last}
	late := TimeRange{HourFrom: "19:00:00", HourTo: "00:30:00"}
	cases := []struct {
		name     string
		tr       TimeRange
		date     string
		from, to string
		want     bool
	}{
		{"ouverture en hiver", dinner, "2026-12-28", "19:00", "20:30", true},
		{"ouverture en été", dinner, "2026-07-10", "19:00", "20:30", true},
		{"avant l'ouverture", dinner, "2026-12-28", "18:45", "20:15", false},
		{"dernière heure de réservation", dinner, "2026-12-28", "21:30", "23:00", true},
		{"après la dernière heure", dinner, "2026-12-28", "21:45", "22:45", false},
		{"départ après la fermeture", dinner, "2026-12-28", "21:30", "23:15", false},
		{"service qui finit après minuit", late, "2026-12-28", "22:00", "23:30", true},
	}
	for _, c := range cases {
		at := func(clock string) time.Time {
			v, err := time.ParseInLocation("2006-01-02 15:04", c.date+" "+clock, paris)
			if err != nil {
				t.Fatal(err)
			}
			return v.UTC()
		}
		if got := rangeCovers(c.tr, c.date, paris, at(c.from), at(c.to)); got != c.want {
			t.Errorf("%s : %v, want %v", c.name, got, c.want)
		}
	}
}
