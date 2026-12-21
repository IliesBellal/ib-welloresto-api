package appreleases

import (
	"encoding/json"
	"errors"
	"net/http"

	"welloresto-api/internal/helpers"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/models"

	"github.com/go-chi/chi/v5"
)

type Handler struct {
	svc *Service
	// requireCaptcha ferme l'ancien lien direct GET .../download : le
	// téléchargement ne passe alors plus que par POST .../download-link, après
	// contrôle du captcha (APP_DOWNLOAD_REQUIRE_CAPTCHA).
	requireCaptcha bool
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// RequireCaptcha active (ou non) la fermeture du lien direct GET
// .../download. À activer une fois la page Téléchargements de la vitrine
// passée sur POST .../download-link, sinon son bouton cesse de fonctionner.
func (h *Handler) RequireCaptcha(on bool) *Handler {
	h.requireCaptcha = on
	return h
}

// linkRequest est le corps de POST /v1/public/apps/{app}/download-link.
type linkRequest struct {
	TurnstileToken string `json:"turnstileToken"`
}

// DownloadLink handles POST /v1/public/apps/{app}/download-link — public. Le
// navigateur envoie le jeton Cloudflare Turnstile obtenu sur la page
// Téléchargements ; l'API le contrôle auprès de Cloudflare puis renvoie
// l'adresse de l'APK de la dernière version publique. Un robot qui appelle
// l'API directement n'a pas de jeton valable, donc pas d'adresse.
//
// Ordre voulu : nom d'application (sans base ni jeton consommé), puis
// captcha, puis base. Un jeton ne sert qu'une fois : un nom inconnu ne doit
// pas en brûler un. Sans secret Turnstile configuré, la réponse est 503, jamais
// une ouverture par défaut.
func (h *Handler) DownloadLink(w http.ResponseWriter, r *http.Request) {
	app := chi.URLParam(r, "app")
	if !h.svc.IsPublicApp(app) {
		models.SendErrorJSON(w, "appreleases", "download_link", models.ErrNotFound)
		return
	}
	if h.svc.verifier == nil {
		logger.FromContext(r.Context()).Error("appreleases: TURNSTILE_SECRET_KEY absent, téléchargement refusé")
		linkError(w, http.StatusServiceUnavailable, "captcha_unavailable", "Le téléchargement est momentanément indisponible. Contactez-nous.")
		return
	}
	var req linkRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil || req.TurnstileToken == "" {
		linkError(w, http.StatusBadRequest, "captcha_required", "La vérification anti-robot est requise.")
		return
	}
	ok, err := h.svc.verifier.Verify(r.Context(), req.TurnstileToken, helpers.ClientIP(r))
	if err != nil {
		logger.FromContext(r.Context()).Error("appreleases: contrôle Turnstile impossible: " + err.Error())
		linkError(w, http.StatusBadGateway, "captcha_check_failed", "La vérification anti-robot n'a pas pu avoir lieu. Réessayez.")
		return
	}
	if !ok {
		linkError(w, http.StatusForbidden, "captcha_invalid", "La vérification anti-robot a échoué. Rechargez la page et réessayez.")
		return
	}
	release, err := h.svc.Latest(r.Context(), app)
	if err != nil {
		models.SendErrorJSON(w, "appreleases", "download_link", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	models.SendJSON(w, http.StatusOK, "appreleases", "download_link", map[string]interface{}{
		"url":          release.DownloadURL,
		"version_code": release.VersionCode,
	})
}

// linkError répond en JSON avec un code stable (le script de la vitrine
// s'appuie dessus) et un message lisible.
func linkError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Cache-Control", "no-store")
	models.SendJSON(w, status, "appreleases", "download_link", map[string]interface{}{
		"status":  code,
		"message": message,
	})
}

// Download handles GET /v1/public/apps/{app}/download — public, seul endpoint
// du module : cible directe du bouton « Télécharger » de la page
// Téléchargements du site vitrine, il redirige vers l'APK de la dernière
// version publique. Le bouton fonctionne ainsi sans JavaScript et sans CORS,
// et le lien reste le même d'une version à l'autre (on peut le partager).
// Redirection temporaire et non mise en cache, pour qu'une nouvelle version
// soit servie dès sa publication. Lecture seule d'une ligne : pas de
// limitation de débit dédiée.
func (h *Handler) Download(w http.ResponseWriter, r *http.Request) {
	if h.requireCaptcha {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusGone)
		_, _ = w.Write([]byte("Ce lien de téléchargement n'est plus utilisable. Rendez-vous sur https://welloresto.fr/telechargements pour télécharger l'application."))
		return
	}
	release, err := h.svc.Latest(r.Context(), chi.URLParam(r, "app"))
	if err != nil {
		// Le visiteur arrive ici par un lien : une page lisible plutôt
		// que l'enveloppe JSON des erreurs de l'API.
		status := http.StatusInternalServerError
		message := "Le téléchargement est momentanément indisponible. Réessayez dans quelques minutes."
		if errors.Is(err, models.ErrNotFound) {
			status = http.StatusNotFound
			message = "Aucune version de cette application n'est disponible au téléchargement pour le moment."
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(message))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, release.DownloadURL, http.StatusFound)
}
