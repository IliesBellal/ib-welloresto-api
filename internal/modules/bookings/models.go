package bookings

import (
	"database/sql"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore"
)

type Booking struct {
	BookingID       string            `json:"booking_id"`
	BookingNumber   string            `json:"booking_number"`
	AccessLink      string            `json:"access_link"`
	Status          string            `json:"status"`
	SequenceNumber  int               `json:"sequence_number"`
	BookingDateFrom int64             `json:"booking_date_from"`
	BookingDateTo   int64             `json:"booking_date_to"`
	PartySize       int               `json:"party_size"`
	CreationDate    int64             `json:"creation_date"`
	CreatedBy       string            `json:"created_by"`
	Comment         *string           `json:"comment"`
	StartDate       string            `json:"start_date"`
	EndDate         string            `json:"end_date"`
	Locations       []BookingLocation `json:"locations"`
	Merchant        BookingMerchant   `json:"merchant"`
	Customer        models.Customer   `json:"customer"`
	// NeedsPlacement : confirmée sans table en mode « tables », à placer par
	// le personnel (docs/reservation-tables.md §6).
	NeedsPlacement bool `json:"needs_placement"`
	// SuggestedLocationIDs : placement proposé au personnel, seulement dans
	// GET /bookings/{booking_id} (§6.3).
	SuggestedLocationIDs []string `json:"suggested_location_ids,omitempty"`
	// ClosedLocationIDs : tables de la réservation fermées à la réservation
	// ce jour-là (placement du personnel gardé : alerte « Table fermée »).
	ClosedLocationIDs []string `json:"closed_location_ids,omitempty"`
}

type BookingAvailabilityResponse struct {
	Status     string                 `json:"status"`
	Merchant   *MerchantBookingParams `json:"merchant"`
	Locations  []Location             `json:"locations"`
	TimeRanges []TimeRange            `json:"time_ranges"`
	Slots      []BookingSlot          `json:"booking_slots"`
	Date       string                 `json:"requested_date"`
	DayOfWeek  int                    `json:"day_of_week"`
	// ClosedLocationIDs : tables fermées à la réservation ce jour-là.
	ClosedLocationIDs []string `json:"closed_location_ids,omitempty"`
}

type Location struct {
	OrderID      string         `json:"order_id"`
	LocationID   string         `json:"location_id"`
	LocationName string         `json:"location_name"`
	LocationDesc *string        `json:"location_desc"`
	Seats        int            `json:"seats"`
	Order        int            `json:"order"`
	FloorID      string         `json:"floor_id"`
	Shape        sql.NullString `json:"shape"`
	X            sql.NullString `json:"x"`
	Y            sql.NullString `json:"y"`
	W            sql.NullString `json:"w"`
	H            sql.NullString `json:"h"`
	Angle        sql.NullString `json:"angle"`
	OpenOrderID  sql.NullString `json:"open_order_id"`
	Available    string         `json:"available"`
}

type BookingLocation struct {
	BookingID    string `json:"booking_id"`
	LocationID   string `json:"location_id"`
	LocationName string `json:"location_name"`
	LocationDesc string `json:"location_desc"`
	// AssignedBy : "auto" (placement automatique) ou "staff".
	AssignedBy string `json:"assigned_by,omitempty"`
}

type BookingMerchant struct {
	BusinessName           string                 `json:"business_name"`
	Timezone               string                 `json:"timezone"`
	LogoURL                string                 `json:"logo_url"`
	DefaultBookingDuration int                    `json:"default_booking_duration"`
	Address                BookingMerchantAddress `json:"address"`
}

type BookingMerchantAddress struct {
	Address string `json:"address"`
}

type BookingCustomer struct {
	CustomerName       string `json:"customer_name"`
	CustomerID         string `json:"customer_id"`
	CustomerTel        string `json:"customer_tel"`
	CustomerEmail      string `json:"customer_email"`
	CustomerNbOrders   int    `json:"customer_nb_orders"`
	CustomerNbBookings int    `json:"customer_nb_bookings"`
}

type BookingObjectRequest struct {
	MerchantID      string          `json:"merchant_id"`
	BookingID       *string         `json:"booking_id"`
	BookingNumber   *string         `json:"booking_number"`
	BookingDateFrom *string         `json:"booking_date_from"`
	BookingDateTo   *string         `json:"booking_date_to"`
	CreatedBy       string          `json:"created_by"`
	Customer        models.Customer `json:"customer"`
	Booking         Booking         `json:"booking"`
}

