package models

import (
	"encoding/json"
	"time"
)

type PaymentRequest struct {
	DeviceID       string        `json:"device_id"`
	OrderID        string        `json:"order_id"`
	MOP            string        `json:"mop"`
	Amount         int           `json:"amount"`
	Items          []PaymentItem `json:"items"`
	Comment        string        `json:"discount_comment"`
	StatusCheck    string        `json:"status_check"`
	Code           string        `json:"tr_code"`
	CashRegisterID *string       `json:"cash_register_id"`
	// CustomerID : paiement « Compte client » d'une commande sans client, le
	// client choisi à la caisse est rattaché à la commande dans la même opération.
	CustomerID *int64 `json:"customer_id,omitempty"`
}

// La requête envoyée par ton Front-end / TPE
type RefundRequest struct {
	DeviceID string `json:"device_id"`
	OrderID  string `json:"order_id"` // La commande d'origine
	MOP      string `json:"mop"`      // Moyen de paiement (ex: CB, CASH)
	Amount   int    `json:"amount"`   // Le montant à rembourser (peut être positif en JSON, on l'inversera)
	Comment  string `json:"comment"`  // Raison du remboursement
}

type OpenCashRegisterRequest struct {
	CashRegister struct {
		CashRegisterID *string `json:"cash_register_id"` // peut être null
		CashDeskID     string  `json:"cash_desk_id"`
		CashFund       float64 `json:"cash_fund"`
		UserID         string  `json:"user_id"`
	} `json:"cash_register"`
	DeviceID string `json:"device_id"`
}

type CloseCashRegisterRequest struct {
	CashFund      int    `json:"cash_fund"`
	FinalCashFund int    `json:"final_cash_fund"`
	Comment       string `json:"comment"`
	UserID        string `json:"user_id"`
	DeviceID      string `json:"device_id"`
}

type CashRegisterSummaryResponse struct {
	Status       string               `json:"status"`
	CashRegister *CashRegisterSummary `json:"cash_register"`
}

type CashRegisterSummary struct {
	CashRegisterID string         `json:"cash_register_id"`
	StartDate      int64          `json:"start_date"`
	EndDate        *int           `json:"end_date"`
	CashDesk       CashDeskInfo   `json:"cash_desk"`
	CashFund       int            `json:"cash_fund"`
	FinalCashFund  int            `json:"final_cash_fund"`
	Closed         bool           `json:"closed"`   // correspond à la colonne closed
	Enclosed       bool           `json:"enclosed"` // correspond à la colonne enclosed
	ClosingMode    string         `json:"closing_mode"` // MANUAL / AUTO, cf. cash_registers/closing_mode.go
	Currency       string         `json:"currency"`
	ClosureComment *string        `json:"closure_comment"`
	OpenedBy       UserBaseInfo   `json:"opened_by"`
	ClosedBy       UserBaseInfo   `json:"closed_by"`
	Orders         []CROrder      `json:"orders"`
	Payments       []CRPayment    `json:"payments"`
	Items          []CRItem       `json:"items"`
	CustomItems    []CRCustomItem `json:"custom_items"`
	// Discounts : total des remises de caisse du registre, hors encaissements
	// (Items / CustomItems / Payments n'en contiennent plus) — information,
	// présentation Square / Lightspeed.
	Discounts int `json:"discounts"`
	// AccountPayments : commandes réglées sur le compte client (mop ACCOUNT),
	// hors encaissements (aucun argent n'entre dans le tiroir) — information,
	// comme Discounts. Les versements et remboursements de compte, eux, sont de
	// l'argent : ils restent dans Items (ACCOUNT_IN_… / ACCOUNT_OUT_…).
	AccountPayments int `json:"account_payments"`
}

type CashDeskInfo struct {
	CashDeskID     string       `json:"cash_desk_id"`
	CashDeskName   string       `json:"cash_desk_name"`
	Active         int          `json:"active"`
	DeviceID       *string      `json:"device_id"`
	CashRegisterID *string      `json:"cash_register_id"`
	OpenedBy       OpenedByInfo `json:"opened_by"`
}

type UserBaseInfo struct {
	UserID    *string `json:"user_id"`
	FirstName *string `json:"first_name"`
	LastName  *string `json:"last_name"`
}

type CRItem struct {
	ItemID   string  `json:"item_id"`
	MOP      string  `json:"mop"`
	Label    *string `json:"label"`
	Currency string  `json:"currency"`
	Amount   float64 `json:"amount"`
}

type CRCustomItem struct {
	ItemID   string  `json:"item_id"`
	MOP      string  `json:"mop"`
	Label    string  `json:"label"`
	Currency string  `json:"currency"`
	Amount   float64 `json:"amount"`
}

type CROrder struct {
	OrderID      string       `json:"order_id"`
	OrderNum     string       `json:"order_num"`
	OrderedBy    UserBaseInfo `json:"ordered_by"`
	CreationDate string       `json:"creation_date"`
	Currency     string       `json:"currency"`
	Status       string       `json:"status"`
	Price        float64      `json:"price"`
}

type CRPayment struct {
	OrderID     string       `json:"order_id"`
	OrderNum    string       `json:"order_num"`
	PaymentID   string       `json:"payment_id"`
	CollectedBy UserBaseInfo `json:"collected_by"`
	PaymentDate string       `json:"payment_date"`
	Amount      float64      `json:"amount"`
	Enabled     int          `json:"enabled"`
	Currency    string       `json:"currency"`
	MOP         string       `json:"mop"`
}

type CashRegisterReport struct {
	Status         int                       `json:"status"`
	CashReportID   string                    `json:"cash_report_id"`
	PeriodFrom     string                    `json:"period_from"`
	PeriodTo       string                    `json:"period_to"`
	CashFund       float64                   `json:"cash_fund"`
	HT             int                       `json:"HT"`
	TTC            int                       `json:"TTC"`
	TVA            int                       `json:"TVA"`
	// GrossTTC / Discounts : ventes brutes TTC et remises de caisse ; TTC = GrossTTC − Discounts
	// (ventes nettes, base de la TVA) — présentation Square / Lightspeed, cf.
	// cash_registers/register_vat.go.
	GrossTTC  int `json:"gross_ttc"`
	Discounts int `json:"discounts"`

	CashReport     []CashReportDeliveryGroup `json:"cash_report"`
	MOP            []MOPLine                 `json:"mop"`
	CashReportType string                    `json:"cash_report_type"`
}

type CashRegisterOpenResponse struct {
	Status       string            `json:"status"`
	CashRegister *CashRegisterOpen `json:"cash_register"`
}

type CashRegisterOpen struct {
	CashRegisterId string `json:"cash_register_id"`
	// ClosingMode : MANUAL (relevé de caisse à la clôture) ou AUTO (fermeture
	// sans relevé, validation automatique) — cf. cash_registers/closing_mode.go.
	ClosingMode string `json:"closing_mode,omitempty"`
}

type CashReportDeliveryGroup struct {
	DeliveryTypeID    string            `json:"delivery_type_id"`
	DeliveryTypeLabel string            `json:"delivery_type_label"`
	TVACategories     []TVACategoryLine `json:"tva_categories"`
}

type TVACategoryLine struct {
	TVATitle string  `json:"tva_title"`
	Rate     float64 `json:"tva_rate"`
	HT       int     `json:"HT"`
	TTC      int     `json:"TTC"`
	TVA      int     `json:"TVA"`
}

