package reservation

import (
	"context"
	"errors"
	"net/http"

	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingevents"
	"welloresto-api/internal/modules/bookingguarantee"

	"github.com/go-chi/chi/v5"
)

// Empreinte bancaire des réservations en ligne (docs/reservation-empreinte.md
// §5) : ce que la réservation publique demande au module bookingguarantee.
type Guarantee interface {
	PublicConfig(ctx context.Context, merchantID string) *bookingguarantee.PublicConfig
	Requirement(ctx context.Context, merchantID string, partySize int) *bookingguarantee.Requirement
	CreateAwaiting(txCtx context.Context, in bookingguarantee.AwaitingInput) bool
	StartCheckout(ctx context.Context, in bookingguarantee.StartInput) bookingguarantee.CheckoutStart
	PublicView(ctx context.Context, merchantID, bookingID string) *bookingguarantee.PublicView
	PublicStatus(ctx context.Context, merchantID, bookingID string) (*bookingguarantee.PublicStatus, error)
	Retry(ctx context.Context, in bookingguarantee.StartInput) (*bookingguarantee.PublicView, error)
	PaymentURL(ctx context.Context, merchantID, bookingID string) (string, error)
	CancellationIsLate(ctx context.Context, merchantID, bookingID string) bool
	AfterPublicCancel(ctx context.Context, merchantID, bookingID string, late bool)
	SyncBookingAsync(merchantID, bookingID, source, actor string)
}

// SetGuarantee branche l'empreinte bancaire (optionnelle : sans elle, la
// réservation en ligne fonctionne comme avant).
func (s *reservationService) SetGuarantee(g Guarantee) {
	s.guarantee = g
}

// GuaranteeStatusResponse : réponse de GET /rsv/{slug}/booking/{n}/guarantee-status.
type GuaranteeStatusResponse struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	*bookingguarantee.PublicStatus
}

// GuaranteeRetryResponse : réponse de POST /rsv/{slug}/booking/{n}/guarantee/retry.
type GuaranteeRetryResponse struct {
	Status    string                       `json:"status"`
	Error     string                       `json:"error,omitempty"`
	Guarantee *bookingguarantee.PublicView `json:"guarantee,omitempty"`
}

// errGuaranteeOff : empreinte non branchée ou réservation introuvable.
var errGuaranteeOff = errors.New("guarantee unavailable")

func (s *reservationService) guaranteeBooking(ctx context.Context, qr, bookingNumber string) (*Merchant, *BookingData, error) {
	if s.guarantee == nil {
		return nil, nil, errGuaranteeOff
	}
	merchant, err := s.repo.GetMerchantByQR(ctx, qr)
	if err != nil || merchant == nil {
		return nil, nil, errGuaranteeOff
	}
	stored, err := s.repo.GetBookingByNumber(ctx, bookingNumber, merchant.MerchantID)
	if err != nil || stored == nil {
		return nil, nil, errGuaranteeOff
	}
	return merchant, stored, nil
}

// GuaranteeStatus : état de la réservation et de son empreinte (la page de
// retour l'interroge toutes les 2 s après l'enregistrement de la carte).
func (s *reservationService) GuaranteeStatus(ctx context.Context, qr, bookingNumber string) (GuaranteeStatusResponse, int) {
	merchant, stored, err := s.guaranteeBooking(ctx, qr, bookingNumber)
	if err != nil {
		return GuaranteeStatusResponse{Status: "0", Error: "Booking not found"}, http.StatusNotFound
	}
	st, err := s.guarantee.PublicStatus(ctx, merchant.MerchantID, stored.BookingID)
	if err != nil {
		return guaranteeErrorResponse[GuaranteeStatusResponse](err, func(code, msg string) GuaranteeStatusResponse {
			return GuaranteeStatusResponse{Status: code, Error: msg}
		})
	}
	return GuaranteeStatusResponse{Status: "1", PublicStatus: st}, http.StatusOK
}

