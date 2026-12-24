package customers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"welloresto-api/internal/customeraccount"
	"welloresto-api/internal/customerbookings"
	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"

	"go.uber.org/zap"
)

// custCastChar retourne un cast texte de expr selon le dialecte, pour les
// comparaisons entre colonnes integer (customer.customer_id,
// products.product_id, orderitems.product_id) et les colonnes varchar des
// tables de fidelite — MySQL coercait, Postgres exige le cast (CHAR nu =
// char(1) en PG, d'ou TEXT).
func custCastChar(expr string) string {
	if dbx.ActiveDialect() == dbx.Postgres {
		return "CAST(" + expr + " AS TEXT)"
	}
	return "CAST(" + expr + " AS CHAR)"
}

type CustomersRepository struct {
	database *sql.DB
}

func NewCustomerRepository(db *sql.DB) *CustomersRepository {
	return &CustomersRepository{database: db}
}

func (r *CustomersRepository) UpdateOrCreateCustomer(ctx context.Context, c *models.Customer) (*string, error) {
	db := dbx.GetDB(ctx, r.database)

	// Liste des colonnes vraiment existantes et autorisées
	allowed := map[string]bool{
		"customer_name":                         true,
		"customer_first_name":                   true,
		"customer_last_name":                    true,
		"customer_brand":                        true,
		"customer_brand_id":                     true,
		"customer_tel":                          true,
		"customer_address":                      true,
		"customer_email":                        true,
		"customer_lat":                          true,
		"customer_lng":                          true,
		"customer_door_number":                  true,
		"customer_floor_number":                 true,
		"customer_additional_address":           true,
		"customer_business_name":                true,
		"customer_birthdate":                    true,
		"customer_additional_info":              true,
		"customer_temporary_address":            true,
		"customer_temporary_lat":                true,
		"customer_temporary_lng":                true,
		"customer_temporary_door_number":        true,
		"customer_temporary_floor_number":       true,
		"customer_temporary_additional_address": true,
		"customer_temporary_phone":              true,
		"customer_temporary_phone_code":         true,
		"advertising_consent":                   true,
		"acquisition_source":                    true,
	}

	// -------------------------------------------------------
	// 🔵 MODE UPDATE
	// -------------------------------------------------------
	if c.CustomerID != nil && *c.CustomerID != "" {

		var setParts []string
		var args []interface{}

		// pour chaque champ autorisé → ajouter au SET si != nil
		for col := range allowed {
			if col == "acquisition_source" {
				// A6b : capté uniquement à la création, jamais réécrit sur un
				// client existant — exclu structurellement de l'UPDATE, pas
				// seulement laissé nil côté appelant.
				continue
			}
			v := extractFieldValue(c, col)
			if v != nil {
				setParts = append(setParts, col+" = ?")
				args = append(args, v)
			}
		}

		// rien à modifier → fin
		if len(setParts) == 0 {
			return c.CustomerID, nil
		}

		query := `
            UPDATE customer
            SET ` + strings.Join(setParts, ", ") + `
            WHERE customer_id = ? AND merchant_id = ?
        `
		args = append(args, *c.CustomerID, c.MerchantID)

		_, err := db.ExecContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}

		// DO NOT COMMIT OTHERWISE ORDER CREATION WILL NOT WORK
		// tx.Commit()
		return c.CustomerID, nil
	}

	// -------------------------------------------------------
	// 🟢 MODE INSERT
	// -------------------------------------------------------
	var cols []string
	var placeholders []string
	var values []interface{}

	for col := range allowed {
		v := extractFieldValue(c, col)
		if col == "advertising_consent" && v == nil {
			// Création sans information de consentement : non contactable.
			v = false
		}
		// Une autre valeur absente n'est pas envoyée : la valeur par défaut de
		// la base s'applique. Envoyer NULL explicitement contournait le
		// DEFAULT 'WELLO_RESTO' de customer_brand (NOT NULL) et faisait
		// échouer toute réservation en ligne d'un client inconnu de
		// l'établissement.
		if v == nil {
			continue
		}
		cols = append(cols, col)
		placeholders = append(placeholders, "?")
		values = append(values, v)
	}

	// merchant_id obligatoire
	cols = append(cols, "merchant_id")
	placeholders = append(placeholders, "?")
	values = append(values, c.MerchantID)

	query := `
        INSERT INTO customer (` + strings.Join(cols, ", ") + `)
        VALUES (` + strings.Join(placeholders, ", ") + `)
    `
	id, err := db.InsertReturningID(ctx, query, "customer_id", values...)
	if err != nil {
		return nil, err
	}

	return helpers.Int64ToStringPtr(id), nil
}

// FindCustomerIDByBrandID retrouve la fiche d'un client de plateforme (Uber Eats) qui
// a déjà commandé chez cet établissement, par l'identifiant que la plateforme lui
// donne (eater.id). Les données d'Uber sont anonymisées (prénom + initiale, numéro
// temporaire) : cet identifiant est le seul moyen fiable de reconnaître un client.
//
// Le client d'un établissement ne se confond jamais avec celui d'un autre : la
// recherche est bornée au merchant_id. Une fiche désactivée (fusionnée dans une
// autre, ou supprimée) n'est jamais renvoyée : on prend la plus ancienne fiche
// active. Renvoie (nil, nil) quand aucune fiche ne correspond.
func (r *CustomersRepository) FindCustomerIDByBrandID(ctx context.Context, merchantID, brand, brandCustomerID string) (*string, error) {
	if merchantID == "" || brand == "" || brandCustomerID == "" {
		return nil, nil
	}
	db := dbx.GetDB(ctx, r.database)

	var id int64
	err := db.QueryRowContext(ctx, `
		SELECT customer_id
		FROM customer
		WHERE merchant_id = ?
		  AND customer_brand = ?
		  AND customer_brand_id = ?
		  AND enabled = TRUE
		ORDER BY customer_id ASC
		LIMIT 1
	`, merchantID, brand, brandCustomerID).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return helpers.Int64ToStringPtr(id), nil
}

func extractFieldValue(c *models.Customer, field string) interface{} {

	switch field {

	case "customer_name":
		if c.CustomerName != nil && *c.CustomerName != "" {
			return helpers.Ucfirst(*c.CustomerName)
		}
		return nil

	case "advertising_consent":
		// nil = aucune information : la fiche existante garde son consentement
		// (avant, nil écrivait false et chaque commande en caisse, réservation
		// ou mise à jour partielle effaçait le consentement). À la création,
		// nil vaut false (voir la branche INSERT), jamais le DEFAULT SQL.
		if c.AdvertisingConsent != nil {
			return *c.AdvertisingConsent
		}
		return nil

	case "customer_brand":
		if c.CustomerBrand != nil && *c.CustomerBrand != "" {
			return helpers.Ucfirst(*c.CustomerBrand)
		}
		return nil

	case "acquisition_source":
		if c.AcquisitionSource != nil && *c.AcquisitionSource != "" {
			return *c.AcquisitionSource
		}
		return nil

	case "customer_first_name":
		if c.CustomerFirstName != nil && *c.CustomerFirstName != "" {
			return helpers.Ucfirst(*c.CustomerFirstName)
		}
		return nil

	case "customer_last_name":
		if c.CustomerLastName != nil && *c.CustomerLastName != "" {
			return helpers.Ucfirst(*c.CustomerLastName)
		}
		return nil

	case "customer_tel":
		if c.CustomerTel != nil && *c.CustomerTel != "" {
			return helpers.NormalizePhoneNumber(*c.CustomerTel, "FR")
		}
		return nil

	// FLOATS
	case "customer_lat":
		if c.CustomerLat != nil {
			return *c.CustomerLat
		}
		return nil

	case "customer_lng":
		if c.CustomerLng != nil {
			return *c.CustomerLng
		}
		return nil

	case "customer_temporary_lat":
		if c.CustomerTemporaryLat != nil {
			return *c.CustomerTemporaryLat
		}
		return nil

	case "customer_temporary_lng":
		if c.CustomerTemporaryLng != nil {
			return *c.CustomerTemporaryLng
		}
		return nil

	// STRINGS génériques
	default:
		ptr := getStringField(c, field)
		if ptr != nil && *ptr != "" {
			return *ptr
		}
		return nil
	}
}

