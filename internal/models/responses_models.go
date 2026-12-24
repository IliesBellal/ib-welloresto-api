package models

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"welloresto-api/internal/logger"
)

type PendingOrdersData struct {
	Orders []Order `json:"orders"`
}

type PaginationMetadata struct {
	TotalItems  int `json:"total_items"`
	TotalPages  int `json:"total_pages"`
	CurrentPage int `json:"current_page"`
	Limit       int `json:"limit"`
}

type OrderHistoryMetadata struct {
	PaginationMetadata
	TotalRevenue int64   `json:"total_revenue"`
	AvgBasket    float64 `json:"avg_basket"`
	// Summary agrege TOUTE la periode filtree, independamment de la pagination :
	// il permet au POS d'afficher le resume de la journee sans avoir charge les
	// pages suivantes. Attention, son perimetre n'est PAS celui de la pagination
	// (voir OrderHistorySummary.OrdersCount).
	Summary OrderHistorySummary `json:"summary"`
}

// OrderHistorySummary porte les agregats de la periode. Les moyennes (panier
// moyen, couvert moyen) ne sont volontairement pas calculees ici : seules les
// sommes brutes sont exposees, le client derive les moyennes lui-meme.
type OrderHistorySummary struct {
	// OrdersCount ne compte que les commandes retenues par le resume
	// (hors CANCELED/DELETED, hors price <= 0). Il differe donc de
	// PaginationMetadata.TotalItems, qui couvre tout ce qu'affiche la liste.
	OrdersCount  int   `json:"orders_count"`
	CoversCount  int64 `json:"covers_count"`
	TotalRevenue int64 `json:"total_revenue"`
	// RefundsTotal est negatif (les remboursements sont stockes comme des
	// paiements a montant negatif) et vaut 0 en l'absence de remboursement.
	// C'est lui qui explique l'ecart entre TotalRevenue (somme des TTC, qui
	// ignore les remboursements) et la somme des ByPayment (nette).
	RefundsTotal int64               `json:"refunds_total"`
	ByChannel    []ChannelSummaryRow `json:"by_channel"`
	ByPayment    []PaymentSummaryRow `json:"by_payment"`
}

// ChannelSummaryRow : un couple (marque, type de commande). OrderTypeLabel est
// resolu via la table labels ; il retombe sur le code brut si aucun libelle
// n'existe, de sorte qu'une ligne ne soit jamais affichee vide.
type ChannelSummaryRow struct {
	Brand          string `json:"brand"`
	OrderType      string `json:"order_type"`
	OrderTypeLabel string `json:"order_type_label"`
	Total          int64  `json:"total"`
	OrdersCount    int    `json:"orders_count"`
}

// PaymentSummaryRow : un moyen de paiement. Total est NET des remboursements.
// Les commandes marketplace ont de vraies lignes de paiement (mop UBER_EATS /
// DELIVEROO), elles sont donc couvertes ici sans traitement particulier.
// PaymentsCount compte les lignes d'encaissement, remboursements exclus : une
// commande reglee en CB + especes compte une fois dans chacun des deux mop.
type PaymentSummaryRow struct {
	MOP           string `json:"mop"`
	Label         string `json:"label"`
	Total         int64  `json:"total"`
	PaymentsCount int    `json:"payments_count"`
}

type OrderHistoryData struct {
	Metadata OrderHistoryMetadata `json:"metadata"`
	Orders   []Order              `json:"orders"`
}

type CustomerListData struct {
	Metadata  PaginationMetadata     `json:"metadata"`
	Customers []CustomerSearchResult `json:"customers"`
}

type OpenCashRegisterData struct {
	Status string `json:"status"`
}

type HandlerDefaultResponse struct {
	ID   string      `json:"id"`
	Data interface{} `json:"data"`
}

type HandlerDefaultResponseModelSet struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
	Data1   string `json:"data1,omitempty"`
}

// SendJSON envoie une réponse JSON standardisée avec la structure HandlerDefaultResponse
// Params:
//   - w: http.ResponseWriter
//   - statusCode: Code HTTP (ex: http.StatusOK, http.StatusUnauthorized)
//   - module: nom du module (ex: "auth")
//   - fnName: nom de la fonction handler (ex: "login")
//   - data: données à retourner (peut être nil)
func SendJSON(w http.ResponseWriter, statusCode int, module string, fnName string, data interface{}) {
	result := HandlerDefaultResponse{
		ID:   module + "." + fnName,
		Data: data,
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode) // Très important : doit être appelé APRÈS le header mais AVANT l'encode

	if err := json.NewEncoder(w).Encode(result); err != nil {
		// Erreur lors de l'encoding JSON - logger pour debug
		// Note: On ne peut pas changer le statut car WriteHeader est déjà appelé
		// mais on peut au moins logger l'erreur
		println("[JSON_ENCODE_ERROR] " + module + "." + fnName + ": " + err.Error())
	}
}

