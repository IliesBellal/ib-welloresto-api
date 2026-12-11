package mailer

import (
	"fmt"
	"sort"
	"strings"
)

// OpsAlertData est l'e-mail d'alerte envoyé à l'équipe WelloResto
// (OPS_ALERT_EMAIL) quand des erreurs sont enregistrées dans
// diagnostic_events (docs/robustesse-alertes.md, A3). Jamais de donnée
// personnelle de client final.
type OpsAlertData struct {
	Env    string // valeur de ENV : prod, staging, local…
	Groups []OpsAlertGroup
	// Groupes non détaillés (au-delà de la limite de l'e-mail) et leurs
	// événements.
	HiddenGroups int
	HiddenEvents int
}

// OpsAlertGroup regroupe les événements d'un même type pour un même
// établissement.
type OpsAlertGroup struct {
	Kind         string
	MerchantID   string // vide : hors établissement
	MerchantName string // vide si introuvable
	Occurrences  int
	FirstAt      string // heure de Paris, déjà formatée
	LastAt       string
	SubjectType  string // exemple : premier événement du groupe
	SubjectID    string
	Sample       string // data de l'exemple, JSON tronqué
}

// Total renvoie le nombre d'événements de l'alerte.
func (d OpsAlertData) Total() int {
	total := d.HiddenEvents
	for _, g := range d.Groups {
		total += g.Occurrences
	}
	return total
}

// Merchant renvoie le libellé de l'établissement du groupe.
func (g OpsAlertGroup) Merchant() string {
	switch {
	case g.MerchantID == "":
		return "—"
	case g.MerchantName == "":
		return g.MerchantID
	default:
		return g.MerchantName + " (" + g.MerchantID + ")"
	}
}

// Subject renvoie l'objet de l'e-mail :
// « [WelloResto · prod] 3 alertes — stripe_async_failed, email_send_failed… »
// (types par nombre d'événements décroissant, 3 au plus).
func (d OpsAlertData) Subject() string {
	env := strings.TrimSpace(d.Env)
	if env == "" {
		env = "local"
	}

	byKind := map[string]int{}
	for _, g := range d.Groups {
		byKind[g.Kind] += g.Occurrences
	}
	kinds := make([]string, 0, len(byKind))
	for k := range byKind {
		kinds = append(kinds, k)
	}
	sort.Slice(kinds, func(i, j int) bool {
		if byKind[kinds[i]] != byKind[kinds[j]] {
			return byKind[kinds[i]] > byKind[kinds[j]]
		}
		return kinds[i] < kinds[j]
	})
	list := strings.Join(kinds[:min(3, len(kinds))], ", ")
	if len(kinds) > 3 {
		list += "…"
	}

	total := d.Total()
	noun := "alertes"
	if total == 1 {
		noun = "alerte"
	}
	return fmt.Sprintf("[WelloResto · %s] %d %s — %s", env, total, noun, list)
}
