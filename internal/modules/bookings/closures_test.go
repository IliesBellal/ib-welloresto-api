package bookings

import (
	"errors"
	"testing"
	"time"
)

func TestResolveClosureDates(t *testing.T) {
	today := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	s := func(v string) *string { return &v }
	cases := []struct {
		name     string
		req      CreateClosureRequest
		from, to string // to "" = sans limite
		err      error
	}{
		{"pour aujourd'hui", CreateClosureRequest{Scope: "today"}, "2026-12-21", "2026-12-21", nil},
		{"sans limite", CreateClosureRequest{Scope: "open_ended"}, "2026-12-21", "", nil},
		{"période", CreateClosureRequest{StartsOn: "2027-01-05", EndsOn: s("2027-01-10")}, "2027-01-05", "2027-01-10", nil},
		{"un jour", CreateClosureRequest{StartsOn: "2027-01-05", EndsOn: s("2027-01-05")}, "2027-01-05", "2027-01-05", nil},
		{"fin vide = sans limite", CreateClosureRequest{StartsOn: "2027-01-05", EndsOn: s(" ")}, "2027-01-05", "", nil},
		{"chaque année", CreateClosureRequest{StartsOn: "2026-11-01", EndsOn: s("2027-03-31"), Yearly: true}, "2026-11-01", "2027-03-31", nil},
		{"fin avant début", CreateClosureRequest{StartsOn: "2027-01-05", EndsOn: s("2027-01-04")}, "", "", errClosureDates},
		{"date illisible", CreateClosureRequest{StartsOn: "05/01/2027"}, "", "", errClosureDates},
		{"chaque année sans fin", CreateClosureRequest{StartsOn: "2027-01-05", Yearly: true}, "", "", errClosureYearly},
		{"chaque année sur un an", CreateClosureRequest{StartsOn: "2027-01-05", EndsOn: s("2028-01-05"), Yearly: true}, "", "", errClosureYearly},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			from, to, err := resolveClosureDates(&c.req, today)
			if c.err != nil {
				if !errors.Is(err, c.err) {
					t.Fatalf("err = %v, want %v", err, c.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			gotTo := ""
			if to != nil {
				gotTo = to.Format(dateLayout)
			}
			if from.Format(dateLayout) != c.from || gotTo != c.to {
				t.Fatalf("got %s → %q, want %s → %q", from.Format(dateLayout), gotTo, c.from, c.to)
			}
		})
	}
}