type BookingListFilters struct {
	Statuses  []string
	DateFrom  *string
	DateTo    *string
	PartySize *int
	Search    *string
	Source    *string
	SortBy    string
	SortDir   string
	Page      int
	Limit     int
}

type BookingListItem struct {
	BookingID       string   `json:"booking_id"`
	BookingNumber   string   `json:"booking_number"`
	Status          string   `json:"status"`
	Source          string   `json:"source"`
	BookingDateFrom int64    `json:"booking_date_from"`
	PartySize       int      `json:"party_size"`
	CustomerName    string   `json:"customer_name"`
	CustomerTel     string   `json:"customer_tel"`
	AssignedTables  []string `json:"assigned_tables"`
	// GuaranteeStatus : statut de l'empreinte bancaire (bookingguarantee),
	// vide sans empreinte ou si la lecture a échoué (pastilles de la caisse,
	// docs/reservation-empreinte.md §18.3).
	GuaranteeStatus string `json:"guarantee_status,omitempty"`
	// NeedsPlacement : pastille « À placer » (docs/reservation-tables.md §9).
	NeedsPlacement bool `json:"needs_placement"`
}

type BookingListResponse struct {
	Metadata models.PaginationMetadata `json:"metadata"`
	Bookings []BookingListItem         `json:"bookings"`
}

type BookingSettings struct {
	Enabled                       bool                  `json:"enabled"`
	Code                          string                `json:"code"`
	AutoAcceptReserveBookings     bool                  `json:"auto_accept_reserve_bookings"`
	SlotIntervalMinutes           int                   `json:"slot_interval_minutes"`
	DefaultBookingDuration        int                   `json:"default_booking_duration"`
	ReserveMaximumPartySize       int                   `json:"reserve_maximum_party_size"`
	ReserveMinimumPartySize       int                   `json:"reserve_minimum_party_size"`
	LastBookingOffsetMinutes      int                   `json:"last_booking_offset_minutes"`
	MinBookingNoticeMinutes       int                   `json:"min_booking_notice_minutes"`
	MaxBookingHorizonDays         int                   `json:"max_booking_horizon_days"`
	OverbookingPercent            int                   `json:"overbooking_percent"`
	CancelableByCustomer          bool                  `json:"cancelable_by_customer"`
	CancelBookingLimitOffsetHours int                   `json:"cancel_booking_limit_offset_hours"`
	PendingExpirationHours        int                   `json:"pending_expiration_hours"`
	SMSEnabled                    bool                  `json:"sms_enabled"`
	EmailEnabled                  bool                  `json:"email_enabled"`
	WaitlistEnabled               bool                  `json:"waitlist_enabled"`
	WaitlistMaxSize               int                   `json:"waitlist_max_size"`
	WaitlistSlotExpiryMinutes     int                   `json:"waitlist_slot_expiry_minutes"`
	DurationRules                 []BookingDurationRule `json:"duration_rules"`
	CapacityWarning               bool                  `json:"capacity_warning"`
	PhysicalCapacity              int                   `json:"physical_capacity"`
	// Mode « tables » (docs/reservation-tables.md §8) : "covers" ou "tables",
	// et ce qui manque pour l'activer.
	TableMode          string                          `json:"table_mode"`
	TableModeReadiness *bookingcore.TableModeReadiness `json:"table_mode_readiness,omitempty"`
	// TableFillMode : type de remplissage du mode « tables » (best_fit,
	// avoid_joining, priority ; docs/reservation-tables-v2.md §3).
	TableFillMode string `json:"table_fill_mode"`
	// TableSeats : en mode « tables », la capacité vient des tables (places
	// des tables actives) ; booking_capacity des plages est ignoré.
	TableSeats int `json:"table_seats,omitempty"`
	// TableModeActivation : seulement dans la réponse du PUT qui active le
	// mode « tables ».
	TableModeActivation *TableModeActivation `json:"table_mode_activation,omitempty"`
}

// TableModeActivation : récapitulatif de la passe d'activation (§8).
type TableModeActivation struct {
	NeedsPlacement int `json:"needs_placement"`
}

