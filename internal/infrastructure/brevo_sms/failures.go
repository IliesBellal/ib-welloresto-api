package brevo_sms

import (
	"context"
	"fmt"

	"welloresto-api/internal/infrastructure/sms"
)

// apiError est une réponse en erreur de l'API SMS de Brevo ; son statut HTTP
// est repris dans diagnostic_events (sms.RecordSendFailure).
type apiError struct {
	status int
	body   string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("brevo SMS API error (status %d): %s", e.status, e.body)
}

func (e *apiError) HTTPStatus() int { return e.status }

// asyncSendFailed enregistre l'échec d'un envoi asynchrone
// (docs/robustesse-alertes.md §2.3).
func asyncSendFailed(err error) {
	sms.RecordSendFailure(context.Background(), "", err)
}
