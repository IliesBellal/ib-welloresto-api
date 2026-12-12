package stripeclient

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/stripe/stripe-go/v84"
)

// Empreinte bancaire des réservations (docs/reservation-empreinte.md) : carte
// enregistrée à la réservation en ligne (Checkout mode=setup, formulaire
// intégré à la page), prélevée plus tard hors session si le client ne vient
// pas. Tous les appels se font sur le compte connecté de l'établissement, sans
// commission WelloResto (D6), avec un délai de 10 s (withStripeTimeout).

// BookingGuaranteeChannel : métadonnée « channel » des objets Stripe d'une
// empreinte. Le webhook les aiguille vers le module bookingguarantee avant le
// traitement ScanNOrder.
const BookingGuaranteeChannel = "booking_guarantee"

// GuaranteeCustomer : client Stripe créé sur le compte connecté à la
// réservation.
type GuaranteeCustomer struct {
	AccountID string
	Email     string
	Name      string
	Phone     string
	Metadata  map[string]string
}

// CreateGuaranteeCustomer crée le client Stripe de la réservation.
func (c *StripeManager) CreateGuaranteeCustomer(ctx context.Context, p GuaranteeCustomer) (string, error) {
	if strings.TrimSpace(p.AccountID) == "" {
		return "", errors.New("booking guarantee: no connected account")
	}
	ctx, cancel := withStripeTimeout(ctx)
	defer cancel()
	params := &stripe.CustomerParams{Metadata: p.Metadata}
	if v := strings.TrimSpace(p.Email); v != "" {
		params.Email = stripe.String(v)
	}
	if v := strings.TrimSpace(p.Name); v != "" {
		params.Name = stripe.String(v)
	}
	if v := strings.TrimSpace(p.Phone); v != "" {
		params.Phone = stripe.String(v)
	}
	params.Context = ctx
	params.SetStripeAccount(p.AccountID)
	cust, err := c.client.Customers.New(params)
	if err != nil {
		return "", err
	}
	return cust.ID, nil
}

// GuaranteeSetupSession : session Checkout mode=setup intégrée à la page de
// réservation (ui_mode=embedded).
type GuaranteeSetupSession struct {
	AccountID  string
	CustomerID string
	PolicyText string // affiché au-dessus du bouton (≤ 1 200 caractères)
	ReturnURL  string // doit contenir {CHECKOUT_SESSION_ID}
	ExpiresAt  time.Time
	Metadata   map[string]string
}

// CreateGuaranteeSetupSession crée la session et renvoie son identifiant et
// le client_secret que le site passe à Stripe.js.
func (c *StripeManager) CreateGuaranteeSetupSession(ctx context.Context, p GuaranteeSetupSession) (sessionID, clientSecret string, err error) {
	if strings.TrimSpace(p.AccountID) == "" || strings.TrimSpace(p.CustomerID) == "" {
		return "", "", errors.New("booking guarantee: account or customer missing")
	}
	ctx, cancel := withStripeTimeout(ctx)
	defer cancel()
	params := &stripe.CheckoutSessionParams{
		Mode:                 stripe.String(string(stripe.CheckoutSessionModeSetup)),
		UIMode:               stripe.String(string(stripe.CheckoutSessionUIModeEmbedded)),
		Customer:             stripe.String(p.CustomerID),
		PaymentMethodTypes:   stripe.StringSlice([]string{"card"}),
		Currency:             stripe.String(string(stripe.CurrencyEUR)),
		ReturnURL:            stripe.String(p.ReturnURL),
		RedirectOnCompletion: stripe.String(string(stripe.CheckoutSessionRedirectOnCompletionIfRequired)),
		ExpiresAt:            stripe.Int64(p.ExpiresAt.Unix()),
		Metadata:             p.Metadata,
		SetupIntentData:      &stripe.CheckoutSessionSetupIntentDataParams{Metadata: p.Metadata},
	}
	if msg := truncateRunes(strings.TrimSpace(p.PolicyText), 1200); msg != "" {
		params.CustomText = &stripe.CheckoutSessionCustomTextParams{
			Submit: &stripe.CheckoutSessionCustomTextSubmitParams{Message: stripe.String(msg)},
		}
	}
	params.Context = ctx
	params.SetStripeAccount(p.AccountID)
	session, err := c.client.CheckoutSessions.New(params)
	if err != nil {
		return "", "", err
	}
	return session.ID, session.ClientSecret, nil
}

