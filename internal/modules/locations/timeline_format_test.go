package locations

import "testing"

// Les réservations sont des timestamptz : selon le fuseau de la session,
// Postgres rend l'instant avec un décalage. La chronologie du plan de salle
// doit toujours l'exposer en UTC (« Z »).
func TestNaiveUTCToRFC3339(t *testing.T) {
	cases := map[string]string{
		"2026-08-20 21:30:00":       "2026-08-20T21:30:00Z",
		"2026-08-20T21:30:00Z":      "2026-08-20T21:30:00Z",
		"2026-08-20T23:30:00+02:00": "2026-08-20T21:30:00Z",
		"2026-01-05T09:00:00-05:00": "2026-01-05T14:00:00Z",
		"pas une date":              "pas une date",
		"":                          "",
	}
	for in, want := range cases {
		if got := naiveUTCToRFC3339(in); got != want {
			t.Errorf("naiveUTCToRFC3339(%q) = %q, want %q", in, got, want)
		}
	}
}

// Un identifiant d'établissement non numérique ne correspond à aucun
// établissement : valeurs par défaut, sans interroger la base (la conversion
// SQL d'un texte en entier faisait échouer toute la liste, 22P02).
func TestTimelineSettings_NonNumericMerchantUsesDefaults(t *testing.T) {
	r := &LocationsRepository{} // base absente : toute requête ferait paniquer
	for _, id := range []string{"itest-loc-m1", "", "  ", "12abc"} {
		tz, dur, err := r.timelineSettings(t.Context(), id)
		if err != nil || tz != "Europe/Paris" || dur != 90 {
			t.Errorf("timelineSettings(%q) = %q, %d, %v; want Europe/Paris, 90, nil", id, tz, dur, err)
		}
	}
}
