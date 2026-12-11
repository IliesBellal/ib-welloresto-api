package middleware

import (
	"net/http"

	"welloresto-api/internal/middleware/rbacobserve"
	"welloresto-api/internal/modules/auth"
	"welloresto-api/internal/permission"

	"github.com/go-chi/chi/v5"
)

// rbacObserver is nil unless EnableRBACObservation is called from
// SetupRoutes (gated by the RBAC_OBSERVE env var, default off). RequirePermission
// checks it on every call; a nil check is the entire cost of leaving
// observation disabled.
var rbacObserver *rbacobserve.Observer

// EnableRBACObservation wires an async RBAC decision observer into
// RequirePermission. Call once at startup; nil (the default, when
// RBAC_OBSERVE is unset or not "true") means RequirePermission observes
// nothing.
func EnableRBACObservation(o *rbacobserve.Observer) {
	rbacObserver = o
}

// observeDecision records a RequirePermission decision, best-effort and
// asynchronous (see rbacobserve.Observer.Observe) — never on the request's
// critical path. No-op when observation is disabled.
func observeDecision(r *http.Request, user *auth.UserLoginRow, key permission.Key, granted bool) {
	if rbacObserver == nil {
		return
	}
	rbacObserver.Observe(rbacobserve.Observation{
		MerchantID:    user.MerchantID,
		UserID:        user.UserID,
		PermissionKey: string(key),
		Route:         r.Method + " " + routePattern(r),
		Granted:       granted,
	})
}

// routePattern returns the chi route pattern ("/pos/status"), not the
// concrete request path, so observations aggregate across ids instead of
// fragmenting one row per resource instance. Falls back to the raw path if
// chi has not resolved a pattern (should not happen for a route that reached
// RequirePermission, kept only as a safety net).
func routePattern(r *http.Request) string {
	if rctx := chi.RouteContext(r.Context()); rctx != nil {
		if p := rctx.RoutePattern(); p != "" {
			return p
		}
	}
	return r.URL.Path
}

// RequirePermission vérifie qu'un user détient le droit demandé, via
// user.Has(key) (internal/modules/auth/permissions.go) — qui bascule
// automatiquement entre les colonnes booléennes historiques et les droits du
// rôle selon que users_rights.role_id est renseigné ou non pour cet
// utilisateur.
//
// RBAC lot 2 : la signature est passée de RequirePermission(...PermissionFunc)
// (logique AND sur plusieurs prédicats combinables via AnyOf/AllOf) à
// RequirePermission(key permission.Key) — une seule clé du catalogue. Aucune
// route réelle ne combinait plusieurs prédicats au moment de la bascule (voir
// le résumé de livraison du lot), donc rien ne s'est perdu.
//
// RBAC lot 11, phase 4 : RequireAdmin (une garde distincte, « détient tous
// les droits » plutôt qu'une permission.Key du catalogue) a été retirée — ses
// deux derniers consommateurs (POST /users/{id}/force-reset-password, DELETE
// /users/{id}/merchant-link) sont passés sous RequirePermission(permission.StaffManage),
// comme les autres routes de gestion d'équipe juste au-dessus dans routes.go.
// Voir docs/decisions.md.
func RequirePermission(key permission.Key) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// ✅ Laisser passer les requêtes OPTIONS (preflight CORS)
			if r.Method == http.MethodOptions {
				next.ServeHTTP(w, r)
				return
			}

			user := GetUser(r)
			if user == nil {
				SetCORSHeaders(w, r)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}

			granted := user.Has(key)
			observeDecision(r, user, key, granted)

			if !granted {
				renderError(w, r, "access_denied", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireAnyPermission laisse passer un user qui détient au moins l'un des
// droits. Pour une route partagée par deux pages du back-office (ex. : la
// demande d'avis Google, réglable depuis ScanNOrder et depuis Réservations).
// L'observation RBAC (si active) enregistre le premier droit accordé, sinon le
// premier demandé.
func RequireAnyPermission(keys ...permission.Key) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodOptions {
				next.ServeHTTP(w, r)
				return
			}

			user := GetUser(r)
			if user == nil {
				renderError(w, r, "unauthorized", http.StatusUnauthorized)
				return
			}

			for _, key := range keys {
				if user.Has(key) {
					observeDecision(r, user, key, true)
					next.ServeHTTP(w, r)
					return
				}
			}
			if len(keys) > 0 {
				observeDecision(r, user, keys[0], false)
			}
			renderError(w, r, "access_denied", http.StatusForbidden)
		})
	}
}

// Petit helper interne pour rester sec (DRY)
func renderError(w http.ResponseWriter, r *http.Request, code string, status int) {
	SetCORSHeaders(w, r)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write([]byte(`{"error":"` + code + `"}`))
}
