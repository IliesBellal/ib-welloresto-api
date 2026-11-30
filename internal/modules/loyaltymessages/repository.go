package loyaltymessages

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/models"
	"welloresto-api/internal/utils/dbutils"
)

type Repository struct {
	database *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{database: db}
}

// GetSettings : réglages de la fidélité, et SMS de l'établissement
// (merchant_marketing_settings : activés et nom d'expéditeur).
func (r *Repository) GetSettings(ctx context.Context, merchantID string) (Settings, bool, string, error) {
	db := dbx.GetDB(ctx, r.database)
	s := DefaultSettings()
	err := db.QueryRowContext(ctx, `
		SELECT announcement_enabled, reminder_enabled, reminder_days_before, sms_enabled
		FROM merchant_loyalty_settings WHERE merchant_id = ?`, merchantID).
		Scan(&s.AnnouncementEnabled, &s.ReminderEnabled, &s.ReminderDaysBefore, &s.SMSEnabled)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return s, false, "", err
	}
	var smsEnabled sql.NullBool
	var sender sql.NullString
	err = db.QueryRowContext(ctx, `
		SELECT sms_enabled, sms_sender_name FROM merchant_marketing_settings
		WHERE merchant_id = ? ORDER BY id DESC LIMIT 1`, merchantID).Scan(&smsEnabled, &sender)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return s, false, "", err
	}
	return s, smsEnabled.Valid && smsEnabled.Bool, strings.TrimSpace(sender.String), nil
}

// SaveSettings enregistre les réglages (ligne créée au premier enregistrement).
func (r *Repository) SaveSettings(ctx context.Context, merchantID string, s Settings) error {
	db := dbx.GetDB(ctx, r.database)
	_, err := db.ExecContext(ctx, `
		INSERT INTO merchant_loyalty_settings
			(merchant_id, announcement_enabled, reminder_enabled, reminder_days_before, sms_enabled, updated_at)
		VALUES (?, ?, ?, ?, ?, now())
		ON CONFLICT (merchant_id) DO UPDATE SET
			announcement_enabled = EXCLUDED.announcement_enabled,
			reminder_enabled     = EXCLUDED.reminder_enabled,
			reminder_days_before = EXCLUDED.reminder_days_before,
			sms_enabled          = EXCLUDED.sms_enabled,
			updated_at           = now()`,
		merchantID, s.AnnouncementEnabled, s.ReminderEnabled, s.ReminderDaysBefore, s.SMSEnabled)
	return err
}

// dueSelect : récompense disponible, son client et les réglages d'envoi.
// L'établissement est celui de la récompense (COALESCE avec le programme pour
// une récompense émise avant la migration 229). Le dernier réglage SMS de
// l'établissement est lu (merchant_marketing_settings n'est pas unique par
// établissement).
const dueSelect = `
	SELECT CAST(cr.reward_id AS TEXT), mls.merchant_id, m.fullName,
	       COALESCE(NULLIF(m.timezone, ''), 'Europe/Paris'),
	       CAST(c.customer_id AS TEXT), TRIM(COALESCE(c.customer_first_name, '')),
	       TRIM(COALESCE(c.customer_email, '')), TRIM(COALESCE(c.customer_tel, '')),
	       c.advertising_consent, COALESCE(c.customer_brand, ''),
	       EXISTS (SELECT 1 FROM users u
	               JOIN users_rights ur ON ur.user_id = u.user_id
	               WHERE CAST(ur.merchant_id AS TEXT) = mls.merchant_id
	                 AND TRIM(COALESCE(c.customer_email, '')) <> ''
	                 AND LOWER(TRIM(COALESCE(u.email, ''))) = LOWER(TRIM(c.customer_email))),
	       cr.reward_type, cr.reward_value, cr.expires_at, COALESCE(st.label, ''),
	       mls.sms_enabled, COALESCE(mms.sms_enabled, FALSE)
	FROM customer_rewards cr
	LEFT JOIN customer_loyalty_programs clp ON clp.id = cr.loyalty_program_id
	JOIN merchant_loyalty_settings mls ON mls.merchant_id = COALESCE(cr.merchant_id, clp.merchant_id)
	JOIN merchant m ON CAST(m.id AS TEXT) = mls.merchant_id
	JOIN customer c ON CAST(c.customer_id AS TEXT) = cr.customer_id AND c.merchant_id = mls.merchant_id
	LEFT JOIN customer_loyalty_program_steps st
	       ON st.loyalty_program_id = cr.loyalty_program_id AND st.position = cr.journey_step
	LEFT JOIN LATERAL (
	       SELECT sms_enabled FROM merchant_marketing_settings
	       WHERE merchant_id = mls.merchant_id ORDER BY id DESC LIMIT 1) mms ON TRUE
	WHERE cr.is_used = FALSE AND cr.usage_date IS NULL AND cr.revoked_at IS NULL
	  AND c.enabled = TRUE
	  AND NOT EXISTS (SELECT 1 FROM subscriptions sub
	                  WHERE sub.merchant_id = mls.merchant_id
	                    AND sub.status IN ('suspended', 'canceled'))`

