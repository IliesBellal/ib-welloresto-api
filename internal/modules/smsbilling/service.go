package smsbilling

import (
	"context"
	"strconv"
	"time"

	stripeclient "welloresto-api/internal/infrastructure/stripe"

	"go.uber.org/zap"
)

// StartMonth : premier mois facturé. Les mois d'avant (comptés au message,
// jamais annoncés aux établissements) ne le sont jamais.
var StartMonth = time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)

// excludedMerchants ne sont jamais facturés de leurs SMS (2 : établissement
// de test de Wello Resto).
var excludedMerchants = map[string]bool{"2": true}

// closingDelay : un mois n'est facturé qu'une heure après sa fin (UTC), pour
// que les derniers SMS du mois soient comptés.
const closingDelay = time.Hour

// StripeInvoiceItems : lignes ponctuelles sur la facture d'abonnement
// (stripeclient.StripeManager).
type StripeInvoiceItems interface {
	FindInvoiceItemByKey(customerID, key string, since time.Time) (string, error)
	CreateSubscriptionInvoiceItem(item stripeclient.SubscriptionInvoiceItem) (string, error)
}

type store interface {
	ListUnbilled(ctx context.Context, from, before time.Time) ([]Month, error)
	RecordBilled(ctx context.Context, m Month, invoiceItemID string) error
}

type Service struct {
	repo   store
	stripe StripeInvoiceItems
	log    *zap.Logger
}

func NewService(repo *Repository, stripe StripeInvoiceItems, log *zap.Logger) *Service {
	if log == nil {
		log = zap.NewNop()
	}
	return &Service{repo: repo, stripe: stripe, log: log}
}

// Preview liste ce qu'un passage à l'instant now facturerait, depuis from
// (StartMonth en production), sans rien écrire.
func (s *Service) Preview(ctx context.Context, now, from time.Time) ([]Line, error) {
	months, err := s.repo.ListUnbilled(ctx, from, billableBefore(now))
	if err != nil {
		return nil, err
	}
	lines := make([]Line, 0, len(months))
	for _, m := range months {
		lines = append(lines, Line{Month: m, Description: Description(m.Month), Excluded: excludedMerchants[m.MerchantID]})
	}
	return lines, nil
}

// Run facture les mois terminés depuis from : pour chaque établissement et
// chaque mois non facturé, une ligne « SMS <mois> » sur la prochaine facture
// de son abonnement Stripe. Rejouable : un mois facturé ne l'est jamais deux
// fois (table merchant_sms_invoice_items, puis clé de la ligne chez Stripe).
// Un mois sans abonnement facturable attend le passage suivant.
func (s *Service) Run(ctx context.Context, now, from time.Time) (Result, error) {
	var res Result
	months, err := s.repo.ListUnbilled(ctx, from, billableBefore(now))
	if err != nil {
		return res, err
	}
	for _, m := range months {
		switch {
		case excludedMerchants[m.MerchantID]:
			res.Excluded++
			continue
		case !m.Billable:
			res.Deferred++
			continue
		}
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if err := s.bill(ctx, m); err != nil {
			res.Failed++
			s.log.Error("smsbilling: mois non facturé, retenté au passage suivant",
				zap.String("merchant_id", m.MerchantID), zap.String("month", m.Month.Format("2006-01")), zap.Error(err))
			continue
		}
		res.Billed++
		res.Amount += m.AmountCents
	}
	return res, nil
}

func (s *Service) bill(ctx context.Context, m Month) error {
	key := billingKey(m)
	// Ligne déjà créée lors d'un passage interrompu avant d'être notée : on la
	// note sans en créer une seconde (la clé d'idempotence Stripe ne vaut que
	// 24 h). Toute ligne d'un mois est créée après la fin de ce mois.
	itemID, err := s.stripe.FindInvoiceItemByKey(m.StripeCustomerID, key, m.Month.AddDate(0, 1, 0))
	if err != nil {
		return err
	}
	if itemID == "" {
		itemID, err = s.stripe.CreateSubscriptionInvoiceItem(stripeclient.SubscriptionInvoiceItem{
			CustomerID:     m.StripeCustomerID,
			SubscriptionID: m.StripeSubscriptionID,
			AmountCents:    m.AmountCents,
			Description:    Description(m.Month),
			Key:            key,
			Metadata: map[string]string{
				"merchant_id": m.MerchantID,
				"code":        "sms",
				"month":       m.Month.Format("2006-01"),
				"segments":    strconv.Itoa(m.Segments),
			},
		})
		if err != nil {
			return err
		}
	}
	return s.repo.RecordBilled(ctx, m, itemID)
}

// billableBefore : premier jour du dernier mois non terminé depuis
// closingDelay. Les mois strictement antérieurs sont facturables.
func billableBefore(now time.Time) time.Time {
	t := now.UTC().Add(-closingDelay)
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}
