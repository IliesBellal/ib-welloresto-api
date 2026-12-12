package models

import (
	"database/sql"
)

const (
	DeliverooWebhookUserID   = "WEBHOOK_DELIVEROO"
	UberEatsWebhookUserID    = "WEBHOOK_UBER_EATS"
	WelloRestoWebhookUserID  = "WELLO_RESTO"
	StripeWebhookUserID      = "WEBHOOK_STRIPE"
	ScanNOrderCashRegisterID = "SCANNORDER"
	// KioskCashRegisterID est la sentinelle de orders.cash_register_id pour une
	// commande de borne : posée à la création, jamais remplacée par un registre.
	KioskCashRegisterID = "KIOSK"
	// ReservationCashRegisterID est la sentinelle de orders.cash_register_id
	// (et de payments.cash_register_id) d'une commande de frais de
	// réservation : prélèvement d'une empreinte bancaire, sans caisse
	// (docs/reservation-empreinte.md §8). Aussi son created_by et son canal.
	ReservationCashRegisterID = "RESERVATION"

	StripeMOP      = "STRIPE"
	TicketRestoMOP = "TR"
	CardMOP        = "CB"
	KioskMOP       = "KIOSK"
	// BookingFeeMOP : paiement des frais d'une réservation (non-présentation,
	// annulation tardive) prélevés en ligne sur l'empreinte bancaire
	// (docs/reservation-empreinte.md §8). Payé par Stripe comme STRIPE
	// (ScanNOrder) mais sur sa propre ligne du Z, libellée « Frais de
	// réservation » (labels), comme KIOSK pour la borne. 10 caractères au plus
	// (cash_registers_items.mop).
	BookingFeeMOP = "BOOKING"
)

// Top-level response

type UserLoginRow struct {
	// user
	UserID               string
	Password             string
	Name                 string
	FirstName            string
	LastName             string
	Email                string
	Tel                  string
	Enabled              bool
	ProfilePicture       sql.NullString
	ReceptionDeviceToken sql.NullString
	WaiterDeviceToken    sql.NullString
	DeliveryDeviceToken  sql.NullString

	// rights
	RightsToken             string
	AccessReception         bool
	PrintMerchantCashReport bool
	OpenCashDrawer          bool
	MerchantID              string

	// merchant
	MerchantName    string
	MerchantTel     string
	MerchantLat     float64
	MerchantLng     float64
	TimeZone        string
	MerchantAddress string
	MerchantLogo    sql.NullString
	WebSite         sql.NullString

	// merchant parameters
	DeliveryFees               int
	DeliveryFeesLimit          int
	DeliveryDistanceLimit      int
	ManageOnSite               bool
	ManageTakeAway             bool
	ManageDelivery             bool
	KitchenShowOnlyPaid        bool
	ServiceRequiredForOrdering bool
	WarningNewOrderNotPaid     bool
	DisableSafetyStock         bool
	Currency                   string
	IsOpen                     bool

	// subscription / package
	ScanNOrderReady   bool
	StockManagement   int
	HrManagement      bool
	PlanningEnabled   bool
	HACCPEnabled      bool
	StockEnabled      bool
	ScanNOrderEnabled bool
	BookingsEnabled   bool
	// KiosksEnabled : flag d'abonnement ET quota facturé subscriptions.max_kiosks
	// > 0 (0 = module non inclus) — le flag seul vaut TRUE par défaut.
	KiosksEnabled bool

	// SNO
	SNOActivated bool

	// integrations: Uber Eats
	UEStoreID       sql.NullString
	UEPrepTime      sql.NullString
	UEDelayUntil    sql.NullTime
	UEDelayDuration sql.NullInt64
	UEClosedUntil   sql.NullTime

	// Uber Direct
	UDCustomerID sql.NullString

	// Deliveroo
	DrooLocationID sql.NullString
}
