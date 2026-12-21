package sms

import (
	"strings"
	"testing"
)

func TestSegments(t *testing.T) {
	cases := []struct {
		name    string
		message string
		want    int
	}{
		{"empty", "", 1},
		{"gsm short", "Bonjour, votre table est prête.", 1},
		{"gsm 160", strings.Repeat("a", 160), 1},
		{"gsm 161", strings.Repeat("a", 161), 2},
		{"gsm 306", strings.Repeat("a", 306), 2},
		{"gsm 307", strings.Repeat("a", 307), 3},
		{"gsm accents of the basic alphabet", strings.Repeat("é", 160), 1},
		{"extended chars count double", strings.Repeat("€", 80), 1},
		{"extended chars count double, 81", strings.Repeat("€", 81), 2},
		// 152 « a » + « € » : le caractère étendu (2 septets) ne tient plus
		// dans le premier segment de 153 et passe au suivant.
		{"extended char never split", strings.Repeat("a", 152) + "€" + strings.Repeat("a", 10), 2},
		{"ucs2 because of ê", strings.Repeat("a", 69) + "ê", 1},
		{"ucs2 71", strings.Repeat("a", 70) + "ê", 2},
		{"ucs2 134", strings.Repeat("ê", 134), 2},
		{"ucs2 135", strings.Repeat("ê", 135), 3},
		{"emoji counts two UTF-16 units", strings.Repeat("😀", 35), 1},
		{"emoji 36", strings.Repeat("😀", 36), 2},
	}
	for _, tc := range cases {
		if got := Segments(tc.message); got != tc.want {
			t.Errorf("%s: Segments() = %d, want %d", tc.name, got, tc.want)
		}
	}
}
