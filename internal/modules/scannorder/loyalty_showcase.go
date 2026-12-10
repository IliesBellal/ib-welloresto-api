package scannorder

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/models"
)

// Fidélité sur la carte ScanNOrder (docs/fidelite-parcours-et-cadeaux.md §12) :
// les programmes et leurs règles pour tous les visiteurs, la progression pour
// un client reconnu par le téléphone mémorisé sur son appareil.

// GetLoyaltyPrograms : programmes actifs de l'établissement qui comptent le
// type de commande, avec leur récompense, leurs produits et, pour un
// parcours, leurs étapes.
func (r *Repository) GetLoyaltyPrograms(ctx context.Context, merchantID, orderType string) ([]LoyaltyProgram, error) {
	db := dbx.GetDB(ctx, r.database)
	rows, err := db.QueryContext(ctx, `
		SELECT id, name, description, type, target_value, target_order_type,
		       reward_type, reward_value, max_discount_value, min_order_value, rewards_order_type,
		       COALESCE(journey_end, 'loop')
		FROM customer_loyalty_programs
		WHERE merchant_id = ? AND enabled = TRUE AND available = TRUE
		  AND target_order_type LIKE ?
		ORDER BY name, id`, merchantID, "%"+orderType+"%")
	if err != nil {
		return nil, err
	}
	var result []LoyaltyProgram
	index := map[string]int{}
	for rows.Next() {
		var lp LoyaltyProgram
		var maxDiscount sql.NullInt64
		var end string
		if err := rows.Scan(&lp.ID, &lp.Name, &lp.Description, &lp.Type, &lp.TargetValue, &lp.TargetOrderTypes,
			&lp.Reward.Type, &lp.Reward.Value, &maxDiscount, &lp.Reward.MinOrderValue, &lp.Reward.OrderTypes, &end); err != nil {
			rows.Close()
			return nil, err
		}
		if maxDiscount.Valid && maxDiscount.Int64 > 0 {
			v := int(maxDiscount.Int64)
			lp.Reward.MaxDiscountValue = &v
		}
		lp.Loop = end != "stop"
		index[lp.ID] = len(result)
		result = append(result, lp)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(result) == 0 {
		return result, err
	}
	ids := make([]string, 0, len(result))
	for _, lp := range result {
		ids = append(ids, lp.ID)
	}

	// Produits cibles et offerts, avec leur nom (produits encore actifs).
	for _, q := range []struct {
		table  string
		target bool
	}{{"customer_loyalty_program_target_products", true}, {"customer_loyalty_program_reward_products", false}} {
		prodRows, err := db.QueryContext(ctx, `
			SELECT x.loyalty_program_id, CAST(p.product_id AS TEXT), p.name
			FROM `+q.table+` x
			JOIN products p ON CAST(p.product_id AS TEXT) = CAST(x.product_id AS TEXT) AND p.merchant_id = ?
			WHERE x.loyalty_program_id = ANY(?) AND COALESCE(p.enabled, TRUE) = TRUE
			ORDER BY p.name`, merchantID, ids)
		if err != nil {
			return nil, err
		}
		for prodRows.Next() {
			var programID string
			var ref LoyaltyProductRef
			if err := prodRows.Scan(&programID, &ref.ID, &ref.Name); err != nil {
				prodRows.Close()
				return nil, err
			}
			lp := &result[index[programID]]
			if q.target {
				lp.TargetProducts = append(lp.TargetProducts, ref)
			} else {
				lp.Reward.Products = append(lp.Reward.Products, ref)
			}
		}
		prodRows.Close()
		if err := prodRows.Err(); err != nil {
			return nil, err
		}
	}

	// Étapes des parcours.
	stepRows, err := db.QueryContext(ctx, `
		SELECT id, loyalty_program_id, label, orders_required, reward_type, reward_value,
		       max_discount_value, min_order_value
		FROM customer_loyalty_program_steps
		WHERE loyalty_program_id = ANY(?)
		ORDER BY loyalty_program_id, position`, ids)
	if err != nil {
		return nil, err
	}
	type stepRef struct {
		program int
		step    int
	}
	stepIndex := map[int64]stepRef{}
	var stepIDs []int64
	for stepRows.Next() {
		var id int64
		var programID string
		var st LoyaltyStepSummary
		var maxDiscount sql.NullInt64
		if err := stepRows.Scan(&id, &programID, &st.Label, &st.OrdersRequired, &st.Reward.Type, &st.Reward.Value,
			&maxDiscount, &st.Reward.MinOrderValue); err != nil {
			stepRows.Close()
			return nil, err
		}
		if maxDiscount.Valid && maxDiscount.Int64 > 0 {
			v := int(maxDiscount.Int64)
			st.Reward.MaxDiscountValue = &v
		}
		pi := index[programID]
		st.Reward.OrderTypes = result[pi].Reward.OrderTypes
		result[pi].Steps = append(result[pi].Steps, st)
		stepIndex[id] = stepRef{pi, len(result[pi].Steps) - 1}
		stepIDs = append(stepIDs, id)
	}
	stepRows.Close()
	if err := stepRows.Err(); err != nil || len(stepIDs) == 0 {
		return result, err
	}
	prodRows, err := db.QueryContext(ctx, `
		SELECT sp.step_id, CAST(p.product_id AS TEXT), p.name
		FROM customer_loyalty_program_step_products sp
		JOIN products p ON CAST(p.product_id AS TEXT) = CAST(sp.product_id AS TEXT) AND p.merchant_id = ?
		WHERE sp.step_id = ANY(?) AND COALESCE(p.enabled, TRUE) = TRUE
		ORDER BY p.name`, merchantID, stepIDs)
	if err != nil {
		return nil, err
	}
	defer prodRows.Close()
	for prodRows.Next() {
		var stepID int64
		var ref LoyaltyProductRef
		if err := prodRows.Scan(&stepID, &ref.ID, &ref.Name); err != nil {
			return nil, err
		}
		if at, ok := stepIndex[stepID]; ok {
			st := &result[at.program].Steps[at.step]
			st.Reward.Products = append(st.Reward.Products, ref)
		}
	}
	return result, prodRows.Err()
}

// loyaltyCustomerID : client de l'établissement qui porte ce téléphone, "" si
// aucun. Jamais une fiche Uber Eats ou Deliveroo (FindCustomerByPhone ne lit
// que les fiches de l'établissement).
func (r *Repository) loyaltyCustomerID(ctx context.Context, merchantID, tel string) (string, error) {
	c, err := r.customerRepo.FindCustomerByPhone(ctx, tel, merchantID)
	if errors.Is(err, sql.ErrNoRows) || c == nil || c.CustomerID == nil {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(*c.CustomerID), nil
}

// GetLoyaltyProgressValues : progression brute du client par programme.
func (r *Repository) GetLoyaltyProgressValues(ctx context.Context, customerID string) (map[string]int, error) {
	db := dbx.GetDB(ctx, r.database)
	rows, err := db.QueryContext(ctx, `
		SELECT loyalty_program_id, current_value FROM customer_loyalty_progress WHERE customer_id = ?`, customerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var v int
		if err := rows.Scan(&id, &v); err != nil {
			return nil, err
		}
		out[id] = v
	}
	return out, rows.Err()
}

// GetAvailableLoyaltyRewards : récompenses que le client peut utiliser chez
// l'établissement (non utilisées, non supprimées, non expirées).
func (r *Repository) GetAvailableLoyaltyRewards(ctx context.Context, merchantID, customerID string, now time.Time) ([]LoyaltyAvailableReward, error) {
	db := dbx.GetDB(ctx, r.database)
	rows, err := db.QueryContext(ctx, `
		SELECT CAST(cr.reward_id AS TEXT), cr.reward_type, cr.reward_value, cr.expires_at,
		       COALESCE(cr.reward_order_type, ''),
		       COALESCE((SELECT string_agg(x.product_id, ',' ORDER BY x.product_id) FROM (
		           SELECT CAST(crp.product_id AS TEXT) AS product_id FROM customer_reward_products crp WHERE crp.reward_id = cr.reward_id
		           UNION
		           SELECT CAST(pp.product_id AS TEXT) FROM customer_loyalty_program_reward_products pp
		           WHERE pp.loyalty_program_id = cr.loyalty_program_id
		             AND NOT EXISTS (SELECT 1 FROM customer_reward_products own WHERE own.reward_id = cr.reward_id)
		       ) x), '')
		FROM customer_rewards cr
		LEFT JOIN customer_loyalty_programs clp ON clp.id = cr.loyalty_program_id
		WHERE cr.customer_id = ?
		  AND COALESCE(cr.merchant_id, clp.merchant_id) = ?
		  AND cr.is_used = FALSE AND cr.usage_date IS NULL AND cr.revoked_at IS NULL
		  AND (cr.expires_at IS NULL OR cr.expires_at > ?)
		ORDER BY cr.expires_at NULLS LAST, cr.reward_id`, customerID, merchantID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LoyaltyAvailableReward
	for rows.Next() {
		var rw LoyaltyAvailableReward
		var expires sql.NullTime
		var products string
		if err := rows.Scan(&rw.RewardID, &rw.RewardType, &rw.Value, &expires, &rw.OrderTypes, &products); err != nil {
			return nil, err
		}
		if expires.Valid {
			t := expires.Time
			rw.ExpiresAt = &t
		}
		if products != "" {
			rw.ProductIDs = strings.Split(products, ",")
		}
		out = append(out, rw)
	}
	return out, rows.Err()
}

// loyaltyProgress calcule l'avancée vers la prochaine récompense.
func loyaltyProgress(p LoyaltyProgram, value int) LoyaltyProgramProgress {
	out := LoyaltyProgramProgress{ProgramID: p.ID}
	if p.Type == "journey" {
		required := make([]int, len(p.Steps))
		for i, st := range p.Steps {
			required[i] = st.OrdersRequired
		}
		step, remaining, ok := models.JourneyNextStep(required, p.Loop, value)
		if !ok {
			out.Completed = true
			return out
		}
		target := required[step]
		if target < 1 {
			target = 1
		}
		out.NextStep = step + 1
		out.Target = target
		out.Done = target - remaining
		if out.Done < 0 {
			out.Done = 0
		}
		return out
	}
	if p.TargetValue <= 0 {
		return out
	}
	out.Target = p.TargetValue
	out.Done = value % p.TargetValue
	if value < 0 {
		out.Done = 0
	}
	return out
}
