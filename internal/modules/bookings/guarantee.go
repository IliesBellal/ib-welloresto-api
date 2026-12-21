package bookings

import (
	"context"
	"strconv"
	"strings"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/modules/bookingcomm"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/modules/notification"
	"welloresto-api/internal/safego"

	"go.uber.org/zap"
)

// Empreinte bancaire des réservations (docs/reservation-empreinte.md) : ce que
// le module bookingguarantee demande aux réservations, et ce qu'il veut savoir
// de leurs changements.

// GuaranteeSync : le module d'empreinte relit la réservation après un
// changement (statut, date, couverts) pour libérer la carte ou suivre la
// réservation (§9.1). Optionnel.
type GuaranteeSync interface {
	SyncBooking(ctx context.Context, merchantID, bookingID, source, actor string)
}

// SetGuaranteeSync branche le module d'empreinte.
func (s *BookingsService) SetGuaranteeSync(g GuaranteeSync) {
	s.guarantee = g
}

// syncGuarantee : après le COMMIT, sans retarder la réponse au personnel. Un
// échec (Stripe injoignable) laisse l'empreinte telle quelle : la tâche de
// rattrapage la libère plus tard.
func (s *BookingsService) syncGuarantee(ctx context.Context, merchantID, bookingID, actor string) {
	g := s.guarantee
	if g == nil {
		return
	}
	source := bookingevents.StaffSource(ctx)
	safego.Go("booking-guarantee-sync", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		g.SyncBooking(ctx, merchantID, bookingID, source, actor)
	})
}

// attachGuaranteeStatuses ajoute aux réservations listées le statut de leur
// empreinte. Requête à part : un échec laisse la liste sans pastilles, il ne
// la fait jamais échouer.
func (s *BookingsService) attachGuaranteeStatuses(ctx context.Context, merchantID string, items []BookingListItem) {
	if len(items) == 0 {
		return
	}
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.BookingID)
	}
	statuses, err := s.repo.GuaranteeStatuses(ctx, merchantID, ids)
	if err != nil {
		if s.log != nil {
			s.log.Warn("booking list guarantee statuses failed", zap.String("merchant_id", merchantID), zap.Error(err))
		}
		return
	}
	for i := range items {
		items[i].GuaranteeStatus = statuses[items[i].BookingID]
	}
}

