package tableordering

import (
	"context"
	"fmt"
	"strings"

	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/notification"

	"go.uber.org/zap"
)

// notifier : notification temps réel des appareils de l'établissement.
type notifier interface {
	SendNotificationAsync(merchantID, orderID, nType string) error
}

type Service struct {
	repo          *Repository
	notifications notifier
	// scannorderBaseURL : SCANNORDER_BASE_URL, pour l'adresse des QR.
	scannorderBaseURL string
}

func NewService(repo *Repository, notifications *notification.NotificationService, scannorderBaseURL string) *Service {
	s := &Service{repo: repo, scannorderBaseURL: scannorderBaseURL}
	if notifications != nil {
		s.notifications = notifications
	}
	return s
}

func (s *Service) qrURL(code string) *string {
	base := strings.TrimRight(strings.TrimSpace(s.scannorderBaseURL), "/")
	if base == "" || code == "" {
		return nil
	}
	url := base + "/restaurant/" + code
	return &url
}

func (s *Service) notifyCalls(merchantID, locationID string) {
	if s.notifications == nil {
		return
	}
	if err := s.notifications.SendNotificationAsync(merchantID, locationID, notification.NotificationTypeTableCall); err != nil {
		logger.FromContext(context.Background()).Warn("table call notification failed",
			zap.String("merchant_id", merchantID), zap.String("location_id", locationID), zap.Error(err))
	}
}

// Call : appel d'une table depuis ScanNOrder. Un appel du même type déjà en
// cours ne renvoie pas de notification (la sonnette ne boucle pas).
func (s *Service) Call(ctx context.Context, merchantID, locationID, callType string) error {
	if !ValidCallType(callType) {
		return fmt.Errorf("%w: type d'appel", models.ErrInvalidInput)
	}
	created, err := s.repo.InsertCall(ctx, merchantID, locationID, callType)
	if err != nil {
		return err
	}
	if created {
		s.notifyCalls(merchantID, locationID)
	}
	return nil
}

// ActiveCalls : appels en cours d'une table (type → vrai).
func (s *Service) ActiveCalls(ctx context.Context, merchantID, locationID string) (map[string]bool, error) {
	return s.repo.ActiveCalls(ctx, merchantID, locationID)
}

// ListCalls : appels en cours de l'établissement (caisse).
func (s *Service) ListCalls(ctx context.Context, merchantID string) ([]TableCall, error) {
	return s.repo.ListCalls(ctx, merchantID)
}

// DismissCalls éteint la sonnette d'une table ; les autres caisses sont
// prévenues.
func (s *Service) DismissCalls(ctx context.Context, merchantID, locationID string) error {
	removed, err := s.repo.DismissCalls(ctx, merchantID, locationID)
	if err != nil {
		return err
	}
	if removed {
		s.notifyCalls(merchantID, locationID)
	}
	return nil
}

// POSQRCode : QR affiché par la caisse pour une table. Lié à la note ouverte
// (il la suit et disparaît avec elle) ; table libre : lié à la table, puis à
// la note que sa première commande crée. Le même QR est rendu tant qu'il
// sert.
func (s *Service) POSQRCode(ctx context.Context, merchantID, locationID string) (*TableQRCode, error) {
	ok, err := s.repo.tableExists(ctx, merchantID, locationID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, models.ErrNotFound
	}
	orderID, err := s.repo.openOrderID(ctx, merchantID, locationID)
	if err != nil {
		return nil, err
	}
	code, err := s.repo.posQRCode(ctx, merchantID, locationID, orderID)
	if err != nil {
		return nil, err
	}
	if code == "" {
		var order *string
		if orderID != "" {
			order = &orderID
		}
		if code, err = s.repo.insertQRCode(ctx, merchantID, locationID, order, false); err != nil {
			return nil, err
		}
	}
	return &TableQRCode{LocationID: locationID, Code: code, URL: s.qrURL(code)}, nil
}

// ListPrintedQRCodes : tables du plan et leur QR imprimé.
func (s *Service) ListPrintedQRCodes(ctx context.Context, merchantID string) ([]TableQRCode, error) {
	codes, err := s.repo.ListPrintedQRCodes(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	for i := range codes {
		codes[i].URL = s.qrURL(codes[i].Code)
	}
	return codes, nil
}

// CreatePrintedQRCodes crée les QR imprimés manquants puis renvoie la liste.
func (s *Service) CreatePrintedQRCodes(ctx context.Context, merchantID string, req CreatePrintedQRCodesRequest) ([]TableQRCode, error) {
	if _, err := s.repo.CreateMissingPrintedQRCodes(ctx, merchantID, req.LocationIDs); err != nil {
		return nil, err
	}
	return s.ListPrintedQRCodes(ctx, merchantID)
}

// RegeneratePrintedQRCode : nouveau QR imprimé, l'ancien ne mène plus nulle
// part (« table indisponible »).
func (s *Service) RegeneratePrintedQRCode(ctx context.Context, merchantID, locationID string) (*TableQRCode, error) {
	code, err := s.repo.RegeneratePrintedQRCode(ctx, merchantID, locationID)
	if err != nil {
		return nil, err
	}
	return &TableQRCode{LocationID: locationID, Code: code, URL: s.qrURL(code)}, nil
}
