package customers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/audit"
	"welloresto-api/internal/modules/customers/importer"

	"go.uber.org/zap"
)

type CustomersService struct {
	customerRepo *CustomersRepository
	auditService audit.AuditService
}

func NewCustomersService(_customerRepo *CustomersRepository, _auditService audit.AuditService) *CustomersService {
	return &CustomersService{
		customerRepo: _customerRepo,
		auditService: _auditService,
	}
}

func (s *CustomersService) UpdateOrCreateCustomer(ctx context.Context, params map[string]interface{}) (map[string]interface{}, error) {
	// TODO: Implémentation complète plus tard
	return map[string]interface{}{
		"status":      "success",
		"customer_id": params["customer_id"],
	}, nil
}

// GetCustomerByID récupère un client par son ID, scopé au merchant. Retourne sql.ErrNoRows si introuvable.
func (s *CustomersService) GetCustomerByID(ctx context.Context, merchantID, customerID string) (*models.Customer, error) {
	return s.customerRepo.GetCustomerByID(ctx, customerID, merchantID)
}

// FindCustomerByEmail recherche un client existant par email (insensible à la casse). Retourne sql.ErrNoRows si introuvable.
func (s *CustomersService) FindCustomerByEmail(ctx context.Context, merchantID, email string) (*models.Customer, error) {
	return s.customerRepo.FindCustomerByEmail(ctx, email, merchantID)
}

// UpsertCustomer crée ou met à jour partiellement un client (seuls les champs non-vides du modèle sont écrits).
func (s *CustomersService) UpsertCustomer(ctx context.Context, c *models.Customer) (*string, error) {
	return s.customerRepo.UpdateOrCreateCustomer(ctx, c)
}

// CreateCustomer crée un client unique (endpoint POST /customers), en
// réutilisant la validation de la saisie manuelle en masse
// (importer.BuildManualCustomerImport, mêmes règles que "Saisir plusieurs
// clients" côté front) et le mapping canonique->models.Customer déjà écrit
// pour le commit d'import (importer.BuildCommitCustomer).
//
// Si un client existant du même marchand partage l'email ou le téléphone
// fourni, il est mis à jour (partiellement — les champs non fournis restent
// intacts) plutôt que d'échouer : décision produit alignée sur ce que fait
// déjà le commit d'import en cas de doublon détecté.
func (s *CustomersService) CreateCustomer(ctx context.Context, req CreateCustomerRequest) (*string, bool, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, false, err
	}

	parsed, err := importer.BuildManualCustomerImport([]importer.ManualCustomerInput{req.toManualCustomerInput()})
	if err != nil {
		return nil, false, err
	}
	canonical := parsed.Customers[0]

	customer := importer.BuildCommitCustomer(user.MerchantID, canonical)

	existingID, err := s.findExistingCustomerID(ctx, user.MerchantID, canonical.Email, canonical.Phone)
	if err != nil {
		return nil, false, err
	}

	created := existingID == nil
	if !created {
		customer.CustomerID = existingID
	}

	id, err := s.customerRepo.UpdateOrCreateCustomer(ctx, &customer)
	if err != nil {
		return nil, false, err
	}

	if s.auditService != nil {
		action := "customer_created"
		if !created {
			action = "customer_updated"
		}
		_ = s.auditService.LogChange(ctx, user.MerchantID, user.UserID, action, models.ResourceCustomer, *id, nil, customer)
	}

	return id, created, nil
}

