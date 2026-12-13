package bookingguarantee

import (
	"strings"
	"testing"
)

// mailer.FormatEuros sépare les milliers et le symbole par une espace
// insécable fine (U+202F) : on la normalise pour lire les attentes.
func plain(s string) string {
	return strings.NewReplacer(" ", " ", " ", " ").Replace(s)
}

func TestPolicyText(t *testing.T) {
	cases := []struct {
		name                 string
		amount, hours, party int
		want                 string
	}{
		{
			name: "délai gratuit, plusieurs personnes", amount: 2000, hours: 24, party: 4,
			want: "En cas d'absence ou d'annulation moins de 24 h avant votre réservation, des frais de 20,00 € par personne (80,00 € pour 4 personnes) pourront être prélevés sur cette carte, au plus tard 7 jours après la date de la réservation. Aucun montant n'est prélevé aujourd'hui.",
		},
		{
			name: "sans délai gratuit", amount: 1500, hours: 0, party: 2,
			want: "En cas d'absence, des frais de 15,00 € par personne (30,00 € pour 2 personnes) pourront être prélevés sur cette carte, au plus tard 7 jours après la date de la réservation. Aucun montant n'est prélevé aujourd'hui.",
		},
		{
			name: "une personne", amount: 2500, hours: 48, party: 1,
			want: "En cas d'absence ou d'annulation moins de 48 h avant votre réservation, des frais de 25,00 € pourront être prélevés sur cette carte, au plus tard 7 jours après la date de la réservation. Aucun montant n'est prélevé aujourd'hui.",
		},
		{
			name: "milliers", amount: 50000, hours: 24, party: 10,
			want: "En cas d'absence ou d'annulation moins de 24 h avant votre réservation, des frais de 500,00 € par personne (5 000,00 € pour 10 personnes) pourront être prélevés sur cette carte, au plus tard 7 jours après la date de la réservation. Aucun montant n'est prélevé aujourd'hui.",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := plain(PolicyText(c.amount, c.hours, c.party, false))
			if got != c.want {
				t.Errorf("PolicyText(%d, %d, %d)\n got: %s\nwant: %s", c.amount, c.hours, c.party, got, c.want)
			}
			if n := len([]rune(PolicyText(c.amount, c.hours, c.party, true))); n > 1200 {
				t.Errorf("texte de %d caractères, Stripe en accepte 1 200", n)
			}
		})
	}
}

func TestFeeLabel(t *testing.T) {
	if got := FeeLabel(false); got != "Frais de non-présentation" {
		t.Errorf("absence : %q", got)
	}
	if got := FeeLabel(true); got != "Frais d'annulation tardive" {
		t.Errorf("annulation tardive : %q", got)
	}
}

func TestDeclineMessage(t *testing.T) {
	if got := DeclineMessage("insufficient_funds"); !strings.Contains(got, "Fonds insuffisants") {
		t.Errorf("insufficient_funds : %q", got)
	}
	if got := DeclineMessage("code_inconnu"); got != "La carte du client a été refusée." {
		t.Errorf("code inconnu : %q", got)
	}
}

func TestPolicyTextAutoCharge(t *testing.T) {
	got := plain(PolicyText(2000, 24, 4, true))
	want := "En cas d'absence ou d'annulation moins de 24 h avant votre réservation, des frais de 20,00 € par personne (80,00 € pour 4 personnes) pourront être prélevés sur cette carte, au plus tard 7 jours après la date de la réservation. Sans geste du restaurant, ils le seront automatiquement 5 jours après cette date, après un e-mail pour vous prévenir. Aucun montant n'est prélevé aujourd'hui."
	if got != want {
		t.Errorf("PolicyText automatique\n got: %s\nwant: %s", got, want)
	}
}