func getStringField(c *models.Customer, name string) *string {

	switch name {
	case "customer_brand_id":
		return c.CustomerBrandID
	case "customer_address":
		return c.CustomerAddress
	case "customer_email":
		return c.CustomerEmail
	case "customer_door_number":
		return c.CustomerDoorNumber
	case "customer_floor_number":
		return c.CustomerFloorNumber
	case "customer_additional_address":
		return c.CustomerAdditionalAddress
	case "customer_business_name":
		return c.CustomerBusinessName
	case "customer_birthdate":
		return c.CustomerBirthdate
	case "customer_additional_info":
		return c.CustomerAdditionalInfo
	case "customer_temporary_address":
		return c.CustomerTemporaryAddress
	case "customer_temporary_door_number":
		return c.CustomerTemporaryDoorNumber
	case "customer_temporary_floor_number":
		return c.CustomerTemporaryFloorNumber
	case "customer_temporary_additional_address":
		return c.CustomerTemporaryAdditionalAddress
	case "customer_temporary_phone":
		return c.CustomerTemporaryPhone
	case "customer_temporary_phone_code":
		return c.CustomerTemporaryPhoneCode
	}

	return nil
}

// GetCustomerByID récupère un client par son ID, scopé au merchant
func (r *CustomersRepository) GetCustomerByID(ctx context.Context, customerID, merchantID string) (*models.Customer, error) {
	db := dbx.GetDB(ctx, r.database)

	var c models.Customer
	err := db.QueryRowContext(ctx, `
		SELECT customer_id, customer_first_name, customer_last_name, customer_email
		FROM customer
		WHERE customer_id = ? AND merchant_id = ?
	`, customerID, merchantID).Scan(&c.CustomerID, &c.CustomerFirstName, &c.CustomerLastName, &c.CustomerEmail)
	if err != nil {
		return nil, err
	}

	return &c, nil
}

// FindCustomerByEmail recherche un client par email (insensible à la casse), scopé au merchant
func (r *CustomersRepository) FindCustomerByEmail(ctx context.Context, email, merchantID string) (*models.Customer, error) {
	db := dbx.GetDB(ctx, r.database)

	var c models.Customer
	err := db.QueryRowContext(ctx, `
		SELECT customer_id, customer_first_name, customer_last_name, customer_email
		FROM customer
		WHERE LOWER(customer_email) = LOWER(?) AND merchant_id = ?
		LIMIT 1
	`, email, merchantID).Scan(&c.CustomerID, &c.CustomerFirstName, &c.CustomerLastName, &c.CustomerEmail)
	if err != nil {
		return nil, err
	}

	return &c, nil
}

// GetAdvertisingConsent lit le consentement marketing d'une fiche de
// l'établissement (sql.ErrNoRows si elle n'existe pas).
func (r *CustomersRepository) GetAdvertisingConsent(ctx context.Context, customerID, merchantID string) (bool, error) {
	var consent bool
	err := dbx.GetDB(ctx, r.database).QueryRowContext(ctx,
		`SELECT advertising_consent FROM customer WHERE customer_id = ? AND merchant_id = ?`,
		customerID, merchantID,
	).Scan(&consent)
	return consent, err
}

// FindCustomerByPhone recherche un client existant par numéro de téléphone,
// après normalisation identique aux flux publics (SNO / réservation).
// Retourne sql.ErrNoRows si aucun client actif n'est trouvé pour le marchand.
func (r *CustomersRepository) FindCustomerByPhone(ctx context.Context, phone, merchantID string) (*models.Customer, error) {
	db := dbx.GetDB(ctx, r.database)
	normalizedPhone := helpers.NormalizePhoneNumber(phone, "FR")

	var c models.Customer
	// ORDER BY customer_id ASC : déterministe tant que des doublons existent
	// pour (merchant_id, customer_tel) — sans ça, LIMIT 1 seul laisse Postgres
	// choisir une ligne arbitraire parmi les doublons, potentiellement
	// différente d'un appel à l'autre.
	err := db.QueryRowContext(ctx, `
		SELECT customer_id, customer_first_name, customer_last_name, customer_email, customer_tel
		FROM customer
		WHERE customer_tel = ? AND enabled = true AND merchant_id = ?
		ORDER BY customer_id ASC
		LIMIT 1
	`, normalizedPhone, merchantID).Scan(&c.CustomerID, &c.CustomerFirstName, &c.CustomerLastName, &c.CustomerEmail, &c.CustomerTel)
	if err != nil {
		return nil, err
	}

	return &c, nil
}

func (r *CustomersRepository) GetCustomerLoyalty(ctx context.Context, customerID, merchantID string) (*CustomerLoyalty, error) {

	loyalty := &CustomerLoyalty{
		LoyaltyProgress:  make([]LoyaltyProgress, 0),
		AvailableRewards: make([]LoyaltyReward, 0),
	}

	// progress — clp.customer_id est varchar face au PK integer de customer
	// (cast par dialecte) ; enabled est boolean en cible.
	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, fmt.Sprintf(`
        SELECT
            p.id,
            COALESCE(clp.current_value, 0),
            COALESCE(clp.last_update, %s),
            p.type,
            p.target_value,
            p.name,
            p.description
        FROM customer c
        INNER JOIN customer_loyalty_programs p ON p.merchant_id = c.merchant_id
        LEFT JOIN customer_loyalty_progress clp ON clp.loyalty_program_id = p.id AND clp.customer_id = %s
        WHERE c.customer_id = ? AND c.merchant_id = ? AND p.enabled = TRUE
    `, dbx.UTCNow(), custCastChar("c.customer_id")), customerID, merchantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var p LoyaltyProgress
		if err := rows.Scan(
			&p.LoyaltyProgramID,
			&p.CurrentValue,
			&p.LastUpdate,
			&p.Type,
			&p.TargetValue,
			&p.Name,
			&p.Description,
		); err != nil {
			return nil, err
		}
		loyalty.LoyaltyProgress = append(loyalty.LoyaltyProgress, p)
	}

	// rewards — historique complet (disponibles, utilisées, expirées,
	// supprimées) ; cr.customer_id est varchar face au PK integer de customer.
	rows2, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, fmt.Sprintf(`
        SELECT cr.customer_id, cr.reward_id, COALESCE(cr.loyalty_program_id, ''), cr.creation_date, cr.reward_type,
               cr.reward_value, cr.is_used, cr.expires_at, cr.source, cr.note, cr.created_by_user_id,
               cr.revoked_at, cr.usage_date, cr.used_on_order_id,
               COALESCE(cr.min_order_value, clp.min_order_value, 0), cr.journey_step, COALESCE(clp.name, ''),
               COALESCE(
                   (SELECT string_agg(crp.product_id, ',') FROM customer_reward_products crp WHERE crp.reward_id = cr.reward_id),
                   (SELECT string_agg(rp.product_id, ',') FROM customer_loyalty_program_reward_products rp WHERE rp.loyalty_program_id = cr.loyalty_program_id),
                   '')
        FROM customer_rewards cr
		INNER JOIN customer c ON %s = cr.customer_id
		LEFT JOIN customer_loyalty_programs clp ON clp.id = cr.loyalty_program_id
        WHERE cr.customer_id = ?
		  AND c.merchant_id = ?
		  AND COALESCE(cr.merchant_id, clp.merchant_id, c.merchant_id) = c.merchant_id
		ORDER BY (cr.is_used OR cr.revoked_at IS NOT NULL) ASC, cr.creation_date DESC
    `, custCastChar("c.customer_id")), customerID, merchantID)
	if err != nil {
		return nil, err
	}
	defer rows2.Close()

	now := time.Now()
	for rows2.Next() {
		var rwd LoyaltyReward
		var expiresAt, revokedAt, usageDate sql.NullTime
		var note, createdBy sql.NullString
		var usedOn, step sql.NullInt64
		var products string
		if err := rows2.Scan(
			&rwd.CustomerID,
			&rwd.RewardID,
			&rwd.LoyaltyProgramID,
			&rwd.CreationDate,
			&rwd.RewardType,
			&rwd.RewardValue,
			&rwd.IsUsed,
			&expiresAt,
			&rwd.Source,
			&note,
			&createdBy,
			&revokedAt,
			&usageDate,
			&usedOn,
			&rwd.MinOrderValue,
			&step,
			&rwd.ProgramName,
			&products,
		); err != nil {
			return nil, err
		}
		if expiresAt.Valid {
			t := expiresAt.Time.UTC()
			rwd.ExpiresAt = &t
		}
		if revokedAt.Valid {
			t := revokedAt.Time.UTC()
			rwd.RevokedAt = &t
		}
		if usageDate.Valid {
			t := usageDate.Time.UTC()
			rwd.UsageDate = &t
		}
		if note.Valid {
			rwd.Note = &note.String
		}
		if createdBy.Valid {
			rwd.CreatedByUserID = &createdBy.String
		}
		if usedOn.Valid {
			v := strconv.FormatInt(usedOn.Int64, 10)
			rwd.UsedOnOrderID = &v
		}
		if step.Valid {
			v := int(step.Int64)
			rwd.JourneyStep = &v
		}
		rwd.ProductIDs = uniqueTrimmed(strings.Split(products, ","))
		switch {
		case rwd.RevokedAt != nil:
			rwd.Status = "revoked"
		case rwd.IsUsed || rwd.UsageDate != nil:
			rwd.Status = "used"
		case rwd.ExpiresAt != nil && rwd.ExpiresAt.Before(now):
			rwd.Status = "expired"
		default:
			rwd.Status = "available"
		}
		loyalty.AvailableRewards = append(loyalty.AvailableRewards, rwd)
	}
	if err := rows2.Err(); err != nil {
		return nil, err
	}

	// Parcours : étape visée et commandes restantes.
	var journeyIDs []string
	for _, p := range loyalty.LoyaltyProgress {
		if p.Type == programTypeJourney {
			journeyIDs = append(journeyIDs, p.LoyaltyProgramID)
		}
	}
	if len(journeyIDs) > 0 {
		journeys, err := r.loadJourneys(ctx, journeyIDs)
		if err != nil {
			return nil, err
		}
		for i := range loyalty.LoyaltyProgress {
			p := &loyalty.LoyaltyProgress[i]
			j := journeys[p.LoyaltyProgramID]
			if j == nil || len(j.Steps) == 0 {
				continue
			}
			required := make([]int, len(j.Steps))
			for k, st := range j.Steps {
				required[k] = st.OrdersRequired
			}
			p.StepsCount = len(j.Steps)
			if step, remaining, ok := models.JourneyNextStep(required, j.End != journeyEndStop, p.CurrentValue); ok {
				next := step + 1
				p.NextStep = &next
				p.NextStepLabel = j.Steps[step].Label
				p.OrdersRemaining = &remaining
			}
		}
	}

	return loyalty, nil
}

