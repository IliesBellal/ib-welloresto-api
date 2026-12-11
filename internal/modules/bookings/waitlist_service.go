package bookings

import (
	"context"
	"strings"
	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/notification"
)

// ---------------------------------------------------------------------------
// Cœur partagé (staff + public)
// ---------------------------------------------------------------------------

// createWaitlistEntry valide, applique la politique (waitlist_enabled +
// waitlist_max_size), résout le client par téléphone (créé si absent) et insère
// l'entrée. id/token = clé primaire crypto-aléatoire, opaque et non devinable,
// réutilisée comme token public de consultation/désinscription.
func (s *BookingsService) createWaitlistEntry(ctx context.Context, merchantID string, req CreateWaitlistRequest) (*WaitlistEntry, error) {
	name := strings.TrimSpace(req.CustomerName)
	phone := strings.TrimSpace(req.CustomerPhone)
	if name == "" || phone == "" {
		return nil, models.ErrInvalidInput
	}
	if req.PartySize <= 0 {
		return nil, models.ErrInvalidInput
	}

	settings, err := s.repo.GetBookingSettings(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	if !settings.WaitlistEnabled {
		return nil, models.ErrWaitlistDisabled
	}

	if settings.WaitlistMaxSize > 0 {
		active, err := s.repo.CountActiveWaitlist(ctx, merchantID)
		if err != nil {
			return nil, err
		}
		if active >= settings.WaitlistMaxSize {
			return nil, models.ErrWaitlistFull
		}
	}

	customerID, err := s.repo.FindOrCreateCustomerByPhone(ctx, merchantID, name, phone)
	if err != nil {
		return nil, err
	}

	id, err := helpers.GenerateToken(24)
	if err != nil {
		return nil, err
	}

	entry := &WaitlistEntry{
		ID:            id,
		MerchantID:    merchantID,
		CustomerID:    customerID,
		PartySize:     req.PartySize,
		CustomerName:  name,
		CustomerPhone: phone,
		Notes:         req.Notes,
		Status:        bookingcore.WaitlistWaiting,
	}
	if err := s.repo.InsertWaitlistEntry(ctx, entry); err != nil {
		return nil, err
	}

	return s.repo.GetWaitlistEntry(ctx, merchantID, id)
}

// ---------------------------------------------------------------------------
// Staff (auth bearer, merchant depuis le contexte)
// ---------------------------------------------------------------------------

func (s *BookingsService) ListWaitlist(ctx context.Context, token string) ([]WaitlistEntry, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	return s.repo.ListWaitlist(ctx, user.MerchantID)
}

// CreateWaitlistManual inscrit un walk-in au comptoir (staff).
func (s *BookingsService) CreateWaitlistManual(ctx context.Context, token string, req CreateWaitlistRequest) (*WaitlistEntry, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	return s.createWaitlistEntry(ctx, user.MerchantID, req)
}

// SeatWaitlistEntry installe le client ; locationID (facultatif) est la table
// choisie par la caisse, qui permet de donner ce client à la commande ouverte
// ensuite sur cette table (docs/reservation-client-commande.md §4.4).
func (s *BookingsService) SeatWaitlistEntry(ctx context.Context, token, id string, locationID *string) (*WaitlistEntry, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if locationID != nil {
		v := strings.TrimSpace(*locationID)
		switch {
		case v == "":
			locationID = nil
		case !isDigits(v):
			return nil, models.ErrInvalidInput
		default:
			locationID = &v
		}
	}
	return s.transitionWaitlist(ctx, user.MerchantID, id, bookingcore.WaitlistSeated, locationID)
}

func isDigits(v string) bool {
	if v == "" || len(v) > 10 {
		return false
	}
	for _, c := range v {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func (s *BookingsService) CancelWaitlistEntry(ctx context.Context, token, id string) (*WaitlistEntry, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	return s.transitionWaitlist(ctx, user.MerchantID, id, bookingcore.WaitlistCancelled, nil)
}

func (s *BookingsService) DeleteWaitlistEntry(ctx context.Context, token, id string) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}
	return s.repo.DeleteWaitlistEntry(ctx, user.MerchantID, id)
}

// transitionWaitlist n'autorise seat/cancel que depuis un état actif
// (waiting|notified) puis renvoie l'entrée à jour.
func (s *BookingsService) transitionWaitlist(ctx context.Context, merchantID, id, target string, locationID *string) (*WaitlistEntry, error) {
	entry, err := s.repo.GetWaitlistEntry(ctx, merchantID, id)
	if err != nil {
		return nil, err
	}
	if entry.Status != bookingcore.WaitlistWaiting && entry.Status != bookingcore.WaitlistNotified {
		return nil, models.ErrInvalidInput
	}
	if err := s.setWaitlistStatus(ctx, merchantID, id, target, locationID); err != nil {
		return nil, err
	}
	return s.repo.GetWaitlistEntry(ctx, merchantID, id)
}

// setWaitlistStatus retient l'heure et la table d'installation (migration
// 237) ; sans la migration, l'installation se fait comme avant.
func (s *BookingsService) setWaitlistStatus(ctx context.Context, merchantID, id, target string, locationID *string) error {
	if target != bookingcore.WaitlistSeated {
		return s.repo.SetWaitlistStatus(ctx, merchantID, id, target)
	}
	err := s.repo.SeatWaitlistEntryAt(ctx, merchantID, id, locationID)
	if dbx.IsMissingSchema(err) {
		warnMigration237(ctx)
		return s.repo.SetWaitlistStatus(ctx, merchantID, id, target)
	}
	return err
}

// ---------------------------------------------------------------------------
// Public (sans auth — merchant résolu par l'appelant, token = id)
// ---------------------------------------------------------------------------

// CreateWaitlistEntryPublic est appelé par le flux public /rsv ; le client est
// résolu (créé si absent) par téléphone dans createWaitlistEntry. Notifie le
// POS en temps réel (WebSocket + FCM) — inscription venue du public uniquement.
func (s *BookingsService) CreateWaitlistEntryPublic(ctx context.Context, merchantID string, req CreateWaitlistRequest) (*WaitlistEntry, error) {
	entry, err := s.createWaitlistEntry(ctx, merchantID, req)
	if err != nil {
		return nil, err
	}
	s.notifyPOS(merchantID, entry.ID, notification.NotificationTypeNewWaitlist)
	return entry, nil
}

// GetWaitlistEntryPublic consulte une entrée via son token (= id).
func (s *BookingsService) GetWaitlistEntryPublic(ctx context.Context, merchantID, token string) (*WaitlistEntry, error) {
	return s.repo.GetWaitlistEntry(ctx, merchantID, token)
}

// CancelWaitlistEntryPublic permet au client de se désinscrire via son token.
func (s *BookingsService) CancelWaitlistEntryPublic(ctx context.Context, merchantID, token string) (*WaitlistEntry, error) {
	return s.transitionWaitlist(ctx, merchantID, token, bookingcore.WaitlistCancelled, nil)
}
