package reservation

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"welloresto-api/internal/helpers"
	redisclient "welloresto-api/internal/infrastructure/redis"
	"welloresto-api/internal/modules/bookingcomm"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/modules/bookingguarantee"
	"welloresto-api/internal/modules/bookings"
	"welloresto-api/internal/modules/bookingwidget"
	"welloresto-api/internal/modules/notification"
)

// ReservationService définit le contrat pour la logique métier
type ReservationService interface {
	GetOpenHours(ctx context.Context, qr string) OpenHoursResponse
	GetBookingAvailability(ctx context.Context, qr string, requestedDate string, partySize int) AvailabilityResponse
	CreateReservation(ctx context.Context, qr string, idempotencyKey string, req BookingRequest) PublicBookingResponse
	GetReservation(ctx context.Context, qr string, bookingNumber string) PublicBookingResponse
	UpdateReservation(ctx context.Context, qr string, req BookingRequest) PublicBookingResponse
	CancelReservation(ctx context.Context, qr string, bookingNumber string) GenericResponse
	GuaranteeStatus(ctx context.Context, qr, bookingNumber string) (GuaranteeStatusResponse, int)
	RetryGuarantee(ctx context.Context, qr, bookingNumber string) (GuaranteeRetryResponse, int)
	GuaranteePayment(ctx context.Context, qr, bookingNumber string) (GuaranteePaymentResponse, int)
	SetGuarantee(g Guarantee)
	JoinWaitlist(ctx context.Context, qr string, req WaitlistJoinRequest) WaitlistPublicResponse
	GetWaitlistStatus(ctx context.Context, qr string, token string) WaitlistPublicResponse
	LeaveWaitlist(ctx context.Context, qr string, token string) GenericResponse
}

type reservationService struct {
	repo       ReservationRepository
	bookingSvc *bookings.BookingsService
	redis      *redisclient.Client
	notifier   *notification.NotificationService
	comm       *bookingcomm.Service
	// guarantee : empreinte bancaire (guarantee.go), optionnelle.
	guarantee Guarantee
}

// NewReservationService instancie le service avec son repository
func NewReservationService(repo ReservationRepository, bookingSvc *bookings.BookingsService, redis *redisclient.Client, notifier *notification.NotificationService, comm *bookingcomm.Service) ReservationService {
	return &reservationService{repo: repo, bookingSvc: bookingSvc, redis: redis, notifier: notifier, comm: comm}
}

// notifyPOS pousse un événement temps réel (WebSocket + FCM) vers le POS du
// marchand via le canal existant. No-op si le service n'est pas câblé.
func (s *reservationService) notifyPOS(merchantID, entityID, nType string) {
	if s.notifier == nil {
		return
	}
	_ = s.notifier.SendNotificationAsync(merchantID, entityID, nType)
}

func (s *reservationService) GetOpenHours(ctx context.Context, qr string) OpenHoursResponse {
	// 1. Récupération du marchand via le repository
	merchant, err := s.repo.GetMerchantByQR(ctx, qr)
	if err != nil {
		return OpenHoursResponse{Status: "2", Error: fmt.Sprintf("Database error: %v", err)}
	}
	if merchant == nil {
		return OpenHoursResponse{Status: "-1", Error: "QR Code expired"}
	}

	// 2. Récupération des horaires bruts via le repository
	operationHours, err := s.repo.GetOperationHoursByQR(ctx, qr)
	if err != nil {
		return OpenHoursResponse{Status: "2", Error: fmt.Sprintf("Query error: %v", err)}
	}

	// 3. Logique de formatage (anciennement dans la boucle PHP)
	jsOpenDaysMap := make(map[int]bool)
	openHoursByDay := make(map[string]string)
	dayMap := map[int]string{
		1: "Lundi", 2: "Mardi", 3: "Mercredi", 4: "Jeudi",
		5: "Vendredi", 6: "Samedi", 7: "Dimanche",
	}

	rangesByDay := map[string][]string{}
	// Une plage couvre chacun de ses jours (avant : seul le premier jour d'une
	// plage du lundi au vendredi était lu). Les horaires affichés restent ceux
	// d'ouverture ; seuls les jours avec une plage qui accepte des
	// réservations sont réservables (docs/reservation-tables-v2.md §1).
	for _, row := range operationHours {
		for _, day := range row.Days() {
			if row.BookingsEnabled {
				jsOpenDaysMap[day] = true
			}

			dayName := dayMap[day]
			rangesByDay[dayName] = append(rangesByDay[dayName], formatTime(row.HourFrom)+" - "+formatTime(row.HourTo))
		}
	}
	for dayName, ranges := range rangesByDay {
		sort.Strings(ranges)
		openHoursByDay[dayName] = strings.Join(ranges, " / ")
	}

	// Finalisation de la map de la semaine
	fullWeekHours := make(map[string]string)
	for i := 1; i <= 7; i++ {
		dayName := dayMap[i]
		if hours, open := openHoursByDay[dayName]; open {
			fullWeekHours[dayName] = hours
		} else {
			fullWeekHours[dayName] = "Fermé"
		}
	}

	merchant.OpenHours = fullWeekHours

	var jsOpenDays []int
	for k := range jsOpenDaysMap {
		jsOpenDays = append(jsOpenDays, k)
	}

	resp := OpenHoursResponse{
		OpenDays:         jsOpenDays,
		MaximumPartySize: merchant.ReserveMaximumPartySize,
		Merchant:         merchant,
	}
	if s.guarantee != nil {
		resp.Guarantee = s.guarantee.PublicConfig(ctx, merchant.MerchantID)
	}
	return resp
}

