package sms

import (
	"context"
	"errors"

	"welloresto-api/internal/diagnostics"
)

// KindSendFailed : échec d'un envoi de SMS asynchrone (diagnostic_events —
// docs/robustesse-alertes.md §2.3). Sévérité error (alerte à l'équipe), sauf
// un refus 400 du fournisseur, presque toujours un numéro invalide saisi par le
// client : warn, consigné sans réveiller l'équipe.
const KindSendFailed = "sms_send_failed"

// HTTPStatusError est implémentée par les erreurs du fournisseur qui portent
// un statut HTTP.
type HTTPStatusError interface {
	HTTPStatus() int
}

// RecordSendFailure enregistre l'échec d'un envoi asynchrone, établissement
// facultatif. Jamais le numéro ni le texte : SafeError masque un numéro
// recopié dans le message du fournisseur.
func RecordSendFailure(ctx context.Context, merchantID string, err error) {
	if err == nil {
		return
	}
	data := map[string]any{"error": diagnostics.SafeError(err)}
	severity := diagnostics.SeverityError
	var statusErr HTTPStatusError
	if errors.As(err, &statusErr) {
		data["status"] = statusErr.HTTPStatus()
		if statusErr.HTTPStatus() == 400 {
			severity = diagnostics.SeverityWarn
		}
	}
	diagnostics.Record(ctx, diagnostics.Event{
		Kind:       KindSendFailed,
		Severity:   severity,
		MerchantID: merchantID,
		Data:       data,
	})
}
