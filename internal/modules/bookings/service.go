package bookings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"welloresto-api/internal/infrastructure/mailer"
	"welloresto-api/internal/infrastructure/sms"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcomm"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/modules/notification"
	"welloresto-api/internal/utils/dbutils"

	"go.uber.org/zap"
)

var ErrHoursRequired = errors.New("hours_required")

type BookingsService struct {
	repo     *BookingsRepository
	db       *sql.DB // Ajout d'une référence à la DB pour les transactions
	mailer   mailer.Service
	sms      sms.Service
	events   *bookingevents.Repository
	notifier *notification.NotificationService
	comm     *bookingcomm.Service
	log      *zap.Logger
	// guarantee : empreinte bancaire, relue après chaque changement de la
	// réservation (guarantee.go). Optionnel.
	guarantee GuaranteeSync
}

func NewBookingsService(
	repo *BookingsRepository,
	db *sql.DB,
	mail mailer.Service,
	smsSvc sms.Service,
	events *bookingevents.Repository,
	notifier *notification.NotificationService,
	comm *bookingcomm.Service,
	log *zap.Logger,
) *BookingsService {
	return &BookingsService{repo: repo, db: db, mailer: mail, sms: smsSvc, events: events, notifier: notifier, comm: comm, log: log}
}

func (s *BookingsService) GetBookings(ctx context.Context, token string, req *BookingObjectRequest) ([]Booking, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	req.MerchantID = user.MerchantID

	return s.repo.GetBookings(ctx, req)
}

func (s *BookingsService) GetBookingByID(ctx context.Context, token, bookingID string) (*Booking, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	booking, err := s.repo.GetBookingByID(ctx, user.MerchantID, bookingID)
	if err != nil {
		return nil, err
	}
	s.attachSuggestedTables(ctx, user.MerchantID, booking)
	s.attachClosedTables(ctx, user.MerchantID, booking)
	return booking, nil
}

func (s *BookingsService) CreateBooking(ctx context.Context, req *BookingObjectRequest) (*Booking, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	req.MerchantID = user.MerchantID
	// created_by est dérivé de l'utilisateur authentifié, pas de la valeur
	// envoyée par le front (qui ne doit pas pouvoir l'usurper).
	req.CreatedBy = user.UserID

	// Variable pour stocker le résultat final hors de la closure
	var result *Booking

	// 2️⃣ Lancement de la transaction, sous le verrou de capacité de
	// l'établissement : une réservation en ligne simultanée relit les places
	// après celle-ci (docs/robustesse-alertes.md, A4).
	err = bookingcore.WithCapacityLock(ctx, s.db, req.MerchantID, func(txCtx context.Context) error {

		// Contrôle de conflit table × créneau : les affectations en collision
		// sont verrouillées (FOR UPDATE) jusqu'au commit/rollback.
		if len(req.Booking.Locations) > 0 {
			locationIDs := make([]string, 0, len(req.Booking.Locations))
			for _, loc := range req.Booking.Locations {
				locationIDs = append(locationIDs, loc.LocationID)
			}

			// Les dates stockées sont en UTC, le créneau reçu en heure du
			// marchand : sans conversion, le contrôle visait une autre heure.
			// (repo.CreateBooking convertit de son côté pour l'écriture.)
			startUTC, endUTC, err := s.toUTCWindow(txCtx, req.MerchantID, req.Booking.StartDate, req.Booking.EndDate)
			if err != nil {
				return err
			}
			conflicts, err := s.repo.FindConflictingBookings(
				txCtx, req.MerchantID, locationIDs,
				startUTC, endUTC, "",
			)
			if err != nil {
				return fmt.Errorf("repo.FindConflictingBookings failed: %w", err)
			}
			if len(conflicts) > 0 {
				return &TableConflictError{Conflicts: conflicts}
			}
		}

		// 3️⃣ Création du booking (utilise le txCtx pour propager la transaction)
		bookingID, err := s.repo.CreateBooking(txCtx, req)
		if err != nil {
			return fmt.Errorf("repo.CreateBooking failed: %w", err)
		}

		// Mode « tables » : réservation confirmée placée (ou « à placer »),
		// jamais refusée (docs/reservation-tables.md §5.3, §6.1).
		bookingcore.PlaceBooking(txCtx, s.db, req.MerchantID, bookingID)

		// 4️⃣ Rechargement du booking complet
		// On le fait à l'intérieur de la transaction pour être sûr de lire
		// ce qu'on vient d'écrire (isolation)
		result, err = s.repo.GetBookingByID(txCtx, req.MerchantID, bookingID)
		if err != nil {
			return fmt.Errorf("repo.GetBookingByID failed: %w", err)
		}

		return nil // Si tout est OK, RunInTx fera le Commit
	})

	// Si err != nil ici, RunInTx a déjà fait le Rollback
	if err != nil {
		return nil, err
	}

	s.broadcastBookingsUpdated(req.MerchantID)

	// 5️⃣ Envoi de la confirmation (hors transaction, effet de bord externe) si
	// la réservation créée par le staff est immédiatement confirmed.
	if bookingcore.NormalizeLegacyStatus(result.Status) == bookingcore.StatusConfirmed {
		s.notifyBookingMessage(ctx, req.MerchantID, result, s.comm.SendConfirmation)
	}

	return result, nil
}

