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

	// TVACategoryNoShowID : catégorie de TVA des frais de non-présentation
	// (tva_categories.tva_id, migration 239), comme -1 pour la livraison. Son
	// taux est lu en base, jamais écrit dans le code.
	TVACategoryNoShowID = -2
)

// NotBookingFeeOrderSQL : condition SQL « la commande n'est pas une commande
// de frais de réservation » (canal RESERVATION, prélèvement d'une empreinte,
// docs/reservation-empreinte.md §8.5). Une telle commande compte dans le
// chiffre d'affaires et la TVA, jamais dans la fidélité, les statistiques
// client, les demandes d'avis, ni le nombre de commandes. orderAlias vide :
// colonne sans préfixe.
func NotBookingFeeOrderSQL(orderAlias string) string {
	col := "order_source"
	if orderAlias != "" {
		col = orderAlias + ".order_source"
	}
	return "COALESCE(" + col + ", '') <> '" + ReservationCashRegisterID + "'"
}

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
