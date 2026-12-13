package bookingguarantee

import (
	"testing"
	"time"
)

func TestAutoChargeTime(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip("fuseau Europe/Paris indisponible")
	}
	start := time.Date(2026, 12, 12, 20, 30, 0, 0, paris) // samedi 20 h 30
	deadline := start.Add(GuaranteeChargeWindow)
	want := time.Date(2026, 12, 17, 10, 0, 0, 0, paris) // jeudi 10 h

	// Absence notée le soir même : J+5 à 10 h.
	at, ok := AutoChargeTime(start, paris, deadline, start.Add(time.Hour))
	if !ok || !at.Equal(want) {
		t.Fatalf("le soir même : %v, %v ; want %v", at, ok, want)
	}
	// Notée le 16 à 15 h : au plus tôt 24 h après l'annonce.
	late := time.Date(2026, 12, 16, 15, 0, 0, 0, paris)
	at, ok = AutoChargeTime(start, paris, deadline, late)
	if !ok || !at.Equal(late.Add(AutoChargeNotice)) {
		t.Fatalf("notée tard : %v, %v ; want %v", at, ok, late.Add(AutoChargeNotice))
	}
	// Notée moins de 25 h avant l'échéance : pas de prélèvement automatique.
	if at, ok := AutoChargeTime(start, paris, deadline, deadline.Add(-24*time.Hour)); ok {
		t.Fatalf("trop près de l'échéance : %v prévu", at)
	}
	// Réservation après minuit en UTC mais la veille à Paris (00 h 30 le 13
	// à Paris = 23 h 30 UTC le 12) : le jour compté est celui de Paris.
	night := time.Date(2026, 12, 13, 0, 30, 0, 0, paris)
	at, ok = AutoChargeTime(night.UTC(), paris, night.Add(GuaranteeChargeWindow), night)
	if !ok || !at.Equal(time.Date(2026, 12, 18, 10, 0, 0, 0, paris)) {
		t.Fatalf("après minuit : %v, %v", at, ok)
	}
}

func TestAutoChargeable(t *testing.T) {
	cases := []struct {
		name string
		b    BookingInfo
		want bool
	}{
		{"absente", BookingInfo{Status: "no_show"}, true},
		{"annulée tardivement par le client", BookingInfo{Status: "cancelled", LateCancellation: true, CancelledBy: "CUSTOMER"}, true},
		{"annulée tardivement par le personnel", BookingInfo{Status: "cancelled", LateCancellation: true, CancelledBy: "42"}, false},
		{"annulée à temps par le client", BookingInfo{Status: "cancelled", CancelledBy: "CUSTOMER"}, false},
		{"restée confirmée", BookingInfo{Status: "confirmed"}, false},
		{"installée", BookingInfo{Status: "seated"}, false},
	}
	for _, c := range cases {
		if got := autoChargeable(c.b); got != c.want {
			t.Errorf("%s : %v, want %v", c.name, got, c.want)
		}
	}
}