func (s *BookingsService) AcceptBooking(ctx context.Context, token, bookingID string) (map[string]interface{}, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	booking, err := s.repo.GetBookingByID(ctx, user.MerchantID, bookingID)
	if err != nil {
		return nil, err
	}

	if err := bookingcore.CanTransition(booking.Status, bookingcore.StatusConfirmed); err != nil {
		return nil, models.ErrInvalidInput
	}
	// Capturé avant la bascule : CanTransition autorise le no-op
	// confirmed -> confirmed (f == t), qui ne doit pas redéclencher la
	// confirmation déjà envoyée lors du vrai passage pending -> confirmed.
	previousStatus := bookingcore.NormalizeLegacyStatus(booking.Status)

	// 1️⃣ Update booking state
	err = s.repo.SetBookingState(ctx, user.MerchantID, bookingID, bookingcore.StatusConfirmed)
	if err != nil {
		return nil, err
	}
	if previousStatus != bookingcore.StatusConfirmed {
		s.logStaffEvent(ctx, user.MerchantID, bookingID, user.UserID, bookingevents.TypeBookingAccepted,
			map[string]interface{}{"previous_status": previousStatus})
	}
	// Mode « tables » : placée à l'acceptation (docs/reservation-tables.md §6.1).
	bookingcore.PlaceBooking(ctx, s.db, user.MerchantID, bookingID)
	s.broadcastBookingsUpdated(user.MerchantID)

	// 2️⃣ Reload booking (fetchAndBuildBookings)
	booking, err = s.repo.GetBookingByID(ctx, user.MerchantID, bookingID)
	if err != nil {
		return nil, err
	}

	// 3️⃣ Confirmation au client (staff a accepté une demande pending) —
	// uniquement sur une vraie transition, pas sur le no-op déjà-confirmed.
	if previousStatus == bookingcore.StatusPending {
		s.notifyBookingMessage(ctx, user.MerchantID, booking, s.comm.SendConfirmation)
	}

	return map[string]interface{}{
		"status":  "1",
		"booking": booking,
	}, nil
}

func (s *BookingsService) DenyBooking(ctx context.Context, token, bookingID string, req *DenyBookingRequest) (map[string]interface{}, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	booking, err := s.repo.GetBookingByID(ctx, user.MerchantID, bookingID)
	if err != nil {
		return nil, err
	}

	if err := bookingcore.CanTransition(booking.Status, bookingcore.StatusDenied); err != nil {
		return nil, models.ErrInvalidInput
	}
	// Capturé avant la bascule : le no-op denied -> denied (f == t) ne doit
	// pas redéclencher l'annulation déjà envoyée lors du premier refus.
	previousStatus := bookingcore.NormalizeLegacyStatus(booking.Status)

	if req != nil && req.DeletionReasonID != nil {
		ok, err := s.repo.IsValidDeletionReason(ctx, *req.DeletionReasonID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, models.ErrInvalidInput
		}
	}

	err = s.repo.DenyBooking(ctx, user.MerchantID, bookingID, user.UserID, req)
	if err != nil {
		return nil, err
	}
	if previousStatus != bookingcore.StatusDenied {
		metadata := map[string]interface{}{"previous_status": previousStatus}
		if req != nil && req.DeletionReasonID != nil {
			metadata["deletion_reason_id"] = *req.DeletionReasonID
		}
		s.logStaffEvent(ctx, user.MerchantID, bookingID, user.UserID, bookingevents.TypeBookingDenied, metadata)
	}
	s.broadcastBookingsUpdated(user.MerchantID)
	s.syncGuarantee(ctx, user.MerchantID, bookingID, user.UserID)

	booking, err = s.repo.GetBookingByID(ctx, user.MerchantID, bookingID)
	if err != nil {
		return nil, err
	}

	// Le refus d'une demande pending vaut annulation côté client — uniquement
	// sur une vraie transition, pas sur le no-op déjà-denied.
	if previousStatus == bookingcore.StatusPending {
		s.notifyBookingMessage(ctx, user.MerchantID, booking, s.comm.SendCancellation)
	}

	return map[string]interface{}{
		"status":  "1",
		"booking": booking,
	}, nil
}

