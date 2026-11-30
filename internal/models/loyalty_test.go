package models

import (
	"reflect"
	"testing"
)

func TestJourneyStepsReached(t *testing.T) {
	steps := []int{1, 1, 2} // entrée, dessert, puis –10 % deux commandes plus tard
	cases := []struct {
		loop     bool
		old, new int
		want     []int
	}{
		{true, 0, 1, []int{0}},
		{true, 1, 2, []int{1}},
		{true, 2, 3, nil},
		{true, 3, 4, []int{2}},
		{true, 4, 5, []int{0}}, // on recommence
		{true, 0, 4, []int{0, 1, 2}},
		{false, 4, 5, nil}, // parcours terminé
		{false, 3, 9, []int{2}},
		{true, 5, 5, nil},
	}
	for _, c := range cases {
		if got := JourneyStepsReached(steps, c.loop, c.old, c.new); !reflect.DeepEqual(got, c.want) {
			t.Fatalf("JourneyStepsReached(loop=%v, %d→%d) = %v, want %v", c.loop, c.old, c.new, got, c.want)
		}
	}
}

func TestJourneyNextStep(t *testing.T) {
	steps := []int{1, 1, 2}
	cases := []struct {
		loop            bool
		value           int
		step, remaining int
		ok              bool
	}{
		{true, 0, 0, 1, true},
		{true, 1, 1, 1, true},
		{true, 2, 2, 2, true},
		{true, 3, 2, 1, true},
		{true, 4, 0, 1, true},
		{false, 4, 0, 0, false},
		{false, 3, 2, 1, true},
	}
	for _, c := range cases {
		step, remaining, ok := JourneyNextStep(steps, c.loop, c.value)
		if step != c.step || remaining != c.remaining || ok != c.ok {
			t.Fatalf("JourneyNextStep(loop=%v, %d) = (%d, %d, %v), want (%d, %d, %v)", c.loop, c.value, step, remaining, ok, c.step, c.remaining, c.ok)
		}
	}
}