// Utilitaire privé au service
func formatTime(dbTime string) string {
	if len(dbTime) >= 5 {
		return dbTime[:5]
	}
	return dbTime
}

func (s *reservationService) GetBookingAvailability(ctx context.Context, qr string, requestedDate string, partySize int) AvailabilityResponse {
	// 1. Params marchand
	merchant, err := s.repo.GetMerchantByQR(ctx, qr)
	if err != nil || merchant == nil {
		return AvailabilityResponse{Status: "error", Error: "Restaurant not found"}
	}

	if merchant.ReserveMaximumPartySize < partySize {
		return AvailabilityResponse{Status: "maximum_party_size_reached", Error: "Maximum party size reached"}
	}
	if merchant.ReserveMinimumPartySize > 0 && partySize < merchant.ReserveMinimumPartySize {
		return AvailabilityResponse{Status: "minimum_party_size_not_reached", Error: "Minimum party size not reached"}
	}

	loc, _ := time.LoadLocation(merchant.Timezone)
	requestedDateStr, err := normalizeRequestedDateInput(requestedDate, loc)
	if err != nil {
		return AvailabilityResponse{Status: "error", Error: "Invalid requested date"}
	}

	computed, err := s.buildComputedAvailability(ctx, merchant, requestedDateStr, partySize, "", true)
	if err != nil {
		return AvailabilityResponse{Status: "error_pdo", Error: err.Error()}
	}

	allSlots := make([]Slot, 0, len(computed))
	for _, slot := range computed {
		timeFrom, _ := time.ParseInLocation("2006-01-02 15:04:05", slot.DateFrom, time.UTC)
		allSlots = append(allSlots, Slot{
			Time:            timeFrom.In(loc).Format("15:04"),
			Available:       slot.Available,
			DurationMinutes: slot.DurationMinutes,
			HOOID:           slot.HourOfOperationID,
		})
	}

	return AvailabilityResponse{Slots: allSlots}
}

