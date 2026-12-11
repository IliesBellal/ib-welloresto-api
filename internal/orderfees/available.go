// Package orderfees dit si la table order_fees existe (migration
// 238_order_fees, docs/lignes-de-frais.md, lot C1).
//
// Les lecteurs d'argent (ticket, empreinte fiscale, rapports, analyses,
// export comptable, archive) n'ajoutent les lignes de frais que si la table
// existe. Code déployé par erreur avant la migration : aucune requête ne
// vise une table absente (une erreur dans une transaction la rendrait
// inutilisable), tout se comporte comme avant le lot, et l'équipe est
// alertée une fois (diagnostic order_fees_table_missing).
package orderfees

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/diagnostics"
	"welloresto-api/internal/logger"

	"go.uber.org/zap"
)

// DiagnosticTableMissing : la table order_fees est absente (migration 238
// pas jouée). Sévérité error : quelqu'un doit jouer la migration.
const DiagnosticTableMissing = "order_fees_table_missing"

// recheckAbsent : délai avant de vérifier à nouveau une table absente, pour
// qu'elle soit vue sans redémarrage une fois la migration jouée.
const recheckAbsent = time.Minute

// QueryRower : *sql.DB, *sql.Tx ou *dbx.DB.
type QueryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

var (
	mu        sync.Mutex
	present   bool      // vue une fois : gardée pour la vie du processus
	checkedAt time.Time // dernière vérification d'une table absente
	reported  bool      // absence déjà signalée
	forced    *bool     // tests
)

// Available dit si la table order_fees existe. Une seule requête légère
// (to_regclass) tant qu'elle n'a pas été vue, au plus une par minute ; plus
// aucune ensuite. Faux hors Postgres (MySQL n'est plus en service) et si la
// vérification échoue : on retombe alors sur la lecture d'avant le lot.
func Available(ctx context.Context, db QueryRower) bool {
	mu.Lock()
	switch {
	case forced != nil:
		v := *forced
		mu.Unlock()
		return v
	case present:
		mu.Unlock()
		return true
	case dbx.ActiveDialect() != dbx.Postgres,
		!checkedAt.IsZero() && time.Since(checkedAt) < recheckAbsent:
		mu.Unlock()
		return false
	}
	mu.Unlock()

	var ok bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('order_fees') IS NOT NULL`).Scan(&ok); err != nil {
		logger.FromContext(ctx).Warn("order_fees: vérification de la table impossible, lignes de frais ignorées", zap.Error(err))
		return false
	}

	mu.Lock()
	present = ok
	checkedAt = time.Now()
	report := !ok && !reported
	if report {
		reported = true
	}
	mu.Unlock()

	if report {
		logger.FromContext(ctx).Error("order_fees: table absente, lignes de frais ignorées jusqu'à la migration 238_order_fees")
		diagnostics.Record(ctx, diagnostics.Event{
			Kind:        DiagnosticTableMissing,
			Severity:    diagnostics.SeverityError,
			SubjectType: "migration",
			SubjectID:   "238_order_fees",
		})
	}
	return ok
}

// SetForTest fixe la réponse d'Available ; la fonction renvoyée rétablit
// l'état d'avant.
func SetForTest(v bool) (restore func()) {
	mu.Lock()
	prev := forced
	forced = &v
	mu.Unlock()
	return func() {
		mu.Lock()
		forced = prev
		mu.Unlock()
	}
}

// resetForTest oublie toute vérification (tests du paquet).
func resetForTest() {
	mu.Lock()
	present, checkedAt, reported, forced = false, time.Time{}, false, nil
	mu.Unlock()
}
