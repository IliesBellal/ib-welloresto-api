package reservation

import (
	"testing"
	"time"
)

// Le client qui garde son heure n'est pas gêné par un blocage : la date
// enregistrée est lue en UTC, dans l'un ou l'autre format.
func TestSameBookingStart(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2027, 1, 9, 20, 0, 0, 0, paris)
	for stored, want := range map[string]bool{
		"2027-01-09 19:00:00":       true,
		"2027-01-09T19:00:00Z":      true,
		"2027-01-09T20:00:00+01:00": true,
		"2027-01-09 20:00:00":       false,
		"":                          false,
	} {
		if got := sameBookingStart(stored, start); got != want {
			t.Errorf("%q : %v, attendu %v", stored, got, want)
		}
	}
}
