# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

```bash
# Build
go build ./cmd/api

# Run all tests in a module
go test ./internal/modules/availabilities/...

# Run a specific test
go test ./internal/modules/availabilities/... -run TestIsProductAvailable_NoAvailabilities

# Run tests with coverage
go test ./internal/modules/availabilities/... -cover

# Run tests for all modules
go test ./internal/...
```

## Architecture

This is a **Go REST API** for a multi-tenant restaurant management platform. Entry point: [cmd/api/main.go](cmd/api/main.go) — loads config from env, initializes the database and Zap logger, then calls `SetupRoutes()`.

**Stack:** Chi router, PostgreSQL (`database/sql`, no ORM), Redis, WebSockets (gorilla), Stripe, Uber Eats/Deliveroo integrations, Cloudflare R2 storage, Brevo (email/SMS), FCM push notifications.

### Layer pattern

Every module under `internal/modules/` follows the same 3-layer structure:

```
Handler (HTTP) → Service (Business logic) → Repository (SQL)
```

Files within a module: `handler.go`, `service.go`, `repository.go`, `models.go`. All wired together via constructor-based DI in [cmd/api/routes.go](cmd/api/routes.go).

### Key directories

| Path | Purpose |
|---|---|
| `cmd/api/` | Entry point, route registration, cron task setup |
| `internal/modules/` | 30+ business modules (auth, orders, menu, pos, planning, haccp, upsell, translation, etc.) |
| `internal/middleware/` | CORS, auth token extraction, RBAC permissions, request audit logging |
| `internal/infrastructure/` | External service clients (stripe, redis, r2, brevo, websocket) |
| `internal/tasks/` | Background task implementations (orders, payments, notifications, upsell); wired via `TasksManager` |
| `internal/webhook/` | Inbound webhook handlers for Stripe, Uber Eats, Deliveroo (each has its own handler/service/repository) |
| `internal/ai/` | LLM abstraction layer: `Registry`, `LLMProvider` interface, provider implementations (Anthropic, OpenAI), Redis cache |
| `internal/models/` | Shared DTOs and data structures |
| `internal/config/` | Env-var config loading |
| `migrations/` | Raw SQL migration files (no migration tool — run manually) |
| `docs/` | Deep-dive documentation for complex modules |

### Database

**PostgreSQL is the only database engine in production** (confirmed 2026-09-01) — the MySQL → Postgres migration documented under [docs/migration-postgres/](docs/migration-postgres/) is complete; MySQL is no longer live anywhere. Connection pool: **15 max open, 4 idle, 5-minute lifetime** — see [internal/database/postgres.go](internal/database/postgres.go) (the old "1 open + 1 idle, 3-minute lifetime" figure was a MySQL/Hostinger-specific constraint, now dead code — see [internal/database/mysql.go](internal/database/mysql.go)). The codebase still carries a `DB_DIALECT` switch (`internal/database/dbx`, `dbx.ActiveDialect()`) and MySQL-flavored code paths/env vars (`MYSQL_URL`) from the migration itself, and `migrations/` still contains historical MySQL-era files (`migrations/done/`) alongside the current Postgres migrations (`migrations/todo/`, syntax like `DROP COLUMN IF EXISTS`, `to_regclass` guards) — but do not write new MySQL-specific code, and never assume MySQL is a live target when reasoning about schema changes or deployment order. Queries are written by hand in repository files, no ORM. Soft deletes use `enabled = false`.

### Auth & permissions

Token-based auth validated against Redis. Tokens injected into request context by the auth middleware, then checked by the permissions middleware (RBAC). Permission helpers live in [internal/middleware/permissions.go](internal/middleware/permissions.go) and are applied per-route via `middleware.RequirePermission(middleware.HasMenuAccess)` or combined with `AnyOf`/`AllOf`. MFA (SMS/email) and email verification are supported. See `internal/middleware/` and `internal/modules/auth/`.

### AI layer

`internal/ai/` provides a provider-agnostic LLM abstraction. A `Registry` is built at startup in `SetupRoutes` by `buildAIRegistry()` and injected into services that need LLM features. Tasks (`menu_translation`, `upsell`, `menu_ocr`, `menu_composition`, `seo_profile`) are mapped to providers, models, effort and timeout via env vars; the provider returned by `Registry.GetProviderForTask` applies them to every request that leaves them empty (before 2026-09-29 `AI_TASK_*_MODEL` had no effect — see [docs/import-carte-ia-02-couche-ia.md](docs/import-carte-ia-02-couche-ia.md)). Current models (Opus 5.5, Sonnet 5.5) reject `temperature` — leave it at 0 for tasks using them. Response caching goes through a Redis-backed `aicache.Cache`. Add new tasks in [internal/config/ai.go](internal/config/ai.go) and new providers in [internal/ai/providers/](internal/ai/providers/).

