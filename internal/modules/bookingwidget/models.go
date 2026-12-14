// Package bookingwidget : widget de réservation à coller sur le site du
// restaurant (lot F, docs/reservation-widget.md). Réglages du back-office
// (GET/PUT /bookings/widget), configuration publique lue par le script
// (GET /rsv/{slug}/widget-config) et mesure d'audience anonyme du parcours
// (POST /rsv/events). Tables : migrations 243 et 244 ; sans elles, valeurs
// par défaut et mesure ignorée, jamais d'erreur côté visiteur.
package bookingwidget

import (
	"net/http"
	"regexp"
)

const module = "booking_widget"

const (
	PositionBottomRight = "bottom-right"
	PositionBottomLeft  = "bottom-left"

	MaxButtonTextLength = 40
	MaxAutoOpenSeconds  = 120

	// DefaultColor : couleur quand celle de l'établissement est illisible
	// (même défaut que merchant_parameters.primary_color).
	DefaultColor = "#212529"

	// ChannelWeb : site de réservation ouvert directement ; ChannelWidget :
	// parcours affiché dans le widget (bookings.source = 'widget').
	ChannelWeb    = "web"
	ChannelWidget = "widget"
)

// SupportedLanguages : langues du parcours et du widget (D17 : français seul
// au lancement, code prêt pour d'autres).
var SupportedLanguages = []string{"fr"}

var colorPattern = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// Settings : réglages enregistrés (booking_widget_settings). Color et
// ButtonText nil = couleur de l'établissement, texte par défaut de la langue.
type Settings struct {
	Enabled         bool    `json:"enabled"`
	Color           *string `json:"color"`
	ButtonText      *string `json:"button_text"`
	Position        string  `json:"position"`
	ShowButton      bool    `json:"show_button"`
	AutoOpenSeconds int     `json:"auto_open_seconds"`
}

// DefaultSettings : réglages d'un établissement sans ligne.
func DefaultSettings() Settings {
	return Settings{Enabled: true, Position: PositionBottomRight, ShowButton: true}
}

// Snippets : extraits de code prêts à copier (page Réservations › Widget).
type Snippets struct {
	Script string `json:"script"`
	Button string `json:"button"`
	Link   string `json:"link"`
	Inline string `json:"inline"`
}

// SettingsView : réponse de GET et PUT /bookings/widget.
type SettingsView struct {
	Settings Settings `json:"settings"`
	// Available : faux tant que la migration 243 manque (enregistrement
	// impossible, valeurs par défaut affichées).
	Available bool `json:"available"`
	// Slug : identifiant public de l'établissement (bookings_settings.code) ;
	// vide si la réservation n'a jamais été configurée.
	Slug string `json:"slug"`
	// BookingEnabled : réservation en ligne ouverte (réglages et abonnement) ;
	// sinon le widget n'affiche rien.
	BookingEnabled bool `json:"booking_enabled"`
	// MerchantColor : couleur de l'établissement, utilisée quand Color est nil.
	MerchantColor string   `json:"merchant_color"`
	ScriptURL     string   `json:"script_url"`
	BookingURL    string   `json:"booking_url"`
	PreviewURL    string   `json:"preview_url"`
	Snippets      Snippets `json:"snippets"`
}

// PublicConfig : GET /rsv/{slug}/widget-config, lu par le script sur le site
// du restaurant. ButtonText vide = texte par défaut de la langue du script.
type PublicConfig struct {
	Enabled         bool     `json:"enabled"`
	Color           string   `json:"color,omitempty"`
	ButtonText      string   `json:"button_text,omitempty"`
	Position        string   `json:"position,omitempty"`
	ShowButton      bool     `json:"show_button"`
	AutoOpenSeconds int      `json:"auto_open_seconds"`
	Languages       []string `json:"languages"`
}

// Error : refus métier, rendu {status, error, message}.
type Error struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *Error) Error() string { return e.Code }

func newError(status int, code, message string) *Error {
	return &Error{HTTPStatus: status, Code: code, Message: message}
}

var (
	ErrInvalidColor = newError(http.StatusUnprocessableEntity, "widget_invalid_color",
		"Choisissez une couleur au format #RRGGBB.")
	ErrInvalidButtonText = newError(http.StatusUnprocessableEntity, "widget_invalid_button_text",
		"Le texte du bouton doit faire 40 caractères au plus.")
	ErrInvalidPosition = newError(http.StatusUnprocessableEntity, "widget_invalid_position",
		"Position du bouton inconnue.")
	ErrInvalidAutoOpen = newError(http.StatusUnprocessableEntity, "widget_invalid_auto_open",
		"L'ouverture automatique se règle entre 0 et 120 secondes.")
	ErrUnavailable = newError(http.StatusServiceUnavailable, "widget_unavailable",
		"Les réglages du widget ne peuvent pas encore être enregistrés.")
)
