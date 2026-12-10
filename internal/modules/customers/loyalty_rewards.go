package customers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/models"
)

// Récompenses autonomes, parcours et récompenses créées à la main
// (docs/fidelite-parcours-et-cadeaux.md §10, migration 229).

// ErrRewardNotRevocable : la récompense n'existe pas pour ce client, ou elle
// est déjà utilisée ou supprimée.
var ErrRewardNotRevocable = errors.New("reward_not_revocable")

// ErrCustomerNotReachable : une récompense ne peut pas être donnée à une fiche
// sans téléphone ni e-mail (elle ne pourrait jamais être retrouvée).
var ErrCustomerNotReachable = errors.New("customer_not_reachable")

// --- Parcours ---

// LoyaltyJourneyStep : une étape de parcours.
type LoyaltyJourneyStep struct {
	Position         int                     `json:"position"`
	Label            string                  `json:"label"`
	OrdersRequired   int                     `json:"orders_required"`
	RewardType       string                  `json:"reward_type"`
	RewardValue      int                     `json:"reward_value"`
	MinOrderValue    int                     `json:"min_order_value"`
	MaxDiscountValue *int                    `json:"max_discount_value,omitempty"`
	ValidityDays     int                     `json:"validity_days"`
	Products         []LoyaltyProgramProduct `json:"products"`
}

// LoyaltyJourney : étapes d'un programme de type « journey ». End vaut loop
// (on recommence après la dernière étape) ou stop.
type LoyaltyJourney struct {
	End   string               `json:"end"`
	Steps []LoyaltyJourneyStep `json:"steps"`
}

// LoyaltyJourneyStepPayload : une étape envoyée par le back-office.
type LoyaltyJourneyStepPayload struct {
	Label            string   `json:"label"`
	OrdersRequired   int      `json:"orders_required"`
	RewardType       string   `json:"reward_type"`
	RewardValue      int      `json:"reward_value"`
	MinOrderValue    int      `json:"min_order_value"`
	MaxDiscountValue *int     `json:"max_discount_value,omitempty"`
	ValidityDays     int      `json:"validity_days"`
	ProductIDs       []string `json:"product_ids,omitempty"`
}

// LoyaltyJourneyPayload : parcours envoyé par le back-office (remplace toutes
// les étapes).
type LoyaltyJourneyPayload struct {
	End   string                      `json:"end"`
	Steps []LoyaltyJourneyStepPayload `json:"steps"`
}

const (
	journeyEndLoop     = "loop"
	journeyEndStop     = "stop"
	journeyMaxSteps    = 10
	programTypeJourney = "journey"
)

var rewardTypes = map[string]bool{"free_product": true, "fixed_discount": true, "percent_discount": true}

// validateJourneyPayload contrôle un parcours et renvoie la longueur d'un tour
// (somme des commandes des étapes).
func validateJourneyPayload(j *LoyaltyJourneyPayload) (int, error) {
	if j == nil || len(j.Steps) == 0 {
		return 0, fmt.Errorf("journey.steps is required")
	}
	if len(j.Steps) > journeyMaxSteps {
		return 0, fmt.Errorf("journey.steps: at most %d steps", journeyMaxSteps)
	}
	if j.End == "" {
		j.End = journeyEndLoop
	}
	if j.End != journeyEndLoop && j.End != journeyEndStop {
		return 0, fmt.Errorf("journey.end must be loop or stop")
	}
	total := 0
	for i := range j.Steps {
		st := &j.Steps[i]
		if st.OrdersRequired <= 0 {
			st.OrdersRequired = 1
		}
		if st.ValidityDays <= 0 {
			st.ValidityDays = int(models.RewardValidity / (24 * time.Hour))
		}
		if err := validateRewardConfig(st.RewardType, st.RewardValue, st.MinOrderValue, st.MaxDiscountValue, st.ProductIDs); err != nil {
			return 0, fmt.Errorf("journey.steps[%d]: %w", i, err)
		}
		if len(strings.TrimSpace(st.Label)) > 80 {
			return 0, fmt.Errorf("journey.steps[%d].label: at most 80 characters", i)
		}
		total += st.OrdersRequired
	}
	return total, nil
}