type PutBookingSettingsRequest struct {
	Enabled                       bool   `json:"enabled"`
	Code                          string `json:"code"`
	AutoAcceptReserveBookings     bool   `json:"auto_accept_reserve_bookings"`
	SlotIntervalMinutes           int    `json:"slot_interval_minutes"`
	DefaultBookingDuration        int    `json:"default_booking_duration"`
	ReserveMaximumPartySize       int    `json:"reserve_maximum_party_size"`
	ReserveMinimumPartySize       int    `json:"reserve_minimum_party_size"`
	LastBookingOffsetMinutes      int    `json:"last_booking_offset_minutes"`
	MinBookingNoticeMinutes       int    `json:"min_booking_notice_minutes"`
	MaxBookingHorizonDays         int    `json:"max_booking_horizon_days"`
	OverbookingPercent            int    `json:"overbooking_percent"`
	CancelableByCustomer          bool   `json:"cancelable_by_customer"`
	CancelBookingLimitOffsetHours int    `json:"cancel_booking_limit_offset_hours"`
	PendingExpirationHours        int    `json:"pending_expiration_hours"`
	SMSEnabled                    bool   `json:"sms_enabled"`
	// EmailEnabled : absent = inchangé (les clients qui ne connaissent pas ce
	// champ ne doivent pas couper les emails en enregistrant autre chose).
	EmailEnabled              *bool `json:"email_enabled,omitempty"`
	WaitlistEnabled           bool  `json:"waitlist_enabled"`
	WaitlistMaxSize           int   `json:"waitlist_max_size"`
	WaitlistSlotExpiryMinutes int   `json:"waitlist_slot_expiry_minutes"`
	// TableMode : "covers" ou "tables" ; absent = inchangé.
	TableMode *string `json:"table_mode,omitempty"`
	// TableFillMode : best_fit, avoid_joining ou priority ; absent = inchangé.
	TableFillMode *string `json:"table_fill_mode,omitempty"`
}

type BookingDurationRule struct {
	RuleID          string `json:"rule_id"`
	MinPartySize    int    `json:"min_party_size"`
	MaxPartySize    int    `json:"max_party_size"`
	DurationMinutes int    `json:"duration_minutes"`
	Enabled         bool   `json:"enabled"`
}

type CreateDurationRuleRequest struct {
	MinPartySize    int `json:"min_party_size"`
	MaxPartySize    int `json:"max_party_size"`
	DurationMinutes int `json:"duration_minutes"`
}

type PatchDurationRuleRequest struct {
	MinPartySize    *int `json:"min_party_size"`
	MaxPartySize    *int `json:"max_party_size"`
	DurationMinutes *int `json:"duration_minutes"`
}

type BookingSettingsHoursResponse struct {
	Hours []models.POSHoursOfOperation `json:"hours"`
}

// PutBookingSettingsHoursRequest : réglages de réservation des plages
// d'ouverture existantes (hours_window.go). Une ligne sans id (plage à créer,
// envoyée par un ancien back-office) est ignorée : les plages se créent dans
// les horaires d'ouverture.
type PutBookingSettingsHoursRequest struct {
	Hours []BookingWindowPatch `json:"hours"`
}

type DenyBookingRequest struct {
	DeletionReasonID *string `json:"deletion_reason_id"`
}

// CancelBookingRequest — annulation staff d'une résa confirmed|seated (§
// distincte de deny, qui couvre uniquement les pending).
type CancelBookingRequest struct {
	DeletionReasonID *string `json:"deletion_reason_id"`
	// Late : annulation tardive, les frais restent prélevables sur
	// l'empreinte bancaire (docs/reservation-empreinte.md §7.5). Facultatif.
	Late *bool `json:"late,omitempty"`
}

// RescheduleBookingRequest — modification staff d'une résa pending|confirmed :
// date/heure (obligatoires), et en option couverts, note et client. Les deux
// bornes sont fournies par le client au format "2006-01-02 15:04:05". Un
// pointeur nil laisse le champ inchangé ; Comment accepte une chaîne vide
// pour effacer explicitement la note (distinct de nil = ne pas toucher).
type RescheduleBookingRequest struct {
	BookingDateFrom string                 `json:"booking_date_from"`
	BookingDateTo   string                 `json:"booking_date_to"`
	PartySize       *int                   `json:"party_size"`
	Comment         *string                `json:"comment"`
	Customer        *BookingCustomerUpdate `json:"customer"`
	// LocationIDs : tables choisies en même temps que le créneau (vide =
	// aucune) ; absent = inchangées.
	LocationIDs *[]string `json:"location_ids,omitempty"`
	// Force : l'établissement enregistre malgré un créneau complet ou hors des
	// heures de réservation (docs/reservation-backoffice.md, B2). Sans lui,
	// 409 slot_unavailable. N'existe pas dans le parcours en ligne.
	Force bool `json:"force,omitempty"`
}

