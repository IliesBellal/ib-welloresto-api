package bookingwidget

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"welloresto-api/internal/helpers"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
)

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

func writeError(w http.ResponseWriter, action string, err error) {
	var we *Error
	if errors.As(err, &we) {
		models.SendJSON(w, we.HTTPStatus, module, action, map[string]string{
			"status":  we.Code,
			"error":   we.Code,
			"message": we.Message,
		})
		return
	}
	models.SendErrorJSON(w, module, action, err)
}

// GetSettings : GET /bookings/widget (permission bookings.manage).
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

// PutSettings : PUT /bookings/widget (permission bookings.manage).
func (h *Handler) PutSettings(w http.ResponseWriter, r *http.Request) {
	user, err := middleware.UserFromContext(r.Context())
	if err != nil {
		models.SendErrorJSON(w, module, "put_settings", err)
		return
	}
	var in Settings
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		models.SendErrorJSON(w, module, "put_settings", models.ErrInvalidRequestBody)
		return
	}
	v, err := h.svc.PutSettings(r.Context(), user.MerchantID, in)
	if err != nil {
		writeError(w, "put_settings", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "put_settings", v)
}

// PublicConfig : GET /rsv/{slug}/widget-config, public, toute origine
// (middleware.CORSHandler). Mise en cache 5 min par le navigateur ; une
// erreur n'est pas mise en cache (le script affiche alors son bouton par
// défaut).
func (h *Handler) PublicConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.svc.PublicConfig(r.Context(), chi.URLParam(r, "slug"))
	if err != nil {
		models.SendErrorJSON(w, module, "widget_config", err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	models.SendJSON(w, http.StatusOK, module, "widget_config", cfg)
}

// RecordEvents : POST /rsv/events, public, toute origine. 204 ; 400 pour un
// corps illisible ou un lot vide / trop gros. Corps accepté quel que soit son
// Content-Type (navigator.sendBeacon envoie du text/plain, sans requête
// préalable).
func (h *Handler) RecordEvents(w http.ResponseWriter, r *http.Request) {
	if helpers.IsAutomatedUserAgent(r.UserAgent()) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var req EventsRequest
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		models.SendErrorJSON(w, module, "record_events", models.ErrInvalidRequestBody)
		return
	}
	if err := h.svc.RecordEvents(r.Context(), req); err != nil {
		models.SendErrorJSON(w, module, "record_events", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
