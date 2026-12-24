package models

import (
	"encoding/json"
	"time"
)

const (
	OrderTypeIn       = "IN"
	OrderTypeTakeAway = "TAKE_AWAY"
	OrderTypeDelivery = "DELIVERY"

	FulfillmentTypeRestaurant = "DELIVERY_BY_RESTAURANT"
	FulfillmentTypeDeliveroo  = "DELIVEROO"

	MerchantApprovalPendingApproval = "PENDING_APPROVAL"

	// MerchantApprovalPendingCardPayment marque une commande borne (Kiosk) créée
	// en paiement carte (Stripe Terminal) dont le paiement n'est pas encore
	// confirmé. Valeur distincte de PENDING_APPROVAL (paiement comptoir) : une
	// commande carte ne doit pas partir en cuisine tant que le webhook Stripe
	// n'a pas confirmé le paiement (payment_intent.succeeded card_present).
	// Le webhook la fait ensuite transiter vers ACCEPTED via SetOrderAccepted,
	// même mécanisme que le paiement comptoir — voir docs/KIOSK_DECISIONS.md.
	MerchantApprovalPendingCardPayment = "PENDING_CARD_PAYMENT"
)

// VoidOrderBrandStatusesSQL liste les brand_status d'une commande close qui
// n'a jamais constitué une vente, sous forme de liste SQL à placer après
// `upper(o.brand_status) NOT IN ` dans les requêtes fiscales qui lisent les
// lignes de commande (TVA du rapport comptable et du registre de caisse) :
//   - DELETED / CANCELED : commande supprimée ou annulée ;
//   - DENIED : commande refusée à l'arrivée — DenyOrderLocal et le webhook
//     Deliveroo la passent en state='CLOSED' sans qu'elle ait été vendue ;
//   - DELIVERY_CANCELED / DELIVERY_FAILED : livraison avortée, cf.
//     docs/diagnostic-rapport-comptable-croq-o-pizzas.sql.
//
// Toujours comparer via upper(...) : des lignes historiques en prod portent un
// brand_status en minuscules (cf. analytics/scope.go).
const VoidOrderBrandStatusesSQL = `('DELETED', 'CANCELED', 'DENIED', 'DELIVERY_CANCELED', 'DELIVERY_FAILED')`

// OrderItemTVAIDSQL renvoie l'expression SQL de la catégorie de TVA d'une
// ligne de commande : celle figée sur la ligne à la vente (orderitems.tva_id,
// migration 164), à défaut celle du produit pour le type de la commande — la
// dérivation historique, qui suit la configuration produit du jour. Les
// paramètres sont les alias SQL de orderitems, orders et products.
// Cf. docs/TVA_FIGEE_LIGNES_COMMANDE.md.
func OrderItemTVAIDSQL(item, order, product string) string {
	return "COALESCE(" + item + ".tva_id, CASE" +
		" WHEN " + order + ".order_type = 'DELIVERY' THEN " + product + ".tva_delivery_id" +
		" WHEN " + order + ".order_type = 'TAKE_AWAY' THEN " + product + ".tva_take_away_id" +
		" ELSE " + product + ".tva_in_id END)"
}

// OrderItemTVARateSQL renvoie l'expression SQL du taux de TVA d'une ligne :
// celui figé sur la ligne, à défaut celui de la catégorie jointe via
// OrderItemTVAIDSQL. Les paramètres sont les alias de orderitems et de
// tva_categories.
func OrderItemTVARateSQL(item, category string) string {
	return "COALESCE(" + item + ".tva_rate, " + category + ".tva_rate)"
}

// DeliveryFeesTVARateSQL renvoie l'expression SQL du taux de TVA des frais de
// livraison d'une commande : celui figé sur la commande, à défaut celui de la
// catégorie -1 jointe. Les paramètres sont les alias de orders et de
// tva_categories.
func DeliveryFeesTVARateSQL(order, category string) string {
	return "COALESCE(" + order + ".delivery_fees_tva_rate, " + category + ".tva_rate)"
}

