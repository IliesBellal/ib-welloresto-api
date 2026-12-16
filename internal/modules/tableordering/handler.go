package tableordering

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"

	"github.com/go-chi/chi/v5"
)

// Routes de la caisse et du back-office (docs/commande-a-table.md §5).

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

const module = "locations"

func merchantID(r *http.Request) (string, error) {
	user, err := middleware.UserFromContext(r.Context())
	if err != nil {
		return "", err
	}
	return user.MerchantID, nil
}

func locationID(r *http.Request) (string, error) {
	id := chi.URLParam(r, "location_id")
	if n, err := strconv.ParseInt(id, 10, 32); err != nil || n <= 0 {
		return "", fmt.Errorf("%w: location_id", models.ErrInvalidInput)
	}
	return id, nil
}

// ListCalls : GET /locations/calls
func (h *Handler) ListCalls(w http.ResponseWriter, r *http.Request) {
	mid, err := merchantID(r)
	if err != nil {
		models.SendErrorJSON(w, module, "list_calls", err)
		return
	}
	calls, err := h.svc.ListCalls(r.Context(), mid)
	if err != nil {
		models.SendErrorJSON(w, module, "list_calls", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "list_calls", calls)
}

// DismissCalls : DELETE /locations/{location_id}/calls
func (h *Handler) DismissCalls(w http.ResponseWriter, r *http.Request) {
	mid, err := merchantID(r)
	if err != nil {
		models.SendErrorJSON(w, module, "dismiss_calls", err)
		return
	}
	lid, err := locationID(r)
	if err != nil {
		models.SendErrorJSON(w, module, "dismiss_calls", err)
		return
	}
	if err := h.svc.DismissCalls(r.Context(), mid, lid); err != nil {
		models.SendErrorJSON(w, module, "dismiss_calls", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "dismiss_calls", map[string]string{"status": "1"})
}

// POSQRCode : POST /locations/{location_id}/qrcode
func (h *Handler) POSQRCode(w http.ResponseWriter, r *http.Request) {
	mid, err := merchantID(r)
	if err != nil {
		models.SendErrorJSON(w, module, "pos_qrcode", err)
		return
	}
	lid, err := locationID(r)
	if err != nil {
		models.SendErrorJSON(w, module, "pos_qrcode", err)
		return
	}
	qr, err := h.svc.POSQRCode(r.Context(), mid, lid)
	if err != nil {
		models.SendErrorJSON(w, module, "pos_qrcode", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "pos_qrcode", qr)
}

// ListPrintedQRCodes : GET /locations/qrcodes
func (h *Handler) ListPrintedQRCodes(w http.ResponseWriter, r *http.Request) {
	mid, err := merchantID(r)
	if err != nil {
		models.SendErrorJSON(w, module, "list_qrcodes", err)
		return
	}
	codes, err := h.svc.ListPrintedQRCodes(r.Context(), mid)
	if err != nil {
		models.SendErrorJSON(w, module, "list_qrcodes", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "list_qrcodes", codes)
}

// CreatePrintedQRCodes : POST /locations/qrcodes
func (h *Handler) CreatePrintedQRCodes(w http.ResponseWriter, r *http.Request) {
	mid, err := merchantID(r)
	if err != nil {
		models.SendErrorJSON(w, module, "create_qrcodes", err)
		return
	}
	var req CreatePrintedQRCodesRequest
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			models.SendErrorJSON(w, module, "create_qrcodes", models.ErrInvalidRequestBody)
			return
		}
	}
	for _, id := range req.LocationIDs {
		if n, err := strconv.ParseInt(id, 10, 32); err != nil || n <= 0 {
			models.SendErrorJSON(w, module, "create_qrcodes", fmt.Errorf("%w: location_ids", models.ErrInvalidInput))
			return
		}
	}
	codes, err := h.svc.CreatePrintedQRCodes(r.Context(), mid, req)
	if err != nil {
		models.SendErrorJSON(w, module, "create_qrcodes", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "create_qrcodes", codes)
}

// RegeneratePrintedQRCode : POST /locations/{location_id}/qrcodes/regenerate
func (h *Handler) RegeneratePrintedQRCode(w http.ResponseWriter, r *http.Request) {
	mid, err := merchantID(r)
	if err != nil {
		models.SendErrorJSON(w, module, "regenerate_qrcode", err)
		return
	}
	lid, err := locationID(r)
	if err != nil {
		models.SendErrorJSON(w, module, "regenerate_qrcode", err)
		return
	}
	qr, err := h.svc.RegeneratePrintedQRCode(r.Context(), mid, lid)
	if err != nil {
		models.SendErrorJSON(w, module, "regenerate_qrcode", err)
		return
	}
	models.SendJSON(w, http.StatusOK, module, "regenerate_qrcode", qr)
}
