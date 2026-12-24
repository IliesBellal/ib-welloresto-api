// Package smsbilling facture aux établissements leur consommation SMS du mois
// écoulé, sur leur facture d'abonnement Stripe : une ligne « SMS <mois> »,
// prélevée avec l'abonnement (docs/sms-facturation.md).
package smsbilling

import "time"

// Month est la consommation SMS d'un établissement sur un mois, à facturer.
type Month struct {
	MerchantID  string
	Month       time.Time // premier jour du mois, UTC
	Segments    int       // segments facturés par Brevo
	AmountCents int64     // HT : segments × prix unitaire de l'établissement

	StripeCustomerID     string
	StripeSubscriptionID string
	// Billable : abonnement Stripe mensuel actif (ou en impayé), client connu.
	// Sinon le mois attend un passage suivant.
	Billable bool
}

// Result résume un passage de facturation.
type Result struct {
	Billed   int   // lignes créées (ou retrouvées) chez Stripe et notées
	Amount   int64 // total facturé, centimes HT
	Deferred int   // mois en attente d'un abonnement facturable
	Excluded int   // mois d'établissements jamais facturés
	Failed   int   // erreurs, retentées au passage suivant
}

// Line est ce qu'un passage facturerait (aperçu, cmd/sms_billing).
type Line struct {
	Month
	Description string
	Excluded    bool
}

var frenchMonths = [...]string{"janvier", "février", "mars", "avril", "mai", "juin",
	"juillet", "août", "septembre", "octobre", "novembre", "décembre"}

// Description : libellé de la ligne sur la facture, sans détail
// (« SMS décembre 2026 »).
func Description(month time.Time) string {
	return "SMS " + frenchMonths[month.Month()-1] + " " + month.Format("2006")
}

// billingKey identifie la ligne d'un mois chez Stripe (clé d'idempotence et
// metadata) : jamais deux lignes pour le même établissement et le même mois.
func billingKey(m Month) string {
	return "sms-" + m.MerchantID + "-" + m.Month.Format("2006-01")
}
