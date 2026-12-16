// Package tableordering : QR codes de table et appels des tables (serveur,
// addition) de la commande à table ScanNOrder (docs/commande-a-table.md).
// La note elle-même (création, ajout de lignes) vit dans order_life_cycle,
// la partie publique dans scannorder.
package tableordering

import "time"

// Types d'appel d'une table.
const (
	CallWaiter = "waiter"
	CallBill   = "bill"
)

// callLifetime : un appel non éteint par la caisse disparaît seul.
const callLifetime = 30 * time.Minute

// ValidCallType : type d'appel accepté.
func ValidCallType(t string) bool {
	return t == CallWaiter || t == CallBill
}

// TableCall : appel en cours d'une table.
type TableCall struct {
	LocationID string    `json:"location_id"`
	Type       string    `json:"type"`
	CalledAt   time.Time `json:"called_at"`
}

// TableQRCode : QR d'une table et son adresse publique.
type TableQRCode struct {
	LocationID   string  `json:"location_id"`
	LocationName string  `json:"location_name"`
	FloorID      *string `json:"floor_id"`
	Code         string  `json:"code"`
	URL          *string `json:"url"`
}

// CreatePrintedQRCodesRequest : corps de POST /locations/qrcodes. Vide =
// toutes les tables du plan.
type CreatePrintedQRCodesRequest struct {
	LocationIDs []string `json:"location_ids"`
}