func (s *reservationService) CreateReservation(ctx context.Context, qr string, idempotencyKey string, req BookingRequest) PublicBookingResponse {
	if req.Booking == nil || req.Customer == nil {
		return PublicBookingResponse{Status: "-4", Error: "Invalid booking payload"}
	}

	req.Customer.CustomerFirstName = strings.TrimSpace(req.Customer.CustomerFirstName)
	req.Customer.CustomerLastName = strings.TrimSpace(req.Customer.CustomerLastName)
	if req.Customer.CustomerFirstName == "" || req.Customer.CustomerLastName == "" {
		return PublicBookingResponse{Status: "-4", Error: "Invalid booking payload"}
	}
	// customer_name reste dérivé côté serveur : consommé par l'upsert client
	// (recherche/tri back-office) et les messages de confirmation.
	req.Customer.CustomerName = strings.TrimSpace(req.Customer.CustomerFirstName + " " + req.Customer.CustomerLastName)

	// 1. Vérification Marchand (Utilise la connexion, puis la libère)

	merchant, err := s.repo.GetMerchantByQR(ctx, qr)
	if err != nil || merchant == nil {
		return PublicBookingResponse{Status: "-1", Error: "QR Code expired"}
	}

	if req.Booking.PartySize < merchant.ReserveMinimumPartySize {
		return PublicBookingResponse{Status: "minimum_party_size_not_reached", Error: "Minimum party size not reached"}
	}
	if merchant.ReserveMaximumPartySize < req.Booking.PartySize {
		return PublicBookingResponse{Status: "maximum_party_size_reached", Error: "Maximum party size reached"}
	}

	// Empreinte bancaire (docs/reservation-empreinte.md §5) : le client doit
	// avoir accepté la politique, rien n'est créé sinon.
	var guaranteeReq *bookingguarantee.Requirement
	if s.guarantee != nil {
		guaranteeReq = s.guarantee.Requirement(ctx, merchant.MerchantID, req.Booking.PartySize)
	}
	if guaranteeReq != nil && !req.GuaranteeAccepted {
		return PublicBookingResponse{
			Status:    "guarantee_acceptance_required",
			Guarantee: &bookingguarantee.PublicView{Required: true, PolicyText: guaranteeReq.PolicyText},
		}
	}

	if replay, ok := s.tryIdempotentReplay(ctx, qr, idempotencyKey, merchant); ok {
		return replay
	}

	loc, _ := time.LoadLocation(merchant.Timezone)
	startTime, err := time.ParseInLocation("2006-01-02 15:04:05", req.Booking.StartDate, loc)
	if err != nil {
		return PublicBookingResponse{Status: "-4", Error: "Invalid start date format"}
	}
	requestedDateStr := bookingcore.NormalizeRequestedDate(startTime)

	req.MerchantID = merchant.MerchantID
	req.Booking.MerchantID = merchant.MerchantID
	req.Booking.Status = bookingcore.StatusPending
	if merchant.AutoAcceptReserveBookings {
		req.Booking.Status = bookingcore.StatusConfirmed
	}
	// Statut sans empreinte, repris si la carte ne peut pas être demandée.
	statusWithoutGuarantee := req.Booking.Status
	if guaranteeReq != nil {
		req.Booking.Status = bookingcore.StatusAwaitingGuarantee
	}
	req.CreatedBy = "WR_ONLINE_BOOKING"

	// 3. Nettoyage des données
	req.Customer.MerchantID = merchant.MerchantID
	req.Customer.CustomerID = "" // ignore toute valeur fournie par le client public
	req.Customer.CustomerTel = s.normalizePhone(req.Customer.CustomerTel)

	// 4. Places restantes puis création, sous le verrou de capacité de
	// l'établissement : deux demandes simultanées ne peuvent plus prendre la
	// même dernière place (docs/robustesse-alertes.md, A4). Rien d'externe
	// dans la transaction ; e-mail, SMS et notifications partent après.
	var (
		durationMinutes int
		warning         bool
		bookingID       string
		failure         *PublicBookingResponse // refus métier, réponse inchangée
	)
	err = s.repo.WithCapacityLock(ctx, merchant.MerchantID, func(txCtx context.Context) error {
		computed, err := s.buildComputedAvailability(txCtx, merchant, requestedDateStr, req.Booking.PartySize, "", true)
		if err != nil {
			failure = &PublicBookingResponse{Status: "-2", Error: err.Error()}
			return err
		}
		available, duration := s.findMatchingSlot(computed, startTime)
		if !available {
			failure = &PublicBookingResponse{Status: "slot_unavailable", Error: "Slot unavailable"}
			return errSlotUnavailable
		}
		durationMinutes = duration
		req.Booking.DurationMinutes = duration
		req.Booking.EndDate = startTime.Add(time.Duration(duration) * time.Minute).UTC().Format("2006-01-02 15:04:05")
		req.Booking.StartDate = startTime.UTC().Format("2006-01-02 15:04:05")

		if warning, err = s.repo.FindExistingActiveBookingWarning(txCtx, merchant.MerchantID, req.Customer.CustomerTel, req.Booking.StartDate); err != nil {
			failure = &PublicBookingResponse{Status: "-2", Error: err.Error()}
			return err
		}

		// La transaction de CreateBookingTransaction (bookingcore) rejoint
		// celle du verrou.
		if bookingID, err = s.repo.CreateBookingTransaction(txCtx, &req); err != nil {
			return fmt.Errorf("Insert failed: %w", err)
		}
		// Origine de la réservation (mesure d'audience, lot F) : jamais
		// d'effet sur la réservation.
		s.repo.RecordAttribution(txCtx, bookingwidget.Attribution{
			BookingID:  bookingID,
			MerchantID: merchant.MerchantID,
			Channel:    req.Channel,
			Source:     req.VisitSource,
			Host:       req.Host,
		})
		// Empreinte « awaiting » dans la même transaction ; sans elle, la
		// réservation repasse au statut sans empreinte.
		if guaranteeReq != nil && !s.guarantee.CreateAwaiting(txCtx, bookingguarantee.AwaitingInput{
			MerchantID:     merchant.MerchantID,
			BookingID:      bookingID,
			StartAt:        startTime,
			Requirement:    guaranteeReq,
			FallbackStatus: statusWithoutGuarantee,
		}) {
			guaranteeReq = nil
		}
		// Mode « tables » : réservation confirmée placée dans la même
		// transaction (docs/reservation-tables.md §6.1) ; jamais d'échec.
		if guaranteeReq == nil {
			s.repo.PlaceBooking(txCtx, merchant.MerchantID, bookingID)
		}
		return nil
	})
	if failure != nil {
		return *failure
	}
	if err != nil {
		// Création ou validation de la transaction échouée : la clé
		// d'idempotence est libérée pour permettre une nouvelle tentative.
		s.clearPendingIdempotency(ctx, qr, idempotencyKey)
		return PublicBookingResponse{Status: "-2", Error: err.Error()}
	}
	req.Booking.BookingID = bookingID
	stored, err := s.repo.GetBookingByNumber(ctx, req.Booking.BookingNumber, merchant.MerchantID)
	if err != nil || stored == nil {
		s.clearPendingIdempotency(ctx, qr, idempotencyKey)
		return PublicBookingResponse{Status: "-2", Error: "Unable to load created booking"}
	}

	// Empreinte : session Stripe ouverte après le COMMIT. La réservation reste
	// invisible du personnel et sans message tant que la carte n'est pas
	// enregistrée (le webhook confirme). Stripe indisponible : repli D5, la
	// réservation suit son cours sans empreinte.
	var guaranteeView *bookingguarantee.PublicView
	sendMessages := true
	if guaranteeReq != nil {
		start := s.guarantee.StartCheckout(ctx, bookingguarantee.StartInput{
			MerchantID:    merchant.MerchantID,
			BookingID:     stored.BookingID,
			BookingNumber: stored.BookingNumber,
			MerchantSlug:  qr,
			CustomerName:  req.Customer.CustomerName,
			CustomerEmail: req.Customer.CustomerEmail,
			CustomerPhone: req.Customer.CustomerTel,
		})
		switch {
		case start.View != nil:
			guaranteeView = start.View
			sendMessages = false
		case start.BookingStatus != "":
			stored.Status = start.BookingStatus
		default:
			// Statut inchangeable pour l'instant : la tâche de rattrapage
			// confirmera et préviendra.
			sendMessages = false
		}
	}

	response := PublicBookingResponse{Status: "1", Booking: s.toBookingPublic(merchant, stored), Guarantee: guaranteeView}
	if warning {
		response.Warning = "possible_duplicate_same_phone_same_slot"
	}
	s.saveIdempotencyResult(ctx, qr, idempotencyKey, req.Booking.BookingNumber)
	if !sendMessages {
		return response
	}

	// Notification temps réel POS : nouvelle demande de réservation publique.
	s.notifyPOS(merchant.MerchantID, stored.BookingID, notification.NotificationTypeNewBooking)

	// Confirmation immédiate au client si la réservation est auto-acceptée.
	if s.comm != nil && bookingcore.NormalizeLegacyStatus(stored.Status) == bookingcore.StatusConfirmed {
		s.comm.SendConfirmation(ctx, bookingcomm.BookingMessage{
			MerchantID:    merchant.MerchantID,
			BookingID:     stored.BookingID,
			MerchantSlug:  qr,
			MerchantName:  merchant.BusinessName,
			CustomerName:  req.Customer.CustomerName,
			CustomerEmail: req.Customer.CustomerEmail,
			CustomerPhone: req.Customer.CustomerTel,
			BookingNumber: req.Booking.BookingNumber,
			DateLabel:     bookingcore.FormatDateLabelFR(startTime),
			TimeLabel:     startTime.Format("15:04"),
			PartySize:     req.Booking.PartySize,
			SMSEnabled:    merchant.SMSEnabled,
			// Fichier d'agenda joint à la confirmation.
			StartAt:         startTime,
			EndAt:           startTime.Add(time.Duration(durationMinutes) * time.Minute),
			MerchantAddress: merchantAddress(merchant),
			Confirmed:       true,
		})
	}

	return response
}

