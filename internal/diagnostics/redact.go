package diagnostics

import (
	"regexp"
	"unicode/utf8"
)

const maxErrorLen = 300

var (
	emailPattern = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	// Numéros de téléphone : un + facultatif suivi d'au moins 8 chiffres,
	// séparés ou non par des espaces, points ou tirets.
	phonePattern = regexp.MustCompile(`\+?\d(?:[ .\-]?\d){7,}`)
)

// SafeError rend le message d'une erreur utilisable dans Data : adresses
// e-mail et numéros de téléphone masqués, longueur limitée à 300 caractères.
// Un service externe peut recopier le destinataire dans son message d'erreur ;
// diagnostic_events ne doit jamais contenir de donnée personnelle.
func SafeError(err error) string {
	if err == nil {
		return ""
	}
	s := emailPattern.ReplaceAllString(err.Error(), "[email]")
	s = phonePattern.ReplaceAllString(s, "[phone]")
	if len(s) > maxErrorLen {
		cut := maxErrorLen
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
}
