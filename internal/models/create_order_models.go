package models

import (
	"encoding/json"
	"math"
)

// Requête principale envoyée par le POS
type RequestObject struct {
	MerchantID         string       `json:"merchant_id"`
	DeviceID           *string      `json:"device_id"`
	MerchantLat        *float64     `json:"merchant_lat"`
	MerchantLng        *float64     `json:"merchant_lng"`
	UpsellSuggestionID *string      `json:"upsell_suggestion_id,omitempty"`
	Order              OrderRequest `json:"order"`
}

type OrderRequest struct {
	OrderID                     *string               `json:"order_id,omitempty"`
	PublicID                    *string               `json:"-"` // orders.public_id : généré par insertOrderBase, jamais lu depuis la requête
	Brand                       string                `json:"brand,omitempty"`
	BrandOrderID                *string               `json:"brand_order_id,omitempty"`
	BrandOrderNum               *string               `json:"brand_order_num,omitempty"`
	// BrandStoreID : compte d'origine de la commande pour un marchand
	// multi-comptes (migration 111) - store_id côté Uber Eats, location_id
	// côté Deliveroo. Un seul champ car Brand désambiguïse déjà lequel des
	// deux ça représente. Renseigné par les webhooks providers ; nil pour
	// toute commande WELLO_RESTO/SCANNORDER.
	BrandStoreID                *string               `json:"brand_store_id,omitempty"`
	ParentOrderID               *string               `json:"parent_order_id,omitempty"`
	OrderNum                    *string               `json:"order_num,omitempty"`
	CashRegisterId              *string               `json:"cash_register_id,omitempty"`
	FulfillmentType             *string               `json:"fulfillment_type,omitempty"`
	TTC                         int                   `json:"TTC"`
	TVA                         int                   `json:"TVA"`
	HT                          int                   `json:"HT"`
	Products                    []OrderProductPayload `json:"products"`
	Customer                    *CustomerRequest      `json:"customer"`
	OrderType                   string                `json:"order_type"`
	PlacesSettings              int                   `json:"places_settings"`
	CreatedBy                   *string               `json:"created_by"`
	Responsible                 *string               `json:"responsible,omitempty"`
	Comment                     *string               `json:"comment"`
	Payments                    []PaymentPayload      `json:"payments"`
	// ExpectedPayment : paiement annoncé à la livraison / au retrait, sans
	// paiement enregistré (orders.expected_mop, migration 219). nil = champ
	// absent : l'annonce déjà enregistrée est gardée (borne, Scan&Order,
	// plateformes, caisse d'une version antérieure) ; MOP "" = effacer.
	ExpectedPayment             *ExpectedPaymentPayload `json:"expected_payment,omitempty"`
	Locations                   []OrderLocation       `json:"locations,omitempty"`
	DeliveryFees                int                   `json:"delivery_fees"`
	// IgnoredFees : champ « fees » envoyé par un client, jamais enregistré —
	// seuls le serveur et le calcul du prix créent des lignes de frais
	// (docs/lignes-de-frais.md §7.2). Lu pour le signaler dans les logs.
	IgnoredFees                 json.RawMessage       `json:"fees,omitempty"`
	EstimatedReady              string                `json:"estimated_ready"`
	DeliveryTravelSeconds       *int                  `json:"delivery_travel_seconds,omitempty"`
	IsScheduled                 bool                  `json:"is_scheduled"`
	// ProductionReadyOverride : heure cuisine choisie à la main (ISO 8601),
	// plus tôt que l'heure calculée, sans toucher à l'heure de livraison
	// (docs/order-lifecycle.md, « Heure cuisine manuelle »). nil = champ
	// absent : l'heure manuelle déjà enregistrée est gardée ; "" = retour au
	// calcul automatique.
	ProductionReadyOverride     *string               `json:"production_ready_override,omitempty"`
	UseCustomerTemporaryAddress bool                  `json:"use_customer_temporary_address"`
	MerchantApproval            string                `json:"merchant_approval"`
	BrandStatus                 string                `json:"brand_status"`
	DelayID                     *string               `json:"delay_id,omitempty"`
	PagerNumber                 *string               `json:"pager_number"`
	OnlinePayment               bool                  `json:"online_payment"`
	IsSNO                       bool                  `json:"is_sno"`
	IsPaid                      bool                  `json:"is_paid"`
	BookingID                   *string               `json:"booking_id,omitempty"`
	Currency                    *string               `json:"currency"`
	UsedRewards                 []*UsedReward         `json:"used_rewards,omitempty"`

	// Courses : réglages des suites (voir OrderCoursePayload). nil = champ
	// absent du JSON (caisse qui ne connaît pas les suites) : les suites
	// existantes et orderitems.course ne sont alors jamais touchés. Une liste
	// vide = la caisse gère les suites et la commande n'en a pas.
	Courses *[]OrderCoursePayload `json:"courses,omitempty"`

	// Code promo panier (discount_scope = ORDER_TOTAL), affecté par applyCartDiscount.
	CartDiscountID     *string `json:"cart_discount_id,omitempty"`
	CartDiscountCode   string  `json:"cart_discount_code,omitempty"`
	CartDiscountAmount int     `json:"cart_discount_amount"` // en centimes, toujours >= 0
}