### Real-time & background jobs

WebSocket hub in `internal/infrastructure/websocket/` for live order events. Background task logic lives in `internal/tasks/` as a `TasksManager`; cron scheduling is wired in [cmd/api/tasks.go](cmd/api/tasks.go) and runs unconditionally on every environment — `SetupTasks` has no early `return` and no `ENV`-based gate, and `SetupRoutes` always calls it (`cmd/api/routes.go`). All jobs (`@hourly`, `@every 1m`, `@every 15m`, etc.) are registered and started on both `staging` and production; there is no per-environment disablement (confirmed on `staging` — see [docs/migration-postgres/54-tasks-full-execution-validation.md](docs/migration-postgres/54-tasks-full-execution-validation.md)). The `TasksManager` is also exposed to the `admin/upsell` HTTP endpoint for manual triggers.

**Goroutines:** never write a bare `go` statement — a panic in an unprotected goroutine kills the whole API for every merchant. Use `safego.Go(name, fn)`, `safego.GoCtx(ctx, name, fn)` or, for long-running loops, `safego.Loop(name, fn)` ([internal/safego](internal/safego/safego.go)): the panic is recovered, logged with its stack and recorded as `panic_recovered` (severity error, so the team is e-mailed). `internal/safego/no_bare_go_test.go` fails on any `go` statement outside `internal/safego`, `internal/diagnostics/diagnostics.go` and `cmd/analytics_bench`. Create a goroutine's context (timeout) inside the goroutine, never in the caller with `defer cancel()` — it would be cancelled before the call runs.

### Image bank & image uploads

Image upload endpoints (menu, ScanNOrder, franchise hub, kiosk, CDS — not the merchant logo, user avatars or HACCP photos) go through `internal/imagepick`. It accepts either a multipart file, compressed by `internal/infrastructure/imageopt` before R2, or a JSON `{"image_url"}` that picks an image from the shared Wello Resto image bank (URL kept as is) or from the merchant's own images (file copied). Bank files (`wello_resto_images_storage/image_bank/`) are never deleted: the guard is in `r2.Client.DeleteFile`. The bank is fed only by `cmd/image_bank_import`, from images gathered by `cmd/image_bank_fetch` (Openverse CC0 photos + Open Food Facts brand packshots, catalogue in `docs/banque-images/catalogue.csv`). See [docs/banque-images.md](docs/banque-images.md).

### Webhooks

Inbound webhooks from external platforms are handled in `internal/webhook/` (not `internal/modules/`). Each platform (Stripe, Uber Eats, Deliveroo orders, Deliveroo menu) has its own sub-package with handler/service/repository. Routes are registered under `/webhooks/`.

### Multi-tenant scoping

Every authenticated request is scoped to a merchant via the auth token. Repository queries filter by merchant ID extracted from the request context — there is no cross-tenant data access in normal flows.

### Environment variables