// BookingCustomerUpdate porte les champs client modifiables lors de l'édition
// staff d'une résa. CustomerID identifie un client existant sélectionné via
// la recherche ; absent/vide, CustomerName+CustomerTel décrivent soit une
// mise à jour du client déjà lié à la résa (résolu par téléphone), soit un
// nouveau client (même logique de fallback qu'à la création, cf.
// bookingcore.CreateBooking).
type BookingCustomerUpdate struct {
	CustomerID    *string `json:"customer_id"`
	CustomerName  *string `json:"customer_name"`
	CustomerTel   *string `json:"customer_tel"`
	CustomerEmail *string `json:"customer_email"`
}

type AssignBookingLocationsRequest struct {
	Locations []BookingLocation `json:"locations"`
}

// ----------------------------------------------------
// Merchant params
// ----------------------------------------------------

type MerchantBookingParams struct {
	MerchantID                    string  `json:"merchant_id"`
	Timezone                      string  `json:"timezone"`
	LogoURL                       *string `json:"logo_url"`
	BusinessName                  string  `json:"business_name"`
	DefaultBookingDuration        int     `json:"default_booking_duration"`
	SlotIntervalMinutes           int     `json:"slot_interval_minutes"`
	ReserveMaximumPartySize       int     `json:"reserve_maximum_party_size"`
	ReserveMinimumPartySize       int     `json:"reserve_minimum_party_size"`
	FirstBookingOffsetMinutes     int     `json:"first_booking_offset_minutes"`
	LastBookingOffsetMinutes      int     `json:"last_booking_offset_minutes"`
	CancelableByCustomer          bool    `json:"cancelable_by_customer"`
	CancelBookingLimitOffsetHours int     `json:"cancel_booking_limit_offset_hours"`
	AutoAcceptReserveBookings     bool    `json:"auto_accept_reserve_bookings"`
	Enabled                       bool    `json:"enabled"`
	OverbookingPercent            int     `json:"overbooking_percent"`
	MaxBookingHorizonDays         int     `json:"max_booking_horizon_days"`
	PendingExpirationHours        int     `json:"pending_expiration_hours"`
}

// ----------------------------------------------------
// Hours of operation
// ----------------------------------------------------

type TimeRange struct {
	ID               string  `json:"id"`
	HourFrom         string  `json:"hour_from"`
	HourTo           string  `json:"hour_to"`
	BookingCapacity  int     `json:"booking_capacity"`
	FirstBookingTime *string `json:"first_booking_time,omitempty"`
	LastBookingTime  *string `json:"last_booking_time,omitempty"`
}

// ----------------------------------------------------
// Slots
// ----------------------------------------------------

type BookingSlot struct {
	HourOfOperationID string `json:"hour_of_operation_id"`
	DateFrom          string `json:"date_from"`
	DateTo            string `json:"date_to"`
	Available         bool   `json:"available"`
	Capacity          int    `json:"capacity"`
	RemainingCapacity int    `json:"remaining_capacity"`
}

// ----------------------------------------------------
// Existing bookings
// ----------------------------------------------------

type ExistingBooking struct {
	PartySize       int
	StartDate       string
	EndDate         *string
	DurationMinutes *int
	Status          string
}

// ----------------------------------------------------
// Conflit table × créneau
// ----------------------------------------------------

// BookingLocationConflict identifie une affectation existante en collision
// avec le créneau demandé (une ligne par couple booking/table en conflit).
type BookingLocationConflict struct {
	BookingID  string `json:"booking_id"`
	LocationID string `json:"location_id"`
}

// BookingContact porte les données de contact d'une réservation nécessaires
// à l'envoi d'un message de communication (annulation système à l'expiration
// pending, rappel avant service) sans recharger le Booking complet.
type BookingContact struct {
	BookingID     string
	MerchantID    string
	BookingNumber string
	PartySize     int
	StartDate     string // "2006-01-02 15:04:05" UTC
	MerchantName  string
	MerchantSlug  string
	Timezone      string
	SMSEnabled    bool
	CustomerName  string
	CustomerEmail string
	CustomerPhone string
}

// TableConflictError porte les affectations en collision jusqu'au handler,
// qui les renvoie dans le corps du 409 table_conflict.
type TableConflictError struct {
	Conflicts []BookingLocationConflict
}

func (e *TableConflictError) Error() string { return "table_conflict" }

// Is rattache l'erreur au sentinel models.ErrTableConflict (mapping 409 de
// SendErrorJSON) pour les appelants qui ne la traitent pas spécifiquement.
func (e *TableConflictError) Is(target error) bool { return target == models.ErrTableConflict }