func (r *CustomersRepository) GetLoyaltyPrograms(ctx context.Context, merchantID string) ([]LoyaltyProgram, error) {
	db := dbx.GetDB(ctx, r.database)

	query := `
		SELECT
			id,
			merchant_id,
			COALESCE(name, ''),
			COALESCE(description, ''),
			available,
			COALESCE(type, ''),
			COALESCE(target_value, 0),
			COALESCE(target_order_type, ''),
			COALESCE(reward_type, ''),
			COALESCE(reward_value, 0),
			COALESCE(rewards_order_type, ''),
			COALESCE(min_order_value, 0),
			max_discount_value,
			COALESCE(max_rewards_per_order, 0)
		FROM customer_loyalty_programs
		WHERE merchant_id = ? AND enabled = TRUE
		ORDER BY id DESC
	`

	rows, err := db.QueryContext(ctx, query, merchantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	programs := make([]LoyaltyProgram, 0)
	programsByID := make(map[string]*LoyaltyProgram)

	for rows.Next() {
		var p LoyaltyProgram
		var targetOrderTypes string
		var rewardOrderTypes string
		var maxDiscountValue sql.NullInt64

		if err := rows.Scan(
			&p.ID,
			&p.MerchantID,
			&p.Name,
			&p.Description,
			&p.Available,
			&p.Target.Type,
			&p.Target.Value,
			&targetOrderTypes,
			&p.Reward.Type,
			&p.Reward.Value,
			&rewardOrderTypes,
			&p.Reward.MinOrderValue,
			&maxDiscountValue,
			&p.Reward.MaxRewardsPerOrder,
		); err != nil {
			return nil, err
		}

		p.Target.OrderTypes = targetOrderTypes
		p.Reward.OrderTypes = rewardOrderTypes
		if maxDiscountValue.Valid {
			v := int(maxDiscountValue.Int64)
			p.Reward.MaxDiscountValue = &v
		}
		p.Target.Products = make([]LoyaltyProgramProduct, 0)
		p.Reward.Products = make([]LoyaltyProgramProduct, 0)

		if p.Target.Type == "total_spent" {
			currency := "EUR_CENTS"
			p.Target.Currency = &currency
		}

		programs = append(programs, p)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(programs) == 0 {
		return []LoyaltyProgram{}, nil
	}

	ids := make([]interface{}, 0, len(programs))
	placeholders := make([]string, 0, len(programs))
	for i := range programs {
		programsByID[programs[i].ID] = &programs[i]
		ids = append(ids, programs[i].ID)
		placeholders = append(placeholders, "?")
	}

	inClause := strings.Join(placeholders, ",")

	targetProductsQuery := fmt.Sprintf(`
		SELECT tp.loyalty_program_id, p.product_id, COALESCE(p.name, '')
		FROM customer_loyalty_program_target_products tp
		INNER JOIN products p ON %s = tp.product_id
		WHERE tp.loyalty_program_id IN (%s)
	`, custCastChar("p.product_id"), inClause)

	targetRows, err := db.QueryContext(ctx, targetProductsQuery, ids...)
	if err != nil {
		return nil, err
	}
	defer targetRows.Close()

	for targetRows.Next() {
		var programID, productID, productName string
		if err := targetRows.Scan(&programID, &productID, &productName); err != nil {
			return nil, err
		}

		if program, ok := programsByID[programID]; ok {
			program.Target.Products = append(program.Target.Products, LoyaltyProgramProduct{ID: productID, Name: productName})
		}
	}

	if err := targetRows.Err(); err != nil {
		return nil, err
	}

	rewardProductsQuery := fmt.Sprintf(`
		SELECT rp.loyalty_program_id, p.product_id, COALESCE(p.name, '')
		FROM customer_loyalty_program_reward_products rp
		INNER JOIN products p ON %s = rp.product_id
		WHERE rp.loyalty_program_id IN (%s)
	`, custCastChar("p.product_id"), inClause)

	rewardRows, err := db.QueryContext(ctx, rewardProductsQuery, ids...)
	if err != nil {
		return nil, err
	}
	defer rewardRows.Close()

	for rewardRows.Next() {
		var programID, productID, productName string
		if err := rewardRows.Scan(&programID, &productID, &productName); err != nil {
			return nil, err
		}

		if program, ok := programsByID[programID]; ok {
			program.Reward.Products = append(program.Reward.Products, LoyaltyProgramProduct{ID: productID, Name: productName})
		}
	}

	if err := rewardRows.Err(); err != nil {
		return nil, err
	}

	ptrs := make([]*LoyaltyProgram, len(programs))
	for i := range programs {
		ptrs[i] = &programs[i]
	}
	if err := r.attachJourneys(ctx, ptrs); err != nil {
		return nil, err
	}
	return programs, nil
}

func (r *CustomersRepository) GetLoyaltyProgramByID(ctx context.Context, merchantID, loyaltyProgramID string) (*LoyaltyProgram, error) {
	db := dbx.GetDB(ctx, r.database)

	query := `
		SELECT
			id,
			merchant_id,
			COALESCE(name, ''),
			COALESCE(description, ''),
			COALESCE(available, FALSE),
			COALESCE(type, ''),
			COALESCE(target_value, 0),
			COALESCE(target_order_type, ''),
			COALESCE(reward_type, ''),
			COALESCE(reward_value, 0),
			COALESCE(rewards_order_type, ''),
			COALESCE(min_order_value, 0),
			max_discount_value,
			COALESCE(max_rewards_per_order, 0)
		FROM customer_loyalty_programs
		WHERE merchant_id = ? AND id = ? and enabled = TRUE
		LIMIT 1
	`

	var p LoyaltyProgram
	var targetOrderTypes string
	var rewardOrderTypes string
	var maxDiscountValue sql.NullInt64

	err := db.QueryRowContext(ctx, query, merchantID, loyaltyProgramID).Scan(
		&p.ID,
		&p.MerchantID,
		&p.Name,
		&p.Description,
		&p.Available,
		&p.Target.Type,
		&p.Target.Value,
		&targetOrderTypes,
		&p.Reward.Type,
		&p.Reward.Value,
		&rewardOrderTypes,
		&p.Reward.MinOrderValue,
		&maxDiscountValue,
		&p.Reward.MaxRewardsPerOrder,
	)
	if err != nil {
		return nil, err
	}

	p.Target.OrderTypes = targetOrderTypes
	p.Reward.OrderTypes = rewardOrderTypes
	if maxDiscountValue.Valid {
		v := int(maxDiscountValue.Int64)
		p.Reward.MaxDiscountValue = &v
	}
	p.Target.Products = make([]LoyaltyProgramProduct, 0)
	p.Reward.Products = make([]LoyaltyProgramProduct, 0)

	targetRows, err := db.QueryContext(ctx, fmt.Sprintf(`
		SELECT p.product_id, COALESCE(p.name, '')
		FROM customer_loyalty_program_target_products tp
		INNER JOIN products p ON %s = tp.product_id
		WHERE tp.loyalty_program_id = ?
	`, custCastChar("p.product_id")), loyaltyProgramID)
	if err != nil {
		return nil, err
	}
	defer targetRows.Close()

	for targetRows.Next() {
		var productID, productName string
		if err := targetRows.Scan(&productID, &productName); err != nil {
			return nil, err
		}
		p.Target.Products = append(p.Target.Products, LoyaltyProgramProduct{ID: productID, Name: productName})
	}

	rewardRows, err := db.QueryContext(ctx, fmt.Sprintf(`
		SELECT p.product_id, COALESCE(p.name, '')
		FROM customer_loyalty_program_reward_products rp
		INNER JOIN products p ON %s = rp.product_id
		WHERE rp.loyalty_program_id = ?
	`, custCastChar("p.product_id")), loyaltyProgramID)
	if err != nil {
		return nil, err
	}
	defer rewardRows.Close()

	for rewardRows.Next() {
		var productID, productName string
		if err := rewardRows.Scan(&productID, &productName); err != nil {
			return nil, err
		}
		p.Reward.Products = append(p.Reward.Products, LoyaltyProgramProduct{ID: productID, Name: productName})
	}

	if p.Target.Type == "total_spent" {
		currency := "EUR_CENTS"
		p.Target.Currency = &currency
	}

	if err := r.attachJourneys(ctx, []*LoyaltyProgram{&p}); err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *CustomersRepository) CreateLoyaltyProgram(ctx context.Context, merchantID, loyaltyProgramID string, req *CreateLoyaltyProgramRequest) (*LoyaltyProgram, error) {
	db := dbx.GetDB(ctx, r.database)

	available := true
	if req.Available != nil {
		available = *req.Available
	}

	_, err := db.ExecContext(ctx, `
		INSERT INTO customer_loyalty_programs (
			id,
			merchant_id,
			name,
			description,
			type,
			target_value,
			target_order_type,
			reward_type,
			reward_value,
			rewards_order_type,
			min_order_value,
			max_discount_value,
			max_rewards_per_order,
			available
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		loyaltyProgramID,
		merchantID,
		req.Name,
		req.Description,
		req.Target.Type,
		req.Target.Value,
		req.Target.OrderTypes,
		req.Reward.Type,
		req.Reward.Value,
		req.Reward.OrderTypes,
		req.Reward.MinOrderValue,
		req.Reward.MaxDiscountValue,
		req.Reward.MaxRewardsPerOrder,
		available,
	)
	if err != nil {
		return nil, err
	}

	if err := r.replaceLoyaltyProgramTargetProducts(ctx, loyaltyProgramID, req.Target.ProductIDs); err != nil {
		return nil, err
	}

	if err := r.replaceLoyaltyProgramRewardProducts(ctx, loyaltyProgramID, req.Reward.ProductIDs); err != nil {
		return nil, err
	}

	if req.Journey != nil {
		if err := r.replaceJourneySteps(ctx, merchantID, loyaltyProgramID, req.Journey, req.Target.Value); err != nil {
			return nil, err
		}
	}

	return r.GetLoyaltyProgramByID(ctx, merchantID, loyaltyProgramID)
}

func (r *CustomersRepository) UpdateLoyaltyProgram(ctx context.Context, merchantID, loyaltyProgramID string, req *UpdateLoyaltyProgramRequest) (*LoyaltyProgram, error) {
	db := dbx.GetDB(ctx, r.database)

	updates := make([]string, 0)
	args := make([]interface{}, 0)

	if req.Name != nil {
		updates = append(updates, "name = ?")
		args = append(args, *req.Name)
	}

	if req.Description != nil {
		updates = append(updates, "description = ?")
		args = append(args, *req.Description)
	}

	if req.Available != nil {
		updates = append(updates, "available = ?")
		args = append(args, *req.Available)
	}

	if req.Target != nil {
		if req.Target.Type != nil {
			updates = append(updates, "type = ?")
			args = append(args, *req.Target.Type)
		}
		if req.Target.Value != nil {
			updates = append(updates, "target_value = ?")
			args = append(args, *req.Target.Value)
		}
		if req.Target.OrderTypes != nil {
			updates = append(updates, "target_order_type = ?")
			args = append(args, *req.Target.OrderTypes)
		}
	}

	if req.Reward != nil {
		if req.Reward.Type != nil {
			updates = append(updates, "reward_type = ?")
			args = append(args, *req.Reward.Type)
		}
		if req.Reward.Value != nil {
			updates = append(updates, "reward_value = ?")
			args = append(args, *req.Reward.Value)
		}
		if req.Reward.OrderTypes != nil {
			updates = append(updates, "rewards_order_type = ?")
			args = append(args, *req.Reward.OrderTypes)
		}
		if req.Reward.MinOrderValue != nil {
			updates = append(updates, "min_order_value = ?")
			args = append(args, *req.Reward.MinOrderValue)
		}
		if req.Reward.MaxDiscountValue != nil {
			updates = append(updates, "max_discount_value = ?")
			args = append(args, *req.Reward.MaxDiscountValue)
		}
		if req.Reward.MaxRewardsPerOrder != nil {
			updates = append(updates, "max_rewards_per_order = ?")
			args = append(args, *req.Reward.MaxRewardsPerOrder)
		}
	}

	if len(updates) > 0 {
		updateSQL := "UPDATE customer_loyalty_programs SET " + strings.Join(updates, ", ") + " WHERE id = ? AND merchant_id = ?"
		args = append(args, loyaltyProgramID, merchantID)
		if _, err := db.ExecContext(ctx, updateSQL, args...); err != nil {
			return nil, err
		}
	}

	if req.Target != nil && req.Target.ProductIDs != nil {
		if err := r.replaceLoyaltyProgramTargetProducts(ctx, loyaltyProgramID, *req.Target.ProductIDs); err != nil {
			return nil, err
		}
	}

	if req.Reward != nil && req.Reward.ProductIDs != nil {
		if err := r.replaceLoyaltyProgramRewardProducts(ctx, loyaltyProgramID, *req.Reward.ProductIDs); err != nil {
			return nil, err
		}
	}

	if req.Journey != nil {
		cycle := 0
		for _, st := range req.Journey.Steps {
			cycle += st.OrdersRequired
		}
		if err := r.replaceJourneySteps(ctx, merchantID, loyaltyProgramID, req.Journey, cycle); err != nil {
			return nil, err
		}
	}

	return r.GetLoyaltyProgramByID(ctx, merchantID, loyaltyProgramID)
}

func (r *CustomersRepository) DeleteLoyaltyProgram(ctx context.Context, merchantID, loyaltyProgramID string) error {
	db := dbx.GetDB(ctx, r.database)

	_, err := db.ExecContext(ctx, `
		UPDATE customer_loyalty_programs
		SET enabled = FALSE, available = FALSE
		WHERE id = ? AND merchant_id = ?
	`, loyaltyProgramID, merchantID)

	return err
}

func (r *CustomersRepository) replaceLoyaltyProgramTargetProducts(ctx context.Context, loyaltyProgramID string, productIDs []string) error {
	db := dbx.GetDB(ctx, r.database)

	if _, err := db.ExecContext(ctx, `DELETE FROM customer_loyalty_program_target_products WHERE loyalty_program_id = ?`, loyaltyProgramID); err != nil {
		return err
	}

	for _, productID := range productIDs {
		pid := strings.TrimSpace(productID)
		if pid == "" {
			continue
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO customer_loyalty_program_target_products (id, loyalty_program_id, product_id)
			VALUES (?, ?, ?)
		`, helpers.GeneratePrefixedID("target-prod"), loyaltyProgramID, pid); err != nil {
			return err
		}
	}

	return nil
}

func (r *CustomersRepository) replaceLoyaltyProgramRewardProducts(ctx context.Context, loyaltyProgramID string, productIDs []string) error {
	db := dbx.GetDB(ctx, r.database)

	if _, err := db.ExecContext(ctx, `DELETE FROM customer_loyalty_program_reward_products WHERE loyalty_program_id = ?`, loyaltyProgramID); err != nil {
		return err
	}

	for _, productID := range productIDs {
		pid := strings.TrimSpace(productID)
		if pid == "" {
			continue
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO customer_loyalty_program_reward_products (id, loyalty_program_id, product_id)
			VALUES (?, ?, ?)
		`, helpers.GeneratePrefixedID("reward-prod"), loyaltyProgramID, pid); err != nil {
			return err
		}
	}

	return nil
}

func parseOrderTypes(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}
	}

	if strings.HasPrefix(raw, "[") {
		var arr []string
		if err := json.Unmarshal([]byte(raw), &arr); err == nil {
			clean := make([]string, 0, len(arr))
			for _, item := range arr {
				item = strings.TrimSpace(item)
				if item != "" {
					clean = append(clean, item)
				}
			}
			return clean
		}
	}

	parts := strings.Split(raw, ",")
	if len(parts) == 1 && !strings.Contains(raw, ",") {
		parts = strings.Fields(raw)
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		v := strings.ToUpper(strings.TrimSpace(p))
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

func isOrderTypeAllowed(rawOrderTypes, orderType string) bool {
	allowed := parseOrderTypes(rawOrderTypes)
	if len(allowed) == 0 {
		return true
	}

	normalizedOrderType := strings.ToUpper(strings.TrimSpace(orderType))
	for _, t := range allowed {
		if t == normalizedOrderType {
			return true
		}
	}

	return false
}

func (r *CustomersRepository) UpdateLoyaltyProgress(ctx context.Context, req *LoyaltyProgressUpdateRequest, merchantID string) (int, error) {
	db := dbx.GetDB(ctx, r.database)

	if req.CurrentValue < 0 {
		return 0, fmt.Errorf("current_value must be >= 0")
	}

	var targetValue int

	// 1. Fetch program
	err := db.QueryRowContext(ctx, `
        SELECT target_value
        FROM customer_loyalty_programs
        WHERE id = ? AND merchant_id = ? AND available = TRUE AND enabled = TRUE
    `, req.LoyaltyProgramID, merchantID).Scan(&targetValue)
	if err != nil {
		return 0, err
	}

	if targetValue <= 0 {
		return 0, fmt.Errorf("invalid loyalty program target_value: must be > 0")
	}

	// 2. fetch progress
	var progressID string
	var oldValue int

	err = db.QueryRowContext(ctx, `
        SELECT id, current_value
        FROM customer_loyalty_progress
        WHERE customer_id = ? AND loyalty_program_id = ?
    `, req.CustomerID, req.LoyaltyProgramID).Scan(&progressID, &oldValue)

	if err != nil && err != sql.ErrNoRows {
		return 0, err
	}

	exists := (err == nil)

	if exists && req.CurrentValue < oldValue {
		floorOfCurrentTier := (oldValue / targetValue) * targetValue
		if req.CurrentValue < floorOfCurrentTier {
			return 0, fmt.Errorf("current_value cannot go below current tier floor (%d)", floorOfCurrentTier)
		}
	}

	if exists {
		_, err = db.ExecContext(ctx, fmt.Sprintf(`
            UPDATE customer_loyalty_progress
            SET current_value = ?, last_update = %s
            WHERE id = ?
        `, dbx.UTCNow()), req.CurrentValue, progressID)
		if err != nil {
			return 0, err
		}
	} else {
		_, err = db.ExecContext(ctx, `
            INSERT INTO customer_loyalty_progress (id, customer_id, loyalty_program_id, current_value)
            VALUES (?, ?, ?, ?)
        `, helpers.GeneratePrefixedID("loyalty-progress"), req.CustomerID, req.LoyaltyProgramID, req.CurrentValue)
		if err != nil {
			return 0, err
		}
	}

	// Récompenses des paliers (programme) ou des étapes (parcours) franchis,
	// avec leur configuration figée (issueProgramRewards).
	return r.issueProgramRewards(ctx, req.LoyaltyProgramID, req.CustomerID, targetValue, oldValue, req.CurrentValue)
}

// UpdateLoyaltyReward marque une récompense utilisée ou non (back-office).
// Seule une récompense du client indiqué, fiche active de l'établissement,
// est modifiée. La remettre « non utilisée » la détache aussi de sa commande
// (used_on_order_id) : sinon le recalcul de cette commande la croirait encore
// consommée par elle (OrdersRepository.appliedRewardIDs).
func (r *CustomersRepository) UpdateLoyaltyReward(ctx context.Context, req *LoyaltyRewardUpdateRequest, merchantID string) error {
	db := dbx.GetDB(ctx, r.database)

	_, err := db.ExecContext(ctx, fmt.Sprintf(`
        UPDATE customer_rewards
		SET is_used = ?,
			usage_date = CASE WHEN ? THEN %s ELSE NULL END,
			used_on_order_id = CASE WHEN ? THEN used_on_order_id ELSE NULL END
		WHERE reward_id = ?
		  AND customer_id = ?
		  AND customer_id IN (SELECT %s FROM customer WHERE merchant_id = ? AND enabled = TRUE)
	`, dbx.UTCNow(), custCastChar("customer_id")), req.IsUsed, req.IsUsed, req.IsUsed, req.RewardID, req.CustomerID, merchantID)

	return err
}

// customerSearchColumns : colonnes communes à la recherche et aux clients
// fréquents (même forme de réponse, voir scanCustomerSearchRows).
const customerSearchColumns = `
        c.customer_id,
        c.customer_name,
        c.customer_last_name,
        c.customer_first_name,
        c.customer_tel,
        c.customer_address,
        c.customer_email,
        c.customer_nb_orders,
        c.customer_total_spent,
        c.creation_date,
        c.last_order_date,
        c.customer_code,
        c.advertising_consent,
        c.customer_brand,
        c.blocked_at,
        c.blocked_reason_id,
        c.blocked_comment`

// customerVisibleFilter : clients visibles dans les listes. Ce prédicat est
// repris À L'IDENTIQUE par les index partiels de la migration 198 : le modifier
// ici sans y toucher désactive silencieusement ces index.
const customerVisibleFilter = `
    FROM customer c
    WHERE c.merchant_id = ?
      AND (c.enabled = true OR c.blocked_at IS NOT NULL)
      AND c.customer_brand NOT IN ('UBER_EATS', 'DELIVEROO')
`

// SearchCustomers cherche parmi les clients du marchand (voir search.go).
//
// Sans sortField, la recherche est triée par pertinence puis par fidélité
// (nombre de commandes, dernière commande) : c'est le cas du POS, qui ne
// demande aucun tri et n'affiche que la première page. Avec sortField, le tri
// demandé est respecté (back-office). Le total vient de la même requête
// (COUNT(*) OVER ()) ; il ne coûte donc pas de second parcours.
func (r *CustomersRepository) SearchCustomers(ctx context.Context, merchantID, term, sortField, sortDir string, page, pageSize int) ([]CustomerSearchResult, int, error) {
	db := dbx.GetDB(ctx, r.database)
	results := []CustomerSearchResult{}

	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 10
	}
	offset := (page - 1) * pageSize

	score := "0"
	where := ""
	var scoreArgs, whereArgs []interface{}
	hasTerm := strings.TrimSpace(term) != ""
	if hasTerm {
		tokens := parseSearchTerm(term)
		if len(tokens) == 0 {
			// Saisie trop courte pour être discriminante (« a », « 06 ») : on
			// n'interroge pas la base.
			return results, 0, nil
		}
		built := buildSearchSQL(tokens)
		score, where, scoreArgs, whereArgs = built.score, built.where, built.scoreArgs, built.whereArgs
	}

	orderBy := buildCustomerOrderByClause(sortField, sortDir)
	if hasTerm && strings.TrimSpace(sortField) == "" {
		orderBy = ` ORDER BY match_score DESC, c.customer_nb_orders DESC, c.last_order_date DESC NULLS LAST, c.customer_id ASC `
	}

	query := `SELECT` + customerSearchColumns + `,
        ` + score + ` AS match_score,
        COUNT(*) OVER () AS total_count` + customerVisibleFilter + where + orderBy + `
    LIMIT ? OFFSET ?`

	args := make([]interface{}, 0, len(scoreArgs)+len(whereArgs)+3)
	args = append(args, scoreArgs...)
	args = append(args, merchantID)
	args = append(args, whereArgs...)
	args = append(args, pageSize, offset)

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return results, 0, err
	}
	defer rows.Close()

	results, totalItems, err := scanCustomerSearchRows(ctx, rows)
	if err != nil {
		return results, 0, err
	}

	// Page au-delà de la fin : aucune ligne, donc pas de total_count. On ne
	// refait le comptage que dans ce cas (navigation hors bornes du back-office).
	if len(results) == 0 && page > 1 {
		countArgs := append([]interface{}{merchantID}, whereArgs...)
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*)`+customerVisibleFilter+where, countArgs...).Scan(&totalItems); err != nil {
			return results, 0, err
		}
	}

	return results, totalItems, nil
}

// scanCustomerSearchRows lit les lignes de customerSearchColumns + match_score
// + total_count. Une ligne illisible est journalisée et sautée, comme avant.
func scanCustomerSearchRows(ctx context.Context, rows *sql.Rows) ([]CustomerSearchResult, int, error) {
	results := []CustomerSearchResult{}
	totalItems := 0

	for rows.Next() {
		var c CustomerSearchResult
		var creationDate, lastOrderDate, blockedAt sql.NullTime
		var rowTotal int
		err := rows.Scan(
			&c.CustomerID,
			&c.CustomerName,
			&c.CustomerLastName,
			&c.CustomerFirstName,
			&c.CustomerTel,
			&c.CustomerAddress,
			&c.CustomerEmail,
			&c.CustomerNbOrders,
			&c.CustomerTotalSpent,
			&creationDate,
			&lastOrderDate,
			&c.CustomerCode,
			&c.AdvertisingConsent,
			&c.CustomerBrand,
			&blockedAt,
			&c.BlockedReasonID,
			&c.BlockedComment,
			&c.MatchScore,
			&rowTotal,
		)
		if err != nil {
			logger.FromContext(ctx).Info("Error while scanning customers " + err.Error())
			continue
		}

		c.CreationDate = nullTimeToUTCISOZ(creationDate)
		c.LastOrderDate = nullTimeToUTCISOZ(lastOrderDate)
		c.BlockedAt = nullTimeToUTCISOZ(blockedAt)
		c.Blocked = blockedAt.Valid
		totalItems = rowTotal
		results = append(results, c)
	}

	return results, totalItems, rows.Err()
}

// GetFrequentCustomers renvoie les clients les plus fidèles du marchand, pour
// le POS (chargés une fois au démarrage). Classement : nombre de commandes
// décroissant, puis dernière commande la plus récente, puis dépense totale.
// Sont écartés : les clients sans commande, ceux dont la dernière commande
// date de plus de FrequentCustomersRecencyMonths mois (un habitué parti depuis
// deux ans n'est plus « fréquent »), les clients bloqués et les clients des
// places de marché. Un client importé sans date de dernière commande reste
// éligible, classé après les autres à égalité de commandes.
func (r *CustomersRepository) GetFrequentCustomers(ctx context.Context, merchantID string, limit int) ([]CustomerSearchResult, int, error) {
	db := dbx.GetDB(ctx, r.database)

	query := `SELECT` + customerSearchColumns + `,
        0 AS match_score,
        COUNT(*) OVER () AS total_count
    FROM customer c
    WHERE c.merchant_id = ?
      AND c.enabled = true
      AND c.blocked_at IS NULL
      AND c.customer_brand NOT IN ('UBER_EATS', 'DELIVEROO')
      AND c.customer_nb_orders > 0
      AND (c.last_order_date IS NULL OR c.last_order_date >= now() - (? * interval '1 month'))
    ORDER BY c.customer_nb_orders DESC, c.last_order_date DESC NULLS LAST, c.customer_total_spent DESC, c.customer_id ASC
    LIMIT ?`

	rows, err := db.QueryContext(ctx, query, merchantID, FrequentCustomersRecencyMonths, limit)
	if err != nil {
		return []CustomerSearchResult{}, 0, err
	}
	defer rows.Close()

	return scanCustomerSearchRows(ctx, rows)
}

func buildCustomerOrderByClause(sortField, sortDir string) string {
	field := strings.ToLower(strings.TrimSpace(sortField))
	dir := strings.ToUpper(strings.TrimSpace(sortDir))

	if dir != "ASC" && dir != "DESC" {
		dir = "ASC"
	}

	fieldExpr := "c.creation_date"
	isText := false

	switch field {
	case "customer_first_name":
		fieldExpr = "LOWER(c.customer_first_name)"
		isText = true
	case "customer_email":
		fieldExpr = "LOWER(c.customer_email)"
		isText = true
	case "customer_tel":
		fieldExpr = "LOWER(c.customer_tel)"
		isText = true
	case "customer_nb_orders":
		fieldExpr = "c.customer_nb_orders"
	case "customer_total_spent":
		fieldExpr = "c.customer_total_spent"
	case "creation_date":
		fieldExpr = "c.creation_date"
	case "last_order_date":
		fieldExpr = "c.last_order_date"
	}

	if isText {
		return fmt.Sprintf(" ORDER BY CASE WHEN %s IS NULL OR %s = '' THEN 1 ELSE 0 END ASC, %s %s, c.customer_id ASC ", fieldExpr, fieldExpr, fieldExpr, dir)
	}

	return fmt.Sprintf(" ORDER BY CASE WHEN %s IS NULL THEN 1 ELSE 0 END ASC, %s %s, c.customer_id ASC ", fieldExpr, fieldExpr, dir)
}

func (r *CustomersRepository) ListCustomers(ctx context.Context, merchantID, sortField, sortDir string, page, pageSize int) ([]CustomerSearchResult, int, error) {
	return r.ListCustomersFiltered(ctx, merchantID, sortField, sortDir, page, pageSize, "")
}

// Filtres de compte client de la liste des clients.
const (
	AccountFilterDebt   = "debt"   // avec ardoise
	AccountFilterCredit = "credit" // avec avance
)

// BookingCounts renvoie le nombre de réservations de plusieurs clients.
func (r *CustomersRepository) BookingCounts(ctx context.Context, customerIDs []int64) (map[int64]int, error) {
	return customerbookings.Counts(ctx, dbx.GetDB(ctx, r.database), customerIDs)
}

// AccountBalances renvoie le solde du compte de plusieurs clients.
func (r *CustomersRepository) AccountBalances(ctx context.Context, merchantID string, customerIDs []int64) (map[int64]int64, error) {
	return customeraccount.Balances(ctx, dbx.GetDB(ctx, r.database), merchantID, customerIDs)
}

// ListCustomersFiltered : ListCustomers, restreinte aux clients avec ardoise
// (accountFilter = AccountFilterDebt) ou avec avance (AccountFilterCredit).
func (r *CustomersRepository) ListCustomersFiltered(ctx context.Context, merchantID, sortField, sortDir string, page, pageSize int, accountFilter string) ([]CustomerSearchResult, int, error) {
	db := dbx.GetDB(ctx, r.database)
	var results []CustomerSearchResult

	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 10
	}
	offset := (page - 1) * pageSize

	fromClause := `
    FROM customer c
    WHERE c.merchant_id = ?
      AND (c.enabled = true OR c.blocked_at IS NOT NULL)
      AND c.customer_brand NOT IN ('UBER_EATS', 'DELIVEROO')
`
	filterArgs := []any{merchantID}
	switch accountFilter {
	case AccountFilterDebt, AccountFilterCredit:
		sign := "<"
		if accountFilter == AccountFilterCredit {
			sign = ">"
		}
		fromClause += `      AND c.customer_id IN (SELECT b.customer_id FROM (` + customeraccount.BalancesSQL + `) b WHERE b.balance ` + sign + ` 0)
`
		filterArgs = append(filterArgs, merchantID, merchantID)
	}

	var totalItems int
	countQuery := `SELECT COUNT(*) ` + fromClause
	if err := db.QueryRowContext(ctx, countQuery, filterArgs...).Scan(&totalItems); err != nil {
		return results, 0, err
	}

	orderBy := buildCustomerOrderByClause(sortField, sortDir)
	query := `
    SELECT
        c.customer_id,
        c.customer_name,
		c.customer_last_name,
		c.customer_first_name,
        c.customer_tel,
        c.customer_address,
        c.customer_email,
        c.customer_nb_orders,
        c.customer_total_spent,
        c.creation_date,
        c.last_order_date,
        c.customer_code,
		c.advertising_consent,
		c.customer_brand,
		c.blocked_at,
		c.blocked_reason_id,
		c.blocked_comment
` + fromClause + orderBy + `
	LIMIT ? OFFSET ?
`

	rows, err := db.QueryContext(ctx, query, append(filterArgs, pageSize, offset)...)
	if err != nil {
		return results, 0, err
	}
	defer rows.Close()

	for rows.Next() {
		var c CustomerSearchResult
		var creationDate sql.NullTime
		var lastOrderDate sql.NullTime
		var blockedAt sql.NullTime
		err := rows.Scan(
			&c.CustomerID,
			&c.CustomerName,
			&c.CustomerLastName,
			&c.CustomerFirstName,
			&c.CustomerTel,
			&c.CustomerAddress,
			&c.CustomerEmail,
			&c.CustomerNbOrders,
			&c.CustomerTotalSpent,
			&creationDate,
			&lastOrderDate,
			&c.CustomerCode,
			&c.AdvertisingConsent,
			&c.CustomerBrand,
			&blockedAt,
			&c.BlockedReasonID,
			&c.BlockedComment,
		)

		c.CreationDate = nullTimeToUTCISOZ(creationDate)
		c.LastOrderDate = nullTimeToUTCISOZ(lastOrderDate)
		c.BlockedAt = nullTimeToUTCISOZ(blockedAt)
		c.Blocked = blockedAt.Valid
		if err != nil {
			logger.FromContext(ctx).Info("Error while scanning customers " + err.Error())
			continue
		}

		results = append(results, c)
	}

	return results, totalItems, nil
}