Required at runtime (no `.env` in repo):
- `POSTGRES_URL` — Postgres connection string (the live one — set `DB_DIALECT=postgres`; `MYSQL_URL` still exists as a legacy/dialect-switch fallback in code but has no live target)
- `GOOGLE_API_KEY` — required (validated at startup)
- `R2_PRIVATE_BUCKET` — required (validated at startup)
- `PORT` — defaults to `8080`
- `ENV` — `local` or `production` (affects log level)
- Stripe: `STRIPE_API_KEY`, `STRIPE_ONBOARDING_RETURN_URL`, `STRIPE_ONBOARDING_REFRESH_URL`
- Uber Eats, Deliveroo, Brevo, Cloudflare R2, FCM credentials
- Uber Eats / Deliveroo connection from the back-office ([docs/marketplace-onboarding.md](docs/marketplace-onboarding.md)): `UBER_EATS_REDIRECT_URI` (OAuth callback registered at Uber, e.g. `https://welloresto-api-prod.onrender.com/integrations/uber-eats/callback`) and `UBER_EATS_CONNECT_RETURN_URL` (back-office page, e.g. `https://my-wello-resto-prod.onrender.com/integrations/uber-eats`) — without both, "Connect Uber Eats" answers `not_configured`. Deliveroo needs no new variable (the site is linked in the Deliveroo Partner Hub with the Wello Resto location ID = `merchant_id`)
- AI: `ANTHROPIC_API_KEY`, `OPENAI_API_KEY` (optional — AI features error at runtime without them)
- Fiscal: `FISCAL_SIGNING_KEY` (required, HMAC of the fiscal chains). The hourly fiscal-closure job (`RunFiscalClosures`) needs no configuration: a merchant without closures starts at the last completed day; earlier days are backfilled once with `cmd/backfill_fiscal_closures` (see [docs/attestation-conformite-feuille-de-route.md](docs/attestation-conformite-feuille-de-route.md)). The hourly `RunFiscalArchives` job then archives every month that has a MONTH closure (ZIP of CSVs in the private R2 bucket, sealed in the `fiscal_archives` chain), past months included; it needs the private R2 client and logs an error on every run without it. Integrity of all fiscal chains, closures and archives is checked read-only by `cmd/verify_fiscal` (or `POST /accounting/fiscal-integrity`, see [docs/attestation-conformite-06-lot-E-brief.md](docs/attestation-conformite-06-lot-E-brief.md))
- Attestation (lot F, [docs/attestation-conformite-07-lot-F-brief.md](docs/attestation-conformite-07-lot-F-brief.md)): `ATTESTATION_ENABLED` (default **false** — open only after A–F are in production and `cmd/verify_fiscal --all` passes on real data), editor identity defaults to BINYA / BELLAL Ilies / Metz / release 2026-07-15, overridable by `ATTESTATION_EDITOR_REPRESENTATIVE`, `ATTESTATION_EDITOR_COMPANY`, `ATTESTATION_EDITOR_CITY`, `ATTESTATION_RELEASE_DATE` (YYYY-MM-DD); the editor signature is embedded (`internal/modules/attestations/signature_editeur.png`), overridable by `ATTESTATION_EDITOR_SIGNATURE_KEY` (PNG in the private R2 bucket). Software version: `internal/version` (2.1.6, see [docs/versions-logiciel.md](docs/versions-logiciel.md))
- Team alerts ([docs/robustesse-alertes.md](docs/robustesse-alertes.md)): `OPS_ALERT_EMAIL` (optional, one address or several comma-separated; startup warning when absent). The `RunOpsAlerts` job (every 15 min) e-mails every `diagnostic_events` row of severity `error` not yet sent (`alerted_at`), grouped by (kind, merchant), same group not re-sent for 6 h, backlog older than 24 h marked without sending; subject carries `ENV`. Needs migration `236_ops_alerts`; without it, logs a warning and sends nothing. Rule: `error` only when someone must act, otherwise `warn` (docs/DIAGNOSTIC_EVENTS.md)
- Accounting sync (Pennylane and future tools, [docs/accounting-sync.md](docs/accounting-sync.md)): `ACCOUNTING_ENCRYPTION_KEY` (AES-256 base64, encrypts the stored credentials; without it no connection is possible; never change it), `PENNYLANE_CLIENT_ID/CLIENT_SECRET/REDIRECT_URI` (the publisher's OAuth app — until all three are set only the API-token connection is offered), `PENNYLANE_BASE_URL`, `ACCOUNTING_RETURN_URL`. The hourly `RunAccountingSync` job sends each connected merchant's daily `fiscal_closures` as a ledger entry; a new tool is a `Provider` in `internal/modules/accountingsync/providers/` added to the registry in `cmd/api/routes.go`
- ScanNOrder SEO ([docs/scannorder-seo.md](docs/scannorder-seo.md)): `INDEXNOW_KEY` (prod only — the `RunIndexNow` job (every 15 min) pings changed `/restaurant` and `/hub` pages to IndexNow/Bing; no-op when unset; same value as the ScanNOrder front's `INDEXNOW_KEY`, which serves the key file; needs `SCANNORDER_BASE_URL` in https). Settings edited from the back-office under `/integrations/scannorder/seo` (module `internal/modules/scannorderseo`); closed cuisine list in `internal/helpers/scannorder_cuisines.go`. Google profile search uses `GOOGLE_API_KEY` (Places API). Google review requests by email (module `internal/modules/reviewrequests`, `RunReviewRequests` every 15 min, opt-out page on the ScanNOrder front at `SCANNORDER_BASE_URL/desinscription/avis/{token}`) — off per merchant until enabled in the back-office
- SMS billing (module `internal/modules/smsbilling`, [docs/sms-facturation.md](docs/sms-facturation.md)): no new variable. Merchant SMS are counted by segment in `merchant_sms_monthly` (Brevo `smsCount`, migration 252); the hourly `RunSMSBilling` job adds each closed month (from January 2027, merchant `2` excluded) as a « SMS <mois> » Stripe invoice item on the merchant's monthly subscription (status `active`/`past_due`), recorded in `merchant_sms_invoice_items` (migration 253; without it, logs a warning and bills nothing). Months without a billable subscription wait for a later run. Preview: `go run ./cmd/sms_billing`. Default SMS sender is `WelloResto`
- Loyalty messages (module `internal/modules/loyaltymessages`, [docs/fidelite-parcours-et-cadeaux.md](docs/fidelite-parcours-et-cadeaux.md) §11): no new variable. The `RunLoyaltyMessages` job (every 15 min) sends the reward announcement and the reminder before its end, only to consenting customers, Monday to Saturday 9:00–20:00 local time, by SMS (loyalty `sms_enabled` AND the merchant's SMS) or e-mail; off per merchant until enabled in the back-office (Clients › Fidélité › Messages). SMS carry no link; e-mails need `SCANNORDER_BASE_URL` (« Stop » link `/stop/{token}` on the ScanNOrder front) and the mailer. Without any channel, does nothing. Statistics: `GET /customers/loyalty-stats`
- Booking guarantee (card imprint for online bookings, lot D, [docs/reservation-empreinte.md](docs/reservation-empreinte.md) §17): no new variable (Stripe key + `PUBLIC_RESERVATION_BASE_URL`). Off per merchant until enabled (`PUT /bookings/settings/guarantee`, needs a Stripe account able to charge and the `-2` VAT category). Jobs `ExpireAwaitingGuarantees` (5 min), `ReconcileBookingGuarantees` (10 min), `AutoChargeBookingGuarantees` (10 min, own lock: automatic charge 5 days after a no-show or a late cancellation by the customer, opt-in per merchant, §19, needs migration 241 — without it the option stays off) and `ExpireBookingGuarantees` (04:30 server time). Payment links go by e-mail only. Stripe events of the guarantee are routed before the ScanNOrder flow (`internal/webhook/stripe/booking_guarantee.go`). Stripe test-mode check: `STRIPE_E2E_ACCOUNT=acct_… go test -tags stripe_e2e ./internal/infrastructure/stripe/ -run BookingGuarantee -v` (refuses non-test keys)
- Booking widget (lot F, [docs/reservation-widget.md](docs/reservation-widget.md) §13): no new variable (script and booking flow served by the booking site, `PUBLIC_RESERVATION_BASE_URL`). Migrations 243 (settings) and 244 (audience `rsv_events`, `rsv_booking_attributions`, purged at 25 months by `CleanupOldAudienceEvents`); without them, default settings and no measurement, bookings unaffected. Only `GET /rsv/{slug}/widget-config` and `POST /rsv/events` answer `Access-Control-Allow-Origin: *` (`middleware.CORSHandler`); `/rsv/{slug}/…` rate limits are per visitor + restaurant (`reservation.ClientKey`), never per connection address (the host's proxy)
- AI task overrides: `AI_TASK_MENU_TRANSLATION_PROVIDER/MODEL/TEMPERATURE/MAX_TOKENS`, `AI_TASK_UPSELL_PROVIDER/MODEL/TEMPERATURE/MAX_TOKENS`, `AI_TASK_MENU_OCR_PROVIDER/MODEL/EFFORT/MAX_TOKENS/TIMEOUT_MS/ENABLED` (defaults: anthropic / `claude-opus-5-5` / `medium` / 16000 / 180000 / **false**; `EFFORT=none` = not sent), `AI_MENU_OCR_DEFAULT_CREDITS` (menu photo import credits per merchant, default 10 — see [docs/import-carte-ia-03-porte-ia.md](docs/import-carte-ia-03-porte-ia.md)), `AI_TASK_MENU_COMPOSITION_PROVIDER/MODEL/EFFORT/MAX_TOKENS/TIMEOUT_MS/ENABLED` (product composition from description; defaults: anthropic / `claude-opus-5-5` / `low` / 8000 / 90000 / **false**; each generation consumes one photo-import credit, recorded as a `menu_import_drafts` row with `source = 'ai_composition'` — see [docs/composition-ia.md](docs/composition-ia.md)), `AI_TASK_SEO_PROFILE_PROVIDER/MODEL/EFFORT/MAX_TOKENS/TIMEOUT_MS/ENABLED` (ScanNOrder description/cuisine suggestion from the menu; defaults: anthropic / `claude-opus-5-5` / `low` / 8000 / 60000 / **false**; no credit, rate-limited to 10/hour per merchant — see [docs/scannorder-seo.md](docs/scannorder-seo.md))

### Deprecations

The `/customer` route prefix is deprecated (since 2024-06-25) in favour of `/customers`. Both are currently registered; remove `/customer` once all clients migrate.
