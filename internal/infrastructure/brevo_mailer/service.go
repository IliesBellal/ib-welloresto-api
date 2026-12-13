package brevo_mailer

import (
	requestlogger "welloresto-api/internal/middleware/request_logger"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"welloresto-api/internal/infrastructure/mailer"
	"welloresto-api/internal/models"
	"welloresto-api/internal/safego"
)

// Config holds Brevo API configuration
type Config struct {
	APIKey string
}

// BrevoMailer is the implementation of mailer.Service using Brevo API
type BrevoMailer struct {
	apiKey     string
	httpClient *http.Client
}

type sendEmailResponse struct {
	MessageID string `json:"messageId"`
}

// NewBrevoMailer creates a new instance of the BrevoMailer service
func NewBrevoMailer(cfg Config) mailer.Service {
	return &BrevoMailer{
		apiKey: cfg.APIKey,
		// Délai maximum : sans lui, une API Brevo qui ne répond plus bloquerait
		// sans fin l'envoi et, pour les envois synchrones, la tâche appelante
		// (docs/robustesse-alertes.md, A2).
		httpClient: &http.Client{Timeout: 10 * time.Second, Transport: requestlogger.Transport(nil)},
	}
}

// SendAsync sends an email in a separate Goroutine (non-blocking).
// templateName must match the filename in the templates/ folder (e.g., "payout_notification.html").
// data is the struct or map containing variables to inject into the HTML.
func (b *BrevoMailer) SendAsync(fromName, fromEmail, to, subject, templateName string, data interface{}) {
	safego.Go("brevo_mailer.send", func() {
		html, err := b.renderTemplate(templateName, data)
		if err != nil {
			log.Printf("ERROR rendering template %s: %v", templateName, err)
			asyncSendFailed("render", templateName, err)
			return
		}

		_, err = b.sendEmailViaBrevo(fromName, fromEmail, to, subject, html)
		if err != nil {
			log.Printf("ERROR sending email via Brevo to %s: %v", to, err)
			asyncSendFailed("send", templateName, err)
		} else {
			log.Printf("Email sent successfully via Brevo to %s", to)
		}
	})
}

// SendAsyncWithAttachment is SendAsync + a single attachment (e.g. an .ics
// "add to calendar" file), sent in a separate goroutine (non-blocking).
func (b *BrevoMailer) SendAsyncWithAttachment(fromName, fromEmail, to, subject, templateName string, data interface{}, attachmentBytes []byte, attachmentName string) {
	safego.Go("brevo_mailer.send_with_attachment", func() {
		html, err := b.renderTemplate(templateName, data)
		if err != nil {
			log.Printf("ERROR rendering template %s: %v", templateName, err)
			asyncSendFailed("render", templateName, err)
			return
		}

		err = b.sendEmailViaBrevoWithAttachment(fromName, fromEmail, to, subject, html, attachmentBytes, attachmentName)
		if err != nil {
			log.Printf("ERROR sending email with attachment via Brevo to %s: %v", to, err)
			asyncSendFailed("send", templateName, err)
		} else {
			log.Printf("Email with attachment sent successfully via Brevo to %s", to)
		}
	})
}

// SendAsyncWithMessageID sends a transactional email asynchronously and returns
// the Brevo messageId through the callback when available.
func (b *BrevoMailer) SendAsyncWithMessageID(fromName, fromEmail, to, subject, templateName string, data interface{}, onSent func(messageID string)) {
	safego.Go("brevo_mailer.send_with_message_id", func() {
		html, err := b.renderTemplate(templateName, data)
		if err != nil {
			log.Printf("ERROR rendering template %s: %v", templateName, err)
			asyncSendFailed("render", templateName, err)
			return
		}

		messageID, err := b.sendEmailViaBrevo(fromName, fromEmail, to, subject, html)
		if err != nil {
			log.Printf("ERROR sending email via Brevo to %s: %v", to, err)
			asyncSendFailed("send", templateName, err)
			return
		}
		if onSent != nil {
			onSent(messageID)
		}
		log.Printf("Email sent successfully via Brevo to %s", to)
	})
}

