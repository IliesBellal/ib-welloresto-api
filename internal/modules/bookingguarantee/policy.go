package bookingguarantee

import (
	"fmt"

	"welloresto-api/internal/infrastructure/mailer"
)

// Textes affichés au client et au personnel. Une seule langue aujourd'hui ;
// une autre langue = une autre valeur de policyTexts (lot D, décision du
// 2026-12-11 : code prêt pour d'autres langues, français seulement).
type policyTexts struct {
	// lead : début de phrase, selon qu'il existe un délai d'annulation gratuite.
	leadNoShow, leadLate string
	// amount : « des frais de %s par personne (%s pour %d personnes) ».
	amountOne, amountMany string
	tail                  string
	// autoCharge : phrase ajoutée quand le prélèvement est automatique
	// (§19), « %d » = AutoChargeDelayDays.
	autoCharge                     string
	today                          string
	feeNoShow, feeLateCancellation string
}

var frTexts = policyTexts{
	leadNoShow:          "En cas d'absence",
	leadLate:            "En cas d'absence ou d'annulation moins de %d h avant votre réservation",
	amountOne:           "des frais de %s",
	amountMany:          "des frais de %s par personne (%s pour %d personnes)",
	tail:                "pourront être prélevés sur cette carte, au plus tard 7 jours après la date de la réservation.",
	autoCharge:          " Sans geste du restaurant, ils le seront automatiquement %d jours après cette date, après un e-mail pour vous prévenir.",
	today:               " Aucun montant n'est prélevé aujourd'hui.",
	feeNoShow:           "Frais de non-présentation",
	feeLateCancellation: "Frais d'annulation tardive",
}

// PolicyText : texte de la politique accepté par le client (§4.1). Généré,
// jamais saisi : le texte enregistré dans booking_guarantees.policy_text est
// celui qui a été affiché (D14). autoCharge : il annonce le prélèvement
// automatique (§19).
func PolicyText(amountPerPersonCents, freeCancellationHours, partySize int, autoCharge bool) string {
	t := frTexts
	lead := t.leadNoShow
	if freeCancellationHours > 0 {
		lead = fmt.Sprintf(t.leadLate, freeCancellationHours)
	}
	perPerson := mailer.FormatEuros(int64(amountPerPersonCents))
	amount := fmt.Sprintf(t.amountOne, perPerson)
	if partySize > 1 {
		total := mailer.FormatEuros(int64(amountPerPersonCents) * int64(partySize))
		amount = fmt.Sprintf(t.amountMany, perPerson, total, partySize)
	}
	text := lead + ", " + amount + " " + t.tail
	if autoCharge {
		text += fmt.Sprintf(t.autoCharge, AutoChargeDelayDays)
	}
	return text + t.today
}

// FeeLabel : libellé du frais prélevé, figé dans la tentative et repris sur la
// commande de frais et le ticket (D12).
func FeeLabel(lateCancellation bool) string {
	if lateCancellation {
		return frTexts.feeLateCancellation
	}
	return frTexts.feeNoShow
}

// declineMessages : messages pour le personnel des refus courants (§7.2).
// Code inconnu : message générique.
var declineMessages = map[string]string{
	"insufficient_funds":      "Fonds insuffisants sur la carte du client.",
	"expired_card":            "La carte du client a expiré.",
	"card_declined":           "La carte du client a été refusée.",
	"generic_decline":         "La carte du client a été refusée.",
	"do_not_honor":            "La carte du client a été refusée par sa banque.",
	"lost_card":               "La carte du client a été déclarée perdue.",
	"stolen_card":             "La carte du client a été déclarée volée.",
	"incorrect_cvc":           "La carte du client a été refusée (code de sécurité).",
	"processing_error":        "La banque du client n'a pas pu traiter le paiement. Réessayez plus tard.",
	"authentication_required": "La banque du client demande une validation : envoyez-lui un lien de paiement.",
}

// DeclineMessage : message en français d'un code de refus Stripe.
func DeclineMessage(code string) string {
	if m, ok := declineMessages[code]; ok {
		return m
	}
	return "La carte du client a été refusée."
}
