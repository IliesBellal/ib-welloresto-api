package scannorder

// Note de la table vue du téléphone et appels (docs/commande-a-table.md §5) :
// GET /scannorder/{code}/table, POST /scannorder/{code}/table/calls.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"
)

// TableCalls : appels des tables (implémenté par tableordering.Service).
type TableCalls interface {
	Call(ctx context.Context, merchantID, locationID, callType string) error
	ActiveCalls(ctx context.Context, merchantID, locationID string) (map[string]bool, error)
}

// SetTableCalls branche les appels des tables (câblage, routes.go).
func (s *Service) SetTableCalls(tc TableCalls) { s.tableCalls = tc }

// StatusNotATable : le QR n'est pas celui d'une table.
const StatusNotATable = "not_a_table"

// StatusTableCallDisabled : l'établissement a coupé ce bouton (serveur / addition).
const StatusTableCallDisabled = "table_call_disabled"

func newMerchantTable(row *models.MerchantRow) *MerchantTable {
	t := &MerchantTable{
		LocationID:  *row.LocationID,
		Printed:     row.QRPrinted,
		WaiterCall:  row.TableWaiterCallEnabled,
		BillRequest: row.TableBillRequestEnabled,
	}
	if row.LocationName != nil {
		t.Name = *row.LocationName
	}
	return t
}

// TableNoteResponse : réponse de GET /scannorder/{code}/table. Order nil =
// table libre. Aucune donnée client.
type TableNoteResponse struct {
	Status string         `json:"status"`
	Table  *MerchantTable `json:"table,omitempty"`
	Order  *TableNote     `json:"order"`
	Calls  TableNoteCalls `json:"calls"`
}

type TableNote struct {
	PublicID  string          `json:"public_id"`
	OrderNum  *string         `json:"order_num"`
	Accepted  bool            `json:"accepted"`
	Lines     []TableNoteLine `json:"lines"`
	Total     int64           `json:"total"`
	Paid      int64           `json:"paid"`
	Remaining int64           `json:"remaining"`
	// Payable : maximum d'une nouvelle part réglable en ligne maintenant (reste
	// dû moins les parts en cours de paiement) ; 0 si la note n'est pas encore
	// acceptée, soldée, ou si le paiement en ligne est indisponible.
	Payable int64 `json:"payable"`
}

// Statuts d'une ligne de la note.
const (
	TableLineWaiting = "waiting" // suite pas encore envoyée en cuisine
	TableLineSent    = "sent"    // en cuisine
	TableLineServed  = "served"
)

type TableNoteLine struct {
	Name     string   `json:"name"`
	Quantity int      `json:"quantity"`
	Options  []string `json:"options,omitempty"`
	Course   *int     `json:"course,omitempty"`
	Status   string   `json:"status"`
	// UnitPrice : prix indicatif d'une unité en centimes (produit, suppléments
	// et options), pour l'assistant « choisir mes plats ». Le montant réglé est
	// toujours plafonné au reste dû.
	UnitPrice int64 `json:"unit_price"`
}

type TableNoteCalls struct {
	Waiter bool `json:"waiter"`
	Bill   bool `json:"bill"`
}

// AttachQRToOrder lie un QR de caisse affiché avant l'ouverture de la note à
// la note que sa première commande a créée.
func (r *Repository) AttachQRToOrder(ctx context.Context, code, orderID string) error {
	db := dbx.GetDB(ctx, r.database)
	_, err := db.ExecContext(ctx, `
		UPDATE qrcodes SET order_id = CAST(? AS integer)
		WHERE code = ? AND location_id IS NOT NULL AND NOT printed AND order_id IS NULL`, orderID, code)
	return err
}

// tableQRRow : QR de table utilisable, ou le statut à renvoyer.
func (s *Service) tableQRRow(ctx context.Context, code string) (*models.MerchantRow, string, error) {
	row, err := s.repo.GetMerchantByQR(ctx, code)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "no_merchant_found", nil
	}
	if err != nil {
		return nil, "", err
	}
	if !isTableQR(row) {
		return nil, StatusNotATable, nil
	}
	if qrCodeExpired(row, time.Now()) {
		return nil, "qr_code_expired", nil
	}
	if tableUnavailable(row) {
		return nil, StatusTableUnavailable, nil
	}
	if !row.StorefrontEnabled {
		return nil, StatusStorefrontDisabled, nil
	}
	return row, "", nil
}

// GetTableNote : note ouverte de la table du QR et appels en cours.
func (s *Service) GetTableNote(ctx context.Context, code string) (*TableNoteResponse, error) {
	row, status, err := s.tableQRRow(ctx, code)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return &TableNoteResponse{Status: status}, nil
	}
	resp := &TableNoteResponse{Status: "success", Table: newMerchantTable(row)}

	// Paiement en ligne : au mieux, la note reste lisible sans lui.
	if suspended, err := s.repo.IsMerchantSuspended(ctx, row.MerchantID); err != nil {
		logger.FromContext(ctx).Warn("table note: suspension lookup failed", zap.Error(err))
	} else {
		resp.Table.OnlinePayment = s.StripeManager != nil && tableOnlinePayment(row, suspended)
	}

	orderID, err := s.tableOrderID(ctx, row)
	if err != nil {
		return nil, err
	}
	if orderID != "" {
		got, err := s.orderingService.ComputeGetOrder(ctx, row.MerchantID, orderID)
		if err != nil {
			return nil, err
		}
		if got != nil && len(got.Orders) > 0 {
			resp.Order = tableNoteFromOrder(&got.Orders[0])
			if resp.Table.OnlinePayment && resp.Order.Accepted {
				if st, err := s.repo.tablePayState(ctx, row.MerchantID, orderID); err != nil {
					logger.FromContext(ctx).Warn("table note: pending payments lookup failed", zap.Error(err))
				} else {
					resp.Order.Payable = tablePayable(resp.Order.Total, resp.Order.Paid, st.pending)
				}
			}
		}
	}

	if s.tableCalls != nil {
		active, err := s.tableCalls.ActiveCalls(ctx, row.MerchantID, *row.LocationID)
		if err != nil {
			// Au mieux : la note reste lisible sans l'état des appels.
			logger.FromContext(ctx).Warn("table calls lookup failed", zap.Error(err))
		} else {
			resp.Calls = TableNoteCalls{Waiter: active["waiter"], Bill: active["bill"]}
		}
	}
	return resp, nil
}