func nullTimeToUTCISOZ(nt sql.NullTime) *string {
	if !nt.Valid {
		return nil
	}
	formatted := nt.Time.UTC().Format(time.RFC3339)
	return &formatted
}

func (r *CustomersRepository) ReactivateRewards(ctx context.Context, orderID string) error {
	db := dbx.GetDB(ctx, r.database)

	_, err := db.ExecContext(ctx, `
        UPDATE customer_rewards
        SET is_used = false,
            usage_date = NULL,
            used_on_order_id = NULL
        WHERE used_on_order_id = ?`,
		orderID,
	)
	return err
}

// ApplyOrderToCustomerStats crédite une commande sur les compteurs à vie de
// son client (customer_nb_orders, customer_total_spent, last_order_date),
// exactement une fois par commande — quel que soit le nombre de fois où une
// action de clôture est rejouée (SetDeliveredExternal ne vérifie pas
// OrderStillOpen par conception, un ReopenClosedOrder suivi d'une reclôture,
// deux clôtures concurrentes de la même commande). orders.customer_stats_
// counted_at est la source de vérité unique de "cette commande est déjà
// comptée" : posé dans la même instruction que le crédit, dans un seul
// aller-retour, donc sans fenêtre de lecture-puis-écriture applicative.
//
// Portée cross-canal (WELLO_RESTO, UBER_EATS, DELIVEROO) — voir PROMPT 26
// Phase 1 (docs/decisions.md) : contrairement à la logique de fidélité plus
// bas dans UpdateLoyaltyFromOrder, ces compteurs ne sont plus scopés
// WELLO_RESTO uniquement.
//
// No-op si order_id est inconnu, sans client rattaché, ou déjà compté.
func (r *CustomersRepository) ApplyOrderToCustomerStats(ctx context.Context, orderID string) error {
	if dbx.ActiveDialect() != dbx.Postgres {
		// MySQL n'est plus une cible live (CLAUDE.md) ; pas de nouvelle
		// logique MySQL pour ce marqueur d'idempotence.
		return nil
	}
	db := dbx.GetDB(ctx, r.database)

	_, err := db.ExecContext(ctx, `
		WITH marked AS (
			UPDATE orders
			SET customer_stats_counted_at = now()
			WHERE order_id = ?
			  AND customer_id IS NOT NULL
			  AND customer_stats_counted_at IS NULL
			  AND `+models.NotBookingFeeOrderSQL("")+`
			RETURNING customer_id, price, creation_date
		)
		UPDATE customer c
		SET customer_nb_orders = c.customer_nb_orders + 1,
			customer_total_spent = c.customer_total_spent + marked.price,
			last_order_date = GREATEST(COALESCE(c.last_order_date, marked.creation_date), marked.creation_date),
			loyalty_reminder_count = 0
		FROM marked
		WHERE c.customer_id = marked.customer_id
	`, orderID)
	return err
}