// Options payantes d'une ligne (order_item_configuration), à ajouter au prix de
// la ligne et à ses suppléments (extra) : elles ne sont dans aucun des deux, et
// le ticket de caisse les compte (receipt.GetOrderSaleLines). Surcoût figé à la
// vente (migration 173), à défaut celui du catalogue, × quantité de l'option.
//
// OrderItemPaidOptionsJoinSQL est la jointure (colonne option_price, en
// centimes, par ligne) ; OrderItemPaidOptionsTTCSQL le terme à additionner au
// prix unitaire de la ligne avant de multiplier par sa quantité. Uber Eats et
// Deliveroo sont exclus, comme sur le ticket : on ne sait pas si le prix unitaire
// de la plateforme inclut déjà ses modificateurs. Paramètres : alias de
// orderitems / de la jointure / de orders.
func OrderItemPaidOptionsJoinSQL(item, join string) string {
	return `LEFT JOIN (
			SELECT oic.order_item_id,
			       CAST(SUM(oic.quantity * COALESCE(oic.extra_price, cao.extra_price, 0)) AS bigint) AS option_price
			FROM order_item_configuration oic
			LEFT JOIN configurable_attribute_options cao ON cao.id = oic.configuration_attribute_option_id
			WHERE oic.quantity > 0
			GROUP BY oic.order_item_id
		) ` + join + ` ON ` + join + `.order_item_id = ` + item + `.order_item_id`
}

func OrderItemPaidOptionsTTCSQL(join, order string) string {
	return "CASE WHEN COALESCE(" + order + ".brand, '') IN ('" + BrandUberEats + "', '" + BrandDeliveroo + "') THEN 0" +
		" ELSE COALESCE(" + join + ".option_price, 0) END"
}

// OrderItemInsert represents an order item insert
type OrderItemInsert struct {
	OrderID         string
	OrderItemID     *string
	ProductID       string
	MerchantID      string
	Quantity        int
	DiscountID      *string
	RewardID        *string // récompense de fidélité de la ligne (orderitems.reward_id)
	RewardDiscount  int     // part d'une réduction de fidélité retirée du prix unitaire (orderitems.reward_discount)
	Price           int     // Final price (discounted_price if provided, otherwise base_price)
	BasePrice       int  // Original price before discounts
	DiscountedPrice *int // Discounted price (optional)
	DelayID         *string
	Comment         *string
	CreatedBy       string
	IsUpsell        bool // true when this line was added from an upsell suggestion
	Course          *int // orderitems.course : numéro de suite, nil = hors suite

	// CostPriceUnit/CostPriceReason snapshot the frozen unit cost-of-goods at
	// write time (see internal/modules/order_life_cycle.resolveOrderItemCost).
	// CostPriceUnit is nil whenever it can't be trusted — CostPriceReason then
	// explains why (costing.ReasonNoRecipe / costing.ReasonIncompleteRecipe).
	CostPriceUnit   *int
	CostPriceReason *string
}

type ExtraInsert struct {
	OrderID     string
	OrderItemID string
	ComponentID string
	ProductID   string
	MerchantID  string
	Price       int

	// CostPriceUnit/CostPriceReason snapshot the frozen cost of this
	// supplement at write time (PROMPT 11, §3 — see
	// internal/modules/order_life_cycle.freezeExtraCost). CostPriceUnit is
	// nil whenever it can't be trusted — CostPriceReason then explains why.
	CostPriceUnit   *int
	CostPriceReason *string
}
type WithoutInsert struct {
	OrderID     string
	OrderItemID string
	ComponentID string
	ProductID   string
	MerchantID  string
}
type ConfigInsert struct {
	OrderItemID string
	AttributeID string
	OptionID    string
	Quantity    int

	// CostPriceUnit/CostPriceReason snapshot the frozen cost of this selected
	// option at write time (PROMPT 11, §3 — see
	// internal/modules/order_life_cycle.freezeOptionCost). CostPriceUnit is
	// nil whenever it can't be trusted — CostPriceReason then explains why.
	CostPriceUnit   *int
	CostPriceReason *string

	// ExtraPrice est le surcoût unitaire de l'option tel que facturé, figé à
	// l'écriture (order_item_configuration.extra_price, migration 173, lot D
	// conformité caisse) — voir order_life_cycle.freezeOptionPrice.
	ExtraPrice *int
}

type OrderComment struct {
	OrderID      *string    `json:"order_id,omitempty"`
	UserName     *string    `json:"user_name,omitempty"`
	Content      *string    `json:"content,omitempty"`
	CreationDate *time.Time `json:"creation_date,omitempty"`
}

