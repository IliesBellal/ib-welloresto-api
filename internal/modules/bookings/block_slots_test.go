package bookings

import (
	"errors"
	"reflect"
	"testing"

	"welloresto-api/internal/modules/bookingcore"
)

func TestMergeRanges(t *testing.T) {
	got, err := mergeRanges([]TimeRangeHM{{"20:00", "20:15"}, {"12:00", "12:15"}, {"19:45", "20:00"}, {"12:00", "12:15"}, {"23:45", "23:59"}})
	want := []TimeRangeHM{{"12:00", "12:15"}, {"19:45", "20:15"}, {"23:45", "23:59"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%v, %v, attendu %v", got, err, want)
	}
	if _, err := mergeRanges(nil); !errors.Is(err, errBlockNoSlot) {
		t.Errorf("sans créneau : %v", err)
	}
	for _, bad := range []TimeRangeHM{{"20:00", "20:00"}, {"21:00", "20:00"}, {"", "20:00"}, {"25:00", "26:00"}} {
		if _, err := mergeRanges([]TimeRangeHM{bad}); !errors.Is(err, errBlockTimes) {
			t.Errorf("%v : %v", bad, err)
		}
	}
}

func TestCarveBlock(t *testing.T) {
	const day = "2026-12-31"
	block := func(from, to, timeFrom, timeTo string) bookingcore.Block {
		return bookingcore.Block{From: from, To: to, TimeFrom: timeFrom, TimeTo: timeTo, Kind: "limit", MaxCovers: 20}
	}
	for _, c := range []struct {
		name    string
		b       bookingcore.Block
		ranges  []TimeRangeHM
		rest    []bookingcore.Block
		touched bool
	}{
		{"autre jour", block("2026-12-30", "2026-12-30", "", ""), []TimeRangeHM{{"19:00", "20:00"}}, nil, false},
		{"autres heures, bord à bord", block(day, day, "19:00", "20:00"), []TimeRangeHM{{"18:00", "19:00"}, {"20:00", "21:00"}}, nil, false},
		{"couvert en entier", block(day, day, "19:00", "20:00"), []TimeRangeHM{{"18:00", "21:00"}}, nil, true},
		{"début et fin gardés", block(day, day, "19:00", "22:00"), []TimeRangeHM{{"20:00", "21:00"}},
			[]bookingcore.Block{block(day, day, "19:00", "20:00"), block(day, day, "21:00", "22:00")}, true},
		{"deux trous, dont un qui déborde", block(day, day, "19:00", "22:00"), []TimeRangeHM{{"18:00", "19:30"}, {"20:00", "20:15"}},
			[]bookingcore.Block{block(day, day, "19:30", "20:00"), block(day, day, "20:15", "22:00")}, true},
		{"période, toute la journée", block("2026-12-30", "2027-01-02", "", ""), []TimeRangeHM{{"19:00", "23:59"}},
			[]bookingcore.Block{block(day, day, "00:00", "19:00"), block("2026-12-30", "2026-12-30", "", ""), block("2027-01-01", "2027-01-02", "", "")}, true},
	} {
		rest, touched := carveBlock(c.b, day, c.ranges)
		if touched != c.touched || !reflect.DeepEqual(rest, c.rest) {
			t.Errorf("%s : %+v %v, attendu %+v %v", c.name, rest, touched, c.rest, c.touched)
		}
	}
}