type MOPLine struct {
	MOP    string `json:"mop"`
	Amount int    `json:"amount"`
	Label  string `json:"label,omitempty"`
}

type AddCustomItemRequest struct {
	Label string `json:"label"`
	Value int    `json:"value"`
}

type EncloseCashRegisterRequest struct {
	UserID  string `json:"user_id"`
	Comment string `json:"comment"`
}

type BookingObjectRequest struct {
	MerchantID      string   `json:"merchant_id"`
	BookingID       *string  `json:"booking_id"`
	BookingNumber   *string  `json:"booking_number"`
	BookingDateFrom *string  `json:"booking_date_from"`
	BookingDateTo   *string  `json:"booking_date_to"`
	CreatedBy       string   `json:"created_by"`
	Customer        Customer `json:"customer"`
	Booking         Booking  `json:"booking"`
}

type OrderHistoryRequest struct {
	DateFrom   *string  `json:"date_from"`
	DateTo     *string  `json:"date_to"`
	Search     *string  `json:"search"`
	OrderNum   *int     `json:"order_num"` // numéro affiché exact (#0 à #99, repart à zéro) ; avec la période : « la 42 d'hier »
	CustomerID *string  `json:"customer_id"`
	Channel    []string `json:"channel"`
	OrderType  []string `json:"order_type"`
	Status     []string `json:"status"`
	Page       *int     `json:"page"`
	Limit      *int     `json:"limit"`
}

type TRCheckResponse struct {
	Status  string `json:"status"` // valid, used, expired, invalid_format, no_value
	Message string `json:"message"`

	ID      string  `json:"id"`
	Value   float64 `json:"value"`
	Vintage int     `json:"vintage"`
	Code    string  `json:"code"`
}

// models/pricing.go

type PricingRequest struct {
	MerchantID                  string        `json:"merchant_id"`
	Order                       *OrderRequest `json:"order"`
	DayOfWeek                   int           `json:"-"`
	Time                        string        `json:"-"`
	DiscountCode                string        `json:"discount_code,omitempty"`
	MinimumCartForDeliveryOrder int           `json:"-"`
	IsOrderable                 bool          `json:"-"`
	IsSNO                       bool          `json:"is_sno,omitempty"`
	NotOrderableReason          string        `json:"not_orderable_reason,omitempty"`

	// Channel : canal de vente (ChannelPOS, ChannelKiosk, ChannelSNO), posé par
	// le point d'entrée du pricing et jamais lu dans le JSON — un client ne peut
	// pas choisir son canal. Vide = appelant qui ne le précise pas : aucune
	// promotion n'est filtrée par canal (docs/promotions-canaux.md).
	Channel string `json:"-"`

	QRCode           string `json:"qr_code,omitempty"`
	IsInDeliveryZone bool   `json:"is_in_delivery_zone,omitempty"`

	CheckoutSessionType string       `json:"checkout_session_type,omitempty"`
	Merchant            *MerchantRow `json:"merchant,omitempty"`

	// PriceOptionQuantity : le client demande que chaque option payante soit
	// facturée autant de fois que sa quantité (option prise ×2, ×3…), comme
	// les lignes enregistrées, le ticket et la TVA. Envoyé par la caisse à
	// partir de la version qui compte aussi la quantité dans son garde-fou ;
	// absent (borne, ScanNOrder, caisses antérieures) = option comptée une
	// fois, comme avant. Renvoyé dans order_request de la réponse.
	// docs/DIAGNOSTIC_EVENTS.md (H3).
	PriceOptionQuantity bool `json:"price_option_quantity,omitempty"`

	// UpsellSuggestionID, when set on a CreateOrderSNO call, is carried into
	// RequestObject.UpsellSuggestionID so OrdersLifeCycleService.CreateOrder can
	// trigger upsell acceptance tracking (Phase C). Unused by pricing calls.
	UpsellSuggestionID *string `json:"upsell_suggestion_id,omitempty"`

	// Origine de la commande, sur CreateOrderSNO (table sno_order_attributions,
	// mesure d'audience anonyme — docs/mesure-audience.md). Ignorés par le pricing.
	// VisitSource : qr_table, direct, search, social, referral, hub ou
	// utm_source ; HubFranchiseSlug : la commande suit un clic « Commander » sur
	// le hub de cette franchise. Aucun identifiant de visite n'est accepté :
	// il relierait la visite anonyme à une commande nominative.
	VisitSource      string `json:"visit_source,omitempty"`
	HubFranchiseSlug string `json:"hub_franchise_slug,omitempty"`
}

type MerchantRow struct {
	MerchantID                  string
	FullName                    string
	Address                     string
	Lat                         float64
	Lng                         float64
	DeliveryDistanceLimit       float64 // EN MÈTRES (comme en DB)
	Timezone                    string
	Phone                       *string
	Currency                    string
	PrimaryColor                string
	TextColor                   string
	LogoURL                     *string
	BannerURL                   *string
	DeliveryFees                float64
	DeliveryFeesLimit           float64
	MinimumCartForDeliveryOrder float64
	MenuOnly                    bool
	UserID                      *string
	LastWaiterCall              *int
	OrderID                     *string
	LocationID                  *string
	LocationName                *string
	CreationDate                *time.Time
	VariableFees                *float64
	FixedFees                   *int
	AccountID                   *string

	// Commande à table (docs/commande-a-table.md, migration 246).
	// QRLocationID : qrcodes.location_id brut — non nil = QR de table, même
	// si la table a disparu (LocationID est alors nil). LocationID est la
	// table actuelle de la note pour un QR affiché par la caisse.
	QRLocationID *string
	// QRPrinted : QR imprimé (permanent) ; QRDeleted : révoqué.
	QRPrinted bool
	QRDeleted bool
	// QROrderID : note d'un QR affiché par la caisse ; QROrderOpen : encore
	// ouverte.
	QROrderID   *string
	QROrderOpen bool
	// LocationEnabled : table toujours au plan de salle.
	LocationEnabled bool
	// TablePrintedAutoAccept : merchant_parameters.auto_accept_sno_table_printed_orders.
	TablePrintedAutoAccept bool
	// TableWaiterCallEnabled / TableBillRequestEnabled : boutons « serveur » et
	// « addition » du téléphone de la table (merchant_parameters.sno_table_*).
	TableWaiterCallEnabled  bool
	TableBillRequestEnabled bool

	// Activated : commande en ligne ouverte (scannorder_settings.activated —
	// posé par le webhook Stripe à la validation du compte, puis commutateur
	// back-office / POS). Ne dit rien de l'affichage de la carte.
	Activated bool
	// StorefrontEnabled : carte affichée (scannorder_settings.storefront_enabled).
	StorefrontEnabled bool

	TakeawayEnabled   bool `json:"takeaway_enabled"`
	TakeawayAvailable bool `json:"takeaway_available"`
	DeliveryEnabled   bool `json:"delivery_enabled"`
	DeliveryAvailable bool `json:"delivery_available"`
	InEnabled         bool `json:"in_enabled"`
	InAvailable       bool `json:"in_available"`

	PrepTimeMode string `json:"prep_time_mode"` // AUTO | MANUAL
	PrepTime     int    `json:"prep_time"`      // en minutes

	// ExtraPrepMinutes : temps d'attente supplémentaire temporaire, déjà filtré
	// par son échéance côté SQL (0 dès que scannorder_settings.extra_prep_until
	// est dépassé ou nul). S'additionne à PrepTime — voir
	// scannorder.Service.GetEffectivePrepMinutes.
	ExtraPrepMinutes int `json:"extra_prep_minutes"`

	EnableAdvanceOrders bool `json:"enable_advance_orders"`
}

