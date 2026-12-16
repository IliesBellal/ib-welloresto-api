package tableordering

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/models"
	"welloresto-api/internal/utils/dbutils"
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

// ---- Appels ----------------------------------------------------------------

// InsertCall enregistre l'appel. created = faux quand un appel du même type est
// déjà en cours (pas de nouvelle notification) ; un appel expiré est relancé.
func (r *Repository) InsertCall(ctx context.Context, merchantID, locationID, callType string) (created bool, err error) {
	db := dbx.GetDB(ctx, r.db)
	var one int
	err = db.QueryRowContext(ctx, `
		INSERT INTO table_calls (merchant_id, location_id, call_type, called_at)
		VALUES (?, CAST(? AS integer), ?, now())
		ON CONFLICT (merchant_id, location_id, call_type) DO UPDATE SET called_at = now()
		WHERE table_calls.called_at < now() - make_interval(mins => CAST(? AS integer))
		RETURNING 1`,
		merchantID, locationID, callType, int(callLifetime.Minutes())).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("insert table call: %w", err)
	}
	return true, nil
}

// ListCalls : appels en cours de l'établissement (non expirés).
func (r *Repository) ListCalls(ctx context.Context, merchantID string) ([]TableCall, error) {
	db := dbx.GetDB(ctx, r.db)
	rows, err := db.QueryContext(ctx, `
		SELECT CAST(location_id AS TEXT), call_type, called_at
		FROM table_calls
		WHERE merchant_id = ? AND called_at >= now() - make_interval(mins => CAST(? AS integer))
		ORDER BY called_at ASC`, merchantID, int(callLifetime.Minutes()))
	if err != nil {
		return nil, fmt.Errorf("list table calls: %w", err)
	}
	defer rows.Close()
	calls := []TableCall{}
	for rows.Next() {
		var c TableCall
		if err := rows.Scan(&c.LocationID, &c.Type, &c.CalledAt); err != nil {
			return nil, err
		}
		calls = append(calls, c)
	}
	return calls, rows.Err()
}

// ActiveCalls : types d'appel en cours pour une table.
func (r *Repository) ActiveCalls(ctx context.Context, merchantID, locationID string) (map[string]bool, error) {
	db := dbx.GetDB(ctx, r.db)
	rows, err := db.QueryContext(ctx, `
		SELECT call_type FROM table_calls
		WHERE merchant_id = ? AND location_id = CAST(? AS integer)
		  AND called_at >= now() - make_interval(mins => CAST(? AS integer))`,
		merchantID, locationID, int(callLifetime.Minutes()))
	if err != nil {
		return nil, fmt.Errorf("active table calls: %w", err)
	}
	defer rows.Close()
	active := map[string]bool{}
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		active[t] = true
	}
	return active, rows.Err()
}

