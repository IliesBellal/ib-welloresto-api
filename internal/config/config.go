package config

import (
	"log"
	"os"
	"strings"

	"welloresto-api/internal/ai"
	"welloresto-api/internal/database/dbx"
)

type AppConfig struct {
	App         App
	Database    DatabaseConfig
	Google      GoogleConfig
	UberEats    UberEatsConfig
	Deliveroo   DeliverooConfig
	ScanNOrder  ScanNOrderConfig
	Stripe      StripeConfig
	Brevo       BrevoConfig
	R2          R2Config
	AI          ai.AIConfig
	ImportAI    ImportAIConfig
	Attestation AttestationConfig
	Accounting  AccountingConfig
	Kiosk       KioskConfig
	CDS         CDSConfig
	Planning    PlanningConfig
	Reservation ReservationConfig
	Auth        AuthConfig
}

type App struct {
	Port             string
	PINPepper        string
	FiscalSigningKey string
	// SignupContextSigningKey signs POST /v1/public/signup-context's
	// context_token (LOT A Semaine 3, Chantier 11 — a stateless, signed JWT
	// per docs/WelloResto-Parcours-Client-v2.docx §4.4, not a DB-backed
	// opaque id). Was deliberately left non-fatal at LOT A Semaine 3
	// (nothing depended on it yet; signup.NewService fell back to a random
	// in-process key when unset). LOT B B1 makes it fatal like
	// FiscalSigningKey/PINPepper: subscription/signup flows now depend on
	// tokens surviving a restart and verifying across instances, so a
	// silently-random key is no longer an acceptable default. Before
	// deploying this change, confirm the env var is actually set in every
	// target environment (staging and production) — otherwise this turns a
	// missing var into a startup crash instead of a degraded fallback.
	SignupContextSigningKey string
	// DemoRequestNotificationEmail reçoit la notification Brevo envoyée à
	// chaque soumission de POST /v1/public/demo-request (formulaire "demande
	// de démo" du site vitrine, DemoForm.astro) — remplace Web3Forms, écarté
	// sur avis juridique du fondateur (stockage hors UE, voir
	// wello-resto-vitrine/docs/decisions-log.md). Fatal si absent : ce
	// endpoint est l'unique chemin de génération de leads du site vitrine, un
	// destinataire vide enverrait silencieusement les demandes de démo dans
	// le vide.
	DemoRequestNotificationEmail string
	// OpsAlertEmail reçoit l'alerte e-mail de l'équipe WelloResto (une adresse,
	// ou plusieurs séparées par des virgules) quand une erreur est enregistrée
	// dans diagnostic_events (docs/robustesse-alertes.md, A3). Facultative :
	// vide, la tâche RunOpsAlerts ne fait rien (avertissement au démarrage).
	OpsAlertEmail string
	// TurnstileSecretKey est la clé secrète Cloudflare Turnstile qui contrôle,
	// côté serveur, le captcha de la page Téléchargements du site vitrine
	// (POST /v1/public/apps/{app}/download-link). Absente, ce point d'entrée
	// répond 503 : jamais d'ouverture par défaut.
	TurnstileSecretKey string
	// AppDownloadRequireCaptcha (APP_DOWNLOAD_REQUIRE_CAPTCHA=true) ferme
	// l'ancien lien direct GET /v1/public/apps/{app}/download (410). À activer
	// une fois la vitrine déployée avec le captcha. docs/telechargements-apps.md.
	AppDownloadRequireCaptcha bool
}

// OpsAlertRecipients renvoie les adresses de OPS_ALERT_EMAIL, sans espaces ni
// entrées vides.
func (a App) OpsAlertRecipients() []string {
	var out []string
	for _, addr := range strings.Split(a.OpsAlertEmail, ",") {
		if addr = strings.TrimSpace(addr); addr != "" {
			out = append(out, addr)
		}
	}
	return out
}

func Load() *AppConfig {
	cfg := &AppConfig{
		App: App{
			Port:                         getEnv("PORT", "8081"),
			PINPepper:                    os.Getenv("PIN_PEPPER"),
			FiscalSigningKey:             os.Getenv("FISCAL_SIGNING_KEY"),
			SignupContextSigningKey:      os.Getenv("SIGNUP_CONTEXT_SIGNING_KEY"),
			DemoRequestNotificationEmail: os.Getenv("DEMO_REQUEST_NOTIFICATION_EMAIL"),
			OpsAlertEmail:                os.Getenv("OPS_ALERT_EMAIL"),
			TurnstileSecretKey:           os.Getenv("TURNSTILE_SECRET_KEY"),
			AppDownloadRequireCaptcha:    strings.EqualFold(strings.TrimSpace(os.Getenv("APP_DOWNLOAD_REQUIRE_CAPTCHA")), "true"),
		},
		Database:    loadDatabase(),
		Google:      loadGoogle(),
		UberEats:    loadUberEats(),
		Deliveroo:   loadDeliveroo(),
		ScanNOrder:  loadScanNOrderConfig(),
		Stripe:      loadStripeConfig(),
		Brevo:       loadBrevoConfig(),
		R2:          loadR2Config(),
		AI:          loadAIConfig(),
		ImportAI:    loadImportAIConfig(),
		Attestation: loadAttestationConfig(),
		Accounting:  loadAccountingConfig(),
		Kiosk:       loadKioskConfig(),
		CDS:         loadCDSConfig(),
		Planning:    loadPlanningConfig(),
		Reservation: loadReservationConfig(),
		Auth:        loadAuthConfig(),
	}
	cfg.ScanNOrder.ReservationBaseURL = cfg.Reservation.PublicBaseURL

	cfg.validate()
	return cfg
}

func (c *AppConfig) validate() {
	switch dbx.ActiveDialect() {
	case dbx.Postgres:
		if c.Database.PostgresURL == "" {
			log.Fatal("POSTGRES_URL is not set (DB_DIALECT=postgres)")
		}
	default:
		if c.Database.MySQLURL == "" {
			log.Fatal("MYSQL_URL is not set")
		}
	}
	if c.Google.APIKey == "" {
		log.Fatal("GOOGLE_API_KEY is not set")
	}
	if c.R2.PrivateBucket == "" {
		log.Fatal("R2_PRIVATE_BUCKET is not set")
	}
	if c.App.PINPepper == "" {
		log.Fatal("PIN_PEPPER is not set")
	}
	if c.App.FiscalSigningKey == "" {
		log.Fatal("FISCAL_SIGNING_KEY is not set")
	}
	if c.App.SignupContextSigningKey == "" {
		log.Fatal("SIGNUP_CONTEXT_SIGNING_KEY is not set")
	}
	if c.App.DemoRequestNotificationEmail == "" {
		log.Fatal("DEMO_REQUEST_NOTIFICATION_EMAIL is not set")
	}
	if c.Google.ClientID == "" {
		log.Fatal("GOOGLE_CLIENT_ID is not set")
	}
	if err := c.AI.Validate(); err != nil {
		log.Fatal(err.Error())
	}
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return fallback
}

/*
type Config struct {
	Port     string
	MySQLURL string
}

func Load() Config {
	return Config{
		Port:     getEnv("PORT", "8080"),
		MySQLURL: os.Getenv("MYSQL_URL"),
	}
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return fallback
}
*/