type PricingResult struct {
	Status                int           `json:"status"`
	Order                 *OrderRequest `json:"order"`
	EstimatedDistribution int           `json:"estimated_distribution_time"`
	RetrievedDiscounts    interface{}   `json:"retrieved_discounts"`
}

type PricingDBData struct {
	Merchant    *MerchantPricingInfo
	Products    []DBProduct
	Unavailable []int64
	Discounts   []*DBDiscount
	Rewards     []*DBReward
	DistTimeSec int
}

type MerchantPricingInfo struct {
	Timezone                    string
	Currency                    *string
	DeliveryFees                int
	DeliveryFeesLimit           int
	MinimumCartForDeliveryOrder int
}

// DBProduct représente les données côté base nécessaires au pricing.
type DBProduct struct {
	ProductID       string  `json:"product_id"`
	Name            string  `json:"name"`
	Price           int     `json:"price"`              // prix par défaut (in-store)
	PriceTakeAway   int     `json:"price_take_away"`    // prix takeaway
	PriceDelivery   int     `json:"price_delivery"`     // prix delivery
	TVARateIn       float64 `json:"tva_rate_in"`        // TVA rate for "in"
	TVARateDelivery float64 `json:"tva_rate_delivery"`  // TVA rate for delivery
	TVARateTakeAway float64 `json:"tva_rate_take_away"` // TVA rate for takeaway

	// Optional: configuration / extras / without / components may be filled separately
	// (we keep them generic so que la couche service puisse y attacher les payloads reçus)
	Configuration *ProductConfiguration `json:"configuration,omitempty"`
	Extra         []ExtraLine           `json:"extra,omitempty"`
	Without       []WithoutLine         `json:"without,omitempty"`
	// other DB-side fields if needed
}

// ProductConfiguration is a minimal model for configurable attributes/options.
type ProductConfiguration struct {
	Attributes []ConfigurationAttribute `json:"attributes,omitempty"`
}

type ConfigurationAttribute struct {
	ID      string                `json:"id"`
	Name    *string               `json:"name,omitempty"`
	Options []ConfigurationOption `json:"options,omitempty"`
}

type ConfigurationOption struct {
	ID         string  `json:"id"`
	Label      *string `json:"label,omitempty"`
	ExtraPrice int     `json:"extra_price,omitempty"` // may be filled from DB
	Selected   bool    `json:"selected,omitempty"`    // payload flag
	Quantity   int     `json:"quantity,omitempty"`
}

type ExtraLine struct {
	ComponentID int64    `json:"component_id"`
	Price       *float64 `json:"price,omitempty"`
}

type WithoutLine struct {
	ComponentID int64 `json:"component_id"`
}

// DBDiscount représente une promotion (discount) côté DB,
// incluant produits et options reliés (pré-groupés pour faciliter la logique business).
type DBDiscount struct {
	DiscountID         string   `json:"discount_id"`
	DiscountOrderType  string   `json:"discount_order_type,omitempty"` // e.g. "DELIVERY", "TAKE_AWAY", ...
	DiscountChannels   string   `json:"discount_channels,omitempty"`   // "POS KIOSK SNO", vide = tous les canaux
	DiscountCode       *string  `json:"discount_code,omitempty"`
	DiscountName       *string  `json:"discount_name,omitempty"`
	DiscountDesc       *string  `json:"discount_desc,omitempty"`
	DiscountValue      int      `json:"discount_value"`
	DiscountUnit       string   `json:"discount_unit,omitempty"` // e.g. "PERCENTAGE", "CURRENCY", "NEWPRICE"
	MinOrderValue      int      `json:"min_order_value,omitempty"`
	MinOrderUnit       string   `json:"min_order_unit,omitempty"` // "QTY" or "CURRENCY"
	MaxDiscountValue   *float64 `json:"max_discount_value,omitempty"`
	MaxDiscountUnit    *string  `json:"max_discount_unit,omitempty"`
	DiscountedQuantity int      `json:"discounted_quantity"`
	IsCumulative       bool     `json:"is_cumulative"` // true/false
	Available          bool     `json:"available"`
	PreferredOrder     int      `json:"prefered_order"`
	// Codes promo panier (Sprint 2) : discount_scope = "PRODUCT" (défaut) ou "ORDER_TOTAL".
	DiscountScope             string `json:"discount_scope,omitempty"`
	MaxRedemptions            *int   `json:"max_redemptions,omitempty"`
	MaxRedemptionsPerCustomer *int   `json:"max_redemptions_per_customer,omitempty"`
	// RelatedProducts: product -> new_price (if unit NEWPRICE) or presence for discount targeting
	RelatedProductIDs []int64                       `json:"related_products_ids,omitempty"`
	RelatedProducts   map[int64]DiscountProductInfo `json:"related_products,omitempty"` // key = product_id
	// Related options per product for option-based promotions:
	// map[discount_id][product_id] -> []DiscountOptionInfo in PHP; here we attach directly
	RelatedProductOptions map[string][]DiscountOptionInfo `json:"related_products_options,omitempty"` // key=product_id
}

type DiscountProductInfo struct {
	ProductID string `json:"product_id"`
	// NewPrice — prix remisé (centimes) d'une promotion NEWPRICE ; nil si non
	// saisi (discounts_products.new_price NULL) : le produit n'a alors pas de
	// remise définie, jamais un prix à 0.
	NewPrice *int `json:"new_price,omitempty"`
}

type DiscountOptionInfo struct {
	OptionID          string `json:"option_id"`
	IsOptionMandatory bool   `json:"is_option_mandatory"`
	NewPrice          *int   `json:"new_price,omitempty"`
}

// DiscountRedemption trace l'utilisation effective d'un code promo panier sur une commande.
// Une ligne par (discount_id, order_id), insérée uniquement à la création de la commande
// (jamais lors d'un simple ComputePricing/validate).
type DiscountRedemption struct {
	ID                 int64     `json:"id"`
	DiscountID         string    `json:"discount_id"`
	OrderID            string    `json:"order_id"`
	MerchantID         string    `json:"merchant_id"`
	CustomerID         *string   `json:"customer_id,omitempty"`
	AmountAppliedCents int       `json:"amount_applied_cents"`
	CreatedAt          time.Time `json:"created_at"`
}

