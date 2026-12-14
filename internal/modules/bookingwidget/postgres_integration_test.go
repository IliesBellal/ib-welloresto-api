//go:build postgres_integration

package bookingwidget

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
)

// TestBookingWidget_Postgres : configuration publique, réglages et mesure
// d'audience (docs/reservation-widget.md §6, §7.2). Avec ou sans les
// migrations 243 et 244 : sans elles, valeurs par défaut, enregistrement
// refusé proprement (503) et mesure ignorée.
func TestBookingWidget_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	var hasSettings, hasAudience bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('booking_widget_settings') IS NOT NULL, to_regclass('rsv_events') IS NOT NULL`).
		Scan(&hasSettings, &hasAudience); err != nil {
		t.Fatal(err)
	}

	const code = "itest-widget"
	var merchantIntID int64
	t.Cleanup(func() {
		if merchantIntID == 0 {
			return
		}
		id := strconv.FormatInt(merchantIntID, 10)
		if hasAudience {
			_, _ = db.ExecContext(ctx, `DELETE FROM rsv_events WHERE merchant_id = $1`, id)
		}
		if hasSettings {
			_, _ = db.ExecContext(ctx, `DELETE FROM booking_widget_settings WHERE merchant_id = $1`, id)
		}
		_, _ = db.ExecContext(ctx, `DELETE FROM bookings_settings WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant_parameters WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant WHERE id = $1`, merchantIntID)
	})
	if err := db.QueryRowContext(ctx, `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
		VALUES ('ITest Widget', 'addr', '1', 'street', '57000', 'Metz', 'siret-widget', 'https://example.com', '0600000000', 'tok-widget', 'Europe/Paris')
		RETURNING id`).Scan(&merchantIntID); err != nil {
		t.Fatalf("seed merchant: %v", err)
	}
	merchantID := strconv.FormatInt(merchantIntID, 10)
	if _, err := db.ExecContext(ctx, `INSERT INTO merchant_parameters (merchant_id, last_menu_update, primary_color) VALUES ($1, now(), '#aa3300')`, merchantID); err != nil {
		t.Fatalf("seed parameters: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO bookings_settings (merchant_id, code, enabled) VALUES ($1, $2, true)`, merchantID, code); err != nil {
		t.Fatalf("seed bookings settings: %v", err)
	}

	svc := NewService(NewRepository(db), "https://rsv-staging.onrender.com/")

	t.Run("configuration par défaut", func(t *testing.T) {
		cfg, err := svc.PublicConfig(ctx, code)
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.Enabled || cfg.Color != "#AA3300" || cfg.Position != PositionBottomRight || !cfg.ShowButton || cfg.ButtonText != "" {
			t.Fatalf("default public config = %+v", cfg)
		}
		if unknown, err := svc.PublicConfig(ctx, "itest-widget-unknown"); err != nil || unknown.Enabled {
			t.Fatalf("unknown slug = %+v, %v", unknown, err)
		}
		v, err := svc.GetSettings(ctx, merchantID)
		if err != nil {
			t.Fatal(err)
		}
		if v.Slug != code || !v.BookingEnabled || v.MerchantColor != "#AA3300" || v.Available != hasSettings {
			t.Fatalf("settings view = %+v", v)
		}
		if v.ScriptURL != "https://rsv-staging.onrender.com/widget/v1.js" || v.BookingURL != "https://rsv-staging.onrender.com/restaurant/"+code {
			t.Fatalf("urls = %s / %s", v.ScriptURL, v.BookingURL)
		}
	})

	t.Run("réservation en ligne fermée : rien n'est affiché", func(t *testing.T) {
		if _, err := db.ExecContext(ctx, `UPDATE bookings_settings SET enabled = false WHERE merchant_id = $1`, merchantID); err != nil {
			t.Fatal(err)
		}
		defer db.ExecContext(ctx, `UPDATE bookings_settings SET enabled = true WHERE merchant_id = $1`, merchantID) //nolint:errcheck
		if cfg, err := svc.PublicConfig(ctx, code); err != nil || cfg.Enabled {
			t.Fatalf("closed booking = %+v, %v", cfg, err)
		}
	})

	t.Run("réglages", func(t *testing.T) {
		color, text := "#112233", "Réservez"
		_, err := svc.PutSettings(ctx, merchantID, Settings{Enabled: true, Color: &color, ButtonText: &text, Position: PositionBottomLeft, ShowButton: false, AutoOpenSeconds: 10})
		if !hasSettings {
			if !errors.Is(err, ErrUnavailable) {
				t.Fatalf("without migration 243, save must answer ErrUnavailable, got %v", err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := svc.PublicConfig(ctx, code)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Color != "#112233" || cfg.ButtonText != "Réservez" || cfg.Position != PositionBottomLeft || cfg.ShowButton || cfg.AutoOpenSeconds != 10 {
			t.Fatalf("saved public config = %+v", cfg)
		}
		if _, err := svc.PutSettings(ctx, merchantID, Settings{Enabled: false}); err != nil {
			t.Fatal(err)
		}
		if cfg, err := svc.PublicConfig(ctx, code); err != nil || cfg.Enabled {
			t.Fatalf("disabled widget = %+v, %v", cfg, err)
		}
		v, err := svc.GetSettings(ctx, merchantID)
		if err != nil || v.Settings.Enabled || v.Settings.Color != nil || v.Settings.Position != PositionBottomRight {
			t.Fatalf("reset settings = %+v, %v", v, err)
		}
		if _, err := svc.PutSettings(ctx, merchantID, Settings{Color: strPtr("blue")}); !errors.Is(err, ErrInvalidColor) {
			t.Fatalf("invalid color = %v", err)
		}
	})

	t.Run("mesure d'audience", func(t *testing.T) {
		err := svc.RecordEvents(ctx, EventsRequest{
			VisitID: "cccccccc-cccc-4ccc-8ccc-cccccccccccc",
			Events: []Event{
				{Type: EventWidgetLoad, Slug: code, Channel: ChannelWidget, Host: "https://www.le-bistrot.fr/carte?x=1", Source: "site"},
				{Type: EventWidgetOpen, Slug: code, Channel: ChannelWidget, Detail: "button"},
				{Type: EventFormView, Slug: code, Channel: ChannelWidget},
				{Type: "unknown", Slug: code, Channel: ChannelWeb},
				{Type: EventFormView, Slug: "itest-widget-unknown", Channel: ChannelWeb},
			},
		})
		if err != nil {
			t.Fatalf("record events: %v", err)
		}
		if err := svc.RecordEvents(ctx, EventsRequest{}); err == nil {
			t.Fatal("empty batch must be refused")
		}
		if !hasAudience {
			return
		}
		var n int
		var host, source string
		if err := db.QueryRowContext(ctx, `
			SELECT COUNT(*), MAX(host) FILTER (WHERE event_type = 'widget_load'), MAX(source) FILTER (WHERE event_type = 'widget_load')
			FROM rsv_events WHERE merchant_id = $1 AND visit_id = 'cccccccc-cccc-4ccc-8ccc-cccccccccccc'`, merchantID).Scan(&n, &host, &source); err != nil {
			t.Fatal(err)
		}
		if n != 3 || host != "www.le-bistrot.fr" || source != "site" {
			t.Fatalf("events = %d host=%q source=%q, want 3 valid events", n, host, source)
		}
	})
}
