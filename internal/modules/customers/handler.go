package customers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/customers/importer"

	"github.com/go-chi/chi/v5"
)

type CustomersHandler struct {
	svc *CustomersService
}

func NewCustomersHandler(s *CustomersService) *CustomersHandler {
	return &CustomersHandler{svc: s}
}

func (h *CustomersHandler) GetCustomerLoyalty(w http.ResponseWriter, r *http.Request) {
	token := helpers.ExtractToken(r)
	if strings.TrimSpace(token) == "" {
		models.SendJSON(w, http.StatusUnauthorized, "customers", "get_loyalty", map[string]string{"error": "missing_token"})
		return
	}

	ctx := r.Context()
	customerID := chi.URLParam(r, "customer_id")

	result, err := h.svc.GetCustomerLoyalty(ctx, token, customerID)
	if err != nil {
		models.SendErrorJSON(w, "customers", "get_loyalty", err)
		return
	}

	models.SendJSON(w, http.StatusOK, "customers", "get_loyalty", map[string]interface{}{
		"status":  "success",
		"loyalty": result,
	})
}

func (h *CustomersHandler) GetLoyaltyPrograms(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token := helpers.ExtractToken(r)
	if strings.TrimSpace(token) == "" {
		models.SendJSON(w, http.StatusUnauthorized, "customers", "get_loyalty_programs", map[string]string{"error": "missing_token"})
		return
	}

	result, err := h.svc.GetLoyaltyPrograms(ctx, token)
	if err != nil {
		models.SendErrorJSON(w, "customers", "get_loyalty_programs", err)
		return
	}

	models.SendJSON(w, http.StatusOK, "customers", "get_loyalty_programs", result)
}

func (h *CustomersHandler) GetLoyaltyProgram(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token := helpers.ExtractToken(r)
	if strings.TrimSpace(token) == "" {
		models.SendJSON(w, http.StatusUnauthorized, "customers", "get_loyalty_program", map[string]string{"error": "missing_token"})
		return
	}

	loyaltyProgramID := strings.TrimSpace(chi.URLParam(r, "loyalty_program_id"))
	if loyaltyProgramID == "" {
		models.SendJSON(w, http.StatusBadRequest, "customers", "get_loyalty_program", map[string]string{"error": "missing_loyalty_program_id"})
		return
	}

	result, err := h.svc.GetLoyaltyProgramByID(ctx, token, loyaltyProgramID)
	if err != nil {
		models.SendErrorJSON(w, "customers", "get_loyalty_program", err)
		return
	}

	models.SendJSON(w, http.StatusOK, "customers", "get_loyalty_program", map[string]interface{}{
		"status":          "success",
		"loyalty_program": result,
	})
}

func (h *CustomersHandler) CreateLoyaltyProgram(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token := helpers.ExtractToken(r)
	if strings.TrimSpace(token) == "" {
		models.SendJSON(w, http.StatusUnauthorized, "customers", "create_loyalty_program", map[string]string{"error": "missing_token"})
		return
	}

	var req CreateLoyaltyProgramRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		models.SendJSON(w, http.StatusBadRequest, "customers", "create_loyalty_program", map[string]string{"error": "invalid_request"})
		return
	}

	result, err := h.svc.CreateLoyaltyProgram(ctx, token, &req)
	if err != nil {
		models.SendErrorJSON(w, "customers", "create_loyalty_program", err)
		return
	}

	models.SendJSON(w, http.StatusCreated, "customers", "create_loyalty_program", map[string]interface{}{
		"status":          "success",
		"loyalty_program": result,
	})
}

func (h *CustomersHandler) UpdateLoyaltyProgram(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token := helpers.ExtractToken(r)
	if strings.TrimSpace(token) == "" {
		models.SendJSON(w, http.StatusUnauthorized, "customers", "update_loyalty_program", map[string]string{"error": "missing_token"})
		return
	}

	loyaltyProgramID := strings.TrimSpace(chi.URLParam(r, "loyalty_program_id"))
	if loyaltyProgramID == "" {
		models.SendJSON(w, http.StatusBadRequest, "customers", "update_loyalty_program", map[string]string{"error": "missing_loyalty_program_id"})
		return
	}

	var req UpdateLoyaltyProgramRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		models.SendJSON(w, http.StatusBadRequest, "customers", "update_loyalty_program", map[string]string{"error": "invalid_request"})
		return
	}

	result, err := h.svc.UpdateLoyaltyProgram(ctx, token, loyaltyProgramID, &req)
	if err != nil {
		models.SendErrorJSON(w, "customers", "update_loyalty_program", err)
		return
	}

	models.SendJSON(w, http.StatusOK, "customers", "update_loyalty_program", map[string]interface{}{
		"status":          "success",
		"loyalty_program": result,
	})
}

