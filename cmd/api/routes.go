package main

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"strings"
	"time"
	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/fiscalarchive"
	"welloresto-api/internal/infrastructure/brevo_mailer"
	"welloresto-api/internal/infrastructure/brevo_sms"
	"welloresto-api/internal/infrastructure/r2"
	stripeInternalClient "welloresto-api/internal/infrastructure/stripe"
	"welloresto-api/internal/infrastructure/websocket"

	"welloresto-api/internal/middleware/rbacobserve"
	"welloresto-api/internal/diagnostics"
	requestlogger "welloresto-api/internal/middleware/request_logger"
	adminModule "welloresto-api/internal/modules/admin"
	cdsModule "welloresto-api/internal/modules/cds"
	googleauthModule "welloresto-api/internal/modules/googleauth"
	"welloresto-api/internal/modules/googlemaps"
	kioskModule "welloresto-api/internal/modules/kiosk"
	"welloresto-api/internal/modules/receipt"
	"welloresto-api/internal/modules/reservation"
	"welloresto-api/internal/modules/scannorder"
	scannorderSEOModule "welloresto-api/internal/modules/scannorderseo"
	tableorderingModule "welloresto-api/internal/modules/tableordering"
	imageBankModule "welloresto-api/internal/modules/imagebank"
	"welloresto-api/internal/imagepick"
	reviewRequestsModule "welloresto-api/internal/modules/reviewrequests"
	loyaltyMessagesModule "welloresto-api/internal/modules/loyaltymessages"
	"welloresto-api/internal/infrastructure/indexnow"
	tasksPkg "welloresto-api/internal/tasks"
	"welloresto-api/internal/version"
	"welloresto-api/internal/webhook/deliveroo_menu"
	"welloresto-api/internal/webhook/deliveroo_orders"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/httprate"
	"go.uber.org/zap"

	"welloresto-api/internal/config"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/permission"

	// ---- MODULES ----
	allergensModule "welloresto-api/internal/modules/allergens"
	analyticsModule "welloresto-api/internal/modules/analytics"
	attestationsModule "welloresto-api/internal/modules/attestations"
	authModule "welloresto-api/internal/modules/auth"
	availabilitiesModule "welloresto-api/internal/modules/availabilities"
	billingModule "welloresto-api/internal/modules/billing"
	bookingcommModule "welloresto-api/internal/modules/bookingcomm"
	bookingEventsModule "welloresto-api/internal/modules/bookingevents"
	bookingGuaranteeModule "welloresto-api/internal/modules/bookingguarantee"
	bookingsModule "welloresto-api/internal/modules/bookings"
	bookingWidgetModule "welloresto-api/internal/modules/bookingwidget"
	cashregisterModule "welloresto-api/internal/modules/cash_registers"
	companiesModule "welloresto-api/internal/modules/companies"
	customerAccountsModule "welloresto-api/internal/modules/customer_accounts"
	customersModule "welloresto-api/internal/modules/customers"
	customersImporterModule "welloresto-api/internal/modules/customers/importer"
	deliverooModule "welloresto-api/internal/modules/deliveroo"
	deliverysessionsModule "welloresto-api/internal/modules/delivery_sessions"
	demorequestModule "welloresto-api/internal/modules/demorequest"
	appreleasesModule "welloresto-api/internal/modules/appreleases"
	discountsModule "welloresto-api/internal/modules/discounts"
	dunningModule "welloresto-api/internal/modules/dunning"
	haccpModule "welloresto-api/internal/modules/haccp"
	franchisesModule "welloresto-api/internal/modules/franchises"
	integrationsModule "welloresto-api/internal/modules/integrations"
	locModule "welloresto-api/internal/modules/locations"
	menuModule "welloresto-api/internal/modules/menu"
	importerModule "welloresto-api/internal/modules/menu/importer"
	merchantsmsModule "welloresto-api/internal/modules/merchantsms"
	merchantbrandModule "welloresto-api/internal/modules/merchantbrand"
	notificationModule "welloresto-api/internal/modules/notification"
	onboardingModule "welloresto-api/internal/modules/onboarding"
	ordersLCModule "welloresto-api/internal/modules/order_life_cycle"
	ordersModule "welloresto-api/internal/modules/orders"
	outboundModule "welloresto-api/internal/modules/outbound"
	accountingSyncModule "welloresto-api/internal/modules/accountingsync"
	pennylaneProvider "welloresto-api/internal/modules/accountingsync/providers/pennylane"
	payoutsModule "welloresto-api/internal/modules/payouts"
	smsBillingModule "welloresto-api/internal/modules/smsbilling"
	subscriptionInvoicesModule "welloresto-api/internal/modules/subscriptioninvoices"
	planningModule "welloresto-api/internal/modules/planning"
	planningcommModule "welloresto-api/internal/modules/planningcomm"
	posModule "welloresto-api/internal/modules/pos"
	posAccountingModule "welloresto-api/internal/modules/pos/accounting"
	posReportsModule "welloresto-api/internal/modules/pos/reports"
	presetsModule "welloresto-api/internal/modules/presets"
	pricingModule "welloresto-api/internal/modules/pricing"
	printersModule "welloresto-api/internal/modules/printers"
	productionprofilesModule "welloresto-api/internal/modules/productionprofiles"
	rolesModule "welloresto-api/internal/modules/roles"
	signupModule "welloresto-api/internal/modules/signup"
	statsModule "welloresto-api/internal/modules/stats"
	stocksModule "welloresto-api/internal/modules/stocks"
	subscriptionsModule "welloresto-api/internal/modules/subscriptions"
	tagsModule "welloresto-api/internal/modules/tags"
	assistantModule "welloresto-api/internal/modules/assistant"
	uberModule "welloresto-api/internal/modules/ubereats"
	servicesModule "welloresto-api/internal/modules/user_services"
	usersModule "welloresto-api/internal/modules/users"

	redisclient "welloresto-api/internal/infrastructure/redis"
	auditModule "welloresto-api/internal/modules/audit"
	translationModule "welloresto-api/internal/modules/translation"
	upsellModule "welloresto-api/internal/modules/upsell"

	// ---- AI LAYER ----
	"welloresto-api/internal/ai"
	aicache "welloresto-api/internal/ai/cache"
	"welloresto-api/internal/ai/providers"

	// ---- WEBHOOKS ----
	brevoEventsModule "welloresto-api/internal/webhook/brevo_events"
	brevoSMSReplyModule "welloresto-api/internal/webhook/brevo_sms_reply"
	webhookstripe "welloresto-api/internal/webhook/stripe"
	webhookuberheandler "welloresto-api/internal/webhook/ubereats/handler"
	webhookuberservice "welloresto-api/internal/webhook/ubereats/service"
)

