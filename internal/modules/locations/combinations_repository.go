package locations

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"strconv"
	"strings"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/modules/bookingcore/tables"
)

// Accès SQL des combinaisons de tables (lot E, docs/reservation-tables.md §4).
// location_ids est un integer[] : lu par array_to_string, écrit sous la forme
// '{1,2}' (CAST(? AS integer[])), sans type de tableau propre au pilote.

// planTable : une table active du plan, avec sa salle et ses places.
type planTable struct {
	FloorID string
	Seats   int
}

// loadPlanGeometry relit les tables actives (avec une salle) et les obstacles
// actifs de l'établissement, tels que publiés.
func (r *LocationsRepository) loadPlanGeometry(ctx context.Context, merchantID string) ([]tables.TableGeom, []tables.ObstacleGeom, error) {
	db := dbx.GetDB(ctx, r.db)
	rows, err := db.QueryContext(ctx, `
		SELECT location_id, floor_id, seats, current_x, current_y, current_width, current_height, angle
		FROM locations
		WHERE merchant_id = ? AND enabled IS TRUE AND floor_id IS NOT NULL`, merchantID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	nan := func(v sql.NullFloat64) float64 {
		if !v.Valid {
			return math.NaN() // table sans position : ignorée par le calcul
		}
		return v.Float64
	}
	var list []tables.TableGeom
	for rows.Next() {
		var id, floor int64
		var seats int
		var x, y, w, h, angle sql.NullFloat64
		if err := rows.Scan(&id, &floor, &seats, &x, &y, &w, &h, &angle); err != nil {
			return nil, nil, err
		}
		list = append(list, tables.TableGeom{
			ID: strconv.FormatInt(id, 10), FloorID: strconv.FormatInt(floor, 10), Seats: seats,
			X: nan(x), Y: nan(y), W: nan(w), H: nan(h), Angle: angle.Float64,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	obstacles, err := r.GetObstaclesByMerchant(ctx, merchantID)
	if err != nil {
		return nil, nil, err
	}
	geoms := make([]tables.ObstacleGeom, 0, len(obstacles))
	for _, o := range obstacles {
		geoms = append(geoms, tables.ObstacleGeom{
			FloorID: o.FloorID, Type: string(o.Type), X: o.X, Y: o.Y, W: o.Width, H: o.Height, Angle: o.Angle,
		})
	}
	return list, geoms, nil
}

// activePlanTables : tables actives rattachées à une salle, par identifiant.
func (r *LocationsRepository) activePlanTables(ctx context.Context, merchantID string) (map[string]planTable, error) {
	db := dbx.GetDB(ctx, r.db)
	rows, err := db.QueryContext(ctx, `
		SELECT location_id, floor_id, seats
		FROM locations
		WHERE merchant_id = ? AND enabled IS TRUE AND floor_id IS NOT NULL`, merchantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]planTable{}
	for rows.Next() {
		var id, floor int64
		var seats int
		if err := rows.Scan(&id, &floor, &seats); err != nil {
			return nil, err
		}
		out[strconv.FormatInt(id, 10)] = planTable{FloorID: strconv.FormatInt(floor, 10), Seats: seats}
	}
	return out, rows.Err()
}

const combinationColumns = `id, floor_id, array_to_string(location_ids, ','), seats, seats_overridden, source, enabled`

func scanCombination(scan func(...any) error) (TableCombination, error) {
	var c TableCombination
	var floor int64
	var ids string
	if err := scan(&c.ID, &floor, &ids, &c.Seats, &c.SeatsOverridden, &c.Source, &c.Enabled); err != nil {
		return c, err
	}
	c.FloorID = strconv.FormatInt(floor, 10)
	c.LocationIDs = strings.Split(ids, ",")
	return c, nil
}

// ListCombinations : combinaisons de l'établissement, actives ou non, des plus
// petites aux plus grandes.
func (r *LocationsRepository) ListCombinations(ctx context.Context, merchantID string) ([]TableCombination, error) {
	db := dbx.GetDB(ctx, r.db)
	rows, err := db.QueryContext(ctx, `
		SELECT `+combinationColumns+`
		FROM table_combinations
		WHERE merchant_id = ?
		ORDER BY seats, location_ids`, merchantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TableCombination{}
	for rows.Next() {
		c, err := scanCombination(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetCombination : nil sans erreur quand elle n'existe pas (ou pas pour cet
// établissement).
func (r *LocationsRepository) GetCombination(ctx context.Context, merchantID string, id int64) (*TableCombination, error) {
	db := dbx.GetDB(ctx, r.db)
	c, err := scanCombination(db.QueryRowContext(ctx, `
		SELECT `+combinationColumns+`
		FROM table_combinations
		WHERE merchant_id = ? AND id = ?`, merchantID, id).Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// arrayLiteral : identifiants numériques triés → '{1,2}'.
func arrayLiteral(ids []string) string {
	return "{" + strings.Join(ids, ",") + "}"
}

func (r *LocationsRepository) insertCombination(ctx context.Context, merchantID, floorID string, ids []string, seats int, overridden bool, source string) (int64, error) {
	db := dbx.GetDB(ctx, r.db)
	var id int64
	err := db.QueryRowContext(ctx, `
		INSERT INTO table_combinations (merchant_id, floor_id, location_ids, seats, seats_overridden, source)
		VALUES (?, CAST(? AS INTEGER), CAST(? AS INTEGER[]), ?, ?, ?)
		ON CONFLICT (merchant_id, location_ids) DO NOTHING
		RETURNING id`, merchantID, floorID, arrayLiteral(ids), seats, overridden, source).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil // déjà là
	}
	return id, err
}

// UpdateCombination : places (marquées saisies à la main) et/ou activation.
func (r *LocationsRepository) UpdateCombination(ctx context.Context, merchantID string, id int64, enabled *bool, seats *int) error {
	db := dbx.GetDB(ctx, r.db)
	_, err := db.ExecContext(ctx, `
		UPDATE table_combinations
		SET enabled = COALESCE(?, enabled),
		    seats = COALESCE(?, seats),
		    seats_overridden = seats_overridden OR CAST(? AS INTEGER) IS NOT NULL,
		    updated_at = now()
		WHERE merchant_id = ? AND id = ?`, enabled, seats, seats, merchantID, id)
	return err
}

func (r *LocationsRepository) DeleteCombination(ctx context.Context, merchantID string, id int64) error {
	db := dbx.GetDB(ctx, r.db)
	_, err := db.ExecContext(ctx, `DELETE FROM table_combinations WHERE merchant_id = ? AND id = ?`, merchantID, id)
	return err
}

// combinationsLockKey : un seul calcul ou une seule création à la fois par
// établissement (deux publications rapprochées, publication + « Recalculer »).
func combinationsLockKey(merchantID string) string {
	return "table-combinations:" + merchantID
}

// reconcileCombinations applique le résultat du calcul (§4.2) dans la
// transaction de txCtx :
//   - auto calculée et absente → insérée ;
//   - auto toujours calculée → gardée (désactivation et places saisies
//     conservées) ;
//   - auto qui n'est plus calculée → supprimée ;
//   - manual → gardée tant que ses tables sont actives et dans une même salle ;
//   - places recalculées là où elles n'ont pas été saisies.
func (r *LocationsRepository) reconcileCombinations(ctx context.Context, merchantID string, computed []tables.ComputedCombination, active map[string]planTable) error {
	existing, err := r.ListCombinations(ctx, merchantID)
	if err != nil {
		return err
	}
	db := dbx.GetDB(ctx, r.db)

	wanted := map[string]tables.ComputedCombination{}
	for _, c := range computed {
		wanted[strings.Join(c.LocationIDs, ",")] = c
	}

	for _, c := range existing {
		key := strings.Join(c.LocationIDs, ",")
		floor, seats, ok := combinationOnPlan(c.LocationIDs, active)
		_, stillComputed := wanted[key]
		delete(wanted, key)
		if (c.Source == "auto" && !stillComputed) || !ok {
			if _, err := db.ExecContext(ctx, `DELETE FROM table_combinations WHERE id = ?`, c.ID); err != nil {
				return err
			}
			continue
		}
		if c.FloorID != floor || (!c.SeatsOverridden && c.Seats != seats) {
			if c.SeatsOverridden {
				seats = c.Seats
			}
			if _, err := db.ExecContext(ctx, `
				UPDATE table_combinations SET floor_id = CAST(? AS INTEGER), seats = ?, updated_at = now()
				WHERE id = ?`, floor, seats, c.ID); err != nil {
				return err
			}
		}
	}

	// Ordre stable pour des insertions reproductibles.
	keys := make([]string, 0, len(wanted))
	for k := range wanted {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		c := wanted[k]
		if _, err := r.insertCombination(ctx, merchantID, c.FloorID, c.LocationIDs, c.Seats, false, "auto"); err != nil {
			return err
		}
	}
	return nil
}

// combinationOnPlan : salle commune et somme des places de tables toutes
// actives ; ok = false sinon.
func combinationOnPlan(ids []string, active map[string]planTable) (floor string, seats int, ok bool) {
	for i, id := range ids {
		t, found := active[id]
		if !found || (i > 0 && t.FloorID != floor) {
			return "", 0, false
		}
		floor = t.FloorID
		seats += t.Seats
	}
	return floor, seats, len(ids) >= 2
}