func (h *CustomersHandler) DeleteLoyaltyProgram(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token := helpers.ExtractToken(r)
	if strings.TrimSpace(token) == "" {
		models.SendJSON(w, http.StatusUnauthorized, "customers", "delete_loyalty_program", map[string]string{"error": "missing_token"})
		return
	}

	loyaltyProgramID := strings.TrimSpace(chi.URLParam(r, "loyalty_program_id"))
	if loyaltyProgramID == "" {
		models.SendJSON(w, http.StatusBadRequest, "customers", "delete_loyalty_program", map[string]string{"error": "missing_loyalty_program_id"})
		return
	}

	if err := h.svc.DeleteLoyaltyProgram(ctx, token, loyaltyProgramID); err != nil {
		models.SendErrorJSON(w, "customers", "delete_loyalty_program", err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *CustomersHandler) UpdateLoyaltyProgress(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token := helpers.ExtractToken(r)
	if strings.TrimSpace(token) == "" {
		models.SendJSON(w, http.StatusUnauthorized, "customers", "update_loyalty_progress", map[string]string{"error": "missing_token"})
		return
	}

	customerID := strings.TrimSpace(chi.URLParam(r, "customer_id"))
	loyaltyProgramID := strings.TrimSpace(chi.URLParam(r, "loyalty_program_id"))
	if customerID == "" || loyaltyProgramID == "" {
		models.SendJSON(w, http.StatusBadRequest, "customers", "update_loyalty_progress", map[string]string{"error": "missing_path_params"})
		return
	}

	var body struct {
		CurrentValue int `json:"current_value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		models.SendJSON(w, http.StatusBadRequest, "customers", "update_loyalty_progress", map[string]string{"error": "invalid_request"})
		return
	}

	req := LoyaltyProgressUpdateRequest{
		CustomerID:       customerID,
		LoyaltyProgramID: loyaltyProgramID,
		CurrentValue:     body.CurrentValue,
	}

	result, err := h.svc.UpdateLoyaltyProgress(ctx, token, &req)
	if err != nil {
		models.SendErrorJSON(w, "customers", "update_loyalty_progress", err)
		return
	}

	models.SendJSON(w, http.StatusOK, "customers", "update_loyalty_progress", result)
}

func (h *CustomersHandler) UpdateLoyaltyReward(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token := helpers.ExtractToken(r)
	if strings.TrimSpace(token) == "" {
		models.SendJSON(w, http.StatusUnauthorized, "customers", "update_loyalty_reward", map[string]string{"error": "missing_token"})
		return
	}

	customerID := strings.TrimSpace(chi.URLParam(r, "customer_id"))
	rewardID := strings.TrimSpace(chi.URLParam(r, "reward_id"))
	if customerID == "" || rewardID == "" {
		models.SendJSON(w, http.StatusBadRequest, "customers", "update_loyalty_reward", map[string]string{"error": "missing_path_params"})
		return
	}

	var body struct {
		IsUsed bool `json:"is_used"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		models.SendJSON(w, http.StatusBadRequest, "customers", "update_loyalty_reward", map[string]string{"error": "invalid_request"})
		return
	}

	req := LoyaltyRewardUpdateRequest{
		CustomerID: customerID,
		RewardID:   rewardID,
		IsUsed:     body.IsUsed,
	}

	result, err := h.svc.UpdateLoyaltyReward(ctx, token, &req)
	if err != nil {
		models.SendErrorJSON(w, "customers", "update_loyalty_reward", err)
		return
	}

	models.SendJSON(w, http.StatusOK, "customers", "update_loyalty_reward", result)
}

func (h *CustomersHandler) SearchCustomers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token := helpers.ExtractToken(r)
	if strings.TrimSpace(token) == "" {
		models.SendJSON(w, http.StatusUnauthorized, "customers", "search", map[string]string{"error": "missing_token"})
		return
	}

	search_term := r.URL.Query().Get("term")
	sortField := r.URL.Query().Get("sort_field")
	sortDir := r.URL.Query().Get("sort_dir")

	page := helpers.StringToInt(r.URL.Query().Get("page"))
	if page <= 0 {
		page = 1
	}

	pageSize := helpers.StringToInt(r.URL.Query().Get("page_size"))
	if pageSize <= 0 {
		pageSize = 10
	}

	customerData, err := h.svc.SearchCustomers(ctx, token, search_term, sortField, sortDir, page, pageSize)
	if err != nil {
		models.SendErrorJSON(w, "customers", "search", err)
		return
	}

	models.SendJSON(w, http.StatusOK, "customers", "search", customerData)
}

// GetFrequentCustomers gère GET /customers/frequent?limit=N : les clients les
// plus fidèles du marchand, chargés une fois au démarrage du POS pour être
// proposés avant toute saisie (docs/recherche-clients.md).
func (h *CustomersHandler) GetFrequentCustomers(w http.ResponseWriter, r *http.Request) {
	limit := helpers.StringToInt(r.URL.Query().Get("limit"))

	data, err := h.svc.GetFrequentCustomers(r.Context(), limit)
	if err != nil {
		models.SendErrorJSON(w, "customers", "frequent", err)
		return
	}

	models.SendJSON(w, http.StatusOK, "customers", "frequent", data)
}

// CreateCustomer gère POST /customers : création d'un client unique, ou mise
// à jour d'un client existant si l'email/téléphone fourni collisionne (voir
// CustomersService.CreateCustomer).
func (h *CustomersHandler) CreateCustomer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req CreateCustomerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		models.SendJSON(w, http.StatusBadRequest, "customers", "create", map[string]string{"error": "invalid_request"})
		return
	}

	customerID, created, err := h.svc.CreateCustomer(ctx, req)
	if err != nil {
		var rowErr *importer.RowError
		if errors.As(err, &rowErr) {
			models.SendJSON(w, http.StatusBadRequest, "customers", "create", map[string]string{
				"error":   "invalid_customer",
				"message": err.Error(),
			})
			return
		}
		models.SendErrorJSON(w, "customers", "create", err)
		return
	}

	status := http.StatusCreated
	if !created {
		status = http.StatusOK
	}

	models.SendJSON(w, status, "customers", "create", map[string]interface{}{
		"status":      "success",
		"created":     created,
		"customer_id": *customerID,
	})
}

