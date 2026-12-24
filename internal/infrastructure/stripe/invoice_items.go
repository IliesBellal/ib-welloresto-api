package stripeclient

import (
	"time"

	"github.com/stripe/stripe-go/v84"
)

// SubscriptionInvoiceItem est une ligne ponctuelle ajoutée à la prochaine
// facture d'abonnement d'un établissement (consommation SMS :
// docs/sms-facturation.md), prélevée avec l'abonnement.
type SubscriptionInvoiceItem struct {
	CustomerID     string // platform_billing_customers.stripe_customer_id
	SubscriptionID string // subscriptions.stripe_subscription_id
	AmountCents    int64  // HT, en centimes d'euro
	Description    string // libellé de la ligne sur la facture
	// Key identifie la ligne de façon unique (clé d'idempotence Stripe et
	// metadata.billing_key) : la retrouver évite de la créer deux fois.
	Key      string
	Metadata map[string]string
}

// billingKeyMetadata : metadata qui porte SubscriptionInvoiceItem.Key.
const billingKeyMetadata = "billing_key"

// CreateSubscriptionInvoiceItem crée une ligne en attente sur le compte
// plateforme, rattachée à l'abonnement de l'établissement : Stripe la reprend
// dans la prochaine facture de CET abonnement (un client Stripe peut être
// partagé par plusieurs établissements, chacun avec son abonnement). Aucun
// réglage de TVA propre : la ligne suit ceux de la facture d'abonnement.
// Renvoie l'id de la ligne (ii_…).
func (s *StripeManager) CreateSubscriptionInvoiceItem(item SubscriptionInvoiceItem) (string, error) {
	params := &stripe.InvoiceItemParams{
		Customer:     stripe.String(item.CustomerID),
		Subscription: stripe.String(item.SubscriptionID),
		Amount:       stripe.Int64(item.AmountCents),
		Currency:     stripe.String(string(stripe.CurrencyEUR)),
		Description:  stripe.String(item.Description),
	}
	params.Metadata = map[string]string{billingKeyMetadata: item.Key}
	for k, v := range item.Metadata {
		params.Metadata[k] = v
	}
	// Une seconde tentative dans les 24 h renvoie la même ligne au lieu d'en
	// créer une autre.
	params.SetIdempotencyKey(item.Key)
	ii, err := s.client.InvoiceItems.New(params)
	if err != nil {
		return "", err
	}
	return ii.ID, nil
}

// FindInvoiceItemByKey cherche, parmi les lignes du client créées depuis
// since, celle dont metadata.billing_key vaut key. "" si aucune.
func (s *StripeManager) FindInvoiceItemByKey(customerID, key string, since time.Time) (string, error) {
	params := &stripe.InvoiceItemListParams{
		Customer:     stripe.String(customerID),
		CreatedRange: &stripe.RangeQueryParams{GreaterThanOrEqual: since.Unix()},
	}
	params.Limit = stripe.Int64(100)
	iter := s.client.InvoiceItems.List(params)
	for iter.Next() {
		ii := iter.InvoiceItem()
		if ii.Metadata[billingKeyMetadata] == key {
			return ii.ID, nil
		}
	}
	return "", iter.Err()
}