// RetryGuarantee : nouvelle session d'enregistrement de carte.
func (s *reservationService) RetryGuarantee(ctx context.Context, qr, bookingNumber string) (GuaranteeRetryResponse, int) {
	merchant, stored, err := s.guaranteeBooking(ctx, qr, bookingNumber)
	if err != nil {
		return GuaranteeRetryResponse{Status: "0", Error: "Booking not found"}, http.StatusNotFound
	}
	name, email, phone, _ := s.repo.GetBookingCustomerContact(ctx, bookingNumber, merchant.MerchantID)
	view, err := s.guarantee.Retry(ctx, bookingguarantee.StartInput{
		MerchantID:    merchant.MerchantID,
		BookingID:     stored.BookingID,
		BookingNumber: bookingNumber,
		MerchantSlug:  qr,
		CustomerName:  name,
		CustomerEmail: email,
		CustomerPhone: phone,
	})
	if err != nil {
		return guaranteeErrorResponse[GuaranteeRetryResponse](err, func(code, msg string) GuaranteeRetryResponse {
			return GuaranteeRetryResponse{Status: code, Error: msg}
		})
	}
	return GuaranteeRetryResponse{Status: "1", Guarantee: view}, http.StatusOK
}

// GuaranteePaymentResponse : réponse de GET /rsv/{slug}/booking/{n}/guarantee/payment.
type GuaranteePaymentResponse struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	URL    string `json:"url,omitempty"`
}

// GuaranteePayment : adresse de la page de paiement des frais demandés par le
// restaurant (lien court envoyé par SMS).
func (s *reservationService) GuaranteePayment(ctx context.Context, qr, bookingNumber string) (GuaranteePaymentResponse, int) {
	merchant, stored, err := s.guaranteeBooking(ctx, qr, bookingNumber)
	if err != nil {
		return GuaranteePaymentResponse{Status: "0", Error: "Booking not found"}, http.StatusNotFound
	}
	url, err := s.guarantee.PaymentURL(ctx, merchant.MerchantID, stored.BookingID)
	if err != nil {
		return guaranteeErrorResponse[GuaranteePaymentResponse](err, func(code, msg string) GuaranteePaymentResponse {
			return GuaranteePaymentResponse{Status: code, Error: msg}
		})
	}
	return GuaranteePaymentResponse{Status: "1", URL: url}, http.StatusOK
}

// guaranteeErrorResponse : refus du module (code et statut HTTP) ou erreur
// technique (500).
func guaranteeErrorResponse[T any](err error, build func(code, msg string) T) (T, int) {
	var ge *bookingguarantee.Error
	if errors.As(err, &ge) {
		return build(ge.Code, ge.Message), ge.HTTPStatus
	}
	return build("-2", "Internal error"), http.StatusInternalServerError
}

// guaranteeSyncAfterPublicUpdate : la réservation modifiée en ligne (date)
// déplace l'échéance de l'empreinte.
func (s *reservationService) guaranteeSyncAfterPublicUpdate(merchantID, bookingID string) {
	if s.guarantee != nil {
		s.guarantee.SyncBookingAsync(merchantID, bookingID, bookingevents.SourcePublic, "")
	}
}

// HandleGuaranteeStatus : GET /rsv/{slug}/booking/{booking_id}/guarantee-status.
func (h *ReservationHandler) HandleGuaranteeStatus(w http.ResponseWriter, r *http.Request) {
	resp, status := h.svc.GuaranteeStatus(r.Context(), chi.URLParam(r, "slug"), chi.URLParam(r, "booking_id"))
	models.SendJSON(w, status, "rsv", "guarantee.status", resp)
}

// HandleGuaranteePayment : GET /rsv/{slug}/booking/{booking_id}/guarantee/payment.
func (h *ReservationHandler) HandleGuaranteePayment(w http.ResponseWriter, r *http.Request) {
	resp, status := h.svc.GuaranteePayment(r.Context(), chi.URLParam(r, "slug"), chi.URLParam(r, "booking_id"))
	models.SendJSON(w, status, "rsv", "guarantee.payment", resp)
}

// HandleGuaranteeRetry : POST /rsv/{slug}/booking/{booking_id}/guarantee/retry.
func (h *ReservationHandler) HandleGuaranteeRetry(w http.ResponseWriter, r *http.Request) {
	resp, status := h.svc.RetryGuarantee(r.Context(), chi.URLParam(r, "slug"), chi.URLParam(r, "booking_id"))
	models.SendJSON(w, status, "rsv", "guarantee.retry", resp)
}
