package customers

import "time"

// --- GetCustomerLoyalty response ---
type LoyaltyProgress struct {
	LoyaltyProgramID string `json:"loyalty_program_id"`
	CurrentValue     int    `json:"current_value"`
	LastUpdate       string `json:"last_update"`
	Type             string `json:"type"`
	TargetValue      int    `json:"target_value"`
	Name             string `json:"name"`
	Description      string `json:"description"`
	// Parcours (Type = journey) : nombre d'étapes, étape visée (1 = première),
	// son libellé et les commandes qu'il reste pour l'atteindre. NextStep est
	// absent quand un parcours sans boucle est terminé.
	StepsCount      int    `json:"steps_count,omitempty"`
	NextStep        *int   `json:"next_step,omitempty"`
	NextStepLabel   string `json:"next_step_label,omitempty"`
	OrdersRemaining *int   `json:"orders_remaining,omitempty"`
}

type loyaltyProgram struct {
	ID               string
	Type             string
	TargetValue      int
	TargetOrderType  string
	RewardType       string
	RewardValue      int
	RewardsOrderType string
}

type LoyaltyReward struct {
	CustomerID       string `json:"customer_id"`
	RewardID         string `json:"reward_id"`
	LoyaltyProgramID string `json:"loyalty_program_id"`
	CreationDate     string `json:"creation_date"`
	RewardType       string `json:"reward_type"`
	RewardValue      int    `json:"reward_value"`
	IsUsed           bool   `json:"is_used"`
	// ExpiresAt : date de fin ; null = sans date de fin (récompenses émises
	// avant la règle des 90 jours, docs/fidelite-parcours-et-cadeaux.md D5).
	ExpiresAt *time.Time `json:"expires_at"`
	// Historique (§10) : origine (program ou manual), motif, auteur d'une
	// récompense manuelle, suppression, utilisation, produits offerts.
	Status          string     `json:"status"` // available, used, expired, revoked
	Source          string     `json:"source"`
	ProgramName     string     `json:"program_name,omitempty"`
	JourneyStep     *int       `json:"journey_step,omitempty"`
	Note            *string    `json:"note,omitempty"`
	CreatedByUserID *string    `json:"created_by_user_id,omitempty"`
	RevokedAt       *time.Time `json:"revoked_at,omitempty"`
	UsageDate       *time.Time `json:"usage_date,omitempty"`
	UsedOnOrderID   *string    `json:"used_on_order_id,omitempty"`
	MinOrderValue   int        `json:"min_order_value"`
	ProductIDs      []string   `json:"product_ids"`
}

type CustomerLoyalty struct {
	LoyaltyProgress  []LoyaltyProgress `json:"loyalty_progress"`
	AvailableRewards []LoyaltyReward   `json:"available_rewards"`
}

type LoyaltyProgramProduct struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type LoyaltyProgramTarget struct {
	Type       string                  `json:"type"`
	Value      int                     `json:"value"`
	Currency   *string                 `json:"currency,omitempty"`
	OrderTypes string                  `json:"order_types"`
	Products   []LoyaltyProgramProduct `json:"products"`
}

type LoyaltyProgramRewardConfig struct {
	Type               string                  `json:"type"`
	Value              int                     `json:"value"`
	OrderTypes         string                  `json:"order_types"`
	MinOrderValue      int                     `json:"min_order_value"`
	MaxDiscountValue   *int                    `json:"max_discount_value,omitempty"`
	MaxRewardsPerOrder int                     `json:"max_rewards_per_order"`
	Products           []LoyaltyProgramProduct `json:"products"`
}

type LoyaltyProgram struct {
	ID          string                     `json:"id"`
	MerchantID  string                     `json:"merchant_id"`
	Name        string                     `json:"name"`
	Description string                     `json:"description"`
	Available   bool                       `json:"available"`
	Target      LoyaltyProgramTarget       `json:"target"`
	Reward      LoyaltyProgramRewardConfig `json:"reward"`
	// Journey : étapes d'un parcours (Target.Type = journey).
	Journey *LoyaltyJourney `json:"journey,omitempty"`
}

