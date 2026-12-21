package bookings

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore/tables"
	"welloresto-api/internal/utils/dbutils"
)

// Réglages du placement (docs/reservation-tables-v2.md §3) : type de
// remplissage (dans PUT /bookings/settings), ordre de priorité des salles et
// des tables et couverts minimum par table
// (GET / PUT /bookings/settings/table-priority).

var errPlacementMigration = &TableModeError{http.StatusConflict, "placement_migration_pending",
	"Ce réglage sera disponible après la prochaine mise à jour du serveur."}

var errPriorityUnknownTable = &TableModeError{http.StatusBadRequest, "unknown_table",
	"Une salle ou une table de la liste n'existe plus. Rechargez la page."}

// validFillMode : valeur connue (nil = inchangé).
func validFillMode(v *string) (string, error) {
	if v == nil {
		return "", nil
	}
	m := strings.TrimSpace(*v)
	switch tables.FillMode(m) {
	case tables.FillBestFit, tables.FillAvoidJoining, tables.FillPriority:
		return m, nil
	}
	return "", models.ErrInvalidInput
}

// ReadFillMode : type de remplissage (best_fit sans migration 250).
func (r *BookingsRepository) ReadFillMode(ctx context.Context, merchantID string) string {
	var raw string
	sctx := dbutils.WithSavepoints(ctx)
	_ = dbutils.Isolated(sctx, func() error {
		return dbx.GetDB(sctx, r.database).QueryRowContext(sctx, `
			SELECT COALESCE(to_jsonb(bs)->>'table_fill_mode', '') FROM bookings_settings bs
			WHERE bs.merchant_id = ? ORDER BY bs.id LIMIT 1`, merchantID).Scan(&raw)
	})
	return string(tables.ParseFillMode(raw))
}

// SetFillMode écrit le type de remplissage sur la ligne de réglages lue
// partout (la plus ancienne).
func (r *BookingsRepository) SetFillMode(ctx context.Context, merchantID, mode string) error {
	_, err := dbx.GetDB(ctx, r.database).ExecContext(ctx, `
		UPDATE bookings_settings SET table_fill_mode = ?
		WHERE id = (SELECT id FROM bookings_settings WHERE merchant_id = ? ORDER BY id LIMIT 1)`, mode, merchantID)
	if dbx.IsMissingSchema(err) {
		if mode == string(tables.FillBestFit) {
			return nil // déjà la valeur par défaut
		}
		return errPlacementMigration
	}
	return err
}

// PriorityTable : une table dans l'ordre de priorité.
type PriorityTable struct {
	LocationID   string `json:"location_id"`
	LocationName string `json:"location_name,omitempty"`
	Seats        int    `json:"seats,omitempty"`
	WalkInOnly   bool   `json:"walk_in_only,omitempty"`
	// MinCovers : groupe minimum en ligne et au placement automatique ;
	// 0 = aucun.
	MinCovers int `json:"booking_min_covers"`
}

// PriorityFloor : une salle et ses tables, dans l'ordre.
type PriorityFloor struct {
	FloorID string          `json:"floor_id"`
	Name    string          `json:"name,omitempty"`
	Tables  []PriorityTable `json:"tables"`
}

// TablePriority : GET et PUT /bookings/settings/table-priority.
type TablePriority struct {
	FillMode string          `json:"table_fill_mode,omitempty"`
	Floors   []PriorityFloor `json:"floors"`
}

// GetTablePriority : salles puis tables dans l'ordre utilisé par le
// placement (sans réglage : l'ordre du plan).
func (r *BookingsRepository) GetTablePriority(ctx context.Context, merchantID string) (*TablePriority, error) {
	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, `
		SELECT f.id::text, f.name, l.location_id::text, l.location_name, l.seats,
		       COALESCE(l.attributes->>'walk_in_only', '') = 'true',
		       COALESCE((to_jsonb(l)->>'booking_min_covers')::int, 0)
		FROM locations l
		INNER JOIN floors f ON f.id = l.floor_id AND f.enabled IS TRUE
		WHERE l.merchant_id = ? AND l.enabled IS TRUE AND l.seats > 0
		ORDER BY (to_jsonb(f)->>'booking_priority')::int NULLS LAST, f.id,
		         (to_jsonb(l)->>'booking_priority')::int NULLS LAST, l.location_order, l.location_id`, merchantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &TablePriority{Floors: []PriorityFloor{}}
	for rows.Next() {
		var floorID, floorName string
		var t PriorityTable
		if err := rows.Scan(&floorID, &floorName, &t.LocationID, &t.LocationName, &t.Seats, &t.WalkInOnly, &t.MinCovers); err != nil {
			return nil, err
		}
		if n := len(out.Floors); n == 0 || out.Floors[n-1].FloorID != floorID {
			out.Floors = append(out.Floors, PriorityFloor{FloorID: floorID, Name: floorName, Tables: []PriorityTable{}})
		}
		f := &out.Floors[len(out.Floors)-1]
		f.Tables = append(f.Tables, t)
	}
	return out, rows.Err()
}

