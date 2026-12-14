package reservation

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

// Le slug du montage /rsv/{slug} est connu des middlewares du sous-routeur :
// le seuil est bien par visiteur et par établissement.
func TestClientKeyResolvesSlugInSubrouter(t *testing.T) {
	var got string
	r := chi.NewRouter()
	r.Route("/rsv/{slug}", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				got, _ = ClientKey(req)
				next.ServeHTTP(w, req)
			})
		})
		r.Get("/open-hours", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	})

	req := httptest.NewRequest(http.MethodGet, "/rsv/le-bistrot/open-hours", nil)
	req.RemoteAddr = "10.0.0.1:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.7, 198.51.100.9")
	r.ServeHTTP(httptest.NewRecorder(), req)

	if got != "198.51.100.9|le-bistrot" {
		t.Fatalf("client key = %q, want visitor|slug", got)
	}
}
