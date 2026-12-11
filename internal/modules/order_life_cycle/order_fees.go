package order_life_cycle

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"

	"go.uber.org/zap"
)

// Lignes de frais d'une commande (table order_fees, docs/lignes-de-frais.md).
//
// Lot C1 : seules les lignes autres que la livraison existent, créées par le
// serveur seul (lot D : frais de non-présentation), jamais depuis une requête
// de la caisse ou de ScanNOrder. La livraison reste dans orders.delivery_fees
// jusqu'au lot C2 (writeOrderFees).

// Erreurs d'InsertOrderFee.
var (
	ErrOrderFeeType     = errors.New("order fee: type non accepté")
	ErrOrderFeeAmount   = errors.New("order fee: montant non positif")
	ErrOrderFeeRate     = errors.New("order fee: taux de TVA non figé")
	ErrOrderFeeLabel    = errors.New("order fee: libellé vide")
	ErrOrderFeesMissing = errors.New("order fee: table order_fees absente (migration 238)")
)

// orderFeeTypesFromServer : types qu'InsertOrderFee accepte. La livraison
// passe par la commande (orders.delivery_fees, puis writeOrderFees en C2).
var orderFeeTypesFromServer = map[string]bool{models.OrderFeeTypeNoShow: true}

// validateServerOrderFee vérifie une ligne avant son insertion.
func validateServerOrderFee(fee models.OrderFee) error {
	switch {
	case !orderFeeTypesFromServer[fee.Type]:
		return fmt.Errorf("%w : %q", ErrOrderFeeType, fee.Type)
	case fee.Amount <= 0:
		return ErrOrderFeeAmount
	case fee.TVARate == nil || *fee.TVARate < 0:
		return ErrOrderFeeRate
	case strings.TrimSpace(fee.Label) == "":
		return ErrOrderFeeLabel
	}
	return nil
}

// InsertOrderFee ajoute une ligne de frais à une commande ouverte de
// l'établissement et renvoie son id. Appelée par le serveur seul (lot D),
// dans la transaction de création de la commande, avant sa clôture : une
// commande close est refusée (models.ErrOrderClosed), son empreinte fiscale
// étant déjà scellée. Le taux est figé dès la création.
func (r *OrdersLifeCycleRepository) InsertOrderFee(ctx context.Context, orderID, merchantID string, fee models.OrderFee) (int64, error) {
	if err := validateServerOrderFee(fee); err != nil {
		return 0, err
	}
	db := dbx.GetDB(ctx, r.database)

	var state string
	err := db.QueryRowContext(ctx, `
		SELECT COALESCE(state, '') FROM orders
		WHERE order_id = ? AND merchant_id = ?
		FOR UPDATE`, orderID, merchantID).Scan(&state)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, models.ErrNotFound
		}
		return 0, fmt.Errorf("InsertOrderFee: lecture de la commande %s: %w", orderID, err)
	}
	if state == "CLOSED" {
		return 0, models.ErrOrderClosed
	}

	var id int64
	err = db.QueryRowContext(ctx, `
		INSERT INTO order_fees (order_id, merchant_id, fee_type, label, amount, tva_id, tva_rate, source)
		VALUES (?, ?, ?, ?, ?, ?, ?, 'app')
		RETURNING id`,
		orderID, merchantID, fee.Type, strings.TrimSpace(fee.Label), fee.Amount, fee.TVAID, *fee.TVARate,
	).Scan(&id)
	if err != nil {
		if dbx.IsMissingSchema(err) {
			return 0, ErrOrderFeesMissing
		}
		return 0, fmt.Errorf("InsertOrderFee: commande %s: %w", orderID, err)
	}
	return id, nil
}

// warnIgnoredFees signale un champ « fees » envoyé par un client : il est
// ignoré, seuls le serveur et le calcul du prix créent des lignes de frais
// (docs/lignes-de-frais.md §7.2). Un tableau vide ou null ne dit rien.
func warnIgnoredFees(ctx context.Context, req *models.RequestObject) {
	if req == nil {
		return
	}
	raw := strings.TrimSpace(string(req.Order.IgnoredFees))
	if raw == "" || raw == "null" || raw == "[]" {
		return
	}
	logger.FromContext(ctx).Warn("order: champ fees envoyé par le client, ignoré",
		zap.String("merchant_id", req.MerchantID), zap.Int("bytes", len(raw)))
}