// PutTablePriority écrit l'ordre des salles, celui des tables dans chaque
// salle et les couverts minimum. Une salle ou une table absente de la liste
// garde son rang ; une inconnue (d'un autre établissement, supprimée) fait
// tout refuser.
func (r *BookingsRepository) PutTablePriority(ctx context.Context, merchantID string, in *TablePriority) error {
	return dbutils.RunInTx(ctx, r.database, func(txCtx context.Context) error {
		db := dbx.GetDB(txCtx, r.database)
		for fi, f := range in.Floors {
			floorID, err := strconv.ParseInt(strings.TrimSpace(f.FloorID), 10, 64)
			if err != nil {
				return errPriorityUnknownTable
			}
			res, err := db.ExecContext(txCtx, `UPDATE floors SET booking_priority = ? WHERE id = ? AND merchant_id = ?`, fi+1, floorID, merchantID)
			if err := priorityWriteErr(res, err); err != nil {
				return err
			}
			for ti, t := range f.Tables {
				tableID, err := strconv.ParseInt(strings.TrimSpace(t.LocationID), 10, 64)
				if err != nil || t.MinCovers < 0 {
					return models.ErrInvalidInput
				}
				var minCovers interface{}
				if t.MinCovers > 0 {
					minCovers = t.MinCovers
				}
				res, err := db.ExecContext(txCtx, `
					UPDATE locations SET booking_priority = ?, booking_min_covers = CAST(? AS integer)
					WHERE location_id = ? AND merchant_id = ? AND floor_id = ?`,
					ti+1, minCovers, tableID, merchantID, floorID)
				if err := priorityWriteErr(res, err); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func priorityWriteErr(res interface{ RowsAffected() (int64, error) }, err error) error {
	if dbx.IsMissingSchema(err) {
		return errPlacementMigration
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errPriorityUnknownTable
	}
	return nil
}

func (s *BookingsService) GetTablePriority(ctx context.Context) (*TablePriority, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	out, err := s.repo.GetTablePriority(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}
	out.FillMode = s.repo.ReadFillMode(ctx, user.MerchantID)
	return out, nil
}

func (s *BookingsService) PutTablePriority(ctx context.Context, in *TablePriority) (*TablePriority, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if in == nil {
		return nil, models.ErrInvalidInput
	}
	mode := in.FillMode
	var modePtr *string
	if mode != "" {
		modePtr = &mode
	}
	fill, err := validFillMode(modePtr)
	if err != nil {
		return nil, err
	}
	if err := s.repo.PutTablePriority(ctx, user.MerchantID, in); err != nil {
		return nil, err
	}
	if fill != "" {
		if err := s.repo.SetFillMode(ctx, user.MerchantID, fill); err != nil {
			return nil, err
		}
	}
	return s.GetTablePriority(ctx)
}

// sendTableModeError : refus présenté tel quel ; faux si err n'en est pas un.
func sendTableModeError(w http.ResponseWriter, action string, err error) bool {
	var tme *TableModeError
	if !errors.As(err, &tme) {
		return false
	}
	models.SendJSON(w, tme.HTTPStatus, "bookings", action, map[string]string{
		"status": tme.Code, "error": tme.Code, "message": tme.Message,
	})
	return true
}

// GetTablePriority : GET /bookings/settings/table-priority.
func (h *BookingsHandler) GetTablePriority(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.GetTablePriority(r.Context())
	if err != nil {
		models.SendErrorJSON(w, "bookings", "get_table_priority", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "bookings", "get_table_priority", out)
}

// PutTablePriority : PUT /bookings/settings/table-priority.
func (h *BookingsHandler) PutTablePriority(w http.ResponseWriter, r *http.Request) {
	var in TablePriority
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		models.SendJSON(w, http.StatusBadRequest, "bookings", "put_table_priority", map[string]string{"error": "invalid_request"})
		return
	}
	out, err := h.svc.PutTablePriority(r.Context(), &in)
	if err != nil {
		if sendTableModeError(w, "put_table_priority", err) {
			return
		}
		models.SendErrorJSON(w, "bookings", "put_table_priority", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "bookings", "put_table_priority", out)
}
