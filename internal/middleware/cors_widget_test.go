package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIsPublicWidgetPath(t *testing.T) {
	public := []string{"/rsv/events", "/rsv/le-bistrot/widget-config"}
	for _, p := range public {
		if !IsPublicWidgetPath(p) {
			t.Errorf("%s should be public", p)
		}
	}
	private := []string{
		"/rsv/le-bistrot/open-hours", "/rsv/le-bistrot/booking/create", "/rsv//widget-config",
		"/rsv/a/b/widget-config", "/bookings/widget", "/rsv/events/x", "/scannorder/events",
	}
	for _, p := range private {
		if IsPublicWidgetPath(p) {
			t.Errorf("%s should keep the allow-list", p)
		}
	}
}

func TestCORSHandler(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	h := CORSHandler(ok)

	do := func(method, path, origin string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Origin", origin)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Site d'un restaurant : toute origine sur les deux routes, sans cookie.
	rec := do(http.MethodGet, "/rsv/le-bistrot/widget-config", "https://www.le-bistrot.fr", nil)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("widget-config ACAO = %q, want *", got)
	}
	if rec.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatal("widget routes must not allow credentials")
	}
	pre := do(http.MethodOptions, "/rsv/events", "https://www.le-bistrot.fr", map[string]string{
		"Access-Control-Request-Method":  "POST",
		"Access-Control-Request-Headers": "content-type", // minuscules, comme les navigateurs
	})
	if pre.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("events preflight ACAO = %q", pre.Header().Get("Access-Control-Allow-Origin"))
	}

	// Les autres routes gardent la liste blanche.
	rec = do(http.MethodGet, "/rsv/le-bistrot/open-hours", "https://www.le-bistrot.fr", nil)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("open-hours must not be open to any origin, got %q", got)
	}
	rec = do(http.MethodGet, "/rsv/le-bistrot/open-hours", "https://rsv.welloresto.fr", nil)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://rsv.welloresto.fr" {
		t.Fatalf("booking site must stay allowed, got %q", got)
	}
	if rec.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatal("allow-listed origins keep credentials")
	}
}

// Le widget doit lire la réponse même quand l'API refuse ou échoue : sans
// en-tête CORS sur une 429 ou une 500, le navigateur masque le statut au
// script, qui ne peut alors plus se replier proprement (lot F, §3.4).
func TestCORSHandler_PublicRoutesKeepHeadersOnErrors(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusNotFound, http.StatusBadRequest} {
		failing := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) })
		h := CORSHandler(failing)
		for _, tc := range []struct{ method, path string }{
			{http.MethodGet, "/rsv/le-bistrot/widget-config"},
			{http.MethodPost, "/rsv/events"},
		} {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set("Origin", "https://www.le-bistrot.fr")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != status {
				t.Fatalf("%s %s: status %d, want %d", tc.method, tc.path, rec.Code, status)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
				t.Errorf("%s %s with status %d: ACAO = %q, want *", tc.method, tc.path, status, got)
			}
		}
	}
}

// Préflight du GET de configuration, en-têtes demandés par le navigateur, et
// refus des en-têtes sensibles : les routes ouvertes n'acceptent ni cookie ni
// jeton.
func TestCORSHandler_PublicPreflightScope(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	h := CORSHandler(ok)
	preflight := func(path, method, headers string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodOptions, path, nil)
		req.Header.Set("Origin", "https://www.le-bistrot.fr")
		req.Header.Set("Access-Control-Request-Method", method)
		if headers != "" {
			req.Header.Set("Access-Control-Request-Headers", headers)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := preflight("/rsv/le-bistrot/widget-config", "GET", "accept"); rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("widget-config preflight ACAO = %q", rec.Header().Get("Access-Control-Allow-Origin"))
	}
	// Un jeton d'authentification n'est jamais accepté depuis un site tiers.
	rec := preflight("/rsv/events", "POST", "authorization")
	if got := rec.Header().Get("Access-Control-Allow-Headers"); got != "" {
		t.Errorf("authorization must not be allowed on the open routes, got %q", got)
	}
	// DELETE n'existe pas sur les routes ouvertes.
	if rec := preflight("/rsv/events", "DELETE", ""); rec.Header().Get("Access-Control-Allow-Methods") != "" {
		t.Errorf("DELETE must not be allowed on /rsv/events, got %q", rec.Header().Get("Access-Control-Allow-Methods"))
	}
	// Création de réservation : jamais ouverte à un site tiers (le formulaire
	// vit dans l'iframe du site de réservation, dont l'origine est autorisée).
	if rec := preflight("/rsv/le-bistrot/booking/create", "POST", "content-type"); rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("booking/create must stay allow-listed, got %q", rec.Header().Get("Access-Control-Allow-Origin"))
	}
	// Le site de réservation (production et recette) reste autorisé avec cookies.
	for _, origin := range []string{"https://rsv.welloresto.fr", "https://rsv-staging.onrender.com"} {
		req := httptest.NewRequest(http.MethodOptions, "/rsv/le-bistrot/booking/create", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "POST")
		req.Header.Set("Access-Control-Request-Headers", "content-type")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Header().Get("Access-Control-Allow-Origin") != origin {
			t.Errorf("booking site %s must stay allowed, got %q", origin, rec.Header().Get("Access-Control-Allow-Origin"))
		}
	}
}