// merchantAddress met l'adresse de l'établissement sur une ligne (lieu du
// fichier d'agenda d'une réservation).
// errSlotUnavailable annule la transaction du verrou de capacité quand le
// créneau n'a plus de place (réponse slot_unavailable).
var errSlotUnavailable = errors.New("slot unavailable")

func merchantAddress(m *Merchant) string {
	street := strings.TrimSpace(strings.TrimSpace(m.Address.StreetNumber) + " " + strings.TrimSpace(m.Address.Street))
	city := strings.TrimSpace(strings.TrimSpace(m.Address.ZipCode) + " " + strings.TrimSpace(m.Address.City))
	parts := make([]string, 0, 3)
	for _, p := range []string{m.BusinessName, street, city} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ", ")
}

func (s *reservationService) normalizePhone(phone string) string {
	return helpers.NormalizePhoneNumber(phone, "FR")
}

const MaximumSequenceNumber = 3

func (s *reservationService) GetReservation(ctx context.Context, qr string, bookingNumber string) PublicBookingResponse {
	merchant, _ := s.repo.GetMerchantByQR(ctx, qr)
	if merchant == nil {
		return PublicBookingResponse{Status: "-1", Error: "QR Code expired"}
	}

	// 2. Récupération résa
	booking, err := s.repo.GetBookingByNumber(ctx, bookingNumber, merchant.MerchantID)
	if err != nil || booking == nil {
		return PublicBookingResponse{Status: "0", Error: "Booking not found"}
	}

	// 3. Logique de calcul du "Cancelable"
	loc, _ := time.LoadLocation(merchant.Timezone)
	now := time.Now().In(loc)

	// On parse la date de début de résa (MySQL format)
	layout := "2006-01-02 15:04:05"
	bookingDateFromUTC, _ := time.Parse(layout, booking.StartDate)
	bookingDateFrom := bookingDateFromUTC.In(loc)

	// Date limite = Date résa - X heures
	cancelLimit := bookingDateFrom.Add(time.Duration(-merchant.CancelBookingLimitOffsetHours) * time.Hour)

	// Vérification des 3 conditions PHP
	booking.Cancelable = merchant.CancelableByCustomer &&
		(now.Before(cancelLimit) || now.Equal(cancelLimit)) &&
		(booking.SequenceNumber < MaximumSequenceNumber)

	resp := PublicBookingResponse{Status: "1", Booking: s.toBookingPublic(merchant, booking)}
	if s.guarantee != nil {
		resp.Guarantee = s.guarantee.PublicView(ctx, merchant.MerchantID, booking.BookingID)
	}
	return resp
}