type TableAttributes struct {
	PMR     bool `json:"pmr"`
	Terrace bool `json:"terrace"`
	VIP     bool `json:"vip"`
	Window  bool `json:"window"`
	// WalkInOnly : table gardée pour les clients sans réservation, jamais
	// proposée en ligne (le personnel peut toujours y placer une réservation).
	// Absent (ancienne donnée) = réservable.
	WalkInOnly bool `json:"walk_in_only"`
}

type Location struct {
	LocationID    string           `json:"location_id"`
	OrderID       *string          `json:"order_id"`
	BookingID     *string          `json:"booking_id"`
	LocationName  string           `json:"location_name"`
	LocationDesc  *string          `json:"location_desc"`
	Seats         int              `json:"seats"`
	Order         int              `json:"order"`
	FloorID       string           `json:"floor_id,omitempty"`
	Shape         string           `json:"shape,omitempty"`
	X             float64          `json:"x,omitempty"`
	Y             float64          `json:"y,omitempty"`
	W             float64          `json:"width,omitempty"`
	H             float64          `json:"height,omitempty"`
	Angle         float64          `json:"angle,omitempty"`
	OpenOrderID   *string          `json:"open_order_id,omitempty"`
	OpenOrderNum  *string          `json:"open_order_num,omitempty"`  // numéro affiché (orders.order_num) ; OpenOrderID = identifiant technique
	OrderOpenedAt *string          `json:"order_opened_at,omitempty"` // ISO 8601 UTC, nil si pas de commande ouverte
	// OpenOrderPaid : la commande ouverte est entièrement réglée (paiements actifs
	// ≥ prix) ; le personnel la clôt (badge « Payée » du plan de salle).
	OpenOrderPaid bool `json:"open_order_paid,omitempty"`
	Available     bool             `json:"available,omitempty"`
	Bookings      []Booking        `json:"bookings"`
	Booking       *LocationBooking `json:"booking,omitempty"`
	// CurrentBooking : réservation qui occupe la table maintenant (confirmed,
	// ou seated sans commande ; de 30 min avant son début à 30 min après sa
	// fin prévue). Booking, lui, reste la prochaine réservation du plan.
	CurrentBooking *LocationBooking `json:"current_booking,omitempty"`
	// BookingConflict n'est renseigné que si booking_date_from/booking_date_to
	// sont passés à GET /locations : réservation active (PENDING_APPROVAL,
	// ACCEPTED ou ORDER_OPEN) chevauchant ce créneau sur cette table, calculée
	// avec la même règle que le contrôle serveur de bookings.FindConflictingBookings
	// (qui renverrait 409 table_conflict pour cette table sur ce créneau).
	BookingConflict *LocationBooking `json:"booking_conflict,omitempty"`
	// Timeline n'est renseigné que si range_from/range_to sont passés à GET
	// /locations : toutes les réservations actives (PENDING_APPROVAL, ACCEPTED,
	// ORDER_OPEN) de la table chevauchant la période, triées par début. Sert à
	// la réglette horaire du POS, qui calcule l'occupation en local. Clé
	// distincte de Bookings, que le POS renvoie tel quel à la création de
	// commande et qu'on ne veut pas alourdir.
	Timeline   []LocationTimelineEntry `json:"timeline,omitempty"`
	Attributes *TableAttributes        `json:"attributes,omitempty"`
}

// LocationTimelineEntry : une réservation active d'une table sur la période
// demandée (Location.Timeline). Fin calculée avec la même règle que le
// contrôle de conflit (booking_date_to, sinon départ + booking_duration).
type LocationTimelineEntry struct {
	BookingID     string `json:"booking_id"`
	BookingNumber string `json:"booking_number"`
	Status        string `json:"status"`
	PartySize     int    `json:"party_size"`
	StartsAt      string `json:"starts_at"` // ISO 8601 UTC
	EndsAt        string `json:"ends_at"`   // ISO 8601 UTC
	CustomerName  string `json:"customer_name"`
}

// LocationOpenRange : plage d'ouverture datée du marchand (hours_of_operation)
// sur la période demandée, pour griser les heures fermées de la réglette.
type LocationOpenRange struct {
	From string `json:"from"` // ISO 8601 UTC
	To   string `json:"to"`   // ISO 8601 UTC
}

