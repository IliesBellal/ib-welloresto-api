package repository

import (
	"context"
	"database/sql"
	"regexp"
	"strconv"
	"strings"
	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/logger"
)

type AttributeMappingRepository struct {
	database *sql.DB
}

func NewAttributeMappingRepository(db *sql.DB) *AttributeMappingRepository {
	return &AttributeMappingRepository{database: db}
}

func (r *AttributeMappingRepository) CreateAttributeFromUberGroup(ctx context.Context, merchantID, title, productID string) (string, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	// Équivalent PHP: preg_replace('/[^a-zA-Z0-9]/', '_', title)
	reg := regexp.MustCompile(`[^a-zA-Z0-9]+`)
	cleanTitle := reg.ReplaceAllString(title, "_")

	// Équivalent PHP: 'ue_' . strtolower(...)
	// configurable_attributes.name est limité à 50 caractères et title à 80 : un
	// titre de groupe plus long (Uber n'en limite pas la taille) faisait échouer
	// l'insertion, donc la commande entière.
	attrName := helpers.TruncateRunes("ue_"+strings.ToLower(cleanTitle), 50)
	title = helpers.TruncateRunes(title, 80)

	// configurable_attributes.id is a varchar PK with no default (same
	// convention as menu.CreateAttribute) — must be generated client-side,
	// there is no auto-increment to read back via LastInsertId.
	attributeID := helpers.GeneratePrefixedID(helpers.AttributeIDPrefix)

	// product_id is NOT NULL on configurable_attributes - omitting it made this
	// insert fail for every previously-unseen Uber modifier group.
	productIDInt, err := strconv.Atoi(productID)
	if err != nil {
		log.Error("Error parsing product ID for Uber attribute: " + err.Error())
		return "", err
	}

	_, err = db.ExecContext(ctx, `
		INSERT INTO configurable_attributes (id, product_id, merchant_id, brand, name, title, min_options, max_options, is_required)
		VALUES (?, ?, ?, 'UBER_EATS', ?, ?, 0, 99, false)
	`, attributeID, productIDInt, merchantID, attrName, title)

	if err != nil {
		log.Error("Error creating attribute from Uber group: " + err.Error())
		return "", err
	}

	return attributeID, nil
}

func (r *AttributeMappingRepository) CreateOptionFromUber(ctx context.Context, attributeID, title string, price int) (string, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	// configurable_attribute_options.title est limité à 80 caractères.
	title = helpers.TruncateRunes(title, 80)

	id, err := db.InsertReturningID(ctx, `
		INSERT INTO configurable_attribute_options (configurable_attribute_id, title, extra_price, display_order)
		VALUES (?, ?, ?, (SELECT COALESCE(MAX(display_order) + 1, 0) FROM configurable_attribute_options WHERE configurable_attribute_id = ?))
	`, "id", attributeID, title, price, attributeID)

	if err != nil {
		log.Error("Error creating option from Uber item: " + err.Error())
		return "", err
	}

	return strconv.FormatInt(id, 10), nil
}

// ---- Attributes ----
func (r *AttributeMappingRepository) GetAttributeIDByModifierGroupID(ctx context.Context, merchantID, groupID string) (*string, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	var id string
	err := db.QueryRowContext(ctx,
		`SELECT configurable_attribute_id
        FROM integration_uber_eats_attributes_mapping
        WHERE merchant_id = ? AND modifier_group_id = ?`,
		merchantID, groupID).Scan(&id)

	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		log.Error("Error fetching attribute ID by modifier group ID: " + err.Error())
		return nil, err
	}
	return &id, nil
}

func (r *AttributeMappingRepository) CreateAttributeMapping(ctx context.Context, merchantID, attrID, groupID string) error {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	_, err := db.ExecContext(ctx,
		`INSERT INTO integration_uber_eats_attributes_mapping(merchant_id, configurable_attribute_id, modifier_group_id)
        VALUES(?, ?, ?)`,
		merchantID, attrID, groupID)
	if err != nil {
		log.Error("Error creating attribute mapping: " + err.Error())
	}
	return err
}

// LinkAttributeToProduct rattache le groupe au produit (product_configurable_attribute),
// en dernière position. Sans ce lien, la lecture des commandes (qui part des groupes du
// produit) ne retrouve pas les options choisies, pourtant enregistrées dans
// order_item_configuration. configurable_attributes.product_id ne suffit pas : c'est
// une colonne héritée que rien ne lit, et un groupe Uber (« Boisson ») sert à plusieurs
// articles.
//
// Le lien est créé désactivé : la lecture des commandes ne regarde pas enabled (les
// options s'affichent), alors que les menus (caisse, borne, ScanNOrder, publication
// vers les plateformes) ne lisent que les liens actifs. Le catalogue de l'établissement
// ne change donc pas. Un lien existant n'est pas modifié.
func (r *AttributeMappingRepository) LinkAttributeToProduct(ctx context.Context, productID, attributeID string) error {
	db := dbx.GetDB(ctx, r.database)

	_, err := db.ExecContext(ctx, `
		INSERT INTO product_configurable_attribute (product_id, configurable_attribute_id, num_order, enabled)
		SELECT ?, ?, COALESCE(MAX(num_order) + 1, 0), FALSE
		FROM product_configurable_attribute WHERE product_id = ?
		ON CONFLICT (configurable_attribute_id, product_id) DO NOTHING
	`, productID, attributeID, productID)
	if err != nil {
		logger.FromContext(ctx).Error("Error linking Uber attribute to product: " + err.Error())
	}
	return err
}

// ---- Options ----
func (r *AttributeMappingRepository) GetOptionIDByUberItemID(ctx context.Context, attributeID, uberItemID string) (*string, error) {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	var id string
	err := db.QueryRowContext(ctx,
		`SELECT cao.id
		FROM configurable_attribute_options cao
		JOIN integration_uber_eats_options_mapping map ON cao.id = map.configurable_attribute_option_id
        WHERE cao.configurable_attribute_id = ? AND map.item_id = ?`,
		attributeID, uberItemID).Scan(&id)

	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		log.Error("Error fetching option ID by Uber item ID: " + err.Error())
		return nil, err
	}
	return &id, nil
}

func (r *AttributeMappingRepository) CreateOptionMapping(ctx context.Context, merchantID, optionID, uberItemID string) error {
	db := dbx.GetDB(ctx, r.database)
	log := logger.FromContext(ctx)

	_, err := db.ExecContext(ctx,
		`INSERT INTO integration_uber_eats_options_mapping(merchant_id, configurable_attribute_option_id, item_id)
        VALUES(?, ?, ?)`,
		merchantID, optionID, uberItemID)

	if err != nil {
		log.Error("Error creating option mapping: " + err.Error())
	}

	return err
}