type LoyaltyProgramsData struct {
	Status          string           `json:"status"`
	LoyaltyPrograms []LoyaltyProgram `json:"loyalty_programs"`
}

type LoyaltyProgramTargetPayload struct {
	Type       string   `json:"type"`
	Value      int      `json:"value"`
	OrderTypes string   `json:"order_types"`
	ProductIDs []string `json:"product_ids,omitempty"`
}

type LoyaltyProgramRewardPayload struct {
	Type               string   `json:"type"`
	Value              int      `json:"value"`
	OrderTypes         string   `json:"order_types"`
	MinOrderValue      int      `json:"min_order_value"`
	MaxDiscountValue   *int     `json:"max_discount_value,omitempty"`
	MaxRewardsPerOrder int      `json:"max_rewards_per_order"`
	ProductIDs         []string `json:"product_ids,omitempty"`
}

type CreateLoyaltyProgramRequest struct {
	Name        string                      `json:"name"`
	Description string                      `json:"description"`
	Available   *bool                       `json:"available,omitempty"`
	Target      LoyaltyProgramTargetPayload `json:"target"`
	Reward      LoyaltyProgramRewardPayload `json:"reward"`
	// Journey : étapes, obligatoires quand Target.Type = journey.
	Journey *LoyaltyJourneyPayload `json:"journey,omitempty"`
}

type LoyaltyProgramTargetUpdatePayload struct {
	Type       *string   `json:"type,omitempty"`
	Value      *int      `json:"value,omitempty"`
	OrderTypes *string   `json:"order_types,omitempty"`
	ProductIDs *[]string `json:"product_ids,omitempty"`
}

type LoyaltyProgramRewardUpdatePayload struct {
	Type               *string   `json:"type,omitempty"`
	Value              *int      `json:"value,omitempty"`
	OrderTypes         *string   `json:"order_types,omitempty"`
	MinOrderValue      *int      `json:"min_order_value,omitempty"`
	MaxDiscountValue   *int      `json:"max_discount_value,omitempty"`
	MaxRewardsPerOrder *int      `json:"max_rewards_per_order,omitempty"`
	ProductIDs         *[]string `json:"product_ids,omitempty"`
}

type UpdateLoyaltyProgramRequest struct {
	Name        *string                            `json:"name,omitempty"`
	Description *string                            `json:"description,omitempty"`
	Available   *bool                              `json:"available,omitempty"`
	Target      *LoyaltyProgramTargetUpdatePayload `json:"target,omitempty"`
	Reward      *LoyaltyProgramRewardUpdatePayload `json:"reward,omitempty"`
	// Journey : remplace toutes les étapes du parcours.
	Journey *LoyaltyJourneyPayload `json:"journey,omitempty"`
}

// --- update progress ---
type LoyaltyProgressUpdateRequest struct {
	CustomerID       string `json:"customer_id"`
	LoyaltyProgramID string `json:"loyalty_program_id"`
	CurrentValue     int    `json:"current_value"`
}

// --- update reward ---
type LoyaltyRewardUpdateRequest struct {
	CustomerID string `json:"customer_id"`
	RewardID   string `json:"reward_id"`
	IsUsed     bool   `json:"is_used"`
}

type CustomerSearchRequest struct {
	Name    string `json:"name"`
	Tel     string `json:"tel"`
	Address string `json:"address"`
	Code    string `json:"code"`
}

type CustomerPaginationMetadata struct {
	TotalItems  int `json:"total_items"`
	TotalPages  int `json:"total_pages"`
	CurrentPage int `json:"current_page"`
	Limit       int `json:"limit"`
}

type CustomerListData struct {
	Metadata  CustomerPaginationMetadata `json:"metadata"`
	Customers []CustomerSearchResult     `json:"customers"`
}

