package order_life_cycle

import (
	"context"
	"errors"
	"testing"
)

type fakeBookingHook struct {
	calls    int
	gotTable []string
	err      error
	panicMsg string
}

func (f *fakeBookingHook) AttachOrderToBooking(_ context.Context, _, _ string, locationIDs []string) error {
	f.calls++
	f.gotTable = locationIDs
	if f.panicMsg != "" {
		panic(f.panicMsg)
	}
	return f.err
}

func (f *fakeBookingHook) AutoCompleteForOrder(context.Context, string, string) error { return nil }

// Le crochet réservation ne doit jamais faire échouer ni planter la commande.
func TestAttachOrderToBooking_NeverPropagates(t *testing.T) {
	for name, hook := range map[string]*fakeBookingHook{
		"ok":      {},
		"erreur":  {err: errors.New("db down")},
		"panique": {panicMsg: "boom"},
	} {
		t.Run(name, func(t *testing.T) {
			s := &OrdersLifeCycleService{bookingsSvc: hook}
			s.attachOrderToBooking(context.Background(), bookingHookStageCreate, "m_1", "o_1", []string{"12"})
			if hook.calls != 1 || len(hook.gotTable) != 1 || hook.gotTable[0] != "12" {
				t.Fatalf("crochet appelé %d fois avec %v", hook.calls, hook.gotTable)
			}
		})
	}
}

func TestAttachOrderToBooking_SkipsWithoutTables(t *testing.T) {
	hook := &fakeBookingHook{}
	s := &OrdersLifeCycleService{bookingsSvc: hook}
	s.attachOrderToBooking(context.Background(), bookingHookStageUpdate, "m_1", "o_1", nil)
	if hook.calls != 0 {
		t.Fatalf("crochet appelé sans table")
	}
}

func TestSameIDSet(t *testing.T) {
	cases := []struct {
		a, b []string
		want bool
	}{
		{nil, nil, true},
		{[]string{"1", "2"}, []string{"2", "1"}, true},
		{[]string{"1", "1"}, []string{"1"}, true},
		{[]string{"1"}, []string{"1", "2"}, false},
		{[]string{"1", "2"}, []string{"1"}, false},
		{[]string{"1"}, nil, false},
	}
	for _, c := range cases {
		if got := sameIDSet(c.a, c.b); got != c.want {
			t.Errorf("sameIDSet(%v, %v) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