// CancelBooking annule staff une résa confirmed|seated. Distincte de
// DenyBooking, qui couvre uniquement les demandes pending (addendum §7.9).
func (s *BookingsService) CancelBooking(ctx context.Context, token, bookingID string, req *CancelBookingRequest) (map[string]interface{}, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	booking, err := s.repo.GetBookingByID(ctx, user.MerchantID, bookingID)
	if err != nil {
		return nil, err
	}

	if err := bookingcore.CanTransition(booking.Status, bookingcore.StatusCancelled); err != nil {
		return nil, models.ErrInvalidInput
	}
	// Capturé avant la bascule : CanTransition autorise le no-op
	// cancelled -> cancelled (f == t) — confirmed et seated sont tous deux
	// des origines valides pour une vraie annulation, donc on garde le
	// déclenchement sur "n'était pas déjà cancelled" plutôt que sur une
	// valeur d'origine unique.
	previousStatus := bookingcore.NormalizeLegacyStatus(booking.Status)

	if req != nil && req.DeletionReasonID != nil {
		ok, err := s.repo.IsValidDeletionReason(ctx, *req.DeletionReasonID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, models.ErrInvalidInput
		}
	}

	if err := s.repo.CancelBooking(ctx, user.MerchantID, bookingID, user.UserID, req); err != nil {
		return nil, err
	}
	// Annulation tardive (docs/reservation-empreinte.md §7.5) : les frais
	// restent prélevables sur l'empreinte. Requête à part : sans la colonne
	// (migration 239 absente), l'annulation elle-même passe.
	late := req != nil && req.Late != nil && *req.Late && previousStatus != bookingcore.StatusCancelled
	if late {
		if err := s.repo.SetLateCancellation(ctx, user.MerchantID, bookingID); err != nil && s.log != nil {
			s.log.Warn("booking late cancellation flag failed", zap.String("booking_id", bookingID), zap.Error(err))
		}
	}

	if s.events != nil && previousStatus != bookingcore.StatusCancelled {
		metadata := map[string]interface{}{"previous_status": previousStatus}
		if req != nil && req.DeletionReasonID != nil {
			metadata["deletion_reason_id"] = *req.DeletionReasonID
		}
		if late {
			metadata["late_cancellation"] = true
		}
		if err := s.events.Log(ctx, bookingevents.Event{
			MerchantID: user.MerchantID,
			BookingID:  bookingID,
			EventType:  bookingevents.TypeBookingCancelled,
			Source:     bookingevents.StaffSource(ctx),
			Actor:      user.UserID,
			Metadata:   metadata,
		}); err != nil && s.log != nil {
			s.log.Warn("booking cancel event log failed", zap.Error(err))
		}
	}

	s.notifyPOS(user.MerchantID, bookingID, notification.NotificationTypeUpdateBooking)
	s.syncGuarantee(ctx, user.MerchantID, bookingID, user.UserID)

	booking, err = s.repo.GetBookingByID(ctx, user.MerchantID, bookingID)
	if err != nil {
		return nil, err
	}

	// Annulation notifiée uniquement sur une vraie transition, pas sur le
	// no-op déjà-cancelled.
	if previousStatus != bookingcore.StatusCancelled {
		// La réservation est désormais cancelled : le statut d'avant dit si
		// elle était dans l'agenda du client (fichier .ics d'annulation).
		wasConfirmed := previousStatus == bookingcore.StatusConfirmed || previousStatus == bookingcore.StatusSeated
		s.notifyBookingMessage(ctx, user.MerchantID, booking, func(ctx context.Context, m bookingcomm.BookingMessage) {
			m.Confirmed = wasConfirmed
			s.comm.SendCancellation(ctx, m)
		})
	}

	return map[string]interface{}{
		"status":  "1",
		"booking": booking,
	}, nil
}

// bookingWallClockLayout : format des dates de résa échangées avec le POS et
// stockées en base.
const bookingWallClockLayout = "2006-01-02 15:04:05"

