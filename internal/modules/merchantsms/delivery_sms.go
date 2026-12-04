package merchantsms

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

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
)

// DeliverySMSView est la réponse des deux routes. Seul Enabled est modifiable
// par l'établissement ; le texte et l'expéditeur (celui qui partira vraiment)
// sont montrés pour information. Premium : l'établissement a la livraison
// premium. SMSAvailable : les SMS sont ouverts pour lui en général.
// SMSUnitPrice : prix facturé pour un SMS, en centimes.
type DeliverySMSView struct {
	Enabled      bool    `json:"enabled"`
	Template     string  `json:"template"`
	SenderName   string  `json:"sender_name"`
	Premium      bool    `json:"premium"`
	SMSAvailable bool    `json:"sms_available"`
	SMSUnitPrice float64 `json:"sms_unit_price"`
}

type deliverySMSRow struct {
	Enabled      bool
	Template     string
	SenderName   string
	SMSEnabled   bool
	SMSUnitPrice float64
}

type DeliverySMSRepository interface {
	// GetDeliverySMS renvoie nil si l'établissement n'a pas de réglages SMS.
	GetDeliverySMS(ctx context.Context, merchantID string) (*deliverySMSRow, error)
	SetDeliverySMSEnabled(ctx context.Context, merchantID string, enabled bool) error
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
		SELECT delivery_sms_enabled, tracking_template, sms_sender_name, sms_enabled, sms_unit_price
		FROM merchant_marketing_settings
		WHERE merchant_id = ?
		ORDER BY id
		LIMIT 1`, merchantID,
	).Scan(&row.Enabled, &template, &sender, &smsEnabled, &row.SMSUnitPrice)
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

func (r *deliverySMSRepository) SetDeliverySMSEnabled(ctx context.Context, merchantID string, enabled bool) error {
	db := dbx.GetDB(ctx, r.db)
	result, err := db.ExecContext(ctx, `
		UPDATE merchant_marketing_settings
		SET delivery_sms_enabled = ?, updated_at = CURRENT_TIMESTAMP
		WHERE merchant_id = ?`,
		enabled, merchantID)
	if err != nil {
		return err
	}
	if updated, err := result.RowsAffected(); err != nil || updated > 0 {
		return err
	}
	_, err = db.ExecContext(ctx, `
		INSERT INTO merchant_marketing_settings (merchant_id, delivery_sms_enabled)
		VALUES (?, ?)`,
		merchantID, enabled)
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
	// Le texte et l'expéditeur ne sont pas modifiables ici : ignorés s'ils sont
	// envoyés.
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Enabled == nil {
		models.SendErrorJSON(w, deliverySMSModule, "save", models.ErrInvalidRequestBody)
		return
	}
	if err := h.repo.SetDeliverySMSEnabled(r.Context(), user.MerchantID, *body.Enabled); err != nil {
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
	view := DeliverySMSView{Premium: premium, SMSAvailable: true, SMSUnitPrice: defaultSMSUnitPrice}
	if row != nil {
		view.Enabled = row.Enabled
		view.Template = row.Template
		view.SenderName = row.SenderName
		view.SMSAvailable = row.SMSEnabled
		view.SMSUnitPrice = row.SMSUnitPrice
	}
	if strings.TrimSpace(view.Template) == "" {
		view.Template = defaultTrackingTemplate
	}
	view.SenderName = senderName(view.SenderName)
	models.SendJSON(w, http.StatusOK, deliverySMSModule, action, view)
}
