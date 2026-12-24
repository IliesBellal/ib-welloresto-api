package middleware

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"welloresto-api/internal/helpers"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/auth"
)

// Clé typée pour le contexte — évite les collisions avec d'autres valeurs du contexte
type contextKey string

const userContextKey contextKey = "authenticatedUser"

var ErrUnunauthenticated = errors.New("utilisateur non authentifié")

// AuthService est l'interface que ton authService doit satisfaire
// Cela permet de ne pas coupler le middleware directement au repo concret
type AuthService interface {
	GetUserByToken(ctx context.Context, token string) (*auth.UserLoginRow, error)
	IsMFAVerificationRequired(ctx context.Context, user *auth.UserLoginRow) bool
	StartMFAChallenge(ctx context.Context, user *auth.UserLoginRow)
}

// Auth est le middleware d'authentification principal
// Il vérifie le token, récupère le user (via Redis), et l'injecte dans le contexte
func Auth(service AuthService) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// ✅ IMPORTANT : Laisser passer les requêtes OPTIONS (preflight CORS)
			// Le middleware CORS doit pouvoir répondre sans authentification requise
			if r.Method == http.MethodOptions {
				next.ServeHTTP(w, r)
				return
			}

			// 1. Extraire le header
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				SetCORSHeaders(w, r)
				http.Error(w, `{"error":"token manquant"}`, http.StatusUnauthorized)
				return
			}

			// 2. Logique hybride : On nettoie et on extrait
			token := authHeader

			// Si ça commence par "Bearer " (insensible à la casse)
			if len(authHeader) > 7 && strings.EqualFold(authHeader[:7], "bearer ") {
				token = authHeader[7:]
			}

			/*
				Utiliser ce code une fois que toutes les applications utilisent "Bearer " comme préfixe :
				// 2. Vérifier le format "Bearer <token>"
				parts := strings.SplitN(authHeader, " ", 2)
				if len(parts) != 2 || strings.ToLower(parts[0]) != "bearer" {
					http.Error(w, `{"error":"format token invalide - are you using bearer as prefix ?"}`, http.StatusUnauthorized)
					return
				}
				token := parts[1]
			*/
			// On nettoie les espaces restants au cas où
			token = strings.TrimSpace(token)

			// Sécurité : on vérifie que le token n'est pas devenu vide après le nettoyage
			if token == "" {
				SetCORSHeaders(w, r)
				http.Error(w, `{"error":"format token invalide"}`, http.StatusUnauthorized)
				return
			}

			// 3. Récupérer le user (inchangé)
			user, err := service.GetUserByToken(r.Context(), token)
			if err != nil || user == nil {
				SetCORSHeaders(w, r)
				http.Error(w, `{"error":"token invalide ou expiré"}`, http.StatusUnauthorized)
				return
			}

			// --- NOUVELLE LOGIQUE MFA ---
			// On vérifie si l'accès demande le MFA (ex: via un header ou le path)
			isBackoffice := r.Header.Get("X-App-Source") == "backoffice"

			// if isBackoffice && user.MFAType != nil && (user.MFAStatus == nil || *user.MFAStatus != models.MFAStatusVerified) {
			if isBackoffice && service.IsMFAVerificationRequired(r.Context(), user) {
				// On laisse passer UNIQUEMENT vers l'endpoint de vérification MFA
				if r.URL.Path != "/auth/verify" {
					// ✅ IMPORTANT : Ajouter les headers CORS AVANT d'envoyer la réponse
					// Sinon le navigateur bloque la réponse avec une erreur CORS
					// Passe le statut en pending et envoie le code par email (une session
					// déjà ouverte n'est pas passée par Login, qui est le seul autre
					// endroit où il part). Dédupliqué côté service : toutes les requêtes
					// parallèles d'un refresh arrivent ici.
					service.StartMFAChallenge(r.Context(), user)
					SetCORSHeaders(w, r)
					// On envoie directement le JSON (plutôt que SendErrorJSON) pour pouvoir y glisser
					// le recipient masqué : peu importe d'où vient la demande de MFA (login, ce
					// middleware, ou le fallback SMS), elle est toujours accompagnée du destinataire.
					// Champs "status"/"message"/"error" alignés sur ce que SendErrorJSON(ErrMFARequired)
					// produisait, pour ne pas casser la détection côté front (errorData.status === 'mfa_required').
					// Seul le canal email (mfa_type "email_sms") est géré pour l'instant.
					var recipient string
					if user.MFAType != nil && *user.MFAType == "email_sms" {
						recipient = helpers.MaskEmail(user.Email)
					}
					models.SendJSON(w, http.StatusUnauthorized, "auth", "login", map[string]string{
						"status":    "mfa_required",
						"message":   "MFA required, please try login",
						"error":     "MFA required, please try login",
						"recipient": recipient,
					})
					return
				}
			}

			// 4. Injecter le user (inchangé)
			ctx := context.WithValue(r.Context(), userContextKey, user)
			// Source de l'action (journal des réservations : caisse ou back-office).
			ctx = context.WithValue(ctx, models.ContextAppSource, r.Header.Get("X-App-Source"))
			// Le journal des requêtes (situé avant ce middleware) ne voit pas ce
			// contexte dérivé : il lit l'identité dans le pointeur qu'il a déposé.
			if identity, ok := ctx.Value(models.ContextRequestIdentity).(*models.RequestIdentity); ok && identity != nil {
				identity.UserID = user.UserID
				identity.MerchantID = user.MerchantID
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// GetUser récupère le user injecté par le middleware depuis le contexte
// Retourne nil si l'utilisateur n'est pas authentifié
func GetUser(r *http.Request) *auth.UserLoginRow {
	user, _ := r.Context().Value(userContextKey).(*auth.UserLoginRow)
	return user
}

// UserFromContext récupère le user du contexte avec gestion d'erreur
// Utilisé par les services qui reçoivent un context.Context
func UserFromContext(ctx context.Context) (*auth.UserLoginRow, error) {
	user, ok := ctx.Value(userContextKey).(*auth.UserLoginRow)
	if !ok || user == nil {
		return nil, ErrUnunauthenticated
	}
	return user, nil
}

// WithUser injecte un utilisateur authentifié dans le contexte.
// Utile pour les tests et les appels internes qui veulent réutiliser les services.
func WithUser(ctx context.Context, user *auth.UserLoginRow) context.Context {
	return context.WithValue(ctx, userContextKey, user)
}

// MustGetUser récupère le user et envoie une erreur HTTP si absent
// Simplifie la gestion d'erreurs dans les handlers
func MustGetUser(w http.ResponseWriter, r *http.Request) (*auth.UserLoginRow, bool) {
	user := GetUser(r)
	if user == nil {
		http.Error(w, `{"error":"utilisateur non authentifié"}`, http.StatusUnauthorized)
		return nil, false
	}
	return user, true
}
