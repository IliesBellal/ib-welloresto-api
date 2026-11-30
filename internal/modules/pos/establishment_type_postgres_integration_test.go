//go:build postgres_integration

package pos

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/auth"
)

// Type d'établissement (merchant.preset_code) modifiable depuis Paramètres >
// Établissement, via info.establishment_type de PATCH /pos/settings.
func TestPOSService_EstablishmentType_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	const siret = "siret-pos-esttype"
	cleanup := func() {
		var id int64
		if err := db.QueryRowContext(ctx, `SELECT id FROM merchant WHERE siret = $1 LIMIT 1`, siret).Scan(&id); err != nil {
			return
		}
		mid := strconv.FormatInt(id, 10)
		for _, q := range []string{
			`DELETE FROM qrcodes WHERE merchant_id = $1`,
			`DELETE FROM scannorder_settings WHERE merchant_id = $1`,
			`DELETE FROM merchant_parameters WHERE merchant_id = $1`,
			`DELETE FROM merchant_marketing_settings WHERE merchant_id = $1`,
			`DELETE FROM haccp_settings WHERE merchant_id = $1`,
			`DELETE FROM bookings_settings WHERE merchant_id = $1`,
			`DELETE FROM cash_desks WHERE merchant_id = $1`,
			`DELETE FROM subscriptions WHERE merchant_id = $1`,
		} {
			_, _ = db.ExecContext(ctx, q, mid)
		}
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant WHERE id = $1`, id)
	}
	cleanup()
	t.Cleanup(cleanup)

	repo := NewPOSRepository(db)
	merchantID, err := repo.InsertMerchant(ctx, CreateMerchantRequest{
		FullName: "ITest POS EstType", Address: "a", StreetNumber: "1", Street: "s",
		ZipCode: "57000", City: "Metz", SIRET: siret, Tel: "06",
		WebSite: "https://x", Email: "itest-pos-esttype@example.com",
	}, "mtok-pos-esttype")
	if err != nil {
		t.Fatalf("InsertMerchant: %v", err)
	}
	if err := repo.InitMerchantSatellites(ctx, merchantID); err != nil {
		t.Fatalf("InitMerchantSatellites: %v", err)
	}

	svc := NewPOSService(repo, nil)
	userCtx := middleware.WithUser(ctx, &auth.UserLoginRow{UserID: "itest-pos-esttype", MerchantID: merchantID})

	patch := func(body string) error {
		var req models.UpdateMerchantSettingsRequest
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Fatalf("unmarshal %s: %v", body, err)
		}
		_, err := svc.UpdateMerchantSettings(userCtx, "", &req)
		return err
	}
	current := func() string {
		resp, err := svc.GetMerchantSettings(userCtx, "")
		if err != nil {
			t.Fatalf("GetMerchantSettings: %v", err)
		}
		return resp.Info.EstablishmentType
	}

	// Établissement créé hors parcours d'inscription : pas de type.
	if got := current(); got != "" {
		t.Fatalf("initial establishment_type = %q, want empty", got)
	}
	// Le back-office renvoie tout le bloc info : un type vide ne doit ni
	// échouer ni rien écrire.
	if err := patch(`{"info":{"name":"ITest POS EstType","establishment_type":""}}`); err != nil {
		t.Fatalf("PATCH with empty establishment_type: %v", err)
	}
	if got := current(); got != "" {
		t.Fatalf("establishment_type after empty PATCH = %q, want empty", got)
	}

	if err := patch(`{"info":{"establishment_type":"pizzeria"}}`); err != nil {
		t.Fatalf("PATCH pizzeria: %v", err)
	}
	if got := current(); got != "pizzeria" {
		t.Fatalf("establishment_type = %q, want pizzeria", got)
	}

	// Vide = inchangé, même une fois renseigné.
	if err := patch(`{"info":{"establishment_type":""}}`); err != nil {
		t.Fatalf("PATCH empty after set: %v", err)
	}
	if got := current(); got != "pizzeria" {
		t.Fatalf("establishment_type after empty PATCH = %q, want pizzeria", got)
	}

	// Code inconnu : 400, rien n'est écrit.
	if err := patch(`{"info":{"establishment_type":"nope"}}`); !errors.Is(err, models.ErrInvalidInput) {
		t.Fatalf("PATCH unknown code: err = %v, want ErrInvalidInput", err)
	}
	if got := current(); got != "pizzeria" {
		t.Fatalf("establishment_type after rejected PATCH = %q, want pizzeria", got)
	}

	// Le bloc brut "merchant" ne permet pas de contourner la validation.
	if err := patch(`{"merchant":{"preset_code":"nope"}}`); err != nil {
		t.Fatalf("PATCH raw merchant block: %v", err)
	}
	if got := current(); got != "pizzeria" {
		t.Fatalf("establishment_type after raw merchant PATCH = %q, want pizzeria", got)
	}

	if err := patch(`{"info":{"establishment_type":"bakery"}}`); err != nil {
		t.Fatalf("PATCH bakery: %v", err)
	}
	if got := current(); got != "bakery" {
		t.Fatalf("establishment_type = %q, want bakery", got)
	}

	// preset_version (version du préréglage appliqué à l'inscription) n'est
	// pas touché par le changement de type.
	var presetVersion *int
	if err := db.QueryRowContext(ctx, `SELECT preset_version FROM merchant WHERE id = $1`, merchantID).Scan(&presetVersion); err != nil {
		t.Fatalf("read preset_version: %v", err)
	}
	if presetVersion != nil {
		t.Fatalf("preset_version = %d, want NULL (untouched)", *presetVersion)
	}
}