// Sentinel errors pour une gestion d'erreurs standardisée entre Services et Handlers
var (
	// ErrUnauthorized indique que l'utilisateur n'est pas authentifié (401)
	ErrUnauthorized = errors.New("unauthorized")

	// ErrForbidden indique que l'utilisateur n'a pas les permissions nécessaires (403)
	ErrForbidden = errors.New("forbidden")

	// ErrNotFound indique que la ressource demandée n'existe pas (404)
	ErrNotFound = errors.New("not found")

	// ErrInvalidInput indique que les données fournies sont invalides (400)
	ErrInvalidInput = errors.New("invalid input")

	ErrInvalidData = errors.New("invalid_data")

	// ErrValidationError indique une erreur de validation métier/payload HACCP (400)
	ErrValidationError = errors.New("validation_error")

	ErrInvalidRequestBody = errors.New("invalid_request_body")

	ErrMissingResourceID = errors.New("missing_resource_id")

	ErrInvalidPage = errors.New("invalid_page")

	ErrInvalidPageSize = errors.New("invalid_page_size")

	ErrInvalidHACCPDate = errors.New("invalid_haccp_date")

	ErrInvalidActivityType = errors.New("invalid_activity_type")

	ErrInvalidActivityStatus = errors.New("invalid_activity_status")

	ErrTemperatureZoneNameRequired = errors.New("temperature_zone_name_required")

	ErrTemperatureZoneInvalidRange = errors.New("temperature_zone_invalid_range")

	ErrInvalidConservation = errors.New("invalid_conservation")

	ErrTemperatureReadingsRequired = errors.New("temperature_readings_required")

	ErrTemperatureZoneReferenceInvalid = errors.New("temperature_zone_reference_invalid")

	ErrTemperatureCorrectiveActionRequired = errors.New("temperature_corrective_action_required")

	ErrCorrectiveActionRequired = errors.New("corrective_action_required")

	ErrInvalidCorrectiveAction = errors.New("invalid_corrective_action")

	ErrDuplicateCorrectiveAction = errors.New("duplicate_corrective_action")

	// ErrDuplicateTemperatureZone : une session contient plusieurs relevés pour
	// le même équipement (400). Les versions de l'app antérieures au correctif
	// du 2026-11-29 rattachaient tous les relevés au premier équipement.
	ErrDuplicateTemperatureZone = errors.New("duplicate_temperature_zone")

	ErrCorrectiveActionNoteRequired = errors.New("corrective_action_note_required")

	// ErrCleaningPhotoRequired indique qu'une photo est requise par la configuration HACCP (422)
	ErrCleaningPhotoRequired = errors.New("cleaning_photo_required")

	ErrCleaningZoneNameRequired = errors.New("cleaning_zone_name_required")

	ErrCleaningSurfaceZoneRequired = errors.New("cleaning_surface_zone_required")

	ErrCleaningSurfaceNameRequired = errors.New("cleaning_surface_name_required")

	ErrCleaningSurfaceInvalidFrequencyUnit = errors.New("cleaning_surface_invalid_frequency_unit")

	ErrCleaningSurfaceInvalidFrequencyCount = errors.New("cleaning_surface_invalid_frequency_count")

	ErrCleaningExecutionsRequired = errors.New("cleaning_executions_required")

	ErrCleaningSurfaceReferenceInvalid = errors.New("cleaning_surface_reference_invalid")

	ErrDuplicateCleaningSurfaceExecution = errors.New("duplicate_cleaning_surface_execution")

	ErrCleaningSurfaceInactive = errors.New("cleaning_surface_inactive")

	// ErrTemperatureFailurePhotoRequired indique qu'une photo est requise pour un relevé de température en écart (422)
	ErrTemperatureFailurePhotoRequired = errors.New("temperature_failure_photo_required")

	ErrGoodsReceiptSupplierRequired = errors.New("goods_receipt_supplier_required")

	ErrGoodsReceiptProductTypeRequired = errors.New("goods_receipt_product_type_required")

	ErrGoodsReceiptBatchNumberRequired = errors.New("goods_receipt_batch_number_required")

	ErrReceptionControlSampleRequired = errors.New("reception_control_sample_required")

	ErrReceptionNonConformitiesRequired = errors.New("reception_non_conformities_required")

	ErrReceptionInvoiceRequired = errors.New("reception_invoice_required")

	ErrUploadFileTooLargeOrInvalid = errors.New("upload_file_too_large_or_invalid")

	ErrUploadFileMissing = errors.New("upload_file_missing")

	ErrInvalidImageType = errors.New("invalid_image_type")

	// ErrTraceabilityPhotosRequired indique qu'aucune photo n'a été fournie pour
	// une soumission de traçabilité HACCP (400)
	ErrTraceabilityPhotosRequired = errors.New("traceability_photos_required")

	// ErrTraceabilityTooManyPhotos indique que plus de 10 photos ont été
	// fournies pour une soumission de traçabilité HACCP (400)
	ErrTraceabilityTooManyPhotos = errors.New("traceability_too_many_photos")

	// ErrInvalidInput indique que les données fournies sont invalides (400)
	ErrInvalidInputPasswordTooShort = errors.New("le mot de passe doit faire au minimum 8 charactères")

	// Erreurs spécifiques métier
	ErrDeliverySessionAlreadyActive = errors.New("delivery_session_already_active")

	// ErrNoActiveDeliverySession indique que l'utilisateur n'a aucune session de livraison active (404)
	ErrNoActiveDeliverySession = errors.New("no_active_delivery_session")

	// ErrDeliveryStopNotFound indique que l'order_id ciblé n'est pas un arrêt de la session (404)
	ErrDeliveryStopNotFound = errors.New("stop_not_found")

	// ErrDeliveryStopTerminal indique que l'arrêt ciblé est déjà dans un état terminal (409)
	ErrDeliveryStopTerminal = errors.New("stop_terminal")

	// ErrDeliveryStopNotCurrent indique que l'order_id ciblé n'est pas l'arrêt courant de la session (409)
	ErrDeliveryStopNotCurrent = errors.New("not_current_stop")

	// ErrDeliveryStopNotEnRoute indique que l'arrêt courant n'est pas (ou plus) en_route (409)
	ErrDeliveryStopNotEnRoute = errors.New("stop_not_en_route")

	// ErrDeliveryStopNotDeliverable indique que l'arrêt courant n'est ni en_route ni arrived (409)
	ErrDeliveryStopNotDeliverable = errors.New("stop_not_deliverable")

	// ErrOrderNotFullyPaid indique que la commande n'est pas encore intégralement payée (409)
	ErrOrderNotFullyPaid = errors.New("order_not_fully_paid")

	// ErrFailReasonRequired indique que le champ "reason" est manquant ou trop long (400)
	ErrFailReasonRequired = errors.New("reason_required")

	// ErrSessionHasPendingStops indique que la session a encore des arrêts non terminaux (409)
	ErrSessionHasPendingStops = errors.New("session_has_pending_stops")

	ErrInvalidToken = errors.New("invalid_token")

	ErrCannotDisableExternalPayments = errors.New("cannot disable external platforms payments")

	// Erreurs d'authentification
	ErrUserNotFound = errors.New("user_not_found")

	ErrAccountDisabled = errors.New("account_disabled")

	// ErrNoActiveMerchant : identifiants valides, mais plus aucun lien
	// users_rights actif (tous déliés depuis le back office). Renvoyé
	// uniquement après vérification du mot de passe, pour ne pas révéler
	// l'existence d'un compte.
	ErrNoActiveMerchant = errors.New("no_active_merchant")

	ErrTooLateToDeleteOrder = errors.New("too_late_to_delete_order")

	ErrOrderAlreadyAccepted = errors.New("order_already_accepted")

	ErrUserNotAllowed = errors.New("user_not_allowed")

	ErrCartEmpty = errors.New("cart_is_empty")

	// ErrRewardUnavailable : une ligne de la commande porte une récompense de
	// fidélité qui vient d'être utilisée par une autre commande (deux
	// commandes en même temps). Le client recalcule la commande et affiche le
	// nouveau total (docs/fidelite-parcours-et-cadeaux.md §4).
	ErrRewardUnavailable = errors.New("reward_unavailable")

	ErrInternalServerError = errors.New("internal_server_error")

	ErrNoCashRegisterOpen = errors.New("no_cash_register_open")

	// ErrLinkedDeviceRegisterClosed indique que le device est lié à un autre device dont le registre n'est pas ouvert
	ErrLinkedDeviceRegisterClosed = errors.New("linked_device_register_closed")

	// ErrCircularDeviceLink indique une tentative de liaison circulaire entre deux devices
	ErrCircularDeviceLink = errors.New("circular_device_link")

	ErrRefoundMustBeGreaterThanZero = errors.New("refund_amount_must_be_greater_than_zero")

	ErrReceiptNotFound = errors.New("receipt_not_found")

	ErrDeviceIDMissing = errors.New("device_id_missing")

	ErrMOPMissing = errors.New("mop_missing")

	ErrRefoundMustBeLowerThanOriginalReceipt = errors.New("refund_amount_must_be_lower_than_original_receipt")

	ErrOrdersStillOpened = errors.New("orders_still_opened")

	ErrCashRegisterStillOpen = errors.New("cash_register_still_open")

	ErrOrderClosed = errors.New("order_closed")

	// Suites : la suite demandée est déjà partie en cuisine (envoi ou
	// annulation d'envoi impossible).
	ErrCourseAlreadyFired = errors.New("course_already_fired")

	// Annulation de paiement refusée (conformité caisse, lot C, R4) : la
	// commande est close, ou le paiement (ou l'un des paiements d'une commande
	// qu'on annule) a été encaissé sur un registre déjà fermé. Seul le
	// remboursement (avoir) reste possible.
	ErrPaymentOrderClosed         = errors.New("payment_order_closed")
	ErrPaymentRegisterClosed      = errors.New("payment_register_closed")
	ErrOrderPaymentRegisterClosed = errors.New("order_payment_register_closed")

	// Paiement par QR code depuis la caisse (docs/pos-qr-payment.md) : pas de
	// compte Stripe actif, montant hors bornes (0,50 € minimum Stripe, au plus
	// le reste à payer). Commande close et caisse fermée : ErrOrderClosed et
	// ErrNoCashRegisterOpen.
	ErrQRPaymentUnavailable   = errors.New("qr_payment_unavailable")
	ErrQRPaymentInvalidAmount = errors.New("qr_payment_invalid_amount")

	// Réouverture refusée (conformité caisse, lot C, R1) : la journée de la
	// commande est clôturée (clôture journalière écrite), ou l'un de ses
	// paiements a été encaissé sur un registre déjà fermé.
	ErrReopenOrderSealed           = errors.New("reopen_order_sealed")
	ErrReopenPaymentRegisterClosed = errors.New("reopen_payment_register_closed")
	// Commande de frais d'une réservation (canal RESERVATION, prélèvement
	// d'une empreinte) : jamais rouverte, le prix ne compte pas ses frais et
	// une modification la ramènerait à 0 (docs/lignes-de-frais.md §9, Q4).
	ErrReopenBookingFeeOrder = errors.New("reopen_booking_fee_order")

	// Archives fiscales (conformité caisse lot D).
	ErrFiscalPeriodInvalid   = errors.New("fiscal_period_invalid")
	ErrFiscalPeriodNotClosed = errors.New("fiscal_period_not_closed")
	ErrFiscalArchiveBusy     = errors.New("fiscal_archive_busy")
	ErrFiscalArchiveStorage  = errors.New("fiscal_archive_storage_unavailable")
	ErrFiscalIntegrityBusy   = errors.New("fiscal_integrity_busy")

	// Attestations individuelles de l'éditeur (conformité caisse lot F).
	ErrAttestationDisabled      = errors.New("attestation_disabled")
	ErrAttestationNotConfigured = errors.New("attestation_not_configured")
	ErrAttestationSiretMissing  = errors.New("attestation_siret_missing")
	ErrAttestationInvalid       = errors.New("attestation_invalid")
	ErrAttestationIntegrity     = errors.New("attestation_integrity_errors")
	ErrAttestationBusy          = errors.New("attestation_busy")
	ErrAttestationEmailInvalid  = errors.New("attestation_email_invalid")

	// Export PDF des registres de caisse (unitaire et par lot).
	ErrRegisterNotEnclosed        = errors.New("register_not_enclosed")
	ErrRegisterExportEmpty        = errors.New("register_export_empty")
	ErrRegisterExportTooMany      = errors.New("register_export_too_many")
	ErrRegisterExportNoneEligible = errors.New("register_export_none_eligible")

	ErrOrderOpen = errors.New("order_open")

	ErrMFARequired = errors.New("mfa_required")

	ErrMFAExpired = errors.New("mfa_expired")

	ErrOTPMismatch = errors.New("otp_mismatch")

	ErrOTPWaitTime = errors.New("otp_wait_time")

	ErrTranslationLanguagesLimitReached = errors.New("translation_languages_limit_reached")

	ErrPlanningSettingsNotFound                 = errors.New("planning_settings_not_found")
	ErrPlanningAttendanceSourceInvalid          = errors.New("planning_attendance_source_invalid")
	ErrPlanningShiftSwapApprovalModeInvalid     = errors.New("planning_shift_swap_approval_mode_invalid")
	ErrPlanningPremiumCumulationModeInvalid     = errors.New("planning_premium_cumulation_mode_invalid")
	ErrPlanningHolidayOverrideNotFound          = errors.New("planning_holiday_override_not_found")
	ErrPlanningVacationPeriodNotFound           = errors.New("planning_vacation_period_not_found")
	ErrPlanningVacationPeriodInvalidRange       = errors.New("planning_vacation_period_invalid_range")
	ErrPlanningPositionNotFound                 = errors.New("planning_position_not_found")
	ErrPlanningPositionLabelRequired            = errors.New("planning_position_label_required")
	ErrPlanningPositionAlreadyExists            = errors.New("planning_position_already_exists")
	ErrPlanningPositionInUse                    = errors.New("planning_position_in_use")
	ErrPlanningWeekTemplateNotFound             = errors.New("planning_week_template_not_found")
	ErrPlanningWeekTemplateLabelRequired        = errors.New("planning_week_template_label_required")
	ErrPlanningWeekTemplateInvalidDayOfWeek     = errors.New("planning_week_template_invalid_day_of_week")
	ErrPlanningWeekTemplateInvalidConflictMode  = errors.New("planning_week_template_invalid_conflict_mode")
	ErrPlanningWeekTemplatePreviewRangeTooLarge = errors.New("planning_week_template_preview_range_too_large")
	ErrPlanningShiftTemplateNotFound            = errors.New("planning_shift_template_not_found")
	ErrPlanningShiftTemplateLabelRequired       = errors.New("planning_shift_template_label_required")
	ErrPlanningShiftTemplateInvalidRange        = errors.New("planning_shift_template_invalid_range")
	ErrPlanningEmployeeNotFound                 = errors.New("planning_employee_not_found")
	ErrPlanningEmployeeNameRequired             = errors.New("planning_employee_name_required")
	ErrPlanningEmployeeLastNameRequired         = errors.New("planning_employee_last_name_required")
	ErrPlanningEmployeePositionRequired         = errors.New("planning_employee_position_required")
	ErrPlanningEmployeeContractTypeRequired     = errors.New("planning_employee_contract_type_required")
	ErrPlanningEmployeeContractTypeInvalid      = errors.New("planning_employee_contract_type_invalid")
	ErrPlanningEmployeeTimeTrackingModeInvalid  = errors.New("planning_employee_time_tracking_mode_invalid")
	ErrPlanningEmployeeUserLinkInvalid          = errors.New("planning_employee_user_link_invalid")
	ErrPlanningEmployeeDocumentNotFound         = errors.New("planning_employee_document_not_found")
	ErrPlanningEmployeeDocumentTypeInvalid      = errors.New("planning_employee_document_type_invalid")
	ErrPlanningEmployeeDocumentNameRequired     = errors.New("planning_employee_document_name_required")
	ErrPlanningEmployeeDocumentFileRequired     = errors.New("planning_employee_document_file_required")
	ErrPlanningEmployeeDocumentUploadFailed     = errors.New("planning_employee_document_upload_failed")
	ErrPlanningEmployeeDocumentUrlFailed        = errors.New("planning_employee_document_url_failed")
	ErrPlanningEmployeeUserNotLinkedToMerchant  = errors.New("planning_employee_user_not_linked_to_merchant")
	ErrPlanningEmployeeUserAlreadyAssigned      = errors.New("planning_employee_user_already_assigned")
	ErrPlanningWeekAlreadyExists                = errors.New("planning_week_already_exists")
	ErrPlanningWeekNotFound                     = errors.New("planning_week_not_found")
	ErrPlanningShiftNotFound                    = errors.New("planning_shift_not_found")
	ErrPlanningShiftConflict                    = errors.New("planning_shift_conflict")
	ErrPlanningShiftInvalidRange                = errors.New("planning_shift_invalid_range")
	ErrPlanningDayCommentNotFound               = errors.New("planning_day_comment_not_found")
	ErrPlanningDayCommentTooLong                = errors.New("planning_day_comment_too_long")
	ErrPlanningTimeEntryNotFound                = errors.New("planning_time_entry_not_found")
	ErrPlanningTimeEntryAlreadyOpen             = errors.New("planning_time_entry_already_open")
	ErrPlanningTimeEntryNotOpen                 = errors.New("planning_time_entry_not_open")
	ErrPlanningTimeEntryInvalidRange            = errors.New("planning_time_entry_invalid_range")
	ErrPlanningTimeEntrySourceDisabled          = errors.New("planning_time_entry_source_disabled")
	ErrPlanningTimeEntryModeInvalid             = errors.New("planning_time_entry_mode_invalid")
	ErrPlanningTimeEntryShiftInvalid            = errors.New("planning_time_entry_shift_invalid")
	ErrPlanningLeaveRequestNotFound             = errors.New("planning_leave_request_not_found")
	ErrPlanningLeaveTypeInvalid                 = errors.New("planning_leave_type_invalid")
	ErrPlanningLeaveStatusInvalid               = errors.New("planning_leave_status_invalid")
	ErrPlanningLeaveInvalidRange                = errors.New("planning_leave_invalid_range")
	ErrPlanningLeaveShiftConflict               = errors.New("planning_leave_shift_conflict")
	ErrPlanningShiftSwapRequestNotFound         = errors.New("planning_shift_swap_request_not_found")
	ErrPlanningShiftSwapApprovalForbidden       = errors.New("planning_shift_swap_approval_forbidden")

	// Franchises (module franchises, docs/franchises.md).
	ErrFranchiseNotFound                 = errors.New("franchise_not_found")
	ErrFranchiseForbidden                = errors.New("franchise_forbidden")
	ErrFranchiseCreateForbidden          = errors.New("franchise_create_forbidden")
	ErrFranchiseNameInvalid              = errors.New("franchise_name_invalid")
	ErrFranchiseSlugInvalid              = errors.New("franchise_slug_invalid")
	ErrFranchiseSlugTaken                = errors.New("franchise_slug_taken")
	ErrFranchiseBrandColorInvalid        = errors.New("franchise_brand_color_invalid")
	ErrFranchiseDescriptionInvalid       = errors.New("franchise_description_invalid")
	ErrFranchiseAnnouncementInvalid      = errors.New("franchise_announcement_invalid")
	ErrFranchiseMerchantNotAdmin         = errors.New("franchise_merchant_not_admin")
	ErrFranchiseMerchantInOtherFranchise = errors.New("franchise_merchant_in_other_franchise")
	ErrFranchiseMerchantNotInFranchise   = errors.New("franchise_merchant_not_in_franchise")
	ErrFranchiseMemberNotFound           = errors.New("franchise_member_not_found")
	ErrFranchiseMemberExists             = errors.New("franchise_member_exists")
	ErrFranchiseUserNotFound             = errors.New("franchise_user_not_found")
	ErrFranchiseRoleInvalid              = errors.New("franchise_role_invalid")
	ErrFranchiseLastOwner                = errors.New("franchise_last_owner")
	ErrPlanningShiftSwapStatusInvalid           = errors.New("planning_shift_swap_status_invalid")
	ErrPlanningShiftSwapInvalid                 = errors.New("planning_shift_swap_invalid")
	ErrPlanningShiftSwapConflict                = errors.New("planning_shift_swap_conflict")
	ErrPlanningLaborRuleNotFound                = errors.New("planning_labor_rule_not_found")
	ErrPlanningInvalidCountryCode               = errors.New("planning_invalid_country_code")
	ErrPlanningInvalidDate                      = errors.New("planning_invalid_date")
	ErrPlanningInvalidHours                     = errors.New("planning_invalid_hours")
	ErrMerchantUserNotFound                     = errors.New("merchant_user_not_found")
	ErrMerchantUserAlreadyLinked                = errors.New("merchant_user_already_linked")

	// ErrMerchantDefaultRoleNotSet indique que merchant.default_role_id est
	// NULL pour cet établissement (RBAC lot 4) : la création ou le
	// rattachement d'un utilisateur ne peut pas se faire sans role_id, et
	// échoue explicitement plutôt que d'insérer une ligne users_rights sans
	// rôle. Voir migrations/done/099_merchant_default_role_admin.up.sql et
	// cmd/seed_system_roles.
	ErrMerchantDefaultRoleNotSet = errors.New("merchant_default_role_not_set")

	// Erreurs du module roles (RBAC lot 6 — internal/modules/roles).
	//
	// ErrRoleNotFound couvre aussi bien "id inconnu" que "ce role_id
	// appartient à un autre établissement" — les deux remontent la même
	// réponse (404), jamais un 403, pour ne pas confirmer à l'appelant
	// qu'un id appartient à quelqu'un d'autre.
	ErrRoleNotFound             = errors.New("role_not_found")
	ErrRoleNameRequired         = errors.New("role_name_required")
	ErrRoleVersionRequired      = errors.New("role_version_required")
	ErrRolePermissionKeyUnknown = errors.New("role_permission_key_unknown")
	// ErrRoleImmutable : G4, le rôle système "admin" n'est ni renommable, ni
	// archivable, ni modifiable dans ses droits — il détient tout le
	// catalogue par construction.
	ErrRoleImmutable = errors.New("role_immutable")
	// ErrRoleSelfModification : G1, un utilisateur ne peut ni changer son
	// propre rôle (PUT /users/{id}/role sur lui-même) ni modifier les droits
	// d'un rôle qu'il porte lui-même (PUT /roles/{id}/permissions).
	ErrRoleSelfModification = errors.New("role_self_modification")
	// ErrRoleStaffManageRequired : G2, l'opération laisserait l'établissement
	// sans aucun utilisateur actif détenant staff.manage.
	ErrRoleStaffManageRequired = errors.New("role_staff_manage_required")
	// ErrRoleIsMerchantDefault : G6, le rôle "staff" ne peut pas être archivé
	// tant qu'il est merchant.default_role_id.
	ErrRoleIsMerchantDefault = errors.New("role_is_merchant_default")

	ErrRedisNotAvailable = errors.New("not_available")

	// Erreurs du module Kiosk (internal/modules/kiosk)
	ErrKioskEnrollmentCodeInvalid = errors.New("kiosk_enrollment_code_invalid")
	ErrKioskEnrollmentCodeExpired = errors.New("kiosk_enrollment_code_expired")
	ErrKioskEnrollmentCodeUsed    = errors.New("kiosk_enrollment_code_used")
	ErrKioskMaxKiosksReached      = errors.New("kiosk_max_kiosks_reached")
	ErrKioskDeviceTokenInvalid    = errors.New("kiosk_device_token_invalid")
	ErrKioskRevoked               = errors.New("kiosk_revoked")
	ErrKioskNotFound              = errors.New("kiosk_not_found")

	// Erreur du module Kiosk — reclaim par device_id (voir
	// docs/KIOSK_ENROLLMENT_RESILIENCE_AUDIT.md et docs/KIOSK_DECISIONS.md).
	// 0 candidat ou collision (>1) réutilisent volontairement ErrKioskNotFound
	// ci-dessus (même réponse HTTP dans les deux cas).
	ErrKioskReclaimPinRequired = errors.New("kiosk_reclaim_pin_required")

	// Erreurs du module CDS (internal/modules/cds) — volontairement
	// distinctes de leurs équivalents Kiosk : les deux parcs, les deux
	// quotas et les deux parcours de support sont séparés (voir
	// CDS_DECISIONS.md D10). Un message d'erreur qui parlerait de "borne"
	// sur un écran d'affichage enverrait le support sur une fausse piste.
	ErrCDSEnrollmentCodeInvalid = errors.New("cds_enrollment_code_invalid")
	ErrCDSEnrollmentCodeExpired = errors.New("cds_enrollment_code_expired")
	ErrCDSEnrollmentCodeUsed    = errors.New("cds_enrollment_code_used")
	// ErrCDSMaxDisplaysReached : plafond technique de 4 écrans actifs, non
	// commercial (l'écran est gratuit) — voir CDS_DECISIONS.md D4. Compté
	// sur status <> 'revoked' : désactiver n'existe pas, seule la
	// révocation libère une place.
	ErrCDSMaxDisplaysReached = errors.New("cds_max_displays_reached")
	ErrCDSDeviceTokenInvalid = errors.New("cds_device_token_invalid")
	ErrCDSRevoked            = errors.New("cds_revoked")
	ErrCDSNotFound           = errors.New("cds_not_found")
	ErrCDSNameInvalid        = errors.New("cds_name_invalid")
	ErrCDSSettingsInvalid    = errors.New("cds_settings_invalid")
	ErrCDSMediaNotFound      = errors.New("cds_media_not_found")
	ErrCDSMediaInvalid       = errors.New("cds_media_invalid")

	// Erreurs du module Kiosk — incrément 2 (menu, commandes)
	ErrKioskProductNotFound         = errors.New("kiosk_product_not_found")
	ErrKioskProductUnavailable      = errors.New("kiosk_product_unavailable")
	ErrKioskFulfillmentTypeInvalid  = errors.New("kiosk_fulfillment_type_invalid")
	ErrKioskFulfillmentTypeDisabled = errors.New("kiosk_fulfillment_type_disabled")
	ErrKioskPayAtCounterDisabled    = errors.New("kiosk_pay_at_counter_disabled")
	ErrKioskOrderNotFound           = errors.New("kiosk_order_not_found")
	ErrKioskOrderNotCancellable     = errors.New("kiosk_order_not_cancellable")

	// Erreurs du module Kiosk — incrément 3 (CRUD bornes, enrollment codes, settings)
	ErrKioskEnrollmentCodeNotFound    = errors.New("kiosk_enrollment_code_not_found")
	ErrKioskEnrollmentCodeAlreadyUsed = errors.New("kiosk_enrollment_code_already_used")
	ErrKioskInvalidColor              = errors.New("kiosk_invalid_color")
	ErrKioskMediaNotFound             = errors.New("kiosk_media_not_found")
	ErrKioskMediaInvalid              = errors.New("kiosk_media_invalid")
	ErrKioskMediaLimitReached         = errors.New("kiosk_media_limit_reached")
	ErrKioskSettingsInvalid           = errors.New("kiosk_settings_invalid")

	// Erreurs du module Kiosk — PIN admin par borne et nom obligatoire à l'enrôlement
	ErrKioskNameInvalid           = errors.New("kiosk_name_invalid")
	ErrKioskAdminPinInvalid       = errors.New("kiosk_admin_pin_invalid")
	ErrKioskAdminPinNotConfigured = errors.New("kiosk_admin_pin_not_configured")

	// Erreurs du module Kiosk — paiement carte (Stripe Terminal)
	ErrKioskCardPaymentDisabled = errors.New("kiosk_card_payment_disabled")
	// ErrKioskCardPaymentToggleUnavailable : l'établissement n'a pas le droit
	// d'ouvrir/fermer le paiement carte depuis le POS (card_payment_pos_toggle).
	ErrKioskCardPaymentToggleUnavailable = errors.New("kiosk_card_payment_toggle_unavailable")
	// ErrKioskCardPaymentLockedOpen : fermeture refusée, "payer en caisse" est
	// désactivé — la borne n'aurait plus aucun moyen de paiement.
	ErrKioskCardPaymentLockedOpen = errors.New("kiosk_card_payment_locked_open")
	ErrKioskPaymentMethodInvalid  = errors.New("kiosk_payment_method_invalid")
	ErrKioskOrderNotCardPending   = errors.New("kiosk_order_not_card_pending")
	ErrKioskAmountMismatch        = errors.New("kiosk_amount_mismatch")
	ErrKioskTerminalNotConfigured = errors.New("kiosk_terminal_not_configured")
	// ErrKioskTerminalPaymentConflict : un PaymentIntent existant de cette
	// commande a déjà réussi, ou est en cours de confirmation côté Stripe —
	// règle "un seul PaymentIntent actif par commande" (audit
	// wello-kiosk/docs/AUDIT_STRIPE_TERMINAL.md §8 point 4, voir
	// docs/KIOSK_DECISIONS.md). La borne doit relire le statut de la commande
	// plutôt que retenter une création.
	ErrKioskTerminalPaymentConflict = errors.New("kiosk_terminal_payment_conflict")

	// Erreurs du module Kiosk — paiement carte server-driven
	// (docs/TERMINAL_SERVER_DRIVEN_CONTRACT.md), toutes préfixées kiosk_terminal_.
	ErrKioskTerminalLocationNotConfigured  = errors.New("kiosk_terminal_location_not_configured")
	ErrKioskTerminalReaderNotFound         = errors.New("kiosk_terminal_reader_not_found")
	ErrKioskTerminalReaderLocationMismatch = errors.New("kiosk_terminal_reader_location_mismatch")
	ErrKioskTerminalReaderNotPaired        = errors.New("kiosk_terminal_reader_not_paired")
	ErrKioskTerminalReaderOffline          = errors.New("kiosk_terminal_reader_offline")
	ErrKioskTerminalReaderBusy             = errors.New("kiosk_terminal_reader_busy")
	ErrKioskTerminalReaderAlreadyPaired    = errors.New("kiosk_terminal_reader_already_paired")
	ErrKioskTerminalPaymentNotFound        = errors.New("kiosk_terminal_payment_not_found")
	ErrKioskTerminalTestHelperUnavailable  = errors.New("kiosk_terminal_test_helper_unavailable")

	// Erreurs de l'envoi de facture par email
	ErrInvoiceInvalidEmail       = errors.New("invoice_invalid_email")
	ErrInvoiceCustomerNotFound   = errors.New("invoice_customer_not_found")
	ErrInvoiceAttachmentTooLarge = errors.New("invoice_attachment_too_large")

	// Erreurs du plan de salle (module locations)
	ErrInvalidTableGeometry    = errors.New("invalid_table_geometry")
	ErrFloorNotEmpty           = errors.New("floor_not_empty")
	ErrFloorNotFound           = errors.New("floor_not_found")
	ErrInvalidObstacleGeometry = errors.New("invalid_obstacle_geometry")
	ErrInvalidAreaGeometry     = errors.New("invalid_area_geometry")
	ErrInvalidBookingWindow    = errors.New("invalid_booking_window")
	ErrInvalidTimelineRange    = errors.New("invalid_timeline_range")
	// Publication du plan par lot (POST /locations/plan/publish)
	ErrInvalidPlanPayload   = errors.New("invalid_plan_payload")
	ErrPlanRevisionConflict = errors.New("plan_revision_conflict")

	// Erreurs du module réservation
	ErrTableConflict   = errors.New("table_conflict")
	ErrSlotUnavailable = errors.New("slot_unavailable")

	// Erreurs de la liste d'attente (module bookings, migration 059)
	ErrWaitlistDisabled = errors.New("waitlist_disabled")
	ErrWaitlistFull     = errors.New("waitlist_full")

	// Erreurs de doublon de nom (module menu)
	ErrProductNameAlreadyExists   = errors.New("product_name_already_exists")
	ErrComponentNameAlreadyExists = errors.New("component_name_already_exists")
	ErrAttributeNameAlreadyExists = errors.New("attribute_name_already_exists")

	// Variantes "avec confirmation par nouvel essai" (Redis actif) : le 1er
	// appel avec un nom en doublon renvoie cette erreur, un 2e appel identique
	// est accepté malgré le doublon.
	ErrProductNameAlreadyExistsWithRetry   = errors.New("product_name_already_exists_with_retry")
	ErrComponentNameAlreadyExistsWithRetry = errors.New("component_name_already_exists_with_retry")
	ErrAttributeNameAlreadyExistsWithRetry = errors.New("attribute_name_already_exists_with_retry")

	// ErrEmailAlreadyUsed indique qu'un compte utilisateur existe déjà avec
	// cette adresse e-mail (comparaison insensible à la casse, voir
	// uq_users_email_lower — migration 124)
	ErrEmailAlreadyUsed = errors.New("email_already_used")

	// LOT A Semaine 2, Chantier 6 — POST /v1/signup
	ErrInvalidSIRETFormat     = errors.New("invalid_siret_format")
	ErrInvalidPresetCode      = errors.New("invalid_preset_code")
	ErrIdempotencyKeyRequired = errors.New("idempotency_key_required")
	ErrSignupInProgress       = errors.New("signup_in_progress")

	// ErrSIRETAlreadyRegistered — LOT A Semaine 3, Chantier 10/14. Distinct
	// from ErrEmailAlreadyUsed's message on purpose: the doc's own wording
	// (docs/WelloResto-Parcours-Client-v2.docx §5.7) invites contact rather
	// than login, since the caller here isn't necessarily the account
	// holder — often an associate or franchisee needing to be attached.
	ErrSIRETAlreadyRegistered = errors.New("siret_already_registered")

	// LOT A Semaine 2, Chantier 7 — POST /v1/auth/google
	ErrInvalidGoogleToken       = errors.New("invalid_google_token")
	ErrGoogleEmailNotVerified   = errors.New("google_email_not_verified")
	ErrGoogleAccountNotFound    = errors.New("google_account_not_found")
	ErrGoogleAccountHasPassword = errors.New("google_account_has_password")

	// /v1/auth/google/link — rattachement d'un compte Google depuis les
	// paramètres du compte (session déjà ouverte).
	ErrGoogleAccountLinkedElsewhere = errors.New("google_account_linked_elsewhere")
	ErrGoogleAlreadyLinked          = errors.New("google_already_linked")
	ErrGoogleUnlinkRequiresPassword = errors.New("google_unlink_requires_password")

	// LOT A Semaine 3, Chantier 13 — POST /v1/merchants/{id}/onboarding/{code}/skip
	ErrOnboardingTaskNotSkippable   = errors.New("onboarding_task_not_skippable")
	ErrOnboardingSkipReasonRequired = errors.New("onboarding_skip_reason_required")
	ErrOnboardingTaskAlreadyDone    = errors.New("onboarding_task_already_done")

	// LOT A Semaine 3, Chantier 12 — POST /v1/public/companies/resolve
	ErrCompanyResolveInvalidInput = errors.New("company_resolve_invalid_input")

	// LOT A Semaine 3, Chantiers 11/12 — shared by every rate-limited public route.
	ErrRateLimited = errors.New("rate_limited")

	// LOT A Semaine 3, Chantier 11 — POST/GET /v1/public/signup-context
	ErrContextNotFound = errors.New("signup_context_not_found")

	// ErrUnknownPackageID — LOT B B1a, pos.POSRepository.InsertSubscription.
	// packageID didn't match any packages.id — caught before the insert
	// since subscriptions.package_id has no foreign key yet (a live orphan
	// row would make one fail to apply; see docs/decisions.md).
	ErrUnknownPackageID = errors.New("unknown_package_id")

	// LOT B B1b — subscriptions.Repository.AddItem
	ErrInvalidSubscriptionItemKind = errors.New("invalid_subscription_item_kind")
	ErrInvalidSubscriptionItemCode = errors.New("invalid_subscription_item_code")

	// LOT B B1c — subscriptions.ComputeSubscriptionAmount
	ErrSubscriptionNotFound = errors.New("subscription_not_found")
	// ErrSubscriptionItemPriceUnavailable: code is a valid subscription_items
	// code (AddItem accepts it) but pricing_catalog (chantier 11) has no
	// price this computation can use for it — "kiosk" only has tiered
	// addon rows (kiosk_first_tier1/kiosk_additional_tier1/kiosk_tier2, no
	// plain "kiosk" price) and "sms" has no pricing_catalog row at all. See
	// docs/decisions.md — surfaced loudly rather than silently billed as 0.
	ErrSubscriptionItemPriceUnavailable = errors.New("subscription_item_price_unavailable")

	// LOT B B1d — subscription_overrides
	ErrInvalidOverrideKind   = errors.New("invalid_override_kind")
	ErrInvalidOverrideReason = errors.New("invalid_override_reason")
	// ErrOverrideTargetUnsupported: target is malformed for kind (not an
	// integer for price/kiosk_quota), or — for kind=module — names a code
	// with no subscriptions.*_enabled column yet ("marketplaces") or one
	// blocked by the P3 guard ("kiosk", "sms", not billable yet).
	ErrOverrideTargetUnsupported = errors.New("override_target_unsupported")
	ErrOverrideNotFound          = errors.New("override_not_found")

	// LOT B B2a — internal/modules/billing
	// ErrBillingCustomerNotFound: the OTHER merchant referenced by attach-to
	// has no platform_billing_customers row yet — nothing to share.
	ErrBillingCustomerNotFound = errors.New("billing_customer_not_found")
	// ErrBillingCustomerHasInvoices: the target merchant already has Stripe
	// invoices on its own Customer — B2a-1 refuses retroactive merging.
	ErrBillingCustomerHasInvoices = errors.New("billing_customer_has_invoices")

	// ErrCashRegisterNotActivated — LOT B B2b-3 (§7.6) : refus d'ouverture de
	// registre tant que activation_state != 'LIVE' ou subscriptions.status
	// = 'suspended'. Message volontairement identique dans les deux cas —
	// aucun montant, aucun détail d'abonnement, voir le brief.
	ErrCashRegisterNotActivated = errors.New("cash_register_not_activated")

	// LOT B B2c-0 — subscriptions.ResolveStripeLineItems /
	// billing.CreateOrUpdateStripeSubscription
	// ErrStripeCatalogPriceMissing: a subscription_items code has a usable
	// cents price (ComputeSubscriptionAmount succeeds) but no real Stripe
	// Price yet (pricing_catalog.stripe_price_id is NULL) — see
	// cmd/ensure_stripe_prices. Distinct from
	// ErrSubscriptionItemPriceUnavailable, which is about the cents price
	// itself being absent (kiosk/sms) — a code can have one without the
	// other.
	ErrStripeCatalogPriceMissing = errors.New("stripe_catalog_price_missing")
	// ErrAnnualStripeSubscriptionNotSupported: billing_cycle='annual' has no
	// Stripe Price mapping yet (see subscriptions.ResolveStripeLineItems'
	// doc comment) — out of scope for B2c-0, not silently mischarged.
	ErrAnnualStripeSubscriptionNotSupported = errors.New("annual_stripe_subscription_not_supported")
)

