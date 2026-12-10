// Package loyaltymessages envoie aux clients d'un établissement les messages
// de son programme de fidélité (docs/fidelite-parcours-et-cadeaux.md §11) :
//
//   - l'annonce « une récompense vous attend », quand une récompense est émise
//     (programme, parcours ou cadeau de l'équipe) ;
//   - le rappel avant la date de fin d'une récompense non utilisée.
//
// Règles :
//   - coupé tant que l'établissement ne l'a pas activé (merchant_loyalty_settings) ;
//   - seulement aux clients consentants (advertising_consent, D10), fiches
//     Wello Resto (jamais une fiche Uber Eats ou Deliveroo) ;
//   - SMS si l'établissement l'a activé (réglage de la fidélité ET SMS de
//     l'établissement) et que le client a un mobile, sinon e-mail ;
//   - un message par client et par passage, qui regroupe ses récompenses ;
//   - du lundi au samedi, de SendFromHour à SendUntilHour, heure de
//     l'établissement (règle des opérateurs pour le SMS commercial) ;
//   - rappel : au plus un message de fidélité par client et par établissement
//     tous les FrequencyCap ; jamais pour une récompense de moins de
//     ReminderMinAge ;
//   - annonce : seulement pour une récompense de moins de AnnouncementWindow
//     (pas d'envoi de l'historique au déploiement) ;
//   - chaque e-mail porte un lien « ne plus recevoir » qui retire le
//     consentement de la fiche du client chez cet établissement ; le SMS n'a
//     pas de lien (choix de l'éditeur, docs §11.1).
package loyaltymessages

import (
	"errors"
	"time"
)

const (
	KindAnnouncement = "announcement"
	KindReminder     = "reminder"

	ChannelSMS   = "sms"
	ChannelEmail = "email"

	StatusPending          = "pending"
	StatusSent             = "sent"
	StatusFailed           = "failed"
	StatusSkippedNoConsent = "skipped_no_consent"
	StatusSkippedNoContact = "skipped_no_contact"

	// AnnouncementWindow : une récompense plus ancienne n'est jamais annoncée.
	AnnouncementWindow = 48 * time.Hour
	// ReminderMinAge : pas de rappel pour une récompense émise depuis moins
	// longtemps (le client vient d'en être informé).
	ReminderMinAge = 48 * time.Hour
	// FrequencyCap : un rappel attend tant qu'un message de fidélité a été
	// envoyé au client par l'établissement depuis moins longtemps (P6 de
	// docs/campagnes-marketing.md).
	FrequencyCap = 7 * 24 * time.Hour
	// SendFromHour / SendUntilHour : plage d'envoi, heure de l'établissement,
	// du lundi au samedi.
	SendFromHour  = 9
	SendUntilHour = 20

	DefaultReminderDays = 7
	MinReminderDays     = 1
	MaxReminderDays     = 30

	batchSize = 300
)

var (
	// ErrNotConfigured : aucun moyen d'envoi (ni SMS, ni e-mail avec l'adresse
	// publique ScanNOrder du lien « ne plus recevoir »).
	ErrNotConfigured = errors.New("loyalty_messages_not_configured")
	// ErrInvalidSettings : réglages hors bornes.
	ErrInvalidSettings = errors.New("invalid_loyalty_settings")
	// ErrMissingRecipient : l'utilisateur connecté n'a pas d'e-mail (test).
	ErrMissingRecipient = errors.New("missing_user_email")
)

// Settings : réglages d'un établissement (merchant_loyalty_settings).
type Settings struct {
	AnnouncementEnabled bool `json:"announcement_enabled"`
	ReminderEnabled     bool `json:"reminder_enabled"`
	ReminderDaysBefore  int  `json:"reminder_days_before"`
	SMSEnabled          bool `json:"sms_enabled"`
}

// DefaultSettings : établissement sans ligne de réglages, tout coupé.
func DefaultSettings() Settings {
	return Settings{ReminderDaysBefore: DefaultReminderDays}
}

// Validate contrôle les bornes.
func (s Settings) Validate() error {
	if s.ReminderDaysBefore < MinReminderDays || s.ReminderDaysBefore > MaxReminderDays {
		return ErrInvalidSettings
	}
	return nil
}

// SettingsView : réglages et ce dont dépend l'envoi, pour le back-office.
type SettingsView struct {
	Settings
	// SMSAvailable : SMS activés pour l'établissement (réglages SMS existants,
	// merchant_marketing_settings) ; sans eux, le réglage SMS de la fidélité
	// est sans effet et les messages partent par e-mail.
	SMSAvailable  bool   `json:"sms_available"`
	SMSSenderName string `json:"sms_sender_name"`
	// EmailAvailable : envoi d'e-mails configuré côté serveur.
	EmailAvailable bool `json:"email_available"`
}

// dueReward : une récompense à annoncer ou à rappeler, avec son client.
type dueReward struct {
	RewardID     string
	MerchantID   string
	MerchantName string
	Timezone     string
	CustomerID   string
	FirstName    string
	Email        string
	Phone        string
	Consent      bool
	Brand        string
	StaffEmail   bool // l'e-mail de la fiche est celui d'un membre de l'équipe
	RewardType   string
	RewardValue  int
	ExpiresAt    *time.Time
	StepLabel    string
	ProductNames []string
	SMSEnabled   bool // réglage SMS de la fidélité
	MerchantSMS  bool // SMS de l'établissement (merchant_marketing_settings)
}

// messageRow : ligne de loyalty_messages.
type messageRow struct {
	ID         int64
	MerchantID string
	CustomerID string
	Kind       string
	Channel    string
	Status     string
	RewardIDs  []string
	Token      string
}

// tokenInfo : message retrouvé par le jeton du lien « ne plus recevoir ».
type tokenInfo struct {
	MerchantID   string
	MerchantName string
	CustomerID   string
	Consent      bool
}

// RunResult résume un passage de la tâche.
type RunResult struct {
	Sent    int
	Skipped int
	Failed  int
}

// PublicInfo : ce que la page « ne plus recevoir » affiche.
type PublicInfo struct {
	MerchantName string `json:"merchant_name"`
	LogoURL      string `json:"logo_url,omitempty"`
	Color        string `json:"color"`
	TextColor    string `json:"text_color"`
	OptedOut     bool   `json:"opted_out"`
}