// ListDue renvoie les récompenses à annoncer (kind = announcement) ou à
// rappeler (reminder), triées par établissement et client.
func (r *Repository) ListDue(ctx context.Context, kind string, now time.Time, limit int) ([]dueReward, error) {
	db := dbx.GetDB(ctx, r.database)
	var query string
	var args []interface{}
	if kind == KindReminder {
		query = dueSelect + `
	  AND mls.reminder_enabled = TRUE
	  AND cr.reminded_at IS NULL
	  AND cr.expires_at > ?
	  AND cr.expires_at <= CAST(? AS timestamptz) + mls.reminder_days_before * INTERVAL '1 day'
	  AND cr.creation_date <= ?
	ORDER BY mls.merchant_id, cr.customer_id, cr.expires_at
	LIMIT ?`
		args = []interface{}{now, now, now.Add(-ReminderMinAge), limit}
	} else {
		query = dueSelect + `
	  AND mls.announcement_enabled = TRUE
	  AND cr.announced_at IS NULL
	  AND (cr.expires_at IS NULL OR cr.expires_at > ?)
	  AND cr.creation_date >= ?
	ORDER BY mls.merchant_id, cr.customer_id, cr.creation_date
	LIMIT ?`
		args = []interface{}{now, now.Add(-AnnouncementWindow), limit}
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []dueReward
	for rows.Next() {
		var d dueReward
		var expires sql.NullTime
		if err := rows.Scan(&d.RewardID, &d.MerchantID, &d.MerchantName, &d.Timezone,
			&d.CustomerID, &d.FirstName, &d.Email, &d.Phone, &d.Consent, &d.Brand, &d.StaffEmail,
			&d.RewardType, &d.RewardValue, &expires, &d.StepLabel, &d.SMSEnabled, &d.MerchantSMS); err != nil {
			return nil, err
		}
		if expires.Valid {
			t := expires.Time
			d.ExpiresAt = &t
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, r.attachProductNames(ctx, out)
}

// attachProductNames : produits offerts de chaque récompense « produit
// offert » (les siens, sinon ceux de son programme pour une récompense émise
// avant la migration 229).
func (r *Repository) attachProductNames(ctx context.Context, rewards []dueReward) error {
	var ids []string
	index := map[string][]int{}
	for i, d := range rewards {
		if d.RewardType == "free_product" && strings.TrimSpace(d.StepLabel) == "" {
			if _, ok := index[d.RewardID]; !ok {
				ids = append(ids, d.RewardID)
			}
			index[d.RewardID] = append(index[d.RewardID], i)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	db := dbx.GetDB(ctx, r.database)
	rows, err := db.QueryContext(ctx, `
		SELECT CAST(x.reward_id AS TEXT), COALESCE(p.name, '')
		FROM (
			SELECT crp.reward_id, crp.product_id
			FROM customer_reward_products crp
			WHERE CAST(crp.reward_id AS TEXT) = ANY(?)
			UNION
			SELECT cr.reward_id, clprp.product_id
			FROM customer_rewards cr
			JOIN customer_loyalty_program_reward_products clprp ON clprp.loyalty_program_id = cr.loyalty_program_id
			WHERE CAST(cr.reward_id AS TEXT) = ANY(?)
			  AND NOT EXISTS (SELECT 1 FROM customer_reward_products own WHERE own.reward_id = cr.reward_id)
		) x
		JOIN products p ON CAST(p.product_id AS TEXT) = CAST(x.product_id AS TEXT)
		ORDER BY x.reward_id, p.name`, ids, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return err
		}
		for _, i := range index[id] {
			rewards[i].ProductNames = append(rewards[i].ProductNames, name)
		}
	}
	return rows.Err()
}

// SentSince : un message de fidélité a été envoyé au client par
// l'établissement depuis since.
func (r *Repository) SentSince(ctx context.Context, merchantID, customerID string, since time.Time) (bool, error) {
	db := dbx.GetDB(ctx, r.database)
	var exists bool
	err := db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM loyalty_messages
		               WHERE merchant_id = ? AND customer_id = ? AND status = 'sent' AND created_at >= ?)`,
		merchantID, customerID, since).Scan(&exists)
	return exists, err
}

// Record écrit le message (statut pending, sent… selon row.Status) et marque
// ses récompenses comme traitées, dans une transaction : une récompense
// marquée a toujours sa ligne, et inversement.
func (r *Repository) Record(ctx context.Context, row messageRow, now time.Time) (int64, error) {
	var id int64
	err := dbutils.RunInTx(ctx, r.database, func(txCtx context.Context) error {
		db := dbx.GetDB(txCtx, r.database)
		var channel interface{}
		if row.Channel != "" {
			channel = row.Channel
		}
		var err error
		id, err = db.InsertReturningID(txCtx, `
			INSERT INTO loyalty_messages (merchant_id, customer_id, kind, channel, status, reward_ids, token, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, "id",
			row.MerchantID, row.CustomerID, row.Kind, channel, row.Status, strings.Join(row.RewardIDs, ","), row.Token, now)
		if err != nil {
			return err
		}
		column := "announced_at"
		if row.Kind == KindReminder {
			column = "reminded_at"
		}
		_, err = db.ExecContext(txCtx, `
			UPDATE customer_rewards SET `+column+` = ?
			WHERE CAST(reward_id AS TEXT) = ANY(?) AND `+column+` IS NULL`, now, row.RewardIDs)
		return err
	})
	return id, err
}

// Finish : statut final d'un message pending.
func (r *Repository) Finish(ctx context.Context, id int64, status, messageID string, sentAt *time.Time) error {
	db := dbx.GetDB(ctx, r.database)
	var mid interface{}
	if messageID != "" {
		mid = messageID
	}
	_, err := db.ExecContext(ctx, `
		UPDATE loyalty_messages SET status = ?, provider_message_id = ?, sent_at = ?
		WHERE id = ?`, status, mid, sentAt, id)
	return err
}

// GetByToken : établissement et client du lien « ne plus recevoir ».
func (r *Repository) GetByToken(ctx context.Context, token string) (*tokenInfo, error) {
	db := dbx.GetDB(ctx, r.database)
	var info tokenInfo
	err := db.QueryRowContext(ctx, `
		SELECT lm.merchant_id, m.fullName, lm.customer_id, c.advertising_consent
		FROM loyalty_messages lm
		JOIN merchant m ON CAST(m.id AS TEXT) = lm.merchant_id
		JOIN customer c ON CAST(c.customer_id AS TEXT) = lm.customer_id AND c.merchant_id = lm.merchant_id
		WHERE lm.token = ?`, token).Scan(&info.MerchantID, &info.MerchantName, &info.CustomerID, &info.Consent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, models.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &info, nil
}

// SetConsent : consentement de la fiche du client chez l'établissement.
func (r *Repository) SetConsent(ctx context.Context, merchantID, customerID string, consent bool) error {
	db := dbx.GetDB(ctx, r.database)
	_, err := db.ExecContext(ctx, `
		UPDATE customer SET advertising_consent = ?
		WHERE CAST(customer_id AS TEXT) = ? AND merchant_id = ?`, consent, customerID, merchantID)
	return err
}

// MerchantName : nom de l'établissement (e-mail de test).
func (r *Repository) MerchantName(ctx context.Context, merchantID string) (string, error) {
	db := dbx.GetDB(ctx, r.database)
	var name string
	err := db.QueryRowContext(ctx, `SELECT fullName FROM merchant WHERE CAST(id AS TEXT) = ?`, merchantID).Scan(&name)
	return name, err
}
