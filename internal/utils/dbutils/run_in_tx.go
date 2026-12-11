package dbutils

import (
	"context"
	"database/sql"
)

// RunInTx exécute une fonction à l'intérieur d'une transaction SQL
func RunInTx(ctx context.Context, db *sql.DB, fn func(txCtx context.Context) error) error {
	// Si on est déjà dans une transaction (imbrication), on exécute juste la fonction
	if ExtractTx(ctx) != nil {
		return fn(ctx)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	// Une panique dans fn ne doit pas laisser la transaction ouverte : sans
	// contexte annulable (tâches planifiées), la connexion resterait prise
	// indéfiniment et le pool (15 connexions) s'épuiserait. La panique continue
	// ensuite son chemin (recover du middleware, de cron ou de safego).
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
	}()

	// On crée un nouveau contexte contenant la transaction
	txCtx := InjectTx(ctx, tx)

	// On exécute ta logique métier (le Service)
	if err := fn(txCtx); err != nil {
		_ = tx.Rollback()
		return err
	}

	return tx.Commit()
}