// SendErrorJSON analyse l'erreur et envoie la réponse structurée appropriée
func SendErrorJSON(w http.ResponseWriter, module string, fnName string, err error) {
	status := http.StatusInternalServerError
	errorStatus := "internal_server_error"
	errorMsg := "internal_server_error"
	// userMessage : message en français destiné à l'écran de la caisse, posé
	// au premier niveau de la réponse (champ "message") : les versions
	// actuelles de la caisse affichent ce champ pour un code qu'elles ne
	// connaissent pas (lot C conformité caisse). Vide = réponse inchangée.
	userMessage := ""

	// Mapping des erreurs sentinelles vers les codes HTTP
	switch {
	case errors.Is(err, ErrInvalidRequestBody):
		status = http.StatusBadRequest
		errorStatus = "invalid_request_body"
		errorMsg = "The request body is invalid or malformed."

	case errors.Is(err, ErrMissingResourceID):
		status = http.StatusBadRequest
		errorStatus = "missing_resource_id"
		errorMsg = "A required resource id is missing."

	case errors.Is(err, ErrInvalidPage):
		status = http.StatusBadRequest
		errorStatus = "invalid_page"
		errorMsg = "The page parameter must be a valid integer."

	case errors.Is(err, ErrInvalidPageSize):
		status = http.StatusBadRequest
		errorStatus = "invalid_page_size"
		errorMsg = "The page_size parameter must be a valid integer."

	case errors.Is(err, ErrInvalidHACCPDate):
		status = http.StatusBadRequest
		errorStatus = "invalid_haccp_date"
		errorMsg = "The provided HACCP date is invalid."

	case errors.Is(err, ErrInvalidActivityType):
		status = http.StatusBadRequest
		errorStatus = "invalid_activity_type"
		errorMsg = "The activity type is invalid."

	case errors.Is(err, ErrInvalidActivityStatus):
		status = http.StatusBadRequest
		errorStatus = "invalid_activity_status"
		errorMsg = "The activity status is invalid."

	case errors.Is(err, ErrTemperatureZoneNameRequired):
		status = http.StatusBadRequest
		errorStatus = "temperature_zone_name_required"
		errorMsg = "The temperature zone name is required."

	case errors.Is(err, ErrTemperatureZoneInvalidRange):
		status = http.StatusBadRequest
		errorStatus = "temperature_zone_invalid_range"
		errorMsg = "The minimum temperature cannot be greater than the maximum temperature."

	case errors.Is(err, ErrInvalidConservation):
		status = http.StatusBadRequest
		errorStatus = "invalid_conservation"
		errorMsg = "The conservation information is invalid."

	case errors.Is(err, ErrTemperatureReadingsRequired):
		status = http.StatusBadRequest
		errorStatus = "temperature_readings_required"
		errorMsg = "At least one temperature reading is required."

	case errors.Is(err, ErrTemperatureZoneReferenceInvalid):
		status = http.StatusBadRequest
		errorStatus = "temperature_zone_reference_invalid"
		errorMsg = "One or more temperature zone references are invalid."

	case errors.Is(err, ErrTemperatureCorrectiveActionRequired):
		status = http.StatusUnprocessableEntity
		errorStatus = "temperature_corrective_action_required"
		errorMsg = "A corrective action comment is required for an out-of-range temperature."

	case errors.Is(err, ErrCorrectiveActionRequired):
		status = http.StatusUnprocessableEntity
		errorStatus = "corrective_action_required"
		errorMsg = "At least one corrective action is required for an out-of-range temperature."

	case errors.Is(err, ErrInvalidCorrectiveAction):
		status = http.StatusBadRequest
		errorStatus = "invalid_corrective_action"
		errorMsg = "One or more corrective actions are invalid."

	case errors.Is(err, ErrDuplicateCorrectiveAction):
		status = http.StatusBadRequest
		errorStatus = "duplicate_corrective_action"
		errorMsg = "A corrective action cannot be selected more than once for the same reading."

	case errors.Is(err, ErrDuplicateTemperatureZone):
		status = http.StatusBadRequest
		errorStatus = "duplicate_temperature_zone"
		errorMsg = "A temperature session cannot contain several readings for the same equipment."

	case errors.Is(err, ErrCorrectiveActionNoteRequired):
		status = http.StatusUnprocessableEntity
		errorStatus = "corrective_action_note_required"
		errorMsg = "A corrective action note is required for the selected action."

	case errors.Is(err, ErrTooLateToDeleteOrder):
		status = http.StatusForbidden
		errorStatus = "too_late_to_delete_order"
		errorMsg = "Too late to delete order, you can only delete an order within 60 seconds after its creation"

	case errors.Is(err, ErrOrderAlreadyAccepted):
		status = http.StatusConflict
		errorStatus = "order_already_accepted"
		errorMsg = "This order has already been accepted by the restaurant and can no longer be cancelled"

	case errors.Is(err, ErrRedisNotAvailable):
		status = http.StatusServiceUnavailable
		errorStatus = "not_available"
		errorMsg = "Redis not available"

	case errors.Is(err, ErrMFAExpired):
		status = http.StatusUnauthorized
		errorStatus = "mfa_expired"
		errorMsg = "The code has expired or too many wrong attempts were made. Please request a new code."

	case errors.Is(err, ErrOTPWaitTime):
		status = http.StatusForbidden
		errorStatus = "otp_wait_time"
		errorMsg = "The OTP code was provided too recently. Please try again later."

	case errors.Is(err, ErrTranslationLanguagesLimitReached):
		status = http.StatusBadRequest
		errorStatus = "translation_languages_limit_reached"
		errorMsg = "Maximum of 4 translation languages per merchant reached"

	case errors.Is(err, ErrPlanningSettingsNotFound):
		status = http.StatusNotFound
		errorStatus = "planning_settings_not_found"
		errorMsg = "Planning settings not found"

	case errors.Is(err, ErrPlanningEmployeeNotFound):
		status = http.StatusNotFound
		errorStatus = "planning_employee_not_found"
		errorMsg = "Planning employee not found"

	case errors.Is(err, ErrPlanningPositionNotFound):
		status = http.StatusNotFound
		errorStatus = "planning_position_not_found"
		errorMsg = "Planning position not found"

	case errors.Is(err, ErrPlanningPositionLabelRequired):
		status = http.StatusBadRequest
		errorStatus = "planning_position_label_required"
		errorMsg = "The planning position label is required."

	case errors.Is(err, ErrPlanningPositionAlreadyExists):
		status = http.StatusConflict
		errorStatus = "planning_position_already_exists"
		errorMsg = "An active planning position already exists with this label."

	case errors.Is(err, ErrPlanningPositionInUse):
		status = http.StatusConflict
		errorStatus = "planning_position_in_use"
		errorMsg = "The planning position is still assigned to employees."

	case errors.Is(err, ErrPlanningWeekTemplateNotFound):
		status = http.StatusNotFound
		errorStatus = "planning_week_template_not_found"
		errorMsg = "Planning week template not found"

	case errors.Is(err, ErrPlanningWeekTemplateLabelRequired):
		status = http.StatusBadRequest
		errorStatus = "planning_week_template_label_required"
		errorMsg = "The week template label is required."

	case errors.Is(err, ErrPlanningWeekTemplateInvalidDayOfWeek):
		status = http.StatusBadRequest
		errorStatus = "planning_week_template_invalid_day_of_week"
		errorMsg = "The week template shift day_of_week must be between 0 and 6."

	case errors.Is(err, ErrPlanningWeekTemplateInvalidConflictMode):
		status = http.StatusBadRequest
		errorStatus = "planning_week_template_invalid_conflict_mode"
		errorMsg = "The conflict_mode must be one of: keep_existing, replace, template_to_unassigned."

	case errors.Is(err, ErrPlanningWeekTemplatePreviewRangeTooLarge):
		status = http.StatusBadRequest
		errorStatus = "planning_week_template_preview_range_too_large"
		errorMsg = "Preview target range is too large. Maximum is 26 weeks."

	case errors.Is(err, ErrPlanningShiftTemplateNotFound):
		status = http.StatusNotFound
		errorStatus = "planning_shift_template_not_found"
		errorMsg = "Planning shift template not found"

	case errors.Is(err, ErrPlanningShiftTemplateLabelRequired):
		status = http.StatusBadRequest
		errorStatus = "planning_shift_template_label_required"
		errorMsg = "The shift template label is required."

	case errors.Is(err, ErrPlanningShiftTemplateInvalidRange):
		status = http.StatusBadRequest
		errorStatus = "planning_shift_template_invalid_range"
		errorMsg = "The shift template time range is invalid."

	case errors.Is(err, ErrPlanningEmployeeNameRequired):
		status = http.StatusBadRequest
		errorStatus = "planning_employee_name_required"
		errorMsg = "The employee first name is required."

	case errors.Is(err, ErrPlanningEmployeeLastNameRequired):
		status = http.StatusBadRequest
		errorStatus = "planning_employee_last_name_required"
		errorMsg = "The employee last name is required."

	case errors.Is(err, ErrPlanningEmployeePositionRequired):
		status = http.StatusBadRequest
		errorStatus = "planning_employee_position_required"
		errorMsg = "The employee position is required."

	case errors.Is(err, ErrPlanningEmployeeContractTypeRequired):
		status = http.StatusBadRequest
		errorStatus = "planning_employee_contract_type_required"
		errorMsg = "The employee contract type is required."

	case errors.Is(err, ErrPlanningEmployeeContractTypeInvalid):
		status = http.StatusBadRequest
		errorStatus = "planning_employee_contract_type_invalid"
		errorMsg = "The employee contract type is invalid."

	case errors.Is(err, ErrPlanningAttendanceSourceInvalid):
		status = http.StatusBadRequest
		errorStatus = "planning_attendance_source_invalid"
		errorMsg = "The planning attendance source is invalid."

	case errors.Is(err, ErrPlanningShiftSwapApprovalModeInvalid):
		status = http.StatusBadRequest
		errorStatus = "planning_shift_swap_approval_mode_invalid"
		errorMsg = "The planning shift swap approval mode is invalid."

	case errors.Is(err, ErrPlanningPremiumCumulationModeInvalid):
		status = http.StatusBadRequest
		errorStatus = "planning_premium_cumulation_mode_invalid"
		errorMsg = "The planning premium cumulation mode is invalid."

	case errors.Is(err, ErrPlanningHolidayOverrideNotFound):
		status = http.StatusNotFound
		errorStatus = "planning_holiday_override_not_found"
		errorMsg = "Planning holiday override not found."

	case errors.Is(err, ErrPlanningVacationPeriodNotFound):
		status = http.StatusNotFound
		errorStatus = "planning_vacation_period_not_found"
		errorMsg = "Planning vacation period not found."

	case errors.Is(err, ErrPlanningVacationPeriodInvalidRange):
		status = http.StatusBadRequest
		errorStatus = "planning_vacation_period_invalid_range"
		errorMsg = "The vacation period date range is invalid."

	case errors.Is(err, ErrPlanningEmployeeTimeTrackingModeInvalid):
		status = http.StatusBadRequest
		errorStatus = "planning_employee_time_tracking_mode_invalid"
		errorMsg = "The employee time tracking mode is invalid."

	case errors.Is(err, ErrPlanningEmployeeUserLinkInvalid):
		status = http.StatusBadRequest
		errorStatus = "planning_employee_user_link_invalid"
		errorMsg = "The linked user is invalid."

	case errors.Is(err, ErrPlanningEmployeeDocumentNotFound):
		status = http.StatusNotFound
		errorStatus = "planning_employee_document_not_found"
		errorMsg = "Planning employee document not found"

	case errors.Is(err, ErrPlanningEmployeeDocumentTypeInvalid):
		status = http.StatusBadRequest
		errorStatus = "planning_employee_document_type_invalid"
		errorMsg = "The employee document type is invalid."

	case errors.Is(err, ErrPlanningEmployeeDocumentNameRequired):
		status = http.StatusBadRequest
		errorStatus = "planning_employee_document_name_required"
		errorMsg = "The employee document name is required."

	case errors.Is(err, ErrPlanningEmployeeDocumentFileRequired):
		status = http.StatusBadRequest
		errorStatus = "planning_employee_document_file_required"
		errorMsg = "The employee document file is required."

	case errors.Is(err, ErrPlanningEmployeeDocumentUploadFailed):
		status = http.StatusInternalServerError
		errorStatus = "planning_employee_document_upload_failed"
		errorMsg = "The employee document upload failed."

	case errors.Is(err, ErrPlanningEmployeeDocumentUrlFailed):
		status = http.StatusInternalServerError
		errorStatus = "planning_employee_document_url_failed"
		errorMsg = "The employee document URL could not be generated."

	case errors.Is(err, ErrPlanningEmployeeUserNotLinkedToMerchant):
		status = http.StatusConflict
		errorStatus = "planning_employee_user_not_linked_to_merchant"
		errorMsg = "The selected user is not linked to the current merchant."

	case errors.Is(err, ErrPlanningEmployeeUserAlreadyAssigned):
		status = http.StatusConflict
		errorStatus = "planning_employee_user_already_assigned"
		errorMsg = "The selected user is already linked to another active employee."

	case errors.Is(err, ErrPlanningWeekAlreadyExists):
		status = http.StatusConflict
		errorStatus = "planning_week_already_exists"
		errorMsg = "An active planning week already exists for this start date."

	case errors.Is(err, ErrPlanningWeekNotFound):
		status = http.StatusNotFound
		errorStatus = "planning_week_not_found"
		errorMsg = "Planning week not found"

	case errors.Is(err, ErrPlanningShiftNotFound):
		status = http.StatusNotFound
		errorStatus = "planning_shift_not_found"
		errorMsg = "Planning shift not found"

	case errors.Is(err, ErrPlanningShiftConflict):
		status = http.StatusConflict
		errorStatus = "planning_shift_conflict"
		errorMsg = "The shift conflicts with an existing assignment."

	case errors.Is(err, ErrPlanningShiftInvalidRange):
		status = http.StatusBadRequest
		errorStatus = "planning_shift_invalid_range"
		errorMsg = "The shift time range is invalid."

	case errors.Is(err, ErrPlanningDayCommentNotFound):
		status = http.StatusNotFound
		errorStatus = "planning_day_comment_not_found"
		errorMsg = "Planning day comment not found"

	case errors.Is(err, ErrPlanningDayCommentTooLong):
		status = http.StatusBadRequest
		errorStatus = "planning_day_comment_too_long"
		errorMsg = "The day comment exceeds the maximum allowed length."

	case errors.Is(err, ErrPlanningTimeEntryNotFound):
		status = http.StatusNotFound
		errorStatus = "planning_time_entry_not_found"
		errorMsg = "Planning time entry not found"

	case errors.Is(err, ErrPlanningTimeEntryAlreadyOpen):
		status = http.StatusConflict
		errorStatus = "planning_time_entry_already_open"
		errorMsg = "A time entry is already open for this employee."

	case errors.Is(err, ErrPlanningTimeEntryNotOpen):
		status = http.StatusConflict
		errorStatus = "planning_time_entry_not_open"
		errorMsg = "No open time entry was found for this employee."

	case errors.Is(err, ErrPlanningTimeEntryInvalidRange):
		status = http.StatusBadRequest
		errorStatus = "planning_time_entry_invalid_range"
		errorMsg = "The time entry range is invalid."

	case errors.Is(err, ErrPlanningTimeEntrySourceDisabled):
		status = http.StatusConflict
		errorStatus = "planning_time_entry_source_disabled"
		errorMsg = "Time entries are disabled when the planning attendance source is set to planning."

	case errors.Is(err, ErrPlanningTimeEntryModeInvalid):
		status = http.StatusBadRequest
		errorStatus = "planning_time_entry_mode_invalid"
		errorMsg = "The time entry mode is invalid."

	case errors.Is(err, ErrPlanningTimeEntryShiftInvalid):
		status = http.StatusBadRequest
		errorStatus = "planning_time_entry_shift_invalid"
		errorMsg = "The linked shift is invalid for this time entry."

	case errors.Is(err, ErrPlanningLeaveRequestNotFound):
		status = http.StatusNotFound
		errorStatus = "planning_leave_request_not_found"
		errorMsg = "Planning leave request not found"

	case errors.Is(err, ErrPlanningLeaveTypeInvalid):
		status = http.StatusBadRequest
		errorStatus = "planning_leave_type_invalid"
		errorMsg = "The leave type is invalid."

	case errors.Is(err, ErrPlanningLeaveStatusInvalid):
		status = http.StatusBadRequest
		errorStatus = "planning_leave_status_invalid"
		errorMsg = "The leave request status is invalid."

	case errors.Is(err, ErrPlanningLeaveInvalidRange):
		status = http.StatusBadRequest
		errorStatus = "planning_leave_invalid_range"
		errorMsg = "The leave date range is invalid."

	case errors.Is(err, ErrPlanningLeaveShiftConflict):
		status = http.StatusConflict
		errorStatus = "planning_leave_shift_conflict"
		errorMsg = "The leave overlaps assigned shifts that must be resolved first."

	case errors.Is(err, ErrPlanningShiftSwapRequestNotFound):
		status = http.StatusNotFound
		errorStatus = "planning_shift_swap_request_not_found"
		errorMsg = "Planning shift swap request not found"

	case errors.Is(err, ErrPlanningShiftSwapApprovalForbidden):
		status = http.StatusForbidden
		errorStatus = "planning_shift_swap_approval_forbidden"
		errorMsg = "The current user cannot validate this shift swap request."

	case errors.Is(err, ErrFranchiseNotFound):
		status = http.StatusNotFound
		errorStatus = "franchise_not_found"
		errorMsg = "Franchise not found."

	case errors.Is(err, ErrFranchiseForbidden):
		status = http.StatusForbidden
		errorStatus = "franchise_forbidden"
		errorMsg = "The current user cannot perform this action on this franchise."

	case errors.Is(err, ErrFranchiseCreateForbidden):
		status = http.StatusForbidden
		errorStatus = "franchise_create_forbidden"
		errorMsg = "Only an administrator of at least one establishment can create a franchise."

	case errors.Is(err, ErrFranchiseNameInvalid):
		status = http.StatusBadRequest
		errorStatus = "franchise_name_invalid"
		errorMsg = "The franchise name must contain 1 to 80 characters."

	case errors.Is(err, ErrFranchiseSlugInvalid):
		status = http.StatusBadRequest
		errorStatus = "franchise_slug_invalid"
		errorMsg = "The slug must contain 3 to 50 lowercase letters, digits or single dashes."

	case errors.Is(err, ErrFranchiseSlugTaken):
		status = http.StatusConflict
		errorStatus = "franchise_slug_taken"
		errorMsg = "This slug is already used by another franchise."

	case errors.Is(err, ErrFranchiseBrandColorInvalid):
		status = http.StatusBadRequest
		errorStatus = "franchise_brand_color_invalid"
		errorMsg = "The brand color must be a #RRGGBB hex color."

	case errors.Is(err, ErrFranchiseAnnouncementInvalid):
		status = http.StatusBadRequest
		errorStatus = "franchise_announcement_invalid"
		errorMsg = "The announcement needs a text of at most 140 characters, an optional https link and a valid end date."

	case errors.Is(err, ErrFranchiseDescriptionInvalid):
		status = http.StatusBadRequest
		errorStatus = "franchise_description_invalid"
		errorMsg = "The description must contain at most 500 characters."

	case errors.Is(err, ErrFranchiseMerchantNotAdmin):
		status = http.StatusForbidden
		errorStatus = "franchise_merchant_not_admin"
		errorMsg = "Only an administrator of the establishment can add it to a franchise."

	case errors.Is(err, ErrFranchiseMerchantInOtherFranchise):
		status = http.StatusConflict
		errorStatus = "franchise_merchant_in_other_franchise"
		errorMsg = "This establishment already belongs to another franchise."

	case errors.Is(err, ErrFranchiseMerchantNotInFranchise):
		status = http.StatusNotFound
		errorStatus = "franchise_merchant_not_in_franchise"
		errorMsg = "This establishment does not belong to this franchise."

	case errors.Is(err, ErrFranchiseMemberNotFound):
		status = http.StatusNotFound
		errorStatus = "franchise_member_not_found"
		errorMsg = "This user does not manage this franchise."

	case errors.Is(err, ErrFranchiseMemberExists):
		status = http.StatusConflict
		errorStatus = "franchise_member_exists"
		errorMsg = "This user already manages this franchise."

	case errors.Is(err, ErrFranchiseUserNotFound):
		status = http.StatusNotFound
		errorStatus = "franchise_user_not_found"
		errorMsg = "No WelloResto account uses this email."

	case errors.Is(err, ErrFranchiseRoleInvalid):
		status = http.StatusBadRequest
		errorStatus = "franchise_role_invalid"
		errorMsg = "The role must be owner or manager."

	case errors.Is(err, ErrFranchiseLastOwner):
		status = http.StatusConflict
		errorStatus = "franchise_last_owner"
		errorMsg = "A franchise must keep at least one owner."

	case errors.Is(err, ErrPlanningShiftSwapStatusInvalid):
		status = http.StatusBadRequest
		errorStatus = "planning_shift_swap_status_invalid"
		errorMsg = "The shift swap request status is invalid."

	case errors.Is(err, ErrPlanningShiftSwapInvalid):
		status = http.StatusBadRequest
		errorStatus = "planning_shift_swap_invalid"
		errorMsg = "The shift swap request is invalid."

	case errors.Is(err, ErrPlanningShiftSwapConflict):
		status = http.StatusConflict
		errorStatus = "planning_shift_swap_conflict"
		errorMsg = "The shift swap would create a scheduling conflict."

	case errors.Is(err, ErrPlanningLaborRuleNotFound):
		status = http.StatusNotFound
		errorStatus = "planning_labor_rule_not_found"
		errorMsg = "Planning labor rule not found"

	case errors.Is(err, ErrPlanningInvalidCountryCode):
		status = http.StatusBadRequest
		errorStatus = "planning_invalid_country_code"
		errorMsg = "The country code is invalid."

	case errors.Is(err, ErrPlanningInvalidDate):
		status = http.StatusBadRequest
		errorStatus = "planning_invalid_date"
		errorMsg = "The date is invalid."

	case errors.Is(err, ErrPlanningInvalidHours):
		status = http.StatusBadRequest
		errorStatus = "planning_invalid_hours"
		errorMsg = "The hours value is invalid."

	case errors.Is(err, ErrMerchantUserNotFound):
		status = http.StatusNotFound
		errorStatus = "merchant_user_not_found"
		errorMsg = "The merchant user link was not found."

	case errors.Is(err, ErrMerchantUserAlreadyLinked):
		status = http.StatusConflict
		errorStatus = "merchant_user_already_linked"
		errorMsg = "The user is already linked to the current merchant."

	case errors.Is(err, ErrMerchantDefaultRoleNotSet):
		status = http.StatusConflict
		errorStatus = "merchant_default_role_not_set"
		errorMsg = "This establishment has no default role configured yet."

	case errors.Is(err, ErrRoleNotFound):
		status = http.StatusNotFound
		errorStatus = "role_not_found"
		errorMsg = "Role not found."

	case errors.Is(err, ErrRoleNameRequired):
		status = http.StatusBadRequest
		errorStatus = "role_name_required"
		errorMsg = "A role name is required."

	case errors.Is(err, ErrRoleVersionRequired):
		status = http.StatusBadRequest
		errorStatus = "role_version_required"
		errorMsg = "The version field is required for this write."

	case errors.Is(err, ErrRolePermissionKeyUnknown):
		status = http.StatusBadRequest
		errorStatus = "role_permission_key_unknown"
		errorMsg = "One or more permission keys are not in the catalog."

	case errors.Is(err, ErrRoleImmutable):
		status = http.StatusConflict
		errorStatus = "role_immutable"
		errorMsg = "The admin role cannot be renamed, archived, or have its permissions changed."

	case errors.Is(err, ErrRoleSelfModification):
		status = http.StatusConflict
		errorStatus = "role_self_modification"
		errorMsg = "You cannot change your own role or the permissions of a role you hold."

	case errors.Is(err, ErrRoleStaffManageRequired):
		status = http.StatusConflict
		errorStatus = "role_staff_manage_required"
		errorMsg = "This would leave the establishment with no active user holding staff.manage."

	case errors.Is(err, ErrRoleIsMerchantDefault):
		status = http.StatusConflict
		errorStatus = "role_is_merchant_default"
		errorMsg = "This role is still the establishment's default role for new accounts."

	case errors.Is(err, ErrOTPMismatch):
		status = http.StatusUnauthorized
		errorStatus = "otp_mismatch"
		errorMsg = "The OTP code provided is not valid. Please try again."

	case errors.Is(err, ErrMFARequired):
		status = http.StatusUnauthorized
		errorStatus = "mfa_required"
		errorMsg = "MFA required, please try login"

	case errors.Is(err, ErrOrderOpen):
		status = http.StatusUnauthorized
		errorStatus = "order_open"
		errorMsg = "cannot permorm this action on an opened order"

	case errors.Is(err, ErrOrderClosed):
		status = http.StatusUnauthorized
		errorStatus = "order_closed"
		errorMsg = "cannot permorm this action on a closed order"

	case errors.Is(err, ErrCourseAlreadyFired):
		status = http.StatusConflict
		errorStatus = "course_already_fired"
		errorMsg = "this course has already been sent to the kitchen"

	case errors.Is(err, ErrUnauthorized):
		status = http.StatusUnauthorized
		errorStatus = "unauthorized"
		errorMsg = "unauthorized"

	case errors.Is(err, ErrNoCashRegisterOpen):
		status = http.StatusConflict
		errorStatus = "no_cash_register_opened"
		errorMsg = "no cash register opened for this device id"

	case errors.Is(err, ErrLinkedDeviceRegisterClosed):
		status = http.StatusConflict
		errorStatus = "linked_device_register_closed"
		errorMsg = "Le registre de caisse doit être ouvert sur l'appareil principal auquel vous êtes lié."

	case errors.Is(err, ErrCircularDeviceLink):
		status = http.StatusConflict
		errorStatus = "circular_device_link"
		errorMsg = "Liaison impossible : cet appareil est le vôtre, ou il est déjà lié au vôtre. Supprimez d'abord la liaison existante sur l'autre appareil."

	case errors.Is(err, ErrPaymentOrderClosed):
		status = http.StatusConflict
		errorStatus = "payment_order_closed"
		errorMsg = "cannot cancel a payment of a closed order"
		userMessage = "Cette commande est close : ce paiement ne peut plus être annulé. Pour rendre l'argent au client, faites un remboursement."

	case errors.Is(err, ErrPaymentRegisterClosed):
		status = http.StatusConflict
		errorStatus = "payment_register_closed"
		errorMsg = "cannot cancel a payment recorded in a closed cash register"
		userMessage = "Ce paiement a été encaissé sur un registre déjà fermé : il ne peut plus être annulé. Clôturez la commande, puis faites un remboursement."

	case errors.Is(err, ErrOrderPaymentRegisterClosed):
		status = http.StatusConflict
		errorStatus = "order_payment_register_closed"
		errorMsg = "cannot cancel an order with a payment recorded in a closed cash register"
		userMessage = "Cette commande ne peut pas être annulée : un de ses paiements a été encaissé sur un registre déjà fermé. Encaissez le solde et clôturez la commande, puis faites un remboursement."

	case errors.Is(err, ErrReopenBookingFeeOrder):
		status = http.StatusConflict
		errorStatus = "reopen_booking_fee_order"
		errorMsg = "cannot reopen the fee order of a booking"
		userMessage = "Cette commande de frais de réservation ne peut pas être rouverte. Pour rendre l'argent au client, faites un remboursement depuis la réservation."

	case errors.Is(err, ErrReopenOrderSealed):
		status = http.StatusConflict
		errorStatus = "reopen_order_sealed"
		errorMsg = "cannot reopen an order whose day is fiscally closed"
		userMessage = "Cette commande ne peut plus être rouverte : sa journée est clôturée. Pour la corriger, faites un remboursement."

	case errors.Is(err, ErrReopenPaymentRegisterClosed):
		status = http.StatusConflict
		errorStatus = "reopen_payment_register_closed"
		errorMsg = "cannot reopen an order with a payment recorded in a closed cash register"
		userMessage = "Cette commande ne peut plus être rouverte : un de ses paiements a été encaissé sur un registre déjà fermé. Pour la corriger, faites un remboursement."

	case errors.Is(err, ErrAccountCustomerRequired):
		status = http.StatusConflict
		errorStatus = "account_customer_required"
		errorMsg = "an identified customer is required to pay with the customer account"
		userMessage = "Associez d'abord un client à la commande pour la régler sur son compte."

	case errors.Is(err, ErrAccountOrderHasOtherCustomer):
		status = http.StatusConflict
		errorStatus = "account_order_has_other_customer"
		errorMsg = "the order already belongs to another customer"
		userMessage = "Cette commande est déjà rattachée à un autre client : réglez-la sur son compte."

	case errors.Is(err, ErrAccountInsufficientBalance):
		status = http.StatusConflict
		errorStatus = "account_insufficient_balance"
		errorMsg = "the customer account balance is insufficient"
		userMessage = "Solde du compte client insuffisant : faites un versement ou réglez le reste avec un autre moyen de paiement."

	case errors.Is(err, ErrAccountRefundExceedsBalance):
		status = http.StatusConflict
		errorStatus = "account_refund_exceeds_balance"
		errorMsg = "refund exceeds the customer account credit"
		userMessage = "Le remboursement dépasse le solde créditeur du client."

	case errors.Is(err, ErrAccountWriteOffExceedsDebt):
		status = http.StatusConflict
		errorStatus = "account_write_off_exceeds_debt"
		errorMsg = "write-off exceeds the customer debt"
		userMessage = "L'abandon de créance dépasse la dette du client."

	case errors.Is(err, ErrAccountInvalidMOP):
		status = http.StatusBadRequest
		errorStatus = "account_invalid_mop"
		errorMsg = "unsupported payment method for a customer account operation"
		userMessage = "Moyen de paiement non accepté : espèces, carte, chèque ou virement."

	case errors.Is(err, ErrAccountInvalidAmount):
		status = http.StatusBadRequest
		errorStatus = "account_invalid_amount"
		errorMsg = "invalid amount"
		userMessage = "Montant invalide."

	case errors.Is(err, ErrAccountCashLimit):
		status = http.StatusBadRequest
		errorStatus = "account_cash_limit"
		errorMsg = "cash deposits are limited to 1000 EUR"
		userMessage = "Un paiement en espèces à un professionnel est limité à 1 000 € : réglez le reste par carte, chèque ou virement."

	case errors.Is(err, ErrAccountCashConfirmationRequired):
		status = http.StatusConflict
		errorStatus = "account_cash_confirmation_required"
		errorMsg = "cash deposits above 1000 EUR require a non-resident confirmation"
		userMessage = "Au-delà de 1 000 € en espèces, confirmez que le client n'a pas son domicile fiscal en France."

	case errors.Is(err, ErrAccountCashNonResidentLimit):
		status = http.StatusBadRequest
		errorStatus = "account_cash_non_resident_limit"
		errorMsg = "cash deposits are limited to 15000 EUR"
		userMessage = "Même pour un client non-résident, un paiement en espèces est limité à 15 000 €."

	case errors.Is(err, ErrAccountCreditBlocked):
		status = http.StatusConflict
		errorStatus = "account_credit_blocked"
		errorMsg = "credit is blocked for this customer"
		userMessage = "L'ardoise est interdite pour ce client : seule son avance peut être utilisée."

	case errors.Is(err, ErrAccountNothingDue):
		status = http.StatusConflict
		errorStatus = "account_nothing_due"
		errorMsg = "the customer owes nothing"
		userMessage = "Ce client n'a rien à régler."

	case errors.Is(err, ErrQRPaymentUnavailable):
		status = http.StatusConflict
		errorStatus = "qr_payment_unavailable"
		errorMsg = "QR code payment requires an active Stripe account"
		userMessage = "Le paiement par QR code demande un compte Stripe actif (paiement en ligne ScanNOrder)."

	case errors.Is(err, ErrQRPaymentInvalidAmount):
		status = http.StatusBadRequest
		errorStatus = "qr_payment_invalid_amount"
		errorMsg = "amount must be at least 0.50 and at most the remaining amount"
		userMessage = "Le montant doit être d'au moins 0,50 € et ne pas dépasser le reste à payer."

	case errors.Is(err, ErrAccountOnlinePaymentUnavailable):
		status = http.StatusConflict
		errorStatus = "account_online_payment_unavailable"
		errorMsg = "online payment requires an active Stripe account"
		userMessage = "Le paiement en ligne demande un compte Stripe actif (paiement en ligne ScanNOrder)."

	case errors.Is(err, ErrAccountNoContact):
		status = http.StatusConflict
		errorStatus = "account_no_contact"
		errorMsg = "the customer has no email or phone"
		userMessage = "Ce client n'a ni email ni téléphone pour le relancer."

	case errors.Is(err, ErrAccountReasonRequired):
		status = http.StatusBadRequest
		errorStatus = "account_reason_required"
		errorMsg = "a reason is required"
		userMessage = "Indiquez le motif de l'opération."

	case errors.Is(err, ErrFiscalPeriodInvalid):
		status = http.StatusBadRequest
		errorStatus = "fiscal_period_invalid"
		errorMsg = "the archive period is invalid"
		userMessage = "Période invalide : choisissez une date de début et une date de fin, sur 31 jours au plus."

	case errors.Is(err, ErrFiscalPeriodNotClosed):
		status = http.StatusConflict
		errorStatus = "fiscal_period_not_closed"
		errorMsg = "every day of the archive period must be fiscally closed"
		userMessage = "Cette période n'est pas entièrement clôturée : une archive ne couvre que des jours clos. Les journées sont clôturées automatiquement chaque nuit."

	case errors.Is(err, ErrFiscalArchiveBusy):
		status = http.StatusConflict
		errorStatus = "fiscal_archive_busy"
		errorMsg = "an archive is already being generated for this merchant"
		userMessage = "Une archive est déjà en cours de génération pour cet établissement. Réessayez dans quelques instants."

	case errors.Is(err, ErrFiscalIntegrityBusy):
		status = http.StatusConflict
		errorStatus = "fiscal_integrity_busy"
		errorMsg = "an integrity check is already running for this merchant"
		userMessage = "Un contrôle d'intégrité est déjà en cours pour cet établissement. Réessayez dans quelques instants."

	case errors.Is(err, ErrAttestationDisabled):
		status = http.StatusConflict
		errorStatus = "attestation_disabled"
		errorMsg = "attestation generation is not open yet"
		userMessage = UserMessage(err)

	case errors.Is(err, ErrAttestationNotConfigured):
		status = http.StatusServiceUnavailable
		errorStatus = "attestation_not_configured"
		errorMsg = "attestation editor configuration or storage is missing"
		userMessage = UserMessage(err)

	case errors.Is(err, ErrAttestationSiretMissing):
		status = http.StatusConflict
		errorStatus = "attestation_siret_missing"
		errorMsg = "the merchant has no SIRET"
		userMessage = UserMessage(err)

	case errors.Is(err, ErrAttestationInvalid):
		status = http.StatusBadRequest
		errorStatus = "attestation_invalid"
		errorMsg = "the attestation request is incomplete or invalid"
		userMessage = UserMessage(err)

	case errors.Is(err, ErrAttestationIntegrity):
		status = http.StatusConflict
		errorStatus = "attestation_integrity_errors"
		errorMsg = "the integrity check of the merchant fiscal data reports errors"
		userMessage = UserMessage(err)

	case errors.Is(err, ErrAttestationBusy):
		status = http.StatusConflict
		errorStatus = "attestation_busy"
		errorMsg = "an attestation is already being generated for this merchant"
		userMessage = UserMessage(err)

	case errors.Is(err, ErrAttestationEmailInvalid):
		status = http.StatusBadRequest
		errorStatus = "attestation_email_invalid"
		errorMsg = "invalid email address"
		userMessage = UserMessage(err)

	case errors.Is(err, ErrRegisterNotEnclosed):
		status = http.StatusConflict
		errorStatus = "register_not_enclosed"
		errorMsg = "the cash register must be validated before it can be exported"
		userMessage = UserMessage(err)

	case errors.Is(err, ErrRegisterExportEmpty):
		status = http.StatusBadRequest
		errorStatus = "register_export_empty"
		errorMsg = "no cash register selected"
		userMessage = UserMessage(err)

	case errors.Is(err, ErrRegisterExportTooMany):
		status = http.StatusBadRequest
		errorStatus = "register_export_too_many"
		errorMsg = "too many cash registers for a single export"
		userMessage = UserMessage(err)

	case errors.Is(err, ErrRegisterExportNoneEligible):
		status = http.StatusConflict
		errorStatus = "register_export_none_eligible"
		errorMsg = "none of the requested cash registers can be exported"
		userMessage = UserMessage(err)

	case errors.Is(err, ErrFiscalArchiveStorage):
		status = http.StatusServiceUnavailable
		errorStatus = "fiscal_archive_storage_unavailable"
		errorMsg = "the archive storage is unavailable"
		userMessage = "Le stockage des archives est momentanément indisponible. Réessayez plus tard."

	case errors.Is(err, ErrCashRegisterStillOpen):
		status = http.StatusConflict
		errorStatus = "cash_register_still_open"
		errorMsg = "cannot perform this action on an opened cash register"

	case errors.Is(err, ErrForbidden):
		status = http.StatusForbidden
		errorStatus = "permission_denied"
		errorMsg = "permission_denied"

	case errors.Is(err, ErrNotFound):
		status = http.StatusNotFound
		errorStatus = "not_found"
		errorMsg = "not_found"

	case errors.Is(err, ErrInvalidInput):
		status = http.StatusBadRequest
		errorStatus = "invalid_input"
		errorMsg = "Invalid input. Please check payloads and path parameters."

	case errors.Is(err, ErrInvalidData):
		status = http.StatusBadRequest
		errorStatus = "error_invalid_data"
		errorMsg = "The request data is invalid."

	case errors.Is(err, ErrValidationError):
		status = http.StatusBadRequest
		errorStatus = "validation_error"
		errorMsg = "The request data is invalid."

	case errors.Is(err, ErrCleaningZoneNameRequired):
		status = http.StatusBadRequest
		errorStatus = "cleaning_zone_name_required"
		errorMsg = "The cleaning zone name is required."

	case errors.Is(err, ErrCleaningSurfaceZoneRequired):
		status = http.StatusBadRequest
		errorStatus = "cleaning_surface_zone_required"
		errorMsg = "A cleaning surface must reference a zone."

	case errors.Is(err, ErrCleaningSurfaceNameRequired):
		status = http.StatusBadRequest
		errorStatus = "cleaning_surface_name_required"
		errorMsg = "The cleaning surface name is required."

	case errors.Is(err, ErrCleaningSurfaceInvalidFrequencyUnit):
		status = http.StatusBadRequest
		errorStatus = "cleaning_surface_invalid_frequency_unit"
		errorMsg = "The cleaning surface frequency unit must be day, week, or month."

	case errors.Is(err, ErrCleaningSurfaceInvalidFrequencyCount):
		status = http.StatusBadRequest
		errorStatus = "cleaning_surface_invalid_frequency_count"
		errorMsg = "The cleaning surface frequency count must be greater than zero."

	case errors.Is(err, ErrCleaningExecutionsRequired):
		status = http.StatusBadRequest
		errorStatus = "cleaning_executions_required"
		errorMsg = "At least one cleaning execution is required."

	case errors.Is(err, ErrCleaningSurfaceReferenceInvalid):
		status = http.StatusBadRequest
		errorStatus = "cleaning_surface_reference_invalid"
		errorMsg = "One or more cleaning surface references are invalid."

	case errors.Is(err, ErrDuplicateCleaningSurfaceExecution):
		status = http.StatusBadRequest
		errorStatus = "duplicate_cleaning_surface_execution"
		errorMsg = "A cleaning surface cannot be submitted more than once in the same session."

	case errors.Is(err, ErrCleaningSurfaceInactive):
		status = http.StatusUnprocessableEntity
		errorStatus = "cleaning_surface_inactive"
		errorMsg = "Cleaning session cannot be created with an inactive surface."

	case errors.Is(err, ErrCleaningPhotoRequired):
		status = http.StatusUnprocessableEntity
		errorStatus = "cleaning_photo_required"
		errorMsg = "A photo is required when the cleaning_photo setting is enabled."

	case errors.Is(err, ErrTemperatureFailurePhotoRequired):
		status = http.StatusUnprocessableEntity
		errorStatus = "temperature_failure_photo_required"
		errorMsg = "A photo is required for an out-of-range temperature reading."

	case errors.Is(err, ErrGoodsReceiptSupplierRequired):
		status = http.StatusBadRequest
		errorStatus = "goods_receipt_supplier_required"
		errorMsg = "The supplier field is required."

	case errors.Is(err, ErrGoodsReceiptProductTypeRequired):
		status = http.StatusBadRequest
		errorStatus = "goods_receipt_product_type_required"
		errorMsg = "The product type field is required."

	case errors.Is(err, ErrGoodsReceiptBatchNumberRequired):
		status = http.StatusBadRequest
		errorStatus = "goods_receipt_batch_number_required"
		errorMsg = "The batch number field is required."

	case errors.Is(err, ErrReceptionControlSampleRequired):
		status = http.StatusUnprocessableEntity
		errorStatus = "reception_control_sample_required"
		errorMsg = "A control sample is required by the current HACCP settings."

	case errors.Is(err, ErrReceptionNonConformitiesRequired):
		status = http.StatusUnprocessableEntity
		errorStatus = "reception_non_conformities_required"
		errorMsg = "At least one non-conformity is required by the current HACCP settings."

	case errors.Is(err, ErrReceptionInvoiceRequired):
		status = http.StatusUnprocessableEntity
		errorStatus = "reception_invoice_required"
		errorMsg = "An invoice photo is required by the current HACCP settings."

	case errors.Is(err, ErrUploadFileTooLargeOrInvalid):
		status = http.StatusBadRequest
		errorStatus = "upload_file_too_large_or_invalid"
		errorMsg = "The uploaded file is too large or invalid."

	case errors.Is(err, ErrUploadFileMissing):
		status = http.StatusBadRequest
		errorStatus = "upload_file_missing"
		errorMsg = "The file field is required."

	case errors.Is(err, ErrInvalidImageType):
		status = http.StatusBadRequest
		errorStatus = "invalid_image_type"
		errorMsg = "The uploaded image type is not supported."

	case errors.Is(err, ErrTraceabilityPhotosRequired):
		status = http.StatusBadRequest
		errorStatus = "traceability_photos_required"
		errorMsg = "At least one photo is required."

	case errors.Is(err, ErrTraceabilityTooManyPhotos):
		status = http.StatusBadRequest
		errorStatus = "traceability_too_many_photos"
		errorMsg = "A maximum of 10 photos is allowed per submission."

	case errors.Is(err, ErrInvalidInputPasswordTooShort):
		status = http.StatusBadRequest
		errorStatus = "password_too_short"
		errorMsg = "Le mot de passe doit faire au minimum 8 charactères"

	case errors.Is(err, ErrCannotDisableExternalPayments):
		status = http.StatusUnavailableForLegalReasons
		errorStatus = "cannot_disable_external_payments"
		errorMsg = "Cannot disable external payments"

	case errors.Is(err, ErrUserNotFound):
		status = http.StatusNotFound
		errorStatus = "user_not_found"
		errorMsg = "User not found"

	case errors.Is(err, ErrAccountDisabled):
		status = http.StatusForbidden
		errorStatus = "account_disabled"
		errorMsg = "User account disabled"

	case errors.Is(err, ErrNoActiveMerchant):
		status = http.StatusForbidden
		errorStatus = "no_active_merchant"
		errorMsg = "This account is not linked to any active establishment."

	case errors.Is(err, ErrUserNotAllowed):
		status = http.StatusForbidden
		errorStatus = "user_not_allowed"
		errorMsg = "User not allowed to perform this action"

	case errors.Is(err, ErrCartEmpty):
		status = http.StatusUnauthorized
		errorStatus = "cart_is_empty"
		errorMsg = "Cart is empty"

	case errors.Is(err, ErrRewardUnavailable):
		status = http.StatusConflict
		errorStatus = "reward_unavailable"
		errorMsg = "A loyalty reward of this order has just been used by another order."
		userMessage = "Une récompense de fidélité de cette commande vient d'être utilisée sur une autre commande. Recalculez la commande."

	case errors.Is(err, ErrRefoundMustBeGreaterThanZero):
		status = http.StatusBadRequest
		errorStatus = "refund_amount_must_be_greater_than_zero"
		errorMsg = "Refund amount must be greater than zero"

	case errors.Is(err, ErrReceiptNotFound):
		status = http.StatusNotFound
		errorStatus = "receipt_not_found"
		errorMsg = "Receipt not found"

	case errors.Is(err, ErrDeviceIDMissing):
		status = http.StatusBadRequest
		errorStatus = "device_id_missing"
		errorMsg = "Device ID missing"

	case errors.Is(err, ErrMOPMissing):
		status = http.StatusBadRequest
		errorStatus = "mop_missing"
		errorMsg = "Mean of payment missing"

	case errors.Is(err, ErrRefoundMustBeLowerThanOriginalReceipt):
		status = http.StatusBadRequest
		errorStatus = "refund_amount_must_be_lower_than_original_receipt"
		errorMsg = "Refund amount must be lower than original receipt"

	case errors.Is(err, ErrOrdersStillOpened):
		status = http.StatusUnauthorized
		errorStatus = "orders_still_opened"
		errorMsg = "Some orders created with this cash register are still opened"

	case errors.Is(err, ErrKioskEnrollmentCodeInvalid):
		status = http.StatusUnauthorized
		errorStatus = "kiosk_enrollment_code_invalid"
		errorMsg = "The enrollment code is invalid."

	case errors.Is(err, ErrKioskEnrollmentCodeExpired):
		status = http.StatusUnauthorized
		errorStatus = "kiosk_enrollment_code_expired"
		errorMsg = "The enrollment code has expired."

	case errors.Is(err, ErrKioskEnrollmentCodeUsed):
		status = http.StatusUnauthorized
		errorStatus = "kiosk_enrollment_code_used"
		errorMsg = "The enrollment code has already been used."

	case errors.Is(err, ErrKioskMaxKiosksReached):
		status = http.StatusForbidden
		errorStatus = "kiosk_max_kiosks_reached"
		errorMsg = "The maximum number of active kiosks for this merchant has been reached."

	case errors.Is(err, ErrKioskDeviceTokenInvalid):
		status = http.StatusUnauthorized
		errorStatus = "kiosk_device_token_invalid"
		errorMsg = "The kiosk device token is invalid or expired."

	case errors.Is(err, ErrKioskRevoked):
		status = http.StatusForbidden
		errorStatus = "kiosk_revoked"
		errorMsg = "This kiosk has been revoked."

	case errors.Is(err, ErrKioskNotFound):
		status = http.StatusNotFound
		errorStatus = "kiosk_not_found"
		errorMsg = "Kiosk not found."

	case errors.Is(err, ErrKioskReclaimPinRequired):
		status = http.StatusUnauthorized
		errorStatus = "kiosk_reclaim_pin_required"
		errorMsg = "Admin PIN required to reclaim this kiosk."

	// ---- Module CDS (écran d'affichage client) ----

	case errors.Is(err, ErrCDSEnrollmentCodeInvalid):
		status = http.StatusUnauthorized
		errorStatus = "cds_enrollment_code_invalid"
		errorMsg = "The enrollment code is invalid."

	case errors.Is(err, ErrCDSEnrollmentCodeExpired):
		status = http.StatusUnauthorized
		errorStatus = "cds_enrollment_code_expired"
		errorMsg = "The enrollment code has expired."

	case errors.Is(err, ErrCDSEnrollmentCodeUsed):
		status = http.StatusUnauthorized
		errorStatus = "cds_enrollment_code_used"
		errorMsg = "The enrollment code has already been used."

	case errors.Is(err, ErrCDSMaxDisplaysReached):
		status = http.StatusForbidden
		errorStatus = "cds_max_displays_reached"
		errorMsg = "The maximum number of customer displays has been reached. Revoke an existing display to add a new one."

	case errors.Is(err, ErrCDSDeviceTokenInvalid):
		status = http.StatusUnauthorized
		errorStatus = "cds_device_token_invalid"
		errorMsg = "The display device token is invalid or expired."

	case errors.Is(err, ErrCDSRevoked):
		status = http.StatusForbidden
		errorStatus = "cds_revoked"
		errorMsg = "This customer display has been revoked."

	case errors.Is(err, ErrCDSNotFound):
		status = http.StatusNotFound
		errorStatus = "cds_not_found"
		errorMsg = "Customer display not found."

	case errors.Is(err, ErrCDSNameInvalid):
		status = http.StatusBadRequest
		errorStatus = "cds_name_invalid"
		errorMsg = "The display name must be between 1 and 100 characters."

	case errors.Is(err, ErrCDSSettingsInvalid):
		status = http.StatusBadRequest
		errorStatus = "cds_settings_invalid"
		errorMsg = "The display settings payload is invalid."

	case errors.Is(err, ErrCDSMediaNotFound):
		status = http.StatusNotFound
		errorStatus = "cds_media_not_found"
		errorMsg = "Media item not found."

	case errors.Is(err, ErrCDSMediaInvalid):
		status = http.StatusBadRequest
		errorStatus = "cds_media_invalid"
		errorMsg = "The media item payload is invalid."

	case errors.Is(err, ErrKioskProductNotFound):
		status = http.StatusNotFound
		errorStatus = "kiosk_product_not_found"
		errorMsg = "Product not found."

	case errors.Is(err, ErrKioskProductUnavailable):
		status = http.StatusUnprocessableEntity
		errorStatus = "kiosk_product_unavailable"
		errorMsg = "One or more products are not available on this kiosk."

	case errors.Is(err, ErrKioskFulfillmentTypeInvalid):
		status = http.StatusBadRequest
		errorStatus = "kiosk_fulfillment_type_invalid"
		errorMsg = "fulfillment_type must be DINE_IN or TAKE_AWAY."

	case errors.Is(err, ErrKioskFulfillmentTypeDisabled):
		status = http.StatusUnprocessableEntity
		errorStatus = "kiosk_fulfillment_type_disabled"
		errorMsg = "This fulfillment type is disabled for this merchant."

	case errors.Is(err, ErrKioskPayAtCounterDisabled):
		status = http.StatusUnprocessableEntity
		errorStatus = "kiosk_pay_at_counter_disabled"
		errorMsg = "Pay-at-counter is disabled for this merchant."

	case errors.Is(err, ErrKioskOrderNotFound):
		status = http.StatusNotFound
		errorStatus = "kiosk_order_not_found"
		errorMsg = "Order not found."

	case errors.Is(err, ErrKioskOrderNotCancellable):
		status = http.StatusConflict
		errorStatus = "kiosk_order_not_cancellable"
		errorMsg = "This order can no longer be cancelled."

	case errors.Is(err, ErrKioskEnrollmentCodeNotFound):
		status = http.StatusNotFound
		errorStatus = "kiosk_enrollment_code_not_found"
		errorMsg = "Enrollment code not found or expired."

	case errors.Is(err, ErrKioskEnrollmentCodeAlreadyUsed):
		status = http.StatusConflict
		errorStatus = "kiosk_enrollment_code_already_used"
		errorMsg = "This enrollment code has already been used."

	case errors.Is(err, ErrKioskInvalidColor):
		status = http.StatusBadRequest
		errorStatus = "kiosk_invalid_color"
		errorMsg = "primary_color must be null or a valid hex color (#RRGGBB)."

	case errors.Is(err, ErrKioskMediaNotFound):
		status = http.StatusNotFound
		errorStatus = "kiosk_media_not_found"
		errorMsg = "Marketing media not found."

	case errors.Is(err, ErrKioskMediaInvalid):
		status = http.StatusBadRequest
		errorStatus = "kiosk_media_invalid"
		errorMsg = "The marketing media payload is invalid."

	case errors.Is(err, ErrKioskMediaLimitReached):
		status = http.StatusConflict
		errorStatus = "kiosk_media_limit_reached"
		errorMsg = "The maximum number of marketing media has been reached. Delete one to add another."

	case errors.Is(err, ErrKioskSettingsInvalid):
		status = http.StatusBadRequest
		errorStatus = "kiosk_settings_invalid"
		errorMsg = "The kiosk settings payload is invalid."

	case errors.Is(err, ErrKioskNameInvalid):
		status = http.StatusBadRequest
		errorStatus = "kiosk_name_invalid"
		errorMsg = "name is required and must be at most 100 characters."

	case errors.Is(err, ErrKioskAdminPinInvalid):
		status = http.StatusUnauthorized
		errorStatus = "kiosk_admin_pin_invalid"
		errorMsg = "The admin PIN is invalid."

	case errors.Is(err, ErrKioskAdminPinNotConfigured):
		status = http.StatusNotFound
		errorStatus = "kiosk_admin_pin_not_configured"
		errorMsg = "This kiosk has no admin PIN configured yet. Regenerate one via POST .../regenerate-admin-pin."

	case errors.Is(err, ErrKioskCardPaymentDisabled):
		status = http.StatusForbidden
		errorStatus = "kiosk_card_payment_disabled"
		errorMsg = "Card payment is disabled for this merchant's kiosks."

	case errors.Is(err, ErrKioskCardPaymentToggleUnavailable):
		status = http.StatusForbidden
		errorStatus = "kiosk_card_payment_toggle_unavailable"
		errorMsg = "Opening/closing kiosk card payment from the POS is not enabled for this merchant."

	case errors.Is(err, ErrKioskCardPaymentLockedOpen):
		status = http.StatusConflict
		errorStatus = "kiosk_card_payment_locked_open"
		errorMsg = "Card payment cannot be closed while pay-at-counter is disabled: kiosks would have no payment method left."

	case errors.Is(err, ErrKioskPaymentMethodInvalid):
		status = http.StatusBadRequest
		errorStatus = "kiosk_payment_method_invalid"
		errorMsg = "payment_method must be either \"card\" or \"pay_at_counter\"."

	case errors.Is(err, ErrKioskOrderNotCardPending):
		status = http.StatusConflict
		errorStatus = "kiosk_order_not_card_pending"
		errorMsg = "This order is not awaiting a card payment (pending_card_payment)."

	case errors.Is(err, ErrKioskAmountMismatch):
		status = http.StatusBadRequest
		errorStatus = "kiosk_amount_mismatch"
		errorMsg = "amount_cents does not match the order total."

	case errors.Is(err, ErrKioskTerminalNotConfigured):
		status = http.StatusFailedDependency
		errorStatus = "kiosk_terminal_not_configured"
		errorMsg = "No Stripe connected account is configured for this merchant."

	case errors.Is(err, ErrKioskTerminalPaymentConflict):
		status = http.StatusConflict
		errorStatus = "kiosk_terminal_payment_conflict"
		errorMsg = "A payment intent for this order has already succeeded or is being confirmed. Re-check the order status instead of retrying."

	case errors.Is(err, ErrKioskTerminalLocationNotConfigured):
		status = http.StatusFailedDependency
		errorStatus = "kiosk_terminal_location_not_configured"
		errorMsg = "No Stripe Terminal location is configured for this merchant."

	case errors.Is(err, ErrKioskTerminalReaderNotFound):
		status = http.StatusNotFound
		errorStatus = "kiosk_terminal_reader_not_found"
		errorMsg = "This reader does not exist on the merchant's connected Stripe account."

	case errors.Is(err, ErrKioskTerminalReaderLocationMismatch):
		status = http.StatusBadRequest
		errorStatus = "kiosk_terminal_reader_location_mismatch"
		errorMsg = "This reader belongs to a different Stripe Terminal location."

	case errors.Is(err, ErrKioskTerminalReaderNotPaired):
		status = http.StatusFailedDependency
		errorStatus = "kiosk_terminal_reader_not_paired"
		errorMsg = "No card reader is paired with this kiosk. Pair one via PUT /kiosk/terminal/reader."

	case errors.Is(err, ErrKioskTerminalReaderOffline):
		status = http.StatusFailedDependency
		errorStatus = "kiosk_terminal_reader_offline"
		errorMsg = "The paired card reader is offline or unreachable."

	case errors.Is(err, ErrKioskTerminalReaderBusy):
		status = http.StatusConflict
		errorStatus = "kiosk_terminal_reader_busy"
		errorMsg = "The card reader is busy with another action."

	case errors.Is(err, ErrKioskTerminalReaderAlreadyPaired):
		status = http.StatusConflict
		errorStatus = "kiosk_terminal_reader_already_paired"
		errorMsg = "This reader is already paired with another kiosk."

	case errors.Is(err, ErrKioskTerminalPaymentNotFound):
		status = http.StatusNotFound
		errorStatus = "kiosk_terminal_payment_not_found"
		errorMsg = "No payment intent exists yet for this order. Call POST /kiosk/terminal/payment first."

	case errors.Is(err, ErrKioskTerminalTestHelperUnavailable):
		status = http.StatusNotFound
		errorStatus = "kiosk_terminal_test_helper_unavailable"
		errorMsg = "This endpoint is only available when Stripe is configured with a test-mode API key."

	case errors.Is(err, ErrInvoiceInvalidEmail):
		status = http.StatusBadRequest
		errorStatus = "invoice_invalid_email"
		errorMsg = "The provided email address is missing or invalid."

	case errors.Is(err, ErrInvoiceCustomerNotFound):
		status = http.StatusNotFound
		errorStatus = "invoice_customer_not_found"
		errorMsg = "The provided customer_id does not match any customer for this merchant."

	case errors.Is(err, ErrInvoiceAttachmentTooLarge):
		status = http.StatusBadGateway
		errorStatus = "invoice_attachment_too_large"
		errorMsg = "The generated invoice PDF exceeds Brevo's attachment size limit."

	case errors.Is(err, ErrInvalidTableGeometry):
		status = http.StatusUnprocessableEntity
		errorStatus = "invalid_table_geometry"
		errorMsg = "Table properties are out of bounds (x/y 0-1000, width/height 40-300, angle 0-359, seats >= 1, shape circle|square|rectangle|oval). See \"details\" for the offending tables."

	case errors.Is(err, ErrFloorNotEmpty):
		status = http.StatusConflict
		errorStatus = "floor_not_empty"
		errorMsg = "The floor still has active tables attached. Move or delete them first."

	case errors.Is(err, ErrFloorNotFound):
		status = http.StatusNotFound
		errorStatus = "floor_not_found"
		errorMsg = "The requested floor does not exist for this merchant."

	case errors.Is(err, ErrInvalidObstacleGeometry):
		status = http.StatusUnprocessableEntity
		errorStatus = "invalid_obstacle_geometry"
		errorMsg = "Obstacle properties are out of bounds (x/y 0-1000, width/height 10-1000, angle 0-359, direction only for type=door)."

	case errors.Is(err, ErrInvalidPlanPayload):
		status = http.StatusUnprocessableEntity
		errorStatus = "invalid_plan_payload"
		errorMsg = "The floor plan payload is invalid (temporary ids must start with tmp_ and be unique, references must resolve, no entity may be both updated and deleted)."

	case errors.Is(err, ErrPlanRevisionConflict):
		status = http.StatusConflict
		errorStatus = "plan_revision_conflict"
		errorMsg = "The floor plan was published by someone else since your draft was loaded. Reload the plan and reapply your changes."

	case errors.Is(err, ErrInvalidAreaGeometry):
		status = http.StatusUnprocessableEntity
		errorStatus = "invalid_area_geometry"
		errorMsg = "Area properties are invalid (name 1-50 chars, stroke_color/color must be hex #RRGGBB[AA], points >= 3, angle 0-359)."

	case errors.Is(err, ErrInvalidBookingWindow):
		status = http.StatusBadRequest
		errorStatus = "invalid_booking_window"
		errorMsg = "booking_date_from and booking_date_to must both be provided as RFC3339 timestamps, with booking_date_from before booking_date_to."

	case errors.Is(err, ErrInvalidTimelineRange):
		status = http.StatusBadRequest
		errorStatus = "invalid_timeline_range"
		errorMsg = "range_from and range_to must both be provided as 'YYYY-MM-DD HH:MM:SS' UTC, with range_from before range_to and a span of at most 48 hours."

	case errors.Is(err, ErrTableConflict):
		status = http.StatusConflict
		errorStatus = "table_conflict"
		errorMsg = "One or more requested tables are already booked on an overlapping time slot."

	case errors.Is(err, ErrSlotUnavailable):
		status = http.StatusConflict
		errorStatus = "slot_unavailable"
		errorMsg = "The requested slot no longer has enough remaining capacity."

	case errors.Is(err, ErrWaitlistDisabled):
		status = http.StatusUnprocessableEntity
		errorStatus = "waitlist_disabled"
		errorMsg = "The waitlist is not enabled for this merchant."

	case errors.Is(err, ErrWaitlistFull):
		status = http.StatusConflict
		errorStatus = "waitlist_full"
		errorMsg = "The waitlist has reached its maximum size."

	case errors.Is(err, ErrProductNameAlreadyExists):
		status = http.StatusConflict
		errorStatus = "product_name_already_exists"
		errorMsg = "A product with this name already exists."

	case errors.Is(err, ErrComponentNameAlreadyExists):
		status = http.StatusConflict
		errorStatus = "component_name_already_exists"
		errorMsg = "An ingredient with this name already exists."

	case errors.Is(err, ErrAttributeNameAlreadyExists):
		status = http.StatusConflict
		errorStatus = "attribute_name_already_exists"
		errorMsg = "A configuration attribute with this name already exists."

	case errors.Is(err, ErrProductNameAlreadyExistsWithRetry):
		status = http.StatusConflict
		errorStatus = "product_name_already_exists_with_retry"
		errorMsg = "A product with this name already exists. Submit the same request again to confirm and create it anyway."

	case errors.Is(err, ErrComponentNameAlreadyExistsWithRetry):
		status = http.StatusConflict
		errorStatus = "component_name_already_exists_with_retry"
		errorMsg = "An ingredient with this name already exists. Submit the same request again to confirm and create it anyway."

	case errors.Is(err, ErrAttributeNameAlreadyExistsWithRetry):
		status = http.StatusConflict
		errorStatus = "attribute_name_already_exists_with_retry"
		errorMsg = "A configuration attribute with this name already exists. Submit the same request again to confirm and create it anyway."

	case errors.Is(err, ErrEmailAlreadyUsed):
		status = http.StatusConflict
		errorStatus = "email_already_used"
		errorMsg = "An account with this email already exists."

	case errors.Is(err, ErrInvalidSIRETFormat):
		status = http.StatusBadRequest
		errorStatus = "invalid_siret_format"
		errorMsg = "SIRET must be 14 digits and pass the Luhn checksum."

	case errors.Is(err, ErrInvalidPresetCode):
		status = http.StatusBadRequest
		errorStatus = "invalid_preset_code"
		errorMsg = "preset_code does not match any active merchant preset."

	case errors.Is(err, ErrIdempotencyKeyRequired):
		status = http.StatusBadRequest
		errorStatus = "idempotency_key_required"
		errorMsg = "The Idempotency-Key header is required."

	case errors.Is(err, ErrSignupInProgress):
		status = http.StatusConflict
		errorStatus = "signup_in_progress"
		errorMsg = "A signup with this Idempotency-Key is already being processed."

	case errors.Is(err, ErrSIRETAlreadyRegistered):
		status = http.StatusConflict
		errorStatus = "siret_already_registered"
		errorMsg = "Cet établissement semble déjà enregistré. Contactez-nous pour être rattaché."

	case errors.Is(err, ErrInvalidGoogleToken):
		status = http.StatusUnauthorized
		errorStatus = "invalid_google_token"
		errorMsg = "The Google id_token could not be verified."

	case errors.Is(err, ErrGoogleEmailNotVerified):
		status = http.StatusForbidden
		errorStatus = "google_email_not_verified"
		errorMsg = "This Google account's email is not verified."

	case errors.Is(err, ErrOnboardingTaskNotSkippable):
		status = http.StatusBadRequest
		errorStatus = "onboarding_task_not_skippable"
		errorMsg = "Only the 'team' and 'logo' onboarding tasks can be skipped."

	case errors.Is(err, ErrOnboardingSkipReasonRequired):
		status = http.StatusBadRequest
		errorStatus = "onboarding_skip_reason_required"
		errorMsg = "A reason is required to skip an onboarding task."

	case errors.Is(err, ErrOnboardingTaskAlreadyDone):
		status = http.StatusConflict
		errorStatus = "onboarding_task_already_done"
		errorMsg = "This onboarding task is already done and cannot be skipped."

	case errors.Is(err, ErrCompanyResolveInvalidInput):
		status = http.StatusBadRequest
		errorStatus = "company_resolve_invalid_input"
		errorMsg = "name, postal_code and city are required."

	case errors.Is(err, ErrRateLimited):
		status = http.StatusTooManyRequests
		errorStatus = "rate_limited"
		errorMsg = "Too many requests. Please try again later."

	case errors.Is(err, ErrContextNotFound):
		status = http.StatusNotFound
		errorStatus = "signup_context_not_found"
		errorMsg = "This signup context does not exist or has expired."

	case errors.Is(err, ErrGoogleAccountNotFound):
		status = http.StatusNotFound
		errorStatus = "google_account_not_found"
		errorMsg = "No account matches this Google identity. Use POST /v1/signup with provider \"google\" to create one."

	case errors.Is(err, ErrGoogleAccountHasPassword):
		status = http.StatusConflict
		errorStatus = "google_account_has_password"
		errorMsg = "This email already has a password-based account. Log in with your password, then link Google from settings."

	case errors.Is(err, ErrGoogleAccountLinkedElsewhere):
		status = http.StatusConflict
		errorStatus = "google_account_linked_elsewhere"
		errorMsg = "This Google account is already linked to another Wello Resto account."

	case errors.Is(err, ErrGoogleAlreadyLinked):
		status = http.StatusConflict
		errorStatus = "google_already_linked"
		errorMsg = "A different Google account is already linked to this account. Unlink it first."

	case errors.Is(err, ErrGoogleUnlinkRequiresPassword):
		status = http.StatusConflict
		errorStatus = "google_unlink_requires_password"
		errorMsg = "This account has no password: unlinking Google would leave it without any way to log in."

	case errors.Is(err, ErrUnknownPackageID):
		status = http.StatusBadRequest
		errorStatus = "unknown_package_id"
		errorMsg = "package_id does not match any known package."

	case errors.Is(err, ErrInvalidSubscriptionItemKind):
		status = http.StatusBadRequest
		errorStatus = "invalid_subscription_item_kind"
		errorMsg = "kind must be one of: plan, module, metered."

	case errors.Is(err, ErrInvalidSubscriptionItemCode):
		status = http.StatusBadRequest
		errorStatus = "invalid_subscription_item_code"
		errorMsg = "code does not match any known subscription item code."

	case errors.Is(err, ErrSubscriptionNotFound):
		status = http.StatusNotFound
		errorStatus = "subscription_not_found"
		errorMsg = "This merchant has no subscription."

	case errors.Is(err, ErrSubscriptionItemPriceUnavailable):
		// LOT B PRÉALABLE P1 : 501 se confondait avec "non implémenté" côté
		// appelant — ce cas est un état métier attendu (kiosk/sms n'ont pas
		// encore de prix dans pricing_catalog), pas un endpoint manquant.
		status = http.StatusConflict
		errorStatus = "pricing_unavailable_for_code"
		errorMsg = "This subscription item code has no usable price in the pricing catalog yet."

	case errors.Is(err, ErrInvalidOverrideKind):
		status = http.StatusBadRequest
		errorStatus = "invalid_override_kind"
		errorMsg = "kind must be one of: module, price, kiosk_quota."

	case errors.Is(err, ErrInvalidOverrideReason):
		status = http.StatusBadRequest
		errorStatus = "invalid_override_reason"
		errorMsg = "reason must be one of: commercial, test, partenaire, migration, geste."

	case errors.Is(err, ErrOverrideTargetUnsupported):
		status = http.StatusBadRequest
		errorStatus = "override_target_unsupported"
		errorMsg = "target is not a supported value for this override kind."

	case errors.Is(err, ErrOverrideNotFound):
		status = http.StatusNotFound
		errorStatus = "override_not_found"
		errorMsg = "This override does not exist or was already revoked."

	case errors.Is(err, ErrBillingCustomerNotFound):
		status = http.StatusNotFound
		errorStatus = "billing_customer_not_found"
		errorMsg = "The other merchant has no platform billing customer yet."

	case errors.Is(err, ErrBillingCustomerHasInvoices):
		status = http.StatusConflict
		errorStatus = "billing_customer_has_invoices"
		errorMsg = "This merchant already has invoices on its own Stripe customer — retroactive merging is not supported."

	case errors.Is(err, ErrCashRegisterNotActivated):
		status = http.StatusForbidden
		errorStatus = "cash_register_not_activated"
		errorMsg = "Votre caisse n'est pas encore activée. Rendez-vous dans votre espace de gestion."

	case errors.Is(err, ErrStripeCatalogPriceMissing):
		status = http.StatusConflict
		errorStatus = "stripe_catalog_price_missing"
		errorMsg = "This subscription item has no real Stripe price yet — run cmd/ensure_stripe_prices."

	case errors.Is(err, ErrAnnualStripeSubscriptionNotSupported):
		status = http.StatusConflict
		errorStatus = "annual_stripe_subscription_not_supported"
		errorMsg = "Annual billing is not yet wired to a real Stripe subscription."

	default:
		// Pour les erreurs inconnues, on peut logguer l'erreur réelle ici
		errorStatus = err.Error()
	}

	// The client only ever sees errorMsg/errorStatus (canned, safe to expose).
	// The server log additionally carries err.Error() when it differs — e.g. a
	// sentinel wrapped with fmt.Errorf("%w: which field", ErrInvalidInput) —
	// so we can tell which validation failed without leaking that detail to callers.
	logMsg := "error " + strconv.Itoa(status) + " " + module + "." + fnName + ": " + errorMsg + " - " + errorStatus
	if detail := err.Error(); detail != errorStatus {
		logMsg += " (" + detail + ")"
	}
	logger.FromContext(context.Background()).Warn(logMsg)

	data := map[string]interface{}{"status": errorStatus, "message": errorMsg, "error": errorMsg}
	// Détail des validations (DetailedError) : quelle entité, quel champ, quelle
	// valeur — pour corriger sans deviner parmi des dizaines de tables.
	if details := ErrorDetails(err); len(details) > 0 {
		data["details"] = details
	}
	if userMessage == "" {
		SendJSON(w, status, module, fnName, data)
		return
	}
	data["message"] = userMessage
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		HandlerDefaultResponse
		Message string `json:"message"`
	}{HandlerDefaultResponse{ID: module + "." + fnName, Data: data}, userMessage})
}

