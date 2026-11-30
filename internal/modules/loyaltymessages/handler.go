package loyaltymessages

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"welloresto-api/internal/helpers"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
)

const module = "loyalty_messages"

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// ClientKey : limitation par visiteur des routes publiques.
func ClientKey(r *http.Request) (string, error) {
	return "loyalty-optout:" + helpers.ProxyClientIP(r), nil
}

// GetSettings handles GET /customers/loyalty-settings.
func (h *Handler) GetSettings(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	view, err := h.svc.Settings(r.Context(), user.MerchantID)
	if err != nil {
		models.SendErrorJSON(w, module, "get_settings", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "get_settings", view)
}

// SaveSettings handles PUT /customers/loyalty-settings.
func (h *Handler) SaveSettings(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	var body Settings
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		models.SendJSON(w, http.StatusBadRequest, module, "save_settings", map[string]string{"error": "invalid_request"})
		return
	}
	view, err := h.svc.SaveSettings(r.Context(), user.MerchantID, body)
	if errors.Is(err, ErrInvalidSettings) {
		models.SendJSON(w, http.StatusBadRequest, module, "save_settings", map[string]string{
			"error": err.Error(), "message": "Le rappel se règle entre 1 et 30 jours avant la fin de la récompense."})
		return
	}
	if err != nil {
		models.SendErrorJSON(w, module, "save_settings", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "save_settings", view)
}

// SendTest handles POST /customers/loyalty-settings/test : annonce d'exemple
// envoyée par e-mail à l'utilisateur connecté.
func (h *Handler) SendTest(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	err := h.svc.SendTest(r.Context(), user.MerchantID, user.Email)
	switch {
	case errors.Is(err, ErrMissingRecipient):
		models.SendJSON(w, http.StatusBadRequest, module, "send_test", map[string]string{"error": err.Error()})
	case errors.Is(err, ErrNotConfigured):
		models.SendJSON(w, http.StatusServiceUnavailable, module, "send_test", map[string]string{"error": err.Error()})
	case err != nil:
		models.SendJSON(w, http.StatusBadGateway, module, "send_test", map[string]string{"error": "send_failed"})
	default:
		models.SendJSON(w, http.StatusOK, module, "send_test", map[string]string{"sent_to": user.Email})
	}
}

// GetInfo handles GET /scannorder/loyalty-messages/{token} (public).
func (h *Handler) GetInfo(w http.ResponseWriter, r *http.Request) {
	info, err := h.svc.Info(r.Context(), chi.URLParam(r, "token"))
	if err != nil {
		models.SendErrorJSON(w, module, "get_info", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "get_info", info)
}

// OptOut handles POST /scannorder/loyalty-messages/{token}/opt-out (public).
func (h *Handler) OptOut(w http.ResponseWriter, r *http.Request) {
	h.setOptOut(w, r, true, "opt_out")
}

// OptIn handles POST /scannorder/loyalty-messages/{token}/opt-in (public) :
// annule une désinscription faite par erreur.
func (h *Handler) OptIn(w http.ResponseWriter, r *http.Request) {
	h.setOptOut(w, r, false, "opt_in")
}

func (h *Handler) setOptOut(w http.ResponseWriter, r *http.Request, optedOut bool, fn string) {
	info, err := h.svc.SetOptOut(r.Context(), chi.URLParam(r, "token"), optedOut)
	if err != nil {
		models.SendErrorJSON(w, module, fn, err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, fn, info)
}
