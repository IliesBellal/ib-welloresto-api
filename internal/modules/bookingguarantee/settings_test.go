package bookingguarantee

import (
	"errors"
	"testing"
)

func intPtr(v int) *int { return &v }

func TestValidateSettings(t *testing.T) {
	cases := []struct {
		name string
		st   Settings
		want error
	}{
		{"désactivée sans montant", Settings{MinPartySize: 1, FreeCancellationHours: 24}, nil},
		{"activée avec montant", Settings{Enabled: true, AmountPerPersonCents: intPtr(2000), MinPartySize: 2, FreeCancellationHours: 24}, nil},
		{"activée sans montant", Settings{Enabled: true, MinPartySize: 1, FreeCancellationHours: 24}, ErrAmountRequired},
		{"montant trop bas", Settings{AmountPerPersonCents: intPtr(99), MinPartySize: 1}, ErrAmountInvalid},
		{"montant trop haut", Settings{Enabled: true, AmountPerPersonCents: intPtr(50001), MinPartySize: 1}, ErrAmountInvalid},
		{"bornes du montant", Settings{Enabled: true, AmountPerPersonCents: intPtr(50000), MinPartySize: 1, FreeCancellationHours: 168}, nil},
		{"couverts minimum à 0", Settings{MinPartySize: 0}, ErrMinPartySizeInvalid},
		{"délai négatif", Settings{MinPartySize: 1, FreeCancellationHours: -1}, ErrFreeCancellationInvalid},
		{"délai au-delà d'une semaine", Settings{MinPartySize: 1, FreeCancellationHours: 169}, ErrFreeCancellationInvalid},
		{"sans délai gratuit", Settings{Enabled: true, AmountPerPersonCents: intPtr(100), MinPartySize: 1, FreeCancellationHours: 0}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := validateSettings(c.st); !errors.Is(got, c.want) {
				t.Errorf("validateSettings = %v, want %v", got, c.want)
			}
		})
	}
}