func (h *CustomersHandler) ListCustomers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token := helpers.ExtractToken(r)
	if strings.TrimSpace(token) == "" {
		models.SendJSON(w, http.StatusUnauthorized, "customers", "list", map[string]string{"error": "missing_token"})
		return
	}

	sortField := r.URL.Query().Get("sort_field")
	sortDir := r.URL.Query().Get("sort_dir")

	page := helpers.StringToInt(r.URL.Query().Get("page"))
	if page <= 0 {
		page = 1
	}

	pageSize := helpers.StringToInt(r.URL.Query().Get("page_size"))
	if pageSize <= 0 {
		pageSize = 10
	}

	// account=debt : clients avec ardoise ; account=credit : avec avance.
	customerData, err := h.svc.ListCustomers(ctx, token, sortField, sortDir, page, pageSize, r.URL.Query().Get("account"))
	if err != nil {
		models.SendErrorJSON(w, "customers", "list", err)
		return
	}

	models.SendJSON(w, http.StatusOK, "customers", "list", customerData)
}

// CreateReward : POST /customers/{customer_id}/rewards — récompense offerte
// depuis la fiche client (docs/fidelite-parcours-et-cadeaux.md §10).
func (h *CustomersHandler) CreateReward(w http.ResponseWriter, r *http.Request) {
	const fn = "create_loyalty_reward"
	customerID := strings.TrimSpace(chi.URLParam(r, "customer_id"))
	if customerID == "" {
		models.SendJSON(w, http.StatusBadRequest, "customers", fn, map[string]string{"error": "missing_path_params"})
		return
	}
	var req CreateRewardRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		models.SendJSON(w, http.StatusBadRequest, "customers", fn, map[string]string{"error": "invalid_request"})
		return
	}
	rewardID, err := h.svc.CreateReward(r.Context(), customerID, &req)
	switch {
	case err == nil:
		models.SendJSON(w, http.StatusCreated, "customers", fn, map[string]string{"status": "success", "reward_id": rewardID})
	case errors.Is(err, sql.ErrNoRows):
		models.SendJSON(w, http.StatusNotFound, "customers", fn, map[string]string{"error": "customer_not_found"})
	case errors.Is(err, ErrCustomerNotReachable):
		models.SendJSON(w, http.StatusUnprocessableEntity, "customers", fn, map[string]string{
			"error": "customer_not_reachable", "message": "Ajoutez un téléphone ou un e-mail à la fiche pour lui offrir une récompense."})
	case errors.Is(err, models.ErrInvalidRequestBody):
		models.SendJSON(w, http.StatusBadRequest, "customers", fn, map[string]string{"error": "invalid_request", "message": err.Error()})
	default:
		models.SendErrorJSON(w, "customers", fn, err)
	}
}

// DeleteReward : DELETE /customers/{customer_id}/rewards/{reward_id} —
// suppression (logique) d'une récompense non utilisée.
func (h *CustomersHandler) DeleteReward(w http.ResponseWriter, r *http.Request) {
	const fn = "delete_loyalty_reward"
	customerID := strings.TrimSpace(chi.URLParam(r, "customer_id"))
	rewardID := strings.TrimSpace(chi.URLParam(r, "reward_id"))
	if customerID == "" || rewardID == "" {
		models.SendJSON(w, http.StatusBadRequest, "customers", fn, map[string]string{"error": "missing_path_params"})
		return
	}
	err := h.svc.RevokeReward(r.Context(), customerID, rewardID)
	switch {
	case err == nil:
		models.SendJSON(w, http.StatusOK, "customers", fn, map[string]string{"status": "success"})
	case errors.Is(err, ErrRewardNotRevocable):
		models.SendJSON(w, http.StatusConflict, "customers", fn, map[string]string{
			"error": "reward_not_revocable", "message": "Cette récompense est déjà utilisée ou supprimée."})
	default:
		models.SendErrorJSON(w, "customers", fn, err)
	}
}