// LocationBooking résume, pour une table du plan de salle, la prochaine
// réservation active (PENDING_APPROVAL, ACCEPTED ou ORDER_OPEN) sur le créneau actif (dérivée de Location.Bookings,
// déjà chargées via la jointure booked_location de GetLocations). Réutilisé
// tel quel pour Location.BookingConflict (même shape, sémantique différente).
type LocationBooking struct {
	BookingID     string `json:"booking_id"`
	BookingNumber string `json:"booking_number"`
	PartySize     int    `json:"party_size"`
	StartsAt      string `json:"starts_at"` // ISO 8601 UTC
	EndsAt        string `json:"ends_at"`   // ISO 8601 UTC
	CustomerName  string `json:"customer_name"`

	// Statut : renseigné pour Location.Booking et Location.CurrentBooking.
	Status string `json:"status,omitempty"`

	// Renseignés seulement pour Location.CurrentBooking : la caisse pose ce
	// client sur la commande qu'elle ouvre sur la table.
	CustomerID        *string `json:"customer_id,omitempty"`
	CustomerFirstName string  `json:"customer_first_name,omitempty"`
	CustomerLastName  string  `json:"customer_last_name,omitempty"`
	CustomerPhone     string  `json:"customer_phone,omitempty"`
	CustomerEmail     string  `json:"customer_email,omitempty"`
}

type LocationResponse struct {
	Locations []Location `json:"locations"`
	Floors    []Floor    `json:"floors"`
	Areas     []Area     `json:"areas"`
	Obstacles []Obstacle `json:"obstacles"`
	// Revision du plan de salle (floor_plan_revisions). L'éditeur la renvoie
	// à la publication (base_revision) pour détecter une publication
	// concurrente. 0 = jamais publié par lot.
	Revision int64 `json:"revision"`
	// Renseignés uniquement avec range_from/range_to (réglette horaire) :
	// durée de résa par défaut (estimation de fin des commandes ouvertes) et
	// plages d'ouverture de la période. OpenRanges est un pointeur pour
	// distinguer "non demandé" (absent) de "fermé toute la période" ([]).
	DefaultBookingDuration int                  `json:"default_booking_duration,omitempty"`
	OpenRanges             *[]LocationOpenRange `json:"open_ranges,omitempty"`
	// Combinations : combinaisons de tables actives (lot E,
	// docs/reservation-tables.md §9), affichées par la caisse à
	// l'attribution. Vide sans migration 242.
	Combinations []TableCombinationSummary `json:"combinations"`
}

// TableCombinationSummary : tables qu'on peut rapprocher, et leurs places.
type TableCombinationSummary struct {
	ID          int64    `json:"id"`
	LocationIDs []string `json:"location_ids"`
	Seats       int      `json:"seats"`
}

type Floor struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Area struct {
	ID          string          `json:"id"`
	FloorID     string          `json:"floor_id"`
	Name        string          `json:"name"`
	Points      json.RawMessage `json:"points"` // Utilisation de RawMessage pour le JSON brut
	X           float64         `json:"x"`
	Y           float64         `json:"y"`
	Angle       float64         `json:"angle"`
	StrokeColor string          `json:"stroke_color"`
	Color       string          `json:"color"`
}

type Obstacle struct {
	ID        string   `json:"id"`
	FloorID   string   `json:"floor_id"`
	Type      string   `json:"type"`
	X         float64  `json:"x"`
	Y         float64  `json:"y"`
	Width     float64  `json:"width"`
	Height    float64  `json:"height"`
	Angle     float64  `json:"angle"`
	Direction *float64 `json:"direction"`
	Enabled   bool     `json:"enabled"`
}

type PaymentItem struct {
	OrderItemID string `json:"order_item_id"`
	Quantity    int    `json:"quantity"`
}

