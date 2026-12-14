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