// GuaranteeStatuses : statut de l'empreinte de chaque réservation, par
// identifiant de réservation (absente = pas d'empreinte).
func (r *BookingsRepository) GuaranteeStatuses(ctx context.Context, merchantID string, bookingIDs []string) (map[string]string, error) {
	out := map[string]string{}
	args := []interface{}{merchantID}
	placeholders := make([]string, 0, len(bookingIDs))
	for _, id := range bookingIDs {
		n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64)
		if err != nil {
			continue
		}
		placeholders = append(placeholders, "?")
		args = append(args, n)
	}
	if len(placeholders) == 0 {
		return out, nil
	}
	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, `
		SELECT CAST(booking_id AS TEXT), status
		FROM booking_guarantees
		WHERE merchant_id = ? AND booking_id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, status string
		if err := rows.Scan(&id, &status); err != nil {
			return nil, err
		}
		out[id] = status
	}
	return out, rows.Err()
}

// ResolveAwaitingGuarantee : la réservation qui attendait la carte de son
// client devient confirmée (acceptation automatique) ou en attente
// d'acceptation. changed=false si elle n'attendait plus (déjà traitée).
func (s *BookingsService) ResolveAwaitingGuarantee(ctx context.Context, merchantID, bookingID string) (status string, changed bool, err error) {
	status = bookingcore.StatusPending
	if settings, serr := s.repo.GetBookingSettings(ctx, merchantID); serr == nil && settings != nil && settings.AutoAcceptReserveBookings {
		status = bookingcore.StatusConfirmed
	}
	res, err := dbx.GetDB(ctx, s.db).ExecContext(ctx, `
		UPDATE bookings SET status = ?
		WHERE booking_id = ? AND merchant_id = ? AND status = ?`,
		status, bookingID, merchantID, bookingcore.StatusAwaitingGuarantee)
	if err != nil {
		return "", false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return "", false, err
	}
	if n == 1 && status == bookingcore.StatusConfirmed {
		// Acceptation automatique, une fois la carte enregistrée.
		s.logEvent(ctx, bookingevents.Event{
			MerchantID: merchantID,
			BookingID:  bookingID,
			EventType:  bookingevents.TypeBookingAccepted,
			Source:     bookingevents.SourceSystem,
			Metadata:   map[string]interface{}{"previous_status": bookingcore.StatusAwaitingGuarantee, "auto": true},
		})
	}
	if n == 1 {
		// Mode « tables » : placée à sa confirmation (docs/reservation-tables.md §6.1).
		bookingcore.PlaceBooking(ctx, s.db, merchantID, bookingID)
	}
	return status, n == 1, nil
}

// CancelAbandonedGuarantee : le client n'a pas enregistré sa carte, la
// réservation est annulée et le créneau libéré (§5.4). Aucun message au
// client : il n'a jamais reçu de confirmation. changed=false si elle
// n'attendait plus.
func (s *BookingsService) CancelAbandonedGuarantee(ctx context.Context, merchantID, bookingID string) (bool, error) {
	res, err := dbx.GetDB(ctx, s.db).ExecContext(ctx, `
		UPDATE bookings
		SET status = ?, cancelled_by = ?, deletion_date = `+dbx.UTCNow()+`
		WHERE booking_id = ? AND merchant_id = ? AND status = ?`,
		bookingcore.StatusCancelled, bookingcore.ResolveCancellationActor("system", ""),
		bookingID, merchantID, bookingcore.StatusAwaitingGuarantee)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return false, err
	}
	if s.events != nil {
		if err := s.events.Log(ctx, bookingevents.Event{
			MerchantID: merchantID,
			BookingID:  bookingID,
			EventType:  bookingevents.TypeBookingCancelled,
			Source:     bookingevents.SourceSystem,
			Metadata:   map[string]interface{}{"reason": "guarantee_abandoned"},
		}); err != nil && s.log != nil {
			s.log.Warn("booking guarantee abandon event log failed", zap.Error(err))
		}
	}
	s.broadcastBookingsUpdated(merchantID)
	return true, nil
}

// GuaranteeConfirmation : bloc « Empreinte bancaire » ajouté à la
// confirmation envoyée au client.
type GuaranteeConfirmation struct {
	PolicyText string
	Card       string // « Visa •••• 4242 »
}

// NotifyGuaranteeResolved prévient la caisse de la nouvelle réservation (elle
// devient visible) et, si elle est confirmée, envoie la confirmation au
// client avec le bloc de l'empreinte (vide : confirmation habituelle).
func (s *BookingsService) NotifyGuaranteeResolved(ctx context.Context, merchantID, bookingID string, g GuaranteeConfirmation) {
	s.notifyPOS(merchantID, bookingID, notification.NotificationTypeNewBooking)
	s.broadcastBookingsUpdated(merchantID)
	booking, err := s.repo.GetBookingByID(ctx, merchantID, bookingID)
	if err != nil || booking == nil {
		if s.log != nil {
			s.log.Warn("booking guarantee: confirmation not sent, booking unreadable", zap.String("booking_id", bookingID), zap.Error(err))
		}
		return
	}
	if bookingcore.NormalizeLegacyStatus(booking.Status) != bookingcore.StatusConfirmed {
		return
	}
	s.notifyBookingMessage(ctx, merchantID, booking, func(ctx context.Context, m bookingcomm.BookingMessage) {
		m.GuaranteePolicy = g.PolicyText
		m.GuaranteeCard = g.Card
		s.comm.SendConfirmation(ctx, m)
	})
}

// NotifyBookingChanged : la caisse relit la réservation (empreinte prélevée,
// libérée...).
func (s *BookingsService) NotifyBookingChanged(merchantID, bookingID string) {
	s.notifyPOS(merchantID, bookingID, notification.NotificationTypeUpdateBooking)
}

// NotifyGuaranteeChargeFailed : le prélèvement automatique des frais a été
// refusé, la caisse affiche une alerte (docs/reservation-empreinte.md §19).
func (s *BookingsService) NotifyGuaranteeChargeFailed(merchantID, bookingID string) {
	s.notifyPOS(merchantID, bookingID, notification.NotificationTypeBookingGuaranteeFailed)
}
