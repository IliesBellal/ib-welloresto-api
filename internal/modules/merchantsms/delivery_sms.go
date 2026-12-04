package merchantsms

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
)

// Réglage du SMS envoyé au client quand le livreur part (back-office,
// Établissement › Livraison). Voir docs/sms-livraison.md.

const (
	deliverySMSModule = "delivery_sms"

	trackingURLToken = "{tracking_url}"
	orderNumToken    = "{order_id}"

	// defaultTrackingTemplate reprend le DEFAULT de
	// merchant_marketing_settings.tracking_template.
	defaultTrackingTemplate = "Votre commande #{order_id} est en cours de livraison. Suivez-la ici : {tracking_url}"

	maxTrackingTemplateLength = 160
)

// DeliverySMSSettings est la partie que l'établissement modifie.
type DeliverySMSSettings struct {
	Enabled    bool   `json:"enabled"`
	Template   string `json:"template"`
	SenderName string `json:"sender_name"`
}

// DeliverySMSView est la réponse des deux routes. Premium : l'établissement a
// la livraison premium. SMSAvailable : les SMS sont ouverts pour lui en général.
type DeliverySMSView struct {
	DeliverySMSSettings
	Premium      bool `json:"premium"`
	SMSAvailable bool `json:"sms_available"`
}

type deliverySMSRow struct {
	DeliverySMSSettings
	SMSEnabled bool
}

type DeliverySMSRepository interface {
	// GetDeliverySMS renvoie nil si l'établissement n'a pas de réglages SMS.
	GetDeliverySMS(ctx context.Context, merchantID string) (*deliverySMSRow, error)
	SaveDeliverySMS(ctx context.Context, merchantID string, settings DeliverySMSSettings) error
}

type deliverySMSRepository struct {
	db *sql.DB
}

func NewDeliverySMSRepository(db *sql.DB) DeliverySMSRepository {
	return &deliverySMSRepository{db: db}
}

func (r *deliverySMSRepository) GetDeliverySMS(ctx context.Context, merchantID string) (*deliverySMSRow, error) {
	var row deliverySMSRow
	var smsEnabled sql.NullBool
	var template, sender sql.NullString
	err := dbx.GetDB(ctx, r.db).QueryRowContext(ctx, `
		SELECT delivery_sms_enabled, tracking_template, sms_sender_name, sms_enabled
		FROM merchant_marketing_settings
		WHERE merchant_id = ?
		ORDER BY id
		LIMIT 1`, merchantID,
	).Scan(&row.Enabled, &template, &sender, &smsEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row.Template = template.String
	row.SenderName = sender.String
	row.SMSEnabled = smsEnabled.Bool
	return &row, nil
}

func (r *deliverySMSRepository) SaveDeliverySMS(ctx context.Context, merchantID string, settings DeliverySMSSettings) error {
	db := dbx.GetDB(ctx, r.db)
	result, err := db.ExecContext(ctx, `
		UPDATE merchant_marketing_settings
		SET delivery_sms_enabled = ?, tracking_template = ?, sms_sender_name = ?, updated_at = CURRENT_TIMESTAMP
		WHERE merchant_id = ?`,
		settings.Enabled, settings.Template, settings.SenderName, merchantID)
	if err != nil {
		return err
	}
	if updated, err := result.RowsAffected(); err != nil || updated > 0 {
		return err
	}
	_, err = db.ExecContext(ctx, `
		INSERT INTO merchant_marketing_settings (merchant_id, delivery_sms_enabled, tracking_template, sms_sender_name)
		VALUES (?, ?, ?, ?)`,
		merchantID, settings.Enabled, settings.Template, settings.SenderName)
	return err
}

type DeliverySMSHandler struct {
	repo DeliverySMSRepository
}

func NewDeliverySMSHandler(repo DeliverySMSRepository) *DeliverySMSHandler {
	return &DeliverySMSHandler{repo: repo}
}

// Get handles GET /pos/settings/delivery_sms.
func (h *DeliverySMSHandler) Get(w http.ResponseWriter, r *http.Request) {
	user, err := middleware.UserFromContext(r.Context())
	if err != nil {
		models.SendErrorJSON(w, deliverySMSModule, "get", err)
		return
	}
	h.sendView(w, r, "get", user.MerchantID, user.DeliveryEnabled)
}

// Save handles PUT /pos/settings/delivery_sms.
func (h *DeliverySMSHandler) Save(w http.ResponseWriter, r *http.Request) {
	user, err := middleware.UserFromContext(r.Context())
	if err != nil {
		models.SendErrorJSON(w, deliverySMSModule, "save", err)
		return
	}
	// Sans la livraison premium, aucun SMS ne part : rien à régler.
	if !user.DeliveryEnabled {
		models.SendErrorJSON(w, deliverySMSModule, "save", models.ErrForbidden)
		return
	}
	var body DeliverySMSSettings
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		models.SendErrorJSON(w, deliverySMSModule, "save", models.ErrInvalidRequestBody)
		return
	}
	body.Template = strings.TrimSpace(body.Template)
	body.SenderName = strings.TrimSpace(body.SenderName)
	if !body.valid() {
		models.SendErrorJSON(w, deliverySMSModule, "save", models.ErrValidationError)
		return
	}
	if err := h.repo.SaveDeliverySMS(r.Context(), user.MerchantID, body); err != nil {
		models.SendErrorJSON(w, deliverySMSModule, "save", err)
		return
	}
	h.sendView(w, r, "save", user.MerchantID, true)
}

func (h *DeliverySMSHandler) sendView(w http.ResponseWriter, r *http.Request, action, merchantID string, premium bool) {
	row, err := h.repo.GetDeliverySMS(r.Context(), merchantID)
	if err != nil {
		models.SendErrorJSON(w, deliverySMSModule, action, err)
		return
	}
	// Sans ligne de réglages, aucun SMS ne part : éteint, avec le texte par défaut.
	view := DeliverySMSView{Premium: premium, SMSAvailable: true}
	if row != nil {
		view.DeliverySMSSettings = row.DeliverySMSSettings
		view.SMSAvailable = row.SMSEnabled
	}
	if strings.TrimSpace(view.Template) == "" {
		view.Template = defaultTrackingTemplate
	}
	models.SendJSON(w, http.StatusOK, deliverySMSModule, action, view)
}

var (
	senderNamePattern = regexp.MustCompile(`^[A-Za-z0-9 ]{1,11}$`)
	letterPattern     = regexp.MustCompile(`[A-Za-z]`)
)

// valid vérifie un réglage reçu. SMS éteint : on garde le texte tel quel, pour
// qu'un ancien réglage incorrect n'empêche jamais d'éteindre.
func (s DeliverySMSSettings) valid() bool {
	if !s.Enabled {
		return utf8.RuneCountInString(s.Template) <= 1000 && utf8.RuneCountInString(s.SenderName) <= 20
	}
	if s.SenderName != "" && (!senderNamePattern.MatchString(s.SenderName) || !letterPattern.MatchString(s.SenderName)) {
		return false
	}
	if utf8.RuneCountInString(s.Template) > maxTrackingTemplateLength || !strings.Contains(s.Template, trackingURLToken) {
		return false
	}
	// Un marqueur inconnu partirait tel quel chez le client.
	rest := strings.NewReplacer(trackingURLToken, "", orderNumToken, "").Replace(s.Template)
	return !strings.ContainsAny(rest, "{}")
}