// ReverseOrderFromCustomerStats retire une commande des compteurs à vie de
// son client — symétrique d'ApplyOrderToCustomerStats. Appelée quand une
// commande déjà comptée quitte cet état : annulation après clôture
// (DeleteOrderLocal) ou réouverture pour correction (ReopenClosedOrder,
// avant une reclôture qui recréditera avec le prix corrigé).
//
// last_order_date est recalculé par MAX() sur les commandes encore comptées
// du client (customer_stats_counted_at IS NOT NULL), jamais décrémenté par
// arithmétique : annuler la commande la plus récente d'un client doit faire
// réapparaître la date de la commande précédente, pas laisser une date
// obsolète ou la mettre à NULL à tort.
//
// No-op si order_id n'est pas actuellement compté (déjà annulé/réouvert, ou
// jamais compté).
func (r *CustomersRepository) ReverseOrderFromCustomerStats(ctx context.Context, orderID string) error {
	if dbx.ActiveDialect() != dbx.Postgres {
		return nil
	}
	db := dbx.GetDB(ctx, r.database)

	_, err := db.ExecContext(ctx, `
		WITH unmarked AS (
			UPDATE orders
			SET customer_stats_counted_at = NULL
			WHERE order_id = ?
			  AND customer_stats_counted_at IS NOT NULL
			RETURNING customer_id, price
		)
		UPDATE customer c
		SET customer_nb_orders = GREATEST(c.customer_nb_orders - 1, 0),
			customer_total_spent = GREATEST(c.customer_total_spent - unmarked.price, 0),
			last_order_date = (
				SELECT MAX(o2.creation_date)
				FROM orders o2
				WHERE o2.customer_id = c.customer_id
				  AND o2.customer_stats_counted_at IS NOT NULL
				  AND o2.order_id != ?
			)
		FROM unmarked
		WHERE c.customer_id = unmarked.customer_id
	`, orderID, orderID)
	return err
}