// SendOrderConfirmationToCustomer sends an order confirmation email
func (b *BrevoMailer) SendOrderConfirmationToCustomer(to string, data mailer.ScanNOrderConfirmationData) {
	b.SendAsync(data.MerchantName, mailer.InvoiceEmail, to, "Confirmation de votre commande", "scannorder_payout.html", data)
}

// SendOrderConfirmationToCustomer sends an order confirmation email
func (b *BrevoMailer) SendOTP(data mailer.MfaOTPData) {
	email_data := mailer.MFAMailData{
		EmailBaseData: mailer.EmailBaseData{
			BrandName:    "Wello Resto",
			Year:         time.Now().Year(),
			SupportEmail: mailer.SupportEmail,
			BrandLogoURL: mailer.BrandLogoURL,
		},
		MFACode:   data.OTP,
		ExpiresIn: int(models.OTPCacheTTL.Minutes()),
	}
	// Code dans l'objet : iOS (remplissage automatique) et Gmail (« Copier le
	// code ») le détectent et proposent de le copier sans ouvrir le mail.
	b.SendAsync("Wello Resto - Security", mailer.SecurityEmail, data.UserEmail, data.OTP+" est votre code de vérification Wello Resto", "otp.html", email_data)
}

// SendPasswordReset sends the "mot de passe oublié" link.
// data.ResetURL embeds the clear reset token — never log it.
func (b *BrevoMailer) SendPasswordReset(data mailer.PasswordResetData) {
	email_data := mailer.PasswordResetMailData{
		EmailBaseData: mailer.EmailBaseData{
			BrandName:    "Wello Resto",
			Year:         time.Now().Year(),
			SupportEmail: mailer.SupportEmail,
			BrandLogoURL: mailer.BrandLogoURL,
		},
		FirstName: data.FirstName,
		ResetURL:  data.ResetURL,
		ExpiresIn: data.ExpiresIn,
	}
	b.SendAsync("Wello Resto - Security", mailer.SecurityEmail, data.UserEmail, "Réinitialisation de votre mot de passe", "password_reset.html", email_data)
}

// SendRefundNotification sends a refund notification email
func (b *BrevoMailer) SendRefundNotification(email string, data mailer.RefundData) {
	b.SendAsync("Wello Resto", mailer.InvoiceEmail, email, "Remboursement", "customer_refund.html", data)
}

// SendPayoutPaidNotification sends a payout notification email
func (b *BrevoMailer) SendPayoutPaidNotification(email string, name string, payout mailer.PayoutData) {
	safego.Go("brevo_mailer.send_payout_paid", func() {
		html, renderErr := b.renderTemplate("payout_notification.html", payout)
		if renderErr != nil {
			log.Printf("ERROR rendering payout template: %v", renderErr)
			asyncSendFailed("render", "payout_notification.html", renderErr)
			return
		}

		_, err := b.sendEmailViaBrevo("Wello Resto", mailer.InvoiceEmail, email, "Votre virement est en route"+payout.Establishment.SubjectSuffix(), html)
		if err != nil {
			log.Printf("ERROR sending payout email via Brevo to %s: %v", email, err)
			asyncSendFailed("send", "payout_notification.html", err)
		} else {
			log.Printf("Payout email sent successfully via Brevo to %s", email)
		}
	})
}

// SendOpsAlert envoie l'alerte à l'équipe WelloResto, de façon synchrone :
// la tâche RunOpsAlerts ne marque les événements traités qu'une fois l'e-mail
// parti (docs/robustesse-alertes.md, A3). Un e-mail par destinataire ; réussi
// dès qu'un destinataire l'a reçu, pour qu'une adresse invalide n'empêche pas
// les autres d'être prévenus. Pas d'appel à diagnostics ici : un échec ne doit
// pas alimenter l'alerte elle-même.
func (b *BrevoMailer) SendOpsAlert(to []string, data mailer.OpsAlertData) error {
	html, err := b.renderTemplate("ops_alert.html", data)
	if err != nil {
		return fmt.Errorf("failed to render ops alert template: %w", err)
	}
	subject := data.Subject()
	var errs []error
	sent := 0
	for _, addr := range to {
		if _, err := b.sendEmailViaBrevo("Wello Resto - Alertes", mailer.SecurityEmail, addr, subject, html); err != nil {
			errs = append(errs, err)
			continue
		}
		sent++
	}
	if sent == 0 {
		return fmt.Errorf("ops alert not sent: %w", errors.Join(append(errs, errors.New("no recipient"))...))
	}
	if len(errs) > 0 {
		log.Printf("WARN ops alert: %d of %d recipient(s) failed: %v", len(errs), len(to), errors.Join(errs...))
	}
	return nil
}