// GuaranteeSetupResult : état d'une session d'enregistrement de carte.
type GuaranteeSetupResult struct {
	SessionStatus   string // open, complete, expired
	SetupIntentID   string
	SetupSucceeded  bool
	PaymentMethodID string
	CardBrand       string
	CardLast4       string
	Metadata        map[string]string
}

// GetGuaranteeSetupSession relit la session et, si elle est terminée, son
// SetupIntent avec la carte (marque et 4 derniers chiffres seulement).
func (c *StripeManager) GetGuaranteeSetupSession(ctx context.Context, accountID, sessionID string) (GuaranteeSetupResult, error) {
	var res GuaranteeSetupResult
	ctx, cancel := withStripeTimeout(ctx)
	defer cancel()
	sp := &stripe.CheckoutSessionParams{}
	sp.Context = ctx
	sp.SetStripeAccount(accountID)
	session, err := c.client.CheckoutSessions.Get(sessionID, sp)
	if err != nil {
		return res, err
	}
	res.SessionStatus = string(session.Status)
	res.Metadata = session.Metadata
	if session.SetupIntent == nil || session.SetupIntent.ID == "" {
		return res, nil
	}
	res.SetupIntentID = session.SetupIntent.ID
	ip := &stripe.SetupIntentParams{}
	ip.Context = ctx
	ip.SetStripeAccount(accountID)
	ip.AddExpand("payment_method")
	si, err := c.client.SetupIntents.Get(session.SetupIntent.ID, ip)
	if err != nil {
		return res, err
	}
	res.SetupSucceeded = si.Status == stripe.SetupIntentStatusSucceeded
	if si.PaymentMethod != nil {
		res.PaymentMethodID = si.PaymentMethod.ID
		if si.PaymentMethod.Card != nil {
			res.CardBrand = string(si.PaymentMethod.Card.Brand)
			res.CardLast4 = si.PaymentMethod.Card.Last4
		}
	}
	return res, nil
}

// ExpireCheckoutSession ferme une session encore ouverte. Une session déjà
// terminée ou expirée n'est pas une erreur.
func (c *StripeManager) ExpireCheckoutSession(ctx context.Context, accountID, sessionID string) error {
	ctx, cancel := withStripeTimeout(ctx)
	defer cancel()
	params := &stripe.CheckoutSessionExpireParams{}
	params.Context = ctx
	params.SetStripeAccount(accountID)
	_, err := c.client.CheckoutSessions.Expire(sessionID, params)
	var se *stripe.Error
	if errors.As(err, &se) && se.HTTPStatusCode == 400 {
		// « Only Checkout Sessions with a status of open can be expired » :
		// l'appelant relit la session pour savoir ce qu'elle est devenue.
		return nil
	}
	return err
}

// GuaranteeCharge : prélèvement hors session sur la carte enregistrée.
type GuaranteeCharge struct {
	AccountID       string
	CustomerID      string
	PaymentMethodID string
	AmountCents     int64
	Description     string
	IdempotencyKey  string
	Metadata        map[string]string
}

// Statuts de GuaranteeChargeResult.Status.
const (
	GuaranteeChargeSucceeded      = "succeeded"
	GuaranteeChargeProcessing     = "processing"
	GuaranteeChargeRequiresAction = "requires_action"
	GuaranteeChargeFailed         = "failed"
)