// DBReward représente une reward utilisateur (customer reward) et les produits liés.
type DBReward struct {
	RewardID           string   `json:"reward_id"`
	LoyaltyProgramID   string   `json:"loyalty_program_id"`
	RewardType         string   `json:"reward_type,omitempty"`       // e.g. "free_product", "fixed_discount"
	RewardOrderType    string   `json:"reward_order_type,omitempty"` // order type constraint
	RewardValue        *int     `json:"reward_value,omitempty"`
	MinOrderValue      int      `json:"min_order_value,omitempty"`
	MaxDiscountValue   *int     `json:"max_discount_value,omitempty"`
	MaxRewardsPerOrder int      `json:"max_rewards_per_order,omitempty"`
	CreationDate       *string  `json:"creation_date,omitempty"`
	IsUsed             bool     `json:"is_used"`
	ProductIDs         []string `json:"products,omitempty"`
	ProgramName        *string  `json:"program_name,omitempty"` // optional human label
	// ExpiresAt : date de fin (nil = sans date de fin, récompenses émises
	// avant la règle des 90 jours, docs/fidelite-parcours-et-cadeaux.md D5).
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// AppliedToOrder : déjà consommée par la commande en cours de
	// modification. Calculé par le serveur, jamais lu du client.
	AppliedToOrder bool `json:"-"`
}

// NextReward : annonce « la prochaine fois » d'un programme de fidélité pour
// la commande en cours (docs/fidelite-parcours-et-cadeaux.md §10). Earned :
// cette commande, une fois clôturée, fait gagner la récompense ; sinon
// Remaining dit ce qu'il restera ensuite (commandes ou centimes) avant elle.
type NextReward struct {
	ProgramID     string   `json:"program_id"`
	ProgramName   string   `json:"program_name"`
	Label         string   `json:"label"` // étape du parcours, sinon nom du programme
	Earned        bool     `json:"earned"`
	Remaining     int      `json:"remaining"`
	RemainingUnit string   `json:"remaining_unit"` // orders ou cents
	RewardType    string   `json:"reward_type"`
	RewardValue   *int     `json:"reward_value,omitempty"`
	ProductIDs    []string `json:"product_ids,omitempty"`
	ValidityDays  int      `json:"validity_days"`
	Step          int      `json:"step,omitempty"`  // parcours : étape (1 = première)
	Steps         int      `json:"steps,omitempty"` // parcours : nombre d'étapes
}