// SendInvoiceEmailToCustomer sends an invoice PDF as attachment, synchronously (the caller needs to know if it failed)
func (b *BrevoMailer) SendInvoiceEmailToCustomer(to, customerName, merchantName, receiptNumber string, pdfBytes []byte, fileName string) error {
	merchantName = strings.TrimSpace(merchantName)
	if merchantName == "" {
		merchantName = "Wello Resto"
	}

	data := mailer.InvoiceEmailData{
		// Couleur et logo non transmis par l'appelant : cadre par défaut au nom
		// de l'établissement (docs/emails-styles.md, « Reste à faire »).
		Brand:         mailer.NewMerchantBrand(merchantName, "", "", ""),
		MerchantName:  merchantName,
		CustomerName:  strings.TrimSpace(customerName),
		SupportEmail:  mailer.SupportEmail,
		ReceiptNumber: receiptNumber,
	}

	html, err := b.renderTemplate("invoice_email.html", data)
	if err != nil {
		return fmt.Errorf("failed to render invoice email template: %w", err)
	}

	subject := "Votre facture " + merchantName
	return b.sendEmailViaBrevoWithAttachment(merchantName, mailer.InvoiceEmail, to, subject, html, pdfBytes, fileName)
}

// SendPayoutDocuments envoie le relevé de versement (et la facture de commission
// s'il y en a une) d'un payout, de façon synchrone.
func (b *BrevoMailer) SendPayoutDocuments(to string, data mailer.PayoutDocumentsData, attachments []mailer.Attachment) error {
	if data.SupportEmail == "" {
		data.SupportEmail = mailer.SupportEmail
	}

	html, err := b.renderTemplate("payout_documents.html", data)
	if err != nil {
		return fmt.Errorf("failed to render payout documents template: %w", err)
	}

	subject := "Votre relevé de versement du " + data.ArrivalDate
	if data.TestNotice != "" {
		subject = "[TEST] " + data.MerchantName + " — " + subject
	} else {
		subject += data.Establishment.SubjectSuffix()
	}
	return b.sendEmailViaBrevoWithAttachments("Wello Resto", mailer.InvoiceEmail, to, subject, html, attachments)
}

// SendCommissionInvoice envoie la facture de commission mensuelle et son récapitulatif, de façon synchrone.
func (b *BrevoMailer) SendCommissionInvoice(to string, data mailer.CommissionInvoiceData, attachments []mailer.Attachment) error {
	if data.SupportEmail == "" {
		data.SupportEmail = mailer.SupportEmail
	}

	html, err := b.renderTemplate("commission_invoice.html", data)
	if err != nil {
		return fmt.Errorf("failed to render commission invoice template: %w", err)
	}

	subject := "Votre facture de commission Wello Resto — " + data.Month
	if data.TestNotice != "" {
		subject = "[TEST] " + data.MerchantName + " — " + subject
	} else {
		subject += data.Establishment.SubjectSuffix()
	}
	return b.sendEmailViaBrevoWithAttachments("Wello Resto", mailer.InvoiceEmail, to, subject, html, attachments)
}

