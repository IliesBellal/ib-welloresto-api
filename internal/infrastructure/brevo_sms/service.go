package brevo_sms

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	requestlogger "welloresto-api/internal/middleware/request_logger"
	"welloresto-api/internal/safego"

	"welloresto-api/internal/infrastructure/sms"
)

// Config holds Brevo API configuration
type Config struct {
	APIKey string
}

// BrevoSMS is the implementation of sms.Service using Brevo API
type BrevoSMS struct {
	apiKey     string
	httpClient *http.Client
}

type sendSMSResponse struct {
	MessageID interface{} `json:"messageId"`
	// SMSCount : nombre de segments facturés par Brevo pour ce message.
	SMSCount int `json:"smsCount"`
}

// NewBrevoSMS creates a new instance of the BrevoSMS service
func NewBrevoSMS(cfg Config) sms.Service {
	return &BrevoSMS{
		apiKey: cfg.APIKey,
		// Délai maximum (docs/robustesse-alertes.md, A2).
		httpClient: &http.Client{Timeout: 10 * time.Second, Transport: requestlogger.Transport(nil)},
	}
}

// SendSMSAsync sends an SMS message asynchronously.
// senderID is the identifier of the sender (e.g., "WelloResto", merchant name, etc.)
// phoneNumber should be in international format (e.g., "+33612345678")
func (b *BrevoSMS) SendSMSAsync(senderID, phoneNumber, message string) {
	safego.Go("brevo_sms.send", func() {
		_, err := b.sendSMSViaBrevo(senderID, phoneNumber, message)
		if err != nil {
			log.Printf("ERROR sending SMS via Brevo to %s: %v", phoneNumber, err)
			asyncSendFailed(err)
		} else {
			log.Printf("SMS sent successfully via Brevo to %s (sender: %s)", phoneNumber, senderID)
		}
	})
}

// SendSMSAsyncWithMessageID sends an SMS asynchronously and returns the Brevo
// messageId through the callback when available.
func (b *BrevoSMS) SendSMSAsyncWithMessageID(senderID, phoneNumber, message string, onSent func(messageID string)) {
	safego.Go("brevo_sms.send_with_message_id", func() {
		result, err := b.sendSMSViaBrevo(senderID, phoneNumber, message)
		if err != nil {
			log.Printf("ERROR sending SMS via Brevo to %s: %v", phoneNumber, err)
			asyncSendFailed(err)
			return
		}
		if onSent != nil {
			onSent(result.MessageID)
		}
		log.Printf("SMS sent successfully via Brevo to %s (sender: %s)", phoneNumber, senderID)
	})
}

// SendSMS sends an SMS synchronously and returns the Brevo messageId and the
// number of segments Brevo billed, so the caller knows whether it was
// accepted and what it cost (merchantsms counts only accepted SMS, by segment).
func (b *BrevoSMS) SendSMS(senderID, phoneNumber, message string) (sms.SendResult, error) {
	return b.sendSMSViaBrevo(senderID, phoneNumber, message)
}

// SendOrderConfirmationSMS sends an order confirmation SMS
func (b *BrevoSMS) SendOrderConfirmationSMS(senderID, phoneNumber string, data sms.OrderConfirmationSMSData) {
	b.SendSMSAsync(senderID, phoneNumber, sms.OrderConfirmationMessage(data))
}

// TriggerTestSMS sends a test SMS
func (b *BrevoSMS) TriggerTestSMS(writer http.ResponseWriter, request *http.Request) {
	data := sms.OrderConfirmationSMSData{
		MerchantName: "Brasserie Du Midi",
		OrderID:      "ORD-12345",
		OrderTotal:   "12.50 €",
		TrackingURL:  "http://dashboard",
	}

	b.SendOrderConfirmationSMS("WelloResto", "+33609217928", data)
	writer.WriteHeader(http.StatusOK)
	writer.Write([]byte("Test SMS triggered"))
}

// sendSMSViaBrevo envoie le SMS puis, une fois accepté, sa copie (copy.go).
func (b *BrevoSMS) sendSMSViaBrevo(senderID, phoneNumber, message string) (sms.SendResult, error) {
	result, err := b.postSMS(senderID, phoneNumber, message)
	if err == nil {
		safego.Go("brevo_sms.send_copy", func() { b.sendCopy(senderID, phoneNumber, message) })
	}
	return result, err
}

// postSMS sends the actual SMS via Brevo API
func (b *BrevoSMS) postSMS(senderID, phoneNumber, message string) (sms.SendResult, error) {
	// Prepare the request payload according to Brevo SMS API
	// Reference: https://developers.brevo.com/reference/sendtransactional-sms
	payload := map[string]interface{}{
		"sender":    senderID,
		"recipient": phoneNumber,
		"content":   message,
		"type":      "transactional", // Type of SMS (transactional or marketing)
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return sms.SendResult{}, fmt.Errorf("failed to marshal payload: %w", err)
	}

	// Create the HTTP request
	req, err := http.NewRequest("POST", "https://api.brevo.com/v3/transactionalSMS/send", bytes.NewBuffer(bodyBytes))
	if err != nil {
		return sms.SendResult{}, fmt.Errorf("failed to create request: %w", err)
	}

	// Set headers
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("api-key", b.apiKey)

	// Send the request
	resp, err := b.httpClient.Do(req)
	if err != nil {
		return sms.SendResult{}, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)

	// Check response status
	if resp.StatusCode >= 400 {
		return sms.SendResult{}, &apiError{status: resp.StatusCode, body: string(respBody)}
	}

	// Réponse illisible : le SMS est quand même parti (statut 2xx), le nombre
	// de segments sera estimé par l'appelant.
	var parsed sendSMSResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return sms.SendResult{}, nil
	}
	result := sms.SendResult{Segments: parsed.SMSCount}
	switch v := parsed.MessageID.(type) {
	case string:
		result.MessageID = strings.TrimSpace(v)
	case float64:
		result.MessageID = strconv.FormatInt(int64(v), 10)
	case int64:
		result.MessageID = strconv.FormatInt(v, 10)
	}
	return result, nil
}

func (b *BrevoSMS) SendOTP(tel, otp string) {
	message := fmt.Sprintf("Votre code de vérification est le %s\n Un employé de Wello Resto ne vous demandera jamais votre code secret.", otp)

	b.SendSMSAsync("WelloResto", tel, message)
}