// UnmarshalJSON accepte un delivery_travel_seconds décimal (les durées OSRM
// côté scannorder arrivent en float, ex. 494.1) et l'arrondit à la seconde,
// la colonne orders.delivery_travel_seconds étant un integer.
func (o *OrderRequest) UnmarshalJSON(data []byte) error {
	type alias OrderRequest
	aux := struct {
		*alias
		DeliveryTravelSeconds *float64 `json:"delivery_travel_seconds,omitempty"`
	}{alias: (*alias)(o)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if aux.DeliveryTravelSeconds != nil {
		v := int(math.Round(*aux.DeliveryTravelSeconds))
		o.DeliveryTravelSeconds = &v
	}
	return nil
}

type CustomerRequest struct {
	CustomerID       *string    `json:"customer_id"`
	BrandCustomerID  *string    `json:"brand_customer_id"`
	CustomerBrand    string     `json:"customer_brand"`
	MerchantID       *string    `json:"merchant_id"`
	Name             *string    `json:"customer_name"`
	Tel              *string    `json:"customer_tel"`
	FirstName        *string    `json:"customer_first_name"`
	LastName         *string    `json:"customer_last_name"`
	Address          *string    `json:"customer_address"`
	Lat              *float64   `json:"customer_lat"`
	Lng              *float64   `json:"customer_lng"`
	DoorNumber       *string    `json:"customer_door_number"`
	FloorNumber      *string    `json:"customer_floor_number"`
	Additional       *string    `json:"customer_additional_address"`
	BusinessName     *string    `json:"customer_business_name"`
	Birthdate        *string    `json:"customer_birthdate"`
	AvailableRewards []DBReward `json:"available_rewards"`
	// ExcludedRewardIDs : récompenses que le client garde pour plus tard (bouton
	// « Garder pour plus tard » en caisse et sur ScanNOrder) : le calcul du prix
	// ne les applique pas, elles restent disponibles.
	ExcludedRewardIDs []string `json:"excluded_reward_ids,omitempty"`

	TemporaryPhone     *string `json:"temporary_phone"`
	TemporaryPhoneCode *string `json:"temporary_phone_code"`
	GooglePlaceID      *string `json:"google_place_id"`
	// MarketingConsent : choix du client, envoyé seulement quand il (ou le
	// caissier) a touché à la case : true = accepte les offres, false =
	// refuse. Absent = fiche inchangée. Prime sur AdvertisingConsent.
	MarketingConsent *bool `json:"marketing_consent,omitempty"`
	// AdvertisingConsent : ancien champ, toujours envoyé par les caisses et
	// bornes déjà installées (false par défaut). true = opt-in, false =
	// ignoré (fiche inchangée). À retirer quand toutes les applications
	// envoient marketing_consent.
	AdvertisingConsent *bool `json:"advertising_consent"`
	// KnownMarketingConsent : consentement actuel de la fiche reconnue (lu
	// par le serveur, renvoyé au pricing ScanNOrder), jamais lu de la requête.
	KnownMarketingConsent *bool `json:"-"`
}

type OrderProductPayload struct {
	ProductID       string                   `json:"product_id"`
	Quantity        int                      `json:"quantity"`
	Price           int                      `json:"price"`
	Description     *string                  `json:"description,omitempty"`
	DiscountID      *string                  `json:"discount_id"`
	DiscountName    *string                  `json:"discount_name"`
	// RewardID : récompense de fidélité portée par la ligne
	// (customer_rewards.reward_id), distincte de DiscountID qui ne désigne
	// qu'une remise. Produit offert : une seule ligne, sans remise.
	// Réduction en montant ou en % : toutes les lignes qui en reçoivent une
	// part, une promotion éventuelle restant dans DiscountID.
	RewardID *string `json:"reward_id,omitempty"`
	// RewardDiscount : part d'une réduction de fidélité en montant ou en %
	// retirée du prix unitaire de la ligne (centimes, déjà déduite de
	// DiscountedPrice). Sert à ne pas la compter dans la promotion de la
	// ligne (discount_redemptions). orderitems.reward_discount.
	RewardDiscount *int `json:"reward_discount,omitempty"`
	DelayID         *string                  `json:"delay_id"`
	ProductName     string                   `json:"product_name"`
	TvaRate         float64                  `json:"tva_rate"`
	DiscountedPrice *int                     `json:"discounted_price"`
	OrderedDate     string                   `json:"ordered_date"`
	Extra           []*OrderExtraPayload     `json:"extra"`
	Without         []*OrderWithoutPayload   `json:"without"`
	Config          *ProductConfiguration    `json:"configuration"`
	Comment         *OrderItemCommentPayload `json:"comment"`
	OrderItemID     *string                  `json:"order_item_id"`
	IsUpsell        bool                     `json:"is_upsell"`
	// Course : numéro de suite de la ligne (orderitems.course), nil = hors
	// suite. Ignoré hors commande sur place (IN) et quand OrderRequest.Courses
	// est absent (caisse qui ne connaît pas les suites).
	Course *int `json:"course,omitempty"`
}

// OrderCoursePayload : réglage d'une suite envoyé avec la commande.
// DelayMinutes nil = envoi manuel ; FireNow = envoyer cette suite (et les
// précédentes encore en attente) dès l'enregistrement. Une suite déjà
// envoyée ignore ce réglage.
type OrderCoursePayload struct {
	Course       int  `json:"course"`
	DelayMinutes *int `json:"delay_minutes"`
	FireNow      bool `json:"fire_now,omitempty"`
}

type OrderExtraPayload struct {
	ComponentID string `json:"component_id"`
	Price       int    `json:"price"`
}

type OrderWithoutPayload struct {
	ComponentID string `json:"component_id"`
}

type OrderConfigPayload struct {
	Attributes []ConfigAttribute `json:"attributes"`
}

type ConfigAttribute struct {
	ID      string                  `json:"id"`
	Options []ConfigAttributeOption `json:"options"`
}

type ConfigAttributeOption struct {
	ID       string `json:"id"`
	Quantity int    `json:"quantity"`
}

type OrderItemCommentPayload struct {
	UserID  string `json:"user_id"`
	Content string `json:"content"`
}

type OrderLocation struct {
	LocationID string `json:"location_id"`
}

type PaymentPayload struct {
	Amount int    `json:"amount"`
	MOP    string `json:"mop"`
}

// ExpectedPaymentPayload : le moyen de paiement que le client a annoncé
// (HandCollectedMOPs : ES, CB, TR…). C'est une information de la commande,
// pas un paiement : rien n'est encaissé ni signé tant que le paiement réel
// n'est pas saisi. MOP vide = effacer l'annonce.
type ExpectedPaymentPayload struct {
	MOP string `json:"mop"`
	// TenderAmount : espèces seulement, montant que le client compte donner
	// (centimes), pour la monnaie à rendre. Ignoré pour un autre moyen.
	TenderAmount *int `json:"tender_amount,omitempty"`
}

type CreateOrderResult struct {
	Message         string             `json:"message,omitempty"`
	Status          string             `json:"status"`
	OrderID         string             `json:"order_id,omitempty"`
	PublicID        string             `json:"public_id,omitempty"` // id à mettre dans tout lien client (suivi ScanNOrder)
	OrderNum        *string            `json:"order_num,omitempty"`
	Action          string             `json:"action,omitempty"`
	CheckoutSession *WRCheckoutSession `json:"checkout_session,omitempty"`
	// UnavailableProducts : produits en rupture d'une commande de plateforme
	// (Uber Eats, Deliveroo). La commande est créée quand même — le client l'a
	// payée — mais ne doit pas être acceptée automatiquement.
	UnavailableProducts []string `json:"unavailable_products,omitempty"`
	// Appended : commande à table ajoutée à la note déjà ouverte de la table
	// (docs/commande-a-table.md).
	Appended bool `json:"appended,omitempty"`
}

type WRCheckoutSession struct {
	Status      string `json:"status"`
	RedirectURL string `json:"redirect_url"`
	URL         string `json:"url"`
}

type UsedItem struct {
	OrderItemID string `json:"order_item_id"`
	Quantity    int    `json:"quantity"`
}

type CurrentServiceResponse struct {
	Service      *PerformedService `json:"service"`
	CashRegister *CashRegisterInfo `json:"cash_register"`
	CashDesks    []CashDeskInfo    `json:"cash_desks"`
	OnBehalfOf   *string           `json:"on_behalf_of"`
}

type PerformedService struct {
	ServiceID string  `json:"service_id"`
	StartDate *string `json:"start_date"`
	EndDate   *string `json:"end_date"`
}

type CashRegisterInfo struct {
	DeviceID       string           `json:"device_id"`
	CashRegisterID string           `json:"cash_register_id"`
	CashDesk       CashRegisterDesk `json:"cash_desk"`
}

type CashRegisterDesk struct {
	CashDeskName string `json:"cash_desk_name"`
	CashDeskID   string `json:"cash_desk_id"`
}

type OpenedByInfo struct {
	FirstName *string `json:"first_name"`
	LastName  *string `json:"last_name"`
	UserID    *string `json:"user_id"`
}

type MultipleProductsRequest struct {
	Products []UpdateProductStatusPayload `json:"products"`
}

type UpdateProductStatusPayload struct {
	OrderID          string `json:"order_id"`
	OrderItemID      string `json:"order_item_id"`
	ProductionStatus string `json:"production_status"`
}