func (s *reservationService) UpdateReservation(ctx context.Context, qr string, req BookingRequest) PublicBookingResponse {
	if req.Booking == nil {
		return PublicBookingResponse{Status: "-4", Error: "Invalid booking payload"}
	}

	// 1. Vérifier si c'est encore modifiable (Pas de transaction globale = pas de deadlock)
	current := s.GetReservation(ctx, qr, req.Booking.BookingNumber)
	if current.Booking == nil || !current.Booking.Cancelable {
		return PublicBookingResponse{Status: "too_late_to_edit"}
	}

	// 2. Récupérer les paramètres du marchand
	merchant, err := s.repo.GetMerchantByQR(ctx, qr)
	if err != nil || merchant == nil {
		return PublicBookingResponse{Status: "-1", Error: "QR Code expired or merchant not found"}
	}
	stored, err := s.repo.GetBookingByNumber(ctx, req.Booking.BookingNumber, merchant.MerchantID)
	if err != nil || stored == nil {
		return PublicBookingResponse{Status: "0", Error: "Booking not found"}
	}

	// 3. Préparation des dates
	loc, _ := time.LoadLocation(merchant.Timezone)
	startTime, err := time.ParseInLocation("2006-01-02 15:04:05", req.Booking.StartDate, loc)
	if err != nil {
		return PublicBookingResponse{Status: "-4", Error: "Invalid start date format"}
	}
	requestedDateStr := bookingcore.NormalizeRequestedDate(startTime)

	// Couverts absents : ceux de la réservation ; sinon mêmes bornes qu'à la
	// création.
	if req.Booking.PartySize <= 0 {
		req.Booking.PartySize = stored.PartySize
	}
	if req.Booking.PartySize < merchant.ReserveMinimumPartySize {
		return PublicBookingResponse{Status: "minimum_party_size_not_reached", Error: "Minimum party size not reached"}
	}
	if merchant.ReserveMaximumPartySize < req.Booking.PartySize {
		return PublicBookingResponse{Status: "maximum_party_size_reached", Error: "Maximum party size reached"}
	}

	req.Booking.BookingID = stored.BookingID
	req.Booking.Status = bookingcore.StatusPending
	// 4. Auto-acceptation si activée
	if merchant.AutoAcceptReserveBookings {
		req.Booking.Status = bookingcore.StatusConfirmed
	}
	// Une réservation qui attend la carte de son empreinte le reste : seul
	// l'enregistrement de la carte la confirme.
	awaitingGuarantee := bookingcore.NormalizeLegacyStatus(stored.Status) == bookingcore.StatusAwaitingGuarantee
	if awaitingGuarantee {
		req.Booking.Status = bookingcore.StatusAwaitingGuarantee
	}

	// 5. Places restantes puis mise à jour, sous le verrou de capacité de
	// l'établissement (docs/robustesse-alertes.md, A4).
	var (
		durationMinutes int
		failure         *PublicBookingResponse
	)
	err = s.repo.WithCapacityLock(ctx, merchant.MerchantID, func(txCtx context.Context) error {
		// Un blocage posé après coup ne retire rien au client : il garde son
		// heure tant qu'il ne vient pas plus nombreux.
		keepsPlace := sameBookingStart(stored.StartDate, startTime) && req.Booking.PartySize <= stored.PartySize
		computed, err := s.buildComputedAvailability(txCtx, merchant, requestedDateStr, req.Booking.PartySize, req.Booking.BookingNumber, !keepsPlace)
		if err != nil {
			return err
		}
		available, duration := s.findMatchingSlot(computed, startTime)
		if !available {
			failure = &PublicBookingResponse{Status: "slot_unavailable", Error: "Slot unavailable"}
			return errSlotUnavailable
		}
		durationMinutes = duration
		req.Booking.DurationMinutes = duration
		req.Booking.StartDate = startTime.UTC().Format("2006-01-02 15:04:05")
		req.Booking.EndDate = startTime.Add(time.Duration(duration) * time.Minute).UTC().Format("2006-01-02 15:04:05")
		if err := s.repo.UpdateBooking(txCtx, req.Booking); err != nil {
			return err
		}
		if after, err := s.repo.GetBookingByNumber(txCtx, req.Booking.BookingNumber, merchant.MerchantID); err == nil && after != nil {
			s.repo.LogEvent(txCtx, bookingevents.Event{
				MerchantID: merchant.MerchantID,
				BookingID:  stored.BookingID,
				EventType:  bookingevents.TypeBookingModified,
				Source:     bookingevents.SourcePublic,
				Metadata:   publicBookingDiff(stored, after),
			})
		}
		// Mode « tables » : tables gardées si elles conviennent encore,
		// sinon replacée ou « à placer » (docs/reservation-tables.md §6.2).
		s.repo.PlaceBooking(txCtx, merchant.MerchantID, stored.BookingID)
		return nil
	})
	if failure != nil {
		return *failure
	}
	if err != nil {
		return PublicBookingResponse{Status: "-2", Error: err.Error()}
	}

	// Échéance de l'empreinte : début de la réservation + 7 jours.
	s.guaranteeSyncAfterPublicUpdate(merchant.MerchantID, stored.BookingID)
	if awaitingGuarantee {
		// Invisible du personnel et jamais confirmée au client : rien à prévenir.
		return s.GetReservation(ctx, qr, req.Booking.BookingNumber)
	}

	// Notification temps réel POS : modification d'une réservation par le client.
	s.notifyPOS(merchant.MerchantID, stored.BookingID, notification.NotificationTypeUpdateBooking)

	// Notification modification au client (coordonnées relues en base — le
	// corps de la requête publique ne contient pas forcément le customer).
	if s.comm != nil {
		name, email, phone, cerr := s.repo.GetBookingCustomerContact(ctx, req.Booking.BookingNumber, merchant.MerchantID)
		if cerr == nil {
			s.comm.SendModification(ctx, bookingcomm.BookingMessage{
				MerchantID:    merchant.MerchantID,
				BookingID:     stored.BookingID,
				MerchantSlug:  qr,
				MerchantName:  merchant.BusinessName,
				CustomerName:  name,
				CustomerEmail: email,
				CustomerPhone: phone,
				BookingNumber: req.Booking.BookingNumber,
				DateLabel:     bookingcore.FormatDateLabelFR(startTime),
				TimeLabel:     startTime.Format("15:04"),
				PartySize:     req.Booking.PartySize,
				SMSEnabled:    merchant.SMSEnabled,
				// Sans acceptation automatique, la réservation modifiée repasse
				// en attente : pas de mise à jour de l'agenda.
				StartAt:         startTime,
				EndAt:           startTime.Add(time.Duration(durationMinutes) * time.Minute),
				MerchantAddress: merchantAddress(merchant),
				Confirmed:       merchant.AutoAcceptReserveBookings,
			})
		}
	}

	// 6. On retourne la réservation à jour
	return s.GetReservation(ctx, qr, req.Booking.BookingNumber)
}

