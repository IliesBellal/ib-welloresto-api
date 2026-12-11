package diagnostics

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSafeError_MasksPersonalData(t *testing.T) {
	err := errors.New(`brevo API error (status 400): {"message":"invalid email jean.dupont+test@exemple.fr", "to":"+33 6 12 34 56 78"}`)
	got := SafeError(err)
	for _, leaked := range []string{"jean.dupont", "exemple.fr", "12 34 56"} {
		if strings.Contains(got, leaked) {
			t.Errorf("%q encore présent dans %q", leaked, got)
		}
	}
	if !strings.Contains(got, "[email]") || !strings.Contains(got, "[phone]") || !strings.Contains(got, "status 400") {
		t.Errorf("masquage inattendu : %q", got)
	}
}

func TestSafeError_TruncatesOnRuneBoundary(t *testing.T) {
	got := SafeError(errors.New(strings.Repeat("é", 400)))
	if !utf8.ValidString(got) {
		t.Fatalf("chaîne invalide après troncature : %q", got)
	}
	if len(got) > maxErrorLen+len("…") {
		t.Fatalf("longueur %d, attendu au plus %d", len(got), maxErrorLen+len("…"))
	}
}

func TestSafeError_Nil(t *testing.T) {
	if got := SafeError(nil); got != "" {
		t.Fatalf("SafeError(nil) = %q", got)
	}
}
