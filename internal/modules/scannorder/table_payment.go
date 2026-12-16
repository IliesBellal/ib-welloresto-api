package scannorder

// Règlement de l'addition depuis le téléphone de la table
// (docs/commande-a-table.md, lot 5) :
// POST /scannorder/{code}/table/payments, POST .../table/payments/{token}/cancel.
//
// Une part = une session Stripe Checkout sur le compte Connect de
// l'établissement, encaissée sur le registre SCANNORDER. Le paiement n'est écrit
// que par le webhook checkout.session.completed (channel=pos_qr, le même que les
// parts demandées par la caisse) : la note n'est jamais close ici, c'est le
// personnel qui la ferme.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/helpers"
	stripeclient "welloresto-api/internal/infrastructure/stripe"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"
	"welloresto-api/internal/utils/dbutils"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"
)

// Statuts du règlement de la note.
const (
	// StatusTablePaymentUnavailable : paiement en ligne indisponible
	// (pas de compte Stripe, commande en ligne coupée, abonnement suspendu).
	StatusTablePaymentUnavailable = "table_payment_unavailable"
	// StatusTableNoNote : aucune note ouverte sur cette table.
	StatusTableNoNote = "table_no_note"
	// StatusTableNoteNotAccepted : la note attend l'acceptation du personnel.
	StatusTableNoteNotAccepted = "table_note_not_accepted"
	// StatusTableNothingDue : rien à régler (soldée, ou parts déjà en cours).
	StatusTableNothingDue = "table_nothing_due"
	// StatusTablePaymentInvalidAmount : montant hors bornes ; Payable donne le
	// maximum possible.
	StatusTablePaymentInvalidAmount = "table_payment_invalid_amount"
)

// tablePayable : ce qu'une nouvelle part peut régler maintenant. Au-dessous du
// minimum Stripe (0,50 €) le reste ne se paie plus en ligne : le personnel
// l'encaisse.
func tablePayable(price, paid, pending int64) int64 {
	limit := price - paid - pending
	if limit < stripeclient.POSQRMinAmount {
		return 0
	}
	return limit
}

// tableOnlinePayment : la note de cette table peut-elle être réglée en ligne ?
func tableOnlinePayment(row *models.MerchantRow, suspended bool) bool {
	return onlineOrderingEnabled(row, suspended)
}

// tablePayState : état de paiement d'une note de l'établissement.
type tablePayState struct {
	exists   bool
	open     bool
	accepted bool
	price    int64
	paid     int64
	pending  int64
}