func (s *reservationService) CancelReservation(ctx context.Context, qr string, bookingNumber string) GenericResponse {
	// 1. Vérifier si annulable
	merchant, err := s.repo.GetMerchantByQR(ctx, qr)
	if err != nil || merchant == nil {
		return GenericResponse{Status: "-1", Error: "QR Code expired"}
	}

	current := s.GetReservation(ctx, qr, bookingNumber)
	if current.Booking == nil || !current.Booking.Cancelable {
		return GenericResponse{Status: "too_late_to_edit"}
	}
	stored, err := s.repo.GetBookingByNumber(ctx, bookingNumber, merchant.MerchantID)
	if err != nil || stored == nil {
		return GenericResponse{Status: "0", Error: "Booking not found"}
	}

	// Empreinte : annulation après le délai gratuit = tardive, frais
	// prélevables ; sinon la carte est libérée (§5.1).
	late := s.guarantee != nil && s.guarantee.CancellationIsLate(ctx, merchant.MerchantID, stored.BookingID)

	err = s.repo.CancelBookingPublic(ctx, merchant.MerchantID, bookingNumber)
	if err != nil {
		return GenericResponse{Status: "2", Error: err.Error()}
	}
	if previous := bookingcore.NormalizeLegacyStatus(stored.Status); previous != bookingcore.StatusCancelled {
		metadata := map[string]interface{}{"previous_status": previous}
		if late {
			metadata["late_cancellation"] = true
		}
		s.repo.LogEvent(ctx, bookingevents.Event{
			MerchantID: merchant.MerchantID,
			BookingID:  stored.BookingID,
			EventType:  bookingevents.TypeBookingCancelled,
			Source:     bookingevents.SourcePublic,
			Metadata:   metadata,
		})
	}
	if s.guarantee != nil {
		s.guarantee.AfterPublicCancel(ctx, merchant.MerchantID, stored.BookingID, late)
	}
	if bookingcore.NormalizeLegacyStatus(stored.Status) == bookingcore.StatusAwaitingGuarantee {
		// Jamais confirmée ni visible du personnel : aucun message.
		return GenericResponse{Status: "1"}
	}

	// Notification temps réel POS : annulation par le client, la table se libère.
	s.notifyPOS(merchant.MerchantID, stored.BookingID, notification.NotificationTypeUpdateBooking)

	// Notification annulation au client.
	if s.comm != nil {
		name, email, phone, cerr := s.repo.GetBookingCustomerContact(ctx, bookingNumber, merchant.MerchantID)
		if cerr == nil {
			loc, _ := time.LoadLocation(merchant.Timezone)
			if loc == nil {
				loc = time.UTC
			}
			dateLabel, timeLabel := "", ""
			var startAt, endAt time.Time
			if startTime, perr := time.Parse(time.RFC3339, current.Booking.DateFrom); perr == nil {
				startTime = startTime.In(loc)
				dateLabel = bookingcore.FormatDateLabelFR(startTime)
				timeLabel = startTime.Format("15:04")
				startAt = startTime
				endAt = startTime.Add(time.Duration(current.Booking.DurationMinutes) * time.Minute)
			}
			s.comm.SendCancellation(ctx, bookingcomm.BookingMessage{
				// Retire l'événement de l'agenda si la réservation était confirmée.
				StartAt:         startAt,
				EndAt:           endAt,
				MerchantAddress: merchantAddress(merchant),
				Confirmed:       bookingcore.NormalizeLegacyStatus(current.Booking.Status) == bookingcore.StatusConfirmed,
				MerchantID:      merchant.MerchantID,
				BookingID:       stored.BookingID,
				MerchantSlug:    qr,
				MerchantName:    merchant.BusinessName,
				CustomerName:    name,
				CustomerEmail:   email,
				CustomerPhone:   phone,
				BookingNumber:   bookingNumber,
				DateLabel:       dateLabel,
				TimeLabel:       timeLabel,
				PartySize:       current.Booking.PartySize,
				SMSEnabled:      merchant.SMSEnabled,
			})
		}
	}

	return GenericResponse{Status: "1"}
}

func normalizeRequestedDateInput(raw string, loc *time.Location) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("empty requested date")
	}

	if unix, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		return bookingcore.NormalizeRequestedDate(time.Unix(unix, 0).In(loc)), nil
	}

	t, err := time.ParseInLocation("2006-01-02", trimmed, loc)
	if err != nil {
		return "", err
	}

	return bookingcore.NormalizeRequestedDate(t), nil
}

// sameBookingStart : la réservation enregistrée (date UTC) commence-t-elle à
// start ?
func sameBookingStart(stored string, start time.Time) bool {
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339} {
		if t, err := time.Parse(layout, stored); err == nil {
			return t.Equal(start)
		}
	}
	return false
}

