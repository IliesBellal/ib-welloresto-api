package bookingcore

import (
	"context"
	"database/sql"

	"welloresto-api/internal/utils/dbutils"
)

// CapacityLockKey est la clé du verrou consultatif qui sérialise, pour un
// établissement, le calcul des places restantes et l'écriture d'une
// réservation (docs/robustesse-alertes.md, A4).
func CapacityLockKey(merchantID string) string {
	return "booking-capacity:" + merchantID
}

// WithCapacityLock exécute fn dans une transaction qui détient le verrou de
// capacité de l'établissement : deux demandes simultanées ne peuvent plus voir
// la même dernière place libre et la prendre toutes les deux. La seconde
// attend la fin de la première (quelques requêtes), puis relit les
// réservations à jour.
//
// Rien d'externe dans fn (e-mail, SMS, notification, Redis) : ils partent
// après, une fois la transaction validée. Une transaction déjà ouverte dans
// ctx est réutilisée.
func WithCapacityLock(ctx context.Context, db *sql.DB, merchantID string, fn func(txCtx context.Context) error) error {
	return dbutils.RunInTxLocked(ctx, db, CapacityLockKey(merchantID), fn)
}