// GuaranteeChargeResult : issue d'un prélèvement (ou d'une relecture).
type GuaranteeChargeResult struct {
	PaymentIntentID string
	Status          string // GuaranteeCharge*
	DeclineCode     string // code de refus Stripe (decline_code, sinon code)
	Message         string // message Stripe (anglais), jamais affiché tel quel
}

// ChargeGuarantee crée et confirme le PaymentIntent hors session. Un refus de
// carte n'est pas une erreur : il est rendu dans le résultat. err != nil
// signifie que l'issue est inconnue (délai, réseau, erreur Stripe) : le
// prélèvement reste en attente et la tâche de rattrapage relit Stripe.
func (c *StripeManager) ChargeGuarantee(ctx context.Context, p GuaranteeCharge) (GuaranteeChargeResult, error) {
	if strings.TrimSpace(p.AccountID) == "" || strings.TrimSpace(p.PaymentMethodID) == "" {
		return GuaranteeChargeResult{}, errors.New("booking guarantee: account or card missing")
	}
	if p.AmountCents <= 0 {
		return GuaranteeChargeResult{}, fmt.Errorf("booking guarantee: invalid amount %d", p.AmountCents)
	}
	ctx, cancel := withStripeTimeout(ctx)
	defer cancel()
	params := &stripe.PaymentIntentParams{
		Amount:             stripe.Int64(p.AmountCents),
		Currency:           stripe.String(string(stripe.CurrencyEUR)),
		Customer:           stripe.String(p.CustomerID),
		PaymentMethod:      stripe.String(p.PaymentMethodID),
		PaymentMethodTypes: stripe.StringSlice([]string{"card"}),
		OffSession:         stripe.Bool(true),
		Confirm:            stripe.Bool(true),
		Description:        stripe.String(p.Description),
		Metadata:           p.Metadata,
	}
	params.Context = ctx
	params.SetStripeAccount(p.AccountID)
	if p.IdempotencyKey != "" {
		params.SetIdempotencyKey(p.IdempotencyKey)
	}
	pi, err := c.client.PaymentIntents.New(params)
	if err != nil {
		var se *stripe.Error
		if errors.As(err, &se) && se.Type == stripe.ErrorTypeCard {
			res := GuaranteeChargeResult{Status: GuaranteeChargeFailed, Message: se.Msg, DeclineCode: string(se.DeclineCode)}
			if res.DeclineCode == "" {
				res.DeclineCode = string(se.Code)
			}
			if se.PaymentIntent != nil {
				res.PaymentIntentID = se.PaymentIntent.ID
			}
			if se.Code == stripe.ErrorCodeAuthenticationRequired || res.DeclineCode == string(stripe.ErrorCodeAuthenticationRequired) {
				res.Status = GuaranteeChargeRequiresAction
			}
			return res, nil
		}
		if errors.As(err, &se) && definitiveRefusal(se) {
			// Demande refusée par Stripe (carte détachée ou inutilisable,
			// compte...) : aucun PaymentIntent créé, la réponse ne changera
			// pas. Rendue comme un refus, pas comme une issue inconnue.
			return GuaranteeChargeResult{Status: GuaranteeChargeFailed, Message: se.Msg, DeclineCode: string(se.Code)}, nil
		}
		return GuaranteeChargeResult{}, err
	}
	return guaranteeChargeResult(pi), nil
}

// definitiveRefusal : erreur Stripe qui dit que la demande a été refusée et
// le sera encore (requête invalide ou accès refusé, hors conflit
// d'idempotence et limite de débit).
func definitiveRefusal(se *stripe.Error) bool {
	if se.Type != stripe.ErrorTypeInvalidRequest && se.Type != stripe.ErrorType("permission_error") {
		return false
	}
	switch se.HTTPStatusCode {
	case 400, 402, 403, 404:
		return true
	}
	return false
}

