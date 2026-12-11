package models

// Lignes de frais d'une commande (table order_fees, docs/lignes-de-frais.md).
// Un frais n'est pas un produit : pas de stock, pas de fidélité, pas de
// remise, pas de production.
//
// Lot C1 : la livraison reste dans orders.delivery_fees ; seules les lignes
// d'un autre type (no_show, créées par le serveur au lot D) existent. Chaque
// lecteur d'argent lit orders.delivery_fees plus les lignes dont le type
// n'est pas delivery.

// OrderFee est une ligne de frais. Amount est TTC, en centimes. TVARate est
// le taux (%) figé, ou à défaut celui de la catégorie TVAID.
type OrderFee struct {
	ID      int64    `json:"id"`
	Type    string   `json:"type"` // OrderFeeTypeDelivery | OrderFeeTypeNoShow
	Label   string   `json:"label"`
	Amount  int64    `json:"amount"`
	TVAID   *int     `json:"tva_id,omitempty"`
	TVARate *float64 `json:"tva_rate,omitempty"`
}

const (
	OrderFeeTypeDelivery = "delivery"
	OrderFeeTypeNoShow   = "no_show"
)

// OrderFeeTVARateSQL renvoie l'expression SQL du taux (%) d'une ligne de
// frais : figé sur la ligne ou, à défaut, celui de sa catégorie. feeAlias =
// order_fees, categoryAlias = tva_categories jointe sur tva_id. Même
// convention que DeliveryFeesTVARateSQL.
func OrderFeeTVARateSQL(feeAlias, categoryAlias string) string {
	return "COALESCE(" + feeAlias + ".tva_rate, " + categoryAlias + ".tva_rate)"
}

// OtherOrderFeesSQL est la condition SQL des lignes que les lecteurs d'argent
// ajoutent à orders.delivery_fees tant que la livraison n'est pas en lignes
// (lot C1) : toutes sauf la livraison.
func OtherOrderFeesSQL(feeAlias string) string {
	return feeAlias + ".fee_type <> '" + OrderFeeTypeDelivery + "'"
}
