package bookingguarantee

import (
	"encoding/json"
	"errors"
	"net/http"

	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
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