// StatsReconciliationSample is one run's result for the PROMPT 26 Phase 4
// anti-redrift check: a random sample of customers, each compared against a
// live recompute under the same canonical scope as ApplyOrderToCustomerStats
// (state IN ('CLOSED','DONE'), brand_status not deleted/canceled,
// cross-channel) and cmd/backfill_customer_stats.
type StatsReconciliationSample struct {
	SampleSize           int
	Mismatches           int
	MaxNbOrdersDiff      int64
	MaxTotalSpentDiffAbs int64 // centimes
}

// SampleCustomerStatsDrift picks up to sampleSize random customers — or,
// when customerIDs is non-empty, exactly that set (a test's own fixtures,
// deterministically — random sampling over a real customer table has no
// reliable way to hit specific rows) — and compares their cached
// customer_nb_orders/customer_total_spent/last_order_date against a fresh
// recompute from orders. Read-only — this is a detector, not a corrector;
// cmd/backfill_customer_stats is the corrector.
//
// ORDER BY random() over the whole table is acceptable at this sample size
// (a few hundred rows) and this cadence (daily) — no attempt to weight
// towards recently-active customers, since the point is catching redrift
// anywhere in the base, not just on today's traffic.
func (r *CustomersRepository) SampleCustomerStatsDrift(ctx context.Context, sampleSize int, customerIDs []string) (StatsReconciliationSample, error) {
	if dbx.ActiveDialect() != dbx.Postgres {
		return StatsReconciliationSample{}, nil
	}
	db := dbx.GetDB(ctx, r.database)

	sampleWhere := "TRUE"
	args := []interface{}{}
	if len(customerIDs) > 0 {
		sampleWhere = "customer_id = ANY(?)"
		args = append(args, customerIDs)
	}
	args = append(args, sampleSize)

	rows, err := db.QueryContext(ctx, `
		WITH sample AS (
			SELECT customer_id, customer_nb_orders, customer_total_spent, last_order_date
			FROM customer
			WHERE `+sampleWhere+`
			ORDER BY random()
			LIMIT ?
		),
		recomputed AS (
			SELECT o.customer_id,
				COUNT(*) AS nb_orders,
				COALESCE(SUM(o.price), 0) AS total_spent,
				MAX(o.creation_date) AS last_order_date
			FROM orders o
			WHERE o.customer_id IN (SELECT customer_id FROM sample)
			  AND o.state IN ('CLOSED', 'DONE')
			  AND upper(o.brand_status) NOT IN ('DELETED', 'CANCELED')
			  AND `+models.NotBookingFeeOrderSQL("o")+`
			GROUP BY o.customer_id
		)
		SELECT s.customer_nb_orders, s.customer_total_spent, s.last_order_date,
			COALESCE(r.nb_orders, 0), COALESCE(r.total_spent, 0), r.last_order_date
		FROM sample s
		LEFT JOIN recomputed r ON r.customer_id = s.customer_id
	`, args...)
	if err != nil {
		return StatsReconciliationSample{}, err
	}
	defer rows.Close()

	var result StatsReconciliationSample
	for rows.Next() {
		var storedNb, recomputedNb int64
		var storedSpent, recomputedSpent int64
		var storedLast, recomputedLast sql.NullTime
		if err := rows.Scan(&storedNb, &storedSpent, &storedLast, &recomputedNb, &recomputedSpent, &recomputedLast); err != nil {
			return StatsReconciliationSample{}, err
		}
		result.SampleSize++

		nbDiff := storedNb - recomputedNb
		if nbDiff < 0 {
			nbDiff = -nbDiff
		}
		spentDiff := storedSpent - recomputedSpent
		if spentDiff < 0 {
			spentDiff = -spentDiff
		}
		lastMismatch := storedLast.Valid != recomputedLast.Valid ||
			(storedLast.Valid && recomputedLast.Valid && !storedLast.Time.Equal(recomputedLast.Time))

		if nbDiff != 0 || spentDiff != 0 || lastMismatch {
			result.Mismatches++
		}
		if nbDiff > result.MaxNbOrdersDiff {
			result.MaxNbOrdersDiff = nbDiff
		}
		if spentDiff > result.MaxTotalSpentDiffAbs {
			result.MaxTotalSpentDiffAbs = spentDiff
		}
	}
	return result, rows.Err()
}

