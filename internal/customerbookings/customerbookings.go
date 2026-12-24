// Package customerbookings compte les réservations d'un client. Package
// feuille (dbx seul) : customers ne peut pas importer bookingcore, qui importe
// déjà customers.
package customerbookings

import (
	"context"
	"fmt"

	"welloresto-api/internal/database/dbx"
)

// Nombre de réservations d'un client (« 3 résas » en caisse), calculé à la
// lecture depuis bookings. La colonne customer.customer_nb_bookings n'est
// écrite par aucun code : elle vaut toujours 0 et ne doit plus être lue.
//
// Une réservation compte tant qu'elle n'est ni annulée, ni refusée, ni
// absente (no_show), ni en attente de la carte de son client
// (awaiting_guarantee, invisible du personnel) : les réservations à venir et
// celles du jour comptent, comme celle que le personnel a sous les yeux.

// NormalizedStatusSQL : expression SQL du statut de column ramené au
// vocabulaire cible (bookingcore.NormalizedStatusSQL y renvoie).
func NormalizedStatusSQL(column string) string {
	return `CASE ` + column + ` WHEN 'PENDING_APPROVAL' THEN 'pending' WHEN 'ACCEPTED' THEN 'confirmed'` +
		` WHEN 'ORDER_OPEN' THEN 'seated' WHEN '0' THEN 'completed' WHEN 'CANCELED' THEN 'cancelled'` +
		` WHEN 'DENIED' THEN 'denied' ELSE ` + column + ` END`
}

// customerCountedStatusesSQL : condition SQL « cette réservation compte »
// sur la colonne de statut column (alias historiques normalisés).
func customerCountedStatusesSQL(column string) string {
	return `(` + NormalizedStatusSQL(column) + `) NOT IN ('cancelled', 'denied', 'no_show', 'awaiting_guarantee')`
}

// CountSQL : sous-requête scalaire du nombre de réservations
// du client dont l'identifiant est customerIDExpr (ex. « c.customer_id »).
// Pour une liste courte ; pour beaucoup de clients, Counts.
func CountSQL(customerIDExpr string) string {
	return `(SELECT COUNT(*) FROM bookings cb WHERE cb.customer_id = ` + customerIDExpr +
		` AND ` + customerCountedStatusesSQL("cb.status") + `)`
}

// Counts renvoie le nombre de réservations de chacun des
// clients demandés (absent de la map = aucune) en une seule requête.
func Counts(ctx context.Context, db *dbx.DB, customerIDs []int64) (map[int64]int, error) {
	out := make(map[int64]int, len(customerIDs))
	if len(customerIDs) == 0 {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `
		SELECT cb.customer_id, COUNT(*) FROM bookings cb
		WHERE cb.customer_id = ANY(?) AND `+customerCountedStatusesSQL("cb.status")+`
		GROUP BY cb.customer_id`, customerIDs)
	if err != nil {
		return nil, fmt.Errorf("customerbookings: counts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("customerbookings: counts: %w", err)
		}
		out[id] = n
	}
	return out, rows.Err()
}
