// Package bookingevents journalise les événements du cycle de vie des
// réservations et de la liste d'attente dans la table booking_events
// (migration 059). Il est volontairement minimal et partagé par les modules
// bookings et reservation pour éviter les imports croisés.
package bookingevents

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/models"
	"welloresto-api/internal/utils/dbutils"
)

// Types d'événements journalisés.
const (
	TypeNoShow            = "no_show"
	TypeWaitlistJoined    = "waitlist_joined"
	TypeWaitlistNotified  = "waitlist_notified"
	TypeWaitlistSeated    = "waitlist_seated"
	TypeWaitlistCancelled = "waitlist_cancelled"
	TypeWaitlistExpired   = "waitlist_expired"
	TypeSMSReconfirmed    = "sms_reconfirmed"
	TypeSMSCancelled      = "sms_cancelled"
	TypeBookingCancelled  = "booking_cancelled"
	TypeBookingModified   = "booking_modified"
	TypeBookingSeated     = "booking_seated"
	TypeBookingCompleted  = "booking_completed"
	TypeBookingReminder   = "booking_reminder_sent"
	// Cycle de vie complet (docs/reservation-tables-v2.md §2). Aucune donnée
	// personnelle du client dans les métadonnées : des identifiants et des
	// écarts seulement (le nom, le téléphone et l'e-mail vivent sur la fiche
	// client, anonymisée avec la réservation).
	//
	// booking_created : status, party_size, booking_date_from/to (UTC),
	// channel (staff, web, widget…), customer_id.
	TypeBookingCreated = "booking_created"
	// booking_accepted : demande acceptée (auto=true quand l'acceptation
	// automatique la confirme après l'enregistrement de la carte).
	TypeBookingAccepted = "booking_accepted"
	// booking_denied : demande refusée (deletion_reason_id).
	TypeBookingDenied = "booking_denied"
	// booking_tables_changed : tables choisies par le personnel
	// (from_location_ids, to_location_ids).
	TypeBookingTablesChanged = "booking_tables_changed"
	// booking_message_sent : message remis au prestataire (kind :
	// confirmation, reminder, modification, cancellation, reconfirmation ;
	// channel : email, sms). Jamais l'adresse ni le numéro.
	TypeBookingMessageSent = "booking_message_sent"

	// TypeOrderCustomerKept : la commande ouverte sur la table de la
	// réservation avait déjà un autre client, qui a été gardé.
	TypeOrderCustomerKept = "order_customer_kept"

	// Placement par table (docs/reservation-tables.md §6). Métadonnées :
	// tables (location_ids), combinaison (combination_id), groupe (party_size).
	TypeBookingAutoPlaced     = "booking_auto_placed"
	TypeBookingNeedsPlacement = "booking_needs_placement"
	// TypeBookingMoved : réservation placée automatiquement déplacée pour
	// faire de la place à une autre (docs/reservation-tables-v2.md §4) ;
	// metadata {from_location_ids, to_location_ids, for_booking_id}.
	TypeBookingMoved = "booking_moved"

	// Empreinte bancaire (docs/reservation-empreinte.md §11). Métadonnées :
	// montant, tentative, code de refus, commande de frais ; jamais de donnée
	// de carte autre que la marque et les 4 derniers chiffres.
	TypeGuaranteeRequested          = "guarantee_requested"
	TypeGuaranteeSaved              = "guarantee_saved"
	TypeGuaranteeUnavailable        = "guarantee_unavailable"
	TypeGuaranteeChargeAttempted    = "guarantee_charge_attempted"
	TypeGuaranteeCharged            = "guarantee_charged"
	TypeGuaranteeChargeFailed       = "guarantee_charge_failed"
	TypeGuaranteePaymentLinkSent    = "guarantee_payment_link_sent"
	TypeGuaranteeReleased           = "guarantee_released"
	TypeGuaranteeExpired            = "guarantee_expired"
	TypeGuaranteeRefundRequested    = "guarantee_refund_requested"
	TypeGuaranteeRefunded           = "guarantee_refunded"
	TypeGuaranteeDisputed           = "guarantee_disputed"
	TypeGuaranteeDisputeClosed      = "guarantee_dispute_closed"
	TypeGuaranteeReceiptEmailFailed = "guarantee_receipt_email_failed"
	TypeGuaranteeLateCancellation   = "guarantee_late_cancellation"
	// Prélèvement automatique (§19) : prévu (heure, montant), retiré (motif).
	TypeGuaranteeAutoChargeScheduled = "guarantee_auto_charge_scheduled"
	TypeGuaranteeAutoChargeCancelled = "guarantee_auto_charge_cancelled"
)

// Sources d'un événement.
const (
	SourcePOS    = "pos"
	SourceSystem = "system"
	SourceSMS    = "sms"
	SourcePublic = "public"
	// SourceBackoffice : action du personnel depuis le back-office (empreinte
	// bancaire) ; SourcePOS reste la caisse.
	SourceBackoffice = "backoffice"
)

// StaffSource : source d'une action du personnel, d'après l'en-tête
// X-App-Source de la requête (le back-office envoie « backoffice », la caisse
// rien).
func StaffSource(ctx context.Context) string {
	if v, _ := ctx.Value(models.ContextAppSource).(string); strings.EqualFold(strings.TrimSpace(v), SourceBackoffice) {
		return SourceBackoffice
	}
	return SourcePOS
}

// Event décrit une entrée du journal. BookingID et WaitlistID sont optionnels
// (l'un ou l'autre selon le contexte). Metadata est sérialisé en JSON.
type Event struct {
	MerchantID string
	BookingID  string // "" => NULL ; sinon converti en INT (bookings.booking_id)
	WaitlistID string // "" => NULL
	EventType  string
	Source     string
	Actor      string
	Metadata   map[string]interface{}
}

// Repository écrit dans booking_events.
type Repository struct {
	database *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{database: db}
}

// Log insère un événement. Best-effort côté appelant : l'erreur est retournée
// mais ne doit pas faire échouer l'action métier principale. Dans une
// transaction, l'insertion passe par un point de sauvegarde : un échec (table
// absente, valeur refusée) ne rend pas la transaction de l'appelant
// inutilisable sous Postgres.
func (r *Repository) Log(ctx context.Context, e Event) error {
	db := dbx.GetDB(ctx, r.database)

	var bookingID interface{}
	if strings.TrimSpace(e.BookingID) != "" {
		if n, err := strconv.ParseInt(strings.TrimSpace(e.BookingID), 10, 64); err == nil {
			bookingID = n
		}
	}

	var waitlistID interface{}
	if strings.TrimSpace(e.WaitlistID) != "" {
		waitlistID = strings.TrimSpace(e.WaitlistID)
	}

	var actor interface{}
	if strings.TrimSpace(e.Actor) != "" {
		actor = strings.TrimSpace(e.Actor)
	}

	var source interface{}
	if strings.TrimSpace(e.Source) != "" {
		source = strings.TrimSpace(e.Source)
	}

	var metadata interface{}
	if len(e.Metadata) > 0 {
		if raw, err := json.Marshal(e.Metadata); err == nil {
			metadata = string(raw)
		}
	}

	sctx := dbutils.WithSavepoints(ctx)
	return dbutils.Isolated(sctx, func() error {
		_, err := db.ExecContext(sctx, `
		INSERT INTO booking_events (
			id, merchant_id, booking_id, waitlist_id, event_type, source, actor, metadata
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`,
			helpers.GeneratePrefixedID("bev"),
			e.MerchantID,
			bookingID,
			waitlistID,
			e.EventType,
			source,
			actor,
			metadata,
		)
		return err
	})
}