// SendSubscriptionInvoice envoie la facture Stripe d'un paiement d'abonnement, de façon synchrone.
func (b *BrevoMailer) SendSubscriptionInvoice(to string, data mailer.SubscriptionInvoiceData, attachment mailer.Attachment) error {
	if data.SupportEmail == "" {
		data.SupportEmail = mailer.SupportEmail
	}

	html, err := b.renderTemplate("subscription_invoice.html", data)
	if err != nil {
		return fmt.Errorf("failed to render subscription invoice template: %w", err)
	}

	subject := "Votre facture Wello Resto n° " + data.InvoiceNumber
	if data.TestNotice != "" {
		subject = "[TEST] " + data.MerchantName + " — " + subject
	} else {
		subject += data.Establishment.SubjectSuffix()
	}
	return b.sendEmailViaBrevoWithAttachments("Wello Resto", mailer.InvoiceEmail, to, subject, html, []mailer.Attachment{attachment})
}

// TriggerTestEmail sends a test email
func (b *BrevoMailer) TriggerTestEmail(writer http.ResponseWriter, request *http.Request) {
	data := mailer.ScanNOrderConfirmationData{
		OrderTotal:       "12.50 €",
		MerchantCurrency: "EUR",
		MerchantName:     "Brasserie Du Midi",
		OrderDate:        "22/08/1997",
		TrackingURL:      "http://dashboard",
	}

	b.SendOrderConfirmationToCustomer("iliesbellal@gmail.com", data)
	writer.WriteHeader(http.StatusOK)
	writer.Write([]byte("Test email triggered"))
}

// sendEmailViaBrevo sends the actual email via Brevo API
func (b *BrevoMailer) sendEmailViaBrevo(from_name, from_email, to, subject, htmlContent string) (string, error) {
	// Prepare the request payload
	payload := map[string]interface{}{
		"sender": map[string]string{
			"name":  from_name,
			"email": from_email, // Using the configured From address
		},
		"to": []map[string]string{
			{
				"email": to,
			},
		},
		"subject":     subject,
		"htmlContent": htmlContent,
	}
	withCopy(payload, to)

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("failed to marshal payload: %w", err)
	}

	// Create the HTTP request
	req, err := http.NewRequest("POST", "https://api.brevo.com/v3/smtp/email", bytes.NewBuffer(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}

	// Set headers
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("api-key", b.apiKey)

	// Send the request
	resp, err := b.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)

	// Check response status
	if resp.StatusCode >= 400 {
		return "", &apiError{status: resp.StatusCode, body: string(respBody)}
	}

	var parsed sendEmailResponse
	if err := json.Unmarshal(respBody, &parsed); err == nil {
		return strings.TrimSpace(parsed.MessageID), nil
	}

	return "", nil
}

// sendEmailViaBrevoWithAttachment sends an email with a single attachment via the Brevo API
func (b *BrevoMailer) sendEmailViaBrevoWithAttachment(from_name, from_email, to, subject, htmlContent string, attachmentBytes []byte, attachmentName string) error {
	payload := map[string]interface{}{
		"sender": map[string]string{
			"name":  from_name,
			"email": from_email,
		},
		"to": []map[string]string{
			{
				"email": to,
			},
		},
		"subject":     subject,
		"htmlContent": htmlContent,
		"attachment": []map[string]string{
			{
				"content": base64.StdEncoding.EncodeToString(attachmentBytes),
				"name":    attachmentName,
			},
		},
	}
	withCopy(payload, to)

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal payload: %w", err)
	}

	req, err := http.NewRequest("POST", "https://api.brevo.com/v3/smtp/email", bytes.NewBuffer(bodyBytes))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("api-key", b.apiKey)

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return &apiError{status: resp.StatusCode, body: string(body)}
	}

	return nil
}

// sendEmailViaBrevoWithAttachments sends an email with several attachments via the Brevo API
func (b *BrevoMailer) sendEmailViaBrevoWithAttachments(from_name, from_email, to, subject, htmlContent string, attachments []mailer.Attachment) error {
	_, err := b.sendEmailViaBrevoWithAttachmentsID(from_name, from_email, to, subject, htmlContent, attachments)
	return err
}

