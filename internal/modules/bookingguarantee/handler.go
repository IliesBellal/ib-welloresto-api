package bookingguarantee

import (
	"encoding/json"
	"errors"
	"net/http"

	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"

	"github.com/go-chi/chi/v5"
)

const module = "booking_guarantee"

// Handler : routes du personnel (/bookings/...).
type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// writeError : refus métier (code stable + message en français) ou erreur
// générique.
func writeError(w http.ResponseWriter, action string, err error) {
	var ge *Error
	if errors.As(err, &ge) {
		models.SendJSON(w, ge.HTTPStatus, module, action, map[string]string{
			"status":  ge.Code,
			"error":   ge.Code,
			"message": ge.Message,
		})
		return
	}
	models.SendErrorJSON(w, module, action, err)
}

// GetSettings : GET /bookings/settings/guarantee.
func (h *Handler) GetSettings(w http.ResponseWriter, r *http.Request) {
	user, err := middleware.UserFromContext(r.Context())
	if err != nil {
		models.SendErrorJSON(w, module, "get_settings", err)
		return
	}
	v, err := h.svc.GetSettings(r.Context(), user.MerchantID)
	if err != nil {
		writeError(w, "get_settings", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "get_settings", v)
}

// PutSettings : PUT /bookings/settings/guarantee (permission bookings.manage).
func (h *Handler) PutSettings(w http.ResponseWriter, r *http.Request) {
	user, err := middleware.UserFromContext(r.Context())
	if err != nil {
		models.SendErrorJSON(w, module, "put_settings", err)
		return
	}
	var st Settings
	if err := json.NewDecoder(r.Body).Decode(&st); err != nil {
		models.SendErrorJSON(w, module, "put_settings", models.ErrInvalidRequestBody)
		return
	}
	v, err := h.svc.PutSettings(r.Context(), user.MerchantID, st)
	if err != nil {
		writeError(w, "put_settings", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "put_settings", v)
}

// actionBody : corps des actions du personnel (§7.1).
type actionBody struct {
	AmountCents int    `json:"amount_cents"`
	Channel     string `json:"channel"`
	Reason      string `json:"reason"`
	Source      string `json:"source"`
}

// staffAction lit l'utilisateur, la réservation et le corps (facultatif pour
// la libération).
func staffAction(w http.ResponseWriter, r *http.Request, action string, body *actionBody) (merchantID, userID, bookingID string, ok bool) {
	user, err := middleware.UserFromContext(r.Context())
	if err != nil {
		models.SendErrorJSON(w, module, action, err)
		return "", "", "", false
	}
	if body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(body); err != nil {
			models.SendErrorJSON(w, module, action, models.ErrInvalidRequestBody)
			return "", "", "", false
		}
	}
	return user.MerchantID, user.UserID, chi.URLParam(r, "booking_id"), true
}

// Detail : GET /bookings/{booking_id}/guarantee.
func (h *Handler) Detail(w http.ResponseWriter, r *http.Request) {
	merchantID, _, bookingID, ok := staffAction(w, r, "detail", nil)
	if !ok {
		return
	}
	d, err := h.svc.Detail(r.Context(), merchantID, bookingID)
	if err != nil {
		writeError(w, "detail", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "detail", d)
}

// Charge : POST /bookings/{booking_id}/guarantee/charge.
func (h *Handler) Charge(w http.ResponseWriter, r *http.Request) {
	var body actionBody
	merchantID, userID, bookingID, ok := staffAction(w, r, "charge", &body)
	if !ok {
		return
	}
	res, err := h.svc.Charge(r.Context(), ChargeInput{
		MerchantID: merchantID, BookingID: bookingID, AmountCents: body.AmountCents,
		Source: body.Source, ActorUserID: userID,
	})
	if err != nil {
		writeError(w, "charge", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "charge", res)
}

// PaymentLink : POST /bookings/{booking_id}/guarantee/payment-link.
func (h *Handler) PaymentLink(w http.ResponseWriter, r *http.Request) {
	var body actionBody
	merchantID, userID, bookingID, ok := staffAction(w, r, "payment_link", &body)
	if !ok {
		return
	}
	res, err := h.svc.SendPaymentLink(r.Context(), PaymentLinkInput{
		MerchantID: merchantID, BookingID: bookingID, AmountCents: body.AmountCents,
		Channel: body.Channel, Source: body.Source, ActorUserID: userID,
	})
	if err != nil {
		writeError(w, "payment_link", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "payment_link", res)
}

// Release : POST /bookings/{booking_id}/guarantee/release.
func (h *Handler) Release(w http.ResponseWriter, r *http.Request) {
	var body actionBody
	merchantID, userID, bookingID, ok := staffAction(w, r, "release", &body)
	if !ok {
		return
	}
	d, err := h.svc.Release(r.Context(), ReleaseInput{
		MerchantID: merchantID, BookingID: bookingID, Reason: body.Reason,
		Source: body.Source, ActorUserID: userID,
	})
	if err != nil {
		writeError(w, "release", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "release", d)
}

// Refund : POST /bookings/{booking_id}/guarantee/refund.
func (h *Handler) Refund(w http.ResponseWriter, r *http.Request) {
	var body actionBody
	merchantID, userID, bookingID, ok := staffAction(w, r, "refund", &body)
	if !ok {
		return
	}
	res, err := h.svc.Refund(r.Context(), RefundInput{
		MerchantID: merchantID, BookingID: bookingID, AmountCents: body.AmountCents,
		Reason: body.Reason, Source: body.Source, ActorUserID: userID,
	})
	if err != nil {
		writeError(w, "refund", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "refund", res)
}

// List : GET /bookings/guarantees?filter=to_process (seul filtre connu).
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	user, err := middleware.UserFromContext(r.Context())
	if err != nil {
		models.SendErrorJSON(w, module, "list", err)
		return
	}
	if f := r.URL.Query().Get("filter"); f != "" && f != "to_process" {
		models.SendErrorJSON(w, module, "list", models.ErrInvalidRequestBody)
		return
	}
	items, err := h.svc.ToProcess(r.Context(), user.MerchantID)
	if err != nil {
		writeError(w, "list", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "list", items)
}