// PricingCustomerReward décrit une récompense du client de la commande dans
// la réponse du calcul de prix : appliquée ou non, et, pour un produit
// offert, les produits qui la déclenchent (suggestion « Ajouter » en caisse
// et « Choisir » sur ScanNOrder quand aucun n'est dans le panier).
type PricingCustomerReward struct {
	RewardID    string     `json:"reward_id"`
	RewardType  string     `json:"reward_type"`
	RewardValue *int       `json:"reward_value,omitempty"`
	ProductIDs  []string   `json:"product_ids,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	Applied     bool       `json:"applied"`
}

type PricingOrder struct {
	OrderType  string `json:"order_type"`
	IsDelivery string `json:"is_delivery"`
	Currency   string `json:"currency"`

	Products []*PricingOrderProduct `json:"products"`

	// Calculated values
	TTC          float64 `json:"ttc"`
	TVA          float64 `json:"tva"`
	HT           float64 `json:"ht"`
	DeliveryFees float64 `json:"delivery_fees"`

	UsedRewards []UsedReward `json:"used_rewards,omitempty"`
}

type PricingOrderProduct struct {
	ProductID   int64   `json:"product_id"`
	Quantity    int     `json:"quantity"`
	Comment     *string `json:"comment,omitempty"`
	Description *string `json:"description,omitempty"`

	// Options & extras
	Extra         []*ProductExtra       `json:"extra,omitempty"`
	Without       []*ProductWithout     `json:"without,omitempty"`
	Configuration *ProductConfiguration `json:"configuration,omitempty"`
}

type PricingResponse struct {
	Status       string          `json:"status"`
	OrderRequest *PricingRequest `json:"order_request"`

	UnavailableProduct []UnavailableProductInfo `json:"unavailable_products"`

	EstimatedDistributionTime int `json:"estimated_distribution_time"`

	MinimumCartForDeliveryOrder float64 `json:"minimum_cart_for_delivery_order,omitempty"`
	IsOrderable                 bool    `json:"is_orderable"`
	NotOrderableReason          string  `json:"not_orderable_reason,omitempty"`

	AppliedDiscounts []string `json:"applied_discounts,omitempty"`

	// CustomerRewards : récompenses disponibles du client de la commande,
	// chargées par le serveur (jamais d'après une liste du client).
	CustomerRewards []PricingCustomerReward `json:"customer_rewards,omitempty"`

	// CustomerMarketingConsent : consentement actuel du client reconnu par son
	// téléphone (ScanNOrder) ; absent pour un client inconnu. Le checkout
	// l'affiche et ne renvoie marketing_consent que si le client clique.
	CustomerMarketingConsent *bool `json:"customer_marketing_consent,omitempty"`

	// NextRewards : annonce « la prochaine fois » (page de suivi ScanNOrder,
	// ticket et panier de la caisse).
	NextRewards []NextReward `json:"next_rewards,omitempty"`
}

type UnavailableProductInfo struct {
	ProductID int64  `json:"product_id"`
	Name      string `json:"name"`
	// Status est textuel : GetUnavailableProducts retourne soit products.status
	// brut ('not_available', '0', ...), soit 'out_of_stock' dérivé quand un
	// composant de recette est épuisé. L'ancien type int faisait échouer le
	// rows.Scan dès qu'un statut non numérique remontait. Les canaux
	// ScanNOrder/Kiosk y ajoutent UnavailableStatusOutOfSchedule.
	Status string `json:"status"`
}

// UnavailableStatusOutOfSchedule marque un produit hors créneau horaire
// (module availabilities) dans UnavailableProductInfo.Status.
const UnavailableStatusOutOfSchedule = "out_of_schedule"

// UnavailableStatusNotAvailableForOrderType marque un produit indisponible
// pour le mode de la commande (available_in / available_take_away /
// available_delivery à FALSE) dans UnavailableProductInfo.Status.
const UnavailableStatusNotAvailableForOrderType = "not_available_for_order_type"

type SelectedProduct struct {
	ProductID       string                   `json:"product_id"`
	ProductName     string                   `json:"product_name"`
	Quantity        int                      `json:"quantity"`
	Comment         *OrderItemCommentPayload `json:"comment"`
	Description     *string                  `json:"description,omitempty"`
	Price           int                      `json:"price"`
	TvaRate         float64                  `json:"tva_rate"`
	Extra           []*OrderExtraPayload     `json:"extra,omitempty"`
	Without         []*OrderWithoutPayload   `json:"without,omitempty"`
	Config          *ProductConfiguration    `json:"configuration,omitempty"`
	DiscountID      *string                  `json:"discount_id,omitempty"`
	DiscountedPrice *int                     `json:"discounted_price,omitempty"`
	OrderedDate     string                   `json:"ordered_date"`
}

type ProductExtra struct {
	ExtraID int64   `json:"extra_id"`
	Price   float64 `json:"price"`
	Name    string  `json:"name"`
}

type ProductWithout struct {
	WithoutID int64  `json:"without_id"`
	Name      string `json:"name"`
}

type ConfigOption struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Selected bool   `json:"selected"`

	// Loaded from DB
	ExtraPrice float64 `json:"extra_price"`
}

type UsedReward struct {
	RewardID string `json:"reward_id"`
}

type UserSettingsRequest struct {
	FirstName            *string `json:"first_name,omitempty"`
	LastName             *string `json:"last_name,omitempty"`
	Email                *string `json:"email,omitempty"`
	Tel                  *string `json:"tel,omitempty"`
	Address              *string `json:"address,omitempty"`
	StreetNumber         *string `json:"street_number,omitempty"`
	Street               *string `json:"street,omitempty"`
	City                 *string `json:"city,omitempty"`
	Country              *string `json:"country,omitempty"`
	ZipCode              *string `json:"zip_code,omitempty"`
	PlanningColor        *string `json:"planning_color,omitempty"`
	ProfilePicture       *string `json:"profile_picture,omitempty"`
	TermsOfUseAccepted   *bool   `json:"terms_of_use_accepted,omitempty"`
	WaiterDeviceToken    *string `json:"waiter_device_token,omitempty"`
	ReceptionDeviceToken *string `json:"reception_device_token,omitempty"`
	DeliveryDeviceToken  *string `json:"delivery_device_token,omitempty"`
}

type ScannorderSettings struct {
	MerchantID             *string `json:"merchant_id,omitempty"`
	Activated              *bool   `json:"activated,omitempty"`
	ShowAddress            *bool   `json:"show_address,omitempty"`
	HeaderBackground       *string `json:"header_background,omitempty"`
	HeaderBackgroundURL    *string `json:"header_background_url,omitempty"`
	HomePage               *bool   `json:"home_page,omitempty"`
	HomePageTitle          *string `json:"home_page_title,omitempty"`
	HomePageDesc           *string `json:"home_page_desc,omitempty"`
	InfoPopupEnabled       *bool   `json:"info_popup_enabled,omitempty"`
	ProductBgColor         *string `json:"product_bg_color,omitempty"`
	BtnColor               *string `json:"btn_color,omitempty"`
	BtnTextColor           *string `json:"btn_text_color,omitempty"`
	DeliveryType           *int    `json:"delivery_type,omitempty"`
	EnablePayments         *bool   `json:"enable_payments,omitempty"`
	InfoPopupTitle         *string `json:"info_popup_title,omitempty"`
	InfoPopupContent       *string `json:"info_popup_content,omitempty"`
	InfoPopupButtonContent *string `json:"info_popup_button_content,omitempty"`
	NavBGColor             *string `json:"nav_bg_color,omitempty"`
	BGColor                *string `json:"bg_color,omitempty"`
	ProductCategBGColor    *string `json:"product_categ_bg_color,omitempty"`
	ProductCategTextColor  *string `json:"product_categ_text_color,omitempty"`
	PopupBGColor           *string `json:"popup_bg_color,omitempty"`
	PopupTextColor         *string `json:"popup_text_color,omitempty"`
	ADTextColor            *string `json:"ad_text_color,omitempty"`
	HomeTextColor          *string `json:"home_text_color,omitempty"`
	ProductTextColor       *string `json:"product_text_color,omitempty"`
	DiscountColor          *string `json:"discount_color,omitempty"`
	DiscountTextColor      *string `json:"discount_text_color,omitempty"`
	BorderRadius           *string `json:"border_radius,omitempty"`
	VariableFees           *string `json:"variable_fees,omitempty"`
	FixedFees              *string `json:"fixed_fees,omitempty"`
	UsersDefaultName       *string `json:"users_default_name,omitempty"`
	SEOTitle               *string `json:"seo_title,omitempty"`
	SEODescription         *string `json:"seo_description,omitempty"`
	SEOKeywords            *string `json:"seo_keywords,omitempty"`
	SEOCuisineType         *string `json:"seo_cuisine_type,omitempty"`
	ShadowStyle            *string `json:"shadow_style,omitempty"`
}
type MerchantMarketingSettings struct {
	ID               string  `json:"id"`
	MerchantID       string  `json:"merchant_id"`
	SMSUnitPrice     string  `json:"sms_unit_price"`
	SMSEnabled       *bool   `json:"sms_enabled,omitempty"`
	EmailEnabled     *bool   `json:"email_enabled,omitempty"`
	SMSSenderName    *string `json:"sms_sender_name,omitempty"`
	EmailSenderName  *string `json:"email_sender_name,omitempty"`
	SMSTemplate      *string `json:"sms_template,omitempty"`
	EmailTemplate    *string `json:"email_template,omitempty"`
	TrackingTemplate *string `json:"tracking_template,omitempty"`
	MessaggioLogin   *string `json:"messaggio_login,omitempty"`
	MessaggioFrom    *string `json:"messaggio_from,omitempty"`
	CreatedAt        *string `json:"created_at,omitempty"`
	UpdatedAt        *string `json:"updated_at,omitempty"`
}
type MerchantParametersSettings struct {
	MerchantID                        string  `json:"merchant_id"`
	LastMenuUpdate                    *string `json:"last_menu_update,omitempty"`
	ManageOnSite                      *bool   `json:"manage_on_site,omitempty"`
	EnabledRating                     *bool   `json:"enabled_rating,omitempty"`
	ManageTakeAway                    *bool   `json:"manage_take_away,omitempty"`
	ManageDelivery                    *bool   `json:"manage_delivery,omitempty"`
	ConcurrentPreparationCapacity     *int    `json:"concurrent_preparation_capacity,omitempty"`
	DeliveryFees                      *int    `json:"delivery_fees,omitempty"`
	DeliveryFeesLimit                 *int    `json:"delivery_fees_limit,omitempty"`
	DeliveryDistanceLimit             *int    `json:"delivery_distance_limit,omitempty"`
	MinimumCartForDeliveryOrder       *int    `json:"minimum_cart_for_delivery_order,omitempty"`
	KitchenShowOnlyPaid               *bool   `json:"kitchen_show_only_paid,omitempty"`
	KitchenShowPendingApproval        *bool   `json:"kitchen_show_pending_approval,omitempty"`
	KitchenDistributionMode           *string `json:"kitchen_distribution_mode,omitempty"`
	ProductionDisplayMode             *string `json:"production_display_mode,omitempty"`
	MinimumPreparationTime            *int    `json:"minimum_preparation_time,omitempty"`
	MaximumPreparationTime            *int    `json:"maximum_preparation_time,omitempty"`
	DisableComponentsUnderSafetyStock *bool   `json:"disable_components_under_safety_stock,omitempty"`
	ServiceRequiredForOrdering        *bool   `json:"service_required_for_ordering,omitempty"`
	CashRegisterRequiredForOrdering   *bool   `json:"cash_register_required_for_ordering,omitempty"`
	WaiterAppCanCashIn                *bool   `json:"waiter_app_can_cash_in,omitempty"`
	WaiterAppCanClockIn               *bool   `json:"waiter_app_can_clock_in,omitempty"`
	AutoCompleteOrders                *bool   `json:"auto_complete_orders,omitempty"`
	AutoCompleteOrdersDelay           *int    `json:"auto_complete_orders_delay,omitempty"`
	AutoAcceptSnoDeliveryOrders       *bool   `json:"auto_accept_sno_delivery_orders,omitempty"`
	AutoAcceptSnoTakeAwayOrders       *bool   `json:"auto_accept_sno_take_away_orders,omitempty"`
	SnoCourseDelayMinutes             *int    `json:"sno_course_delay_minutes,omitempty"` // suites Scan&Order sur place, 0 = manuel
	// Commande à table : création d'une note par un QR imprimé acceptée
	// d'office (docs/commande-a-table.md D6).
	AutoAcceptSnoTablePrintedOrders *bool `json:"auto_accept_sno_table_printed_orders,omitempty"`
	SnoTableWaiterCallEnabled       *bool `json:"sno_table_waiter_call_enabled,omitempty"`
	SnoTableBillRequestEnabled      *bool `json:"sno_table_bill_request_enabled,omitempty"`
	WarningNewOrderNotPaid            *bool   `json:"warning_new_order_not_paid,omitempty"`
	EnableAdvanceOrders               *bool   `json:"enable_advance_orders,omitempty"`
	AdvanceOrderDays                  *int    `json:"advance_order_days,omitempty"`
	PagerNumberRequired               *bool   `json:"pager_number_required,omitempty"`
	POSAutoLockEnabled                *bool   `json:"pos_auto_lock_enabled,omitempty"`
	POSAutoLockDelayMinutes           *int    `json:"pos_auto_lock_delay_minutes,omitempty"`
	POSUpsellEnabled                  *bool   `json:"pos_upsell_enabled,omitempty"`
	POSCoversCountRequired            *bool   `json:"pos_covers_count_required,omitempty"`
	CustomerFormRequirements          *json.RawMessage `json:"customer_form_requirements,omitempty"`
	Currency                          *string `json:"currency,omitempty"`
	IsOpen                            *bool   `json:"is_open,omitempty"`
	PrimaryColor                      *string `json:"primary_color,omitempty"`
	TextColorOnPrimaryColor           *string `json:"text_color_on_primary_color,omitempty"`
	ZoningType                        *string  `json:"zoning_type,omitempty"`
	RadialConeCount                   *int     `json:"radial_cone_count,omitempty"`
	GridCellSizeKm                    *int     `json:"grid_cell_size_km,omitempty"`
	RadialZoneRanges                  *string  `json:"radial_zone_ranges,omitempty"`
	GridOriginLat                     *float64 `json:"grid_origin_lat,omitempty"`
	GridOriginLng                     *float64 `json:"grid_origin_lng,omitempty"`
	CardinalConeCount                 *int     `json:"cardinal_cone_count,omitempty"`
	CardinalZoneRanges                *string  `json:"cardinal_zone_ranges,omitempty"`
}
type MerchantSettings struct {
	MerchantID     *string  `json:"merchant_id,omitempty"`
	BusinessName   *string  `json:"business_name,omitempty"`
	Address        *string  `json:"address,omitempty"`
	StreetNumber   *string  `json:"street_number,omitempty"`
	Street         *string  `json:"street,omitempty"`
	ZipCode        *string  `json:"zip_code,omitempty"`
	City           *string  `json:"city,omitempty"`
	Country        *string  `json:"country,omitempty"`
	Lat            *float64 `json:"lat,omitempty"`
	Lng            *float64 `json:"lng,omitempty"`
	Timezone       *string  `json:"timezone,omitempty"`
	Logo           *string  `json:"logo,omitempty"`
	LogoURL        *string  `json:"logo_url,omitempty"`
	HandicapAccess *bool    `json:"handicap_access,omitempty"`
	SIRET          *string  `json:"SIRET,omitempty"`
	Email          *string  `json:"email,omitempty"`
	Phone          *string  `json:"phone,omitempty"`
	MerchantTel    *string  `json:"merchant_tel,omitempty"`
	IsActive       *bool    `json:"is_active,omitempty"`
	CreationDate   *string  `json:"creation_date,omitempty"`
	WebSite        *string  `json:"web_site,omitempty"`
	// PresetCode : merchant.preset_code, le type d'établissement. Jamais lu
	// depuis le JSON (le bloc brut "merchant" du PATCH /pos/settings
	// contournerait la validation) : seul info.establishment_type, validé par
	// POSService.UpdateMerchantSettings, le renseigne.
	PresetCode *string `json:"-"`
}
type UpdateMerchantSettingsRequest struct {
	Merchant          *MerchantSettings           `json:"merchant,omitempty"`
	Parameters        *MerchantParametersSettings `json:"parameters,omitempty"`
	Marketing         *MerchantMarketingSettings  `json:"marketing,omitempty"`
	Scannorder        *ScannorderSettings         `json:"scannorder,omitempty"`
	Info              *POSSettingsInfoPatch       `json:"info,omitempty"`
	Timings           *POSSettingsTimingsPatch    `json:"timings,omitempty"`
	Ordering          *POSSettingsOrderingPatch   `json:"ordering,omitempty"`
	ScanOrder         *POSSettingsScanOrderPatch  `json:"scan_order,omitempty"`
	Security          *POSSettingsSecurityPatch   `json:"security,omitempty"`
	DeliveryZone      *POSSettingsDeliveryZonePatch `json:"delivery_zone,omitempty"`
	HoursOfOperations *[]POSHoursOfOperationPatch `json:"hours_of_operations,omitempty"`
	CustomerFormRequirements *json.RawMessage      `json:"customer_form_requirements,omitempty"`
}

type POSHoursOfOperation struct {
	ID               string  `json:"id"`
	DayOfWeekFrom    int     `json:"day_of_week_from"`
	DayOfWeekTo      int     `json:"day_of_week_to"`
	HourFrom         string  `json:"hour_from"`
	HourTo           string  `json:"hour_to"`
	BookingCapacity  *int    `json:"booking_capacity,omitempty"`
	FirstBookingTime *string `json:"first_booking_time,omitempty"`
	LastBookingTime  *string `json:"last_booking_time,omitempty"`
	ValidFrom        *string `json:"valid_from,omitempty"`
	ValidTo          *string `json:"valid_to,omitempty"`
	Enabled          bool    `json:"enabled"`
	// BookingsEnabled : la plage accepte des réservations (migration 248,
	// TRUE sans elle). FALSE : ouverte (commande, ScanNOrder…) mais aucune
	// réservation (docs/reservation-tables-v2.md §1).
	BookingsEnabled bool `json:"bookings_enabled"`
}

type POSHoursOfOperationPatch struct {
	ID               *string `json:"id,omitempty"`
	DayOfWeekFrom    int     `json:"day_of_week_from"`
	DayOfWeekTo      int     `json:"day_of_week_to"`
	HourFrom         string  `json:"hour_from"`
	HourTo           string  `json:"hour_to"`
	BookingCapacity  *int    `json:"booking_capacity,omitempty"`
	FirstBookingTime *string `json:"first_booking_time,omitempty"`
	LastBookingTime  *string `json:"last_booking_time,omitempty"`
	ValidFrom        *string `json:"valid_from,omitempty"`
	ValidTo          *string `json:"valid_to,omitempty"`
	Enabled          *bool   `json:"enabled,omitempty"`
	// Champs de réservation (booking_capacity, first/last_booking_time,
	// bookings_enabled) : nil = inchangés sur une plage existante. Seul
	// l'écran Réservations › Créneaux les modifie (PUT /bookings/settings/hours) ;
	// l'écran des horaires d'ouverture ne les envoie qu'à la création d'une
	// plage, pour reporter ceux de la plage d'origine (§1).
	BookingsEnabled *bool `json:"bookings_enabled,omitempty"`
}

type POSSettingsInfo struct {
	Name         string  `json:"name"`
	Phone        string  `json:"phone"`
	SIRET        string  `json:"siret"`
	// Email : adresse de l'établissement (merchant.email), destinataire de
	// repli des documents financiers (docsmode.Recipient).
	Email        string  `json:"email"`
	// Website : site web de l'établissement (merchant.web_site, 100 car. max).
	Website      string  `json:"website"`
	Address      string  `json:"address"`
	Street       string  `json:"street"`
	City         string  `json:"city"`
	PostalCode   string  `json:"postal_code"`
	Country      string  `json:"country"`
	Lat          float64 `json:"lat"`
	Lng          float64 `json:"lng"`
	Currency     string  `json:"currency"`
	PrimaryColor string  `json:"primary_color"`
	TextColor    string  `json:"text_color"`
	IsOpen       bool    `json:"is_open"`
	LogoURL      string  `json:"logo_url"`
	// EstablishmentType : type d'établissement (merchant.preset_code), choisi à
	// l'inscription puis modifiable : traditional, brasserie, pizzeria,
	// fast_food, snack, bakery (merchant_presets actifs). Vide si jamais
	// renseigné (établissement créé avant le parcours d'inscription).
	EstablishmentType string `json:"establishment_type"`
}

type POSSettingsInfoPatch struct {
	Name         *string  `json:"name,omitempty"`
	Phone        *string  `json:"phone,omitempty"`
	SIRET        *string  `json:"siret,omitempty"`
	Email        *string  `json:"email,omitempty"`
	Website      *string  `json:"website,omitempty"`
	Address      *string  `json:"address,omitempty"`
	Street       *string  `json:"street,omitempty"`
	City         *string  `json:"city,omitempty"`
	PostalCode   *string  `json:"postal_code,omitempty"`
	Country      *string  `json:"country,omitempty"`
	Lat          *float64 `json:"lat,omitempty"`
	Lng          *float64 `json:"lng,omitempty"`
	Currency     *string  `json:"currency,omitempty"`
	PrimaryColor *string  `json:"primary_color,omitempty"`
	TextColor    *string  `json:"text_color,omitempty"`
	IsOpen       *bool    `json:"is_open,omitempty"`
	// EstablishmentType : vide = inchangé (le back-office renvoie tout le bloc
	// info, y compris pour un établissement sans type) ; sinon un code
	// merchant_presets actif, sous peine de 400.
	EstablishmentType *string `json:"establishment_type,omitempty"`
}

type POSSettingsTimings struct {
	WaitTimeMin      int  `json:"wait_time_min"`
	WaitTimeMax      int  `json:"wait_time_max"`
	AutoCloseEnabled bool `json:"auto_close_enabled"`
	AutoCloseDelay   int  `json:"auto_close_delay"`
}

type POSSettingsTimingsPatch struct {
	WaitTimeMin      *int  `json:"wait_time_min,omitempty"`
	WaitTimeMax      *int  `json:"wait_time_max,omitempty"`
	AutoCloseEnabled *bool `json:"auto_close_enabled,omitempty"`
	AutoCloseDelay   *int  `json:"auto_close_delay,omitempty"`
}

type POSSettingsOrdering struct {
	PaidOrdersOnly     bool   `json:"paid_orders_only"`
	ConcurrentCapacity int    `json:"concurrent_capacity"`
	ServiceRequired    string `json:"service_required"`
	DisableLowStock    bool   `json:"disable_low_stock"`
	RegisterRequired   bool   `json:"register_required"`
	ActiveOnSite       bool   `json:"active_on_site"`
	ActiveTakeaway     bool   `json:"active_takeaway"`
	ActiveDelivery     bool   `json:"active_delivery"`
	UpsellEnabled      bool   `json:"upsell_enabled"`
	// Persiste dans merchant_parameters.pos_covers_count_required.
	CoversCountRequired bool `json:"covers_count_required"`
	// Persiste dans merchant_parameters.waiter_app_can_cash_in : colonne
	// heritee de l'app serveur, reaffectee ici a l'encaissement sur telephone
	// (le POS et l'app serveur sont le meme binaire, distingues par la classe
	// d'appareil). Le nom expose dit ce que le reglage fait aujourd'hui.
	MobilePaymentEnabled bool `json:"mobile_payment_enabled"`
	// Persiste dans merchant_parameters.warning_new_order_not_paid : le POS
	// demande confirmation avant de creer une commande sans paiement.
	UnpaidOrderWarning bool `json:"unpaid_order_warning"`
	CustomerFormRequirements *json.RawMessage `json:"customer_form_requirements,omitempty"`
	ProductionDisplayMode string `json:"production_display_mode"`
}

type POSSettingsOrderingPatch struct {
	PaidOrdersOnly     *bool   `json:"paid_orders_only,omitempty"`
	ConcurrentCapacity *int    `json:"concurrent_capacity,omitempty"`
	ServiceRequired    *string `json:"service_required,omitempty"`
	DisableLowStock    *bool   `json:"disable_low_stock,omitempty"`
	RegisterRequired   *bool   `json:"register_required,omitempty"`
	ActiveOnSite       *bool   `json:"active_on_site,omitempty"`
	ActiveTakeaway     *bool   `json:"active_takeaway,omitempty"`
	ActiveDelivery     *bool   `json:"active_delivery,omitempty"`
	UpsellEnabled      *bool   `json:"upsell_enabled,omitempty"`
	CoversCountRequired  *bool `json:"covers_count_required,omitempty"`
	MobilePaymentEnabled *bool `json:"mobile_payment_enabled,omitempty"`
	UnpaidOrderWarning   *bool `json:"unpaid_order_warning,omitempty"`
	ProductionDisplayMode *string `json:"production_display_mode,omitempty"`
}

type POSSettingsScanOrder struct {
	ActiveDelivery     bool `json:"active_delivery"`
	ActiveTakeaway     bool `json:"active_takeaway"`
	ActiveOnSite       bool `json:"active_on_site"`
	AutoAcceptDelivery bool `json:"auto_accept_delivery"`
	AutoAcceptTakeaway bool `json:"auto_accept_takeaway"`
	AllowScheduled     bool `json:"allow_scheduled"`
	MaxScheduleDays    int  `json:"max_schedule_days"`
	EnableRating       bool `json:"enable_rating"`
	// CourseDelayMinutes : suites des commandes sur place, délai d'envoi
	// automatique des suites suivantes (0 = réclamées depuis la caisse).
	CourseDelayMinutes int `json:"course_delay_minutes"`
	// AutoAcceptTablePrinted : commande à table, note créée par un QR imprimé
	// acceptée d'office (vrai par défaut) ; faux = « à accepter ».
	AutoAcceptTablePrinted bool `json:"auto_accept_table_printed"`
	// WaiterCallEnabled / BillRequestEnabled : boutons « Appeler un serveur » et
	// « Demander l'addition » sur le téléphone de la table (vrai par défaut).
	WaiterCallEnabled  bool `json:"waiter_call_enabled"`
	BillRequestEnabled bool `json:"bill_request_enabled"`
}

type POSSettingsScanOrderPatch struct {
	ActiveDelivery     *bool `json:"active_delivery,omitempty"`
	ActiveTakeaway     *bool `json:"active_takeaway,omitempty"`
	ActiveOnSite       *bool `json:"active_on_site,omitempty"`
	AutoAcceptDelivery *bool `json:"auto_accept_delivery,omitempty"`
	AutoAcceptTakeaway *bool `json:"auto_accept_takeaway,omitempty"`
	AllowScheduled     *bool `json:"allow_scheduled,omitempty"`
	MaxScheduleDays    *int  `json:"max_schedule_days,omitempty"`
	EnableRating       *bool `json:"enable_rating,omitempty"`
	CourseDelayMinutes *int  `json:"course_delay_minutes,omitempty"`
	AutoAcceptTablePrinted *bool `json:"auto_accept_table_printed,omitempty"`
	WaiterCallEnabled      *bool `json:"waiter_call_enabled,omitempty"`
	BillRequestEnabled     *bool `json:"bill_request_enabled,omitempty"`
}

type POSSettingsSecurity struct {
	POSAutoLockEnabled      bool `json:"pos_auto_lock_enabled"`
	POSAutoLockDelayMinutes int  `json:"pos_auto_lock_delay_minutes"`
}

type POSSettingsSecurityPatch struct {
	POSAutoLockEnabled      *bool `json:"pos_auto_lock_enabled,omitempty"`
	POSAutoLockDelayMinutes *int  `json:"pos_auto_lock_delay_minutes,omitempty"`
}

// POSSettingsDeliveryZone expose le zonage de livraison (cardinal/radial/grille)
// stocke dans merchant_parameters. GridOriginLat/Lng restent nullable : 0,0 est
// une coordonnee valide et ne doit pas etre confondue avec "non configure".
type POSSettingsDeliveryZone struct {
	ZoningType         string   `json:"zoning_type"`
	CardinalConeCount  int      `json:"cardinal_cone_count"`
	CardinalZoneRanges string   `json:"cardinal_zone_ranges"`
	RadialConeCount    int      `json:"radial_cone_count"`
	RadialZoneRanges   string   `json:"radial_zone_ranges"`
	GridCellSizeKm     int      `json:"grid_cell_size_km"`
	GridOriginLat      *float64 `json:"grid_origin_lat"`
	GridOriginLng      *float64 `json:"grid_origin_lng"`
}

type POSSettingsDeliveryZonePatch struct {
	ZoningType         *string  `json:"zoning_type,omitempty"`
	CardinalConeCount  *int     `json:"cardinal_cone_count,omitempty"`
	CardinalZoneRanges *string  `json:"cardinal_zone_ranges,omitempty"`
	RadialConeCount    *int     `json:"radial_cone_count,omitempty"`
	RadialZoneRanges   *string  `json:"radial_zone_ranges,omitempty"`
	GridCellSizeKm     *int     `json:"grid_cell_size_km,omitempty"`
	GridOriginLat      *float64 `json:"grid_origin_lat,omitempty"`
	GridOriginLng      *float64 `json:"grid_origin_lng,omitempty"`
}

type POSSettingsResponse struct {
	Info              POSSettingsInfo          `json:"info"`
	Timings           POSSettingsTimings       `json:"timings"`
	Ordering          POSSettingsOrdering      `json:"ordering"`
	ScanOrder         POSSettingsScanOrder     `json:"scan_order"`
	Security          POSSettingsSecurity      `json:"security"`
	DeliveryZone      POSSettingsDeliveryZone  `json:"delivery_zone"`
	HoursOfOperations []POSHoursOfOperation    `json:"hours_of_operations"`
}

type UserProfileResponse struct {
	FirstName     string  `json:"firstname"`
	LastName      string  `json:"lastname"`
	Email         string  `json:"email"`
	Phone         string  `json:"phone"`
	Address       string  `json:"address"`
	Street        string  `json:"street"`
	City          string  `json:"city"`
	PostalCode    string  `json:"postal_code"`
	Country       string  `json:"country"`
	Lat           float64 `json:"lat"`
	Lng           float64 `json:"lng"`
	Avatar        string  `json:"avatar"`
	MFAType       string  `json:"mfa_type"`
	EmailVerified bool    `json:"email_verified"`
	PhoneVerified bool    `json:"phone_verified"`
	// AcceptsMarketing : users.accepts_marketing, consentement aux conseils et
	// actualités de Wello Resto, donné (ou non) à l'inscription et retirable à
	// tout moment depuis Mon profil.
	AcceptsMarketing bool `json:"accepts_marketing"`
}

type UpdateUserProfileRequest struct {
	FirstName  *string  `json:"firstname,omitempty"`
	LastName   *string  `json:"lastname,omitempty"`
	Email      *string  `json:"email,omitempty"`
	Phone      *string  `json:"phone,omitempty"`
	Address    *string  `json:"address,omitempty"`
	Street     *string  `json:"street,omitempty"`
	City       *string  `json:"city,omitempty"`
	PostalCode *string  `json:"postal_code,omitempty"`
	Country    *string  `json:"country,omitempty"`
	Lat        *float64 `json:"lat,omitempty"`
	Lng        *float64 `json:"lng,omitempty"`
	MFAType    *string  `json:"mfa_type,omitempty"`
	AcceptsMarketing *bool `json:"accepts_marketing,omitempty"`
}

type UpdatePasswordRequest struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password"`
}