// sendEmailViaBrevoWithAttachmentsID est sendEmailViaBrevoWithAttachments qui
// renvoie aussi le messageId Brevo (suivi outbound_messages).
func (b *BrevoMailer) sendEmailViaBrevoWithAttachmentsID(from_name, from_email, to, subject, htmlContent string, attachments []mailer.Attachment) (string, error) {
	files := make([]map[string]string, 0, len(attachments))
	for _, a := range attachments {
		files = append(files, map[string]string{
			"content": base64.StdEncoding.EncodeToString(a.Content),
			"name":    a.Name,
		})
	}

	payload := map[string]interface{}{
		"sender":      map[string]string{"name": from_name, "email": from_email},
		"to":          []map[string]string{{"email": to}},
		"subject":     subject,
		"htmlContent": htmlContent,
	}
	if len(files) > 0 {
		payload["attachment"] = files
	}
	withCopy(payload, to)

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("failed to marshal payload: %w", err)
	}

	req, err := http.NewRequest("POST", "https://api.brevo.com/v3/smtp/email", bytes.NewBuffer(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("api-key", b.apiKey)

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode >= 400 {
		return "", &apiError{status: resp.StatusCode, body: string(respBody)}
	}
	var parsed sendEmailResponse
	if err := json.Unmarshal(respBody, &parsed); err == nil {
		return strings.TrimSpace(parsed.MessageID), nil
	}
	return "", nil
}

// SendAsyncWithAttachmentsAndMessageID est SendAsyncWithMessageID avec des
// pièces jointes (ex. le .ics d'une réservation) : onSent reçoit le messageId
// Brevo après un envoi réussi.
func (b *BrevoMailer) SendAsyncWithAttachmentsAndMessageID(fromName, fromEmail, to, subject, templateName string, data interface{}, attachments []mailer.Attachment, onSent func(messageID string)) {
	safego.Go("brevo_mailer.send_with_attachments", func() {
		html, err := b.renderTemplate(templateName, data)
		if err != nil {
			log.Printf("ERROR rendering template %s: %v", templateName, err)
			asyncSendFailed("render", templateName, err)
			return
		}
		messageID, err := b.sendEmailViaBrevoWithAttachmentsID(fromName, fromEmail, to, subject, html, attachments)
		if err != nil {
			log.Printf("ERROR sending email via Brevo to %s: %v", to, err)
			asyncSendFailed("send", templateName, err)
			return
		}
		if onSent != nil {
			onSent(messageID)
		}
		log.Printf("Email sent successfully via Brevo to %s", to)
	})
}

// SendOrderInvoice envoie au client la facture PDF d'une commande en ligne
// (orderinvoices, envoi automatique), de façon synchrone, et renvoie le
// messageId Brevo : la tâche ne marque la commande facturée qu'une fois le
// mail parti.
func (b *BrevoMailer) SendOrderInvoice(to string, data mailer.InvoiceEmailData, attachment mailer.Attachment) (string, error) {
	html, err := b.renderTemplate("invoice_email.html", data)
	if err != nil {
		return "", fmt.Errorf("failed to render invoice email template: %w", err)
	}
	subject := "Votre facture " + data.MerchantName
	if data.OrderNumber != "" {
		subject += " — commande n° " + data.OrderNumber
	}
	return b.sendEmailViaBrevoWithAttachmentsID(data.MerchantName, mailer.InvoiceEmail, to, subject, html, []mailer.Attachment{attachment})
}

// SendReviewRequest envoie une demande d'avis Google au nom de
// l'établissement (docs/scannorder-seo.md), de façon synchrone, et renvoie le
// messageId Brevo.
func (b *BrevoMailer) SendReviewRequest(to string, data mailer.ReviewRequestEmailData) (string, error) {
	html, err := b.renderTemplate("review_request.html", data)
	if err != nil {
		return "", fmt.Errorf("failed to render review request template: %w", err)
	}
	subject := "Votre avis sur " + data.MerchantName + " ?"
	return b.sendEmailViaBrevo(data.MerchantName, mailer.InvoiceEmail, to, subject, html)
}

// SendLoyaltyMessage envoie un message de fidélité (annonce ou rappel) au nom
// de l'établissement (docs/fidelite-parcours-et-cadeaux.md §11), de façon
// synchrone, et renvoie le messageId Brevo.
func (b *BrevoMailer) SendLoyaltyMessage(to string, data mailer.LoyaltyMessageEmailData) (string, error) {
	html, err := b.renderTemplate("loyalty_message.html", data)
	if err != nil {
		return "", fmt.Errorf("failed to render loyalty message template: %w", err)
	}
	subject := data.Subject
	if data.TestNotice != "" {
		subject = "[Test] " + subject
	}
	return b.sendEmailViaBrevo(data.MerchantName, mailer.InvoiceEmail, to, subject, html)
}

// SendBookingGuaranteeCharged envoie au client le mail des frais prélevés sur
// l'empreinte bancaire de sa réservation, ticket PDF joint
// (docs/reservation-empreinte.md §8.4), de façon synchrone, et renvoie le
// messageId Brevo.
func (b *BrevoMailer) SendBookingGuaranteeCharged(to string, data mailer.BookingGuaranteeChargedData, attachment mailer.Attachment) (string, error) {
	html, err := b.renderTemplate("booking_guarantee_charged.html", data)
	if err != nil {
		return "", fmt.Errorf("failed to render booking guarantee charged template: %w", err)
	}
	subject := data.FeeLabel + " — " + data.MerchantName
	return b.sendEmailViaBrevoWithAttachmentsID(data.MerchantName, mailer.InvoiceEmail, to, subject, html, []mailer.Attachment{attachment})
}

// SendBookingGuaranteePaymentLink envoie au client le lien de paiement des
// frais de sa réservation (docs/reservation-empreinte.md §7.3), de façon
// synchrone, et renvoie le messageId Brevo.
func (b *BrevoMailer) SendBookingGuaranteePaymentLink(to string, data mailer.BookingGuaranteePaymentLinkData) (string, error) {
	html, err := b.renderTemplate("booking_guarantee_payment_link.html", data)
	if err != nil {
		return "", fmt.Errorf("failed to render booking guarantee payment link template: %w", err)
	}
	subject := data.FeeLabel + " à régler — " + data.MerchantName
	return b.sendEmailViaBrevo(data.MerchantName, mailer.InvoiceEmail, to, subject, html)
}

// SendBookingGuaranteeAutoChargeNotice annonce au client le prélèvement
// automatique des frais de sa réservation (docs/reservation-empreinte.md §19),
// de façon synchrone, et renvoie le messageId Brevo.
func (b *BrevoMailer) SendBookingGuaranteeAutoChargeNotice(to string, data mailer.BookingGuaranteeAutoChargeNoticeData) (string, error) {
	html, err := b.renderTemplate("booking_guarantee_auto_charge_notice.html", data)
	if err != nil {
		return "", fmt.Errorf("failed to render booking guarantee auto charge notice template: %w", err)
	}
	subject := data.FeeLabel + " : prélèvement le " + data.ChargeDateLabel + " — " + data.MerchantName
	return b.sendEmailViaBrevo(data.MerchantName, mailer.InvoiceEmail, to, subject, html)
}

// SendBookingGuaranteeAutoChargeFailed prévient l'établissement que le
// prélèvement automatique des frais d'une réservation a été refusé
// (docs/reservation-empreinte.md §19), de façon synchrone.
func (b *BrevoMailer) SendBookingGuaranteeAutoChargeFailed(to string, data mailer.BookingGuaranteeAutoChargeFailedData) (string, error) {
	html, err := b.renderTemplate("booking_guarantee_auto_charge_failed.html", data)
	if err != nil {
		return "", fmt.Errorf("failed to render booking guarantee auto charge failed template: %w", err)
	}
	subject := "Prélèvement refusé : " + data.CustomerName + ", réservation du " + data.DateLabel
	return b.sendEmailViaBrevo("Wello Resto", mailer.InvoiceEmail, to, subject, html)
}

// renderTemplate parses and executes a template using the mailer package's embedded templates
func (b *BrevoMailer) renderTemplate(templateName string, data interface{}) (string, error) {
	// Use the helper function from the mailer package which has access to the embedded FS
	return mailer.RenderTemplate(templateName, data)
}