// GetGuaranteePaymentIntent relit un PaymentIntent de prélèvement.
func (c *StripeManager) GetGuaranteePaymentIntent(ctx context.Context, accountID, paymentIntentID string) (GuaranteeChargeResult, error) {
	ctx, cancel := withStripeTimeout(ctx)
	defer cancel()
	params := &stripe.PaymentIntentParams{}
	params.Context = ctx
	params.SetStripeAccount(accountID)
	pi, err := c.client.PaymentIntents.Get(paymentIntentID, params)
	if err != nil {
		return GuaranteeChargeResult{}, err
	}
	return guaranteeChargeResult(pi), nil
}

func guaranteeChargeResult(pi *stripe.PaymentIntent) GuaranteeChargeResult {
	res := GuaranteeChargeResult{PaymentIntentID: pi.ID}
	switch pi.Status {
	case stripe.PaymentIntentStatusSucceeded:
		res.Status = GuaranteeChargeSucceeded
	case stripe.PaymentIntentStatusProcessing, stripe.PaymentIntentStatusRequiresCapture, stripe.PaymentIntentStatusRequiresConfirmation:
		res.Status = GuaranteeChargeProcessing
	case stripe.PaymentIntentStatusRequiresAction:
		res.Status = GuaranteeChargeRequiresAction
	default: // requires_payment_method, canceled
		res.Status = GuaranteeChargeFailed
	}
	if e := pi.LastPaymentError; e != nil {
		res.Message = e.Msg
		res.DeclineCode = string(e.DeclineCode)
		if res.DeclineCode == "" {
			res.DeclineCode = string(e.Code)
		}
		if res.Status == GuaranteeChargeFailed && e.Code == stripe.ErrorCodeAuthenticationRequired {
			res.Status = GuaranteeChargeRequiresAction
		}
	}
	return res
}

// GuaranteePaymentLink : session Checkout mode=payment envoyée au client quand
// sa banque demande une validation.
type GuaranteePaymentLink struct {
	AccountID   string
	CustomerID  string
	AmountCents int64
	Label       string
	SuccessURL  string
	CancelURL   string
	ExpiresAt   time.Time
	Metadata    map[string]string
}

// CreateGuaranteePaymentLink crée la session et renvoie son identifiant et
// son adresse.
func (c *StripeManager) CreateGuaranteePaymentLink(ctx context.Context, p GuaranteePaymentLink) (sessionID, url string, err error) {
	if strings.TrimSpace(p.AccountID) == "" {
		return "", "", errors.New("booking guarantee: no connected account")
	}
	if p.AmountCents <= 0 {
		return "", "", fmt.Errorf("booking guarantee: invalid amount %d", p.AmountCents)
	}
	ctx, cancel := withStripeTimeout(ctx)
	defer cancel()
	params := &stripe.CheckoutSessionParams{
		Mode: stripe.String(string(stripe.CheckoutSessionModePayment)),
		LineItems: []*stripe.CheckoutSessionLineItemParams{{
			Quantity: stripe.Int64(1),
			PriceData: &stripe.CheckoutSessionLineItemPriceDataParams{
				Currency:    stripe.String(string(stripe.CurrencyEUR)),
				ProductData: &stripe.CheckoutSessionLineItemPriceDataProductDataParams{Name: stripe.String(p.Label)},
				UnitAmount:  stripe.Int64(p.AmountCents),
			},
		}},
		PaymentMethodTypes: stripe.StringSlice([]string{"card"}),
		SuccessURL:         stripe.String(p.SuccessURL),
		CancelURL:          stripe.String(p.CancelURL),
		ExpiresAt:          stripe.Int64(p.ExpiresAt.Unix()),
		Metadata:           p.Metadata,
		PaymentIntentData: &stripe.CheckoutSessionPaymentIntentDataParams{
			CaptureMethod: stripe.String(string(stripe.PaymentIntentCaptureMethodAutomatic)),
			Description:   stripe.String(p.Label),
			Metadata:      p.Metadata,
		},
	}
	if strings.TrimSpace(p.CustomerID) != "" {
		params.Customer = stripe.String(p.CustomerID)
	}
	params.Context = ctx
	params.SetStripeAccount(p.AccountID)
	session, err := c.client.CheckoutSessions.New(params)
	if err != nil {
		return "", "", err
	}
	return session.ID, session.URL, nil
}