// buildComputedAvailability : créneaux du jour. withBlocks : applique les
// blocages ponctuels (docs/reservation-tables-v2.md §6).
func (s *reservationService) buildComputedAvailability(ctx context.Context, merchant *Merchant, requestedDate string, partySize int, excludeBookingNumber string, withBlocks bool) ([]bookingcore.ComputedSlot, error) {
	loc, _ := time.LoadLocation(merchant.Timezone)
	if loc == nil {
		loc = time.UTC
	}
	requestedDateTime, err := time.ParseInLocation("2006-01-02", requestedDate, loc)
	if err != nil {
		return nil, err
	}
	dayOfWeek := int(requestedDateTime.Weekday())
	if dayOfWeek == 0 {
		dayOfWeek = 7
	}

	onVacation, err := s.repo.HasVacationOverlap(ctx, merchant.MerchantID, requestedDateTime, requestedDateTime.AddDate(0, 0, 1))
	if err != nil {
		return nil, err
	}
	if onVacation {
		return []bookingcore.ComputedSlot{}, nil
	}

	ranges, err := s.repo.GetOperationRanges(ctx, merchant.MerchantID, dayOfWeek, requestedDate)
	if err != nil {
		return nil, err
	}

	var bookings []bookingcore.IntervalBooking
	if excludeBookingNumber == "" {
		bookings, err = s.repo.GetBookedCapacity(ctx, merchant.MerchantID, requestedDate)
	} else {
		bookings, err = s.repo.GetBookedCapacityExcludingBooking(ctx, merchant.MerchantID, requestedDate, excludeBookingNumber)
	}
	if err != nil {
		return nil, err
	}

	durationRules, err := s.repo.GetBookingDurationRules(ctx, merchant.MerchantID)
	if err != nil {
		return nil, err
	}

	occupation := bookingcore.BuildOccupationByInterval(bookings, merchant.SlotIntervalMinutes, NewBookingSettingsFromMerchant(merchant), durationRules)
	rawRanges := make([]bookingcore.SlotRange, 0, len(ranges))
	for _, r := range ranges {
		hourFromUTC, err := localClockToUTC(requestedDate, r.HourFrom, loc)
		if err != nil {
			continue
		}
		hourToUTC, err := localClockToUTC(requestedDate, r.HourTo, loc)
		if err != nil {
			continue
		}

		var firstBookingTimeUTC *time.Time
		if r.FirstBookingTime != nil && *r.FirstBookingTime != "" {
			if converted, err := localClockToUTC(requestedDate, *r.FirstBookingTime, loc); err == nil {
				convertedTime := converted
				firstBookingTimeUTC = &convertedTime
			}
		}

		var lastBookingTimeUTC *time.Time
		if r.LastBookingTime != nil && *r.LastBookingTime != "" {
			if converted, err := localClockToUTC(requestedDate, *r.LastBookingTime, loc); err == nil {
				convertedTime := converted
				lastBookingTimeUTC = &convertedTime
			}
		}

		rawRanges = append(rawRanges, bookingcore.SlotRange{
			ID:                  r.ID,
			StartUTC:            hourFromUTC,
			EndUTC:              hourToUTC,
			BookingCapacity:     r.BookingCapacity,
			FirstBookingTimeUTC: firstBookingTimeUTC,
			LastBookingTimeUTC:  lastBookingTimeUTC,
		})
	}

	// Mode « tables » (docs/reservation-tables.md §5.2) : capacité = places
	// des tables ouvertes ce jour-là (docs/reservation-tables-v2.md §3), puis
	// seulement les créneaux où une table est libre. Aussi appelé sous le
	// verrou de capacité à la création : même calcul, revérifié (§5.3).
	var snap *bookingcore.TableSnapshot
	if len(rawRanges) > 0 {
		dayStart := requestedDateTime.UTC()
		snap = s.repo.TablesForAvailability(ctx, merchant.MerchantID, dayStart.Add(-12*time.Hour), dayStart.Add(36*time.Hour), excludeBookingNumber)
		if snap != nil {
			seats := snap.OpenSeats(requestedDateTime)
			for i := range rawRanges {
				rawRanges[i].BookingCapacity = seats
			}
		}
	}

	var blocks []bookingcore.SlotBlock
	if withBlocks && len(rawRanges) > 0 {
		blocks = bookingcore.BlocksOn(s.repo.LoadBlocks(ctx, merchant.MerchantID, requestedDate), requestedDate, loc)
	}

	slots := bookingcore.ComputeSlots(
		bookingcore.SlotParams{
			RequestedDate:   requestedDate,
			PartySize:       partySize,
			BookingSettings: NewBookingSettingsFromMerchant(merchant),
			DurationRules:   durationRules,
			Loc:             loc,
			Blocks:          blocks,
		},
		rawRanges,
		occupation,
		time.Now().UTC(),
	)

	if snap != nil && len(slots) > 0 {
		filtered, fellBack := bookingcore.FilterSlotsByTables(slots, snap, partySize, true)
		if fellBack {
			bookingcore.ReportTableEngineFailure(ctx, merchant.MerchantID, "", "public_availability", nil)
		}
		slots = filtered
	}
	return slots, nil
}

