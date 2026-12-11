package brevo_mailer

import (
	"context"
	"errors"
	"fmt"

	"welloresto-api/internal/diagnostics"
)

// KindEmailSendFailed : échec d'un envoi asynchrone (diagnostic_events —
// docs/robustesse-alertes.md §2.3). Sévérité error (alerte à l'équipe), sauf
// un refus 400 de Brevo, presque toujours une adresse invalide saisie par le
// client : warn, consigné sans réveiller l'équipe.
const KindEmailSendFailed = "email_send_failed"

// apiError est une réponse en erreur de l'API Brevo ; son statut HTTP est
// repris dans diagnostic_events.
type apiError struct {
	status int
	body   string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("brevo API error (status %d): %s", e.status, e.body)
}

// asyncSendFailed enregistre l'échec d'un envoi asynchrone. stage vaut
// "render" (gabarit) ou "send" (appel Brevo). Jamais l'adresse, le sujet ni le
// contenu : SafeError masque une adresse recopiée dans le message de Brevo.
func asyncSendFailed(stage, templateName string, err error) {
	data := map[string]any{"stage": stage, "error": diagnostics.SafeError(err)}
	severity := diagnostics.SeverityError
	var apiErr *apiError
	if errors.As(err, &apiErr) {
		data["status"] = apiErr.status
		if apiErr.status == 400 {
			severity = diagnostics.SeverityWarn
		}
	}
	diagnostics.Record(context.Background(), diagnostics.Event{
		Kind:        KindEmailSendFailed,
		Severity:    severity,
		SubjectType: "template",
		SubjectID:   templateName,
		Data:        data,
	})
}