// findExistingCustomerID cherche un client déjà rattaché au marchand par
// email (priorité) puis par téléphone. Retourne (nil, nil) si aucune
// collision — sql.ErrNoRows n'est pas une erreur ici.
func (s *CustomersService) findExistingCustomerID(ctx context.Context, merchantID string, email, phone *string) (*string, error) {
	if email != nil {
		existing, err := s.customerRepo.FindCustomerByEmail(ctx, *email, merchantID)
		if err == nil {
			return existing.CustomerID, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}

	if phone != nil {
		existing, err := s.customerRepo.FindCustomerByPhone(ctx, *phone, merchantID)
		if err == nil {
			return existing.CustomerID, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}

	return nil, nil
}

func (s *CustomersService) GetCustomerLoyalty(ctx context.Context, token, customerID string) (*CustomerLoyalty, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	return s.customerRepo.GetCustomerLoyalty(ctx, customerID, user.MerchantID)
}

func (s *CustomersService) GetLoyaltyPrograms(ctx context.Context, token string) (*LoyaltyProgramsData, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	programs, err := s.customerRepo.GetLoyaltyPrograms(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}

	return &LoyaltyProgramsData{
		Status:          "success",
		LoyaltyPrograms: programs,
	}, nil
}

func (s *CustomersService) GetLoyaltyProgramByID(ctx context.Context, token, loyaltyProgramID string) (*LoyaltyProgram, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	return s.customerRepo.GetLoyaltyProgramByID(ctx, user.MerchantID, loyaltyProgramID)
}

func (s *CustomersService) CreateLoyaltyProgram(ctx context.Context, token string, req *CreateLoyaltyProgramRequest) (*LoyaltyProgram, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	if req != nil && (req.Target.Type == programTypeJourney || req.Journey != nil) {
		// Parcours : la longueur d'un tour fait office d'objectif, la
		// première étape renseigne les colonnes de récompense du programme.
		cycle, err := validateJourneyPayload(req.Journey)
		if err != nil {
			return nil, err
		}
		req.Target.Type = programTypeJourney
		req.Target.Value = cycle
		req.Reward.Type = req.Journey.Steps[0].RewardType
		req.Reward.Value = req.Journey.Steps[0].RewardValue
	}
	if err := validateCreateLoyaltyProgramRequest(req); err != nil {
		return nil, err
	}

	loyaltyProgramID := helpers.GeneratePrefixedID("loyal-prog")
	return s.customerRepo.CreateLoyaltyProgram(ctx, user.MerchantID, loyaltyProgramID, req)
}

func (s *CustomersService) UpdateLoyaltyProgram(ctx context.Context, token, loyaltyProgramID string, req *UpdateLoyaltyProgramRequest) (*LoyaltyProgram, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	if err := validateUpdateLoyaltyProgramRequest(req); err != nil {
		return nil, err
	}
	if req.Journey != nil {
		if _, err := validateJourneyPayload(req.Journey); err != nil {
			return nil, err
		}
	}

	return s.customerRepo.UpdateLoyaltyProgram(ctx, user.MerchantID, loyaltyProgramID, req)
}

func (s *CustomersService) DeleteLoyaltyProgram(ctx context.Context, token, loyaltyProgramID string) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}

	return s.customerRepo.DeleteLoyaltyProgram(ctx, user.MerchantID, loyaltyProgramID)
}

func (s *CustomersService) UpdateLoyaltyProgress(ctx context.Context, token string, req *LoyaltyProgressUpdateRequest) (map[string]interface{}, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	n, err := s.customerRepo.UpdateLoyaltyProgress(ctx, req, user.MerchantID)
	if err != nil {
		return nil, err
	}
	if s.auditService != nil {
		_ = s.auditService.LogChange(ctx, user.MerchantID, user.UserID, "loyalty_progress_updated", models.ResourceCustomer, req.CustomerID, nil,
			map[string]interface{}{"loyalty_program_id": req.LoyaltyProgramID, "current_value": req.CurrentValue, "created_rewards": n})
	}

	return map[string]interface{}{"status": "success", "created_rewards": n}, nil
}

func (s *CustomersService) UpdateLoyaltyReward(ctx context.Context, token string, req *LoyaltyRewardUpdateRequest) (map[string]interface{}, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	if err := s.customerRepo.UpdateLoyaltyReward(ctx, req, user.MerchantID); err != nil {
		return nil, err
	}

	return map[string]interface{}{"status": "success"}, nil
}

func (s *CustomersService) SearchCustomers(ctx context.Context, token, term, sortField, sortDir string, page, pageSize int) (*CustomerListData, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	customers, totalItems, err := s.customerRepo.SearchCustomers(ctx, user.MerchantID, term, sortField, sortDir, page, pageSize)
	if err != nil {
		return nil, err
	}
	if err := s.withAccountBalances(ctx, user.MerchantID, customers); err != nil {
		return nil, err
	}
	s.withBookingCounts(ctx, customers)

	totalPages := 0
	if totalItems > 0 {
		totalPages = int(math.Ceil(float64(totalItems) / float64(pageSize)))
	}

	return &CustomerListData{
		Metadata: CustomerPaginationMetadata{
			TotalItems:  totalItems,
			TotalPages:  totalPages,
			CurrentPage: page,
			Limit:       pageSize,
		},
		Customers: customers,
	}, nil
}

const (
	FrequentCustomersDefaultLimit = 50
	FrequentCustomersMaxLimit     = 200
	// Un client dont la dernière commande est plus ancienne n'est plus « fréquent ».
	FrequentCustomersRecencyMonths = 12
)