// toUTCWindow convertit un créneau reçu du POS — heure murale du marchand,
// la même que celle des créneaux de GET /bookings/availability — en UTC, la
// convention de stockage de booking_date_from/to. À faire une seule fois, à
// l'entrée du service : la création (bookingcore.CreateBooking), la
// replanification, la détection de conflits et le contrôle de capacité
// comparent tous à des dates UTC.
func (s *BookingsService) toUTCWindow(ctx context.Context, merchantID, from, to string) (string, string, error) {
	loc, err := s.repo.loadMerchantLocation(ctx, merchantID)
	if err != nil {
		return "", "", err
	}
	start, err := time.ParseInLocation(bookingWallClockLayout, strings.TrimSpace(from), loc)
	if err != nil {
		return "", "", models.ErrInvalidInput
	}
	end, err := time.ParseInLocation(bookingWallClockLayout, strings.TrimSpace(to), loc)
	if err != nil {
		return "", "", models.ErrInvalidInput
	}
	return start.UTC().Format(bookingWallClockLayout), end.UTC().Format(bookingWallClockLayout), nil
}

// RescheduleBooking modifie staff la date/heure (et éventuellement le nombre
// de couverts, la note et le client) d'une résa pending|confirmed, en
// revalidant la disponibilité via le moteur unifié (booking exclue de son
// propre calcul d'occupation). Les autres statuts (seated/completed/
// cancelled/denied/no_show) sont verrouillés côté staff.
//
// Le créneau reçu est l'heure murale du marchand (comme à la création) :
// il est converti en UTC avant tout contrôle et toute écriture. L'écrire tel
// quel le décalait de l'offset du fuseau (20h saisi → 21h affiché à Paris en
// hiver).
func (s *BookingsService) RescheduleBooking(ctx context.Context, token, bookingID string, req *RescheduleBookingRequest) (map[string]interface{}, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req == nil || strings.TrimSpace(req.BookingDateFrom) == "" || strings.TrimSpace(req.BookingDateTo) == "" {
		return nil, models.ErrInvalidInput
	}
	if req.PartySize != nil && *req.PartySize <= 0 {
		return nil, models.ErrInvalidInput
	}

	dateFromUTC, dateToUTC, err := s.toUTCWindow(ctx, user.MerchantID, req.BookingDateFrom, req.BookingDateTo)
	if err != nil {
		return nil, err
	}

	var newTables []string
	if req.LocationIDs != nil {
		if newTables, err = cleanTableIDs(*req.LocationIDs); err != nil {
			return nil, err
		}
	}

	var result *Booking
	tellCustomer := true
	// Verrou de capacité : le contrôle de places (CheckCapacityForWindow) et
	// le déplacement ne se croisent plus avec une autre réservation
	// (docs/robustesse-alertes.md, A4).
	err = bookingcore.WithCapacityLock(ctx, s.db, user.MerchantID, func(txCtx context.Context) error {
		booking, err := s.repo.GetBookingByID(txCtx, user.MerchantID, bookingID)
		if err != nil {
			return err
		}

		normalizedStatus := bookingcore.NormalizeLegacyStatus(booking.Status)
		if normalizedStatus != bookingcore.StatusPending && normalizedStatus != bookingcore.StatusConfirmed {
			return models.ErrInvalidInput
		}

		partySize := booking.PartySize
		if req.PartySize != nil {
			partySize = *req.PartySize
		}

		// Les tables attribuées automatiquement ne bloquent pas : revues après
		// le déplacement en mode « tables » (docs/reservation-tables.md §6.2),
		// rendues si elles sont prises en mode couverts. Celles du personnel
		// restent contrôlées.
		tableMode := bookingcore.ReadTableMode(txCtx, s.db, user.MerchantID) == bookingcore.TableModeTables
		locationIDs := make([]string, 0, len(booking.Locations))
		var autoIDs []string
		if req.LocationIDs != nil {
			if err := s.repo.requireTables(txCtx, user.MerchantID, newTables); err != nil {
				return err
			}
			locationIDs = newTables
		} else {
			for _, loc := range booking.Locations {
				if loc.AssignedBy == "auto" {
					autoIDs = append(autoIDs, loc.LocationID)
					continue
				}
				locationIDs = append(locationIDs, loc.LocationID)
			}
		}
		if len(locationIDs) > 0 {
			conflicts, err := s.repo.FindConflictingBookings(
				txCtx, user.MerchantID, locationIDs,
				dateFromUTC, dateToUTC, bookingID,
			)
			if err != nil {
				return err
			}
			if len(conflicts) > 0 {
				return &TableConflictError{Conflicts: conflicts}
			}
		}

		available, err := s.repo.CheckCapacityForWindow(txCtx, user.MerchantID, dateFromUTC, dateToUTC, partySize, bookingID)
		if err != nil {
			return err
		}
		if !available && !req.Force {
			return models.ErrSlotUnavailable
		}

		if err := s.repo.RescheduleBooking(txCtx, user.MerchantID, bookingID, dateFromUTC, dateToUTC, req.PartySize, req.Comment, req.Customer); err != nil {
			return err
		}
		if req.LocationIDs != nil {
			if err := s.repo.ReplaceBookingLocations(txCtx, user.MerchantID, bookingID, newTables); err != nil {
				return err
			}
		} else if !tableMode && len(autoIDs) > 0 {
			taken, err := s.repo.FindConflictingBookings(txCtx, user.MerchantID, autoIDs, dateFromUTC, dateToUTC, bookingID)
			if err != nil {
				return err
			}
			if len(taken) > 0 {
				if err := s.repo.ReplaceBookingLocations(txCtx, user.MerchantID, bookingID, locationIDs); err != nil {
					return err
				}
			}
		}
		bookingcore.PlaceBooking(txCtx, s.db, user.MerchantID, bookingID)

		result, err = s.repo.GetBookingByID(txCtx, user.MerchantID, bookingID)
		if err != nil {
			return err
		}
		// Une note, une durée ou une table changée ne regarde que l'équipe ; des
		// coordonnées corrigées renvoient le message au bon endroit.
		tellCustomer = booking.BookingDateFrom != result.BookingDateFrom || booking.PartySize != result.PartySize ||
			deref(booking.Customer.CustomerTel) != deref(result.Customer.CustomerTel) ||
			deref(booking.Customer.CustomerEmail) != deref(result.Customer.CustomerEmail)
		// Écarts avant / après (dates UTC, couverts, client, tables
		// replacées) ; la note n'est signalée que modifiée.
		if s.events != nil {
			metadata := bookingDiff(booking, result)
			if !available {
				metadata["over_capacity"] = true
			}
			if err := s.events.Log(txCtx, bookingevents.Event{
				MerchantID: user.MerchantID,
				BookingID:  bookingID,
				EventType:  bookingevents.TypeBookingModified,
				Source:     bookingevents.StaffSource(ctx),
				Actor:      user.UserID,
				Metadata:   metadata,
			}); err != nil && s.log != nil {
				s.log.Warn("booking reschedule event log failed", zap.Error(err))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.notifyPOS(user.MerchantID, bookingID, notification.NotificationTypeUpdateBooking)
	s.syncGuarantee(ctx, user.MerchantID, bookingID, user.UserID)
	if tellCustomer {
		s.notifyBookingMessage(ctx, user.MerchantID, result, s.comm.SendModification)
	}

	return map[string]interface{}{
		"status":  "1",
		"booking": result,
	}, nil
}

func (s *BookingsService) AssignBookingLocations(ctx context.Context, token, bookingID string, req *AssignBookingLocationsRequest) (*Booking, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, models.ErrInvalidInput
	}

	var result *Booking
	err = dbutils.RunInTx(ctx, s.db, func(txCtx context.Context) error {
		booking, err := s.repo.GetBookingByID(txCtx, user.MerchantID, bookingID)
		if err != nil {
			return err
		}

		locationIDs := make([]string, 0, len(req.Locations))
		for _, loc := range req.Locations {
			locationIDs = append(locationIDs, loc.LocationID)
		}

		// Booking.StartDate/EndDate ne sont pas remplis par le fetcher : la
		// fenêtre vient des timestamps (UTC) de la résa. Passer "" à Postgres
		// faisait échouer toute attribution d'au moins une table
		// (invalid input syntax for type timestamp).
		windowFrom, windowTo := bookingUTCWindow(booking)

		conflicts, err := s.repo.FindConflictingBookings(
			txCtx,
			user.MerchantID,
			locationIDs,
			windowFrom,
			windowTo,
			bookingID,
		)
		if err != nil {
			return err
		}
		if len(conflicts) > 0 {
			return &TableConflictError{Conflicts: conflicts}
		}

		if err := s.repo.ReplaceBookingLocations(txCtx, user.MerchantID, bookingID, locationIDs); err != nil {
			return err
		}
		// Choix du personnel (assigned_by = 'staff' par défaut) : plus « à
		// placer » ; toutes les tables retirées d'une réservation confirmée
		// en mode « tables » : à placer (docs/reservation-tables.md §6.3).
		needs := len(locationIDs) == 0 &&
			bookingcore.NormalizeLegacyStatus(booking.Status) == bookingcore.StatusConfirmed &&
			bookingcore.ReadTableMode(txCtx, s.db, user.MerchantID) == bookingcore.TableModeTables
		bookingcore.SetNeedsPlacement(txCtx, s.db, user.MerchantID, bookingID, needs)

		result, err = s.repo.GetBookingByID(txCtx, user.MerchantID, bookingID)
		if err != nil {
			return err
		}
		if from, to := bookingLocationIDs(booking), bookingLocationIDs(result); !sameIDs(from, to) {
			s.logStaffEvent(txCtx, user.MerchantID, bookingID, user.UserID, bookingevents.TypeBookingTablesChanged,
				map[string]interface{}{"from_location_ids": from, "to_location_ids": to})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.broadcastBookingsUpdated(user.MerchantID)

	return result, nil
}

// bookingUTCWindow renvoie le créneau [début, fin) d'une résa chargée par
// GetBookingByID, en UTC au format de la base. Sans booking_date_to (flux
// public legacy), la fin retombe sur la durée par défaut du marchand (90 min
// à défaut), même convention que bkgEndOfBooking.
func bookingUTCWindow(b *Booking) (string, string) {
	from := time.Unix(b.BookingDateFrom, 0).UTC()
	to := time.Unix(b.BookingDateTo, 0).UTC()
	if b.BookingDateTo == 0 || !to.After(from) {
		minutes := b.Merchant.DefaultBookingDuration
		if minutes <= 0 {
			minutes = 90
		}
		to = from.Add(time.Duration(minutes) * time.Minute)
	}
	return from.Format(bookingWallClockLayout), to.Format(bookingWallClockLayout)
}

func (s *BookingsService) GetBookingAvailability(ctx context.Context, token, date string) (*BookingAvailabilityResponse, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	return s.repo.GetBookingAvailability(ctx, user.MerchantID, date)
}

func (s *BookingsService) GetBookingSettings(ctx context.Context, token string) (*BookingSettings, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	settings, err := s.repo.GetBookingSettings(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}
	s.attachTableMode(ctx, user.MerchantID, settings)
	return settings, nil
}

func (s *BookingsService) PutBookingSettings(ctx context.Context, token string, req *PutBookingSettingsRequest) (*BookingSettings, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, models.ErrInvalidInput
	}

	if req.MinBookingNoticeMinutes < 0 {
		return nil, models.ErrInvalidInput
	}
	if req.MaxBookingHorizonDays < 1 {
		return nil, models.ErrInvalidInput
	}
	// Plus de surréservation (docs/reservation-tables-v2.md §3) : la valeur
	// reçue est ignorée, la capacité de chaque plage l'intègre (migration 251).
	req.OverbookingPercent = 0
	if req.ReserveMinimumPartySize > req.ReserveMaximumPartySize {
		return nil, models.ErrInvalidInput
	}
	if req.WaitlistMaxSize < 0 {
		return nil, models.ErrInvalidInput
	}
	if req.WaitlistSlotExpiryMinutes < 0 {
		return nil, models.ErrInvalidInput
	}
	tableMode, err := validTableMode(req.TableMode)
	if err != nil {
		return nil, err
	}
	fillMode, err := validFillMode(req.TableFillMode)
	if err != nil {
		return nil, err
	}

	if err := s.repo.UpsertBookingSettings(ctx, user.MerchantID, req); err != nil {
		return nil, err
	}

	// Mode « tables » (docs/reservation-tables.md §8), après les autres
	// réglages (la ligne existe alors forcément).
	if fillMode != "" {
		if err := s.repo.SetFillMode(ctx, user.MerchantID, fillMode); err != nil {
			return nil, err
		}
	}
	var activation *TableModeActivation
	if tableMode != "" {
		if activation, err = s.applyTableMode(ctx, user.MerchantID, tableMode); err != nil {
			return nil, err
		}
	}

	settings, err := s.repo.GetBookingSettings(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}
	s.attachTableMode(ctx, user.MerchantID, settings)
	settings.TableModeActivation = activation
	return settings, nil
}

func (s *BookingsService) ListBookingDurationRules(ctx context.Context, token string) ([]BookingDurationRule, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	return s.repo.ListBookingDurationRules(ctx, user.MerchantID)
}

func (s *BookingsService) CreateBookingDurationRule(ctx context.Context, token string, req CreateDurationRuleRequest) (*BookingDurationRule, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	if req.MinPartySize <= 0 || req.MaxPartySize <= 0 || req.DurationMinutes <= 0 || req.MinPartySize > req.MaxPartySize {
		return nil, models.ErrInvalidInput
	}

	rules, err := s.repo.ListBookingDurationRules(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}
	if hasRuleOverlap(rules, req.MinPartySize, req.MaxPartySize, "") {
		return nil, models.ErrInvalidInput
	}

	return s.repo.CreateBookingDurationRule(ctx, user.MerchantID, req)
}

func (s *BookingsService) UpdateBookingDurationRule(ctx context.Context, token, ruleID string, req PatchDurationRuleRequest) (*BookingDurationRule, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	existing, err := s.repo.GetBookingDurationRuleByID(ctx, user.MerchantID, ruleID)
	if err != nil {
		return nil, err
	}

	minPartySize := existing.MinPartySize
	maxPartySize := existing.MaxPartySize
	duration := existing.DurationMinutes

	if req.MinPartySize != nil {
		minPartySize = *req.MinPartySize
	}
	if req.MaxPartySize != nil {
		maxPartySize = *req.MaxPartySize
	}
	if req.DurationMinutes != nil {
		duration = *req.DurationMinutes
	}

	if minPartySize <= 0 || maxPartySize <= 0 || duration <= 0 || minPartySize > maxPartySize {
		return nil, models.ErrInvalidInput
	}

	rules, err := s.repo.ListBookingDurationRules(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}
	if hasRuleOverlap(rules, minPartySize, maxPartySize, ruleID) {
		return nil, models.ErrInvalidInput
	}

	return s.repo.UpdateBookingDurationRule(ctx, user.MerchantID, ruleID, req)
}

func (s *BookingsService) DeleteBookingDurationRule(ctx context.Context, token, ruleID string) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}

	return s.repo.DeleteBookingDurationRule(ctx, user.MerchantID, ruleID)
}

func (s *BookingsService) GetBookingHours(ctx context.Context, token string) ([]models.POSHoursOfOperation, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	return s.repo.ListBookingHours(ctx, user.MerchantID)
}

func (s *BookingsService) PutBookingHours(ctx context.Context, token string, req *PutBookingSettingsHoursRequest) ([]models.POSHoursOfOperation, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, models.ErrInvalidInput
	}
	if len(req.Hours) == 0 {
		if s.log != nil {
			s.log.Warn("rejecting empty booking hours payload", zap.String("merchant_id", user.MerchantID), zap.String("error", "hours_required"))
		}
		return nil, ErrHoursRequired
	}

	// Une plage peut arriver plusieurs fois (ancien écran : une ligne par jour
	// d'une plage du lundi au vendredi) : la dernière l'emporte, comme avant.
	byID := map[string]int{}
	items := make([]BookingWindowPatch, 0, len(req.Hours))
	skipped := 0
	for _, h := range req.Hours {
		h.ID = strings.TrimSpace(h.ID)
		if h.ID == "" {
			skipped++
			continue
		}
		if h.BookingCapacity != nil && *h.BookingCapacity < 0 {
			return nil, models.ErrInvalidInput
		}
		if i, ok := byID[h.ID]; ok {
			items[i] = h
			continue
		}
		byID[h.ID] = len(items)
		items = append(items, h)
	}
	if skipped > 0 && s.log != nil {
		s.log.Warn("booking hours: lines without id ignored (opening hours are edited in the opening hours screen)",
			zap.String("merchant_id", user.MerchantID), zap.Int("skipped", skipped))
	}

	if err := s.repo.UpdateBookingWindows(ctx, user.MerchantID, items); err != nil {
		return nil, err
	}

	return s.repo.ListBookingHours(ctx, user.MerchantID)
}

func (s *BookingsService) ListBookingsBackOffice(ctx context.Context, token string, filters BookingListFilters) (*BookingListResponse, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	if filters.Page <= 0 {
		filters.Page = 1
	}
	if filters.Limit <= 0 {
		filters.Limit = 20
	}
	if filters.Limit > 100 {
		filters.Limit = 100
	}
	if filters.SortBy == "" {
		filters.SortBy = "booking_date_from"
	}
	if filters.SortDir == "" {
		filters.SortDir = "desc"
	}

	items, totalItems, err := s.repo.ListBookingsBackOffice(ctx, user.MerchantID, filters)
	if err != nil {
		return nil, err
	}
	s.attachGuaranteeStatuses(ctx, user.MerchantID, items)
	s.attachNeedsPlacement(ctx, user.MerchantID, items)

	totalPages := 0
	if totalItems > 0 {
		totalPages = (totalItems + filters.Limit - 1) / filters.Limit
	}

	return &BookingListResponse{
		Metadata: models.PaginationMetadata{
			TotalItems:  totalItems,
			TotalPages:  totalPages,
			CurrentPage: filters.Page,
			Limit:       filters.Limit,
		},
		Bookings: items,
	}, nil
}

func hasRuleOverlap(rules []BookingDurationRule, minPartySize, maxPartySize int, excludeRuleID string) bool {
	sorted := append([]BookingDurationRule(nil), rules...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].MinPartySize == sorted[j].MinPartySize {
			return sorted[i].MaxPartySize < sorted[j].MaxPartySize
		}
		return sorted[i].MinPartySize < sorted[j].MinPartySize
	})

	for _, rule := range sorted {
		if rule.RuleID == excludeRuleID {
			continue
		}
		if minPartySize <= rule.MaxPartySize && maxPartySize >= rule.MinPartySize {
			return true
		}
	}

	return false
}

