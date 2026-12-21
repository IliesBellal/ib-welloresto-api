package smsbilling

import (
	"context"
	"database/sql"
	"time"

	"welloresto-api/internal/database/dbx"
)

// Repository lit la consommation SMS à facturer et garde la trace de ce qui
// l'a été (merchant_sms_invoice_items, migration 253).
type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

// ListUnbilled renvoie les mois [from, before) de consommation SMS non encore
// facturés, d'un coût non nul, et pour chacun l'abonnement Stripe de
// l'établissement quand il est facturable maintenant (abonnement Stripe
// mensuel, statut active ou past_due, client Stripe connu). Un mois sans
// abonnement facturable revient avec Billable = false : il sera facturé à un
// passage suivant, dès que l'abonnement le sera.
func (r *Repository) ListUnbilled(ctx context.Context, from, before time.Time) ([]Month, error) {
	db := dbx.GetDB(ctx, r.db)
	rows, err := db.QueryContext(ctx, `
		SELECT m.merchant_id, m.month, m.segment_count, m.total_cost,
		       COALESCE(s.stripe_subscription_id, ''),
		       COALESCE(s.status, ''),
		       COALESCE(s.billing_cycle, ''),
		       COALESCE(c.stripe_customer_id, '')
		FROM merchant_sms_monthly m
		LEFT JOIN LATERAL (
			SELECT stripe_subscription_id, status, billing_cycle
			FROM subscriptions
			WHERE merchant_id = m.merchant_id AND stripe_subscription_id <> ''
			ORDER BY id DESC
			LIMIT 1
		) s ON TRUE
		LEFT JOIN platform_billing_customers c ON c.merchant_id = m.merchant_id
		LEFT JOIN merchant_sms_invoice_items b ON b.merchant_id = m.merchant_id AND b.month = m.month
		WHERE m.month >= ? AND m.month < ?
		  AND m.total_cost > 0
		  AND b.merchant_id IS NULL
		ORDER BY m.merchant_id, m.month`,
		from.Format("2006-01-02"), before.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var months []Month
	for rows.Next() {
		var m Month
		var status, cycle string
		if err := rows.Scan(&m.MerchantID, &m.Month, &m.Segments, &m.AmountCents,
			&m.StripeSubscriptionID, &status, &cycle, &m.StripeCustomerID); err != nil {
			return nil, err
		}
		m.Month = time.Date(m.Month.Year(), m.Month.Month(), 1, 0, 0, 0, 0, time.UTC)
		m.Billable = m.StripeSubscriptionID != "" && m.StripeCustomerID != "" &&
			(status == "active" || status == "past_due") && cycle == "monthly"
		months = append(months, m)
	}
	return months, rows.Err()
}

// RecordBilled note qu'un mois est facturé. Sans effet s'il l'est déjà.
func (r *Repository) RecordBilled(ctx context.Context, m Month, invoiceItemID string) error {
	db := dbx.GetDB(ctx, r.db)
	_, err := db.ExecContext(ctx, `
		INSERT INTO merchant_sms_invoice_items
			(merchant_id, month, amount_cents, segment_count, stripe_customer_id, stripe_subscription_id, stripe_invoice_item_id)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (merchant_id, month) DO NOTHING`,
		m.MerchantID, m.Month.Format("2006-01-02"), m.AmountCents, m.Segments,
		m.StripeCustomerID, m.StripeSubscriptionID, invoiceItemID)
	return err
}
