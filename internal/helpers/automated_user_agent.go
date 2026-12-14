package helpers

import "regexp"

// automatedUserAgent : robots d'indexation et clients HTTP sans navigateur,
// écartés de la mesure d'audience (ScanNOrder, réservation). Volontairement
// étroit — un faux positif perd une statistique, un faux négatif n'en coûte
// qu'une ligne. « \bbot » ne retient pas « Cubot » ; un User-Agent vide est
// accepté (certains outils de confidentialité le suppriment).
var automatedUserAgent = regexp.MustCompile(`(?i)(\bbot\b|[a-z]bot[/-]|crawler|spider|slurp|headless|lighthouse|pagespeed|\bcurl/|\bwget/|python-requests|python-urllib|go-http-client|java/\d|libwww-perl|httpclient)`)

// IsAutomatedUserAgent : vrai pour un robot ou un client HTTP sans navigateur.
func IsAutomatedUserAgent(ua string) bool {
	return ua != "" && automatedUserAgent.MatchString(ua)
}