// RecordStatsReconciliationRun persists one Phase 4 run — the only durable
// trace of this cron task's execution (CLAUDE.md: the cron infrastructure
// keeps no execution log of its own). See migration
// 122_customer_stats_reconciliation_runs.
func (r *CustomersRepository) RecordStatsReconciliationRun(ctx context.Context, sample StatsReconciliationSample, thresholdRatio float64, alertTriggered bool, durationMs int64) error {
	if dbx.ActiveDialect() != dbx.Postgres {
		return nil
	}
	db := dbx.GetDB(ctx, r.database)

	ratio := 0.0
	if sample.SampleSize > 0 {
		ratio = float64(sample.Mismatches) / float64(sample.SampleSize)
	}

	_, err := db.ExecContext(ctx, `
		INSERT INTO customer_stats_reconciliation_runs
			(sample_size, mismatches, mismatch_ratio, max_nb_orders_diff, max_total_spent_diff_cents, alert_threshold_ratio, alert_triggered, duration_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, sample.SampleSize, sample.Mismatches, ratio, sample.MaxNbOrdersDiff, sample.MaxTotalSpentDiffAbs, thresholdRatio, alertTriggered, durationMs)
	return err
}

// Internal struct pour récupérer les données du programme de fidélité
func (r *CustomersRepository) UpdateLoyaltyFromOrder(ctx context.Context, orderID string) error {
	log := logger.FromContext(ctx)
	db := dbx.GetDB(ctx, r.database)

	// 1. Récupérer les infos de la commande. Plus de filtre de marque ici
	// (PROMPT 26 Phase 1) : une commande Uber Eats/Deliveroo doit compter
	// dans les statistiques du client comme une commande directe. Le filtre
	// de marque est réappliqué plus bas, juste avant la logique fidélité,
	// qui reste WELLO_RESTO uniquement (hors périmètre de ce lot).
	const qGetOrder = `
		SELECT o.customer_id, o.merchant_id, o.price, o.order_type, o.brand, COALESCE(o.order_source, '')
		FROM orders o
		WHERE o.order_id = ?
	`
	var customerID, merchantID, orderType, brand, orderSource string
	var price int

	err := db.QueryRowContext(ctx, qGetOrder, orderID).Scan(&customerID, &merchantID, &price, &orderType, &brand, &orderSource)
	if err == sql.ErrNoRows || customerID == "" {
		// Pas de commande trouvée, ou pas de client rattaché -> On s'arrête avec succès
		return nil
	} else if err != nil {
		return err
	}
	// Commande de frais d'une réservation (prélèvement d'une empreinte) : ni
	// statistique client, ni fidélité (docs/reservation-empreinte.md §8.5).
	if orderSource == models.ReservationCashRegisterID {
		return nil
	}

	// 2. Mise à jour des stats globales du client (uniquement après validation
	// de la commande), idempotente et cross-canal — voir ApplyOrderToCustomerStats.
	if err := r.ApplyOrderToCustomerStats(ctx, orderID); err != nil {
		return err
	}

	// La logique de fidélité (paliers, récompenses) reste scopée WELLO_RESTO
	// uniquement, comportement inchangé par PROMPT 26 — question de périmètre
	// produit distincte de la correction des compteurs.
	if brand != "WELLO_RESTO" {
		return nil
	}

	// 3. Récupérer les programmes actifs du marchand
	const qGetPrograms = `
		SELECT id, type, target_value, target_order_type, reward_type, reward_value, rewards_order_type
		FROM customer_loyalty_programs
		WHERE merchant_id = ? AND enabled = TRUE
	`
	rows, err := db.QueryContext(ctx, qGetPrograms, merchantID)
	if err != nil {
		return err
	}
	defer rows.Close()

	var programs []loyaltyProgram
	for rows.Next() {
		var p loyaltyProgram
		if err := rows.Scan(&p.ID, &p.Type, &p.TargetValue, &p.TargetOrderType, &p.RewardType, &p.RewardValue, &p.RewardsOrderType); err != nil {
			return err
		}
		programs = append(programs, p)
	}
	rows.Close()

	// 4. Parcourir et appliquer la logique pour chaque programme
	for _, p := range programs {
		if !isOrderTypeAllowed(p.TargetOrderType, orderType) {
			continue
		}

		// 5. Calculer l'incrémentation — fait avant toute écriture : si rien
		// à ajouter, on ne touche à rien (comportement inchangé).
		increment := 0
		switch p.Type {
		case "orders_count", programTypeJourney:
			increment = 1
		case "total_spent":
			increment = price
		case "product_count":
			fallthrough // Même logique que products_count
		case "products_count":
			// OPTIMISATION GO : On fait le sum() et la vérification des produits cibles directement en SQL !
			qSumProducts := fmt.Sprintf(`
				SELECT COALESCE(SUM(oi.quantity), 0)
				FROM orderitems oi
				INNER JOIN customer_loyalty_program_target_products tp ON tp.product_id = %s
				WHERE oi.order_id = ? AND tp.loyalty_program_id = ?
			`, custCastChar("oi.product_id"))
			_ = db.QueryRowContext(ctx, qSumProducts, orderID, p.ID).Scan(&increment)
		}

		if increment == 0 {
			continue // Rien à ajouter pour cette commande
		}

		// 6. S'assurer que la ligne de progression existe (valeur 0 si
		// nouvelle), sans l'incrémenter encore — un UPDATE "no-op" sur
		// conflit renvoie l'id existant en un aller-retour, sans toucher
		// current_value. S'appuie sur l'index unique
		// idx_customer_loyalty_progress_customer_program (migration 177) :
		// deux exécutions concurrentes pour le même client+programme ne
		// peuvent plus créer deux lignes.
		newProgressID := helpers.GeneratePrefixedID("cus-progress")
		var progressID string
		err := db.QueryRowContext(ctx, fmt.Sprintf(`
			INSERT INTO customer_loyalty_progress (id, customer_id, loyalty_program_id, current_value, last_update)
			VALUES (?, ?, ?, 0, %s)
			ON CONFLICT (customer_id, loyalty_program_id)
			DO UPDATE SET customer_id = customer_loyalty_progress.customer_id
			RETURNING id
		`, dbx.UTCNow()), newProgressID, customerID, p.ID).Scan(&progressID)
		if err != nil {
			return err
		}

		// 7. Revendiquer la ligne du registre d'idempotence pour CETTE
		// commande+programme. S'appuie sur l'index unique
		// idx_customer_loyalty_progress_order_order_program (migration 177) :
		// si une autre exécution a déjà inséré cette ligne entre-temps (ex.
		// réouverture + re-clôture, webhook rejoué), l'INSERT ne fait rien et
		// on s'arrête ici — la progression n'est jamais incrémentée deux
		// fois pour la même commande, par construction (pas seulement par
		// vérification préalable).
		//
		// id est une colonne auto-generee (identity en PG ; en MySQL la
		// coercition string->0 declenchait deja l'auto_increment) : on la
		// laisse se generer.
		res, err := db.ExecContext(ctx, `
			INSERT INTO customer_loyalty_progress_order (loyalty_program_id, progress_id, order_id, increment_value)
			VALUES (?, ?, ?, ?)
			ON CONFLICT (order_id, loyalty_program_id) DO NOTHING
		`, p.ID, progressID, orderID, increment)
		if err != nil {
			return err
		}
		claimed, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if claimed == 0 {
			continue // Déjà traitée par une autre exécution
		}

		// 8. Incrémenter la progression de façon atomique (UPDATE ... RETURNING
		// plutôt que SELECT puis UPDATE) : la valeur avant incrément se déduit
		// de la valeur après (newValue - increment), sans second aller-retour.
		var newValue int
		if err := db.QueryRowContext(ctx, fmt.Sprintf(`
			UPDATE customer_loyalty_progress SET current_value = current_value + ?, last_update = %s
			WHERE id = ?
			RETURNING current_value
		`, dbx.UTCNow()), increment, progressID).Scan(&newValue); err != nil {
			return err
		}
		currentValue := newValue - increment

		// 9. Récompenses des paliers (programme) ou des étapes (parcours)
		// franchis, avec leur configuration figée (issueProgramRewards).
		n, err := r.issueProgramRewards(ctx, p.ID, customerID, p.TargetValue, currentValue, newValue)
		if err != nil {
			return err
		}
		if n > 0 {
			log.Info("🎉 Nouvelle(s) récompense(s) pour le client "+customerID, zap.Int("count", n), zap.String("loyalty_program_id", p.ID))
		}
	}

	// return tx.Commit()
	return nil
}
