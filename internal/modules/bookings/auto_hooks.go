package bookings

import (
	"context"
	"strconv"
	"sync"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/modules/notification"

	"go.uber.org/zap"
)

// AttachOrderToBooking rattache une commande ouverte sur des tables à la
// réservation qui occupe l'une d'elles maintenant, et lui donne son client
// (docs/reservation-client-commande.md §4) :
//   - réservation confirmed : passe seated et reçoit la commande ;
//   - réservation déjà seated (installée à la main) sans commande : reçoit la
//     commande, statut inchangé ;
//   - à défaut, entrée de liste d'attente installée sur l'une des tables depuis
//     moins de 30 minutes : son client est donné à la commande.
//
// Une commande qui a déjà un autre client le garde (événement
// order_customer_kept ; rien si c'est déjà celui de la réservation, cas de la
// caisse qui l'a repris de current_booking).
// Une commande déjà liée à une réservation n'est pas touchée. Appelé après la
// création ou le changement de tables de la commande ; l'appelant journalise
// l'erreur sans la propager : la commande ne doit jamais en pâtir.
func (s *BookingsService) AttachOrderToBooking(ctx context.Context, merchantID, orderID string, locationIDs []string) error {
	if len(locationIDs) == 0 || orderID == "" {
		return nil
	}

	linked, err := s.repo.OrderHasBooking(ctx, merchantID, orderID)
	if err != nil || linked {
		return err
	}

	bookingID, status, err := s.repo.FindBookingForOrderTables(ctx, merchantID, locationIDs)
	if err != nil {
		return err
	}
	if bookingID == "" {
		return s.attachWaitlistCustomer(ctx, merchantID, orderID, locationIDs)
	}

	seatedNow := status == bookingcore.StatusConfirmed
	if seatedNow {
		if err := s.repo.SetBookingSeatedWithOrder(ctx, merchantID, bookingID, orderID); err != nil {
			return err
		}
	} else {
		taken, err := s.repo.SetBookingOrder(ctx, merchantID, bookingID, orderID)
		if err != nil || !taken {
			return err // !taken : une autre commande vient de la prendre
		}
	}

	attached, err := s.repo.AttachBookingCustomerToOrder(ctx, merchantID, bookingID, orderID)
	if err != nil {
		return err
	}
	if !attached {
		s.logOrderCustomerKept(ctx, merchantID, bookingID, orderID)
	}

	if seatedNow {
		s.logEvent(ctx, bookingevents.Event{
			MerchantID: merchantID,
			BookingID:  bookingID,
			EventType:  bookingevents.TypeBookingSeated,
			Source:     bookingevents.SourceSystem,
			Actor:      "SYSTEM",
			Metadata:   map[string]interface{}{"trigger": "order_created", "order_id": orderID},
		})
	}

	s.notifyPOS(merchantID, bookingID, notification.NotificationTypeUpdateBooking)
	return nil
}

// attachWaitlistCustomer donne à la commande le client d'une entrée de liste
// d'attente installée sur l'une de ses tables (migration 237 ; sans elle, rien).
func (s *BookingsService) attachWaitlistCustomer(ctx context.Context, merchantID, orderID string, locationIDs []string) error {
	waitlistID, customerID, err := s.repo.FindSeatedWaitlistForOrderTables(ctx, merchantID, locationIDs)
	if dbx.IsMissingSchema(err) {
		warnMigration237(ctx)
		return nil
	}
	if err != nil || waitlistID == "" {
		return err
	}
	// booking_waitlist.customer_id est un texte, orders.customer_id un entier.
	numericID, convErr := strconv.ParseInt(customerID, 10, 64)
	if convErr != nil {
		return nil
	}
	linked, err := s.repo.LinkWaitlistToOrder(ctx, merchantID, waitlistID, orderID)
	if err != nil || !linked {
		return err
	}
	attached, err := s.repo.AttachCustomerToOrder(ctx, merchantID, orderID, numericID)
	if err != nil {
		return err
	}
	if !attached {
		orderCustomerID, _ := s.repo.GetOrderCustomerID(ctx, merchantID, orderID)
		if isOtherCustomer(orderCustomerID, strconv.FormatInt(numericID, 10)) {
			s.logEvent(ctx, bookingevents.Event{
				MerchantID: merchantID,
				WaitlistID: waitlistID,
				EventType:  bookingevents.TypeOrderCustomerKept,
				Source:     bookingevents.SourceSystem,
				Actor:      "SYSTEM",
				Metadata:   map[string]interface{}{"order_id": orderID, "order_customer_id": orderCustomerID},
			})
		}
	}
	return nil
}