// attestationMessages : messages en français des refus de l'attestation
// (conformité caisse lot F), posés au premier niveau de la réponse et repris
// par GET /accounting/attestations (raison d'indisponibilité).
var attestationMessages = map[error]string{
	ErrAttestationDisabled:      "La génération d'attestation n'est pas encore ouverte : elle le sera après la mise en production de la version attestée du logiciel.",
	ErrAttestationNotConfigured: "L'attestation n'est pas disponible pour le moment (configuration de l'éditeur incomplète). Contactez le support WelloResto.",
	ErrAttestationSiretMissing:  "Renseignez le SIRET de l'établissement dans ses paramètres avant de générer l'attestation.",
	ErrAttestationInvalid:       "Informations incomplètes : indiquez le nom du représentant légal, la raison sociale, la ville et des dates valides (début d'utilisation après l'acquisition, aucune date future), puis cochez la certification.",
	ErrAttestationIntegrity:     "Le contrôle d'intégrité de vos données fiscales relève des erreurs : l'attestation ne peut pas être générée. Contactez le support WelloResto.",
	ErrAttestationBusy:          "Une attestation est déjà en cours de génération pour cet établissement. Réessayez dans quelques instants.",
	ErrAttestationEmailInvalid:  "Adresse e-mail invalide.",
}

// registerExportMessages : messages en français des refus de l'export PDF des
// registres de caisse (le plafond est RegisterExportMax, côté accounting).
var registerExportMessages = map[error]string{
	ErrRegisterNotEnclosed:        "Ce registre doit être clôturé et validé avant de pouvoir être exporté.",
	ErrRegisterExportEmpty:        "Sélectionnez au moins un registre à exporter.",
	ErrRegisterExportTooMany:      "Trop de registres pour un seul export (100 au maximum) : réduisez la période ou la sélection.",
	ErrRegisterExportNoneEligible: "Aucun des registres demandés ne peut être exporté : un registre doit être clôturé et validé.",
}

// UserMessage renvoie le message en français d'un refus connu, vide sinon.
func UserMessage(err error) string {
	for _, messages := range []map[error]string{attestationMessages, registerExportMessages} {
		for e, msg := range messages {
			if errors.Is(err, e) {
				return msg
			}
		}
	}
	return ""
}