type Customer struct {
	CustomerID                         *string  `json:"customer_id"`
	CustomerCode                       *string  `json:"customer_code"`
	CustomerName                       *string  `json:"customer_name"`
	CustomerFirstName                  *string  `json:"customer_first_name"`
	CustomerLastName                   *string  `json:"customer_last_name"`
	CustomerTel                        *string  `json:"customer_tel"`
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
	AdvertisingConsent                 *bool    `json:"advertising_consent"`
	CustomerBrand                      *string  `json:"customer_brand"`
	// CustomerBrandID : identifiant du client chez la plateforme d'origine (eater.id
	// d'Uber Eats). Il sert à retrouver la fiche d'un client qui recommande
	// (CustomersRepository.FindCustomerIDByBrandID) ; les fiches WELLO_RESTO n'en ont pas.
	CustomerBrandID       *string `json:"customer_brand_id"`
	CustomerDeliveryNotes *string `json:"customer_delivery_notes"`
	// AcquisitionSource (A6b) : canal d'acquisition, capté uniquement à la
	// création de la fiche — laisser nil sur une mise à jour d'un client
	// existant (voir CustomersRepository.UpdateOrCreateCustomer, qui n'écrit
	// ce champ que dans sa branche INSERT).
	AcquisitionSource *string `json:"acquisition_source,omitempty"`
}

type Order struct {
	OrderID               string           `json:"order_id"`
	PublicID              *string          `json:"public_id"` // seul id à mettre dans un lien client ; nil avant le 2026-06-18
	CanReopen             *bool            `json:"can_reopen,omitempty"` // historique (POST /orders/history), commandes closes : réouverture acceptée (lot C conformité caisse)
	MerchantID            *string          `json:"merchant_id,omitempty"`
	OrderNum              *string          `json:"order_num"`
	DeliverySessionID     *string          `json:"delivery_session_id"`
	DeliveryPriority      *int             `json:"delivery_priority"`
	Brand                 *string          `json:"brand"`
	BrandOrderID          *string          `json:"brand_order_id"`
	BrandOrderNum         *string          `json:"brand_order_num"`
	BrandStatus           *string          `json:"brand_status"`
	OrderType             *string          `json:"order_type"`
	CutleryNotes          *string          `json:"cutlery_notes"`
	State                 *string          `json:"state"`
	Scheduled             bool             `json:"scheduled"`
	TTC                   int64            `json:"TTC"`
	TVA                   *int64           `json:"TVA"`
	HT                    *int64           `json:"HT"`
	CartDiscountID        *string          `json:"cart_discount_id,omitempty"`
	CartDiscountCode      *string          `json:"cart_discount_code,omitempty"`
	CartDiscountAmount    int64            `json:"cart_discount_amount"`
	PlacesSettings        *int64           `json:"places_settings"`
	PagerNumber           *string          `json:"pager_number"`
	IsPaid                bool             `json:"isPaid"`
	IsDistributed         bool             `json:"isDistributed"`
	IsSNO                 bool             `json:"isSNO"`
	EstimatedReady        *int             `json:"estimated_ready"`
	DeliveryTravelSeconds *int             `json:"delivery_travel_seconds"`
	ProductionReadyAt     *int             `json:"production_ready_at"`
	// ProductionReadyManual : production_ready_at est une heure cuisine
	// choisie à la main, pas le calcul automatique.
	ProductionReadyManual bool             `json:"production_ready_manual"`
	DeliveryArrivalAt     *int             `json:"delivery_arrival_at"`
	MerchantApproval      string           `json:"merchant_approval"`
	DeliveryFees          *int64           `json:"delivery_fees"`
	// Fees : lignes de frais de la commande (order_fees, triées par id),
	// toujours un tableau dans les commandes lues par l'API. Lot C1 : la
	// livraison n'y est pas encore, elle reste dans DeliveryFees ; afficher
	// DeliveryFees puis chaque frais dont le type n'est pas « delivery »
	// (docs/lignes-de-frais.md §7.1).
	Fees                  []OrderFee       `json:"fees"`
	Customer              *Customer        `json:"customer"`
	Comment               *string          `json:"comment,omitempty"`
	Payments              []Payment        `json:"payments"`
	// ExpectedPayment : paiement annoncé (orders.expected_mop), nil si rien
	// n'a été annoncé. Une intention, pas un paiement : le statut « payé »
	// vient de Payments.
	ExpectedPayment       *ExpectedPayment `json:"expected_payment"`
	Responsible           *OrderUser       `json:"responsible"`
	Location              []Location       `json:"location"`
	Products              []ProductEntry   `json:"products"`
	Priority              *int             `json:"priority"`
	CreationDate          int64            `json:"creation_date"`
	FulfillmentType       *string          `json:"fulfillment_type"`
	OrderSource           *string          `json:"order_source"` // canal (orders.order_source) : WELLO_RESTO_POS, KIOSK, SCANNORDER, UBER_EATS, DELIVEROO ; nil si non reconnu
	KioskName             *string          `json:"kiosk_name"`   // nom de la borne (kiosks.name), commandes KIOSK uniquement
	LastUpdate            int64            `json:"last_update"`
	DeliverySession       *DeliverySession `json:"delivery_session"`
	CashRegister          *CashRegister    `json:"cash_register"`
	DeliveryStop          *DeliveryStop    `json:"delivery_stop,omitempty"`
	// Cancellation n'est renseigné que pour une commande annulée ou refusée
	// (brand_status CANCELED / DENIED / DELETED) portant un motif ou un
	// commentaire ; absent du JSON sinon.
	Cancellation *OrderCancellation `json:"cancellation,omitempty"`
	// Courses : suites de la commande (order_courses), triées par numéro ;
	// absent pour une commande sans suite. Les lignes portent leur numéro
	// dans ProductEntry.Course.
	Courses []OrderCourse `json:"courses,omitempty"`
}