// logOrderCustomerKept : la commande avait déjà un autre client, gardé.
func (s *BookingsService) logOrderCustomerKept(ctx context.Context, merchantID, bookingID, orderID string) {
	orderCustomerID, err := s.repo.GetOrderCustomerID(ctx, merchantID, orderID)
	if err != nil || orderCustomerID == "" {
		return
	}
	bookingCustomerID, err := s.repo.GetBookingCustomerID(ctx, merchantID, bookingID)
	if err != nil || !isOtherCustomer(orderCustomerID, bookingCustomerID) {
		return
	}
	s.logEvent(ctx, bookingevents.Event{
		MerchantID: merchantID,
		BookingID:  bookingID,
		EventType:  bookingevents.TypeOrderCustomerKept,
		Source:     bookingevents.SourceSystem,
		Actor:      "SYSTEM",
		Metadata:   map[string]interface{}{"order_id": orderID, "order_customer_id": orderCustomerID},
	})
}

// isOtherCustomer : la commande a un client, et ce n'est pas celui attendu.
func isOtherCustomer(orderCustomerID, expectedCustomerID string) bool {
	return orderCustomerID != "" && orderCustomerID != expectedCustomerID
}

func (s *BookingsService) logEvent(ctx context.Context, e bookingevents.Event) {
	if s.events == nil {
		return
	}
	if err := s.events.Log(ctx, e); err != nil {
		logger.FromContext(ctx).Warn("booking event log failed", zap.String("event_type", e.EventType), zap.Error(err))
	}
}

var migration237Warn sync.Once

// warnMigration237 : avertit une fois que la migration 237 manque (table et
// liste d'attente, demande d'avis des réservations sans commande).
func warnMigration237(ctx context.Context) {
	migration237Warn.Do(func() {
		logger.FromContext(ctx).Warn("migration 237_booking_customer_on_order pas encore jouée : table de la liste d'attente ignorée")
	})
}

// AutoCompleteForOrder est le pont automatique seated -> completed declenche
// par la cloture/livraison d'une commande (cf.
// order_life_cycle.OrdersLifeCycleService.DeliverOrder). Meme contrat
// fire-and-forget qu'AttachOrderToBooking. No-op silencieux si aucune resa
// seated n'est liee a cette commande (commande sans lien reservation, ou
// resa jamais passee par l'etape seated).
func (s *BookingsService) AutoCompleteForOrder(ctx context.Context, merchantID, orderID string) error {
	bookingID, err := s.repo.FindSeatedBookingByOrderID(ctx, merchantID, orderID)
	if err != nil {
		return err
	}
	if bookingID == "" {
		return nil
	}

	if err := s.repo.SetBookingState(ctx, merchantID, bookingID, bookingcore.StatusCompleted); err != nil {
		return err
	}

	if s.events != nil {
		_ = s.events.Log(ctx, bookingevents.Event{
			MerchantID: merchantID,
			BookingID:  bookingID,
			EventType:  bookingevents.TypeBookingCompleted,
			Source:     bookingevents.SourceSystem,
			Actor:      "SYSTEM",
			Metadata:   map[string]interface{}{"trigger": "order_delivered", "order_id": orderID},
		})
	}

	s.notifyPOS(merchantID, bookingID, notification.NotificationTypeUpdateBooking)

	return nil
}
