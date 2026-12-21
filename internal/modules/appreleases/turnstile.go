package appreleases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// siteverifyURL est le point de contrôle serveur de Cloudflare Turnstile.
const siteverifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

// CaptchaVerifier contrôle le jeton produit par le widget du navigateur.
// Verify renvoie (false, nil) pour un jeton refusé (invalide, expiré, déjà
// utilisé) et une erreur seulement si le contrôle lui-même n'a pas pu avoir
// lieu (Cloudflare injoignable).
type CaptchaVerifier interface {
	Verify(ctx context.Context, token, remoteIP string) (bool, error)
}

// TurnstileVerifier vérifie un jeton auprès de Cloudflare Turnstile.
type TurnstileVerifier struct {
	secret string
	url    string
	client *http.Client
}

// NewTurnstileVerifier renvoie nil quand secret est vide : l'appelant sait
// alors que le contrôle n'est pas configuré et refuse la demande (jamais
// d'ouverture par défaut).
func NewTurnstileVerifier(secret string) *TurnstileVerifier {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return nil
	}
	return &TurnstileVerifier{
		secret: secret,
		url:    siteverifyURL,
		client: &http.Client{Timeout: 5 * time.Second},
	}
}

// Verify implémente CaptchaVerifier. Un jeton ne sert qu'une fois : Cloudflare
// refuse un second contrôle du même jeton.
func (v *TurnstileVerifier) Verify(ctx context.Context, token, remoteIP string) (bool, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return false, nil
	}
	form := url.Values{"secret": {v.secret}, "response": {token}}
	if remoteIP != "" {
		form.Set("remoteip", remoteIP)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.url, strings.NewReader(form.Encode()))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := v.client.Do(req)
	if err != nil {
		return false, fmt.Errorf("turnstile siteverify: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("turnstile siteverify: statut %d", resp.StatusCode)
	}
	var out struct {
		Success bool `json:"success"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
		return false, errors.New("turnstile siteverify: réponse illisible")
	}
	return out.Success, nil
}
