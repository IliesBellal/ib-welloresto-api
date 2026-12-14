package locations

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"welloresto-api/internal/models"

	"github.com/go-chi/chi/v5"
)

// Routes /locations/combinations (lot E, docs/reservation-tables.md §4.3),
// permission seating_plan.manage.

func writeCombinationError(w http.ResponseWriter, action string, err error) {
	var ce *CombinationError
	if errors.As(err, &ce) {
		models.SendJSON(w, ce.HTTPStatus, "locations", action, map[string]string{
			"status":  ce.Code,
			"error":   ce.Code,
			"message": ce.Message,
		})
		return
	}
	models.SendErrorJSON(w, "locations", action, err)
}

func combinationID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "combination_id"), 10, 64)
	return id, err == nil && id > 0
}

func (h *LocationsHandler) ListCombinations(w http.ResponseWriter, r *http.Request) {
	res, err := h.locationsService.ListCombinations(r.Context())
	if err != nil {
		writeCombinationError(w, "list_combinations", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "locations", "list_combinations", res)
}

func (h *LocationsHandler) RecomputeCombinations(w http.ResponseWriter, r *http.Request) {
	res, err := h.locationsService.RecomputeCombinations(r.Context())
	if err != nil {
		writeCombinationError(w, "recompute_combinations", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "locations", "recompute_combinations", res)
}

func (h *LocationsHandler) CreateCombination(w http.ResponseWriter, r *http.Request) {
	var payload CreateCombinationRequest
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		models.SendJSON(w, http.StatusBadRequest, "locations", "create_combination", map[string]string{"error": "invalid_body"})
		return
	}
	res, err := h.locationsService.CreateCombination(r.Context(), payload)
	if err != nil {
		writeCombinationError(w, "create_combination", err)
		return
	}
	models.SendJSON(w, http.StatusCreated, "locations", "create_combination", res)
}

func (h *LocationsHandler) UpdateCombination(w http.ResponseWriter, r *http.Request) {
	id, ok := combinationID(r)
	if !ok {
		writeCombinationError(w, "update_combination", errCombinationNotFound)
		return
	}
	var payload UpdateCombinationRequest
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		models.SendJSON(w, http.StatusBadRequest, "locations", "update_combination", map[string]string{"error": "invalid_body"})
		return
	}
	res, err := h.locationsService.UpdateCombination(r.Context(), id, payload)
	if err != nil {
		writeCombinationError(w, "update_combination", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "locations", "update_combination", res)
}

func (h *LocationsHandler) DeleteCombination(w http.ResponseWriter, r *http.Request) {
	id, ok := combinationID(r)
	if !ok {
		writeCombinationError(w, "delete_combination", errCombinationNotFound)
		return
	}
	if err := h.locationsService.DeleteCombination(r.Context(), id); err != nil {
		writeCombinationError(w, "delete_combination", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "locations", "delete_combination", map[string]string{"status": "1"})
}