type UpdateLocationRequest struct {
	UserID   string   `json:"user_id"`
	Lat      float64  `json:"lat"`
	Lng      float64  `json:"lng"`
	Heading  *float64 `json:"heading,omitempty"`
	Accuracy *float64 `json:"accuracy,omitempty"`
	Speed    *float64 `json:"speed,omitempty"`
}

const (
	BrandUberEats   = "UBER_EATS"
	BrandDeliveroo  = "DELIVEROO"
	BrandWelloResto = "WELLO_RESTO"

	PaymentUberEats  = "UBER_EATS"
	PaymentDeliveroo = "DELIVEROO"
	PaymentStripe    = "STRIPE"
)

// IsMarketplaceBrand dit si la commande vient d'une plateforme de livraison
// (Uber Eats, Deliveroo). Le client l'a déjà payée : elle ne peut pas être
// refusée en silence par la caisse, c'est le personnel qui décide.
func IsMarketplaceBrand(brand string) bool {
	return brand == BrandUberEats || brand == BrandDeliveroo
}

type OrderMeta struct {
	Brand        string
	MerchantID   string // kept as string to match your desired future ids
	BrandOrderID string
	CreationDate time.Time
}

type DenyOrderRequest struct {
	DeletionReasonID   string `json:"deletion_reason_id" binding:"required"`
	DeletionReasonType string `json:"deletion_reason_type" binding:"required"`
	DeletionComment    string `json:"deletion_comment"     binding:"required"`
	UserID             string `json:"user_id"              binding:"required"`
	MerchantID         string `json:"merchant_id"          binding:"required"`
}

type DenyOrderInput struct {
	OrderID            string
	DeletionReasonID   string
	DeletionReasonType string
	DeletionComment    string
	UserID             string
	MerchantID         string
}

type ReadyForDistributionInput struct {
	OrderID    string
	MerchantID string
	UserID     string
}

type ReadyForDistributionRequest struct {
	MerchantID string `json:"merchant_id" binding:"required"`
	UserID     string `json:"user_id"     binding:"required"`
}

type DeleteOrderRequest struct {
	MerchantID       int    `json:"merchant_id" binding:"required"`
	UserID           int    `json:"user_id" binding:"required"`
	DeletionReasonID int    `json:"deletion_reason_id" binding:"required"`
	DeletionComment  string `json:"deletion_comment"`
}