// tablePayState lit le prix, ce qui est payé et les parts en cours d'une note.
// Une part est en cours tant que sa session n'a pas expiré et n'a pas donné de
// paiement ; une réservation sans session (en cours de création) compte aussi.
func (r *Repository) tablePayState(ctx context.Context, merchantID, orderID string) (tablePayState, error) {
	db := dbx.GetDB(ctx, r.database)
	var st tablePayState
	var state, approval sql.NullString
	var price, paid float64
	err := db.QueryRowContext(ctx, `
		SELECT o.price, o.state, o.merchant_approval,
		       COALESCE((SELECT SUM(p.amount) FROM payments p WHERE p.order_id = o.order_id AND p.enabled = TRUE), 0)
		FROM orders o
		WHERE o.order_id = CAST(? AS integer) AND o.merchant_id = ?`, orderID, merchantID).Scan(&price, &state, &approval, &paid)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, fmt.Errorf("table payment: read order: %w", err)
	}
	st.exists = true
	st.open = state.String == "OPEN"
	st.accepted = approval.String == "ACCEPTED"
	st.price = int64(price + 0.5)
	st.paid = int64(paid + 0.5)

	var pending int64
	err = db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(t.amount), 0)
		FROM table_payment_sessions t
		WHERE t.order_id = CAST(? AS integer) AND t.expires_at > now()
		  AND NOT EXISTS (SELECT 1 FROM stripe_payments sp WHERE sp.checkout_session_id = t.session_id)`, orderID).Scan(&pending)
	if err != nil {
		return st, fmt.Errorf("table payment: read pending: %w", err)
	}
	st.pending = pending
	return st, nil
}

// reserveTablePayment réserve le montant d'une part, sous verrou de la note :
// deux téléphones qui paient en même temps ne peuvent pas dépasser le reste dû.
// status vide = réservé (token rempli) ; sinon le motif du refus, limit étant
// alors le maximum possible.
func (r *Repository) reserveTablePayment(ctx context.Context, merchantID, orderID string, amount int64) (token, status string, limit int64, err error) {
	err = dbutils.RunInTxLocked(ctx, r.database, "table_payment:"+orderID, func(txCtx context.Context) error {
		st, err := r.tablePayState(txCtx, merchantID, orderID)
		if err != nil {
			return err
		}
		switch {
		case !st.exists || !st.open:
			status = StatusTableNoNote
			return nil
		case !st.accepted:
			status = StatusTableNoteNotAccepted
			return nil
		}
		limit = tablePayable(st.price, st.paid, st.pending)
		if limit == 0 {
			status = StatusTableNothingDue
			return nil
		}
		if amount < stripeclient.POSQRMinAmount || amount > limit {
			status = StatusTablePaymentInvalidAmount
			return nil
		}

		buf := make([]byte, 16)
		if _, err := rand.Read(buf); err != nil {
			return err
		}
		token = hex.EncodeToString(buf)
		db := dbx.GetDB(txCtx, r.database)
		// Ménage au passage : les parts expirées depuis plus d'un jour.
		if _, err := db.ExecContext(txCtx, `DELETE FROM table_payment_sessions WHERE expires_at < now() - interval '1 day'`); err != nil {
			return err
		}
		_, err = db.ExecContext(txCtx, `
			INSERT INTO table_payment_sessions (token, merchant_id, order_id, amount, expires_at)
			VALUES (?, ?, CAST(? AS integer), ?, now() + interval '45 minutes')`, token, merchantID, orderID, amount)
		return err
	})
	if err != nil {
		return "", "", 0, err
	}
	return token, status, limit, nil
}

// attachTablePaymentSession rattache la session Stripe à sa réservation.
func (r *Repository) attachTablePaymentSession(ctx context.Context, token, sessionID string, expiresAt int64) error {
	db := dbx.GetDB(ctx, r.database)
	_, err := db.ExecContext(ctx, `
		UPDATE table_payment_sessions SET session_id = ?, expires_at = to_timestamp(?) WHERE token = ?`, sessionID, expiresAt, token)
	return err
}

// releaseTablePayment supprime la réservation et rend l'identifiant de sa
// session Stripe ("" si elle n'en avait pas ou si elle n'est pas de cette note).
func (r *Repository) releaseTablePayment(ctx context.Context, merchantID, orderID, token string) (string, error) {
	db := dbx.GetDB(ctx, r.database)
	var sessionID sql.NullString
	err := db.QueryRowContext(ctx, `
		DELETE FROM table_payment_sessions
		WHERE token = ? AND merchant_id = ? AND order_id = CAST(? AS integer)
		RETURNING session_id`, token, merchantID, orderID).Scan(&sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return sessionID.String, err
}

// TablePaymentResponse : réponse de POST /scannorder/{code}/table/payments.
// Status « success » : URL est la page de paiement Stripe.
type TablePaymentResponse struct {
	Status    string `json:"status"`
	URL       string `json:"url,omitempty"`
	Amount    int64  `json:"amount,omitempty"`
	ExpiresAt int64  `json:"expires_at,omitempty"`
	// Payable : maximum d'une part, quand le montant demandé est refusé.
	Payable int64 `json:"payable,omitempty"`
}

// tableOrderID : note ouverte de la table du QR ("" si aucune).
func (s *Service) tableOrderID(ctx context.Context, row *models.MerchantRow) (string, error) {
	if row.QROrderID != nil {
		return *row.QROrderID, nil
	}
	if s.orderLifeCycleSvc == nil {
		return "", nil
	}
	return s.orderLifeCycleSvc.OpenTableOrderID(ctx, row.MerchantID, *row.LocationID)
}

// CreateTablePayment ouvre la session de paiement d'une part de la note.
func (s *Service) CreateTablePayment(ctx context.Context, code string, amount int64) (*TablePaymentResponse, error) {
	row, status, err := s.tableQRRow(ctx, code)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return &TablePaymentResponse{Status: status}, nil
	}
	suspended, err := s.repo.IsMerchantSuspended(ctx, row.MerchantID)
	if err != nil {
		return nil, err
	}
	if s.StripeManager == nil || !tableOnlinePayment(row, suspended) {
		return &TablePaymentResponse{Status: StatusTablePaymentUnavailable}, nil
	}

	orderID, err := s.tableOrderID(ctx, row)
	if err != nil {
		return nil, err
	}
	if orderID == "" {
		return &TablePaymentResponse{Status: StatusTableNoNote}, nil
	}

	token, status, limit, err := s.repo.reserveTablePayment(ctx, row.MerchantID, orderID, amount)
	if err != nil {
		return nil, err
	}
	if status != "" {
		return &TablePaymentResponse{Status: status, Payable: limit}, nil
	}

	var variable float64
	var fixed int64
	if row.VariableFees != nil {
		variable = *row.VariableFees
	}
	if row.FixedFees != nil {
		fixed = int64(*row.FixedFees)
	}
	tableURL := helpers.ScanNOrderBaseURL(s.cfg.SNORedirectBaseURL) + "/restaurant/" + url.PathEscape(code) + "/table"
	description := "Addition"
	if name := strings.TrimSpace(derefString(row.LocationName)); name != "" {
		description += " — " + name
	}

	session, err := s.StripeManager.CreatePOSQRCheckout(stripeclient.POSQRCheckout{
		StripeAccountID: *row.AccountID,
		Amount:          amount,
		ApplicationFee:  stripeclient.ApplicationFee(amount, variable, fixed),
		Description:     description,
		SuccessURL:      tableURL + "?pay=success",
		CancelURL:       tableURL + "?pay=cancel&r=" + token,
		Metadata: map[string]string{
			"channel":          stripeclient.POSQRPaymentChannel,
			"merchant_id":      row.MerchantID,
			"order_id":         orderID,
			"cash_register_id": models.ScanNOrderCashRegisterID,
			"table_payment":    token,
		},
	})
	if err != nil {
		if _, relErr := s.repo.releaseTablePayment(ctx, row.MerchantID, orderID, token); relErr != nil {
			logger.FromContext(ctx).Warn("table payment: release reservation failed", zap.Error(relErr))
		}
		return nil, fmt.Errorf("create table payment session: %w", err)
	}
	if err := s.repo.attachTablePaymentSession(ctx, token, session.ID, session.ExpiresAt); err != nil {
		// La réservation garde son échéance d'origine : au pire la part reste
		// réservée un peu plus longtemps que sa session.
		logger.FromContext(ctx).Warn("table payment: attach session failed", zap.Error(err))
	}
	return &TablePaymentResponse{Status: "success", URL: session.URL, Amount: amount, ExpiresAt: session.ExpiresAt}, nil
}

// CancelTablePayment : le client est revenu de la page Stripe sans payer. La
// part est libérée et sa session expirée, pour que le montant puisse être
// repris par quelqu'un d'autre.
func (s *Service) CancelTablePayment(ctx context.Context, code, token string) (string, error) {
	row, status, err := s.tableQRRow(ctx, code)
	if err != nil {
		return "", err
	}
	if row == nil {
		return status, nil
	}
	orderID, err := s.tableOrderID(ctx, row)
	if err != nil {
		return "", err
	}
	if orderID == "" || token == "" {
		return "1", nil
	}
	sessionID, err := s.repo.releaseTablePayment(ctx, row.MerchantID, orderID, token)
	if err != nil {
		return "", err
	}
	if sessionID != "" && s.StripeManager != nil && row.AccountID != nil {
		// Au mieux : une session déjà payée ou expirée refuse, sans conséquence.
		if err := s.StripeManager.ExpireCheckoutSession(ctx, *row.AccountID, sessionID); err != nil {
			logger.FromContext(ctx).Info("table payment: expire session", zap.Error(err))
		}
	}
	return "1", nil
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// CreateTablePayment : POST /scannorder/{merchant_slug}/table/payments {"amount": centimes}
func (h *Handler) CreateTablePayment(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Amount int64 `json:"amount"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		models.SendErrorJSON(w, "scannorder", "create_table_payment", models.ErrInvalidRequestBody)
		return
	}
	resp, err := h.service.CreateTablePayment(r.Context(), chi.URLParam(r, "merchant_slug"), body.Amount)
	if err != nil {
		logger.FromContext(r.Context()).Error("CreateTablePayment failed", zap.Error(err))
		models.SendErrorJSON(w, "scannorder", "create_table_payment", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "scannorder", "create_table_payment", resp)
}

// CancelTablePayment : POST /scannorder/{merchant_slug}/table/payments/{token}/cancel
func (h *Handler) CancelTablePayment(w http.ResponseWriter, r *http.Request) {
	status, err := h.service.CancelTablePayment(r.Context(), chi.URLParam(r, "merchant_slug"), chi.URLParam(r, "token"))
	if err != nil {
		logger.FromContext(r.Context()).Error("CancelTablePayment failed", zap.Error(err))
		models.SendErrorJSON(w, "scannorder", "cancel_table_payment", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "scannorder", "cancel_table_payment", map[string]string{"status": status})
}