type CustomerSearchResult struct {
	CustomerID         string  `json:"customer_id"`
	CustomerName       string  `json:"customer_name"`
	CustomerLastName   *string `json:"customer_last_name"`
	CustomerFirstName  *string `json:"customer_first_name"`
	CustomerTel        *string `json:"customer_tel"`
	CustomerAddress    *string `json:"customer_address"`
	CustomerEmail      *string `json:"customer_email"`
	CustomerNbOrders   int     `json:"customer_nb_orders"`
	// CustomerNbBookings : réservations du client, calculées depuis bookings
	// (customerbookings) par le service ; pas lues dans la table customer.
	CustomerNbBookings int     `json:"customer_nb_bookings"`
	CustomerTotalSpent float64 `json:"customer_total_spent"`
	CreationDate       *string `json:"creation_date"`
	LastOrderDate      *string `json:"last_order_date"`
	CustomerCode       *string `json:"customer_code"`
	MatchScore         int     `json:"match_score"`
	AdvertisingConsent *bool   `json:"advertising_consent"`
	CustomerBrand      *string `json:"customer_brand"`

	// Blocage pour la commande en ligne (blocking.go). blocked_reason_id est un
	// deletion_reasons.deletion_reason_id (object 'customer'), à résoudre en
	// libellé avec GET /pos/deletion_reasons/customer.
	Blocked         bool    `json:"blocked"`
	BlockedAt       *string `json:"blocked_at"`
	BlockedReasonID *string `json:"blocked_reason_id"`
	BlockedComment  *string `json:"blocked_comment"`

	// AccountBalance : solde du compte client (centimes ; > 0 avance, < 0
	// ardoise ; docs/customer-accounts.md). 0 sans mouvement.
	AccountBalance int64 `json:"account_balance"`
}

type Customer struct {
	CustomerID                         *string  `json:"customer_id"`
	CustomerCode                       *string  `json:"customer_code"`
	CustomerName                       *string  `json:"customer_name"`
	CustomerTel                        string   `json:"customer_tel"`
	CustomerEmail                      *string  `json:"customer_email"`
	CustomerTemporaryPhone             *string  `json:"customer_temporary_phone"`
	CustomerTemporaryPhoneCode         *string  `json:"customer_temporary_phone_code"`
	CustomerNbOrders                   *int     `json:"customer_nb_orders"`
	CustomerNbBookings                 *int     `json:"customer_nb_bookings"`
	CustomerTotalSpent                 *int     `json:"customer_total_spent"`
	MatchScore                         *int     `json:"match_score"`
	CustomerAdditionalInfo             *string  `json:"customer_additional_info"`
	CustomerZoneCode                   *string  `json:"customer_zone_code"`
	CustomerAddress                    *string  `json:"customer_address"`
	CustomerLat                        *float64 `json:"customer_lat"`
	CustomerLng                        *float64 `json:"customer_lng"`
	CustomerFloorNumber                *string  `json:"customer_floor_number"`
	CustomerDoorNumber                 *string  `json:"customer_door_number"`
	CustomerAdditionalAddress          *string  `json:"customer_additional_address"`
	MerchantID                         string   `json:"merchant_id"`
	CustomerBusinessName               *string  `json:"customer_business_name"`
	CustomerBirthdate                  *string  `json:"customer_birthdate"`
	CustomerTemporaryAddress           *string  `json:"customer_temporary_address"`
	CustomerTemporaryLat               *string  `json:"customer_temporary_lat"`
	CustomerTemporaryLng               *string  `json:"customer_temporary_lng"`
	CustomerTemporaryDoorNumber        *string  `json:"customer_temporary_door_number"`
	CustomerTemporaryFloorNumber       *string  `json:"customer_temporary_floor_number"`
	CustomerTemporaryAdditionalAddress *string  `json:"customer_temporary_additional_address"`
	CreationDate                       *string  `json:"creation_date"`
}