// validateRewardConfig contrôle une récompense (étape de parcours ou
// récompense créée à la main).
func validateRewardConfig(rewardType string, value, minOrder int, maxDiscount *int, productIDs []string) error {
	if !rewardTypes[rewardType] {
		return fmt.Errorf("reward_type must be free_product, fixed_discount or percent_discount")
	}
	switch rewardType {
	case "free_product":
		if len(productIDs) == 0 {
			return fmt.Errorf("a free product needs at least one product")
		}
	case "fixed_discount":
		if value <= 0 {
			return fmt.Errorf("reward_value must be > 0")
		}
	case "percent_discount":
		if value <= 0 || value > 100 {
			return fmt.Errorf("reward_value must be between 1 and 100")
		}
	}
	if minOrder < 0 {
		return fmt.Errorf("min_order_value must be >= 0")
	}
	if maxDiscount != nil && *maxDiscount < 0 {
		return fmt.Errorf("max_discount_value must be >= 0")
	}
	return nil
}

// replaceJourneySteps remplace les étapes d'un parcours et met à jour la fin
// et la longueur d'un tour (target_value) du programme.
func (r *CustomersRepository) replaceJourneySteps(ctx context.Context, merchantID, programID string, j *LoyaltyJourneyPayload, cycle int) error {
	db := dbx.GetDB(ctx, r.database)
	first := j.Steps[0]
	if _, err := db.ExecContext(ctx, `
		UPDATE customer_loyalty_programs
		SET type = ?, journey_end = ?, target_value = ?, reward_type = ?, reward_value = ?
		WHERE id = ? AND merchant_id = ?`,
		programTypeJourney, j.End, cycle, first.RewardType, first.RewardValue, programID, merchantID); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `
		DELETE FROM customer_loyalty_program_step_products
		WHERE step_id IN (SELECT id FROM customer_loyalty_program_steps WHERE loyalty_program_id = ?)`, programID); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM customer_loyalty_program_steps WHERE loyalty_program_id = ?`, programID); err != nil {
		return err
	}
	for i, st := range j.Steps {
		stepID, err := db.InsertReturningID(ctx, `
			INSERT INTO customer_loyalty_program_steps
				(loyalty_program_id, position, label, orders_required, reward_type, reward_value, min_order_value, max_discount_value, validity_days)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, "id",
			programID, i+1, strings.TrimSpace(st.Label), st.OrdersRequired, st.RewardType, st.RewardValue, st.MinOrderValue, st.MaxDiscountValue, st.ValidityDays)
		if err != nil {
			return err
		}
		for _, pid := range uniqueTrimmed(st.ProductIDs) {
			if _, err := db.ExecContext(ctx, `
				INSERT INTO customer_loyalty_program_step_products (step_id, product_id) VALUES (?, ?)
				ON CONFLICT DO NOTHING`, stepID, pid); err != nil {
				return err
			}
		}
	}
	return nil
}