// ExpirePendingBookings bascule les réservations pending expirées en
// cancelled. Les clients concernés sont notifiés (annulation système) avant
// la bascule de statut, sur la base du même prédicat de sélection.
func (s *BookingsService) ExpirePendingBookings(ctx context.Context) (int64, error) {
	toExpire, err := s.repo.ListPendingBookingsToExpire(ctx)
	if err != nil {
		return 0, err
	}

	rowsAffected, err := s.repo.ExpirePendingBookings(ctx)
	if err != nil {
		return 0, err
	}

	// Un seul signal par marchand, même si plusieurs demandes expirent.
	expiredMerchants := make(map[string]struct{})
	defer func() {
		for merchantID := range expiredMerchants {
			s.broadcastBookingsUpdated(merchantID)
		}
	}()

	for _, b := range toExpire {
		expiredMerchants[b.MerchantID] = struct{}{}

		loc, err := time.LoadLocation(b.Timezone)
		if err != nil || loc == nil {
			loc = time.UTC
		}
		start, err := time.Parse("2006-01-02 15:04:05", b.StartDate)
		if err != nil {
			continue
		}
		start = start.In(loc)

		if s.comm != nil && (strings.TrimSpace(b.CustomerEmail) != "" || strings.TrimSpace(b.CustomerPhone) != "") {
			s.comm.SendCancellation(ctx, bookingcomm.BookingMessage{
				MerchantID:    b.MerchantID,
				BookingID:     b.BookingID,
				MerchantSlug:  b.MerchantSlug,
				MerchantName:  b.MerchantName,
				CustomerName:  b.CustomerName,
				CustomerEmail: b.CustomerEmail,
				CustomerPhone: b.CustomerPhone,
				BookingNumber: b.BookingNumber,
				DateLabel:     bookingcore.FormatDateLabelFR(start),
				TimeLabel:     start.Format("15:04"),
				PartySize:     b.PartySize,
				SMSEnabled:    b.SMSEnabled,
			})
		}

		if s.events != nil {
			_ = s.events.Log(ctx, bookingevents.Event{
				MerchantID: b.MerchantID,
				BookingID:  b.BookingID,
				EventType:  bookingevents.TypeBookingCancelled,
				Source:     bookingevents.SourceSystem,
				Actor:      "SYSTEM",
				Metadata:   map[string]interface{}{"reason": "pending_expired"},
			})
		}
	}

	return rowsAffected, nil
}

// notifyPOS pousse un événement temps réel (WebSocket + FCM) vers le POS du
// marchand via le canal existant. No-op si le service de notification n'est
// pas câblé. Non bloquant (goroutine interne à SendNotificationAsync).
func (s *BookingsService) notifyPOS(merchantID, entityID, nType string) {
	if s.notifier == nil {
		return
	}
	_ = s.notifier.SendNotificationAsync(merchantID, entityID, nType)
}

// broadcastBookingsUpdated signale aux POS du marchand (WebSocket seul, sans
// FCM ni alerte) que le carnet a changé : ils relisent leurs listes.
func (s *BookingsService) broadcastBookingsUpdated(merchantID string) {
	if s.notifier == nil {
		return
	}
	s.notifier.BroadcastToMerchant(merchantID, map[string]interface{}{
		"type":        notification.WSEventBookingsUpdated,
		"merchant_id": merchantID,
	})
}