// ExpectedPayment : moyen de paiement annoncé par le client à la commande
// (orders.expected_mop / expected_tender_amount).
type ExpectedPayment struct {
	MOP string `json:"mop"`
	// TenderAmount : espèces, montant que le client compte donner (centimes) ;
	// nil si non précisé ou autre moyen.
	TenderAmount *int `json:"tender_amount"`
}

// OrderCourse : état d'une suite (order_courses). Horodatages en secondes Unix.
type OrderCourse struct {
	Course       int    `json:"course"`
	DelayMinutes *int   `json:"delay_minutes"` // nil = envoi manuel
	FireAt       *int64 `json:"fire_at"`       // envoi programmé, nil sinon
	FiredAt      *int64 `json:"fired_at"`      // nil = suite en attente
}

// OrderCancellation expose le motif d'annulation persisté sur orders
// (deletion_reason_id + deletion_comment). Label est le libellé FR du motif
// catalogué (labels, repli sur deletion_reasons.deletion_reason_desc) ; il est
// nul quand l'id stocké n'est pas un motif du catalogue (code plateforme
// tronqué, etc.) — ReasonID garde alors la valeur brute.
type OrderCancellation struct {
	ReasonID *string `json:"reason_id"`
	Label    *string `json:"label"`
	Comment  *string `json:"comment"`
}

// OrderUser Can be used as Responsible, OrderedBy, DeliveryMan, etc...
type OrderUser struct {
	UserID         string   `json:"user_id"`
	FirstName      *string  `json:"first_name"`
	LastName       *string  `json:"last_name"`
	ProfilePicture *string  `json:"profile_picture,omitempty"`
	Lat            *float64 `json:"lat,omitempty"`
	Lng            *float64 `json:"lng,omitempty"`
	PlanningColor  *string  `json:"planning_color,omitempty"`
	Status         *string  `json:"status,omitempty"`
}

type PendingOrdersResponse struct {
	Orders           []Order           `json:"orders"`
	DeliverySessions []DeliverySession `json:"delivery_sessions"`
	Timings          interface{}       `json:"timings,omitempty"`
}

type DeliverySessionsResponse struct {
	DeliverySessions []DeliverySession `json:"delivery_sessions"`
}

type DistributedProduct struct {
	OrderItemID string `json:"order_item_id"`
	Quantity    int    `json:"quantity"`
}

type SetDistributedProductsRequest struct {
	OrderID  string               `json:"order_id"`
	Products []DistributedProduct `json:"products"`
}

// BackToProductionRequest : unités déjà servies à refaire. Quantity est le
// nombre d'unités à renvoyer pour la ligne (0 = toutes les unités servies).
// Reason est optionnel, parmi RemakeReasons.
type BackToProductionRequest struct {
	Products []DistributedProduct `json:"products"`
	Reason   *string              `json:"reason,omitempty"`
}

// RemakeReasons : motifs acceptés pour un retour en production (colonne
// order_item_remakes.reason, contrainte CHECK côté base).
var RemakeReasons = map[string]bool{
	"PREPARATION_ERROR":  true,
	"DROPPED":            true,
	"CUSTOMER_COMPLAINT": true,
	"OTHER":              true,
}
