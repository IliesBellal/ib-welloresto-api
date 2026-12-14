package bookingwidget

import (
	"context"
	"fmt"
	"html"
	"strings"

	"github.com/google/uuid"

	"welloresto-api/internal/models"
)

type Service struct {
	repo   *Repository
	budget *eventBudget
	// bookingBaseURL : site de réservation (PUBLIC_RESERVATION_BASE_URL), qui
	// sert le script du widget et le parcours.
	bookingBaseURL string
}

func NewService(repo *Repository, bookingBaseURL string) *Service {
	base := strings.TrimRight(strings.TrimSpace(bookingBaseURL), "/")
	if base == "" {
		base = "https://rsv.welloresto.fr"
	}
	return &Service{repo: repo, budget: newEventBudget(), bookingBaseURL: base}
}

func (s *Service) scriptURL() string  { return s.bookingBaseURL + "/widget/v1.js" }
func (s *Service) previewURL() string { return s.bookingBaseURL + "/widget/preview.html" }

// GetSettings : réglages, adresses et extraits de code (GET /bookings/widget).
func (s *Service) GetSettings(ctx context.Context, merchantID string) (*SettingsView, error) {
	settings, available, err := s.repo.Settings(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	return s.view(ctx, merchantID, settings, available)
}

// PutSettings : enregistre (PUT /bookings/widget) ; 422 hors limites, 503
// sans la migration 243.
func (s *Service) PutSettings(ctx context.Context, merchantID string, in Settings) (*SettingsView, error) {
	settings, err := normalizeSettings(in)
	if err != nil {
		return nil, err
	}
	if err := s.repo.SaveSettings(ctx, merchantID, settings); err != nil {
		return nil, err
	}
	return s.view(ctx, merchantID, settings, true)
}

func (s *Service) view(ctx context.Context, merchantID string, settings Settings, available bool) (*SettingsView, error) {
	info, err := s.repo.MerchantByID(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	v := &SettingsView{
		Settings:   settings,
		Available:  available,
		ScriptURL:  s.scriptURL(),
		PreviewURL: s.previewURL(),
	}
	if info == nil {
		color, err := s.repo.MerchantColor(ctx, merchantID)
		if err != nil {
			return nil, err
		}
		v.MerchantColor = merchantColor(color)
		return v, nil
	}
	v.Slug = info.Slug
	v.BookingEnabled = info.BookingEnabled
	v.MerchantColor = merchantColor(info.PrimaryColor)
	if info.Slug != "" {
		v.BookingURL = s.bookingBaseURL + "/restaurant/" + info.Slug
		v.Snippets = s.snippets(info.Slug)
	}
	return v, nil
}

// snippets : code à coller (docs/reservation-widget.md §2).
func (s *Service) snippets(slug string) Snippets {
	script := fmt.Sprintf(`<script src="%s" data-restaurant="%s" async></script>`,
		html.EscapeString(s.scriptURL()), html.EscapeString(slug))
	return Snippets{
		Script: script,
		Button: `<button type="button" data-wr-action="open">Réserver une table</button>`,
		Link:   `<a href="#wr-reservation">Réserver une table</a>`,
		Inline: "<div data-wr-booking-inline></div>\n" + script,
	}
}

// PublicConfig : GET /rsv/{slug}/widget-config. Établissement inconnu,
// réservation fermée ou widget désactivé → enabled = false (le script
// n'affiche rien).
func (s *Service) PublicConfig(ctx context.Context, slug string) (PublicConfig, error) {
	disabled := PublicConfig{Enabled: false, Languages: SupportedLanguages}
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return disabled, nil
	}
	info, err := s.repo.MerchantBySlug(ctx, slug)
	if err != nil {
		return disabled, err
	}
	if info == nil || !info.BookingEnabled {
		return disabled, nil
	}
	settings, _, err := s.repo.Settings(ctx, info.MerchantID)
	if err != nil {
		return disabled, err
	}
	if !settings.Enabled {
		return disabled, nil
	}
	cfg := PublicConfig{
		Enabled:         true,
		Color:           merchantColor(info.PrimaryColor),
		Position:        settings.Position,
		ShowButton:      settings.ShowButton,
		AutoOpenSeconds: settings.AutoOpenSeconds,
		Languages:       SupportedLanguages,
	}
	if settings.Color != nil && ValidColor(*settings.Color) {
		cfg.Color = strings.ToUpper(*settings.Color)
	}
	if settings.ButtonText != nil {
		cfg.ButtonText = *settings.ButtonText
	}
	return cfg, nil
}

// --- Mesure d'audience (§7) ---

const (
	EventWidgetLoad    = "widget_load"
	EventWidgetOpen    = "widget_open"
	EventFormView      = "form_view"
	EventSlotsView     = "slots_view"
	EventSlotSelected  = "slot_selected"
	EventDetailsView   = "details_view"
	EventGuaranteeView = "guarantee_view"

	// maxEventsPerBatch : le navigateur envoie par lots ; au-delà, 400.
	maxEventsPerBatch = 25
)

// eventWidgetOnly : événements que seul le script du widget envoie.
var eventWidgetOnly = map[string]bool{
	EventWidgetLoad:    true,
	EventWidgetOpen:    true,
	EventFormView:      false,
	EventSlotsView:     false,
	EventSlotSelected:  false,
	EventDetailsView:   false,
	EventGuaranteeView: false,
}

// openDetails : déclencheur d'une ouverture du widget.
var openDetails = map[string]bool{"button": true, "link": true, "auto": true, "api": true, "inline": true}

type Event struct {
	Type    string `json:"type"`
	Slug    string `json:"slug"`
	Channel string `json:"channel"`
	Source  string `json:"source,omitempty"`
	Host    string `json:"host,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

type EventsRequest struct {
	// VisitID : identifiant aléatoire (UUID) tiré à chaque chargement de page
	// par le widget, ou par onglet sur le site de réservation ; facultatif.
	VisitID string  `json:"visit_id,omitempty"`
	Events  []Event `json:"events"`
}

// RecordEvents — POST /rsv/events. Lot vide ou de plus de 25 événements :
// ErrInvalidInput (400). Un événement mal formé ou d'un établissement inconnu
// est ignoré seul ; un identifiant de visite illisible est oublié.
func (s *Service) RecordEvents(ctx context.Context, req EventsRequest) error {
	if len(req.Events) == 0 || len(req.Events) > maxEventsPerBatch {
		return models.ErrInvalidInput
	}
	visitID := ""
	if req.VisitID != "" {
		if parsed, err := uuid.Parse(req.VisitID); err == nil {
			visitID = parsed.String()
		}
	}

	type candidate struct {
		slug string
		row  eventRow
	}
	candidates := make([]candidate, 0, len(req.Events))
	slugs := map[string]bool{}
	for _, e := range req.Events {
		row, slug, ok := validateEvent(e)
		if !ok {
			continue
		}
		candidates = append(candidates, candidate{slug: slug, row: row})
		slugs[slug] = true
	}
	if len(candidates) == 0 {
		return nil
	}
	list := make([]string, 0, len(slugs))
	for slug := range slugs {
		list = append(list, slug)
	}
	merchants, err := s.repo.MerchantIDsBySlug(ctx, list)
	if err != nil {
		return err
	}

	rows := make([]eventRow, 0, len(candidates))
	for _, c := range candidates {
		merchantID, ok := merchants[c.slug]
		if !ok {
			continue // établissement inconnu
		}
		if !s.budget.allow(merchantID) {
			continue // plafond par minute atteint pour cet établissement
		}
		c.row.MerchantID = merchantID
		rows = append(rows, c.row)
	}
	return s.repo.InsertEvents(ctx, visitID, rows)
}

// validateEvent : ligne prête à écrire (sans l'établissement) et slug, ou
// faux si l'événement est mal formé.
func validateEvent(e Event) (eventRow, string, bool) {
	widgetOnly, known := eventWidgetOnly[e.Type]
	if !known {
		return eventRow{}, "", false
	}
	slug := strings.TrimSpace(e.Slug)
	if slug == "" || len(slug) > 64 {
		return eventRow{}, "", false
	}
	channel := strings.TrimSpace(e.Channel)
	if channel != ChannelWeb && channel != ChannelWidget {
		return eventRow{}, "", false
	}
	if widgetOnly && channel != ChannelWidget {
		return eventRow{}, "", false
	}
	row := eventRow{Type: e.Type, Channel: channel, Source: NormalizeSource(e.Source)}
	if channel == ChannelWidget {
		row.Host = NormalizeHost(e.Host)
	}
	if e.Type == EventWidgetOpen {
		detail := strings.TrimSpace(e.Detail)
		if !openDetails[detail] {
			return eventRow{}, "", false
		}
		row.Detail = detail
	}
	return row, slug, true
}