// GetFrequentCustomers : les clients les plus fidèles du marchand, pour le POS
// (voir CustomersRepository.GetFrequentCustomers). La forme de la réponse est
// celle de la recherche, pour que le POS réutilise le même décodage.
func (s *CustomersService) GetFrequentCustomers(ctx context.Context, limit int) (*CustomerListData, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	if limit <= 0 {
		limit = FrequentCustomersDefaultLimit
	}
	if limit > FrequentCustomersMaxLimit {
		limit = FrequentCustomersMaxLimit
	}

	customers, totalItems, err := s.customerRepo.GetFrequentCustomers(ctx, user.MerchantID, limit)
	if err != nil {
		return nil, err
	}
	if err := s.withAccountBalances(ctx, user.MerchantID, customers); err != nil {
		return nil, err
	}
	s.withBookingCounts(ctx, customers)

	return &CustomerListData{
		Metadata: CustomerPaginationMetadata{
			TotalItems:  totalItems,
			TotalPages:  1,
			CurrentPage: 1,
			Limit:       limit,
		},
		Customers: customers,
	}, nil
}

// withAccountBalances renseigne le solde du compte client de chaque résultat.
func (s *CustomersService) withAccountBalances(ctx context.Context, merchantID string, customers []CustomerSearchResult) error {
	ids := make([]int64, 0, len(customers))
	for _, c := range customers {
		if id, err := strconv.ParseInt(c.CustomerID, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	balances, err := s.customerRepo.AccountBalances(ctx, merchantID, ids)
	if err != nil {
		return err
	}
	for i := range customers {
		if id, err := strconv.ParseInt(customers[i].CustomerID, 10, 64); err == nil {
			customers[i].AccountBalance = balances[id]
		}
	}
	return nil
}

// withBookingCounts renseigne le nombre de réservations de chaque résultat.
// Jamais bloquant : une carte de recherche sans ce compteur reste utilisable.
func (s *CustomersService) withBookingCounts(ctx context.Context, customers []CustomerSearchResult) {
	ids := make([]int64, 0, len(customers))
	for _, c := range customers {
		if id, err := strconv.ParseInt(c.CustomerID, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	counts, err := s.customerRepo.BookingCounts(ctx, ids)
	if err != nil {
		logger.FromContext(ctx).Warn("customer booking counts not loaded", zap.Error(err))
		return
	}
	for i := range customers {
		if id, err := strconv.ParseInt(customers[i].CustomerID, 10, 64); err == nil {
			customers[i].CustomerNbBookings = counts[id]
		}
	}
}

// ListCustomers : accountFilter = AccountFilterDebt ou AccountFilterCredit
// pour ne lister que les clients avec ardoise ou avec avance ("" : tous).
func (s *CustomersService) ListCustomers(ctx context.Context, token, sortField, sortDir string, page, pageSize int, accountFilter ...string) (*CustomerListData, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}

	filter := ""
	if len(accountFilter) > 0 {
		filter = accountFilter[0]
	}
	customers, totalItems, err := s.customerRepo.ListCustomersFiltered(ctx, user.MerchantID, sortField, sortDir, page, pageSize, filter)
	if err != nil {
		return nil, err
	}
	if err := s.withAccountBalances(ctx, user.MerchantID, customers); err != nil {
		return nil, err
	}
	s.withBookingCounts(ctx, customers)

	totalPages := 0
	if totalItems > 0 {
		totalPages = int(math.Ceil(float64(totalItems) / float64(pageSize)))
	}

	return &CustomerListData{
		Metadata: CustomerPaginationMetadata{
			TotalItems:  totalItems,
			TotalPages:  totalPages,
			CurrentPage: page,
			Limit:       pageSize,
		},
		Customers: customers,
	}, nil
}

func (s *CustomersService) ReactivateRewards(ctx context.Context, orderID string) error {
	return s.customerRepo.ReactivateRewards(ctx, orderID)
}

func (s *CustomersService) ProcessOrderLoyalty(ctx context.Context, orderID string) error {
	log := logger.FromContext(ctx)

	err := s.customerRepo.UpdateLoyaltyFromOrder(ctx, orderID)
	if err != nil {
		log.Error("Erreur lors de la mise à jour de la fidélité pour la commande " + orderID + " : " + err.Error())
	}

	// On accepte de ne pas faire progresser la fidelité, le cycle de vie de la commande est plus important que la fidélité
	return nil
}

func validateCreateLoyaltyProgramRequest(req *CreateLoyaltyProgramRequest) error {
	if req == nil {
		return fmt.Errorf("request is required")
	}

	if strings.TrimSpace(req.Name) == "" {
		return fmt.Errorf("name is required")
	}

	if req.Target.Value <= 0 {
		return fmt.Errorf("target.value must be > 0")
	}

	if req.Reward.Value < 0 {
		return fmt.Errorf("reward.value must be >= 0")
	}

	if req.Reward.MinOrderValue < 0 {
		return fmt.Errorf("reward.min_order_value must be >= 0")
	}

	if req.Reward.MaxRewardsPerOrder < 0 {
		return fmt.Errorf("reward.max_rewards_per_order must be >= 0")
	}

	if req.Reward.MaxDiscountValue != nil && *req.Reward.MaxDiscountValue < 0 {
		return fmt.Errorf("reward.max_discount_value must be >= 0")
	}

	return nil
}

func validateUpdateLoyaltyProgramRequest(req *UpdateLoyaltyProgramRequest) error {
	if req == nil {
		return fmt.Errorf("request is required")
	}

	if req.Name != nil && strings.TrimSpace(*req.Name) == "" {
		return fmt.Errorf("name cannot be empty")
	}

	if req.Target != nil && req.Target.Value != nil && *req.Target.Value <= 0 {
		return fmt.Errorf("target.value must be > 0")
	}

	if req.Reward != nil {
		if req.Reward.Value != nil && *req.Reward.Value < 0 {
			return fmt.Errorf("reward.value must be >= 0")
		}
		if req.Reward.MinOrderValue != nil && *req.Reward.MinOrderValue < 0 {
			return fmt.Errorf("reward.min_order_value must be >= 0")
		}
		if req.Reward.MaxRewardsPerOrder != nil && *req.Reward.MaxRewardsPerOrder < 0 {
			return fmt.Errorf("reward.max_rewards_per_order must be >= 0")
		}
		if req.Reward.MaxDiscountValue != nil && *req.Reward.MaxDiscountValue < 0 {
			return fmt.Errorf("reward.max_discount_value must be >= 0")
		}
	}

	return nil
}

// CreateReward offre une récompense à un client depuis sa fiche (caisse ou
// back-office). Ouvert à tout le personnel qui a accès à la fiche (D8) ;
// tracé dans l'audit.
func (s *CustomersService) CreateReward(ctx context.Context, customerID string, req *CreateRewardRequest) (string, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return "", err
	}
	if req == nil {
		return "", fmt.Errorf("%w: request is required", models.ErrInvalidRequestBody)
	}
	if err := validateRewardConfig(req.RewardType, req.RewardValue, req.MinOrderValue, req.MaxDiscountValue, req.ProductIDs); err != nil {
		return "", fmt.Errorf("%w: %v", models.ErrInvalidRequestBody, err)
	}
	if req.ValidityDays != nil && (*req.ValidityDays < 0 || *req.ValidityDays > 3650) {
		return "", fmt.Errorf("%w: validity_days must be between 0 and 3650", models.ErrInvalidRequestBody)
	}
	if len(strings.TrimSpace(req.Note)) > 255 {
		return "", fmt.Errorf("%w: note: at most 255 characters", models.ErrInvalidRequestBody)
	}
	rewardID, err := s.customerRepo.CreateManualReward(ctx, user.MerchantID, user.UserID, customerID, req)
	if err != nil {
		return "", err
	}
	if s.auditService != nil {
		_ = s.auditService.LogChange(ctx, user.MerchantID, user.UserID, "loyalty_reward_created", models.ResourceCustomer, customerID, nil,
			map[string]interface{}{"reward_id": rewardID, "reward": req})
	}
	return rewardID, nil
}

// RevokeReward supprime une récompense non utilisée d'un client (D8, tracé).
func (s *CustomersService) RevokeReward(ctx context.Context, customerID, rewardID string) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}
	if err := s.customerRepo.RevokeReward(ctx, user.MerchantID, user.UserID, customerID, rewardID); err != nil {
		return err
	}
	if s.auditService != nil {
		_ = s.auditService.LogChange(ctx, user.MerchantID, user.UserID, "loyalty_reward_revoked", models.ResourceCustomer, customerID,
			map[string]interface{}{"reward_id": rewardID}, nil)
	}
	return nil
}