// GuaranteePaymentLinkState : état d'une session de lien de paiement.
type GuaranteePaymentLinkState struct {
	SessionStatus   string // open, complete, expired
	Paid            bool
	PaymentIntentID string
	URL             string // page de paiement, tant que la session est ouverte
}

// GetGuaranteePaymentLink relit une session de lien de paiement.
func (c *StripeManager) GetGuaranteePaymentLink(ctx context.Context, accountID, sessionID string) (GuaranteePaymentLinkState, error) {
	ctx, cancel := withStripeTimeout(ctx)
	defer cancel()
	params := &stripe.CheckoutSessionParams{}
	params.Context = ctx
	params.SetStripeAccount(accountID)
	session, err := c.client.CheckoutSessions.Get(sessionID, params)
	if err != nil {
		return GuaranteePaymentLinkState{}, err
	}
	st := GuaranteePaymentLinkState{
		SessionStatus: string(session.Status),
		Paid:          session.PaymentStatus == stripe.CheckoutSessionPaymentStatusPaid,
		URL:           session.URL,
	}
	if session.PaymentIntent != nil {
		st.PaymentIntentID = session.PaymentIntent.ID
	}
	return st, nil
}

// DetachGuaranteeCard supprime la carte enregistrée (libération). Une carte
// déjà détachée ou introuvable n'est pas une erreur.
func (c *StripeManager) DetachGuaranteeCard(ctx context.Context, accountID, paymentMethodID string) error {
	if strings.TrimSpace(paymentMethodID) == "" {
		return nil
	}
	ctx, cancel := withStripeTimeout(ctx)
	defer cancel()
	params := &stripe.PaymentMethodDetachParams{}
	params.Context = ctx
	params.SetStripeAccount(accountID)
	_, err := c.client.PaymentMethods.Detach(paymentMethodID, params)
	var se *stripe.Error
	if errors.As(err, &se) && (se.Code == stripe.ErrorCodeResourceMissing ||
		(se.HTTPStatusCode == 400 && strings.Contains(strings.ToLower(se.Msg), "not attached"))) {
		return nil
	}
	return err
}

// RefundGuaranteeCharge demande le remboursement (partiel ou total) d'un
// prélèvement. L'avoir est émis à la réception du webhook charge.refunded.
func (c *StripeManager) RefundGuaranteeCharge(ctx context.Context, accountID, paymentIntentID string, amountCents int64, idempotencyKey string, metadata map[string]string) (string, error) {
	if amountCents <= 0 {
		return "", fmt.Errorf("booking guarantee: invalid refund amount %d", amountCents)
	}
	ctx, cancel := withStripeTimeout(ctx)
	defer cancel()
	params := &stripe.RefundParams{
		PaymentIntent: stripe.String(paymentIntentID),
		Amount:        stripe.Int64(amountCents),
		Reason:        stripe.String(string(stripe.RefundReasonRequestedByCustomer)),
		Metadata:      metadata,
	}
	params.Context = ctx
	params.SetStripeAccount(accountID)
	if idempotencyKey != "" {
		params.SetIdempotencyKey(idempotencyKey)
	}
	r, err := c.client.Refunds.New(params)
	if err != nil {
		return "", err
	}
	return r.ID, nil
}

// AccountChargesEnabled : le compte connecté peut encaisser (lecture en
// direct chez Stripe, à l'activation de l'empreinte).
func (c *StripeManager) AccountChargesEnabled(ctx context.Context, accountID string) (bool, error) {
	ctx, cancel := withStripeTimeout(ctx)
	defer cancel()
	params := &stripe.AccountParams{}
	params.Context = ctx
	acc, err := c.client.Accounts.GetByID(accountID, params)
	if err != nil {
		return false, err
	}
	return acc.ChargesEnabled, nil
}

// truncateRunes coupe s à max caractères (pas octets).
func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