// DismissCalls éteint les appels d'une table. removed = il y en avait.
func (r *Repository) DismissCalls(ctx context.Context, merchantID, locationID string) (bool, error) {
	db := dbx.GetDB(ctx, r.db)
	res, err := db.ExecContext(ctx,
		`DELETE FROM table_calls WHERE merchant_id = ? AND location_id = CAST(? AS integer)`, merchantID, locationID)
	if err != nil {
		return false, fmt.Errorf("dismiss table calls: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ---- Tables -----------------------------------------------------------------

// tableExists : table active du plan de l'établissement.
func (r *Repository) tableExists(ctx context.Context, merchantID, locationID string) (bool, error) {
	db := dbx.GetDB(ctx, r.db)
	var ok bool
	err := db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM locations
		               WHERE location_id = CAST(? AS integer) AND merchant_id = ? AND enabled IS TRUE)`,
		locationID, merchantID).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("table exists: %w", err)
	}
	return ok, nil
}

// openOrderID : note ouverte de la table (même définition que le plan de
// salle), "" si libre.
func (r *Repository) openOrderID(ctx context.Context, merchantID, locationID string) (string, error) {
	db := dbx.GetDB(ctx, r.db)
	var id string
	err := db.QueryRowContext(ctx, `
		SELECT CAST(o.order_id AS TEXT)
		FROM order_location ol
		INNER JOIN orders o ON o.order_id = ol.order_id
		WHERE ol.location_id = CAST(? AS integer) AND o.merchant_id = ?
		  AND o.state NOT IN ('DELETED','DONE','CANCELED','CLOSED')
		ORDER BY o.creation_date DESC
		LIMIT 1`, locationID, merchantID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("open table order: %w", err)
	}
	return id, nil
}

// ---- QR codes -------------------------------------------------------------

// insertQRCode crée un QR de table (code aléatoire : un code lisible se
// devinerait pour commander à la table).
func (r *Repository) insertQRCode(ctx context.Context, merchantID, locationID string, orderID *string, printed bool) (string, error) {
	db := dbx.GetDB(ctx, r.db)
	var code string
	err := db.QueryRowContext(ctx, `
		INSERT INTO qrcodes (merchant_id, code, location_id, printed, order_id)
		VALUES (?, CAST(gen_random_uuid() AS TEXT), CAST(? AS integer), ?, CAST(? AS integer))
		RETURNING code`, merchantID, locationID, printed, orderID).Scan(&code)
	if err != nil {
		return "", fmt.Errorf("insert table qr code: %w", err)
	}
	return code, nil
}

// posQRCode : QR de caisse déjà affiché pour cette note (ou pour la table
// libre), "" sinon.
func (r *Repository) posQRCode(ctx context.Context, merchantID, locationID, orderID string) (string, error) {
	db := dbx.GetDB(ctx, r.db)
	var code string
	var err error
	if orderID != "" {
		err = db.QueryRowContext(ctx, `
			SELECT code FROM qrcodes
			WHERE merchant_id = ? AND order_id = CAST(? AS integer) AND NOT printed AND NOT deleted
			ORDER BY qr_id DESC LIMIT 1`, merchantID, orderID).Scan(&code)
	} else {
		err = db.QueryRowContext(ctx, `
			SELECT code FROM qrcodes
			WHERE merchant_id = ? AND location_id = CAST(? AS integer) AND order_id IS NULL
			  AND NOT printed AND NOT deleted
			  AND creation_date >= now() - interval '2 hours'
			ORDER BY qr_id DESC LIMIT 1`, merchantID, locationID).Scan(&code)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("pos table qr code: %w", err)
	}
	return code, nil
}

// ListPrintedQRCodes : tables du plan et leur QR imprimé en cours (code vide
// si la table n'en a pas encore).
func (r *Repository) ListPrintedQRCodes(ctx context.Context, merchantID string) ([]TableQRCode, error) {
	db := dbx.GetDB(ctx, r.db)
	rows, err := db.QueryContext(ctx, `
		SELECT CAST(l.location_id AS TEXT), l.location_name, CAST(l.floor_id AS TEXT),
		       COALESCE((SELECT q.code FROM qrcodes q
		                 WHERE q.merchant_id = l.merchant_id AND q.location_id = l.location_id
		                   AND q.printed AND NOT q.deleted
		                 ORDER BY q.qr_id DESC LIMIT 1), '')
		FROM locations l
		WHERE l.merchant_id = ? AND l.enabled IS TRUE
		ORDER BY l.location_order ASC, l.location_id ASC`, merchantID)
	if err != nil {
		return nil, fmt.Errorf("list printed qr codes: %w", err)
	}
	defer rows.Close()
	out := []TableQRCode{}
	for rows.Next() {
		var q TableQRCode
		if err := rows.Scan(&q.LocationID, &q.LocationName, &q.FloorID, &q.Code); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// CreateMissingPrintedQRCodes crée un QR imprimé pour chaque table active
// (toutes, ou celles de locationIDs) qui n'en a pas. Renvoie le nombre créé.
func (r *Repository) CreateMissingPrintedQRCodes(ctx context.Context, merchantID string, locationIDs []string) (int, error) {
	created := 0
	err := dbutils.RunInTxLocked(ctx, r.db, "printed_qr:"+merchantID, func(txCtx context.Context) error {
		db := dbx.GetDB(txCtx, r.db)
		query := `
			SELECT CAST(l.location_id AS TEXT) FROM locations l
			WHERE l.merchant_id = ? AND l.enabled IS TRUE
			  AND NOT EXISTS (SELECT 1 FROM qrcodes q
			                  WHERE q.merchant_id = l.merchant_id AND q.location_id = l.location_id
			                    AND q.printed AND NOT q.deleted)`
		args := []interface{}{merchantID}
		if len(locationIDs) > 0 {
			placeholders := make([]string, len(locationIDs))
			for i, id := range locationIDs {
				placeholders[i] = "CAST(? AS integer)"
				args = append(args, id)
			}
			query += ` AND l.location_id IN (` + strings.Join(placeholders, ", ") + `)`
		}
		rows, err := db.QueryContext(txCtx, query, args...)
		if err != nil {
			return fmt.Errorf("tables without printed qr: %w", err)
		}
		var missing []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			missing = append(missing, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range missing {
			if _, err := r.insertQRCode(txCtx, merchantID, id, nil, true); err != nil {
				return err
			}
			created++
		}
		return nil
	})
	return created, err
}

// RegeneratePrintedQRCode révoque le QR imprimé de la table et en crée un
// nouveau. ErrNotFound si la table n'est pas au plan.
func (r *Repository) RegeneratePrintedQRCode(ctx context.Context, merchantID, locationID string) (string, error) {
	var code string
	err := dbutils.RunInTxLocked(ctx, r.db, "printed_qr:"+merchantID, func(txCtx context.Context) error {
		ok, err := r.tableExists(txCtx, merchantID, locationID)
		if err != nil {
			return err
		}
		if !ok {
			return models.ErrNotFound
		}
		db := dbx.GetDB(txCtx, r.db)
		if _, err := db.ExecContext(txCtx, `
			UPDATE qrcodes SET deleted = TRUE
			WHERE merchant_id = ? AND location_id = CAST(? AS integer) AND printed AND NOT deleted`,
			merchantID, locationID); err != nil {
			return fmt.Errorf("revoke printed qr: %w", err)
		}
		code, err = r.insertQRCode(txCtx, merchantID, locationID, nil, true)
		return err
	})
	return code, err
}