// tableLineUnitPrice : prix indicatif d'une unité d'une ligne (centimes) :
// produit (ou prix remisé), suppléments et options choisies.
func tableLineUnitPrice(p *models.ProductEntry) int64 {
	price := p.Price
	if p.DiscountedPrice != nil {
		price = *p.DiscountedPrice
	}
	if p.Extra != nil {
		for _, e := range *p.Extra {
			price += int64(e.Price + 0.5)
		}
	}
	for _, a := range p.Configuration.Attributes {
		for _, opt := range a.Options {
			if opt.Selected || opt.Quantity > 0 {
				q := opt.Quantity
				if q < 1 {
					q = 1
				}
				price += int64(opt.ExtraPrice) * int64(q)
			}
		}
	}
	if price < 0 {
		return 0
	}
	return price
}

// tableNoteFromOrder : projection publique de la note (lignes, état des
// suites, montants), sans client.
func tableNoteFromOrder(o *models.Order) *TableNote {
	note := &TableNote{
		OrderNum: o.OrderNum,
		Accepted: o.MerchantApproval == "ACCEPTED",
		Lines:    []TableNoteLine{},
		Total:    o.TTC,
	}
	if o.PublicID != nil {
		note.PublicID = *o.PublicID
	}

	fired := map[int]bool{}
	for _, c := range o.Courses {
		fired[c.Course] = c.FiredAt != nil
	}

	for _, p := range o.Products {
		qty := 0
		if p.Quantity != nil {
			qty = *p.Quantity
		}
		if qty <= 0 {
			continue
		}
		line := TableNoteLine{Name: p.Name, Quantity: qty, Course: p.Course, Status: TableLineSent, UnitPrice: tableLineUnitPrice(&p)}
		switch {
		case p.DistributedQuantity != nil && *p.DistributedQuantity >= qty:
			line.Status = TableLineServed
		case p.Course != nil && !fired[*p.Course]:
			line.Status = TableLineWaiting
		}
		if p.Extra != nil {
			for _, e := range *p.Extra {
				line.Options = append(line.Options, "+ "+e.Name)
			}
		}
		if p.Without != nil {
			for _, w := range *p.Without {
				line.Options = append(line.Options, "sans "+w.Name)
			}
		}
		for _, a := range p.Configuration.Attributes {
			for _, opt := range a.Options {
				if opt.Selected || opt.Quantity > 0 {
					line.Options = append(line.Options, opt.Title)
				}
			}
		}
		note.Lines = append(note.Lines, line)
	}

	for _, pay := range o.Payments {
		if pay.Enabled {
			note.Paid += int64(pay.Amount)
		}
	}
	if note.Remaining = note.Total - note.Paid; note.Remaining < 0 {
		note.Remaining = 0
	}
	return note
}

// CallTable : appel serveur / addition depuis la table. Possible même caisse
// fermée (l'addition se demande souvent après l'heure).
func (s *Service) CallTable(ctx context.Context, code, callType string) (string, error) {
	if s.tableCalls == nil {
		return "table_calls_unavailable", nil
	}
	row, status, err := s.tableQRRow(ctx, code)
	if err != nil {
		return "", err
	}
	if row == nil {
		return status, nil
	}
	if callType != "waiter" && callType != "bill" {
		return "", models.ErrInvalidInput
	}
	// Bouton coupé par l'établissement : l'appel n'est pas pris en compte.
	if (callType == "waiter" && !row.TableWaiterCallEnabled) || (callType == "bill" && !row.TableBillRequestEnabled) {
		return StatusTableCallDisabled, nil
	}
	if err := s.tableCalls.Call(ctx, row.MerchantID, *row.LocationID, callType); err != nil {
		return "", err
	}
	return "1", nil
}

// GetTableNote : GET /scannorder/{merchant_slug}/table
func (h *Handler) GetTableNote(w http.ResponseWriter, r *http.Request) {
	resp, err := h.service.GetTableNote(r.Context(), chi.URLParam(r, "merchant_slug"))
	if err != nil {
		logger.FromContext(r.Context()).Error("GetTableNote failed", zap.Error(err))
		models.SendErrorJSON(w, "scannorder", "get_table_note", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "scannorder", "get_table_note", resp)
}

// CallTable : POST /scannorder/{merchant_slug}/table/calls {"type": "waiter"|"bill"}
func (h *Handler) CallTable(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Type string `json:"type"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		models.SendErrorJSON(w, "scannorder", "call_table", models.ErrInvalidRequestBody)
		return
	}
	status, err := h.service.CallTable(r.Context(), chi.URLParam(r, "merchant_slug"), body.Type)
	if err != nil {
		if !errors.Is(err, models.ErrInvalidInput) {
			logger.FromContext(r.Context()).Error("CallTable failed", zap.Error(err))
		}
		models.SendErrorJSON(w, "scannorder", "call_table", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "scannorder", "call_table", map[string]string{"status": status})
}