func (s *reservationService) findMatchingSlot(slots []bookingcore.ComputedSlot, startTime time.Time) (bool, int) {
	target := startTime.UTC().Format("2006-01-02 15:04:05")
	for _, slot := range slots {
		if slot.DateFrom == target {
			return slot.Available, slot.DurationMinutes
		}
	}
	return false, 0
}

func (s *reservationService) toBookingPublic(merchant *Merchant, booking *BookingData) *BookingPublic {
	loc, _ := time.LoadLocation(merchant.Timezone)
	startDate := booking.StartDate
	if parsed, err := time.Parse("2006-01-02 15:04:05", booking.StartDate); err == nil {
		startDate = parsed.In(loc).Format(time.RFC3339)
	}

	duration := booking.DurationMinutes
	if duration == 0 {
		start, startErr := time.Parse("2006-01-02 15:04:05", booking.StartDate)
		end, endErr := time.Parse("2006-01-02 15:04:05", booking.EndDate)
		if startErr == nil && endErr == nil {
			duration = int(end.Sub(start).Minutes())
		}
	}

	remainingUpdates := MaximumSequenceNumber - booking.SequenceNumber
	if remainingUpdates < 0 {
		remainingUpdates = 0
	}

	// logo_url is NULL until the merchant uploads a logo.
	logoURL := ""
	if merchant.LogoURL != nil {
		logoURL = *merchant.LogoURL
	}

	return &BookingPublic{
		BookingNumber:    booking.BookingNumber,
		Status:           booking.Status,
		PartySize:        booking.PartySize,
		DateFrom:         startDate,
		DurationMinutes:  duration,
		Comment:          booking.Comment,
		Cancelable:       booking.Cancelable,
		Modifiable:       booking.Cancelable,
		RemainingUpdates: remainingUpdates,
		Merchant: MerchantPublic{
			BusinessName: merchant.BusinessName,
			Phone:        merchant.Phone,
			Address:      merchant.Address,
			LogoURL:      logoURL,
			Design:       merchant.Design,
			Timezone:     merchant.Timezone,
		},
	}
}

func (s *reservationService) tryIdempotentReplay(ctx context.Context, slug, idempotencyKey string, merchant *Merchant) (PublicBookingResponse, bool) {
	if s.redis == nil || strings.TrimSpace(idempotencyKey) == "" {
		return PublicBookingResponse{}, false
	}

	key := "idem:" + slug + ":" + strings.TrimSpace(idempotencyKey)
	if bookingNumber, found := s.redis.Get(ctx, key); found && bookingNumber != "" && bookingNumber != "__pending__" {
		stored, err := s.repo.GetBookingByNumber(ctx, bookingNumber, merchant.MerchantID)
		if err == nil && stored != nil {
			return s.replayResponse(ctx, merchant, stored), true
		}
	}

	if !s.redis.SetNX(ctx, key, "__pending__", 15*time.Minute) {
		if bookingNumber, found := s.redis.Get(ctx, key); found && bookingNumber != "" && bookingNumber != "__pending__" {
			stored, err := s.repo.GetBookingByNumber(ctx, bookingNumber, merchant.MerchantID)
			if err == nil && stored != nil {
				return s.replayResponse(ctx, merchant, stored), true
			}
		}
	}

	return PublicBookingResponse{}, false
}

// replayResponse : réponse d'une création rejouée. Une réservation qui attend
// encore sa carte porte l'état de son empreinte, sans client_secret : le site
// en redemande un (guarantee/retry).
func (s *reservationService) replayResponse(ctx context.Context, merchant *Merchant, stored *BookingData) PublicBookingResponse {
	resp := PublicBookingResponse{Status: "1", Booking: s.toBookingPublic(merchant, stored)}
	if s.guarantee != nil {
		resp.Guarantee = s.guarantee.PublicView(ctx, merchant.MerchantID, stored.BookingID)
	}
	return resp
}

func (s *reservationService) saveIdempotencyResult(ctx context.Context, slug, idempotencyKey, bookingNumber string) {
	if s.redis == nil || strings.TrimSpace(idempotencyKey) == "" || bookingNumber == "" {
		return
	}

	s.redis.Set(ctx, "idem:"+slug+":"+strings.TrimSpace(idempotencyKey), bookingNumber, 15*time.Minute)
}

func (s *reservationService) clearPendingIdempotency(ctx context.Context, slug, idempotencyKey string) {
	if s.redis == nil || strings.TrimSpace(idempotencyKey) == "" {
		return
	}

	s.redis.Delete(ctx, "idem:"+slug+":"+strings.TrimSpace(idempotencyKey))
}

func toUTCDayBounds(requestedDate string, loc *time.Location) (string, string, string, error) {
	dayStartLocal, err := time.ParseInLocation("2006-01-02", requestedDate, loc)
	if err != nil {
		return "", "", "", err
	}

	dayStartUTC := dayStartLocal.UTC()
	dayEndUTC := dayStartUTC.Add(24 * time.Hour)

	return dayStartUTC.Format("2006-01-02"), dayStartUTC.Format("2006-01-02 15:04:05"), dayEndUTC.Format("2006-01-02 15:04:05"), nil
}

func localClockToUTC(requestedDate, clock string, loc *time.Location) (time.Time, error) {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", requestedDate+" "+clock, loc)
	if err != nil {
		return time.Time{}, err
	}

	return t.UTC(), nil
}
