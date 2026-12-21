package appreleases

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeVerifier struct {
	ok     bool
	err    error
	tokens []string
	ips    []string
}

func (f *fakeVerifier) Verify(_ context.Context, token, ip string) (bool, error) {
	f.tokens = append(f.tokens, token)
	f.ips = append(f.ips, ip)
	return f.ok, f.err
}

func linkRouter(repo *fakeRepo, v CaptchaVerifier, requireCaptcha bool) http.Handler {
	svc := NewService(repo)
	if v != nil {
		svc.WithCaptcha(v)
	}
	h := NewHandler(svc).RequireCaptcha(requireCaptcha)
	r := chiRouter()
	r.Get("/v1/public/apps/{app}/download", h.Download)
	r.Post("/v1/public/apps/{app}/download-link", h.DownloadLink)
	return r
}

func post(router http.Handler, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("X-Forwarded-For", "203.0.113.7")
	router.ServeHTTP(rec, req)
	return rec
}

func statusOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct {
		Data struct {
			Status string `json:"status"`
			URL    string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("réponse non JSON : %v (%s)", err, rec.Body.String())
	}
	if out.Data.URL != "" {
		return "url:" + out.Data.URL
	}
	return out.Data.Status
}

func TestDownloadLink_ValidTokenReturnsUrl(t *testing.T) {
	v := &fakeVerifier{ok: true}
	rec := post(linkRouter(caisseRepo(), v, false), "/v1/public/apps/caisse/download-link", `{"turnstileToken":"tok"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, attendu 200 (%s)", rec.Code, rec.Body.String())
	}
	if got := statusOf(t, rec); got != "url:"+caisseURL {
		t.Errorf("réponse = %q", got)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("Cache-Control no-store attendu")
	}
	if len(v.tokens) != 1 || v.tokens[0] != "tok" || v.ips[0] != "203.0.113.7" {
		t.Errorf("jeton/IP transmis à Turnstile = %v / %v", v.tokens, v.ips)
	}
}

func TestDownloadLink_InvalidTokenIs403AndNoUrl(t *testing.T) {
	rec := post(linkRouter(caisseRepo(), &fakeVerifier{ok: false}, false), "/v1/public/apps/caisse/download-link", `{"turnstileToken":"mauvais"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, attendu 403", rec.Code)
	}
	if got := statusOf(t, rec); got != "captcha_invalid" {
		t.Errorf("code = %q", got)
	}
	if strings.Contains(rec.Body.String(), "storage.welloresto.fr") {
		t.Error("l'adresse de l'APK ne doit jamais fuiter sans captcha valide")
	}
}

func TestDownloadLink_MissingTokenIs400WithoutCallingCloudflare(t *testing.T) {
	for _, body := range []string{``, `{}`, `{"turnstileToken":""}`, `pas du json`} {
		v := &fakeVerifier{ok: true}
		rec := post(linkRouter(caisseRepo(), v, false), "/v1/public/apps/caisse/download-link", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("corps %q : status = %d, attendu 400", body, rec.Code)
		}
		if len(v.tokens) != 0 {
			t.Errorf("corps %q : Cloudflare ne doit pas être appelé", body)
		}
	}
}

func TestDownloadLink_NotConfiguredFailsClosed(t *testing.T) {
	rec := post(linkRouter(caisseRepo(), nil, false), "/v1/public/apps/caisse/download-link", `{"turnstileToken":"tok"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, attendu 503", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "storage.welloresto.fr") {
		t.Error("jamais d'ouverture par défaut sans secret Turnstile")
	}
}

func TestDownloadLink_CloudflareDownIs502(t *testing.T) {
	rec := post(linkRouter(caisseRepo(), &fakeVerifier{err: errors.New("timeout")}, false), "/v1/public/apps/caisse/download-link", `{"turnstileToken":"tok"}`)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, attendu 502", rec.Code)
	}
}

func TestDownloadLink_UnknownAppIs404AndKeepsTheToken(t *testing.T) {
	v := &fakeVerifier{ok: true}
	rec := post(linkRouter(caisseRepo(), v, false), "/v1/public/apps/WR_DELIVERY/download-link", `{"turnstileToken":"tok"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, attendu 404", rec.Code)
	}
	if len(v.tokens) != 0 {
		t.Error("un nom inconnu ne doit pas consommer le jeton (usage unique)")
	}
}

func TestDownloadLink_NoPublishedVersionIs404(t *testing.T) {
	rec := post(linkRouter(caisseRepo(), &fakeVerifier{ok: true}, false), "/v1/public/apps/cds/download-link", `{"turnstileToken":"tok"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, attendu 404", rec.Code)
	}
}

func TestDirectLink_ClosedWhenCaptchaRequired(t *testing.T) {
	rec := do(t, linkRouter(caisseRepo(), &fakeVerifier{ok: true}, true), "/v1/public/apps/caisse/download")
	if rec.Code != http.StatusGone {
		t.Fatalf("status = %d, attendu 410", rec.Code)
	}
	if rec.Header().Get("Location") != "" || strings.Contains(rec.Body.String(), "storage.welloresto.fr/apps") {
		t.Error("le lien direct ne doit plus révéler l'APK")
	}
}

func TestDirectLink_StillOpenUntilFlagIsOn(t *testing.T) {
	rec := do(t, linkRouter(caisseRepo(), &fakeVerifier{ok: true}, false), "/v1/public/apps/caisse/download")
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, attendu 302 tant que le drapeau est éteint (déploiement en deux temps)", rec.Code)
	}
}

func TestTurnstileVerifier_NilWithoutSecret(t *testing.T) {
	if NewTurnstileVerifier("  ") != nil {
		t.Error("sans secret, le vérificateur doit être nil")
	}
}

func TestTurnstileVerifier_CallsSiteverify(t *testing.T) {
	var gotSecret, gotResponse, gotIP string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotSecret, gotResponse, gotIP = r.PostForm.Get("secret"), r.PostForm.Get("response"), r.PostForm.Get("remoteip")
		_, _ = w.Write([]byte(`{"success": true}`))
	}))
	defer srv.Close()
	v := NewTurnstileVerifier("s3cret")
	v.url = srv.URL
	ok, err := v.Verify(context.Background(), "tok", "203.0.113.7")
	if err != nil || !ok {
		t.Fatalf("Verify = %v, %v", ok, err)
	}
	if gotSecret != "s3cret" || gotResponse != "tok" || gotIP != "203.0.113.7" {
		t.Errorf("formulaire reçu : %q %q %q", gotSecret, gotResponse, gotIP)
	}
}

func TestTurnstileVerifier_RefusedAndErrors(t *testing.T) {
	refuse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success": false, "error-codes": ["invalid-input-response"]}`))
	}))
	defer refuse.Close()
	v := NewTurnstileVerifier("s")
	v.url = refuse.URL
	if ok, err := v.Verify(context.Background(), "tok", ""); ok || err != nil {
		t.Errorf("jeton refusé : Verify = %v, %v ; attendu false, nil", ok, err)
	}
	if ok, err := v.Verify(context.Background(), "  ", ""); ok || err != nil {
		t.Errorf("jeton vide : Verify = %v, %v ; attendu false, nil", ok, err)
	}

	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer down.Close()
	v.url = down.URL
	v.client.Timeout = time.Second
	if ok, err := v.Verify(context.Background(), "tok", ""); ok || err == nil {
		t.Errorf("Cloudflare en panne : Verify = %v, %v ; attendu false, erreur", ok, err)
	}
}
