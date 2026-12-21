package bookings

import (
	"testing"
	"time"

	"welloresto-api/internal/modules/openinghours"
)

func TestStartsInsideOpening(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip("tzdata absente")
	}
	slots := []hoursSlot{
		{slot: openinghours.Slot{DayOfWeekFrom: 1, DayOfWeekTo: 5, HourFrom: "12:00:00", HourTo: "14:30:00"}},
		{slot: openinghours.Slot{DayOfWeekFrom: 5, DayOfWeekTo: 6, HourFrom: "19:00:00", HourTo: "01:00:00"}},
	}
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, paris)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	cases := []struct {
		when string
		want bool
	}{
		{"2026-12-21 12:00", true},  // lundi midi
		{"2026-12-21 14:30", false}, // à la fermeture
		{"2026-12-21 20:00", false}, // lundi soir : fermé
		{"2026-12-25 23:30", true},  // vendredi soir
		{"2026-12-26 00:30", true},  // après minuit, service du vendredi
		{"2026-12-27 00:30", true},  // après minuit, service du samedi
		{"2026-12-27 12:00", false}, // dimanche midi
	}
	for _, c := range cases {
		if got := startsInsideOpening(slots, at(c.when), paris); got != c.want {
			t.Errorf("%s: startsInsideOpening = %v, want %v", c.when, got, c.want)
		}
	}

	// Plage pas encore valide : ignorée.
	from := at("2027-01-01 00:00")
	future := []hoursSlot{{slot: openinghours.Slot{DayOfWeekFrom: 1, DayOfWeekTo: 7, HourFrom: "00:00:00", HourTo: "00:00:00"}, validFrom: &from}}
	if startsInsideOpening(future, at("2026-12-21 12:00"), paris) {
		t.Error("plage valide à partir de 2027 lue en 2026")
	}
}
