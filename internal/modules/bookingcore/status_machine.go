package bookingcore

import "fmt"

const (
	StatusPending   = "pending"
	StatusConfirmed = "confirmed"
	StatusSeated    = "seated"
	StatusCompleted = "completed"
	StatusCancelled = "cancelled"
	StatusNoShow    = "no_show"
	StatusDenied    = "denied"
	// StatusAwaitingGuarantee : réservation en ligne qui attend la carte de
	// son empreinte bancaire (docs/reservation-empreinte.md §3.2). Occupe le
	// créneau, invisible du personnel ; confirmée (ou en attente) quand la
	// carte est enregistrée, annulée si le client abandonne.
	StatusAwaitingGuarantee = "awaiting_guarantee"
)

// validStatuses énumère les seules valeurs acceptées en insertion. Utilisé
// par bookingcore.CreateBooking pour rejeter au plus tôt un statut vide ou
// non normalisé, avant qu'il n'atteigne le SQL (cf. status="" historique :
// un appelant qui oublie de fournir/normaliser le statut ne doit plus
// pouvoir écrire une valeur silencieusement invalide).
var validStatuses = map[string]bool{
	StatusPending:   true,
	StatusConfirmed: true,
	StatusSeated:    true,
	StatusCompleted: true,
	StatusCancelled: true,
	StatusNoShow:    true,
	StatusDenied:    true,

	StatusAwaitingGuarantee: true,
}

// IsValidStatus indique si status correspond à l'une des valeurs cible de
// l'enum ci-dessus (post-normalisation : les alias legacy ne sont pas
// valides tels quels, l'appelant doit passer par NormalizeLegacyStatus
// d'abord).
func IsValidStatus(status string) bool {
	return validStatuses[status]
}

// NormalizeLegacyStatus aligne les valeurs historiques vers le vocabulaire
// cible. Les statuts deja normalises sont conserves tels quels.
func NormalizeLegacyStatus(status string) string {
	switch status {
	case "PENDING_APPROVAL":
		return StatusPending
	case "ACCEPTED":
		return StatusConfirmed
	case "ORDER_OPEN":
		return StatusSeated
	case "0":
		return StatusCompleted
	case "CANCELED":
		return StatusCancelled
	case "DENIED":
		return StatusDenied
	default:
		return status
	}
}

// NormalizedStatusSQL : expression SQL du statut de column ramené au
// vocabulaire cible, miroir de NormalizeLegacyStatus (statistiques).
func NormalizedStatusSQL(column string) string {
	return `CASE ` + column + ` WHEN 'PENDING_APPROVAL' THEN 'pending' WHEN 'ACCEPTED' THEN 'confirmed'` +
		` WHEN 'ORDER_OPEN' THEN 'seated' WHEN '0' THEN 'completed' WHEN 'CANCELED' THEN 'cancelled'` +
		` WHEN 'DENIED' THEN 'denied' ELSE ` + column + ` END`
}

// ActiveStatusesSQL : liste SQL des statuts qui bloquent une table, miroir de
// IsActiveForConflict. Les écritures utilisent le vocabulaire cible depuis la
// migration 055 ; les alias historiques restent couverts (lignes écrites par
// un ancien client). Ne filtrer que sur les alias ne trouve plus aucune résa.
const ActiveStatusesSQL = StaffVisibleActiveStatusesSQL + `,'awaiting_guarantee'`

// StaffVisibleActiveStatusesSQL : ActiveStatusesSQL sans awaiting_guarantee,
// pour ce que voit le personnel (plan de salle, listes) : une réservation qui
// attend la carte de son client occupe le créneau mais n'apparaît pas.
const StaffVisibleActiveStatusesSQL = `'pending','confirmed','seated','PENDING_APPROVAL','ACCEPTED','ORDER_OPEN'`

func IsActiveForConflict(status string) bool {
	n := NormalizeLegacyStatus(status)
	return n == StatusPending || n == StatusConfirmed || n == StatusSeated || n == StatusAwaitingGuarantee
}

// CanTransition valide la machine a etats cible.
func CanTransition(from, to string) error {
	f := NormalizeLegacyStatus(from)
	t := NormalizeLegacyStatus(to)

	if f == t {
		return nil
	}

	allowed := map[string]map[string]bool{
		StatusPending: {
			StatusConfirmed: true,
			StatusDenied:    true,
		},
		StatusConfirmed: {
			StatusSeated:    true,
			StatusCancelled: true,
			StatusPending:   true,
			StatusNoShow:    true,
		},
		StatusSeated: {
			StatusCompleted: true,
			StatusCancelled: true,
			// Correction : clients notés installés à tort (commande d'un autre
			// groupe sur leur table…). NoShowBooking détache la commande.
			StatusNoShow: true,
		},
		// Client arrivé après avoir été noté absent : installé. Le
		// prélèvement automatique prévu est annulé
		// (docs/reservation-empreinte.md §19).
		StatusNoShow: {
			StatusSeated: true,
		},
		StatusAwaitingGuarantee: {
			StatusConfirmed: true,
			StatusPending:   true,
			StatusCancelled: true,
		},
	}

	if next, ok := allowed[f]; ok && next[t] {
		return nil
	}

	return fmt.Errorf("invalid_transition: %s -> %s", f, t)
}

// ResolveCancellationActor centralise la valeur canceled_by en fonction
// du contexte d'appel.
func ResolveCancellationActor(actor string, actorID string) string {
	switch actor {
	case "customer":
		return "CUSTOMER"
	case "system":
		return "SYSTEM"
	default:
		if actorID != "" {
			return actorID
		}
		return "SYSTEM"
	}
}
