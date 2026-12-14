package middleware

import (
	"net/http"
	"strings"

	"github.com/rs/cors"
)

// SetCORSHeaders ajoute manuellement les headers CORS à une réponse
// Utilisé quand on doit envoyer une réponse d'erreur avant que le middleware CORS puisse s'exécuter
func SetCORSHeaders(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")

	// Liste des origines autorisées (doit correspondre à CORSMiddleware)
	allowedOrigins := map[string]bool{
		"https://mywelloresto.welloresto.fr": true,

		"https://my-wello-resto-prod.onrender.com":    true,
		"https://my-wello-resto-staging.onrender.com": true,
		"https://my.welloresto.fr":                    true,

		"https://wello-resto-scannorder-staging.onrender.com": true,
		"https://wello-resto-scannorder-prod.onrender.com":    true,
		"https://wello-resto-scannorder.onrender.com":         true,
		"https://scannorder.welloresto.fr":                    true,

		"https://welloresto.fr":     true,
		"https://www.welloresto.fr": true,

		"https://rsv-staging.onrender.com": true,
		"https://rsv.onrender.com":         true,
		"https://rsv.welloresto.fr":        true,

		"https://wello-resto.postman.co": true,

		"http://localhost:8080": true,
		"http://localhost:8081": true,
	}

	// Vérifier si l'origine est autorisée
	if allowedOrigins[origin] {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Accept, Authorization, Content-Type, X-CSRF-BasicAuth, X-App-Source, Idempotency-Key")
		w.Header().Set("Access-Control-Expose-Headers", "Link, X-Registers-Exported, X-Registers-Ignored")
	}
}

func CORSMiddleware() *cors.Cors {
	return cors.New(cors.Options{
		AllowedOrigins: []string{
			// Prod
			"https://mywelloresto.welloresto.fr",
			"https://wello-back-office.onrender.com",
			"https://my-wello-resto-prod.onrender.com",
			"https://my-wello-resto-staging.onrender.com",

			// RSV
			"https://rsv-staging.onrender.com",
			"https://rsv-prod.onrender.com",
			"https://rsv.onrender.com",
			"https://rsv.welloresto.fr",

			// Postman
			"https://wello-resto.postman.co",

			// Dev
			"http://localhost:8080",
			"http://localhost:8081",

			// ScanNOrder
			"https://scannorder.welloresto.fr",
			"https://wello-resto-scannorder-staging.onrender.com",
			"https://wello-resto-scannorder-prod.onrender.com",
			"https://wello-resto-scannorder.onrender.com",
			"https://my.welloresto.fr",

			// Vitrine (LOT A — tunnel de création de compte)
			"https://welloresto.fr",
			"https://www.welloresto.fr",
		},

		AllowedMethods: []string{
			"GET",
			"POST",
			"PUT",
			"PATCH",
			"DELETE",
			"OPTIONS",
		},

		AllowedHeaders: []string{
			"Accept",
			"Authorization",
			"Content-Type",
			"X-CSRF-BasicAuth",
			"X-App-Source",
			"Idempotency-Key",
		},

		ExposedHeaders: []string{
			"Link",
			// Export PDF des registres : nombre de PDF du ZIP et de registres écartés.
			"X-Registers-Exported",
			"X-Registers-Ignored",
		},

		AllowCredentials: true,
		MaxAge:           300, // cache preflight 5 min
	})
}

// publicWidgetCORS : les deux routes appelées depuis le site du restaurant
// par le widget de réservation (docs/reservation-widget.md §3.4) acceptent
// toute origine, sans cookie ni authentification.
func publicWidgetCORS() *cors.Cors {
	return cors.New(cors.Options{
		AllowedOrigins:   []string{"*"},
		AllowedMethods:   []string{"GET", "POST", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Content-Type"},
		AllowCredentials: false,
		MaxAge:           600,
	})
}

// IsPublicWidgetPath : GET /rsv/{slug}/widget-config et POST /rsv/events.
func IsPublicWidgetPath(path string) bool {
	if path == "/rsv/events" {
		return true
	}
	rest, ok := strings.CutPrefix(path, "/rsv/")
	if !ok {
		return false
	}
	slug, ok := strings.CutSuffix(rest, "/widget-config")
	return ok && slug != "" && !strings.Contains(slug, "/")
}

// CORSHandler : CORS de toute l'API — liste blanche de CORSMiddleware, sauf
// les deux routes du widget (IsPublicWidgetPath), ouvertes à toute origine.
func CORSHandler(next http.Handler) http.Handler {
	restricted := CORSMiddleware().Handler(next)
	public := publicWidgetCORS().Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if IsPublicWidgetPath(r.URL.Path) {
			public.ServeHTTP(w, r)
			return
		}
		restricted.ServeHTTP(w, r)
	})
}