// loadJourneys renvoie, pour les programmes demandés, leur parcours (fin et
// étapes avec leurs produits). Un programme sans étape n'y figure pas.
func (r *CustomersRepository) loadJourneys(ctx context.Context, programIDs []string) (map[string]*LoyaltyJourney, error) {
	out := map[string]*LoyaltyJourney{}
	if len(programIDs) == 0 {
		return out, nil
	}
	db := dbx.GetDB(ctx, r.database)
	rows, err := db.QueryContext(ctx, `
		SELECT s.id, s.loyalty_program_id, COALESCE(p.journey_end, 'loop'), s.position, s.label, s.orders_required,
		       s.reward_type, s.reward_value, s.min_order_value, s.max_discount_value, s.validity_days
		FROM customer_loyalty_program_steps s
		INNER JOIN customer_loyalty_programs p ON p.id = s.loyalty_program_id
		WHERE s.loyalty_program_id = ANY(?)
		ORDER BY s.loyalty_program_id, s.position`, programIDs)
	if err != nil {
		return nil, err
	}
	stepsByID := map[int64]*LoyaltyJourneyStep{}
	type ref struct {
		program string
		index   int
	}
	var order []ref
	var stepIDs []int64
	for rows.Next() {
		var id int64
		var programID, end string
		var st LoyaltyJourneyStep
		var maxDiscount sql.NullInt64
		if err := rows.Scan(&id, &programID, &end, &st.Position, &st.Label, &st.OrdersRequired, &st.RewardType, &st.RewardValue, &st.MinOrderValue, &maxDiscount, &st.ValidityDays); err != nil {
			rows.Close()
			return nil, err
		}
		if maxDiscount.Valid {
			v := int(maxDiscount.Int64)
			st.MaxDiscountValue = &v
		}
		st.Products = []LoyaltyProgramProduct{}
		j := out[programID]
		if j == nil {
			j = &LoyaltyJourney{End: end}
			out[programID] = j
		}
		j.Steps = append(j.Steps, st)
		order = append(order, ref{programID, len(j.Steps) - 1})
		stepIDs = append(stepIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, id := range stepIDs {
		stepsByID[id] = &out[order[i].program].Steps[order[i].index]
	}
	if len(stepIDs) == 0 {
		return out, nil
	}
	prodRows, err := db.QueryContext(ctx, fmt.Sprintf(`
		SELECT sp.step_id, sp.product_id, COALESCE(p.name, '')
		FROM customer_loyalty_program_step_products sp
		LEFT JOIN products p ON %s = sp.product_id
		WHERE sp.step_id = ANY(?)
		ORDER BY sp.product_id`, custCastChar("p.product_id")), stepIDs)
	if err != nil {
		return nil, err
	}
	defer prodRows.Close()
	for prodRows.Next() {
		var stepID int64
		var pid, name string
		if err := prodRows.Scan(&stepID, &pid, &name); err != nil {
			return nil, err
		}
		if st := stepsByID[stepID]; st != nil {
			st.Products = append(st.Products, LoyaltyProgramProduct{ID: pid, Name: name})
		}
	}
	return out, prodRows.Err()
}

// attachJourneys complète les programmes de type « journey » avec leur parcours.
func (r *CustomersRepository) attachJourneys(ctx context.Context, programs []*LoyaltyProgram) error {
	var ids []string
	for _, p := range programs {
		if p.Target.Type == programTypeJourney {
			ids = append(ids, p.ID)
		}
	}
	journeys, err := r.loadJourneys(ctx, ids)
	if err != nil {
		return err
	}
	for _, p := range programs {
		if j := journeys[p.ID]; j != nil {
			p.Journey = j
		}
	}
	return nil
}

// --- Émission ---

// rewardIssue : récompense à émettre, avec sa configuration figée.
type rewardIssue struct {
	MerchantID   string
	CustomerID   string
	ProgramID    *string
	Source       string // program ou manual
	RewardType   string
	OrderTypes   string
	Value        int
	MinOrder     *int
	MaxDiscount  *int
	ValidityDays int // 0 = sans date de fin
	ProductIDs   []string
	Step         *int
	CreatedBy    *string
	Note         *string
}

// issueReward enregistre une récompense et ses produits offerts. Renvoie son
// identifiant.
func (r *CustomersRepository) issueReward(ctx context.Context, iss rewardIssue) (string, error) {
	db := dbx.GetDB(ctx, r.database)
	if iss.OrderTypes == "" {
		iss.OrderTypes = "IN TAKE_AWAY DELIVERY"
	}
	if iss.Source == "" {
		iss.Source = "program"
	}
	var expiresAt interface{}
	if iss.ValidityDays > 0 {
		expiresAt = time.Now().UTC().Add(time.Duration(iss.ValidityDays) * 24 * time.Hour)
	}
	id, err := db.InsertReturningID(ctx, fmt.Sprintf(`
		INSERT INTO customer_rewards
			(customer_id, loyalty_program_id, merchant_id, source, reward_type, reward_order_type, reward_value,
			 min_order_value, max_discount_value, journey_step, created_by_user_id, note, creation_date, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, %s, ?)`, dbx.UTCNow()), "reward_id",
		iss.CustomerID, iss.ProgramID, iss.MerchantID, iss.Source, iss.RewardType, iss.OrderTypes, iss.Value,
		iss.MinOrder, iss.MaxDiscount, iss.Step, iss.CreatedBy, iss.Note, expiresAt)
	if err != nil {
		return "", err
	}
	if iss.RewardType == "free_product" {
		for _, pid := range uniqueTrimmed(iss.ProductIDs) {
			if _, err := db.ExecContext(ctx, `
				INSERT INTO customer_reward_products (reward_id, product_id) VALUES (?, ?)
				ON CONFLICT DO NOTHING`, id, pid); err != nil {
				return "", err
			}
		}
	}
	return strconv.FormatInt(id, 10), nil
}

// programIssueConfig : ce qu'un programme émet — sa récompense (programme
// classique) ou ses étapes (parcours), produits compris.
type programIssueConfig struct {
	ID          string
	MerchantID  string
	Type        string
	RewardType  string
	RewardValue int
	OrderTypes  string
	MinOrder    int
	MaxDiscount *int
	ProductIDs  []string
	Journey     *LoyaltyJourney
}

func (r *CustomersRepository) loadProgramIssueConfig(ctx context.Context, programID string) (*programIssueConfig, error) {
	db := dbx.GetDB(ctx, r.database)
	c := &programIssueConfig{ID: programID}
	var maxDiscount sql.NullInt64
	if err := db.QueryRowContext(ctx, `
		SELECT merchant_id, COALESCE(type, ''), reward_type, reward_value, COALESCE(rewards_order_type, ''),
		       COALESCE(min_order_value, 0), max_discount_value
		FROM customer_loyalty_programs WHERE id = ?`, programID).
		Scan(&c.MerchantID, &c.Type, &c.RewardType, &c.RewardValue, &c.OrderTypes, &c.MinOrder, &maxDiscount); err != nil {
		return nil, err
	}
	if maxDiscount.Valid {
		v := int(maxDiscount.Int64)
		c.MaxDiscount = &v
	}
	rows, err := db.QueryContext(ctx, `SELECT product_id FROM customer_loyalty_program_reward_products WHERE loyalty_program_id = ? ORDER BY product_id`, programID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var pid string
		if err := rows.Scan(&pid); err != nil {
			rows.Close()
			return nil, err
		}
		c.ProductIDs = append(c.ProductIDs, pid)
	}
	rows.Close()
	if c.Type == programTypeJourney {
		journeys, err := r.loadJourneys(ctx, []string{programID})
		if err != nil {
			return nil, err
		}
		c.Journey = journeys[programID]
	}
	return c, nil
}

// issueProgramRewards émet les récompenses gagnées quand la progression d'un
// client dans un programme passe de oldValue à newValue : un parcours émet
// chaque étape atteinte ; un programme classique, une récompense par palier
// de targetValue franchi. Renvoie le nombre de récompenses émises.
func (r *CustomersRepository) issueProgramRewards(ctx context.Context, programID, customerID string, targetValue, oldValue, newValue int) (int, error) {
	cfg, err := r.loadProgramIssueConfig(ctx, programID)
	if err != nil {
		return 0, err
	}
	pid := programID
	if cfg.Type == programTypeJourney {
		if cfg.Journey == nil || len(cfg.Journey.Steps) == 0 {
			return 0, nil
		}
		required := make([]int, len(cfg.Journey.Steps))
		for i, st := range cfg.Journey.Steps {
			required[i] = st.OrdersRequired
		}
		reached := models.JourneyStepsReached(required, cfg.Journey.End != journeyEndStop, oldValue, newValue)
		for _, k := range reached {
			st := cfg.Journey.Steps[k]
			products := make([]string, 0, len(st.Products))
			for _, p := range st.Products {
				products = append(products, p.ID)
			}
			min := st.MinOrderValue
			step := st.Position
			if _, err := r.issueReward(ctx, rewardIssue{
				MerchantID: cfg.MerchantID, CustomerID: customerID, ProgramID: &pid,
				RewardType: st.RewardType, OrderTypes: cfg.OrderTypes, Value: st.RewardValue,
				MinOrder: &min, MaxDiscount: st.MaxDiscountValue, ValidityDays: st.ValidityDays,
				ProductIDs: products, Step: &step,
			}); err != nil {
				return 0, err
			}
		}
		return len(reached), nil
	}
	if targetValue <= 0 {
		return 0, nil
	}
	n := newValue/targetValue - oldValue/targetValue
	for i := 0; i < n; i++ {
		min := cfg.MinOrder
		if _, err := r.issueReward(ctx, rewardIssue{
			MerchantID: cfg.MerchantID, CustomerID: customerID, ProgramID: &pid,
			RewardType: cfg.RewardType, OrderTypes: cfg.OrderTypes, Value: cfg.RewardValue,
			MinOrder: &min, MaxDiscount: cfg.MaxDiscount,
			ValidityDays: int(models.RewardValidity / (24 * time.Hour)),
			ProductIDs:   cfg.ProductIDs,
		}); err != nil {
			return 0, err
		}
	}
	if n < 0 {
		n = 0
	}
	return n, nil
}

// --- Récompenses créées à la main (fiche client) ---

// CreateRewardRequest : récompense offerte depuis la fiche client (caisse ou
// back-office).
type CreateRewardRequest struct {
	RewardType       string   `json:"reward_type"`
	RewardValue      int      `json:"reward_value"`
	ProductIDs       []string `json:"product_ids,omitempty"`
	ValidityDays     *int     `json:"validity_days,omitempty"` // défaut 90 ; 0 = sans date de fin
	MinOrderValue    int      `json:"min_order_value"`
	MaxDiscountValue *int     `json:"max_discount_value,omitempty"`
	OrderTypes       string   `json:"order_types,omitempty"`
	Note             string   `json:"note,omitempty"`
}

// CreateManualReward crée une récompense pour un client de l'établissement.
func (r *CustomersRepository) CreateManualReward(ctx context.Context, merchantID, userID, customerID string, req *CreateRewardRequest) (string, error) {
	db := dbx.GetDB(ctx, r.database)
	var tel, email sql.NullString
	err := db.QueryRowContext(ctx, `
		SELECT customer_tel, customer_email FROM customer
		WHERE customer_id = ? AND merchant_id = ? AND enabled = TRUE`, customerID, merchantID).Scan(&tel, &email)
	if err == sql.ErrNoRows {
		return "", sql.ErrNoRows
	}
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(tel.String) == "" && strings.TrimSpace(email.String) == "" {
		return "", ErrCustomerNotReachable
	}
	products := uniqueTrimmed(req.ProductIDs)
	if req.RewardType == "free_product" {
		var n int
		if err := db.QueryRowContext(ctx, fmt.Sprintf(`
			SELECT COUNT(*) FROM products WHERE merchant_id = ? AND %s = ANY(?)`, custCastChar("product_id")),
			merchantID, products).Scan(&n); err != nil {
			return "", err
		}
		if n != len(products) {
			return "", fmt.Errorf("%w: unknown product", models.ErrInvalidRequestBody)
		}
	}
	validity := int(models.RewardValidity / (24 * time.Hour))
	if req.ValidityDays != nil {
		validity = *req.ValidityDays
	}
	min := req.MinOrderValue
	uid := userID
	var note *string
	if n := strings.TrimSpace(req.Note); n != "" {
		note = &n
	}
	return r.issueReward(ctx, rewardIssue{
		MerchantID: merchantID, CustomerID: customerID, Source: "manual",
		RewardType: req.RewardType, OrderTypes: strings.TrimSpace(req.OrderTypes), Value: req.RewardValue,
		MinOrder: &min, MaxDiscount: req.MaxDiscountValue, ValidityDays: validity,
		ProductIDs: products, CreatedBy: &uid, Note: note,
	})
}

// RevokeReward supprime (logiquement) une récompense non utilisée d'un client
// de l'établissement. Une récompense utilisée reste liée à sa commande.
func (r *CustomersRepository) RevokeReward(ctx context.Context, merchantID, userID, customerID, rewardID string) error {
	res, err := dbx.GetDB(ctx, r.database).ExecContext(ctx, fmt.Sprintf(`
		UPDATE customer_rewards cr
		SET revoked_at = %s, revoked_by = ?
		WHERE cr.reward_id::text = ?
		  AND cr.customer_id = ?
		  AND cr.is_used = FALSE
		  AND cr.usage_date IS NULL
		  AND cr.revoked_at IS NULL
		  AND COALESCE(cr.merchant_id, (SELECT clp.merchant_id FROM customer_loyalty_programs clp WHERE clp.id = cr.loyalty_program_id)) = ?`,
		dbx.UTCNow()), userID, rewardID, customerID, merchantID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrRewardNotRevocable
	}
	return nil
}

func uniqueTrimmed(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