func SetupRoutes(log *zap.Logger, selectedDB *sql.DB, analyticsDB *sql.DB, cfg *config.AppConfig) *chi.Mux {

	r := chi.NewRouter()

	// =============================
	//  GLOBAL MIDDLEWARES
	// =============================
	// Liste blanche, sauf les deux routes du widget de réservation ouvertes à
	// toute origine (docs/reservation-widget.md §3.4).
	r.Use(middleware.CORSHandler)
	// Avant les deux journaux, qui lisent tout le corps : voir MaxBodyForPrefix.
	r.Use(middleware.MaxBodyForPrefix("/scannorder/", scannorder.ScanNOrderMaxBodyBytes))
	// Routes publiques de la réservation (site, widget) : corps de quelques
	// centaines d'octets.
	r.Use(middleware.MaxBodyForPrefix("/rsv/", 64<<10))
	r.Use(middleware.LoggingMiddleware(log, selectedDB))
	// Réactivé : les timeouts d'origine venaient du pool MySQL à 1 connexion partagée
	// (voir internal/database/mysql.go) saturé par les flush périodiques de ce logger ;
	// le pool Postgres (internal/database/postgres.go) en autorise 15. Le logger a aussi
	// été corrigé pour passer par dbx.Rebind (placeholders ? -> $N, requis par Postgres).
	reqLogger := requestlogger.NewLogger(selectedDB, log, 1000)
	r.Use(requestlogger.RequestLoggerMiddleware(reqLogger))
	// Appels sortants (Uber Eats, Deliveroo, Brevo, Stripe...) dans la même table :
	// docs/OUTBOUND_API_LOGS.md. OUTBOUND_REQUEST_LOG=false les coupe sans redéploiement.
	if os.Getenv("OUTBOUND_REQUEST_LOG") != "false" {
		requestlogger.SetDefault(reqLogger)
	}

	// Journal de diagnostic (docs/DIAGNOSTIC_EVENTS.md) : écriture asynchrone, jamais bloquante.
	diagnostics.Init(selectedDB, log)

	// RBAC lot 2, phase d'observation : off par défaut, activable sans
	// redéploiement de code (juste la variable d'env + un restart) via
	// RBAC_OBSERVE=true. Voir internal/middleware/rbacobserve.
	if os.Getenv("RBAC_OBSERVE") == "true" {
		middleware.EnableRBACObservation(rbacobserve.NewObserver(dbx.Wrap(selectedDB), log, 1000))
	}

	// ============================
	// REDIS
	// ============================
	redisClient, err := redisclient.New()
	if err != nil {
		log.Error("Erreur lors de l'initialisation du client Redis", zap.Error(err))
	} else {
		log.Info("Redis connecté avec succès")
	}

	// ============================
	// AI LAYER
	// ============================
	aiCache := aicache.New(redisClient)

	aiRegistry, err := buildAIRegistry(cfg.AI)
	if err != nil {
		log.Error("Erreur lors de l'initialisation du registre AI", zap.Error(err))
	} else {
		log.Info("AI registry initialisé avec succès")
	}

	// ---- R2 (Cloudflare Storage) ----
	r2Client, err := r2.NewClient(r2.UploadConfig{
		AccessKeyID:     cfg.R2.AccessKeyID,
		SecretAccessKey: cfg.R2.SecretAccessKey,
		Endpoint:        cfg.R2.Endpoint,
		Bucket:          cfg.R2.Bucket,
		PublicBaseURL:   cfg.R2.PublicBaseURL,
	})
	if err != nil {
		log.Error("Erreur lors de l'initialisation du client R2", zap.Error(err))
	} else {
		log.Info("R2 client connecté avec succès")
	}
	r2PrivateClient, err := r2.NewClient(r2.UploadConfig{
		AccessKeyID:     cfg.R2.AccessKeyID,
		SecretAccessKey: cfg.R2.SecretAccessKey,
		Endpoint:        cfg.R2.Endpoint,
		Bucket:          cfg.R2.PrivateBucket,
		PublicBaseURL:   cfg.R2.PublicBaseURL,
	})
	if err != nil {
		log.Error("Erreur lors de l'initialisation du client R2 privé", zap.Error(err))
	} else {
		log.Info("R2 private client connecté avec succès")
	}

	// =============================
	//  MODULE INITIALIZATION
	// =============================

	// ---- Audit Logger ----
	auditRepo := auditModule.NewAuditRepository(selectedDB)
	auditService := auditModule.NewAuditService(auditRepo)

	// ---- MAILER & SMS (BREVO) ----
	// Initialize Brevo Email Service
	mailService := brevo_mailer.NewBrevoMailer(brevo_mailer.Config{
		APIKey: cfg.Brevo.APIKey,
	})

	// Initialize Brevo SMS Service
	smsService := brevo_sms.NewBrevoSMS(brevo_sms.Config{
		APIKey: cfg.Brevo.APIKey,
	})

	// 2. Initialisation des couches (Injection de dépendances)
	repo := googlemaps.NewGoogleMapsRepository(selectedDB)
	googleClient := googlemaps.NewGoogleMapsClient(cfg.Google)
	svc := googlemaps.NewRouteService(repo, googleClient)
	routeHandler := googlemaps.NewRouteHandler(svc)

	// ---- WebSocket Hub ----
	wsHub := websocket.NewHub()

	// ---- Notification ---
	fcmClient := notificationModule.NewFCMClient()
	saPath := "/etc/secrets/wello-resto-150721-6d1253e00d6d.json"
	fcmTokenManager := notificationModule.NewGoogleFCMTokenManager(saPath)
	notificationRepo := notificationModule.NewNotificationRepository(selectedDB)
	notificationService := notificationModule.NewNotificationService(notificationRepo, fcmClient, fcmTokenManager, wsHub)

	// ---- Auth ----
	authRepo := authModule.NewAuthRepository(selectedDB)
	authService := authModule.NewAuthService(authRepo, redisClient, mailService, smsService, cfg.App.PINPepper, cfg.Auth.PasswordResetBaseURL)
	authMiddleware := middleware.Auth(authService)
	// LOT B B2b-2 : lecture seule pour un marchand suspended — voir
	// internal/middleware/require_not_suspended.go pour la liste d'exemptions
	// et le raisonnement. Appliqué juste après authMiddleware partout où
	// celui-ci l'est (mécaniquement, voir docs/decisions.md).
	notSuspendedMiddleware := middleware.RequireNotSuspended(selectedDB)

	// ---- POS ----
	posRepo := posModule.NewPOSRepository(selectedDB)
	posService := posModule.NewPOSService(posRepo, notificationService)

	// ---- POS Reports ----
	posReportsRepo := posReportsModule.NewReportsRepository(selectedDB)
	posReportsService := posReportsModule.NewReportsService(posReportsRepo)
	posReportsHandler := posReportsModule.NewReportsHandler(posReportsService, r2Client)

	// ---- Cash Register (repo remonté ici : requis par POS Accounting pour
	// l'export PDF d'un registre unique) ----
	cashRegisterRepo := cashregisterModule.NewCashRegisterRepository(selectedDB)

	// ---- POS Accounting ----
	posAccountingRepo := posAccountingModule.NewAccountingRepository(selectedDB)
	posAccountingService := posAccountingModule.NewAccountingService(posAccountingRepo, cashRegisterRepo)
	// Bucket R2 PRIVÉ : exports comptables archivés, lus par lien signé (migration 166).
	posAccountingHandler := posAccountingModule.NewAccountingHandler(posAccountingService, r2PrivateClient)

	// ---- STATS ----
	statsRepo := statsModule.NewStatsRepository(selectedDB)
	statsService := statsModule.NewStatsService(statsRepo)

	// ---- ANALYTICS (docs/analytics, wello-back-office repo) ----
	// Runs against analyticsDB, the dedicated low-priority pool (nil when
	// DB_DIALECT isn't postgres — MySQL never gets this module, dead path).
	var analyticsH *analyticsModule.Handler
	if analyticsDB != nil {
		analyticsRepo := analyticsModule.NewRepository(analyticsDB)
		analyticsService := analyticsModule.NewService(analyticsRepo, redisClient)
		analyticsH = analyticsModule.NewHandler(analyticsService)
	}

	// ---- Allergens (repo construit tôt : requis par Menu pour l'affiche PDF des allergènes) ----
	allergensRepo := allergensModule.NewRepository(selectedDB)

	// ---- Menu ----
	menuRepoLegacy := menuModule.NewMenuRepository(selectedDB, redisClient)
	// NOTE: deliverooService and uberService are initialized below; we forward-declare menuService
	// and re-assign after their initialization using a late-binding approach via a pointer.
	// To keep initialization order clean, menuService is assigned after deliveroo/uber init.

	// ---- Orders ----
	ordersFetcher := ordersModule.NewOrdersFetcher(selectedDB)
	ordersRepo := ordersModule.NewOrdersRepository(selectedDB, ordersFetcher)
	deliverySessionsRepo := deliverysessionsModule.NewDeliverySessionsRepository(selectedDB, ordersFetcher)
	ordersService := ordersModule.NewOrdersService(ordersRepo, notificationService, redisClient, auditService)

	// ---- WEBHOOK STRIPE
	// Dans main.go

	// 1. Initialiser le Repo
	stripeRepo := webhookstripe.NewRepository(selectedDB) // db est ta connexion *sql.DB

	// 2. Initialiser les dépendances (Mocks ou implémentations réelles)
	// mailerService vient de l'étape précédente
	// Tu devras créer des struct simples qui implémentent MobileClient et OrderLifeCycleClient pour faire le lien avec ton code existant

	// 4. Utiliser stripeService dans ton Handler HTTP
	// ex: webhookHandler.HandleWebhook(w, r) -> switch event.Type -> stripeService.HandleCheckoutSessionCompleted(...)

	// ---- Deliveroo ----
	deliverooService := deliverooModule.NewDeliverooService(selectedDB, cfg.Deliveroo)
	deliverooHandler := deliverooModule.NewDeliverooHandler(deliverooService)
	// Publication du menu (docs/deliveroo-menu-sync.md) : menu WelloResto +
	// bucket R2 public pour l'image de couverture. Un *r2.Client nil ne doit
	// pas devenir une interface non nil.
	if r2Client != nil {
		deliverooService.SetMenuPublishing(menuRepoLegacy, r2Client)
	} else {
		deliverooService.SetMenuPublishing(menuRepoLegacy, nil)
	}

	// ---- Customers ----
	customersRepo := customersModule.NewCustomerRepository(selectedDB)
	customersService := customersModule.NewCustomersService(customersRepo, auditService)

	// ---- Stripe ----
	stripeManager := stripeInternalClient.NewStripeManager(cfg.Stripe.APIKey)

	// Service Stripe Terminal (paiement carte borne). Paramétré par merchantID,
	// jamais couplé à KioskAuth — réutilisable par un futur /pos/terminal/*.
	// Le mapping order_id<->payment_intent_id vit dans stripe_payments (SQL),
	// plus dans Redis — voir docs/KIOSK_DECISIONS.md, "Retrait de Redis du
	// mapping order_id/payment_intent_id".
	terminalService := stripeInternalClient.NewTerminalService(
		stripeManager,
		stripeInternalClient.NewTerminalAccountStore(selectedDB),
		stripeInternalClient.NewTerminalPaymentStore(selectedDB),
	)

	// ---- Uber ----
	uberService := uberModule.NewUberEatsService(selectedDB, cfg.UberEats, redisClient)
	uberHandler := uberModule.NewUberHandler(uberService)

	// ---- Menu (initialized after deliveroo + uber) ----
	// Instance unique et partagée avec le service d'import : la fenêtre
	// d'amortissement de `menu_updated` doit être commune aux deux chemins
	// d'écriture du catalogue.
	menuChanges := menuModule.NewMenuChangeNotifier(redisClient, notificationService)
	// Chaque modification du catalogue revérifie le menu Deliveroo et aligne les
	// disponibilités (docs/deliveroo-menu-sync.md) ; sans effet pour un
	// établissement sans Deliveroo.
	menuChanges.OnChange(deliverooService.OnMenuChanged)
	// Idem pour Uber Eats (docs/ubereats-menu-sync.md) : ruptures alignées depuis
	// l'état courant de WelloResto, menu modifié republié après quelques minutes.
	uberService.SetMenuPublishing(menuRepoLegacy)
	menuChanges.OnChange(uberService.OnMenuChanged)
	menuService := menuModule.NewMenuService(menuRepoLegacy, deliverooService, uberService, menuChanges, posAccountingRepo, allergensRepo)

	// ---- Translation ----
	translationRepo := translationModule.NewRepository(selectedDB)
	translationService := translationModule.NewService(translationRepo, aiRegistry, aiCache)

	// ---- Availabilities ----
	// Construit avant Upsell, ScanNOrder et Kiosk : tous filtrent les
	// produits hors créneau horaire via availabilitiesService.
	availabilitiesRepo := availabilitiesModule.NewAvailabilitiesRepository(selectedDB)
	availabilitiesService := availabilitiesModule.NewAvailabilitiesService(availabilitiesRepo)

	// ---- Upsell ----
	upsellRepo := upsellModule.NewRepository(selectedDB)
	upsellTracker := upsellModule.NewTracker(upsellRepo, log)
	upsellService := upsellModule.NewService(upsellRepo, menuRepoLegacy, aiRegistry, aiCache, availabilitiesService, log)

	// ---- Receipt ----
	receiptRepo := receipt.NewReceiptRepository(selectedDB)
	receiptService := receipt.NewReceiptService(receiptRepo)

	// ---- Stocks (initialized here because ordersLifeCycleService depends on it) ----
	stocksRepo := stocksModule.NewStockRepository(selectedDB)
	stocksService := stocksModule.NewStockService(stocksRepo)

	// ---- Bookings (initialized here because ordersLifeCycleService depends on it
	// for the auto-seat/auto-complete hooks, cf. CreateOrder/DeliverOrder) ----
	bookingEventsRepo := bookingEventsModule.NewRepository(selectedDB)
	outboundRepo := outboundModule.NewRepository(selectedDB)
	outboundService := outboundModule.NewService(outboundRepo, log)
	// SMS envoyés pour le compte d'un établissement (suivi de livraison,
	// réservations, planning, confirmation ScanNOrder) : envoi Brevo +
	// comptage dans merchant_sms_monthly. OTP et relances restent hors compteur.
	merchantSMSSender, ok := smsService.(merchantsmsModule.Sender)
	if !ok {
		log.Error("Brevo SMS service does not support synchronous sends: merchant SMS disabled")
	}
	merchantSMSService := merchantsmsModule.NewService(merchantsmsModule.NewMarketingRepository(selectedDB), merchantSMSSender, log)
	merchantSMSService.SetScanNOrderBaseURL(cfg.ScanNOrder.SNORedirectBaseURL)
	deliverySMSHandler := merchantsmsModule.NewDeliverySMSHandler(merchantsmsModule.NewDeliverySMSRepository(selectedDB))
	// Identité (nom, logo, couleur) des établissements pour leurs mails clients
	// et d'équipe (docs/emails-styles.md).
	merchantBrands := merchantbrandModule.NewRepository(selectedDB)
	bookingCommService := bookingcommModule.New(mailService, smsService, cfg.Reservation.PublicBaseURL, outboundService, log)
	bookingCommService.SetMerchantSMS(merchantSMSService)
	bookingCommService.SetBrandResolver(merchantBrands)
	bookingsRepo := bookingsModule.NewBookingsRepository(selectedDB, log)
	bookingCommService.SetEmailChannelGate(bookingsRepo)
	// Journal des réservations : messages remis au prestataire.
	bookingCommService.SetEventLog(bookingEventsRepo)
	bookingsService := bookingsModule.NewBookingsService(bookingsRepo, selectedDB, mailService, smsService, bookingEventsRepo, notificationService, bookingCommService, log)

	// Empreinte bancaire des réservations (docs/reservation-empreinte.md) :
	// désactivée tant que l'établissement ne l'a pas activée.
	bookingGuaranteeService := bookingGuaranteeModule.NewService(selectedDB, bookingGuaranteeModule.NewRepository(selectedDB), stripeManager, bookingEventsRepo, log.Named("booking-guarantee"))
	bookingGuaranteeService.SetBookings(bookingsService)
	bookingGuaranteeService.SetReservationBaseURL(cfg.Reservation.PublicBaseURL)
	bookingsService.SetGuaranteeSync(bookingGuaranteeService)

	// ---- Orders Lifecycle ----
	ordersLifeCycleRepo := ordersLCModule.NewOrdersLifeCycleRepository(selectedDB, customersRepo)
	ordersLifeCycleService := ordersLCModule.NewOrdersLifeCycleService(
		ordersLifeCycleRepo,
		stripeManager,
		uberService,
		deliverooService,
		deliverySessionsRepo,
		log,
		notificationService,
		customersService,
		redisClient,
		auditService,
		ordersService,
		receiptService,
		selectedDB,
		stocksRepo,
		upsellTracker,
		posAccountingRepo,
		mailService,
		bookingsService,
	)
	// Facture automatique des commandes en ligne (tâche RunOnlineOrderInvoices) :
	// journal des envois (anti-doublon) + identité de l'établissement.
	ordersLifeCycleService.SetOnlineInvoices(outboundService, merchantBrands)
	// Ventes Uber Eats clôturées par réconciliation : ticket fiscal émis par
	// le cycle de vie des commandes (lot A conformité caisse, C10). Injecté
	// ici, uberService étant construit avant ordersLifeCycleService.
	uberService.SetSaleReceiptIssuer(ordersLifeCycleService)

	// ---- Delivery Sessions ----
	deliverySessionsService := deliverysessionsModule.NewDeliverySessionsService(deliverySessionsRepo, notificationService, ordersLifeCycleService, merchantSMSService, uberService, redisClient, log)

	// ---- ScanNOrder ----
	scannRepo := scannorder.NewRepository(selectedDB)
	scannService := scannorder.NewService(cfg.ScanNOrder, scannRepo, menuService, ordersService, stripeManager, redisClient, ordersLifeCycleService, upsellService, deliverySessionsService, availabilitiesService)
	scannHandler := scannorder.NewHandler(scannService)

	// ---- Commande à table (docs/commande-a-table.md) : QR de table, appels ----
	tableOrderingService := tableorderingModule.NewService(tableorderingModule.NewRepository(selectedDB), notificationService, cfg.ScanNOrder.SNORedirectBaseURL)
	tableOrderingH := tableorderingModule.NewHandler(tableOrderingService)
	scannService.SetTableCalls(tableOrderingService)

	// ---- Franchises (back-office ; hub public : scannorder) ----
	franchisesService := franchisesModule.NewService(franchisesModule.NewRepository(selectedDB), redisClient, cfg.ScanNOrder.SNORedirectBaseURL)
	// ---- Banque d'images (docs/banque-images.md) ----
	// imagePicker place les images de tous les endpoints d'upload hors logos :
	// fichier de l'appareil (allégé), image de la banque (URL partagée) ou
	// image de l'établissement (copiée). nil si R2 n'est pas configuré.
	var imageBankKeys imageBankModule.KeyResolver
	if r2Client != nil {
		imageBankKeys = r2Client
	}
	imageBankService := imageBankModule.NewService(imageBankModule.NewRepository(selectedDB), redisClient, imageBankKeys)
	imageBankH := imageBankModule.NewHandler(imageBankService)
	imagePicker := imagepick.New(r2Client, imageBankService)

	franchisesHandler := franchisesModule.NewHandler(franchisesService, r2Client)
	franchisesHandler.SetImagePicker(imagePicker)

	// ---- Integrations dashboard ----
	integrationsService := integrationsModule.NewService(
		selectedDB,
		stripeManager,
		uberService,
		deliverooService,
		redisClient,
		cfg.Stripe.OnboardingReturnURL,
		cfg.Stripe.OnboardingRefreshURL,
		cfg.ScanNOrder.SNORedirectBaseURL,
	)
	integrationsHandler := integrationsModule.NewHandler(integrationsService, r2Client)
	integrationsHandler.SetImagePicker(imagePicker)

	// ---- Pricing (LOT A Semaine 3, Chantier 11a/11b) : single reference
	// table + cheapest-plan calculation, consumed by signup-context below.
	pricingRepo := pricingModule.NewRepository(selectedDB)
	pricingService := pricingModule.NewService(pricingRepo)

	// ---- Subscriptions (LOT B B1b/B1c/B1d/B1e) : billed lines
	// (subscription_items), computed amount, commercial dérogations
	// (subscription_overrides, internal-only) and the client-facing
	// preview/apply endpoints. Constructed here (before billing) because
	// billing.Service needs it (B2c-0's ResolveStripeLineItems) — moved up
	// from its original spot further down in this function.
	subscriptionsRepo := subscriptionsModule.NewRepository(selectedDB)
	subscriptionsService := subscriptionsModule.NewService(selectedDB, subscriptionsRepo, pricingRepo, pricingService)
	subscriptionsH := subscriptionsModule.NewHandler(subscriptionsService)

	// ---- Billing (LOT B B2a) : platform_billing_customers + sepa_mandates —
	// "WelloResto facture le marchand", distinct de stripeManager's usage
	// ailleurs pour les comptes Connect des marchands (paiements clients
	// finaux). Même stripeManager (une seule clé API Stripe plateforme),
	// mais jamais d'en-tête StripeAccount — voir internal/infrastructure/stripe/billing.go.
	billingRepo := billingModule.NewRepository(selectedDB)
	billingService := billingModule.NewService(billingRepo, stripeManager, subscriptionsService)
	billingHandler := billingModule.NewHandler(billingService)
	// LOT B B2c-0 : referme le cycle — un changement de module
	// (subscriptions.ApplyItemChanges) met désormais aussi à jour
	// l'abonnement Stripe réel, via cette seule capacité exposée en retour
	// (subscriptions.StripeSyncer), pas un import du paquet billing.
	subscriptionsService.SetStripeSyncer(billingService)
	// LOT B B2c-1 : les rappels d'échéance de trial (RunTrialExpiryCheck).
	subscriptionsService.SetMailer(mailService)

	// ---- Dunning (LOT B B2b-1) : cascade d'impayé — subscriptions.status
	// past_due -> suspended (ou retour à active), pilotée par les webhooks
	// invoice.payment_failed/invoice.paid et par le cron RunDunningCascade
	// (cmd/api/tasks.go).
	dunningRepo := dunningModule.NewRepository(selectedDB)
	dunningService := dunningModule.NewService(dunningRepo, selectedDB, mailService, smsService, stripeManager)
	dunningHandler := dunningModule.NewHandler(dunningService)

	// 3. Initialiser le StripeWebhookService Stripe
	stripeWebhookService := webhookstripe.NewStripeWebhookService(
		stripeRepo,
		cfg.Stripe.APIKey,
		mailService,
		smsService,
		ordersLifeCycleService,
		notificationService,
		redisClient,
		selectedDB,
		billingService,
		dunningService,
		terminalService,
	)
	stripeWebhookService.SetMerchantSMS(merchantSMSService)
	stripeWebhookService.SetBrandResolver(merchantBrands)
	// Empreinte bancaire des réservations (docs/reservation-empreinte.md) :
	// commande de frais, e-mails et SMS au client, webhooks.
	bookingGuaranteeService.SetFeeOrders(ordersLifeCycleService)
	var bookingGuaranteeMailer bookingGuaranteeModule.Mailer
	if m, ok := mailService.(bookingGuaranteeModule.Mailer); ok {
		bookingGuaranteeMailer = m
	}
	bookingGuaranteeService.SetMessaging(bookingGuaranteeMailer, merchantBrands)
	stripeWebhookService.SetBookingGuarantees(bookingGuaranteeService)
	stripeWebhookService.SetScanNOrderBaseURL(cfg.ScanNOrder.SNORedirectBaseURL)
	// Paiement par QR code de la caisse : page de retour du client, et client
	// Stripe du webhook (frais du paiement, remboursement d'un trop-perçu).
	ordersLifeCycleService.SetScanNOrderBaseURL(cfg.ScanNOrder.SNORedirectBaseURL)
	stripeWebhookService.SetPOSQRStripe(stripeManager)
	// Signature vérifiée en mode observation, voir StripeWebhookService.VerifySignature.
	stripeWebhookService.SetSignatureSecrets(cfg.Stripe.WebhookSecret, cfg.Stripe.ConnectWebhookSecret)
	stripeWebhookHandler := webhookstripe.NewHandler(stripeWebhookService)

	// WH
	deliverooWebhookRepo := deliveroo_orders.NewRepository(selectedDB)
	deliverooWebhookService := deliveroo_orders.NewDeliverooService(deliverooWebhookRepo, ordersService, ordersLifeCycleService, deliverooService, redisClient)
	// Signature des webhooks Deliveroo vérifiée en mode observation, voir deliveroosig.Observe.
	deliverooWebhookHandler := deliveroo_orders.NewDeliverooHandler(deliverooWebhookService, cfg.Deliveroo.WebhookSecret)

	deliverooMenuWebhookService := deliveroo_menu.NewMenuWebhookService(deliverooService)
	deliverooMenuWebhookHandler := deliveroo_menu.NewMenuWebhookHandler(deliverooMenuWebhookService, cfg.Deliveroo.WebhookSecret)

	uberWebhookService := webhookuberservice.NewService(
		selectedDB,
		// Clé de la signature X-Uber-Signature (HMAC-SHA256 du corps) :
		// client secret de l'application Uber Eats. Vérification en mode
		// observation, voir webhookuberservice.Service.VerifySignature.
		cfg.UberEats.ClientSecret,
		uberService,
		&googleClient,
		ordersService,
		menuService,
		ordersLifeCycleService,
		notificationService,
		redisClient,
	)

	uberWebhookHandler := webhookuberheandler.NewHandler(uberWebhookService)

	// ---- Locations ----
	locationsRepo := locModule.NewLocationsRepository(selectedDB)
	locationsService := locModule.NewLocationsService(locationsRepo)

	// ---- Cash Register (repo construit plus haut, avant POS Accounting) ----
	cashRegisterService := cashregisterModule.NewCashRegisterService(cashRegisterRepo)

	// ---- Reservation (externe) ----
	reservationRepo := reservation.NewReservationRepository(selectedDB)
	reservationService := reservation.NewReservationService(reservationRepo, bookingsService, redisClient, notificationService, bookingCommService)
	reservationService.SetGuarantee(bookingGuaranteeService)
	reservationHandler := reservation.NewReservationHandler(reservationService)

	// ---- Widget de réservation (lot F, docs/reservation-widget.md) ----
	bookingWidgetService := bookingWidgetModule.NewService(bookingWidgetModule.NewRepository(selectedDB), cfg.Reservation.PublicBaseURL)
	bookingWidgetH := bookingWidgetModule.NewHandler(bookingWidgetService)

	// ---- Webhook Brevo SMS entrant (réponses client) ----
	brevoSMSReplyService := brevoSMSReplyModule.NewService(
		brevoSMSReplyModule.NewRepository(selectedDB),
		bookingEventsRepo,
		notificationService,
		log,
	)
	brevoSMSReplyHandler := brevoSMSReplyModule.NewHandler(brevoSMSReplyService)
	brevoEventsService := brevoEventsModule.NewService(outboundService, log)
	brevoEventsHandler := brevoEventsModule.NewHandler(brevoEventsService, cfg.Brevo.WebhookToken)

	// ---- Users ----
	usersRepo := usersModule.NewUserRepository(selectedDB)
	usersService := usersModule.NewUsersService(usersRepo, auditService, redisClient, notificationService, uberService)
	usersService.SetLinkNotifier(mailService, merchantBrands)

	// ---- Roles (RBAC lot 6) ---- usersRepo reused for GetUsersRightsToken
	// (cache invalidation on a user's role change) rather than duplicating it.
	rolesRepo := rolesModule.NewRepository(selectedDB)
	rolesService := rolesModule.NewService(rolesRepo, usersRepo, auditService, redisClient)
	rolesH := rolesModule.NewHandler(rolesService)

	// ---- Merchant presets (LOT A Semaine 2, Chantier 5) ----
	presetsRepo := presetsModule.NewRepository(selectedDB)
	presetsService := presetsModule.NewService(presetsRepo, menuRepoLegacy, locationsRepo)
	// presetsH — LOT B chantier 2 : seul endpoint public de ce module, pour
	// suggested_modules (chantier 4b). N'utilise que le repo, pas
	// presetsService (ApplyPreset), qui reste interne à l'inscription.
	presetsH := presetsModule.NewHandler(presetsRepo)

	// ---- Onboarding tasks (LOT A Semaine 2, Chantier 6c ; auto-completion LOT A
	// Semaine 3, Chantier 13) ----
	onboardingRepo := onboardingModule.NewRepository(selectedDB)
	onboardingService := onboardingModule.NewService(onboardingRepo)
	onboardingH := onboardingModule.NewHandler(onboardingService)

	// Late-bound (see menu.MenuService.SetOnboardingService's doc comment):
	// wires RecomputeOnboarding into every write path that can complete a
	// task (menu/team/logo now ; device once kioskService exists further
	// down) without threading a new constructor parameter through these
	// already-widely-used services.
	menuService.SetOnboardingService(onboardingService)
	posService.SetOnboardingService(onboardingService)
	usersService.SetOnboardingService(onboardingService)

	// ---- Google auth (LOT A Semaine 2, Chantier 7) : sessionFromToken
	// reuses authRepo.GetUserByToken wholesale — same rich session lookup
	// every other auth path in this API goes through. Verifier constructed
	// here (ahead of Signup below) since chantier 7c's provider "google"
	// signup path also needs it.
	googleAuthVerifier := googleauthModule.NewVerifier(cfg.Google.ClientID)
	googleAuthRepo := googleauthModule.NewRepository(selectedDB)
	googleAuthService := googleauthModule.NewService(googleAuthVerifier, googleAuthRepo, authRepo)
	googleAuthH := googleauthModule.NewHandler(googleAuthService)

	// ---- Companies resolution (LOT A Semaine 3, Chantier 12) : relay to
	// recherche-entreprises.api.gouv.fr, scored deterministically — never AI.
	companiesService := companiesModule.NewService(companiesModule.NewSireneClient(), redisClient)
	companiesH := companiesModule.NewHandler(companiesService)

	// ---- Signup (LOT A Semaine 2, Chantier 6) : POST /v1/signup reuses
	// posService/usersRepo/presetsService/onboardingRepo wholesale — no
	// duplicated merchant-creation logic (see internal/modules/signup/service.go).
	// pricingService/redisClient additionally back POST/GET
	// /v1/public/signup-context (LOT A Semaine 3, Chantier 11).
	signupSessionsRepo := signupModule.NewRepository(selectedDB)
	signupService := signupModule.NewService(selectedDB, signupSessionsRepo, usersRepo, posService, presetsRepo, presetsService, onboardingRepo, googleAuthVerifier, pricingService, redisClient, cfg.App.SignupContextSigningKey)
	signupH := signupModule.NewHandler(signupService, signupSessionsRepo)

	// ---- Demo request : POST /v1/public/demo-request reçoit "DemoForm.astro"
	// (site vitrine, formulaire "demande de démo") et relaie par email Brevo
	// interne — remplace Web3Forms (stockage hors UE, écarté sur avis
	// juridique du fondateur, voir wello-resto-vitrine/docs/decisions-log.md).
	// Depuis le chantier créneaux engageants (2026-09-24), un vrai créneau
	// d'appel est réservé en base (migration 154, demo_bookings) — GET
	// /v1/public/demo-request/slots expose les créneaux encore libres.
	demorequestRepo := demorequestModule.NewRepository(selectedDB)
	demorequestService := demorequestModule.NewService(demorequestRepo, mailService, redisClient, cfg.App.DemoRequestNotificationEmail)
	demorequestH := demorequestModule.NewHandler(demorequestService)

	// ---- App releases : téléchargement de la dernière version de la caisse,
	// de la borne et de l'affichage client (table app_version), pour la page
	// Téléchargements du site vitrine. Voir docs/telechargements-apps.md.
	appreleasesH := appreleasesModule.NewHandler(appreleasesModule.NewService(appreleasesModule.NewRepository(selectedDB)))

	// ---- Services ----
	servicesRepo := servicesModule.NewServicesRepository(selectedDB)
	servicesService := servicesModule.NewServicesService(servicesRepo)

	// ---- Allergens ---- (allergensRepo construit plus haut, avant Menu)
	allergensService := allergensModule.NewService(allergensRepo)

	// ---- Tags ----
	tagsRepo := tagsModule.NewRepository(selectedDB)
	tagsService := tagsModule.NewService(tagsRepo)

	// ---- Printers ----
	printersRepo := printersModule.NewRepository(selectedDB)
	printersService := printersModule.NewService(printersRepo)

	// ---- Production Profiles ----
	productionProfilesRepo := productionprofilesModule.NewRepository(selectedDB)
	productionProfilesService := productionprofilesModule.NewService(productionProfilesRepo)

	// ---- Discounts ----
	discountsRepo := discountsModule.NewRepository(selectedDB)
	discountsService := discountsModule.NewService(discountsRepo)

	// ---- HACCP ----
	haccpRepo := haccpModule.NewRepository(selectedDB)
	haccpService := haccpModule.NewService(haccpRepo, auditService, selectedDB, r2Client, notificationService)

	// ---- Planning ----
	planningRepo := planningModule.NewRepository(selectedDB)
	planningCommService := planningcommModule.New(mailService, smsService, cfg.Planning.PublicBaseURL, outboundService, log)
	planningCommService.SetMerchantSMS(merchantSMSService)
	planningCommService.SetBrandResolver(merchantBrands)
	planningService := planningModule.NewService(planningRepo, r2PrivateClient, auditService, planningCommService)

	// ---- Kiosk ----
	kioskRepo := kioskModule.NewRepository(selectedDB)
	kioskCfg := kioskModule.Config{
		EnrollmentCodeTTLMinutes:  cfg.Kiosk.EnrollmentCodeTTLMinutes,
		DeviceRefreshTokenTTLDays: cfg.Kiosk.DeviceRefreshTokenTTLDays,
		Pepper:                    cfg.Kiosk.Pepper,
		// Gate de l'endpoint dev POST /kiosk/terminal/test/present-payment-method
		// (docs/TERMINAL_SERVER_DRIVEN_CONTRACT.md) — jamais actif avec une
		// clé Stripe live.
		StripeTestMode:    strings.HasPrefix(cfg.Stripe.APIKey, "sk_test_") || strings.HasPrefix(cfg.Stripe.APIKey, "rk_test_"),
		ScanNOrderBaseURL: cfg.ScanNOrder.SNORedirectBaseURL,
	}
	kioskService := kioskModule.NewService(kioskCfg, kioskRepo, selectedDB, redisClient, menuService, ordersService, ordersLifeCycleService, upsellService, notificationService, terminalService, availabilitiesService)
	kioskService.SetOnboardingService(onboardingService)
	kioskHandler := kioskModule.NewHandler(kioskService)
	kioskAdminHandler := kioskModule.NewAdminHandler(kioskService, r2Client)
	kioskAdminHandler.SetImagePicker(imagePicker)

	// ---- CDS (écran d'affichage client) ----
	// Module distinct de kiosk (voir CDS_DECISIONS.md D10) : tables, quota,
	// permission et routes séparés. Il ne consomme ni menuService ni
	// ordersService — un écran passif ne fait aucune écriture métier, il lit
	// une projection légère des commandes (GET /cds/orders).
	cdsRepo := cdsModule.NewRepository(selectedDB)
	cdsCfg := cdsModule.Config{
		EnrollmentCodeTTLMinutes:  cfg.CDS.EnrollmentCodeTTLMinutes,
		DeviceRefreshTokenTTLDays: cfg.CDS.DeviceRefreshTokenTTLDays,
		AccessTokenTTLMinutes:     cfg.CDS.AccessTokenTTLMinutes,
		Pepper:                    cfg.CDS.Pepper,
	}
	cdsService := cdsModule.NewService(cdsCfg, cdsRepo, selectedDB, redisClient, notificationService)
	cdsHandler := cdsModule.NewHandler(cdsService)
	cdsAdminHandler := cdsModule.NewAdminHandler(cdsService, r2Client)
	cdsAdminHandler.SetImagePicker(imagePicker)

	// =============================
	//  HANDLERS
	// =============================

	authH := authModule.NewAuthHandler(authService)
	posH := posModule.NewPOSHandler(posService, r2Client)
	posH.SetImagePicker(imagePicker)
	statsH := statsModule.NewStatsHandler(statsService)
	menuH := menuModule.NewMenuHandler(menuService, r2Client, translationRepo, translationService)
	menuH.SetImagePicker(imagePicker)
	// Import de produits : dépendances propres (lecture seule + registry de
	// providers + cache), volontairement disjointes de celles de MenuService —
	// à l'exception de menuChanges, partagé à dessein (voir plus haut).
	// &authRepo (porte "autre établissement" uniquement) : vérifie que
	// l'utilisateur a bien des droits actifs sur le marchand source avant toute
	// lecture cross-marchand — voir menu.ImportService.PreviewImportFromMerchant.
	menuImportService := menuModule.NewImportService(
		menuRepoLegacy, menuRepoLegacy, importerModule.DefaultRegistry(), redisClient, tagsRepo, menuChanges,
		&authRepo, menuRepoLegacy,
	)
	// Promotions lues sur les photos : écrites par le module des promotions,
	// dans la transaction du lot.
	menuRepoLegacy.SetPromotionCreator(discountsRepo)
	menuImportH := menuModule.NewImportHandler(menuImportService)

	// Import de carte par photo (porte IA) : photos dans le bucket R2 privé,
	// lecture par la tâche IA menu_ocr (fermée par défaut). Nil explicites :
	// un pointeur nil dans une interface ne serait pas détecté comme absent.
	var menuAIPhotos menuModule.AIPhotoStore
	if r2PrivateClient != nil {
		menuAIPhotos = r2PrivateClient
	}
	var menuAIRegistry menuModule.AITaskRegistry
	if aiRegistry != nil {
		menuAIRegistry = aiRegistry
	}
	menuAIDrafts := menuModule.NewAIDraftRepository(selectedDB)
	menuAIImportService := menuModule.NewAIImportService(
		menuAIDrafts, menuAIPhotos, menuAIRegistry, menuImportService,
		log.Named("menu_import_ai"), cfg.ImportAI.DefaultCredits,
	)
	menuAIImportService.StartMaintenance(context.Background())
	menuAIImportH := menuModule.NewAIImportHandler(menuAIImportService)
	// Composition par IA d'un produit existant (tâche menu_composition, fermée
	// par défaut) : même solde de crédits que l'import photo.
	menuCompositionAIH := menuModule.NewCompositionAIHandler(menuModule.NewCompositionAIService(
		menuAIDrafts, menuRepoLegacy, menuAIRegistry, log.Named("menu_composition_ai"), cfg.ImportAI.DefaultCredits,
	))
	// Référencement de la page ScanNOrder (docs/scannorder-seo.md) : réglages
	// édités dans le back-office, suggestion par la tâche IA seo_profile
	// (fermée par défaut).
	var scannSEORegistry scannorderSEOModule.AITaskRegistry
	if menuAIRegistry != nil {
		scannSEORegistry = menuAIRegistry
	}
	scannSEOH := scannorderSEOModule.NewHandler(scannorderSEOModule.NewService(
		scannorderSEOModule.NewRepository(selectedDB), menuService, scannSEORegistry,
		scannorderSEOModule.NewPlacesClient(cfg.Google.APIKey), log.Named("scannorder_seo"),
	))
	// Demandes d'avis Google par e-mail après les commandes ScanNOrder
	// (docs/scannorder-seo.md) : tâche RunReviewRequests, page de
	// désinscription servie par le front ScanNOrder.
	var reviewMailer reviewRequestsModule.Mailer
	if m, ok := mailService.(reviewRequestsModule.Mailer); ok {
		reviewMailer = m
	}
	reviewRequestsService := reviewRequestsModule.NewService(
		reviewRequestsModule.NewRepository(selectedDB), reviewMailer, merchantBrands,
		cfg.ScanNOrder.SNORedirectBaseURL, log.Named("review_requests"),
	)
	reviewRequestsH := reviewRequestsModule.NewHandler(reviewRequestsService)
	// Messages de fidélité (annonce, rappel avant la fin) : tâche
	// RunLoyaltyMessages, réglages au back-office, page « ne plus recevoir »
	// servie par le front ScanNOrder (docs/fidelite-parcours-et-cadeaux.md §11).
	var loyaltyMailer loyaltyMessagesModule.Mailer
	if m, ok := mailService.(loyaltyMessagesModule.Mailer); ok {
		loyaltyMailer = m
	}
	loyaltyMessagesService := loyaltyMessagesModule.NewService(
		loyaltyMessagesModule.NewRepository(selectedDB), loyaltyMailer, merchantSMSService, merchantBrands,
		cfg.ScanNOrder.SNORedirectBaseURL, log.Named("loyalty_messages"),
	)
	loyaltyMessagesH := loyaltyMessagesModule.NewHandler(loyaltyMessagesService)
	allergensH := allergensModule.NewHandler(allergensService)
	tagsH := tagsModule.NewHandler(tagsService)

	// ---- Assistant conversationnel (docs/assistant.md) ----
	assistantRepo := assistantModule.NewRepository(selectedDB)
	assistantH := assistantModule.NewHandler(assistantModule.NewService(assistantRepo), assistantRepo)
	printersH := printersModule.NewHandler(printersService)
	productionProfilesH := productionprofilesModule.NewHandler(productionProfilesService)
	discountsH := discountsModule.NewHandler(discountsService)
	availabilitiesH := availabilitiesModule.NewAvailabilitiesHandler(availabilitiesService)
	haccpH := haccpModule.NewHandler(haccpService)
	planningH := planningModule.NewHandler(planningService)
	ordersH := ordersModule.NewOrdersHandler(ordersService, upsellService)
	ordersLifeCycleH := ordersLCModule.NewOrdersLifeCycleHandler(ordersLifeCycleService, deliverySessionsService, notificationService)
	deliverySessionsH := deliverysessionsModule.NewDeliverySessionsHandler(deliverySessionsService)
	locationsH := locModule.NewLocationsHandler(locationsService)
	cashRegisterH := cashregisterModule.NewCashRegisterHandler(cashRegisterService)
	bookingsH := bookingsModule.NewBookingsHandler(bookingsService)
	bookingGuaranteeH := bookingGuaranteeModule.NewHandler(bookingGuaranteeService)
	customersH := customersModule.NewCustomersHandler(customersService)
	// Compte client (avance et ardoise, docs/customer-accounts.md) : le
	// registre ouvert de l'appareil est trouvé comme pour un paiement.
	customerAccountsService := customerAccountsModule.NewService(
		selectedDB, customerAccountsModule.NewRepository(selectedDB), ordersLifeCycleRepo.GetActiveCashRegisterID,
		customerAccountsModule.Deps{
			Mailer:        mailService,
			SMS:           merchantSMSService,
			Brand:         merchantBrands,
			Payments:      customerAccountsModule.StripeCheckout{Manager: stripeManager},
			PublicBaseURL: cfg.Reservation.PublicAPIBaseURL,
		})
	customerAccountsH := customerAccountsModule.NewHandler(customerAccountsService)
	// Règlement en ligne d'une ardoise : le webhook Stripe enregistre le versement.
	stripeWebhookService.SetCustomerAccountPayments(customerAccountsService)
	// Import de clients : dépendances propres (lecture + écriture batchées +
	// registry de providers + cache), volontairement disjointes de celles de
	// CustomersService — même parti pris que l'import de produits. customersRepo
	// tient les deux rôles lecture (preview) et écriture (commit), comme
	// menuRepoLegacy pour l'import produits.
	customerImportH := customersModule.NewCustomerImportHandler(
		customersModule.NewCustomerImportService(
			customersRepo, customersRepo, selectedDB, customersImporterModule.DefaultRegistry(), redisClient,
		),
	)
	usersH := usersModule.NewUsersHandler(usersService, r2Client)
	stocksH := stocksModule.NewStocksHandler(stocksService)
	servicesH := servicesModule.NewServicesHandler(servicesService)
	notificationH := notificationModule.NewNotificationHandler(notificationService)

	// Option A: instantiate a single TasksManager in SetupRoutes and share it with cron wiring and admin manual trigger.
	// Interface nil (et non pointeur nil typé) si R2 privé est indisponible :
	// RunFiscalArchives le signale au lieu de paniquer.
	var fiscalArchiveStore fiscalarchive.Store
	if r2PrivateClient != nil {
		fiscalArchiveStore = r2PrivateClient
	}
	taskManager := tasksPkg.NewTasksManager(selectedDB, &mailService, ordersLifeCycleService, stripeManager, bookingsService, aiCache, upsellRepo, dunningService, subscriptionsService, fiscalArchiveStore, log)
	taskManager.CustomerAccounts = customerAccountsService
	adminUpsellH := adminModule.NewAdminUpsellHandler(taskManager, log)

	// Justificatifs de versement : le webhook payout.paid met les payouts en
	// file, RunPayoutDocuments (cron) les traite. Interface nulle (et non
	// pointeur nul typé) si R2 privé manque : les PDF partent alors sans archive.
	var payoutStore payoutsModule.Store
	if r2PrivateClient != nil {
		payoutStore = r2PrivateClient
	}
	payoutService := payoutsModule.NewService(payoutsModule.NewRepository(selectedDB), stripeManager, payoutStore, mailService, log)
	taskManager.PayoutService = payoutService
	taskManager.AccountingExportService = posAccountingService
	stripeWebhookService.SetPayoutDocuments(payoutService)
	payoutsH := payoutsModule.NewHandler(payoutService)

	// Factures d'abonnement : le webhook invoice.paid met la facture en file,
	// RunSubscriptionInvoiceDocuments (cron) l'envoie.
	var invoiceStore subscriptionInvoicesModule.Store
	if r2PrivateClient != nil {
		invoiceStore = r2PrivateClient
	}
	subscriptionInvoiceService := subscriptionInvoicesModule.NewService(subscriptionInvoicesModule.NewRepository(selectedDB), stripeManager, invoiceStore, mailService, log)
	taskManager.SubscriptionInvoiceService = subscriptionInvoiceService
	// SMS des établissements : RunSMSBilling (cron) ajoute la consommation du
	// mois écoulé à la prochaine facture d'abonnement (docs/sms-facturation.md).
	taskManager.SMSBillingService = smsBillingModule.NewService(smsBillingModule.NewRepository(selectedDB), stripeManager, log.Named("sms-billing"))
	stripeWebhookService.SetSubscriptionInvoices(subscriptionInvoiceService)
	subscriptionInvoicesH := subscriptionInvoicesModule.NewHandler(subscriptionInvoiceService)

	// Synchronisation comptable : chaque établissement peut relier UN logiciel de
	// comptabilité du catalogue ci-dessous ; RunAccountingSync (cron) lui envoie
	// l'écriture de ventes de chaque clôture fiscale journalière
	// (docs/accounting-sync.md). Ajouter un outil = écrire son connecteur et
	// l'ajouter à ce registry, rien d'autre.
	accountingRegistry := accountingSyncModule.NewRegistry(
		pennylaneProvider.New(pennylaneProvider.Config{
			BaseURL:      cfg.Accounting.Pennylane.BaseURL,
			ClientID:     cfg.Accounting.Pennylane.ClientID,
			ClientSecret: cfg.Accounting.Pennylane.ClientSecret,
			RedirectURI:  cfg.Accounting.Pennylane.RedirectURI,
		}),
	)
	accountingSyncService := accountingSyncModule.NewService(
		accountingSyncModule.NewRepository(selectedDB),
		accountingRegistry,
		helpers.NewSecretBox(config.AccountingEncryptionKeyEnvVar),
		log,
	)
	taskManager.AccountingSyncService = accountingSyncService
	taskManager.DeliverooService = deliverooService
	taskManager.UberEatsService = uberService
	taskManager.ReviewRequests = reviewRequestsService
	taskManager.LoyaltyMessages = loyaltyMessagesService
	taskManager.BookingGuarantees = bookingGuaranteeService
	// Alerte e-mail à l'équipe (docs/robustesse-alertes.md, A3).
	taskManager.OpsAlerts = tasksPkg.OpsAlertsConfig{Recipients: cfg.App.OpsAlertRecipients(), Env: os.Getenv("ENV")}
	if sender, ok := mailService.(tasksPkg.OpsAlertSender); ok {
		taskManager.OpsAlerts.Sender = sender
	} else {
		log.Warn("alerte équipe désactivée : le mailer ne sait pas envoyer d'alerte synchrone")
	}
	// IndexNow (docs/scannorder-seo.md) : actif seulement avec INDEXNOW_KEY et
	// SCANNORDER_BASE_URL en https.
	var indexNowClient *indexnow.Client
	if key := cfg.ScanNOrder.IndexNowKey; key != "" {
		c, err := indexnow.New(key, cfg.ScanNOrder.SNORedirectBaseURL)
		if err != nil {
			log.Error("IndexNow désactivé : configuration invalide", zap.Error(err))
		} else {
			indexNowClient = c
		}
	}
	if indexNowClient != nil {
		// Sans Redis, la date du dernier passage reste en mémoire (nil
		// explicite : un pointeur nil dans l'interface ne serait pas vu absent).
		var indexNowState scannorder.IndexNowState
		if redisClient != nil {
			indexNowState = redisClient
		}
		taskManager.IndexNow = scannorder.NewIndexNowNotifier(scannRepo, indexNowClient, indexNowState, cfg.ScanNOrder.SNORedirectBaseURL, log.Named("indexnow"))
	}
	accountingSyncH := accountingSyncModule.NewHandler(accountingSyncService, cfg.Accounting.ReturnURL)

	// Attestations individuelles de l'éditeur (conformité caisse lot F).
	// Interfaces nulles (et non pointeurs nuls typés) si R2 privé manque.
	var attestationStorage attestationsModule.Storage
	if r2PrivateClient != nil {
		attestationStorage = r2PrivateClient
	}
	attestationsH := attestationsModule.NewHandler(attestationsModule.NewService(selectedDB, cfg.Attestation, attestationStorage, mailService))

	// ============================================================
	//                      CRON JOBS
	// ============================================================

	SetupTasks(log, taskManager)

	// ============================================================
	//                      ROUTING
	// ============================================================

	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("OK"))
	})
	// Nom et version du logiciel attesté (conformité caisse lot F,
	// docs/versions-logiciel.md) : public, affiché par la caisse et le
	// back-office, repris sur l'attestation.
	r.Get("/version", func(w http.ResponseWriter, _ *http.Request) {
		models.SendJSON(w, http.StatusOK, "app", "version", map[string]string{
			"software":       version.Product,
			"version":        version.Version,
			"major_root":     version.MajorRoot(),
			"minor_versions": version.MinorPattern(),
		})
	})
	r.Route("/test", func(r chi.Router) {
		r.Get("/test-mailer", mailService.TriggerTestEmail)
		r.Get("/test-sms", smsService.TriggerTestSMS)
		r.Post("/notification", notificationH.SendTestNotification)

		r.Post("/deliveroo/brandID", deliverooHandler.SyncSiteBrandID)
		r.Post("/deliveroo/upload-menu", deliverooHandler.UploadTestMenu)
		r.Post("/deliveroo/unavailabilities", deliverooHandler.RunUnavailabilitiesScenario)
		r.Post("/deliveroo/9", deliverooHandler.HandleScenario9)
		r.Post("/deliveroo/10", deliverooHandler.HandleScenario10)
		r.Post("/deliveroo/11", deliverooHandler.HandleScenario11)
		r.Post("/deliveroo/12", deliverooHandler.HandleScenario12)
		r.Post("/deliveroo/13", deliverooHandler.HandleTriggerScenario13)
		r.Post("/deliveroo/14", deliverooHandler.HandleScenario14)
		r.Post("/deliveroo/15", deliverooHandler.HandleScenario15)
		r.Post("/deliveroo/16/{job_id}", deliverooHandler.HandleScenario16)
		r.Post("/deliveroo/17", deliverooHandler.HandleScenario17)
	})

	// Webhooks
	r.Route("/webhooks", func(r chi.Router) {
		r.Post("/uber-eats", uberWebhookHandler.HandleWebhook)
		r.Post("/deliveroo/orders", deliverooWebhookHandler.HandleOrdersWebhook)
		r.Post("/deliveroo/menu", deliverooMenuWebhookHandler.HandleMenuWebhook)
		r.Get("/deliveroo/menu", deliverooMenuWebhookHandler.HandleMenuWebhook)
		r.Post("/stripe", stripeWebhookHandler.HandleWebhook)
		r.Post("/brevo/sms-reply", brevoSMSReplyHandler.HandleWebhook)
		r.Post("/brevo/events", brevoEventsHandler.HandleWebhook)
	})

	// API externes
	r.Route("/external", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/routes", routeHandler.HandleGetRoute)
	})

	// --- V1 (LOT A Semaine 2 : self-onboarding) ---
	r.Route("/v1", func(r chi.Router) {
		// Public — self-onboarding cannot require a token that does not
		// exist yet. Idempotency-Key handling lives inside the handler
		// (internal/modules/signup/handler.go), not middleware.
		r.Post("/signup", signupH.Signup)

		// LOT A Semaine 3, Chantier 11 — public, IP-rate-limited inside the
		// service (see signup.Service.CreateContext). The pre-account tunnel
		// (Chantier 14) and the vitrine site call these before any account
		// exists, so — like /signup above — they cannot sit behind
		// authMiddleware.
		r.Route("/public", func(r chi.Router) {
			r.Post("/signup-context", signupH.CreateSignupContext)
			r.Get("/signup-context/{token}", signupH.GetSignupContext)
			r.Post("/companies/resolve", companiesH.Resolve)
			// LOT B chantier 2 : suggested_modules pour l'écran de sélection
			// de modules du tunnel d'inscription (chantier 4b) — avant tout
			// compte, comme le reste de ce groupe.
			r.Get("/presets/{code}/suggested-modules", presetsH.GetSuggestedModules)

			// Site vitrine, formulaire "demande de démo" (DemoForm.astro) —
			// aucun compte n'existe à ce stade, comme le reste de ce groupe.
			r.Get("/demo-request/slots", demorequestH.Slots)
			r.Post("/demo-request", demorequestH.Create)

			// Site vitrine, page Téléchargements : redirection vers l'APK de
			// la dernière version publique de chaque application (caisse,
			// borne, cds) — remplace les pages PHP de storage.welloresto.fr.
			r.Get("/apps/{app}/download", appreleasesH.Download)
		})

		r.Route("/auth", func(r chi.Router) {
			// Public — same reasoning: the whole point is to authenticate
			// without an existing session (chantier 7).
			r.Post("/google", googleAuthH.Authenticate)

			// Protected — chantier 8, self-service only (identity from the
			// token, never from the request body — see SetPasswordForGoogleAccount).
			r.With(authMiddleware).Post("/password/set", authH.SetPasswordForGoogleAccount)
			// Chantier 14 — the back-office calls this once per session to
			// decide whether to force the password-set screen.
			r.With(authMiddleware).Get("/password/needs-set", authH.NeedsPasswordSet)

			// Rattachement Google depuis les paramètres du compte — self-service,
			// identité issue du token (voir googleauth/link.go).
			r.With(authMiddleware).Get("/google/link", googleAuthH.LinkStatus)
			r.With(authMiddleware).Post("/google/link", googleAuthH.Link)
			r.With(authMiddleware).Delete("/google/link", googleAuthH.Unlink)
		})

		r.Route("/merchants/{id}/onboarding", func(r chi.Router) {
			r.Use(authMiddleware)
			r.Use(notSuspendedMiddleware)
			r.Get("/", onboardingH.GetOnboarding)
			// Owner-only (Service.SkipTask checks Rights.Admin) — LOT A
			// Semaine 3, Chantier 13.
			r.Post("/{code}/skip", onboardingH.SkipTask)
		})
	})

	// --- AUTH ---
	r.Route("/auth", func(r chi.Router) {
		r.Get("/login", authH.Login)
		r.Post("/login", authH.Login)
		r.Get("/mfa/fallback-sms", authH.FallbackSMS)
		r.Post("/send-verification", authH.SendVerification)
		r.Post("/verify", authH.VerifyCode)

		// Public: the caller has lost their password, so no token can be required.
		r.Post("/forgot-password", authH.ForgotPassword)
		r.Post("/reset-password", authH.ResetPassword)

		r.With(authMiddleware).Post("/pin", authH.AuthPIN)
		r.With(authMiddleware).Post("/pin/set", authH.SetPIN)
		r.With(authMiddleware, middleware.RequirePermission(permission.StaffManage)).Post("/pin/reset", authH.ResetPIN)
	})

	// --- USERS ---
	r.Route("/users", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/profile", usersH.GetProfile)           // used by: back-office
		r.Patch("/profile", usersH.UpdateProfile)      // used by: back-office
		r.Post("/profile/avatar", usersH.UploadAvatar) // used by: back-office
		r.Get("/notifications", usersH.GetNotifications)

		r.With(middleware.RequirePermission(permission.StaffManage)).Get("/", usersH.ListMerchantUsers)
		r.With(middleware.RequirePermission(permission.StaffManage)).Post("/", usersH.CreateUser)
		r.With(middleware.RequirePermission(permission.StaffManage)).Post("/create", usersH.CreateUser)
		r.With(middleware.RequirePermission(permission.StaffManage)).Get("/linkable-search", usersH.SearchLinkableUsers)
		r.With(middleware.RequirePermission(permission.StaffManage)).Get("/{id}", usersH.GetMerchantUser)
		r.With(middleware.RequirePermission(permission.StaffManage)).Post("/link-by-email", usersH.LinkMerchantUserByEmail)
		r.With(middleware.RequirePermission(permission.StaffManage)).Post("/{id}/merchant-link", usersH.LinkMerchantUser)
		r.With(middleware.RequirePermission(permission.StaffManage)).Get("/{id}/rights", usersH.GetMerchantUserRights)
		r.With(middleware.RequirePermission(permission.StaffManage)).Put("/{id}/rights", usersH.UpdateMerchantUserRights)
		r.With(middleware.RequirePermission(permission.StaffManage)).Get("/{id}/member", usersH.GetMerchantUserMember)
		r.With(middleware.RequirePermission(permission.StaffManage)).Patch("/{id}/member", usersH.PatchMerchantUserMember)
		r.With(middleware.RequirePermission(permission.StaffManage)).Put("/{id}/role", rolesH.SetUserRole)
		r.With(middleware.RequirePermission(permission.StaffManage)).Post("/{id}/force-reset-password", usersH.ForceResetPassword)
		r.With(middleware.RequirePermission(permission.StaffManage)).Delete("/{id}/merchant-link", usersH.UnlinkMerchantUser)

		r.Get("/{user_id}/location", usersH.GetUserLocation)
		r.Patch("/location", usersH.SetUserLocation)
		r.Patch("/reset-password", usersH.UpdatePassword)
	})

	// --- PERMISSIONS / ROLES (RBAC lot 6) ---
	r.Route("/permissions", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)
		r.Get("/", rolesH.ListPermissions)
	})

	r.Route("/me", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)
		r.Get("/permissions", rolesH.MyPermissions)
	})

	r.Route("/roles", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)
		r.Use(middleware.RequirePermission(permission.StaffManage))

		r.Get("/", rolesH.ListRoles)
		r.Post("/", rolesH.CreateRole)
		r.Get("/{id}", rolesH.GetRole)
		r.Patch("/{id}", rolesH.UpdateRole)
		r.Put("/{id}/permissions", rolesH.ReplacePermissions)
		r.Get("/{id}/members", rolesH.ListRoleMembers)
		r.Post("/{id}/archive", rolesH.ArchiveRole)
	})

	r.Route("/merchant", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)
		r.With(middleware.RequirePermission(permission.StaffManage)).Put("/default-role", rolesH.SetMerchantDefaultRole)

		// LOT B B2b-3 : source de données du bandeau "Mode configuration" —
		// aucune permission au-delà d'être connecté, lecture toujours
		// fraîche (voir billing.Repository.GetActivationStatus).
		r.Get("/activation-status", billingHandler.GetActivationStatus)
	})

	// --- STATS ---
	r.Route("/stats", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		// RBAC lot 8 : tuile de reporting sur la page d'accueil back-office —
		// le front doit traiter un 403 en masquant la tuile, pas en cassant
		// la page d'accueil (voir docs/RBAC_ROUTES.md).
		r.Route("/dashboard", func(r chi.Router) {
			r.With(middleware.RequirePermission(permission.ReportsSalesRead)).
				Get("/summary", statsH.GetDashboardSummary)
		})

		// RBAC lot 10 : ancre de garde pour pos.analytics — voir docs/decisions.md.
		r.With(middleware.RequirePermission(permission.POSAnalytics)).
			Get("/upsell", statsH.GetUpsellStats)
	})

	// --- ANALYTICS (docs/analytics, wello-back-office repo, PROMPT 03) ---
	// Guarded by reports.sales.read, not pos.analytics: TVA/payments data
	// under this same key is already served by /pos/reports/{tva,payments} —
	// gating the analytics tabs by a different key would be a second door to
	// the same numbers, i.e. an effective bypass of the existing right. See
	// docs/analytics/DROITS.md, wello-back-office repo, §6.2/6.3.
	// pos.analytics remains the front-end page-level gate only.
	if analyticsH != nil {
		// PROMPT 24 Phase 1: the accessible-establishments list is gated by
		// pos.analytics itself, not reports.sales.read like the rest of this
		// group below — it names exactly the scope pos.analytics grants
		// (Repository.ResolveAccessibleMerchants), not a sales figure.
		r.Route("/analytics/merchants", func(r chi.Router) {
			r.Use(authMiddleware)
			r.Use(notSuspendedMiddleware)
			r.Use(middleware.RequirePermission(permission.POSAnalytics))

			r.Get("/", analyticsH.GetAccessibleMerchants)
		})

		// One single /analytics subrouter, permission set per route. The
		// nominative sub-routes (cancellations/by-staff, clients/top,
		// upsell/by-staff) must NOT be mounted as separate
		// r.Route("/analytics/cancellations", ...) blocks: chi's Mount also
		// claims the exact "/analytics/cancellations" path for the sub-router,
		// which only knows "/by-staff" -> POST /analytics/cancellations (and
		// /clients, /upsell) answered "404 page not found".
		r.Route("/analytics", func(r chi.Router) {
			r.Use(authMiddleware)
			r.Use(notSuspendedMiddleware)

			salesRead := middleware.RequirePermission(permission.ReportsSalesRead)
			r.With(salesRead).Post("/revenue", analyticsH.GetRevenue)
			r.With(salesRead).Post("/orders", analyticsH.GetOrders)
			r.With(salesRead).Post("/payments", analyticsH.GetPayments)
			r.With(salesRead).Post("/vat", analyticsH.GetVAT)
			r.With(salesRead).Post("/cancellations", analyticsH.GetCancellations)
			r.With(salesRead).Post("/products", analyticsH.GetProducts)
			r.With(salesRead).Post("/options", analyticsH.GetOptions)
			r.With(salesRead).Post("/clients", analyticsH.GetClients)
			r.With(salesRead).Post("/upsell", analyticsH.GetUpsell)
			r.With(salesRead).Post("/discounts", analyticsH.GetDiscounts)
			r.With(salesRead).Post("/scannorder", analyticsH.GetScanNOrder)
			r.With(salesRead).Post("/kiosk", analyticsH.GetKiosk)
			// Onglet Réservation (lot F, docs/reservation-widget.md §7.3).
			r.With(salesRead).Post("/bookings", analyticsH.GetBookings)

			// PROMPT 10 / 18 / 19: nominative rankings are gated by their own
			// key ALONE, not reports.sales.read + that key (hence per-route
			// .With rather than a group-level r.Use). See
			// docs/analytics/DROITS.md §6, wello-back-office repo. A 403 on any
			// of them must hide the block on the frontend, never break the tab.
			// - Annulations / Vente additionnelle: per-server ranking ->
			//   reports.staff_performance.read.
			// - Clients: Top Clients (name, valeur vie, dernière visite, panier
			//   moyen) -> customers.manage, the existing is_sensitive key of the
			//   customers module, not a new key.
			r.With(middleware.RequirePermission(permission.ReportsStaffPerformanceRead)).Post("/cancellations/by-staff", analyticsH.GetCancellationsByStaff)
			r.With(middleware.RequirePermission(permission.CustomersManage)).Post("/clients/top", analyticsH.GetClientsTop)
			r.With(middleware.RequirePermission(permission.ReportsStaffPerformanceRead)).Post("/upsell/by-staff", analyticsH.GetUpsellByStaff)
		})
	}

	// --- POS ---
	r.Route("/pos", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.With(middleware.RequirePermission(permission.SettingsManage)).Post("/create", posH.CreateMerchant)
		r.With(middleware.RequirePermission(permission.StaffManage)).Post("/link-user", posH.LinkUser)
		r.Get("/status", posH.GetPOSStatus)
		r.With(middleware.RequirePermission(permission.POSStatusManage)).Patch("/status", posH.UpdatePOSStatus)

		r.Get("/deletion_reasons/{object}", posH.GetDeletionReasons)
		r.Get("/delivery_men", posH.GetDeliveryMen)
		r.Get("/users", posH.GetDeliveryMen)
		r.Get("/tva_rates", posH.GetTVARates)

		r.Route("/settings", func(r chi.Router) {
			r.Get("/", posH.GetSettings) // used by: back-office
			// Réglages de tout l'établissement (back-office Paramètres et popup
			// « Formulaire client » du POS, tous deux réservés à settings.manage
			// côté client) : sans ce garde, n'importe quel compte connecté
			// pouvait les modifier via l'API.
			r.With(middleware.RequirePermission(permission.SettingsManage)).
				Patch("/", posH.UpdateMerchantSettings) // used by: back-office, POS
			r.Post("/logo", posH.UploadMerchantLogo)  // used by: back-office
			r.Get("/holidays", posH.ListPlanningHolidays)
			r.Patch("/holidays/{date}", posH.PatchPlanningHolidayOverride)
			r.Delete("/holidays/{date}", posH.DeletePlanningHolidayOverride)
			r.Get("/vacations", posH.ListPlanningVacationPeriods)
			r.Post("/vacations", posH.CreatePlanningVacationPeriod)
			r.Patch("/vacations/{id}", posH.UpdatePlanningVacationPeriod)
			r.Delete("/vacations/{id}", posH.DeletePlanningVacationPeriod)
			r.Post("/hours_of_operations", posH.CreateHourOfOperation)
			r.Patch("/hours_of_operations/{hour_id}", posH.UpdateHourOfOperation)
			r.Delete("/hours_of_operations/{hour_id}", posH.DeleteHourOfOperation)
			// Horaires de livraison ScanNOrder (module scannorder, ignorés par le POS).
			r.Get("/delivery_hours", scannHandler.GetDeliveryHours)
			r.With(middleware.RequirePermission(permission.SettingsManage)).Put("/delivery_hours", scannHandler.ReplaceDeliveryHours)
			// SMS au client quand le livreur part (livraison premium).
			r.Get("/delivery_sms", deliverySMSHandler.Get)
			r.With(middleware.RequirePermission(permission.SettingsManage)).Put("/delivery_sms", deliverySMSHandler.Save)

			r.Patch("/scannorder", posH.ToggleScanNOrder)
			r.Patch("/production_paid_only", posH.ToggleProductionPaidOnly)
			r.Patch("/safety_stock", posH.ToggleSafetyStockActive)
		})

		r.Get("/payments/tr/check/{tr_code}", posH.CheckTR)

		// RBAC lot 8 : rapports de vente — reports.sales.read.
		r.Route("/reports", func(r chi.Router) {
			r.Use(middleware.RequirePermission(permission.ReportsSalesRead))

			r.Post("/tva", posReportsHandler.GetTVAReport)
			r.Post("/payments", posReportsHandler.GetPaymentsReport)
			r.Post("/tva/export", posReportsHandler.ExportTVAReport)
			r.Post("/payments/export", posReportsHandler.ExportPaymentsReport)
		})

		r.Route("/accounting", func(r chi.Router) {
			r.Post("/export", posAccountingHandler.ExportAccounting)
			r.Get("/export-options", posAccountingHandler.ExportOptions)
			r.Get("/exports", posAccountingHandler.ListAccountingExports)
			r.Get("/exports/{export_id}/download", posAccountingHandler.AccountingExportDownload)
		})
	})

	// --- SCANNORDER ---
	r.Route("/scannorder", func(r chi.Router) {
		r.Get("/franchises/{franchise_slug}", scannHandler.GetFranchise)
		// Mesure d'audience anonyme (hub et pages restaurant), par lots. Deux
		// seuils : un filet global sur l'adresse de connexion (celle du proxy de
		// l'hébergeur) et un seuil par visiteur ; voir scannorder.AudienceClientKey.
		r.With(
			httprate.LimitByIP(scannorder.AudienceGlobalPerMinute, 1*time.Minute),
			httprate.LimitBy(scannorder.AudienceClientPerMinute, 1*time.Minute, scannorder.AudienceClientKey),
		).Post("/events", scannHandler.RecordEvents)
		r.Get("/sitemap", scannHandler.GetSitemap)

		// Lien « ne plus recevoir » des demandes d'avis (page ScanNOrder
		// /desinscription/avis/{token}) : public, jeton aléatoire.
		reviewOptOut := httprate.LimitBy(30, 1*time.Minute, reviewRequestsModule.ClientKey)
		r.With(reviewOptOut).Get("/review-requests/{token}", reviewRequestsH.GetInfo)
		r.With(reviewOptOut).Post("/review-requests/{token}/opt-out", reviewRequestsH.OptOut)
		r.With(reviewOptOut).Post("/review-requests/{token}/opt-in", reviewRequestsH.OptIn)

		// Lien « ne plus recevoir » des messages de fidélité (page ScanNOrder
		// /stop/{token}) : public, jeton aléatoire.
		loyaltyOptOut := httprate.LimitBy(30, 1*time.Minute, loyaltyMessagesModule.ClientKey)
		r.With(loyaltyOptOut).Get("/loyalty-messages/{token}", loyaltyMessagesH.GetInfo)
		r.With(loyaltyOptOut).Post("/loyalty-messages/{token}/opt-out", loyaltyMessagesH.OptOut)
		r.With(loyaltyOptOut).Post("/loyalty-messages/{token}/opt-in", loyaltyMessagesH.OptIn)

		// Seuils par visiteur et par établissement, larges (voir
		// scannorder.MerchantClientKey et les constantes ScanNOrder*PerMinute).
		// Un compteur par groupe : lectures, calculs, écritures.
		reads := httprate.LimitBy(scannorder.ScanNOrderReadsPerMinute, 1*time.Minute, scannorder.MerchantClientKey)
		compute := httprate.LimitBy(scannorder.ScanNOrderComputePerMinute, 1*time.Minute, scannorder.MerchantClientKey)
		writes := httprate.LimitBy(scannorder.ScanNOrderWritesPerMinute, 1*time.Minute, scannorder.MerchantClientKey)

		r.With(reads).Get("/{merchant_slug}", scannHandler.GetMerchant)
		r.With(reads).Get("/{merchant_slug}/slots", scannHandler.GetSlots)

		r.With(reads).Get("/{merchant_slug}/menu", scannHandler.GetMenu)
		r.With(reads).Get("/{merchant_slug}/loyalty_programs", scannHandler.GetLoyaltyPrograms)
		r.With(reads).Get("/{merchant_slug}/discounts", scannHandler.GetDiscounts)

		r.With(reads).Get("/{merchant_slug}/upsell", scannHandler.GetUpsell) // deprecated, see handler comment
		r.With(compute).Post("/{merchant_slug}/upsell", scannHandler.PostUpsellSNO)
		r.With(compute).Post("/{merchant_slug}/pricing", scannHandler.GetPricingSNO)
		r.With(compute).Post("/{merchant_slug}/delivery/check", scannHandler.CheckDeliveryZone)
		// Progression fidélité du client reconnu par son téléphone (carte).
		r.With(compute).Post("/{merchant_slug}/loyalty/progress", scannHandler.GetLoyaltyProgress)

		r.With(writes).Post("/{merchant_slug}/orders", scannHandler.CreateOrderSNO)
		r.With(reads).Get("/{merchant_slug}/orders/{order_id}", scannHandler.GetOrderSNO)
		r.With(reads).Get("/{merchant_slug}/products/{product_id}", scannHandler.GetProduct)

		r.With(writes).Delete("/{merchant_slug}/orders/{order_id}", scannHandler.CancelOrderSNO)

		// Commande à table : note de la table et appels (serveur, addition).
		r.With(reads).Get("/{merchant_slug}/table", scannHandler.GetTableNote)
		r.With(writes).Post("/{merchant_slug}/table/calls", scannHandler.CallTable)
		// Règlement de l'addition : une part = une session Stripe Checkout.
		r.With(writes).Post("/{merchant_slug}/table/payments", scannHandler.CreateTablePayment)
		r.With(writes).Post("/{merchant_slug}/table/payments/{token}/cancel", scannHandler.CancelTablePayment)
	})

	// --- ACCOUNTING ---
	// RBAC lot 8 : rapports financiers — reports.financial.read.
	r.Route("/accounting", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)
		r.Use(middleware.RequirePermission(permission.ReportsFinancialRead))

		r.Post("/vat/calculate", posAccountingHandler.CalculateVAT)
		r.Post("/vat/export-csv", posAccountingHandler.ExportVATCSV)
		r.Post("/registers/export-pdf", posAccountingHandler.ExportRegistersPDF)
		r.Post("/registers/{register_id}/export-pdf", posAccountingHandler.ExportRegisterPDF)

		// Archives fiscales (conformité caisse lot D) : liste, lien signé tracé
		// au journal d'audit, génération à la demande d'une période close.
		r.Get("/fiscal-archives", posAccountingHandler.ListFiscalArchives)
		r.Post("/fiscal-archives", posAccountingHandler.GenerateFiscalArchive)
		r.Get("/fiscal-archives/{archive_id}/download", posAccountingHandler.FiscalArchiveDownload)
		// Contrôle d'intégrité des données fiscales (lot E), lecture seule.
		r.Post("/fiscal-integrity", posAccountingHandler.VerifyFiscalIntegrity)
		// Attestations individuelles de l'éditeur (lot F) : la génération
		// (signature du volet 2 au nom de l'établissement) exige en plus le
		// droit de gérer l'établissement.
		r.Get("/attestations", attestationsH.Overview)
		r.With(middleware.RequirePermission(permission.SettingsManage)).Post("/attestations", attestationsH.Generate)
		r.Get("/attestations/{attestation_id}/download", attestationsH.Download)
		r.Post("/attestations/{attestation_id}/email", attestationsH.Email)
		// Justificatifs de versement (relevé + facture de commission de chaque
		// payout) : liste et liens signés d'une heure.
		r.Get("/payouts", payoutsH.List)
		r.Get("/payouts/{payout_id}/download", payoutsH.Download)
		// Facture de commission mensuelle et récapitulatif du mois.
		r.Get("/commission-invoices", payoutsH.ListInvoices)
		r.Get("/commission-invoices/{number}/{kind}/download", payoutsH.DownloadInvoice)
	})

	// --- STOCKS ---
	r.Route("/stocks", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/barcode/{barcode}", stocksH.GetBarcodeInfo)
		r.Post("/barcode/create", stocksH.CreateBarcode)
		r.Delete("/barcode/{barcode}", stocksH.DeleteBarcode)

		r.Post("/barcodes/scan", stocksH.AddStockBarcode)
		r.Patch("/loss", stocksH.SetStockLoss)
		r.Get("/products", stocksH.GetStockProducts)

		//// New endpoints, previous were probably never used and can be deleted after some time (today is 2026/04/26)
		r.Get("/components/list", stocksH.GetComponentsList)
		// RBAC lot 8 : add/remove/loss sur un composant est la CORRECTION de
		// stock ; les lectures ci-dessus restent libres à dessein (arbitrage
		// tranché : gager GET /stocks/* aurait reproduit l'anti-pattern
		// *.manage-sur-consultation que ce lot corrige par ailleurs — voir
		// docs/decisions.md).
		r.With(middleware.RequirePermission(permission.InventoryManage)).
			Put("/components/{component_id}", stocksH.RecordComponentMovement)
		r.Get("/movements", stocksH.GetMovements)
	})

	// --- DEVICES ---
	r.Route("/device", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Post("/token", authH.SaveDeviceToken)
		r.With(middleware.RequirePermission(permission.SettingsManage)).
			Get("/versions", authH.ListDeviceVersions)
	})

	// --- APP VERSION ---
	r.Route("/app", func(r chi.Router) {
		r.Post("/version/check", authH.CheckAppVersion)
	})

	// --- UPLOADS ---
	r.Route("/uploads", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Post("/haccp", haccpH.UploadHACCP)
	})

	// --- BANQUE D'IMAGES --- (docs/banque-images.md)
	// Lecture seule pour le back-office : la banque est commune à tous les
	// établissements et alimentée par cmd/image_bank_import. Choisir une image
	// passe par les endpoints d'upload existants (corps JSON {"image_url"}).
	r.Route("/image-bank", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/", imageBankH.List)
		r.Get("/categories", imageBankH.Categories)
		r.Get("/mine", imageBankH.Mine)
	})

	// --- MENU ---
	r.Route("/menu", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/", menuH.GetMenu)
		r.Get("/translation-langs", menuH.GetTranslationLanguages)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/translation-langs", menuH.PatchTranslationLanguages)

		r.Get("/products", menuH.GetAllProducts) // used by: back-office
		r.Get("/products/allergens/poster.pdf", menuH.GetAllergensPosterPDF)

		// --- Import de produits en masse ---
		// Toutes les routes de modification du menu sont protégées par permission.CatalogManage.
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/import/preview", menuImportH.PreviewImport)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/import/commit", menuImportH.CommitImport)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Get("/import/template", menuImportH.DownloadImportTemplate)
		// Porte "autre établissement" : la vérification que l'appelant a
		// effectivement accès au marchand source (menu.ErrSourceMerchantNotFound)
		// est un contrôle explicite dans le service, distinct de ce garde de
		// permission qui ne porte que sur le marchand courant — voir
		// import_merchant_service.go.
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/import/preview-from-merchant", menuImportH.PreviewImportFromMerchant)
		// Porte IA : lecture de carte par photo. La preview (GET /import/ai/{id},
		// une fois les photos lues) se valide par POST /import/commit ci-dessus.
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/import/ai", menuAIImportH.StartAIImport)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Get("/import/ai/{id}", menuAIImportH.GetAIDraft)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/import/ai/{id}/retry", menuAIImportH.RetryAIDraft)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Get("/import/drafts", menuAIImportH.ListAIDrafts)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Delete("/import/drafts/{id}", menuAIImportH.AbandonAIDraft)

		r.Get("/components", menuH.GetAllComponents)            // used by: back-office
		r.Get("/components/{component_id}", menuH.GetComponent) // used by: back-office

		r.Patch("/component/{component_id}/status", menuH.SetComponentStatus)

		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/components/{component_id}", menuH.UpdateComponent) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Delete("/components/{component_id}", menuH.DeleteComponent) // used by: back-office

		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/display-orders", menuH.UpdateDisplayOrder) // used by: back-office

		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/products/categories/{category_id}", menuH.UpdateProductCategory)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/products/categories/{category_id}/availability", menuH.SetProductCategoryAvailability)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Put("/products/categories/{category_id}/image", menuH.UploadProductCategoryImage)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Delete("/products/categories/{category_id}/image", menuH.DeleteProductCategoryImage)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/products/categories/{category_id}/bulk-assign", menuH.BulkAssignProductsToCategory) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Delete("/products/categories/{category_id}", menuH.DeleteProductCategory)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/products/{product_id}/marketing-category", menuH.AssignProductMarketingCategory)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Delete("/products/{product_id}/marketing-category", menuH.UnassignProductMarketingCategory)

		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/products", menuH.CreateProduct) // used by: back-office
		r.Get("/products/{product_id}", menuH.GetProduct)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/products/{product_id}", menuH.UpdateProduct)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/products/{product_id}/attributes", menuH.UpdateProductAttributes)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Put("/products/{product_id}/image", menuH.UploadProductImage)
		r.Patch("/products/{product_id}/status", menuH.SetProductStatus)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/products/{product_id}/availability", menuH.SetProductAvailability) // obsolet ?
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Delete("/products/{product_id}", menuH.DeleteProduct)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Put("/products/{product_id}/allergens", menuH.SyncProductAllergens)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Put("/products/{product_id}/tags", menuH.SyncProductTags)

		r.Get("/attributes", menuH.GetAttributes)
		r.Get("/attributes/{attribute_id}", menuH.GetAttribute) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/attributes", menuH.CreateAttribute) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/attributes/{attribute_id}", menuH.UpdateAttribute)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Delete("/attributes/{attribute_id}", menuH.DeleteAttribute)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Put("/attribute_options/{option_id}/image", menuH.UploadAttributeOptionImage)
		r.Get("/units_of_measures", menuH.GetUnitsOfMeasures)

		r.Route("/tags", func(r chi.Router) {
			r.Get("/", tagsH.ListTags)
			r.With(middleware.RequirePermission(permission.CatalogManage)).
				Post("/create", tagsH.CreateTag)
			r.With(middleware.RequirePermission(permission.CatalogManage)).
				Patch("/display-order", tagsH.UpdateTagsDisplayOrder)
			r.With(middleware.RequirePermission(permission.CatalogManage)).
				Patch("/{tag_id}/bulk_assign", menuH.BulkAssignProductsToTag)
			r.With(middleware.RequirePermission(permission.CatalogManage)).
				Patch("/{tag_id}", tagsH.UpdateTag)
			r.With(middleware.RequirePermission(permission.CatalogManage)).
				Delete("/{tag_id}", tagsH.DeleteTag)
		})

		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/products/bulk", menuH.BulkUpdateProductPrices) // used by: back-office

		// --- Édition de groupe du back-office ---
		// Déclarées avant /products/{product_id} : chi donne la priorité aux
		// segments statiques, mais les garder groupées ici évite toute
		// ambiguïté de lecture avec la route paramétrée.
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/products/bulk/status", menuH.BulkSetProductsStatus) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/products/bulk/attributes", menuH.BulkSetProductsAttributes) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/products/bulk/components", menuH.BulkSetProductsComponents) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/products/composition/ai/preview", menuCompositionAIH.PreviewCompositions) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/products/composition/ai/apply", menuCompositionAIH.ApplyCompositions) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/products/bulk/delete", menuH.BulkDeleteProducts) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/products/bulk/duplicate", menuH.BulkDuplicateProducts) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/products/bulk/tags", menuH.BulkSetProductsTags) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/products/bulk/tva", menuH.BulkSetProductsTva) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/products/bulk/availability", menuH.BulkSetProductsAvailability) // used by: back-office

		// --- Bulk assign (additive) ---
		r.Route("/bulk", func(r chi.Router) {
			r.With(middleware.RequirePermission(permission.CatalogManage)).
				Post("/allergens/assign", menuH.BulkAssignAllergen)
			r.With(middleware.RequirePermission(permission.CatalogManage)).
				Post("/tags/assign", menuH.BulkAssignTag)
			r.With(middleware.RequirePermission(permission.CatalogManage)).
				Post("/attributes/assign", menuH.BulkAssignAttribute)
			r.With(middleware.RequirePermission(permission.CatalogManage)).
				Post("/components/assign", menuH.BulkAddComponentToProducts)
		})

		// --- Plateformes externes ---
		r.Get("/deliveroo", menuH.GetDeliverooMenu)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/deliveroo/sync", menuH.SyncDeliverooMenu) // used by: back-office
		r.Get("/uber-eats", menuH.GetUberEatsMenu)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/uber-eats/sync", menuH.SyncUberEatsMenu) // used by: back-office

		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/products/categories", menuH.CreateProductCategory) // used by: back-office
		r.Get("/marketing-categories", menuH.GetMarketingCategories) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/marketing-categories", menuH.CreateMarketingCategory) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/marketing-categories/display-order", menuH.UpdateMarketingCategoriesDisplayOrder) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/marketing-categories/{category_id}", menuH.UpdateMarketingCategory) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Put("/marketing-categories/{category_id}/image", menuH.UploadMarketingCategoryImage)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Delete("/marketing-categories/{category_id}/image", menuH.DeleteMarketingCategoryImage)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Delete("/marketing-categories/{category_id}", menuH.DeleteMarketingCategory) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/marketing-categories/{category_id}/bulk-assign", menuH.BulkAssignProductsToMarketingCategory) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/components", menuH.CreateComponent) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/components/categories", menuH.CreateComponentCategory) // used by: back-office
		// display-order avant {category_id} : chi priorise le segment statique,
		// même disposition que /marketing-categories ci-dessus
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/components/categories/display-order", menuH.UpdateComponentCategoriesDisplayOrder) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/components/categories/{category_id}", menuH.UpdateComponentCategory) // used by: back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Delete("/components/categories/{category_id}", menuH.DeleteComponentCategory) // used by: back-office

		// --- Discounts/Promotions ---
		r.Get("/discounts", discountsH.ListActiveDiscounts)
		r.Get("/discounts/all", discountsH.ListAllDiscounts) // for back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/discounts", discountsH.CreateDiscount) // for back-office
		r.Get("/discounts/{discount_id}", discountsH.GetDiscount) // for back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/discounts/{discount_id}", discountsH.UpdateDiscount) // for back-office
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Delete("/discounts/{discount_id}", discountsH.DeleteDiscount) // for back-office

		// --- Availabilities/Schedules ---
		r.Get("/availabilities", availabilitiesH.GetAvailabilities)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Post("/availabilities", availabilitiesH.CreateAvailability)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Patch("/availabilities/{id}", availabilitiesH.UpdateAvailability)
		r.With(middleware.RequirePermission(permission.CatalogManage)).
			Delete("/availabilities/{id}", availabilitiesH.DeleteAvailability)
		r.Get("/availabilities/check", availabilitiesH.CheckProductAvailability)
	})

	// --- HACCP ---
	r.Route("/haccp", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/settings", haccpH.GetSettings)
		// RBAC lot 8 (suite) : haccp.manage regarde ici — CONFIGURATION des
		// seuils/paramètres du module, pas la saisie quotidienne (relevés,
		// nettoyages, traçabilité) qui reste libre juste en dessous.
		r.With(middleware.RequirePermission(permission.HACCPManage)).
			Put("/settings", haccpH.PutSettings)
		r.Get("/hub", haccpH.GetHub)

		// Rappels de relevé des températures : préférence de l'utilisateur
		// connecté + instants à programmer en notifications locales.
		r.Get("/temperature-reminders", haccpH.GetTemperatureReminders)
		r.Put("/temperature-reminders", haccpH.PutTemperatureReminders)

		r.Get("/activities", haccpH.GetActivities)

		r.Get("/temperature-zones", haccpH.GetTemperatureZones)
		r.Get("/corrective-actions", haccpH.GetCorrectiveActions)
		r.Post("/temperature-zones", haccpH.CreateTemperatureZone)
		r.Patch("/temperature-zones/{id}", haccpH.ReplaceTemperatureZone)
		r.Delete("/temperature-zones/{id}", haccpH.DeleteTemperatureZone)

		r.Get("/temperature-readings", haccpH.GetTemperatureReadings)
		r.Post("/temperature-readings/batch", haccpH.CreateTemperatureReadingsBatch)
		r.Get("/temperature-sessions/{id}", haccpH.GetTemperatureSession)

		r.Get("/cleaning-zones", haccpH.GetCleaningZones)
		r.Post("/cleaning-zones", haccpH.CreateCleaningZone)
		r.Patch("/cleaning-zones/{id}", haccpH.UpdateCleaningZone)
		r.Delete("/cleaning-zones/{id}", haccpH.DeleteCleaningZone)

		r.Get("/cleaning-surfaces", haccpH.GetCleaningSurfaces)
		r.Post("/cleaning-surfaces", haccpH.CreateCleaningSurface)
		r.Patch("/cleaning-surfaces/{id}", haccpH.UpdateCleaningSurface)
		r.Delete("/cleaning-surfaces/{id}", haccpH.DeleteCleaningSurface)

		r.Get("/cleaning-sessions", haccpH.GetCleaningSessions)
		r.Get("/cleaning-sessions/{id}", haccpH.GetCleaningSession)
		r.Post("/cleaning-sessions", haccpH.CreateCleaningSession)

		r.Post("/goods-receipts", haccpH.CreateGoodsReceipt)

		r.Get("/components", haccpH.GetHaccpComponents)
		// haccp.manage et non catalog.manage : seules les informations de
		// conservation de l'ingrédient changent (étiquettes DLC). Les produits
		// et le reste de la fiche ingrédient restent sous catalog.manage.
		r.With(middleware.RequirePermission(permission.HACCPManage)).
			Put("/components/{id}/conservation", haccpH.UpdateComponentConservation)

		// --- Traçabilité HACCP (photos + commentaire) ---
		// La garde haccp.manage posée ici en juillet 2026 est retirée (RBAC
		// lot 8, 2026-08-27) : la traçabilité est une SAISIE opérationnelle
		// quotidienne (réception de marchandise tracée), au même titre que
		// les autres relevés HACCP juste au-dessus (température, nettoyage) —
		// tous libres. Motif d'origine et confirmation de sa mise à l'écart :
		// voir docs/decisions.md.
		r.Route("/traceability", func(r chi.Router) {
			r.Post("/", haccpH.CreateTraceabilityRecord)
			r.Get("/", haccpH.GetTraceabilityRecords)
			r.Get("/{id}", haccpH.GetTraceabilityRecord)
		})
	})

	// --- PLANNING ---
	r.Route("/planning/me", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/time-entries", planningH.ListCurrentUserTimeEntries)
		r.Get("/time-entries/current", planningH.GetCurrentUserTimeEntry)
		r.Post("/time-entries/start", planningH.StartCurrentUserTimeEntry)
		r.Post("/time-entries/stop", planningH.StopCurrentUserTimeEntry)
		r.Get("/team-week", planningH.ListCurrentUserTeamWeekShifts)
		r.Get("/leave-requests", planningH.ListCurrentUserLeaveRequests)
		r.Post("/leave-requests", planningH.CreateCurrentUserLeaveRequest)
		r.Get("/shift-swap-requests", planningH.ListCurrentUserShiftSwapRequests)
		r.Post("/shift-swap-requests", planningH.CreateCurrentUserShiftSwapRequest)
		r.Post("/shift-swap-requests/{id}/accept", planningH.AcceptPlanningShiftSwapRequest)
		r.Post("/shift-swap-requests/{id}/reject", planningH.RejectPlanningShiftSwapRequest)
	})

	r.Route("/planning", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		// Référentiels non sensibles (labels/couleurs, pas de donnée RH ou
		// salariale — vérifié dans le code Go) : libres, authentifiées
		// seulement. RBAC lot 8 (audit lot 7 §4.3) : elles étaient gardées par
		// staff.schedule.manage uniquement parce qu'elles vivaient dans le
		// même groupe chi que le reste de /planning, pas par choix —
		// CONSULTATION, pas CONFIGURATION.
		r.Get("/contract-types", planningH.ListContractTypes)
		r.Get("/attendance-sources", planningH.ListAttendanceSources)
		r.Get("/event-types", planningH.ListPlanningEventTypes)
		r.Get("/positions", planningH.ListEmployeePositions)

		r.Group(func(r chi.Router) {
			r.Use(middleware.RequirePermission(permission.StaffScheduleManage))

			r.Get("/settings", planningH.GetSettings)
			r.Put("/settings", planningH.UpdateSettings)

			r.Post("/positions", planningH.CreateEmployeePosition)
			r.Get("/positions/{id}", planningH.GetEmployeePosition)
			r.Patch("/positions/{id}", planningH.UpdateEmployeePosition)
			r.Delete("/positions/{id}", planningH.DeleteEmployeePosition)
			r.Get("/shift-templates", planningH.ListShiftTemplates)
			r.Post("/shift-templates", planningH.CreateShiftTemplate)
			r.Patch("/shift-templates/{id}", planningH.UpdateShiftTemplate)
			r.Delete("/shift-templates/{id}", planningH.DeleteShiftTemplate)
			r.Get("/week-templates", planningH.ListWeekTemplates)
			r.Get("/week-templates/{id}", planningH.GetWeekTemplate)
			r.Post("/week-templates", planningH.CreateWeekTemplate)
			r.Post("/week-templates/from-week", planningH.CreateWeekTemplateFromWeek)
			r.Post("/week-templates/{id}/preview", planningH.PreviewWeekTemplateInstantiation)
			r.Post("/week-templates/{id}/instantiate", planningH.InstantiateWeekTemplate)
			r.Patch("/week-templates/{id}", planningH.UpdateWeekTemplate)
			r.Delete("/week-templates/{id}", planningH.DeleteWeekTemplate)

			r.Get("/employees", planningH.ListEmployees)
			r.Post("/employees", planningH.CreateEmployee)
			r.Patch("/employees/display-order", planningH.UpdateEmployeesDisplayOrder)
			r.Get("/employees/{id}", planningH.GetEmployee)
			r.Patch("/employees/{id}", planningH.UpdateEmployee)
			r.Delete("/employees/{id}", planningH.DeleteEmployee)
			r.Post("/employees/{id}/user-link", planningH.LinkEmployeeUser)
			r.Delete("/employees/{id}/user-link", planningH.UnlinkEmployeeUser)
			r.Get("/employees/{id}/documents", planningH.ListEmployeeDocuments)
			r.Post("/employees/{id}/documents", planningH.CreateEmployeeDocument)
			r.Get("/employees/{id}/time-entries", planningH.ListEmployeeTimeEntries)
			r.Get("/employees/{id}/time-entries/current", planningH.GetCurrentEmployeeTimeEntry)
			r.Post("/employees/{id}/time-entries", planningH.CreateEmployeeTimeEntry)
			r.Patch("/employees/{id}/time-entries/{entry_id}", planningH.UpdateEmployeeTimeEntry)
			r.Delete("/employees/{id}/time-entries/{entry_id}", planningH.DeleteEmployeeTimeEntry)
			r.Post("/employees/{id}/time-entries/start", planningH.StartEmployeeTimeEntry)
			r.Post("/employees/{id}/time-entries/stop", planningH.StopEmployeeTimeEntry)
			r.Route("/uploads", func(r chi.Router) {
				r.Post("/employee-documents", planningH.UploadEmployeeDocument)
			})
			r.Get("/employees/{id}/documents/{document_id}/download", planningH.GetEmployeeDocumentDownloadURL)
			r.Delete("/employees/{id}/documents/{document_id}", planningH.DeleteEmployeeDocument)

			r.Get("/weeks", planningH.ListPlanningWeeks)
			r.Post("/weeks", planningH.CreatePlanningWeek)
			r.Get("/weeks/{id}", planningH.GetPlanningWeek)
			r.Patch("/weeks/{id}", planningH.UpdatePlanningWeek)
			r.Delete("/weeks/{id}", planningH.DeletePlanningWeek)
			r.Post("/weeks/{id}/publish", planningH.PublishPlanningWeek)
			r.Post("/weeks/{id}/unpublish", planningH.UnpublishPlanningWeek)
			r.Get("/weeks/{id}/shifts", planningH.ListPlanningShifts)
			r.Post("/weeks/{id}/shifts", planningH.CreatePlanningShift)
			r.Get("/shifts", planningH.ListPlanningShiftsByDateRange)
			r.Get("/shifts/{id}", planningH.GetPlanningShift)
			r.Patch("/shifts/{id}", planningH.UpdatePlanningShift)
			r.Delete("/shifts/{id}", planningH.DeletePlanningShift)

			r.Get("/day-comments", planningH.ListPlanningDayComments)
			r.Put("/day-comments/{date}", planningH.UpsertPlanningDayComment)
			r.Delete("/day-comments/{date}", planningH.DeletePlanningDayComment)

			r.Get("/leave-requests", planningH.ListPlanningLeaveRequests)
			r.Post("/leave-requests", planningH.CreatePlanningLeaveRequest)
			r.Get("/leave-requests/{id}", planningH.GetPlanningLeaveRequest)
			r.Get("/leave-requests/{id}/conflicting-shifts", planningH.ListPlanningLeaveRequestConflictingShifts)
			r.Patch("/leave-requests/{id}", planningH.UpdatePlanningLeaveRequest)
			r.Delete("/leave-requests/{id}", planningH.DeletePlanningLeaveRequest)

			r.Get("/shift-swap-requests", planningH.ListPlanningShiftSwapRequests)
			r.Post("/shift-swap-requests", planningH.CreatePlanningShiftSwapRequest)
			r.Get("/shift-swap-requests/{id}", planningH.GetPlanningShiftSwapRequest)
			r.Patch("/shift-swap-requests/{id}", planningH.UpdatePlanningShiftSwapRequest)
			r.Delete("/shift-swap-requests/{id}", planningH.DeletePlanningShiftSwapRequest)

			r.Put("/revenue-forecast", planningH.UpsertRevenueForecasts)
		})

		// RBAC lot 8 : coût de la main d'œuvre vs CA est un rapport financier,
		// pas un geste d'encadrement du planning — reports.financial.read
		// remplace staff.schedule.manage ici (voir docs/RBAC_CLIENTS.md §5 et
		// docs/decisions.md).
		r.With(middleware.RequirePermission(permission.ReportsFinancialRead)).
			Get("/performance", planningH.GetPlanningPerformance)
	})

	// --- ALLERGENS (system-wide, read-only) ---
	r.Route("/allergens", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/", allergensH.ListAllergens)
	})

	// --- PRINTERS ---
	r.Route("/printers", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/", printersH.ListPrinters)
		r.Post("/", printersH.CreatePrinter)
		r.Patch("/{printer_id}", printersH.UpdatePrinter)
		r.Delete("/{printer_id}", printersH.DeletePrinter)
	})

	// --- PRODUCTION PROFILES ---
	r.Route("/production-profiles", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/", productionProfilesH.ListProfiles)
		r.Post("/", productionProfilesH.CreateProfile)
		r.Get("/{id}", productionProfilesH.GetProfile)
		r.Patch("/{id}", productionProfilesH.UpdateProfile)
		r.Delete("/{id}", productionProfilesH.DeleteProfile)
		r.Put("/{id}/products", productionProfilesH.ReplaceProducts)
	})

	// --- FLOORS ---
	// RBAC lot 10 : seating_plan.manage — CONFIGURATION du plan de salle
	// (salles, obstacles, zones). Tout ce groupe est de la configuration par
	// nature, contrairement à /locations juste en dessous dont le GET reste
	// utilisé ailleurs (prise de commande, association table/réservation).
	r.Route("/floors", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)
		r.Use(middleware.RequirePermission(permission.SeatingPlanManage))

		r.Post("/", locationsH.CreateFloor)
		r.Patch("/{floor_id}", locationsH.UpdateFloor)
		r.Delete("/{floor_id}", locationsH.DeleteFloor)

		r.Route("/{floor_id}/obstacles", func(r chi.Router) {
			r.Post("/", locationsH.CreateObstacle)
			r.Patch("/{obstacle_id}", locationsH.UpdateObstacle)
			r.Delete("/{obstacle_id}", locationsH.DeleteObstacle)
		})

		r.Route("/{floor_id}/areas", func(r chi.Router) {
			r.Post("/", locationsH.CreateArea)
			r.Patch("/{area_id}", locationsH.UpdateArea)
			r.Delete("/{area_id}", locationsH.DeleteArea)
		})
	})

	// --- LOCATIONS ---
	r.Route("/locations", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/", locationsH.GetLocations)

		// Commande à table (docs/commande-a-table.md) : appels des tables et
		// QR affiché par la caisse.
		r.Get("/calls", tableOrderingH.ListCalls)
		r.Delete("/{location_id}/calls", tableOrderingH.DismissCalls)
		r.Post("/{location_id}/qrcode", tableOrderingH.POSQRCode)

		// Floor tables management — RBAC lot 10 : seating_plan.manage.
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequirePermission(permission.SeatingPlanManage))

			// QR imprimés des tables (back-office).
			r.Get("/qrcodes", tableOrderingH.ListPrintedQRCodes)
			r.Post("/qrcodes", tableOrderingH.CreatePrintedQRCodes)
			r.Post("/{location_id}/qrcodes/regenerate", tableOrderingH.RegeneratePrintedQRCode)

			r.Post("/floors/{floor_id}/tables", locationsH.CreateTable)
			r.Patch("/tables/{location_id}", locationsH.UpdateTable)
			r.Delete("/tables/{location_id}", locationsH.DeleteTable)

			// Publication du brouillon du plan de salle, en une transaction.
			r.Post("/plan/publish", locationsH.PublishPlan)

			// Combinaisons de tables (lot E, docs/reservation-tables.md §4.3).
			r.Get("/combinations", locationsH.ListCombinations)
			r.Post("/combinations", locationsH.CreateCombination)
			r.Post("/combinations/recompute", locationsH.RecomputeCombinations)
			r.Patch("/combinations/{combination_id}", locationsH.UpdateCombination)
			r.Delete("/combinations/{combination_id}", locationsH.DeleteCombination)
		})
	})

	// --- SERVICES ---
	r.Route("/services", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/{device_id}", servicesH.GetCurrentService)
	})

	r.Route("/orders", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		// --- 1. ENDPOINTS DE CONSULTATION (Libres) ---
		// On laisse passer les GET et les POST qui servent uniquement à filtrer/lister
		r.Post("/pricing", ordersH.GetPricing)
		r.Post("/upsell", ordersH.GetUpsell)
		r.Post("/list", ordersH.GetOrders)
		r.Get("/pending", ordersH.GetPendingOrders)
		r.Post("/history", ordersH.GetHistory)
		r.Get("/{order_id}", ordersH.GetOrder)

		r.Get("/{order_id}/payments", ordersLifeCycleH.GetPayments)
		// Ticket fiscal figé, à imprimer par la caisse (conformité caisse lot E).
		r.Get("/{order_id}/receipt", ordersLifeCycleH.GetReceipt)

		// --- 2. ENDPOINTS DE CRÉATION / MODIFICATION (Protégés) ---
		// RBAC lot 2 : le verrou IsEmailVerified qui était ici a été retiré —
		// ce n'est pas un droit du catalogue (c'est un statut de vérification
		// de compte) et RequirePermission ne prend plus qu'une permission.Key.
		// Impact réel nul : IsEmailVerified() renvoie toujours true
		// aujourd'hui (période de grâce jamais désactivée, voir
		// internal/middleware/permissions.go). Aucune de ces routes n'a de
		// garde RBAC pour l'instant — recensé comme trou ouvert dans
		// docs/RBAC_ROUTES.md, à trancher dans un lot ultérieur.
		r.Group(func(r chi.Router) {
			r.Post("/create", ordersLifeCycleH.CreateOrder)
			r.Post("/{order_id}/update", ordersLifeCycleH.UpdateOrder)
			// RBAC lot 8 : rouvrir un ticket clôturé / rembourser une vente
			// sont des CORRECTIONs (annulation d'une action déjà conclue),
			// pas de la saisie courante — voir docs/RBAC_ROUTES.md.
			r.With(middleware.RequirePermission(permission.POSTicketReopen)).
				Patch("/{order_id}/reopen", ordersLifeCycleH.ReopenClosedOrder)
			r.With(middleware.RequirePermission(permission.POSRefund)).
				Post("/{order_id}/refund", ordersLifeCycleH.HandleRefund)
			r.Post("/{order_id}/invoice/email-sms", ordersLifeCycleH.SendInvoiceEmail)

			// Cycle de vie
			r.Patch("/{order_id}/accept", ordersLifeCycleH.AcceptOrder)
			r.Patch("/{order_id}/deny", ordersLifeCycleH.DenyOrder)
			r.Patch("/{order_id}/cancel", ordersLifeCycleH.DeleteOrder)
			r.Patch("/{order_id}/delivered", ordersLifeCycleH.SetDelivered)
			r.Patch("/{order_id}/delivery-start", ordersLifeCycleH.StartDelivery)
			r.Patch("/{order_id}/distributed", ordersLifeCycleH.SetReadyForDistribution)
			r.Patch("/{order_id}/distributed-products", ordersLifeCycleH.SetDistributedProducts)
			r.Patch("/{order_id}/back-to-production", ordersLifeCycleH.BackToProduction)
			r.Patch("/multiple-production-status", ordersLifeCycleH.UpdateProductionStatus)
			// Heure cuisine manuelle, indépendante de l'heure de livraison
			// (docs/order-lifecycle.md, « Heure cuisine manuelle »).
			r.Patch("/{order_id}/production-ready-at", ordersLifeCycleH.SetProductionReadyAt)
			// Suites : réclamer (envoi immédiat ou programmé) / annuler l'envoi
			// programmé (docs/order-lifecycle.md, « Suites »).
			r.Post("/{order_id}/courses/{course}/fire", ordersLifeCycleH.FireCourse)
			r.Delete("/{order_id}/courses/{course}/fire", ordersLifeCycleH.CancelCourseFire)

			// Sous-route paiements (en écriture)
			r.Route("/{order_id}/payments", func(r chi.Router) {
				r.Post("/create", ordersLifeCycleH.AddPayment)
				// Paiement par QR code : session Stripe Checkout d'une part de la
				// commande ; le paiement n'existe qu'à la confirmation du webhook.
				r.Post("/qr", ordersLifeCycleH.CreateQRPayment)
				// Supprimer un paiement enregistré n'EST PAS bloqué, car est une opération qui peut être
				// une correction d'une erreur de manipulation faite par un serveur. Elle doit être accessible par n'importe
				// qui car elle annule un SALE et ne créé pas de REFUND. Pas de nécessité de restreindre avec un droit.
				r.Delete("/{payment_id}", ordersLifeCycleH.DeletePayment)
			})
		})
	})

	// TODO(@user): protéger cette route avec un middleware admin dédié quand il sera disponible. Pour l'instant elle utilise authMiddleware seul.
	r.Route("/admin/upsell", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)
		r.Post("/recompute-patterns", adminUpsellH.RecomputePatterns)
	})

	// --- ASSISTANT --- modèle d'intentions et mesure d'usage du bouton
	// flottant (back-office ; POS et borne plus tard). Toute personne connectée :
	// les intentions sont filtrées par droits côté client, et chaque action
	// déclenchée reste protégée par sa propre route.
	r.Route("/assistant", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)
		r.Get("/model", assistantH.GetModel)
		// Envois par lots toutes les 4 s au plus : 120/min laisse de la marge
		// (vidage de la file hors ligne au retour du réseau).
		r.With(httprate.LimitByIP(120, 1*time.Minute)).Post("/events", assistantH.RecordEvents)
	})

	// --- ADMIN — COMMERCIAL OVERRIDES (LOT B B1d) ---
	// Internal only, never exposed to the client — gated by
	// middleware.RequirePlatformAdmin (users.is_platform_staff, migration
	// 138), NOT permission.SettingsManage, per the brief's explicit
	// instruction. This is also the middleware admin/upsell's own TODO above
	// has been waiting on — not wired in there in this chantier since that
	// route wasn't part of this brief, flagged in docs/decisions.md instead.
	r.Route("/admin", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)
		r.Use(middleware.RequirePlatformAdmin)

		r.Post("/merchants/{id}/overrides", subscriptionsH.CreateOverride)
		r.Get("/overrides", subscriptionsH.ListOverrides)
		r.Delete("/overrides/{id}", subscriptionsH.RevokeOverride)

		// LOT B B2a-1 : mutualisation de facturation entre établissements —
		// geste manuel réservé au staff interne, jamais en self-service.
		r.Post("/merchants/{id}/billing-customer/attach-to/{other_merchant_id}", billingHandler.AttachBillingCustomer)
		r.Post("/merchants/{id}/billing-customer/detach", billingHandler.DetachBillingCustomer)

		// Crédits d'import de carte par photo d'un marchand (défaut :
		// AI_MENU_OCR_DEFAULT_CREDITS) — recharge par le staff interne.
		r.Put("/merchants/{id}/menu-ocr-credits", menuAIImportH.SetMerchantAICredits)

		// Mode de clôture des registres (MANUAL / AUTO) — changé uniquement
		// par l'équipe WelloResto, planifié au 1er d'un mois futur
		// (docs/EXPORT_COMPTABLE_MODES_CLOTURE.md).
		r.Get("/merchants/{id}/cash-register-closing-modes", cashRegisterH.GetClosingModes)
		r.Post("/merchants/{id}/cash-register-closing-modes", cashRegisterH.ScheduleClosingMode)
		r.Delete("/merchants/{id}/cash-register-closing-modes/{effective_from}", cashRegisterH.CancelClosingMode)

		// Assistant : revue de l'apprentissage et analyse d'usage, pour la
		// future plateforme admin (docs/assistant.md).
		r.Route("/assistant", func(r chi.Router) {
			r.Get("/stats", assistantH.AdminStats)
			r.Get("/fallbacks", assistantH.AdminFallbacks)
			r.Get("/intents", assistantH.AdminIntents)
			r.Get("/terms", assistantH.AdminListTerms)
			r.Post("/terms", assistantH.AdminCreateTerm)
			r.Patch("/terms/{id}", assistantH.AdminUpdateTerm)
			r.Get("/aliases", assistantH.AdminListAliases)
			r.Patch("/aliases/{id}", assistantH.AdminUpdateAlias)
			r.Get("/sessions/{id}/events", assistantH.AdminSessionEvents)
			r.Post("/learning/run", assistantH.AdminRunLearning)
		})
	})

	// --- SUBSCRIPTIONS (LOT B B1e) --- client-facing preview/apply.
	r.Route("/subscriptions", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)
		r.Use(middleware.RequirePermission(permission.SettingsManage))

		r.Get("/current", subscriptionsH.GetCurrent)
		r.Get("/preview", subscriptionsH.PreviewChange)
		r.Post("/items", subscriptionsH.ApplyItems)
	})

	// --- BILLING (LOT B B2a/B2b-1) --- client-facing SEPA mandate setup +
	// "réessayer maintenant" (cascade d'impayé).
	r.Route("/billing", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)
		r.Use(middleware.RequirePermission(permission.SettingsManage))

		r.Post("/sepa/setup", billingHandler.CreateSepaSetup)
		r.Post("/retry-now", dunningHandler.RetryNow)
		r.Post("/portal", billingHandler.CreateBillingPortalSession)
		// Factures d'abonnement envoyées à l'établissement : liste et liens signés d'une heure.
		r.Get("/invoices", subscriptionInvoicesH.List)
		r.Get("/invoices/{invoice_id}/download", subscriptionInvoicesH.Download)
	})

	// --- SYNCHRONISATION COMPTABLE (Pennylane…) ---
	// platforms.manage : configuration d'une plateforme externe de
	// l'établissement. Le retour OAuth est public (c'est le navigateur qui y
	// revient depuis l'outil) : l'établissement est retrouvé dans le paramètre
	// « state », chiffré et daté.
	r.Route("/accounting-integrations", func(r chi.Router) {
		r.Get("/oauth/callback", accountingSyncH.OAuthCallback)

		r.Group(func(r chi.Router) {
			r.Use(authMiddleware)
			r.Use(notSuspendedMiddleware)
			r.Use(middleware.RequirePermission(permission.PlatformsManage))

			r.Get("/", accountingSyncH.Get)
			r.Delete("/", accountingSyncH.Disconnect)
			r.Put("/mapping", accountingSyncH.SaveMapping)
			r.Get("/items", accountingSyncH.Items)
			r.Post("/sync", accountingSyncH.SyncNow)
			r.Post("/items/{date}/retry", accountingSyncH.RetryItem)
			r.Post("/{provider}/connect/token", accountingSyncH.ConnectToken)
			r.Get("/{provider}/connect/oauth", accountingSyncH.ConnectOAuth)
		})
	})

	// --- DELIVERY SESSIONS ---
	r.Route("/delivery_sessions", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/pending", deliverySessionsH.GetPendingDeliverySessions)

		r.Get("/me", deliverySessionsH.GetMyDeliverySession)
		r.Patch("/me/stops/{order_id}/select", deliverySessionsH.SelectDeliveryStop)
		r.Patch("/me/stops/{order_id}/arrived", deliverySessionsH.MarkDeliveryStopArrived)
		r.Patch("/me/stops/{order_id}/delivered", deliverySessionsH.MarkDeliveryStopDelivered)

		r.Patch("/me/stops/{order_id}/failed", deliverySessionsH.MarkDeliveryStopFailed)
		r.Patch("/me/stops/{order_id}/cancel", deliverySessionsH.CancelDeliveryStop)
		r.Patch("/me/close", deliverySessionsH.CloseMyDeliverySession)

		r.Get("/{delivery_session_id}", deliverySessionsH.GetDeliverySession)
		r.Delete("/{delivery_session_id}", deliverySessionsH.CancelDeliverySession)
		r.Patch("/{delivery_session_id}/close", deliverySessionsH.CloseDeliverySession)

		r.Post("/start", deliverySessionsH.StartDeliverySession)
	})

	// --- CASH DRAWER ---
	r.Route("/cash_drawer", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		// RBAC lot 8 : GET -> POST (un endpoint dont l'objet est de déclencher
		// un effet de bord physique — ouvrir le tiroir-caisse hors
		// encaissement — n'est pas une lecture) + garde pos.cash_drawer.open.
		// Changement de contrat d'API : les clients appelant encore GET
		// doivent migrer vers POST (voir docs/decisions.md).
		r.With(middleware.RequirePermission(permission.POSCashDrawerOpen)).
			Post("/open", cashRegisterH.OpenCashDrawer)
	})

	// --- CUSTOMERS ---
	// TO BE DELETED
	// Requirements : update application to use /customers instead of /customer, then delete this route and all its references in the codebase
	// Deprecated on 2024-06-25
	r.Route("/customer", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/search", customersH.SearchCustomers)
		r.Get("/list", customersH.ListCustomers)
		r.Get("/loyalty-programs", customersH.GetLoyaltyPrograms)
		r.Get("/loyalty-programs/{loyalty_program_id}", customersH.GetLoyaltyProgram)
		r.Post("/loyalty-programs", customersH.CreateLoyaltyProgram)
		r.Patch("/loyalty-programs/{loyalty_program_id}", customersH.UpdateLoyaltyProgram)
		r.Delete("/loyalty-programs/{loyalty_program_id}", customersH.DeleteLoyaltyProgram)
		r.Get("/{customer_id}/loyalty", customersH.GetCustomerLoyalty)

		r.Patch("/{customer_id}/loyalty/{loyalty_program_id}", customersH.UpdateLoyaltyProgress)
		r.Patch("/{customer_id}/rewards/{reward_id}", customersH.UpdateLoyaltyReward)
	})

	// --- CUSTOMERS ---
	r.Route("/customers", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		// --- Import de clients en masse ---
		// Comme l'import de produits (/menu/import/preview + /commit +
		// /template), seules routes de ce bloc à porter un contrôle RBAC
		// explicite : preview lit, commit écrit potentiellement tout le
		// fichier client d'un marchand, template sert un fichier statique
		// mais reste derrière la même garde par cohérence. La permission
		// existe déjà (permission.CustomersManage) mais n'était utilisée
		// nulle part avant ces routes.
		r.With(middleware.RequirePermission(permission.CustomersManage)).
			Post("/import/preview", customerImportH.PreviewImport)
		r.With(middleware.RequirePermission(permission.CustomersManage)).
			Post("/import/commit", customerImportH.CommitImport)
		r.With(middleware.RequirePermission(permission.CustomersManage)).
			Get("/import/template", customerImportH.DownloadImportTemplate)

		// Création unitaire d'un client (bouton "Créer un client" du
		// back-office) — SAISIE courante, pas CONFIGURATION : un serveur
		// inscrivant un client au programme de fidélité en salle en a besoin
		// au quotidien. Garde retirée (RBAC lot 8, audit lot 7 §4.2) ;
		// customers.manage reste sur les 3 routes d'import en masse ci-dessus.
		r.Post("/", customersH.CreateCustomer) // used by: back-office

		// Blocage de clients pour la commande en ligne ScanNOrder
		// (docs/CUSTOMER_BLOCKING.md) : décision de gestion, donc
		// customers.manage comme l'import en masse.
		r.With(middleware.RequirePermission(permission.CustomersManage)).
			Post("/block", customersH.BlockCustomer) // used by: back-office
		r.With(middleware.RequirePermission(permission.CustomersManage)).
			Patch("/{customer_id}/unblock", customersH.UnblockCustomer) // used by: back-office

		r.Get("/search", customersH.SearchCustomers)                                             // used by: back-office | mobile-app
		r.Get("/frequent", customersH.GetFrequentCustomers)                                      // used by: mobile-app (chargé au démarrage du POS)
		r.Get("/list", customersH.ListCustomers)                                                 // used by: back-office | mobile-app
		r.Get("/loyalty-programs", customersH.GetLoyaltyPrograms)                                // used by: back-office
		r.Get("/loyalty-programs/{loyalty_program_id}", customersH.GetLoyaltyProgram)            // used by: back-office
		r.Post("/loyalty-programs", customersH.CreateLoyaltyProgram)                             // used by: back-office
		r.Patch("/loyalty-programs/{loyalty_program_id}", customersH.UpdateLoyaltyProgram)       // used by: back-office
		r.Delete("/loyalty-programs/{loyalty_program_id}", customersH.DeleteLoyaltyProgram)      // used by: back-office
		r.Get("/{customer_id}/loyalty", customersH.GetCustomerLoyalty)                           // used by: back-office
		r.Patch("/{customer_id}/loyalty/{loyalty_program_id}", customersH.UpdateLoyaltyProgress) // used by: back-office
		r.Patch("/{customer_id}/rewards/{reward_id}", customersH.UpdateLoyaltyReward)            // used by: back-office
		// Récompenses offertes / supprimées depuis la fiche client, ouvert à
		// tout le personnel (D8 de docs/fidelite-parcours-et-cadeaux.md).
		r.Post("/{customer_id}/rewards", customersH.CreateReward)                // used by: back-office | mobile-app
		r.Delete("/{customer_id}/rewards/{reward_id}", customersH.DeleteReward) // used by: back-office | mobile-app
		// Messages de fidélité (§11) : lecture pour tous, modification et
		// e-mail de test réservés à la gestion des clients (les SMS sont
		// facturés à l'établissement).
		r.Get("/loyalty-settings", loyaltyMessagesH.GetSettings) // used by: back-office
		r.Get("/loyalty-stats", customersH.GetLoyaltyStats)       // used by: back-office
		r.With(middleware.RequirePermission(permission.CustomersManage)).
			Put("/loyalty-settings", loyaltyMessagesH.SaveSettings) // used by: back-office
		r.With(middleware.RequirePermission(permission.CustomersManage)).
			Post("/loyalty-settings/test", loyaltyMessagesH.SendTest) // used by: back-office
	})

	// --- COMPTES CLIENTS (avance et ardoise, docs/customer-accounts.md) ---
	// Consulter et verser : saisie courante de la caisse, comme un paiement.
	// Rendre de l'argent ou renoncer à une dette : pos.refund, comme le
	// remboursement d'une commande. Plafond d'ardoise : settings.manage.
	r.Route("/customer-accounts", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/", customerAccountsH.List)
		r.Get("/settings", customerAccountsH.GetSettings)
		r.With(middleware.RequirePermission(permission.SettingsManage)).Put("/settings", customerAccountsH.UpdateSettings)
		// Suivi des ardoises (balance âgée, totaux mensuels) : rapports financiers.
		r.With(middleware.RequirePermission(permission.ReportsFinancialRead)).Get("/aging", customerAccountsH.Aging)
		r.With(middleware.RequirePermission(permission.ReportsFinancialRead)).Get("/monthly", customerAccountsH.Monthly)
		r.Get("/{customer_id}", customerAccountsH.Get)
		r.With(middleware.RequirePermission(permission.CustomersManage)).Put("/{customer_id}/settings", customerAccountsH.UpdateCustomerSettings)
		r.Get("/{customer_id}/statement", customerAccountsH.Statement)
		r.Post("/{customer_id}/statement/send", customerAccountsH.SendStatement)
		r.With(middleware.RequirePermission(permission.CustomersManage)).Post("/{customer_id}/remind", customerAccountsH.Remind)
		r.Post("/{customer_id}/payment-link", customerAccountsH.PaymentLink)
		r.Post("/{customer_id}/deposit", customerAccountsH.Deposit)
		r.With(middleware.RequirePermission(permission.POSRefund)).Post("/{customer_id}/refund", customerAccountsH.Refund)
		r.With(middleware.RequirePermission(permission.POSRefund)).Post("/{customer_id}/write-off", customerAccountsH.WriteOff)
	})

	// Lien de paiement en ligne d'une ardoise (public : le jeton fait foi).
	r.Get("/pay/account/{token}", customerAccountsH.PayOnline)
	r.Get("/pay/account/{token}/done", customerAccountsH.PayOnlineDone)

	// --- CASH REGISTER ---
	r.Route("/cash_register", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Post("/open", cashRegisterH.OpenCashRegister)
		r.Get("/history", cashRegisterH.GetHistory)
		r.Post("/history", cashRegisterH.GetHistory)
		r.Post("/link", cashRegisterH.HandleLinkDevice)
		r.Delete("/link", cashRegisterH.HandleUnlinkDevice)

		r.Route("/{cash_register_id}", func(r chi.Router) {
			r.Get("/", cashRegisterH.GetCashRegisterHistoryByID)
			r.Get("/summary", cashRegisterH.GetCashRegisterSummary)
			r.Get("/collected", cashRegisterH.GetCollectedPayments)
			r.Get("/tva-details", cashRegisterH.GetCashRegisterTVADetails)
			r.Patch("/close", cashRegisterH.CloseCashRegister)
			r.Patch("/enclose", cashRegisterH.EncloseCashRegister)

			r.Post("/custom_items", cashRegisterH.AddCustomItem)
			r.Delete("/custom_items/{item_id}", cashRegisterH.DeleteCustomItem)
		})
	})

	// --- BOOKINGS ---
	r.Route("/bookings", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/", bookingsH.ListBookingsBackOffice)
		r.Post("/", bookingsH.SearchBookings)
		r.Get("/availability/{date}", bookingsH.GetBookingAvailability)
		r.Get("/settings", bookingsH.GetBookingSettings)
		r.Get("/settings/duration-rules", bookingsH.ListBookingDurationRules)
		r.Get("/settings/hours", bookingsH.GetBookingSettingsHours)
		r.Get("/settings/hours/outside", bookingsH.GetBookingsOutsideOpening)
		r.Get("/settings/guarantee", bookingGuaranteeH.GetSettings)
		r.Get("/settings/table-priority", bookingsH.GetTablePriority)

		// RBAC lot 10 : bookings.manage — CONFIGURATION des paramètres de
		// réservation (pas la prise/gestion courante des réservations,
		// laissée libre juste au-dessus, cf. principe RBAC lot 8).
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequirePermission(permission.BookingsManage))

			r.Put("/settings", bookingsH.PutBookingSettings)
			r.Post("/settings/duration-rules", bookingsH.CreateBookingDurationRule)
			r.Patch("/settings/duration-rules/{rule_id}", bookingsH.PatchBookingDurationRule)
			r.Delete("/settings/duration-rules/{rule_id}", bookingsH.DeleteBookingDurationRule)
			r.Put("/settings/hours", bookingsH.PutBookingSettingsHours)
			r.Put("/settings/guarantee", bookingGuaranteeH.PutSettings)
			r.Put("/settings/table-priority", bookingsH.PutTablePriority)

			// Widget à coller sur le site du restaurant (lot F).
			r.Get("/widget", bookingWidgetH.GetSettings)
			r.Put("/widget", bookingWidgetH.PutSettings)
		})

		// Gestion depuis le back-office (docs/reservation-backoffice.md) :
		// journée, calendrier et plan de table d'un service. Gestion courante,
		// aucune permission supplémentaire (B1).
		r.Get("/day", bookingsH.GetBookingDay)
		r.Get("/calendar", bookingsH.GetBookingCalendar)
		r.Put("/plan/tables", bookingsH.SetServiceTables)
		r.Post("/plan/auto-place", bookingsH.AutoPlaceService)
		r.Patch("/{booking_id}/customer-profile", bookingsH.UpdateCustomerProfile)

		r.Post("/create", bookingsH.CreateBooking)
		r.Get("/{booking_id}", bookingsH.GetBooking)
		r.Get("/{booking_id}/history", bookingsH.GetBookingHistory)
		// Fermetures à la réservation d'une salle ou d'une table
		// (docs/reservation-tables-v2.md §3.3) : gestion courante, caisse comprise.
		r.Get("/closures", bookingsH.ListClosures)
		r.Post("/closures", bookingsH.CreateClosure)
		r.Delete("/closures/{closure_id}", bookingsH.DeleteClosure)
		// Blocage ponctuel des réservations en ligne (§6) : même accès.
		r.Get("/blocks", bookingsH.ListBlocks)
		r.Post("/blocks", bookingsH.CreateBlock)
		r.Put("/blocks/slots", bookingsH.SetBlockSlots)
		r.Delete("/blocks/{block_id}", bookingsH.DeleteBlock)

		// Empreinte bancaire (docs/reservation-empreinte.md §7.1) : aucune
		// permission supplémentaire (D7).
		r.Get("/guarantees", bookingGuaranteeH.List)
		r.Get("/{booking_id}/guarantee", bookingGuaranteeH.Detail)
		r.Post("/{booking_id}/guarantee/charge", bookingGuaranteeH.Charge)
		r.Post("/{booking_id}/guarantee/payment-link", bookingGuaranteeH.PaymentLink)
		r.Post("/{booking_id}/guarantee/release", bookingGuaranteeH.Release)
		r.Post("/{booking_id}/guarantee/refund", bookingGuaranteeH.Refund)

		r.Patch("/{booking_id}/accept", bookingsH.AcceptBooking)
		r.Patch("/{booking_id}/deny", bookingsH.DenyBooking)
		r.Patch("/{booking_id}/cancel", bookingsH.CancelBooking)
		r.Patch("/{booking_id}/reschedule", bookingsH.RescheduleBooking)
		r.Patch("/{booking_id}/seat", bookingsH.SeatBooking)
		r.Patch("/{booking_id}/complete", bookingsH.CompleteBooking)
		r.Patch("/{booking_id}/no-show", bookingsH.NoShowBooking)
		r.Patch("/{booking_id}/locations", bookingsH.AssignBookingLocations)
		// Placement automatique à la demande (docs/reservation-tables-v2.md §4.4).
		r.Post("/{booking_id}/auto-place", bookingsH.AutoPlaceBooking)

		// Liste d'attente salle (staff)
		r.Get("/waitlist", bookingsH.ListWaitlist)
		r.Post("/waitlist", bookingsH.CreateWaitlistEntry)
		r.Patch("/waitlist/{id}/seat", bookingsH.SeatWaitlistEntry)
		r.Patch("/waitlist/{id}/cancel", bookingsH.CancelWaitlistEntry)
		r.Delete("/waitlist/{id}", bookingsH.DeleteWaitlistEntry)
	})

	// --- BOOKINGS ---
	// Mesure d'audience du parcours et du widget (lot F §7.2), par lots,
	// toute origine. Mêmes seuils que /scannorder/events.
	r.With(
		httprate.LimitByIP(bookingWidgetModule.EventsGlobalPerMinute, 1*time.Minute),
		httprate.LimitBy(bookingWidgetModule.EventsClientPerMinute, 1*time.Minute, bookingWidgetModule.ClientKey),
	).Post("/rsv/events", bookingWidgetH.RecordEvents)

	r.Route("/rsv/{slug}", func(r chi.Router) {
		// Seuils par visiteur ET par établissement : l'adresse de connexion
		// est celle du proxy de l'hébergeur, un seuil par adresse serait
		// commun à tous les clients de tous les restaurants (lot F, W9).
		r.Use(httprate.LimitBy(60, 1*time.Minute, reservation.ClientKey))

		r.Get("/open-hours", reservationHandler.HandleGetOpenHours)
		// Configuration du widget, lue par le script sur le site du
		// restaurant : toute origine (middleware.CORSHandler).
		r.Get("/widget-config", bookingWidgetH.PublicConfig)
		r.Get("/booking-availability", reservationHandler.HandleGetAvailability)
		// Empreinte bancaire : interrogée toutes les 2 s pendant 60 s au plus
		// par la page qui attend la validation de la carte, d'où la limite
		// large (docs/reservation-empreinte.md §5.3).
		r.Get("/booking/{booking_id}/guarantee-status", reservationHandler.HandleGuaranteeStatus)

		r.Group(func(r chi.Router) {
			r.Use(httprate.LimitBy(10, 1*time.Minute, reservation.ClientKey))
			r.Post("/booking/create", reservationHandler.HandleCreateReservation)
			r.Get("/booking/{booking_id}", reservationHandler.HandleGetReservation)
			r.Delete("/booking/{booking_id}/cancel", reservationHandler.HandleCancelReservation)
			r.Post("/booking/{booking_id}/update", reservationHandler.HandleUpdateReservation)
			r.Post("/booking/{booking_id}/guarantee/retry", reservationHandler.HandleGuaranteeRetry)
			// Lien court du SMS « frais à régler » : adresse de la page de
			// paiement Stripe (lue chez Stripe, §17.4).
			r.Get("/booking/{booking_id}/guarantee/payment", reservationHandler.HandleGuaranteePayment)

			// Liste d'attente (public, token = id d'entrée)
			r.Post("/waitlist", reservationHandler.HandleJoinWaitlist)
			r.Get("/waitlist/{waitlist_token}", reservationHandler.HandleGetWaitlistStatus)
			r.Delete("/waitlist/{waitlist_token}", reservationHandler.HandleLeaveWaitlist)
		})
	})

	// --- FRANCHISES (back-office) ---
	// Droits propres aux franchises (franchise_members, admin des
	// établissements), contrôlés par le service : pas de RequirePermission,
	// le RBAC est par établissement. Voir docs/franchises.md.
	r.Route("/franchises", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/", franchisesHandler.List)
		r.Post("/", franchisesHandler.Create)
		r.Get("/slug-availability", franchisesHandler.SlugAvailability)

		r.Route("/{franchise_id}", func(r chi.Router) {
			r.Get("/", franchisesHandler.Get)
			r.Patch("/", franchisesHandler.Update)
			r.Delete("/", franchisesHandler.Delete)
			r.Put("/logo", franchisesHandler.UploadLogo)
			r.Put("/banner", franchisesHandler.UploadBanner)

			r.Get("/stats", franchisesHandler.Stats)
			r.Get("/candidates", franchisesHandler.Candidates)
			r.Post("/merchants", franchisesHandler.AddMerchants)
			r.Patch("/merchants/{merchant_id}", franchisesHandler.UpdateMerchant)
			r.Delete("/merchants/{merchant_id}", franchisesHandler.RemoveMerchant)

			r.Get("/members", franchisesHandler.ListMembers)
			r.Post("/members", franchisesHandler.AddMember)
			r.Patch("/members/{user_id}", franchisesHandler.UpdateMember)
			r.Delete("/members/{user_id}", franchisesHandler.RemoveMember)
		})
	})

	r.Route("/integrations", func(r chi.Router) {

		// Retour d'Uber après l'autorisation du restaurateur (public : la
		// requête vient de son navigateur, l'établissement est dans le state
		// signé). Voir docs/marketplace-onboarding.md.
		r.Get("/uber-eats/callback", uberHandler.Callback)

		// Dashboard endpoints (auth required)
		r.Group(func(r chi.Router) {
			r.Use(authMiddleware)
			r.Use(notSuspendedMiddleware)

			r.Get("/uber-eats", integrationsHandler.GetUberEats)
			r.Get("/uber-eats/accounts", integrationsHandler.ListUberEatsAccounts)
			r.Get("/uber-eats/syncs", uberHandler.ListMenuSyncs)
			r.Get("/deliveroo", integrationsHandler.GetDeliveroo)
			r.Get("/deliveroo/accounts", integrationsHandler.ListDeliverooAccounts)
			r.Get("/deliveroo/syncs", deliverooHandler.ListMenuSyncs)
			r.Get("/scannorder", integrationsHandler.GetScanNOrder)
			r.Get("/scannorder/seo", scannSEOH.GetSettings)
			// Demande d'avis Google : réglable depuis ScanNOrder (platforms.manage)
			// et depuis Réservations (bookings.manage), ce seul réglage-là
			// (docs/reservation-client-commande.md §5.2).
			r.Group(func(r chi.Router) {
				r.Use(middleware.RequireAnyPermission(permission.PlatformsManage, permission.BookingsManage))
				r.Patch("/scannorder/seo/review-request", scannSEOH.UpdateReviewRequest)
				// E-mail de test de la demande d'avis, à l'utilisateur connecté.
				r.With(httprate.LimitBy(5, time.Hour, scannorderSEOModule.MerchantRateKey)).
					Post("/scannorder/seo/review-request/test", reviewRequestsH.SendTest)
			})
			r.Get("/stripe/status", integrationsHandler.GetStripeStatus)
			r.Get("/stripe/bank-accounts", integrationsHandler.GetStripeBankAccounts)
			// RBAC lot 8 : solde Stripe — donnée financière, reports.financial.read.
			r.With(middleware.RequirePermission(permission.ReportsFinancialRead)).
				Get("/stripe/balance", integrationsHandler.GetStripeBalance)

			// RBAC lot 10 : platforms.manage — CONFIGURATION des canaux et
			// plateformes (connexion/déconnexion, réglages, image de marque).
			r.Group(func(r chi.Router) {
				r.Use(middleware.RequirePermission(permission.PlatformsManage))

				r.Put("/scannorder/logo", integrationsHandler.UploadScanNOrderLogo)
				r.Put("/scannorder/banner", integrationsHandler.UploadScanNOrderBanner)
				// Connexion / déconnexion des restaurants Uber Eats et des
				// sites Deliveroo (docs/marketplace-onboarding.md).
				r.Get("/uber-eats/connect", uberHandler.Connect)
				r.Get("/uber-eats/connect/sessions/{session_id}", uberHandler.GetConnectSession)
				r.Post("/uber-eats/connect/sessions/{session_id}", uberHandler.CompleteConnect)
				r.Post("/uber-eats/disconnect", uberHandler.Disconnect)
				r.Get("/deliveroo/connect", deliverooHandler.GetConnectInfo)
				r.Post("/deliveroo/connect", deliverooHandler.Connect)

				r.Patch("/uber-eats", integrationsHandler.UpdateUberEats)
				r.Patch("/uber-eats/disable", integrationsHandler.DisableUberEats)
				r.Patch("/deliveroo", integrationsHandler.UpdateDeliveroo)
				r.Patch("/deliveroo/disable", integrationsHandler.DisableDeliveroo)
				r.Patch("/scannorder", integrationsHandler.UpdateScanNOrder)
				r.Patch("/scannorder/seo", scannSEOH.UpdateSettings)
				// Suggestion IA (appel payant) : 10 par heure et par établissement.
				r.With(httprate.LimitBy(10, time.Hour, scannorderSEOModule.MerchantRateKey)).
					Post("/scannorder/seo/suggest", scannSEOH.Suggest)
				// Recherche de la fiche Google (API Places, payante) : 20 par heure.
				r.With(httprate.LimitBy(20, time.Hour, scannorderSEOModule.MerchantRateKey)).
					Post("/scannorder/seo/google-search", scannSEOH.SearchGoogle)
				r.Post("/scannorder/onboarding", integrationsHandler.CreateScanNOrderOnboarding)
				r.Patch("/global/close-temporary", integrationsHandler.CloseTemporaryGlobal)
				r.Patch("/global/wait-time", integrationsHandler.SetWaitTimeGlobal)

				// ---- Stripe Connect ----
				r.Post("/stripe/onboarding-link", integrationsHandler.CreateStripeOnboardingLink)
				r.Post("/stripe/bank-account-link", integrationsHandler.CreateStripeBankAccountLink)
				r.Post("/stripe/branding", integrationsHandler.SyncStripeBranding)
			})
		})
	})

	// --- KIOSK (device, public + KioskAuth) ---
	r.Route("/kiosk", func(r chi.Router) {
		r.Post("/auth/enroll", kioskHandler.EnrollDevice)
		r.Post("/auth/token/refresh", kioskHandler.RefreshDeviceToken)
		r.Post("/auth/reclaim", kioskHandler.ReclaimDevice)

		r.Group(func(r chi.Router) {
			r.Use(middleware.KioskAuth(kioskService))
			r.Post("/auth/heartbeat", kioskHandler.DeviceHeartbeat)
			r.Post("/auth/verify-admin-pin", kioskHandler.VerifyAdminPin)
			r.Post("/app/version-check", kioskHandler.CheckAppVersion)

			r.Get("/menu", kioskHandler.GetKioskMenu)
			r.Get("/products/{product_id}", kioskHandler.GetKioskProduct)
			r.Get("/settings", kioskHandler.GetKioskSettings)
			r.Get("/discounts", kioskHandler.GetKioskDiscounts)
			r.Post("/upsell", kioskHandler.GetKioskUpsell)
			r.Post("/pricing", kioskHandler.GetKioskPricing)
			r.Post("/orders", kioskHandler.CreateKioskOrder)
			r.Get("/orders/{order_id}", kioskHandler.GetKioskOrder)
			r.Delete("/orders/{order_id}", kioskHandler.CancelKioskOrder)
			r.Post("/orders/{order_id}/counter-payment", kioskHandler.ConfirmCounterPayment)
			r.Post("/orders/{order_id}/switch-to-counter-payment", kioskHandler.SwitchToCounterPayment)
			r.Post("/status/unavailable", kioskHandler.ReportUnavailable)
			r.Post("/events", kioskHandler.RecordEvents)

			// Paiement carte (Stripe Terminal) — DEPRECATED, SDK-driven,
			// conservé jusqu'à bascule de l'app kiosk vers le modèle
			// server-driven (docs/TERMINAL_SERVER_DRIVEN_CONTRACT.md).
			r.Post("/terminal/connection-token", kioskHandler.TerminalConnectionToken)
			r.Post("/terminal/payment-intent", kioskHandler.TerminalCreatePaymentIntent)
			r.Post("/terminal/payment-intent/{payment_intent_id}/cancel", kioskHandler.TerminalCancelPaymentIntent)

			// Paiement carte server-driven (docs/TERMINAL_SERVER_DRIVEN_CONTRACT.md)
			r.Get("/terminal/readers", kioskHandler.TerminalListReaders)
			r.Put("/terminal/reader", kioskHandler.TerminalPairReader)
			r.Delete("/terminal/reader", kioskHandler.TerminalUnpairReader)
			r.Get("/terminal/reader", kioskHandler.TerminalGetPairedReader)
			r.Post("/terminal/payment", kioskHandler.TerminalProcessPayment)
			r.Post("/terminal/payment/cancel", kioskHandler.TerminalCancelPayment)
			r.Get("/terminal/payment/status", kioskHandler.TerminalGetPaymentStatus)
			r.Post("/terminal/test/present-payment-method", kioskHandler.TerminalPresentTestPaymentMethod)
		})
	})

	// --- KIOSK (POS Flutter, staff) ---
	r.With(authMiddleware).Post("/pos/kiosk/{kiosk_id}/status", kioskAdminHandler.SetKioskStatusFromPOS)
	// Paiement carte borne ouvert/fermé au fil du service (établissements
	// avec kiosk_settings.card_payment_pos_toggle, voir docs/KIOSK_DECISIONS.md).
	r.With(authMiddleware).Get("/pos/kiosk/card-payment", kioskAdminHandler.GetKioskCardPayment)
	r.With(authMiddleware).Post("/pos/kiosk/card-payment", kioskAdminHandler.SetKioskCardPayment)

	// --- KIOSK (back-office) ---
	r.Route("/pos/settings/kiosk", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/enrollment-codes", kioskAdminHandler.ListEnrollmentCodes)
		r.Get("/devices", kioskAdminHandler.ListKioskDevices)
		r.Get("/devices/{device_id}", kioskAdminHandler.GetKioskDevice)
		r.Get("/settings", kioskAdminHandler.GetKioskSettings)
		r.Get("/marketing/media", kioskAdminHandler.ListMarketingMedia)

		// PIN admin : expose un secret en clair (déchiffré) — protégé par
		// HasSettingsAccess en plus de authMiddleware, contrairement aux
		// autres routes /pos/settings/kiosk/* qui n'ont aucune permission
		// dédiée, voir docs/KIOSK_DECISIONS.md.
		r.With(middleware.RequirePermission(permission.SettingsManage)).Get("/devices/{device_id}/admin-pin", kioskAdminHandler.GetAdminPin)
		r.With(middleware.RequirePermission(permission.SettingsManage)).Post("/devices/{device_id}/regenerate-admin-pin", kioskAdminHandler.RegenerateAdminPin)

		// RBAC lot 10 : kiosk.manage — CONFIGURATION des bornes Kiosk
		// (appareils, codes d'enrôlement, réglages d'affichage).
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequirePermission(permission.KioskManage))

			r.Post("/enrollment-codes", kioskAdminHandler.GenerateEnrollmentCode)
			r.Delete("/enrollment-codes/{code_id}", kioskAdminHandler.DeleteEnrollmentCode)

			r.Put("/devices/{device_id}", kioskAdminHandler.UpdateKioskDevice)
			r.Post("/devices/{device_id}/enable", kioskAdminHandler.EnableKioskDevice)
			r.Post("/devices/{device_id}/disable", kioskAdminHandler.DisableKioskDevice)
			r.Post("/devices/{device_id}/revoke", kioskAdminHandler.RevokeKioskDevice)

			r.Put("/settings", kioskAdminHandler.UpdateKioskSettings)
			r.Post("/settings/logo", kioskAdminHandler.UploadKioskLogo)
			r.Post("/settings/idle-image", kioskAdminHandler.UploadKioskIdleImage)
			r.Post("/settings/idle-video", kioskAdminHandler.UploadKioskIdleVideo)
			r.Delete("/settings/idle-video", kioskAdminHandler.DeleteKioskIdleVideo)

			// Ruban marketing (rotation d'images/vidéos en haut du menu).
			r.Post("/marketing/media", kioskAdminHandler.CreateMarketingMedia)
			r.Put("/marketing/media/reorder", kioskAdminHandler.ReorderMarketingMedia)
			r.Post("/marketing/media/reset-durations", kioskAdminHandler.ResetMarketingMediaDurations)
			r.Put("/marketing/media/{media_id}", kioskAdminHandler.UpdateMarketingMedia)
			r.Delete("/marketing/media/{media_id}", kioskAdminHandler.DeleteMarketingMedia)
		})
	})

	// --- CDS (device, public + CDSAuth) ---
	//
	// Surface volontairement minimale : aucune route d'écriture métier. Un
	// écran d'affichage lit des commandes, il n'en crée ni n'en modifie
	// jamais (CDS_DECISIONS.md D10).
	r.Route("/cds", func(r chi.Router) {
		// ⚠ Routes publiques consommant un code à 6 chiffres, sans rate
		// limiting dans cette API à ce jour — risque tracé, voir
		// docs/audits/2026-09-19-enrollment-rate-limiting.md.
		r.Post("/auth/enroll", cdsHandler.EnrollDevice)
		r.Post("/auth/token/refresh", cdsHandler.RefreshDeviceToken)

		r.Group(func(r chi.Router) {
			r.Use(middleware.CDSAuth(cdsService))
			r.Post("/auth/heartbeat", cdsHandler.DeviceHeartbeat)
			r.Get("/orders", cdsHandler.GetBoard)
			r.Get("/settings", cdsHandler.GetDeviceSettings)
			// Mise à jour automatique de l'écran (même règle que la borne) —
			// voir docs/telechargements-apps.md.
			r.Post("/app/version-check", cdsHandler.CheckAppVersion)
		})
	})

	// --- CDS (back-office, auth humaine + cds.manage) ---
	r.Route("/pos/settings/cds", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)
		r.Use(middleware.RequirePermission(permission.CDSManage))

		r.Post("/enrollment-codes", cdsAdminHandler.GenerateEnrollmentCode)
		r.Get("/enrollment-codes", cdsAdminHandler.ListEnrollmentCodes)
		r.Delete("/enrollment-codes/{code_id}", cdsAdminHandler.DeleteEnrollmentCode)

		r.Get("/displays", cdsAdminHandler.ListDisplays)
		r.Get("/displays/{display_id}", cdsAdminHandler.GetDisplay)
		r.Put("/displays/{display_id}", cdsAdminHandler.UpdateDisplay)
		// Révocation : seule action de cycle de vie, il n'existe ni enable
		// ni disable (CDS_DECISIONS.md D15).
		r.Post("/displays/{display_id}/revoke", cdsAdminHandler.RevokeDisplay)

		r.Get("/displays/{display_id}/settings", cdsAdminHandler.GetSettings)
		r.Put("/displays/{display_id}/settings", cdsAdminHandler.UpdateSettings)

		r.Get("/displays/{display_id}/media", cdsAdminHandler.ListMedia)
		r.Post("/displays/{display_id}/media", cdsAdminHandler.CreateMediaItem)
		r.Put("/displays/{display_id}/media/reorder", cdsAdminHandler.ReorderMedia)
		// Routes statiques déclarées avant {media_id} par lisibilité ; chi les
		// départage de toute façon (le statique l'emporte sur le paramètre).
		r.Post("/displays/{display_id}/media/reset-durations", cdsAdminHandler.ResetMediaDurations)
		r.Put("/displays/{display_id}/media/{media_id}", cdsAdminHandler.UpdateMediaItem)
		r.Delete("/displays/{display_id}/media/{media_id}", cdsAdminHandler.DeleteMediaItem)
	})

	// --- WEBSOCKET ---
	r.Route("/ws", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(notSuspendedMiddleware)

		r.Get("/", func(w http.ResponseWriter, r *http.Request) {
			websocket.ServeWS(wsHub, w, r)
		})
	})

	// --- WEBSOCKET (Kiosk device) ---
	r.Route("/ws-kiosk", func(r chi.Router) {
		r.Use(middleware.KioskAuth(kioskService))

		r.Get("/", func(w http.ResponseWriter, r *http.Request) {
			websocket.ServeKioskWS(wsHub, w, r)
		})
	})

	// --- WEBSOCKET (CDS device) ---
	// Même Hub que /ws et /ws-kiosk, indexé par merchantID : l'écran reçoit
	// donc les mêmes événements que le POS et les bornes du merchant,
	// UPDATE_ORDER compris, sans aucune émission nouvelle côté API. Endpoint
	// distinct uniquement parce que /ws exige une auth humaine et rejette
	// tout token device (voir CDS_DECISIONS.md D9).
	r.Route("/ws-cds", func(r chi.Router) {
		r.Use(middleware.CDSAuth(cdsService))

		r.Get("/", func(w http.ResponseWriter, r *http.Request) {
			websocket.ServeCDSWS(wsHub, w, r)
		})
	})

	return r
}

// buildAIRegistry instantiates all declared LLM providers and wires them
// into a Registry. Add new providers here as they become available.
func buildAIRegistry(cfg ai.AIConfig) (*ai.Registry, error) {
	providerMap := make(map[string]ai.LLMProvider)

	for name, provCfg := range cfg.Providers {
		switch name {
		case "anthropic":
			// Model is resolved per-task; use an empty string so the provider falls
			// back to its built-in default (claude-haiku-4-5).
			providerMap[name] = providers.NewAnthropicProvider(provCfg, "")
		case "openai":
			// Model is resolved per-task; use an empty string so the provider falls
			// back to its built-in default (gpt-4o-mini).
			providerMap[name] = providers.NewOpenAIProvider(provCfg, "")
		default:
			// Unknown provider names are silently skipped — Validate() would have
			// already caught any task referencing an unknown provider.
		}
	}

	return ai.NewRegistry(cfg, providerMap)
}
